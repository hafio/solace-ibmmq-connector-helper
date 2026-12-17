package statusreport

import (
	"reflect"
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/containercli"
	"github.com/hafio/go-deploy-utility/containercli/inspect"
	"github.com/hafio/go-deploy-utility/kube"
)

// parseInspect decodes an engine's inspect answer the way containercli.Client.Inspect
// does and reports it, so the fixtures below stay the raw documents the engines print.
func parseInspect(doc string) ([]Instance, error) {
	cs, err := inspect.Decode(doc)
	if err != nil {
		return nil, err
	}
	return InstancesFromInspect(cs, now), nil
}

// The documents below are the shapes the engines actually answer with, trimmed
// to the fields this package reads. They are the fixtures every parse case
// works from; a literal is only built inline where a case is deliberately
// malformed.

// podListJSON is two pods of one deployment: one healthy and one crash-looping,
// which is the pairing the whole container view exists for.
const podListJSON = `{
  "apiVersion": "v1",
  "kind": "List",
  "items": [
    {
      "metadata": {"name": "solmq-connector-7d9f8c-x2n4q", "namespace": "prod", "creationTimestamp": "2026-08-18T04:11:00Z"},
      "spec": {
        "nodeName": "node-a",
        "containers": [{
          "name": "connector",
          "image": "solace/solace-pubsub-connector-ibmmq:2.14.1",
          "readinessProbe": {"tcpSocket": {"port": 8090}},
          "resources": {"limits": {"cpu": "1", "memory": "1Gi"}},
          "volumeMounts": [
            {"name": "config", "mountPath": "/app/external/spring/config/application.yml"},
            {"name": "secrets", "mountPath": "/app/external/var/secrets"},
            {"name": "libs", "mountPath": "/app/external/libs"}
          ],
          "envFrom": [{"secretRef": {"name": "solmq-connector-extra-env"}}]
        }],
        "volumes": [
          {"name": "config", "configMap": {"name": "solmq-connector-config"}},
          {"name": "secrets", "secret": {"secretName": "solmq-connector-credentials"}},
          {"name": "libs", "persistentVolumeClaim": {"claimName": "solmq-libs"}},
          {"name": "stores", "projected": {"defaultMode": 256, "sources": [
            {"secret": {"name": "solmq-connector-stores", "items": [{"key": "mq-ca", "path": "mq-ca"}]}},
            {"secret": {"name": "broker-cert", "items": [{"key": "keystore.p12", "path": "cm-id"}]}}
          ]}},
          {"name": "scratch", "emptyDir": {}}
        ],
        "imagePullSecrets": [{"name": "solmq-pull"}]
      },
      "status": {
        "phase": "Running",
        "startTime": "2026-08-18T04:11:05Z",
        "containerStatuses": [{
          "name": "connector",
          "ready": true,
          "restartCount": 0,
          "image": "docker.io/solace/solace-pubsub-connector-ibmmq:2.14.1",
          "imageID": "docker-pullable://solace/solace-pubsub-connector-ibmmq@sha256:9f2a1c4d8e",
          "state": {"running": {"startedAt": "2026-08-18T04:12:07Z"}}
        }]
      }
    },
    {
      "metadata": {"name": "solmq-connector-7d9f8c-k8m1r", "namespace": "prod"},
      "spec": {
        "nodeName": "node-b",
        "containers": [{
          "name": "connector",
          "image": "solace/solace-pubsub-connector-ibmmq:2.14.1",
          "readinessProbe": {"tcpSocket": {"port": 8090}}
        }]
      },
      "status": {
        "phase": "Running",
        "startTime": "2026-08-18T04:11:05Z",
        "containerStatuses": [{
          "name": "connector",
          "ready": false,
          "restartCount": 7,
          "image": "docker.io/solace/solace-pubsub-connector-ibmmq:2.14.1",
          "imageID": "docker-pullable://solace/solace-pubsub-connector-ibmmq@sha256:9f2a1c4d8e",
          "state": {"waiting": {"reason": "CrashLoopBackOff", "message": "back-off 5m0s"}},
          "lastState": {"terminated": {"exitCode": 137, "reason": "OOMKilled"}}
        }]
      }
    }
  ]
}`

func TestParsePodsReadsBothHalvesOfARealPair(t *testing.T) {
	insts, err := ParsePods(podListJSON, now)
	if err != nil {
		t.Fatalf("ParsePods: %v", err)
	}
	if len(insts) != 2 {
		t.Fatalf("got %d instances, want 2", len(insts))
	}

	up := insts[0]
	if up.Name != "solmq-connector-7d9f8c-x2n4q" || up.Namespace != "prod" {
		t.Errorf("identity = %q/%q", up.Namespace, up.Name)
	}
	c := up.Container
	if c.State != StateRunning {
		t.Errorf("state = %q, want %q", c.State, StateRunning)
	}
	if c.Ready != "yes" {
		t.Errorf("ready = %q, want yes (the pod declares a readiness probe)", c.Ready)
	}
	if c.Restarts == nil || *c.Restarts != 0 || c.ExitCode != nil {
		t.Errorf("a pod that has never restarted carries a known 0 and no exit code: restarts=%v exit=%v", c.Restarts, c.ExitCode)
	}
	// The container's own running-since stamp wins over the pod's startTime.
	if c.StartedAt != "2026-08-18T04:12:07Z" {
		t.Errorf("startedAt = %q, want the container's own", c.StartedAt)
	}
	if c.Digest != "sha256:9f2a1c4d8e" {
		t.Errorf("digest = %q, want the digest alone out of the imageID", c.Digest)
	}
	if c.Node != "node-a" {
		t.Errorf("node = %q", c.Node)
	}
	if c.CPU == nil || c.CPU.Limit != "1" || c.Memory == nil || c.Memory.Limit != "1Gi" {
		t.Errorf("limits should be read even before any usage sample: cpu=%v memory=%v", c.CPU, c.Memory)
	}
	if c.CPU.Used != "" {
		t.Errorf("no usage is collected without a top sample, got %q", c.CPU.Used)
	}

	down := insts[1].Container
	// A back-off is the engine waiting between restarts, which is what an
	// operator means by "restarting"; the engine's own word is kept beside it.
	if down.State != StateRestarting {
		t.Errorf("state = %q, want %q", down.State, StateRestarting)
	}
	if down.Reason != "CrashLoopBackOff" {
		t.Errorf("reason = %q", down.Reason)
	}
	if down.Restarts == nil || *down.Restarts != 7 {
		t.Errorf("restarts = %v, want 7", down.Restarts)
	}
	// The previous termination is the useful one on a looping pod: it carries
	// the code that killed it.
	if down.ExitCode == nil || *down.ExitCode != 137 {
		t.Errorf("exit code = %v, want the last termination's 137", down.ExitCode)
	}
	if down.Ready != "no" {
		t.Errorf("ready = %q, want no", down.Ready)
	}
}

func TestParsePodsComponentsComeFromWhatThePodReferences(t *testing.T) {
	insts, err := ParsePods(podListJSON, now)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Component{}
	for _, comp := range insts[0].Container.Components {
		got[comp.Kind+"/"+comp.Name] = comp
	}
	for _, want := range []string{
		"configmap/solmq-connector-config",
		"secret/solmq-connector-credentials",
		"persistentvolumeclaim/solmq-libs",
		"secret/solmq-connector-extra-env", // envFrom, not a volume
		"secret/solmq-pull",                // imagePullSecrets
		"secret/solmq-connector-stores",    // a projected volume's sources,
		"secret/broker-cert",               // each one its own component
	} {
		if _, ok := got[want]; !ok {
			t.Errorf("missing component %q; got %v", want, keys(got))
		}
	}
	// An emptyDir has no object to check, so it is not a component.
	for k := range got {
		if strings.Contains(k, "scratch") {
			t.Errorf("emptyDir should not be listed as a component: %q", k)
		}
	}
	// A mounted volume carries where it is mounted; an envFrom reference says so
	// instead, since there is no path.
	if d := got["configmap/solmq-connector-config"].Detail; d != "/app/external/spring/config/application.yml" {
		t.Errorf("configmap detail = %q, want its mount path", d)
	}
	if d := got["secret/solmq-connector-extra-env"].Detail; d != "envFrom" {
		t.Errorf("envFrom detail = %q", d)
	}
	// Nothing is claimed about existence here: that is a separate probe.
	if s := got["configmap/solmq-connector-config"].Status; s != "" {
		t.Errorf("parsing must not claim a status, got %q", s)
	}
}

func keys(m map[string]Component) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestParsePodsSingleObjectDocument(t *testing.T) {
	// `kubectl get pod <name> -o json` answers the object itself, with no items
	// array; both shapes have to parse, since status uses both forms.
	doc := `{"kind":"Pod","metadata":{"name":"pod-a","namespace":"prod"},
	  "spec":{"containers":[{"name":"connector","image":"solace/x:1"}]},
	  "status":{"phase":"Running","containerStatuses":[{"name":"connector","ready":true,"restartCount":0,"state":{"running":{"startedAt":"2026-08-21T11:00:00Z"}}}]}}`
	insts, err := ParsePods(doc, now)
	if err != nil {
		t.Fatalf("ParsePods: %v", err)
	}
	if len(insts) != 1 || insts[0].Name != "pod-a" {
		t.Fatalf("got %+v", insts)
	}
	if insts[0].Container.Age != "1h0m" {
		t.Errorf("age = %q, want 1h0m", insts[0].Container.Age)
	}
}

func TestParsePodsPendingAndTerminatedStates(t *testing.T) {
	cases := []struct {
		name       string
		doc        string
		wantState  string
		wantReason string
	}{
		{
			// No container status yet: the phase is all there is, and it is still
			// worth a row -- a pod that cannot be scheduled is exactly what someone
			// is looking for.
			name:      "pending, no container status",
			doc:       `{"kind":"Pod","metadata":{"name":"p"},"spec":{"containers":[{"name":"connector"}]},"status":{"phase":"Pending"}}`,
			wantState: StateWaiting,
		},
		{
			name:       "waiting on an image pull",
			doc:        `{"kind":"Pod","metadata":{"name":"p"},"spec":{"containers":[{"name":"connector"}]},"status":{"phase":"Pending","containerStatuses":[{"name":"connector","state":{"waiting":{"reason":"ImagePullBackOff"}}}]}}`,
			wantState:  StateWaiting,
			wantReason: "ImagePullBackOff",
		},
		{
			name:       "terminated",
			doc:        `{"kind":"Pod","metadata":{"name":"p"},"spec":{"containers":[{"name":"connector"}]},"status":{"phase":"Failed","containerStatuses":[{"name":"connector","restartCount":2,"state":{"terminated":{"exitCode":1,"reason":"Error"}}}]}}`,
			wantState:  StateExited,
			wantReason: "Error",
		},
	}
	for _, c := range cases {
		insts, err := ParsePods(c.doc, now)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := insts[0].Container
		if got.State != c.wantState {
			t.Errorf("%s: state = %q, want %q", c.name, got.State, c.wantState)
		}
		if got.Reason != c.wantReason {
			t.Errorf("%s: reason = %q, want %q", c.name, got.Reason, c.wantReason)
		}
	}
}

func TestParsePodsReadinessIsOnlyAVerdictWhenAProbeExists(t *testing.T) {
	// Without a readiness probe kubernetes reports ready as soon as the
	// container runs, which says nothing the state column has not already said.
	doc := `{"kind":"Pod","metadata":{"name":"p"},"spec":{"containers":[{"name":"connector"}]},
	  "status":{"phase":"Running","containerStatuses":[{"name":"connector","ready":true,"state":{"running":{"startedAt":"2026-08-21T11:00:00Z"}}}]}}`
	insts, err := ParsePods(doc, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := insts[0].Container.Ready; got != NotApplicable {
		t.Errorf("ready = %q, want %q when the pod declares no readiness probe", got, NotApplicable)
	}
}

func TestParsePodsPicksTheConnectorContainer(t *testing.T) {
	// A sidecar must not be reported as the connector; the container this tool
	// names in its manifests is the one the report is about.
	doc := `{"kind":"Pod","metadata":{"name":"p"},"spec":{"containers":[
	    {"name":"sidecar","image":"other:1"},
	    {"name":"connector","image":"solace/x:1","resources":{"limits":{"memory":"2Gi"}}}]},
	  "status":{"phase":"Running","containerStatuses":[
	    {"name":"sidecar","ready":true,"restartCount":99,"state":{"running":{"startedAt":"2026-08-21T11:00:00Z"}}},
	    {"name":"connector","ready":true,"restartCount":1,"image":"solace/x:1","state":{"running":{"startedAt":"2026-08-21T11:00:00Z"}}}]}}`
	insts, err := ParsePods(doc, now)
	if err != nil {
		t.Fatal(err)
	}
	c := insts[0].Container
	if c.Restarts == nil || *c.Restarts != 1 {
		t.Errorf("restarts = %v, want the connector's 1 rather than the sidecar's 99", c.Restarts)
	}
	if c.Memory == nil || c.Memory.Limit != "2Gi" {
		t.Errorf("limits should come from the connector container, got %v", c.Memory)
	}
}

func TestParsePodsSeveralContainersNoneNamedConnector(t *testing.T) {
	// Guessing which of them is the connector would be worse than reporting the
	// pod alone, so no container-level fact is claimed.
	doc := `{"kind":"Pod","metadata":{"name":"p"},"spec":{"containers":[{"name":"a"},{"name":"b"}]},
	  "status":{"phase":"Running","containerStatuses":[
	    {"name":"a","ready":true,"restartCount":3},{"name":"b","ready":false,"restartCount":4}]}}`
	insts, err := ParsePods(doc, now)
	if err != nil {
		t.Fatal(err)
	}
	c := insts[0].Container
	if c.State != StateRunning {
		t.Errorf("the pod phase still gives a state, got %q", c.State)
	}
	if c.Restarts == nil || *c.Restarts != 0 || c.Ready != "" {
		t.Errorf("no container-level fact should be claimed: restarts=%v ready=%q", c.Restarts, c.Ready)
	}
}

// TestParsePodsImageFilterIsWhatAllSearchesBy: the --all filter is the module's
// kube.Find now, so the parse keeps every pod it is given. It is handed the List
// document Find answers (the matched items, byte for byte), which reads like the
// kubectl answer.
func TestParsePodsImageFilterIsWhatAllSearchesBy(t *testing.T) {
	doc := `{"apiVersion":"v1","kind":"List","items":[
	  {"metadata":{"name":"ours"},"spec":{"containers":[{"name":"connector","image":"reg.internal/solace/solace-pubsub-connector-ibmmq:2.14.1"}]},"status":{"phase":"Running"}},
	  {"metadata":{"name":"theirs"},"spec":{"containers":[{"name":"app","image":"nginx:1.27"}]},"status":{"phase":"Running"}}]}`
	insts, err := ParsePods(doc, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(insts) != 2 || insts[0].Name != "ours" || insts[1].Name != "theirs" {
		t.Fatalf("the parse keeps every pod it is given, in order, got %+v", insts)
	}
	empty, err := ParsePods(`{"apiVersion":"v1","kind":"List","items":[]}`, now)
	if err != nil || len(empty) != 0 {
		t.Errorf("a Find that matched nothing is an empty report, got %+v, %v", empty, err)
	}
}

func TestParsePodsErrorsAndSkips(t *testing.T) {
	if _, err := ParsePods("", now); err == nil {
		t.Error("an empty response is an error, not an empty report")
	}
	if _, err := ParsePods("not json", now); err == nil {
		t.Error("an undecodable response is an error")
	}
	// One unreadable item in a list is skipped so the rest of the report
	// survives -- skip the item, not the run.
	doc := `{"items":[ "not-an-object", {"metadata":{"name":"pod-a"},"status":{"phase":"Running"}} ]}`
	insts, err := ParsePods(doc, now)
	if err != nil {
		t.Fatalf("one bad item must not fail the parse: %v", err)
	}
	if len(insts) != 1 || insts[0].Name != "pod-a" {
		t.Errorf("got %+v", insts)
	}
}

func TestParseDeploymentAndService(t *testing.T) {
	dep := `{"kind":"Deployment","metadata":{"name":"solmq-connector"},"spec":{"replicas":2},
	  "status":{"readyReplicas":1,"updatedReplicas":1,"availableReplicas":2}}`
	w, err := ParseDeployment(dep)
	if err != nil {
		t.Fatalf("ParseDeployment: %v", err)
	}
	if w.Desired != 2 || w.Ready != 1 || w.UpToDate != 1 || w.Available != 2 {
		t.Errorf("counts = %+v", w)
	}

	// replicas omitted means one, the API's own default.
	w2, err := ParseDeployment(`{"kind":"Deployment","metadata":{"name":"x"},"spec":{},"status":{}}`)
	if err != nil {
		t.Fatal(err)
	}
	if w2.Desired != 1 {
		t.Errorf("desired = %d, want the API default of 1", w2.Desired)
	}

	svc := `{"kind":"Service","metadata":{"name":"solmq-connector"},"spec":{"ports":[{"port":8090},{"port":9090,"protocol":"UDP"}]}}`
	merged, err := MergeService(w, svc)
	if err != nil {
		t.Fatalf("MergeService: %v", err)
	}
	if merged.Deployment != "solmq-connector" {
		t.Error("merging a service must not lose the deployment counts")
	}
	if got := strings.Join(merged.ServicePorts, ","); got != "8090/TCP,9090/UDP" {
		t.Errorf("ports = %q (an omitted protocol is TCP, the API default)", got)
	}

	// A service read without a readable deployment still reports.
	only, err := MergeService(nil, svc)
	if err != nil || only == nil || only.Service != "solmq-connector" {
		t.Errorf("service-only workload = %+v, err %v", only, err)
	}
	if _, err := MergeService(w, "nope"); err == nil {
		t.Error("an undecodable service document is an error")
	}
}

func TestObjectExists(t *testing.T) {
	cases := []struct {
		name       string
		doc        string
		wantOK     bool
		wantStatus string
	}{
		{"secret", `{"kind":"Secret","metadata":{"name":"s"}}`, true, "present"},
		// A claim's phase says more than "present", and is the only status here
		// that can be bad while the object exists.
		{"bound claim", `{"kind":"PersistentVolumeClaim","status":{"phase":"Bound"}}`, true, "Bound"},
		{"pending claim", `{"kind":"PersistentVolumeClaim","status":{"phase":"Pending"}}`, true, "Pending"},
		{"not a document", `oops`, false, ""},
		{"empty", ``, false, ""},
	}
	for _, c := range cases {
		ok, status := ObjectExists(c.doc)
		if ok != c.wantOK || status != c.wantStatus {
			t.Errorf("%s: got (%v, %q), want (%v, %q)", c.name, ok, status, c.wantOK, c.wantStatus)
		}
	}
}

func TestSecretDataKeys(t *testing.T) {
	keys, ok := SecretDataKeys(`{"kind":"Secret","data":{"keystore.p12":"QUJD","truststore.p12":"REVG"}}`)
	if !ok || len(keys) != 2 || !keys["keystore.p12"] || !keys["truststore.p12"] {
		t.Errorf("keys = %v, ok %v", keys, ok)
	}
	if keys, ok := SecretDataKeys(`{"kind":"Secret"}`); !ok || len(keys) != 0 {
		t.Errorf("a Secret with no data has no keys: %v, %v", keys, ok)
	}
	for _, doc := range []string{`{"kind":"ConfigMap","data":{"a":"b"}}`, `oops`, ``} {
		if _, ok := SecretDataKeys(doc); ok {
			t.Errorf("%q is not a Secret", doc)
		}
	}
}

func TestApplyTop(t *testing.T) {
	insts := []Instance{
		{Name: "pod-a", Container: &Container{CPU: &Resource{Limit: "1"}, Memory: &Resource{Limit: "1Gi"}}},
		{Name: "pod-b", Container: &Container{}},
		{Name: "pod-none", Container: &Container{}},
	}
	// --containers rows: pod, container, cpu, memory. A sidecar row for the same
	// pod must not win over the connector's.
	rows := []kube.TopRow{
		{Pod: "pod-a", Container: "sidecar", CPU: "900m", Memory: "900Mi"},
		{Pod: "pod-a", Container: "connector", CPU: "120m", Memory: "512Mi"},
		{Pod: "pod-b", Container: "connector", CPU: "50m", Memory: "64Mi"},
	}
	ApplyTop(insts, "", rows)

	a := insts[0].Container
	if a.CPU.Used != "120m" || a.CPU.Percent != "12%" {
		t.Errorf("pod-a cpu = %+v, want the connector row plus a percentage of its limit", a.CPU)
	}
	if a.Memory.Used != "512Mi" || a.Memory.Percent != "50%" {
		t.Errorf("pod-a memory = %+v", a.Memory)
	}
	// A pod with no limits still reports usage, just without a percentage.
	b := insts[1].Container
	if b.CPU == nil || b.CPU.Used != "50m" || b.CPU.Percent != "" {
		t.Errorf("pod-b cpu = %+v", b.CPU)
	}
	// A pod the metrics API said nothing about keeps no usage at all.
	if insts[2].Container.CPU != nil {
		t.Errorf("pod-none should have no usage, got %+v", insts[2].Container.CPU)
	}
}

// TestApplyTopTouchesOnlyTheNamespaceItWasGiven covers --all across namespaces:
// each kube.Client.Top call answers one namespace, and a pod name two namespaces
// share must take its usage from its own namespace's call.
func TestApplyTopTouchesOnlyTheNamespaceItWasGiven(t *testing.T) {
	insts := []Instance{
		{Name: "pod-a", Namespace: "prod", Container: &Container{}},
		{Name: "pod-a", Namespace: "dev", Container: &Container{}},
	}
	ApplyTop(insts, "prod", []kube.TopRow{{Pod: "pod-a", Container: "connector", CPU: "120m", Memory: "512Mi"}})
	if insts[0].Container.CPU == nil || insts[0].Container.CPU.Used != "120m" {
		t.Errorf("the prod pod should carry the prod sample, got %+v", insts[0].Container.CPU)
	}
	if insts[1].Container.CPU != nil || insts[1].Container.Memory != nil {
		t.Errorf("the dev pod must not take the prod sample, got %+v", insts[1].Container)
	}
	ApplyTop(insts, "dev", []kube.TopRow{{Pod: "pod-a", Container: "connector", CPU: "7m", Memory: "64Mi"}})
	if insts[1].Container.CPU == nil || insts[1].Container.CPU.Used != "7m" || insts[0].Container.CPU.Used != "120m" {
		t.Errorf("each namespace keeps its own sample, got prod %+v dev %+v", insts[0].Container.CPU, insts[1].Container.CPU)
	}
}

// ---- docker / podman ---------------------------------------------------------

const dockerInspectJSON = `[
  {
    "Name": "/solmq-connector",
    "Created": "2026-08-18T04:10:00Z",
    "State": {
      "Status": "running", "Running": true, "ExitCode": 0,
      "StartedAt": "2026-08-18T04:12:07Z",
      "Health": {"Status": "healthy"}
    },
    "RestartCount": 0,
    "Image": "sha256:localimageid",
    "Config": {
      "Image": "solace/solace-pubsub-connector-ibmmq:2.14.1",
      "Labels": {"com.docker.compose.project": "eg"}
    },
    "HostConfig": {"NanoCpus": 1000000000, "Memory": 1073741824},
    "Mounts": [
      {"Type": "bind", "Source": "/srv/solmq/application.yml", "Destination": "/app/external/spring/config/application.yml"},
      {"Type": "volume", "Name": "solmq-libs", "Destination": "/app/external/libs"}
    ],
    "NetworkSettings": {"Networks": {"eg_default": {}}}
  }
]`

func TestParseInspectDocker(t *testing.T) {
	insts, err := parseInspect(dockerInspectJSON)
	if err != nil {
		t.Fatalf("InstancesFromInspect: %v", err)
	}
	if len(insts) != 1 {
		t.Fatalf("got %d instances", len(insts))
	}
	inst := insts[0]
	// docker prefixes a container name with a slash; podman does not.
	if inst.Name != "solmq-connector" {
		t.Errorf("name = %q, want the slash stripped", inst.Name)
	}
	// The compose project comes off the container's own label, in the same call
	// that answered everything else.
	if inst.Group != "eg" {
		t.Errorf("group = %q, want the compose project", inst.Group)
	}
	c := inst.Container
	if c.State != StateRunning || c.Health != "healthy" {
		t.Errorf("state = %q, health = %q", c.State, c.Health)
	}
	// Readiness is a kubernetes concept; docker has none.
	if c.Ready != NotApplicable {
		t.Errorf("ready = %q, want %q", c.Ready, NotApplicable)
	}
	if c.Image != "solace/solace-pubsub-connector-ibmmq:2.14.1" {
		t.Errorf("image = %q, want the configured reference rather than the local id", c.Image)
	}
	if c.CPU == nil || c.CPU.Limit != "1 cpu" {
		t.Errorf("cpu ceiling = %+v, want the nanocpu quota named with its unit", c.CPU)
	}
	if c.Memory == nil || c.Memory.Limit != "1Gi" {
		t.Errorf("memory ceiling = %+v", c.Memory)
	}
	if c.Age != "3d7h" {
		t.Errorf("age = %q", c.Age)
	}
	kinds := map[string]string{}
	for _, comp := range c.Components {
		kinds[comp.Kind+"/"+comp.Name] = comp.Status
	}
	for _, want := range []string{"bind//srv/solmq/application.yml", "volume/solmq-libs", "network/eg_default"} {
		if kinds[want] != "attached" {
			t.Errorf("component %q = %q, want attached (it exists by definition)", want, kinds[want])
		}
	}
}

func TestParseInspectStatesAndHealthSpellings(t *testing.T) {
	cases := []struct {
		name        string
		doc         string
		wantState   string
		wantHealth  string
		wantReason  string
		wantExitSet bool
	}{
		{
			name:        "exited with a code",
			doc:         `[{"Name":"c","State":{"Status":"exited","ExitCode":1},"Config":{"Image":"i"}}]`,
			wantState:   StateExited,
			wantHealth:  NotApplicable,
			wantExitSet: true,
		},
		{
			name:        "oom killed",
			doc:         `[{"Name":"c","State":{"Status":"exited","ExitCode":137,"OOMKilled":true},"Config":{"Image":"i"}}]`,
			wantState:   StateExited,
			wantHealth:  NotApplicable,
			wantReason:  "OOMKilled",
			wantExitSet: true,
		},
		{"restarting", `[{"Name":"c","State":{"Status":"restarting"},"Config":{"Image":"i"}}]`, StateRestarting, NotApplicable, "", false},
		{"paused", `[{"Name":"c","State":{"Status":"paused"},"Config":{"Image":"i"}}]`, StatePaused, NotApplicable, "", false},
		{"created has not started", `[{"Name":"c","State":{"Status":"created"},"Config":{"Image":"i"}}]`, StateWaiting, NotApplicable, "", false},
		// A clean stop reports no code: "exited" already says it stopped, and
		// "exited (exit code 0)" would be noise in the column meant for a
		// diagnosis.
		{"podman stopped cleanly", `[{"Name":"c","State":{"Status":"stopped","ExitCode":0},"Config":{"Image":"i"}}]`, StateExited, NotApplicable, "", false},
		{"a status this tool has not seen", `[{"Name":"c","State":{"Status":"wat"},"Config":{"Image":"i"}}]`, StateUnknown, NotApplicable, "", false},
		// podman has spelled the healthcheck block both ways across versions.
		{"podman healthcheck key", `[{"Name":"c","State":{"Status":"running","Healthcheck":{"Status":"starting"}},"Config":{"Image":"i"}}]`, StateRunning, "starting", "", false},
		// Current podman uses docker's spelling and nests a Log beside the
		// status, which is where the --health verdict the quadlet HealthCmd
		// prints ends up. This is what a unit this tool generates now reports,
		// so it is the case that matters most.
		{"podman health key with a log", `[{"Name":"c","State":{"Status":"running","Health":{"Status":"healthy","FailingStreak":0,"Log":[{"ExitCode":0,"Output":"UP\n"}]}},"Config":{"Image":"i"}}]`, StateRunning, "healthy", "", false},
		{"unhealthy is reported as the engine spells it", `[{"Name":"c","State":{"Status":"running","Health":{"Status":"unhealthy","FailingStreak":3}},"Config":{"Image":"i"}}]`, StateRunning, "unhealthy", "", false},
		// An engine that carries the key but has not run the check yet says
		// nothing, which must not read as a verdict.
		{"health block with an empty status", `[{"Name":"c","State":{"Status":"running","Health":{"Status":""}},"Config":{"Image":"i"}}]`, StateRunning, NotApplicable, "", false},
		// A container created before this tool emitted a healthcheck, or one
		// whose artifact declares none, still has to report something.
		{"no healthcheck at all", `[{"Name":"c","State":{"Status":"running"},"Config":{"Image":"i"}}]`, StateRunning, NotApplicable, "", false},
	}
	for _, c := range cases {
		insts, err := parseInspect(c.doc)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := insts[0].Container
		if got.State != c.wantState {
			t.Errorf("%s: state = %q, want %q", c.name, got.State, c.wantState)
		}
		if got.Health != c.wantHealth {
			t.Errorf("%s: health = %q, want %q", c.name, got.Health, c.wantHealth)
		}
		if got.Reason != c.wantReason {
			t.Errorf("%s: reason = %q, want %q", c.name, got.Reason, c.wantReason)
		}
		if (got.ExitCode != nil) != c.wantExitSet {
			t.Errorf("%s: exit code set = %v, want %v", c.name, got.ExitCode != nil, c.wantExitSet)
		}
	}
}

// TestParseInspectFilterAndErrors: the --all filter and the decode errors are the
// module's (containercli.Client.Find and Inspect), so what is left here is that
// InstancesFromInspect reports every container it is given, in order.
func TestParseInspectFilterAndErrors(t *testing.T) {
	doc := `[{"Name":"/ours","State":{"Status":"running"},"Config":{"Image":"solace/solace-pubsub-connector-ibmmq:2.14.1"}},
	         {"Name":"/theirs","State":{"Status":"running"},"Config":{"Image":"redis:7"}}]`
	insts, err := parseInspect(doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(insts) != 2 || insts[0].Name != "ours" || insts[1].Name != "theirs" {
		t.Errorf("got %+v", insts)
	}
	if got := InstancesFromInspect(nil, now); len(got) != 0 {
		t.Errorf("no containers is no instances, got %+v", got)
	}
}

func TestParseImageDigest(t *testing.T) {
	img := inspect.Image{RepoDigests: []string{"solace/x@sha256:9f2a1c", "solace/x@sha256:other"}}
	if got := ImageDigest(img); got != "sha256:9f2a1c" {
		t.Errorf("got %q, want the first repo digest", got)
	}
	// An image built locally and never pushed carries none, which is not an
	// error: the digest line is simply left out.
	if got := ImageDigest(inspect.Image{}); got != "" {
		t.Errorf("got %q, want empty", got)
	}
	if got := ImageDigest(inspect.Image{RepoDigests: []string{"no-digest-here"}}); got != "" {
		t.Errorf("got %q, want empty", got)
	}
}

func TestApplyStats(t *testing.T) {
	insts := []Instance{
		{Name: "solmq-connector", Container: &Container{CPU: &Resource{Limit: "1 cpu"}, Memory: &Resource{Limit: "1Gi"}}},
		{Name: "unsampled", Container: &Container{}},
	}
	// The rows containercli.Client.Stats read from the template both engines render.
	rows := []containercli.StatRow{{Name: "solmq-connector", CPUPerc: "0.15%", MemUsage: "512MiB / 1GiB", MemPerc: "50.00%"}}
	ApplyStats(insts, rows)

	c := insts[0].Container
	if c.CPU.Used != "0.15%" || c.CPU.Limit != "1 cpu" {
		t.Errorf("cpu = %+v, want the engine's percentage against the recorded quota", c.CPU)
	}
	// The engine's own memory string already carries both sides, so it is kept
	// whole rather than re-spelled -- and its percentage is the engine's.
	if c.Memory.Used != "512MiB / 1GiB" || c.Memory.Limit != "" || c.Memory.Percent != "50.00%" {
		t.Errorf("memory = %+v", c.Memory)
	}
	if insts[1].Container.CPU != nil {
		t.Errorf("a container with no sample keeps no usage, got %+v", insts[1].Container.CPU)
	}
}

// Everything the engine supplies is printed in the report, about a container
// this tool did not necessarily create, so a terminal escape inside any of it is
// dropped at the parse boundary.
func TestParseInspectDropsControlCharacters(t *testing.T) {
	doc := `[{"Name":"/ev\u001b[31mil","Created":"2025-01-01T00:00:00Z",
	  "State":{"Status":"running","Error":"bo\u0007om\u009b","Healthcheck":{"Status":"un\u001bhealthy"}},
	  "Config":{"Image":"solace/solace-pubsub-connector-ibmmq:\u001b2","Labels":{"com.docker.compose.project":"p\u001brj"}},
	  "Mounts":[{"Type":"bind","Source":"/srv/\u001bx","Destination":"/app/\u0007y"},{"Type":"volume","Name":"v\u001bol","Destination":"/d"}],
	  "NetworkSettings":{"Networks":{"net\u001bw":{}}},
	  "Secrets":[{"Name":"sec\u001bret"}]}]`
	insts, err := parseInspect(doc)
	if err != nil {
		t.Fatal(err)
	}
	inst := insts[0]
	c := inst.Container
	if inst.Name != "ev[31mil" || inst.Group != "prj" || c.Reason != "boom" || c.Health != "unhealthy" ||
		c.Image != "solace/solace-pubsub-connector-ibmmq:2" {
		t.Errorf("name=%q group=%q reason=%q health=%q image=%q", inst.Name, inst.Group, c.Reason, c.Health, c.Image)
	}
	got := map[string]string{}
	for _, comp := range c.Components {
		got[comp.Kind+"/"+comp.Name] = comp.Detail
	}
	for _, want := range []string{"bind//srv/x", "volume/vol", "network/netw", "secret/secret"} {
		if _, ok := got[want]; !ok {
			t.Errorf("component %q missing from %v", want, got)
		}
	}
	if got["bind//srv/x"] != "/app/y" {
		t.Errorf("mount destination = %q, want the control character dropped", got["bind//srv/x"])
	}
}

// ---- the in-container script's report ----------------------------------------

// scriptOutput is what the generated script prints on a healthy active
// instance at the details level, including the stderr note that arrives on the
// same combined stream.
const scriptOutput = `leader-election mode: active_standby
leader-election state: active
health: UP
health components:
  solace: UP
  ibmmq: UP
uptime: 3d 4h 31m
version: 2.14.1
java: openjdk 17.0.9
config: /app/external/spring/config/application.yml
heap: 432013312 of 1073741824
workflows:
   0: running
  10: stopped
status: workflows is not in the exposure list
`

func TestParseApplication(t *testing.T) {
	app := ParseApplication(scriptOutput)
	if app.LeaderElectionMode != "active_standby" || app.LeaderElectionState != "active" {
		t.Errorf("leader election = %q/%q", app.LeaderElectionMode, app.LeaderElectionState)
	}
	if app.Health != "UP" || app.HealthDetail != "" {
		t.Errorf("health = %q, detail = %q", app.Health, app.HealthDetail)
	}
	if len(app.HealthComponents) != 2 || app.HealthComponents[0] != (NameStatus{"solace", "UP"}) {
		t.Errorf("health components = %+v", app.HealthComponents)
	}
	if app.Uptime != "3d 4h 31m" || app.Version != "2.14.1" || app.Java != "openjdk 17.0.9" {
		t.Errorf("enrichment = %q / %q / %q", app.Uptime, app.Version, app.Java)
	}
	if app.Config != "/app/external/spring/config/application.yml" {
		t.Errorf("config = %q", app.Config)
	}
	// The script hands over raw bytes on purpose (busybox cannot do the
	// arithmetic safely); the rendering happens out here.
	if app.Heap == nil || app.Heap.Used != "412Mi" || app.Heap.Limit != "1Gi" || app.Heap.Percent != "40%" {
		t.Errorf("heap = %+v", app.Heap)
	}
	if len(app.Workflows) != 2 || app.Workflows[0].ID != "0" || app.Workflows[0].State != "running" ||
		app.Workflows[1].ID != "10" || app.Workflows[1].State != "stopped" {
		t.Errorf("workflows = %+v", app.Workflows)
	}
	// An older script sends no health document, so nothing is judged: no
	// connections, no verdict, and no failure on the instance's account.
	if app.Connections != nil || app.Workflows[0].Degraded != nil || app.Workflows[0].Health != "" || app.NotConnected() {
		t.Errorf("without a health document nothing may be judged: %+v", app)
	}
	if len(app.Notes) != 1 || !strings.Contains(app.Notes[0], "exposure list") {
		t.Errorf("notes = %+v", app.Notes)
	}
}

func TestParseApplicationKeepsWhatItDoesNotRecognise(t *testing.T) {
	// An instance carrying a newer script must still report everything it
	// printed: an unknown line is kept as a note, never dropped.
	app := ParseApplication("leader-election state: standby\nsomething-new: 42\n")
	if app.LeaderElectionState != "standby" {
		t.Errorf("state = %q", app.LeaderElectionState)
	}
	if len(app.Notes) != 1 || app.Notes[0] != "something-new: 42" {
		t.Errorf("notes = %+v, want the unrecognised line kept verbatim", app.Notes)
	}
}

func TestParseApplicationHealthDetailAndBareHeap(t *testing.T) {
	app := ParseApplication("health: DOWN\nhealth-detail: {\"status\":\"DOWN\"}\nheap: 432013312\n")
	if app.Health != "DOWN" {
		t.Errorf("health = %q", app.Health)
	}
	// health-detail must not be swallowed by the health prefix that starts the
	// same way.
	if app.HealthDetail != `{"status":"DOWN"}` {
		t.Errorf("detail = %q", app.HealthDetail)
	}
	// An unbounded heap reports no maximum, so there is no percentage to state.
	if app.Heap == nil || app.Heap.Used != "412Mi" || app.Heap.Limit != "" || app.Heap.Percent != "" {
		t.Errorf("heap = %+v", app.Heap)
	}
}

func TestParseApplicationCRLFAndBlankLines(t *testing.T) {
	app := ParseApplication("leader-election mode: standalone\r\n\r\nworkflows:\r\n   0: running\r\n")
	if app.LeaderElectionMode != "standalone" {
		t.Errorf("mode = %q", app.LeaderElectionMode)
	}
	if len(app.Workflows) != 1 || app.Workflows[0].State != "running" {
		t.Errorf("workflows = %+v", app.Workflows)
	}
}

func TestParseApplicationIndentedLineWithNoBlockIsANote(t *testing.T) {
	app := ParseApplication("  stray: value\n")
	if len(app.Notes) != 1 || app.Notes[0] != "stray: value" {
		t.Errorf("notes = %+v", app.Notes)
	}
	if len(app.Workflows) != 0 {
		t.Errorf("nothing should be read as a workflow: %+v", app.Workflows)
	}
}

// connectorHealthReconnecting is a health document in the shape the
// connector's documentation and a published capture give it: a binders
// composite with one component per configured binder, the Solace binder
// nesting its consumer bindings and their flows, and the per-workflow
// indicator. The MQ binder is reconnecting; everything else is UP.
const connectorHealthReconnecting = `{"status":"RECONNECTING","components":{` +
	`"binders":{"status":"RECONNECTING","components":{` +
	`"mq-conn-1":{"status":"RECONNECTING","details":{"error":"JMSWMQ0018: Failed to connect to queue manager 'QM1'\nnested exception is com.ibm.mq.MQException"}},` +
	`"prod-solace":{"status":"UP","details":{"bindings":{"input-1":{"status":"UP","details":{"flows":{"flow-0":{"status":"UP"}}}}}}},` +
	`"mq-archive":{"status":"UP"},"sol-conn-1":{"status":"UP"}}},` +
	`"diskSpace":{"status":"UP"},"ping":{"status":"UP"},` +
	`"workflows":{"status":"UP","components":{"0":{"status":"UP"},"1":{"status":"UP"},"2":{"status":"UP"},"3":{"status":"UP"}}}}}`

// goldenBindingLines is what the script prints for testdata/golden's config,
// plus the line it prints for a binder: key found outside any binding.
const goldenBindingLines = "binding: input-0 mq-conn-1\nbinding: output-0 prod-solace\n" +
	"binding: input-1 prod-solace\nbinding: output-1 mq-conn-1\n" +
	"binding: input-2 mq-archive\nbinding: output-2 prod-solace\n" +
	"binding: input-3 mq-conn-1\nbinding: output-3 sol-conn-1\n" +
	"binding:  stray-binder\n"

// rawScriptOutput is the script's report under --raw for one health document,
// with the given binding lines and every workflow in one state.
func rawScriptOutput(health, bindings, state string) string {
	return "leader-election mode: active_standby\nleader-election state: active\nhealth: UP\n" +
		"health-json: " + health + "\n" + bindings +
		"workflows:\n  0: " + state + "\n  1: " + state + "\n  2: " + state + "\n  3: " + state + "\n"
}

// degradedOf lists each workflow's verdict as "id=name:status,...", so a case
// states the whole outcome in one line.
func degradedOf(app *Application) []string {
	var out []string
	for _, w := range app.Workflows {
		parts := make([]string, 0, len(w.Degraded))
		for _, d := range w.Degraded {
			parts = append(parts, d.Name+":"+d.Status)
		}
		out = append(out, w.ID+"="+strings.Join(parts, ","))
	}
	return out
}

// TestParseApplicationJudgesEachRunningWorkflowByItsConnections covers the
// case the connection verdict exists for: a workflow reads running while the
// MQ binder it rides on is reconnecting. Only the workflows mapped to that
// binder are marked, the binders are listed in name order with the first line
// of their error, and the raw lines never surface as notes.
func TestParseApplicationJudgesEachRunningWorkflowByItsConnections(t *testing.T) {
	app := ParseApplication(rawScriptOutput(connectorHealthReconnecting, goldenBindingLines, "running"))

	want := []Connection{
		{Name: "mq-archive", Status: "UP"},
		{Name: "mq-conn-1", Status: "RECONNECTING", Error: "JMSWMQ0018: Failed to connect to queue manager 'QM1'"},
		{Name: "prod-solace", Status: "UP"},
		{Name: "sol-conn-1", Status: "UP"},
	}
	if !reflect.DeepEqual(app.Connections, want) {
		t.Errorf("connections = %+v\nwant %+v", app.Connections, want)
	}
	if got, want := degradedOf(app), []string{"0=mq-conn-1:RECONNECTING", "1=mq-conn-1:RECONNECTING", "2=", "3=mq-conn-1:RECONNECTING"}; !reflect.DeepEqual(got, want) {
		t.Errorf("verdicts = %q, want %q", got, want)
	}
	for _, w := range app.Workflows {
		if w.Health != "UP" {
			t.Errorf("workflow %s health = %q, want the connector's own UP", w.ID, w.Health)
		}
	}
	if !app.NotConnected() {
		t.Error("a running workflow on a reconnecting binder must count as not connected")
	}
	if len(app.Notes) != 0 {
		t.Errorf("the raw lines are input, not notes: %q", app.Notes)
	}
}

// TestParseApplicationConnectionVerdicts covers every source of the verdict and
// the cases that must not raise one.
func TestParseApplicationConnectionVerdicts(t *testing.T) {
	allUp := strings.Replace(connectorHealthReconnecting, `"mq-conn-1":{"status":"RECONNECTING"`, `"mq-conn-1":{"status":"UP"`, 1)
	cases := []struct {
		name     string
		health   string
		bindings string
		state    string
		want     []string
		failed   bool
	}{
		{"every connection up", allUp, goldenBindingLines, "running",
			[]string{"0=", "1=", "2=", "3="}, false},
		{"the connector's own workflow health down",
			strings.Replace(allUp, `"0":{"status":"UP"}`, `"0":{"status":"DOWN","details":{"error":"binding failed"}}`, 1),
			goldenBindingLines, "running",
			[]string{"0=health:DOWN", "1=", "2=", "3="}, true},
		{"a binding down under a binder that is up",
			strings.Replace(allUp, `"input-1":{"status":"UP"`, `"input-1":{"status":"DOWN"`, 1),
			goldenBindingLines, "running",
			[]string{"0=", "1=input-1:DOWN", "2=", "3="}, true},
		{"a stopped workflow is never judged", connectorHealthReconnecting, goldenBindingLines, "stopped",
			[]string{"0=", "1=", "2=", "3="}, false},
		// No config pairs at all: input-1 is placed on prod-solace by the
		// health tree, and every other binding is judged against every binder,
		// so the down binder cannot leave a workflow looking connected.
		{"an unmapped binding is judged against every binder", connectorHealthReconnecting, "", "running",
			[]string{"0=mq-conn-1:RECONNECTING", "1=mq-conn-1:RECONNECTING", "2=mq-conn-1:RECONNECTING", "3=mq-conn-1:RECONNECTING"}, true},
		{"a binder the document does not mention is unknown, not down", allUp,
			"binding: input-0 mq-gone\nbinding: output-0 mq-gone\n", "running",
			[]string{"0=", "1=", "2=", "3="}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			app := ParseApplication(rawScriptOutput(c.health, c.bindings, c.state))
			if got := degradedOf(app); !reflect.DeepEqual(got, c.want) {
				t.Errorf("verdicts = %q, want %q", got, c.want)
			}
			if app.NotConnected() != c.failed {
				t.Errorf("NotConnected = %v, want %v", app.NotConnected(), c.failed)
			}
		})
	}
}

// TestParseApplicationKeepsTheHealthDocument covers the document status --raw
// prints: the script's health-json line when it sent one, an older script's
// health-detail line otherwise, and never anything that is not JSON.
func TestParseApplicationKeepsTheHealthDocument(t *testing.T) {
	raw := ParseApplication(rawScriptOutput(connectorHealthReconnecting, goldenBindingLines, "running"))
	if string(raw.HealthDocument) != connectorHealthReconnecting {
		t.Errorf("document = %s, want the health-json line verbatim", raw.HealthDocument)
	}
	old := ParseApplication("health: DOWN\nhealth-detail: {\"status\":\"DOWN\"}\n")
	if string(old.HealthDocument) != `{"status":"DOWN"}` {
		t.Errorf("document = %s, want an older script's health-detail", old.HealthDocument)
	}
	if bad := ParseApplication("health: DOWN\nhealth-detail: not json\n"); bad.HealthDocument != nil {
		t.Errorf("a detail that is not JSON must not become the document: %s", bad.HealthDocument)
	}
	if up := ParseApplication(scriptOutput); up.HealthDocument != nil {
		t.Errorf("an older script's healthy report carries no document: %s", up.HealthDocument)
	}
}

// TestParseApplicationUnreadableHealthDocumentIsANote covers a document the
// parse cannot read: said once as a note, and nothing judged on its account.
func TestParseApplicationUnreadableHealthDocumentIsANote(t *testing.T) {
	app := ParseApplication(rawScriptOutput(`{"status":"UP","components":`, goldenBindingLines, "running"))
	if len(app.Notes) != 1 || !strings.Contains(app.Notes[0], "could not be read for connection status") {
		t.Errorf("notes = %q, want one note saying the document was unreadable", app.Notes)
	}
	if app.Connections != nil || app.NotConnected() || app.HealthDocument != nil {
		t.Errorf("an unreadable document must judge nothing and is not kept: %+v", app)
	}
}
