package deploy

import (
	"encoding/base64"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/envblock"
	"github.com/hafio/go-deploy-utility/kube"
	"github.com/hafio/go-deploy-utility/kube/nsgate"
	"gopkg.in/yaml.v3"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/consolidate"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusscript"
)

func baseKube() *spec.Kubernetes {
	replicas := 1
	return &spec.Kubernetes{
		Kubernetes: envblock.Kubernetes{Name: "solmq", Namespace: "ns"},
		Replicas:   &replicas,
		Resources:  spec.KubeResources{KubeResources: envblock.KubeResources{Memory: "1Gi"}, CPU: "1"},
		Service:    envblock.Service{Ports: []envblock.ServicePort{{Name: "management", Port: 8090, TargetPort: 8090}}},
	}
}

// credentialRef is one credential the config references, as the consolidated
// model lists it: what makes the tool build, mount and remove its own
// credentials Secret.
var credentialRef = consolidate.SecretRef{Stable: "SOL_PASSWORD", EnvVar: "SOL_PASSWORD"}

// pullAccount is a top-level image block stating a registry account, the
// material the tool builds the image-pull Secret from.
func pullAccount() *spec.Image {
	img := &spec.Image{}
	img.Name, img.Tag = "solace/solace-pubsub-connector-ibmmq", "2.13.0"
	img.User, img.PassEnv = "svc-puller", "REGISTRY_PASSWORD"
	return img
}

// connectorImage is the top-level image block every render fixture runs: the
// connector image, with no registry account.
func connectorImage() *spec.Image {
	img := &spec.Image{}
	img.Name, img.Tag = "img", "1"
	return img
}

// one builds a connector instance (the common test-fixture case): the
// application.yml, the status script and the model.
func one(appYAML string, m *consolidate.Model) Instance {
	return Instance{AppYAML: appYAML, StatusScript: "#!/bin/sh\necho status\n", Model: m}
}

// input is the common render input: k with the fixture image, the UTC
// timezone, default Defaults and inst.
func input(k *spec.Kubernetes, inst Instance) Input {
	return Input{Kube: k, Image: connectorImage(), Timezone: "UTC", Defaults: &spec.Defaults{}, Instance: inst}
}

// plainInput is input for k with an empty model: no credential, no store and no
// MQ TLS.
func plainInput(k *spec.Kubernetes) Input {
	return input(k, one("x: 1\n", &consolidate.Model{}))
}

// fullFixtureInput builds the everything-on fixture shared by TestRenderFull
// and TestRenderFull_ExactDocument so the two cannot drift. The resolved
// credential is what makes the tool build its credentials Secret (no existing
// one is named), and the model's reference to it is what mounts its key.
func fullFixtureInput() Input {
	k := baseKube()
	m := &consolidate.Model{
		MQTLS:   true,
		Secrets: []consolidate.SecretRef{{Stable: "A", EnvVar: "A"}},
		Stores:  []consolidate.StoreUse{{Name: "mq-ca", File: "./mq-ca.p12", Trusted: true}},
	}
	return Input{
		Kube:     k,
		Image:    connectorImage(),
		Timezone: "UTC",
		Defaults: &spec.Defaults{},
		Version:  "1.2.3",
		CredKVs:  []KV{{Key: "A", Val: `sec"ret`}},
		Stores:   []StoreFile{{Name: "mq-ca", Data: []byte("ABC")}},
		Instance: one("spring:\n  x: 1\n\n  y: 2\n", m),
	}
}

// mustRender is Render for an input the module takes, as every fixture here
// is; a refusal fails the test.
func mustRender(t *testing.T, in Input) string {
	t.Helper()
	out, err := Render(in)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	return out
}

// mustRefs is Refs in the namespace ns for objects of kinds the set holds; a
// refusal fails the test.
func mustRefs(t *testing.T, objects []nsgate.Object, pv string) string {
	t.Helper()
	out, err := Refs("ns", objects, pv)
	if err != nil {
		t.Fatalf("Refs: %v", err)
	}
	return out
}

// projectedVolume is the head of a projected Secret volume among the pod's
// volumes, up to its sources.
func projectedVolume(name string) string {
	return "      - name: \"" + name + "\"\n        projected:\n          defaultMode: 0400\n          sources:\n"
}

// projectedSource is one Secret a projected volume takes items from.
func projectedSource(secret string, items ...string) string {
	return "          - secret:\n              name: \"" + secret + "\"\n              items:\n" + strings.Join(items, "")
}

// projectedItem is one key of a projected Secret and the file it is mounted as.
func projectedItem(key, path string) string {
	return "              - key: \"" + key + "\"\n                path: \"" + path + "\"\n"
}

// readOnlyMount is the connector's read-only mount of a volume at dir.
func readOnlyMount(volume, dir string) string {
	return "        - name: \"" + volume + "\"\n          mountPath: \"" + dir + "\"\n          readOnly: true\n"
}

// configKey is the text held under key in the rendered config Secret: its
// base64 value, decoded.
func configKey(t *testing.T, out, key string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^  "` + regexp.QuoteMeta(key) + `": "([A-Za-z0-9+/=]*)"$`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no key %q in a Secret of:\n%s", key, out)
	}
	raw, err := base64.StdEncoding.DecodeString(m[1])
	if err != nil {
		t.Fatalf("key %q is not base64: %v", key, err)
	}
	return string(raw)
}

func TestRenderFull(t *testing.T) {
	out := mustRender(t, fullFixtureInput())
	for _, w := range []string{
		"kind: Secret", `name: "solmq-config"`, `"application.yml": "c3ByaW5nOgogIHg6IDEKCiAgeTogMgo="`,
		`"status": "IyEvYmluL3NoCmVjaG8gc3RhdHVzCg=="`,
		"kind: Secret", `name: "solmq-credentials"`, `"A": "c2VjInJldA=="`,
		`name: "solmq-stores"`, `"mq-ca": "QUJD"`,
		"kind: Deployment", "automountServiceAccountToken: false", `name: "JAVA_TOOL_OPTIONS"`, "useIBMCipherMappings=false",
		`"solace-connector/le-mode": "standalone"`, `"solace-connector/role": "active"`,
		`- name: "secrets"`, `mountPath: "` + SecretsMountPath + `"`, "defaultMode: 0400",
		`mountPath: "/app/external/classpath/truststores"`, "livenessProbe:", "tcpSocket:", "readinessProbe:", "exec:",
		`mountPath: "/app/external/.status-script"`, `subPath: "status"`,
		"requests:", "limits:", `cpu: "1"`, `memory: "1Gi"`,
		"kind: Service", "targetPort: 8090",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q\n---\n%s", w, out)
		}
	}
	if got := configKey(t, out, "application.yml"); !strings.Contains(got, "\n\n") {
		t.Errorf("blank line in app yaml not preserved in its key of the config Secret:\n%q", got)
	}
}

// TestRenderFull_ExactDocument is a full-document exact comparison for the
// TestRenderFull fixture. Unlike the strings.Contains checks above -- which
// pass even if a doc were duplicated, mis-indented, or a field landed in the
// wrong block -- this pins the entire byte-for-byte output.
func TestRenderFull_ExactDocument(t *testing.T) {
	got := mustRender(t, fullFixtureInput())
	if got != wantRenderFull {
		t.Errorf("Render mismatch\n%s", lineDiff(wantRenderFull, got))
	}
}

// wantRenderFull is the byte-for-byte expected output for the
// TestRenderFull_ExactDocument fixture, traced by hand over the module's
// kubernetes renderer and writer: every document carries the five ownership
// labels, the lib annotation of a test build and the fixture's version.
const wantRenderFull = `apiVersion: v1
kind: Namespace
metadata:
  name: "ns"
  labels:
    "app.kubernetes.io/managed-by": "solmq-conn-util"
    "services.solace.com/product": "solmq-conn-util"
    "services.solace.com/solution": "accelerator"
    "services.solace.com/developed-by": "apac-psg"
    "deploy.solace.com/instance": "solmq"
  annotations:
    "deploy.solace.com/lib": "go-deploy-devel"
    "deploy.solace.com/version": "1.2.3"
---
apiVersion: v1
kind: Secret
metadata:
  name: "solmq-config"
  namespace: "ns"
  labels:
    "app.kubernetes.io/managed-by": "solmq-conn-util"
    "services.solace.com/product": "solmq-conn-util"
    "services.solace.com/solution": "accelerator"
    "services.solace.com/developed-by": "apac-psg"
    "deploy.solace.com/instance": "solmq"
  annotations:
    "deploy.solace.com/lib": "go-deploy-devel"
    "deploy.solace.com/version": "1.2.3"
type: Opaque
data:
  "application.yml": "c3ByaW5nOgogIHg6IDEKCiAgeTogMgo="
  "status": "IyEvYmluL3NoCmVjaG8gc3RhdHVzCg=="
---
apiVersion: v1
kind: Secret
metadata:
  name: "solmq-credentials"
  namespace: "ns"
  labels:
    "app.kubernetes.io/managed-by": "solmq-conn-util"
    "services.solace.com/product": "solmq-conn-util"
    "services.solace.com/solution": "accelerator"
    "services.solace.com/developed-by": "apac-psg"
    "deploy.solace.com/instance": "solmq"
  annotations:
    "deploy.solace.com/lib": "go-deploy-devel"
    "deploy.solace.com/version": "1.2.3"
type: Opaque
data:
  "A": "c2VjInJldA=="
---
apiVersion: v1
kind: Secret
metadata:
  name: "solmq-stores"
  namespace: "ns"
  labels:
    "app.kubernetes.io/managed-by": "solmq-conn-util"
    "services.solace.com/product": "solmq-conn-util"
    "services.solace.com/solution": "accelerator"
    "services.solace.com/developed-by": "apac-psg"
    "deploy.solace.com/instance": "solmq"
  annotations:
    "deploy.solace.com/lib": "go-deploy-devel"
    "deploy.solace.com/version": "1.2.3"
type: Opaque
data:
  "mq-ca": "QUJD"
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: "solmq"
  namespace: "ns"
  labels:
    "app.kubernetes.io/managed-by": "solmq-conn-util"
    "services.solace.com/product": "solmq-conn-util"
    "services.solace.com/solution": "accelerator"
    "services.solace.com/developed-by": "apac-psg"
    "deploy.solace.com/instance": "solmq"
  annotations:
    "deploy.solace.com/lib": "go-deploy-devel"
    "deploy.solace.com/version": "1.2.3"
spec:
  replicas: 1
  selector:
    matchLabels:
      "app": "solmq"
  template:
    metadata:
      labels:
        "app": "solmq"
        "solace-connector/le-mode": "standalone"
        "solace-connector/role": "active"
    spec:
      automountServiceAccountToken: false
      securityContext:
        runAsUser: 1000
        fsGroup: 0
        seccompProfile:
          type: RuntimeDefault
      containers:
      - name: "connector"
        image: "img:1"
        securityContext:
          allowPrivilegeEscalation: false
          privileged: false
          capabilities:
            drop:
            - ALL
          readOnlyRootFilesystem: true
          runAsUser: 1000
          runAsGroup: 0
          runAsNonRoot: true
        ports:
        - name: "management"
          containerPort: 8090
        env:
        - name: "TZ"
          value: "UTC"
        - name: "JAVA_TOOL_OPTIONS"
          value: "-Dcom.ibm.mq.cfg.useIBMCipherMappings=false"
        volumeMounts:
        - name: "secrets"
          mountPath: "/app/external/var/secrets"
          readOnly: true
        - name: "stores"
          mountPath: "/app/external/classpath/truststores"
          readOnly: true
        - name: "config"
          mountPath: "/app/external/spring/config/application.yml"
          subPath: "application.yml"
          readOnly: true
        - name: "config"
          mountPath: "/app/external/.status-script"
          subPath: "status"
          readOnly: true
        - name: "tmp"
          mountPath: "/tmp"
        livenessProbe:
          tcpSocket:
            port: 8090
          initialDelaySeconds: 30
          periodSeconds: 15
        readinessProbe:
          exec:
            command:
            - "sh"
            - "/app/external/.status-script"
            - "--health"
          initialDelaySeconds: 15
          periodSeconds: 10
          timeoutSeconds: 5
          failureThreshold: 3
        resources:
          requests:
            cpu: "1"
            memory: "1Gi"
          limits:
            cpu: "1"
            memory: "1Gi"
      volumes:
      - name: "config"
        secret:
          secretName: "solmq-config"
          defaultMode: 0400
      - name: "secrets"
        projected:
          defaultMode: 0400
          sources:
          - secret:
              name: "solmq-credentials"
              items:
              - key: "A"
                path: "A"
      - name: "stores"
        projected:
          defaultMode: 0400
          sources:
          - secret:
              name: "solmq-stores"
              items:
              - key: "mq-ca"
                path: "mq-ca"
      - name: "tmp"
        emptyDir: {}
---
apiVersion: v1
kind: Service
metadata:
  name: "solmq"
  namespace: "ns"
  labels:
    "app.kubernetes.io/managed-by": "solmq-conn-util"
    "services.solace.com/product": "solmq-conn-util"
    "services.solace.com/solution": "accelerator"
    "services.solace.com/developed-by": "apac-psg"
    "deploy.solace.com/instance": "solmq"
  annotations:
    "deploy.solace.com/lib": "go-deploy-devel"
    "deploy.solace.com/version": "1.2.3"
spec:
  type: ClusterIP
  selector:
    "app": "solmq"
  ports:
  - name: "management"
    port: 8090
    targetPort: 8090
`

// The pod carries the node selector the operator set: keys sorted, so an
// unchanged selector renders the same manifest every run, every key and value
// quoted as data. None set writes none.
func TestRenderDeploymentNodeSelector(t *testing.T) {
	k := baseKube()
	k.Placement.NodeSelector = map[string]string{"zone": "a", "kubernetes.io/os": "linux", "gpu": "true", "spare": "", "2": "x"}
	out := mustRender(t, plainInput(k))
	want := "      automountServiceAccountToken: false\n" +
		"      nodeSelector:\n" +
		"        \"2\": \"x\"\n" +
		"        \"gpu\": \"true\"\n" +
		"        \"kubernetes.io/os\": \"linux\"\n" +
		"        \"spare\": \"\"\n" +
		"        \"zone\": \"a\"\n" +
		"      securityContext:\n"
	if !strings.Contains(out, want) {
		t.Errorf("want the sorted, quoted nodeSelector in the pod spec\n%s\n---\n%s", want, out)
	}
	k.Placement.NodeSelector = nil
	if out := mustRender(t, plainInput(k)); strings.Contains(out, "nodeSelector") {
		t.Errorf("no node selector set, so none may be written\n%s", out)
	}
}

// Tolerations are written in Kubernetes' shape, each field only when set,
// after the node selector and before the pod's securityContext.
func TestRenderDeploymentTolerations(t *testing.T) {
	k := baseKube()
	secs := int64(300)
	k.Placement.Tolerations = []spec.Toleration{
		{Key: "dedicated", Operator: "Equal", Value: "true", Effect: "NoSchedule"},
		{Operator: "Exists", Effect: "NoExecute", TolerationSeconds: &secs},
	}
	out := mustRender(t, plainInput(k))
	want := "      tolerations:\n" +
		"      - key: \"dedicated\"\n" +
		"        operator: Equal\n" +
		"        value: \"true\"\n" +
		"        effect: NoSchedule\n" +
		"      - operator: Exists\n" +
		"        effect: NoExecute\n" +
		"        tolerationSeconds: 300\n" +
		"      securityContext:\n"
	if !strings.Contains(out, want) {
		t.Errorf("want the tolerations in the pod spec\n%s\n---\n%s", want, out)
	}
}

// The affinity block is written in its own order, then spread's anti-affinity
// on kubernetes.io/hostname against the Deployment's own app label: preferred
// with weight 100, or required. spread: none and no affinity write nothing.
func TestRenderDeploymentAffinityAndSpread(t *testing.T) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("nodeAffinity:\n  requiredDuringSchedulingIgnoredDuringExecution:\n    nodeSelectorTerms:\n      - matchExpressions:\n          - key: kubernetes.io/arch\n            operator: In\n            values:\n              - amd64\n"), &doc); err != nil {
		t.Fatal(err)
	}
	render := func(spread string, aff *yaml.Node) string {
		k := baseKube()
		k.Placement.Spread = spread
		if aff != nil {
			k.Placement.Affinity = *aff
		}
		return mustRender(t, plainInput(k))
	}
	verbatim := "      affinity:\n" +
		"        nodeAffinity:\n" +
		"          requiredDuringSchedulingIgnoredDuringExecution:\n" +
		"            nodeSelectorTerms:\n" +
		"            - matchExpressions:\n" +
		"              - key: \"kubernetes.io/arch\"\n" +
		"                operator: \"In\"\n" +
		"                values:\n" +
		"                - \"amd64\"\n"
	preferred := "        podAntiAffinity:\n" +
		"          preferredDuringSchedulingIgnoredDuringExecution:\n" +
		"          - weight: 100\n" +
		"            podAffinityTerm:\n" +
		"              topologyKey: \"kubernetes.io/hostname\"\n" +
		"              labelSelector:\n" +
		"                matchLabels:\n" +
		"                  \"app\": \"solmq\"\n"
	if out := render(spec.SpreadPreferred, doc.Content[0]); !strings.Contains(out, verbatim+preferred+"      securityContext:\n") {
		t.Errorf("want the affinity block, then the preferred spread\n---\n%s", out)
	}
	required := "      affinity:\n" +
		"        podAntiAffinity:\n" +
		"          requiredDuringSchedulingIgnoredDuringExecution:\n" +
		"          - topologyKey: \"kubernetes.io/hostname\"\n" +
		"            labelSelector:\n" +
		"              matchLabels:\n" +
		"                \"app\": \"solmq\"\n"
	if out := render(spec.SpreadRequired, nil); !strings.Contains(out, required) {
		t.Errorf("want the required spread alone\n---\n%s", out)
	}
	for _, spread := range []string{"", spec.SpreadNone} {
		if out := render(spread, nil); strings.Contains(out, "affinity:") {
			t.Errorf("spread %q and no affinity must write none\n%s", spread, out)
		}
	}
}

// TestRenderAffinityConvertsTheBlock pins how the operator's affinity block
// reaches the module's writer: a plain word key bare and any other key quoted
// as data, every key under matchLabels quoted as a label key, an integer and a
// boolean bare, any other scalar quoted, an empty map as {}, the operator's
// order kept and the spread term after the whole block. The block is not
// checked here (validate checks its outline), so one key below is not an
// affinity field: it carries the boolean. An empty value would be a null, so it
// is refused and nothing is rendered.
func TestRenderAffinityConvertsTheBlock(t *testing.T) {
	render := func(block string) (string, error) {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(block), &doc); err != nil {
			t.Fatal(err)
		}
		k := baseKube()
		k.Placement.Spread = spec.SpreadRequired
		k.Placement.Affinity = *doc.Content[0]
		return Render(plainInput(k))
	}
	block := "nodeAffinity:\n" +
		"  preferredDuringSchedulingIgnoredDuringExecution:\n" +
		"    - weight: 50\n" +
		"      preference:\n" +
		"        matchExpressions:\n" +
		"          - key: disktype\n" +
		"            operator: In\n" +
		"            values:\n" +
		"              - ssd\n" +
		"              - \"1\"\n" +
		"podAffinity:\n" +
		"  requiredDuringSchedulingIgnoredDuringExecution:\n" +
		"    - topologyKey: topology.kubernetes.io/zone\n" +
		"      namespaceSelector: {}\n" +
		"      labelSelector:\n" +
		"        matchLabels:\n" +
		"          tier: mq\n" +
		"          app.kubernetes.io/part-of: solace\n" +
		"example.com/pinned: true\n"
	want := "      affinity:\n" +
		"        nodeAffinity:\n" +
		"          preferredDuringSchedulingIgnoredDuringExecution:\n" +
		"          - weight: 50\n" +
		"            preference:\n" +
		"              matchExpressions:\n" +
		"              - key: \"disktype\"\n" +
		"                operator: \"In\"\n" +
		"                values:\n" +
		"                - \"ssd\"\n" +
		"                - \"1\"\n" +
		"        podAffinity:\n" +
		"          requiredDuringSchedulingIgnoredDuringExecution:\n" +
		"          - topologyKey: \"topology.kubernetes.io/zone\"\n" +
		"            namespaceSelector: {}\n" +
		"            labelSelector:\n" +
		"              matchLabels:\n" +
		"                \"tier\": \"mq\"\n" +
		"                \"app.kubernetes.io/part-of\": \"solace\"\n" +
		"        \"example.com/pinned\": true\n" +
		"        podAntiAffinity:\n" +
		"          requiredDuringSchedulingIgnoredDuringExecution:\n" +
		"          - topologyKey: \"kubernetes.io/hostname\"\n" +
		"            labelSelector:\n" +
		"              matchLabels:\n" +
		"                \"app\": \"solmq\"\n" +
		"      securityContext:\n"
	out, err := render(block)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !strings.Contains(out, want) {
		t.Errorf("want the converted block, then the spread term\n%s\n---\n%s", want, out)
	}
	out, err = render("nodeAffinity:\n")
	if err == nil || out != "" || !strings.Contains(err.Error(), "kubernetes.placement.affinity: a value is empty") {
		t.Errorf("an empty value: Render = %q, %v, want no manifest and an error naming the key", out, err)
	}
}

// TestRenderConfigSecretStatusScript checks the config Secret always carries
// the status script under its own key, alongside application.yml.
func TestRenderConfigSecretStatusScript(t *testing.T) {
	out := mustRender(t, plainInput(baseKube()))
	for _, want := range []string{`"status": "IyEvYmluL3NoCmVjaG8gc3RhdHVzCg=="`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n---\n%s", want, out)
		}
	}
}

// lineDiff returns a compact first-divergence report for two multi-line
// strings (pattern: internal/gen/golden_test.go's lineDiff).
func lineDiff(want, got string) string {
	wl := strings.Split(want, "\n")
	gl := strings.Split(got, "\n")
	n := len(wl)
	if len(gl) > n {
		n = len(gl)
	}
	for i := 0; i < n; i++ {
		var wv, gv string
		if i < len(wl) {
			wv = wl[i]
		}
		if i < len(gl) {
			gv = gl[i]
		}
		if wv != gv {
			return "first diff at line " + strconv.Itoa(i+1) + ":\n  want: " + strconv.Quote(wv) + "\n  got:  " + strconv.Quote(gv)
		}
	}
	return "(strings differ only in length/trailing content)"
}

func TestRenderNoSecretsNoServiceNoTLS(t *testing.T) {
	k := baseKube()
	k.Service.Ports = nil
	out := mustRender(t, plainInput(k))
	for _, no := range []string{
		"JAVA_TOOL_OPTIONS", `- name: "secrets"`, `mountPath: "` + SecretsMountPath, "kind: Service", `- name: "stores"`,
		"logback-spring.xml", "LOGGING_SYSLOG_HOST", `- name: "libs"`, "initContainers:",
	} {
		if strings.Contains(out, no) {
			t.Errorf("unexpected %q:\n%s", no, out)
		}
	}
	if n := strings.Count(out, "kind: Secret"); n != 1 || !strings.Contains(out, `name: "solmq-config"`) {
		t.Errorf("the config Secret is the only Secret, got %d:\n%s", n, out)
	}
}

// TestRenderJavaOptionsEnv covers the javaOptions: block on kubernetes: both
// variables become container env entries, the MQ TLS flag stays first in
// JAVA_TOOL_OPTIONS, and the operator's options alone are enough to open the
// env: list when there is no timezone, TLS or syslog to put in it.
func TestRenderJavaOptionsEnv(t *testing.T) {
	k := baseKube()
	inst := one("x: 1\n", &consolidate.Model{MQTLS: true})
	inst.JavaOptions = &spec.JavaOptions{Tool: "-Xms512m\n-Xmx1g", JDK: "-Duser.language=en"}
	out := mustRender(t, input(k, inst))
	want := "        - name: \"JAVA_TOOL_OPTIONS\"\n" +
		`          value: "-Dcom.ibm.mq.cfg.useIBMCipherMappings=false -Xms512m -Xmx1g"` + "\n" +
		"        - name: \"JDK_JAVA_OPTIONS\"\n" +
		`          value: "-Duser.language=en"` + "\n"
	if !strings.Contains(out, want) {
		t.Errorf("env entries missing or wrong, want:\n%s\ngot:\n%s", want, out)
	}

	bare := one("x: 1\n", &consolidate.Model{})
	bare.JavaOptions = &spec.JavaOptions{JDK: "-Duser.language=en"}
	in := input(k, bare)
	in.Timezone = ""
	out = mustRender(t, in)
	if !strings.Contains(out, "        env:\n        - name: \"JDK_JAVA_OPTIONS\"\n") {
		t.Errorf("javaOptions alone must open the env: list:\n%s", out)
	}
	if strings.Contains(out, "JAVA_TOOL_OPTIONS") {
		t.Errorf("JAVA_TOOL_OPTIONS must be absent with no TLS and no tool options:\n%s", out)
	}
}

func TestRenderSyslogUDP(t *testing.T) {
	in := plainInput(baseKube())
	in.Syslog = &spec.Syslog{Host: "sys.host", Port: 514, Protocol: spec.SyslogUDP}
	out := mustRender(t, in)
	for _, want := range []string{
		`- name: "LOGGING_SYSLOG_APPNAME"`, `value: "solmq"`,
		`- name: "LOGGING_SYSLOG_HOST"`, `value: "sys.host"`,
		`- name: "LOGGING_SYSLOG_PORT"`, `value: "514"`,
		`mountPath: "/app/external/classpath/logback-spring.xml"`, `subPath: "logback-spring.xml"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n---\n%s", want, out)
		}
	}
	if strings.Contains(out, "LogstashTcpSocketAppender") {
		t.Error("udp must not use the TCP appender")
	}
	if got := configKey(t, out, "logback-spring.xml"); !strings.Contains(got, "ch.qos.logback.classic.net.SyslogAppender") {
		t.Errorf("the logback config is a key of the config Secret, got:\n%s", got)
	}
}

func TestRenderSyslogTCP(t *testing.T) {
	in := plainInput(baseKube())
	in.Syslog = &spec.Syslog{Host: "sys.host", Port: 6514, Protocol: spec.SyslogTCP}
	out := mustRender(t, in)
	xml := configKey(t, out, "logback-spring.xml")
	for _, want := range []string{"LogstashTcpSocketAppender", "<destination>${SYSLOG_HOST}:${SYSLOG_PORT}</destination>"} {
		if !strings.Contains(xml, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, no := range []string{"ch.qos.logback.classic.net.SyslogAppender", "AsyncAppender"} {
		if strings.Contains(xml, no) {
			t.Errorf("unexpected %q in tcp variant", no)
		}
	}
}

func TestRenderLibsPVCExisting(t *testing.T) {
	k := baseKube()
	k.Libs = &spec.Libs{PVC: &spec.LibsPVC{Existing: "my-pvc"}}
	out := mustRender(t, plainInput(k))
	for _, want := range []string{`claimName: "my-pvc"`, `mountPath: "/app/external/libs"`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
	for _, no := range []string{"initContainers:", "kind: PersistentVolume"} {
		if strings.Contains(out, no) {
			t.Errorf("unexpected %q", no)
		}
	}
}

// TestCreatedSecretsTakeDerivedNames pins the fix for two instances sharing
// one namespace: every Secret the tool builds is named after kubernetes.name,
// so neither instance's deploy can overwrite the other's credentials and
// neither one's remove can delete them. There is no key to name them otherwise:
// the retired create.name keys are unknown keys, refused at load.
func TestCreatedSecretsTakeDerivedNames(t *testing.T) {
	m := &consolidate.Model{Secrets: []consolidate.SecretRef{credentialRef}, Stores: []consolidate.StoreUse{{Name: "mq-ca", File: "./t.p12"}}}
	in := input(baseKube(), one("x: 1\n", m))
	in.CredKVs = []KV{{Key: "SOL_PASSWORD", Val: "x"}}
	in.Stores = []StoreFile{{Name: "mq-ca", Data: []byte("ABC")}}
	out := mustRender(t, in)
	for _, want := range []string{
		"metadata:\n  name: \"solmq" + spec.CredentialsSecretSuffix + "\"\n",
		"metadata:\n  name: \"solmq" + spec.StoresSecretSuffix + "\"\n",
		projectedSource("solmq"+spec.CredentialsSecretSuffix, projectedItem("SOL_PASSWORD", "SOL_PASSWORD")),
		projectedSource("solmq"+spec.StoresSecretSuffix, projectedItem("mq-ca", "mq-ca")),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

func TestRenderLibsPVCCreate(t *testing.T) {
	k := baseKube()
	k.Libs = &spec.Libs{PVC: &spec.LibsPVC{Create: &spec.PVCCreate{
		Storage: "2Gi", NFS: spec.NFS{Server: "nfs1", Path: "/libs"},
	}}}
	out := mustRender(t, plainInput(k))
	claim := k.Name + spec.LibsPVCSuffix
	pv := spec.LibsPVName(k.Namespace, claim)
	for _, want := range []string{
		// The claim is named after the deployment, so no other instance in the
		// namespace can share it; the PV name carries the namespace on top,
		// because the PV is cluster-scoped (no namespace line). Both must agree
		// on volumeName.
		"kind: PersistentVolume\nmetadata:\n  name: \"" + pv + "\"\n  labels:\n",
		"persistentVolumeReclaimPolicy: Retain",
		`server: "nfs1"`, `path: "/libs"`, "readOnly: true",
		"kind: PersistentVolumeClaim\nmetadata:\n  name: \"" + claim + "\"\n  namespace: \"ns\"\n", `storageClassName: ""`,
		`volumeName: "` + pv + `"`,
		`storage: "2Gi"`, `claimName: "` + claim + `"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
	if strings.Index(out, "kind: PersistentVolume") > strings.Index(out, "kind: Deployment") {
		t.Error("PV/PVC must precede the Deployment")
	}
}

func TestRenderLibsDownload(t *testing.T) {
	k := baseKube()
	k.Libs = &spec.Libs{Download: &spec.LibsDownload{
		URLs: []string{"https://repo/a.jar", "https://repo/b.jar"}, Image: envblock.ImageRef{Name: "busybox", Tag: "1.37"},
	}}
	const emptyDir = "      - name: \"libs\"\n        emptyDir: {}\n"
	out := mustRender(t, plainInput(k))
	for _, want := range []string{
		"initContainers:", `- name: "libs-download"`, `image: "busybox:1.37"`,
		`"wget -O '/libs/a.jar' 'https://repo/a.jar' && wget -O '/libs/b.jar' 'https://repo/b.jar'"`,
		emptyDir, `mountPath: "/app/external/libs"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
	// download into an existing PVC instead of emptyDir
	k.Libs.Download.PVC = "dl-pvc"
	out = mustRender(t, plainInput(k))
	if !strings.Contains(out, "      - name: \"libs\"\n        persistentVolumeClaim:\n          claimName: \"dl-pvc\"\n") || strings.Contains(out, emptyDir) {
		t.Errorf("download pvc volume wrong:\n%s", out)
	}
	// The image block's three keys make one reference: the registry joins the
	// name, and none stated is the default download image.
	k.Libs.Download.Image = envblock.ImageRef{Registry: "registry.internal:5000", Name: "tools/busybox", Tag: "1.36"}
	out = mustRender(t, plainInput(k))
	if !strings.Contains(out, "        image: \"registry.internal:5000/tools/busybox:1.36\"\n") {
		t.Errorf("want the download image with its registry:\n%s", out)
	}
	k.Libs.Download.Image = envblock.ImageRef{}
	out = mustRender(t, plainInput(k))
	if !strings.Contains(out, "        image: \"busybox:1.37\"\n") {
		t.Errorf("no download image stated, want the default busybox:1.37:\n%s", out)
	}
}

// TestLibsDownloadRunsReadOnlyAsTheContainer pins the init container's
// posture: no capability, a read-only root whatever the connector's, writing
// only to the libs volume, and the connector's own container identity
// (containerSecurity, not the pod's securityContext). A container pair of
// default states no identity, so the init container states none either.
func TestLibsDownloadRunsReadOnlyAsTheContainer(t *testing.T) {
	render := func(cs envblock.ContainerSecurity, rootReadOnly bool) string {
		k := baseKube()
		k.ContainerSecurity.ContainerSecurity = cs
		k.ContainerSecurity.ReadOnlyRootFilesystem = &rootReadOnly
		k.Libs = &spec.Libs{Download: &spec.LibsDownload{URLs: []string{"https://repo/a.jar"}}}
		return mustRender(t, plainInput(k))
	}
	head := "      initContainers:\n" +
		"      - name: \"libs-download\"\n" +
		"        image: \"busybox:1.37\"\n" +
		"        command:\n" +
		"        - \"sh\"\n" +
		"        - \"-c\"\n" +
		"        - \"wget -O '/libs/a.jar' 'https://repo/a.jar'\"\n" +
		"        securityContext:\n" +
		"          allowPrivilegeEscalation: false\n" +
		"          privileged: false\n" +
		"          capabilities:\n" +
		"            drop:\n" +
		"            - ALL\n" +
		"          readOnlyRootFilesystem: true\n"
	ids := "          runAsUser: 2000\n" +
		"          runAsGroup: 3000\n" +
		"          runAsNonRoot: true\n"
	tail := "        volumeMounts:\n" +
		"        - name: \"libs\"\n" +
		"          mountPath: \"/libs\"\n" +
		"      containers:\n"

	out := render(envblock.ContainerSecurity{RunAsUser: "2000", RunAsGroup: "3000"}, false)
	if !strings.Contains(out, head+ids+tail) {
		t.Errorf("want a read-only init container running as the container pair\n%s\n---\n%s", head+ids+tail, out)
	}
	if !strings.Contains(out, "      securityContext:\n        runAsUser: 1000\n        fsGroup: 0\n") {
		t.Errorf("the pod keeps its own default pair:\n%s", out)
	}
	if strings.Count(out, "readOnlyRootFilesystem: true") != 1 {
		t.Errorf("a writable connector root leaves the init container's the only read-only one:\n%s", out)
	}
	out = render(envblock.ContainerSecurity{RunAsUser: spec.RunAsDefault, RunAsGroup: spec.RunAsDefault}, true)
	if !strings.Contains(out, head+tail) {
		t.Errorf("a default container pair states no identity on the init container\n%s\n---\n%s", head+tail, out)
	}
}

// TestReadOnlyRootMountsAWritableTmp pins the one writable directory a
// read-only root keeps: an emptyDir volume tmp, mounted writable at TmpDir
// after every other mount. A writable root needs none, so neither is written.
func TestReadOnlyRootMountsAWritableTmp(t *testing.T) {
	k := baseKube()
	out := mustRender(t, plainInput(k))
	for _, want := range []string{
		"          readOnlyRootFilesystem: true\n",
		"        - name: \"tmp\"\n          mountPath: \"" + TmpDir + "\"\n        livenessProbe:\n",
		"      - name: \"tmp\"\n        emptyDir: {}\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("a read-only root, missing %q:\n%s", want, out)
		}
	}
	writable := false
	k.ContainerSecurity.ReadOnlyRootFilesystem = &writable
	out = mustRender(t, plainInput(k))
	for _, no := range []string{"readOnlyRootFilesystem", `name: "tmp"`, `mountPath: "` + TmpDir + `"`} {
		if strings.Contains(out, no) {
			t.Errorf("a writable root, unexpected %q:\n%s", no, out)
		}
	}
}

// TestRenderMountsSecretsThenConfigsThenVolumes pins the module's mount order:
// the Secret volumes, each at the directory of its files, then the config Secret
// files by subPath, then the volumes the tool mounts (libs, then tmp). None of
// these paths lies inside another, so no mount shadows a file of another.
func TestRenderMountsSecretsThenConfigsThenVolumes(t *testing.T) {
	k := baseKube()
	k.Libs = &spec.Libs{PVC: &spec.LibsPVC{Existing: "my-pvc"}}
	m := &consolidate.Model{Secrets: []consolidate.SecretRef{credentialRef}, Stores: []consolidate.StoreUse{{Name: "mq-ca", File: "./m.p12"}}}
	in := input(k, one("x: 1\n", m))
	in.CredKVs = []KV{{Key: "SOL_PASSWORD", Val: "x"}}
	in.Stores = []StoreFile{{Name: "mq-ca", Data: []byte("ABC")}}
	out := mustRender(t, in)
	want := "        volumeMounts:\n" +
		readOnlyMount("secrets", SecretsMountPath) +
		readOnlyMount("stores", "/app/external/classpath/truststores") +
		"        - name: \"config\"\n" +
		"          mountPath: \"" + statusscript.ConfigPath + "\"\n" +
		"          subPath: \"application.yml\"\n" +
		"          readOnly: true\n" +
		"        - name: \"config\"\n" +
		"          mountPath: \"" + statusscript.ContainerPath + "\"\n" +
		"          subPath: \"status\"\n" +
		"          readOnly: true\n" +
		readOnlyMount("libs", "/app/external/libs") +
		"        - name: \"tmp\"\n" +
		"          mountPath: \"" + TmpDir + "\"\n" +
		"        livenessProbe:\n"
	if !strings.Contains(out, want) {
		t.Errorf("want the mounts in the module's order\n%s\n---\n%s", want, out)
	}
}

func TestRenderNamespaceAlwaysFirst(t *testing.T) {
	out := mustRender(t, plainInput(baseKube()))
	// The Namespace doc is always emitted first, before the config Secret, and names
	// the deployment namespace.
	nsDoc := "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: \"ns\"\n  labels:\n"
	if !strings.HasPrefix(out, nsDoc) {
		t.Errorf("expected Namespace as the first doc, got:\n%s", out)
	}
	if strings.Index(out, "kind: Namespace") > strings.Index(out, "kind: Secret") {
		t.Error("Namespace must precede the config Secret")
	}
}

// An operator's Secrets are mounted, one projected item per key, and never
// rendered.
func TestRenderExistingSecrets(t *testing.T) {
	k := baseKube()
	k.Secrets = envblock.Secrets{Credentials: envblock.Existing{Existing: "my-creds"}}
	m := &consolidate.Model{
		Secrets: []consolidate.SecretRef{credentialRef},
		Stores:  []consolidate.StoreUse{{Name: "mq-ca", Secret: &spec.StoreSecret{Name: "my-tls"}}},
	}
	out := mustRender(t, input(k, one("x: 1\n", m)))
	if n := strings.Count(out, "kind: Secret"); n != 1 {
		t.Errorf("existing secrets must not emit Secret docs, only the config Secret (%d Secrets)", n)
	}
	for _, want := range []string{
		projectedSource("my-creds", projectedItem("SOL_PASSWORD", "SOL_PASSWORD")),
		projectedSource("my-tls", projectedItem("mq-ca", "mq-ca")),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("existing refs missing %q:\n%s", want, out)
		}
	}
}

// The stores volume is one projected volume mounting each store a connection
// selects (Model.Stores) under its tls.stores name, whatever the file is
// called: the tool's stores Secret, keyed by store name, for every store read
// from a file or built; each operator Secret a store names, once, with the key
// the store names (its own name by default). The tool's Secret comes first;
// with no store selected there is no volume at all.
func TestStoresVolumeProjectsEverySource(t *testing.T) {
	cert := &spec.StoreSecret{Name: "broker-cert", Key: "keystore.p12"}
	for _, c := range []struct {
		name    string
		uses    []consolidate.StoreUse
		sources string // the sources: block of the stores volume; "" for no volume
	}{
		{"two host-held stores", []consolidate.StoreUse{{Name: "mq-ca", File: "./certs/store.p12"}, {Name: "solace-client", Created: true, Private: true}},
			projectedSource("solmq-stores", projectedItem("mq-ca", "mq-ca"), projectedItem("solace-client", "solace-client"))},
		{"one file under two names", []consolidate.StoreUse{{Name: "a", File: "./c.p12"}, {Name: "b", File: "./c.p12"}},
			projectedSource("solmq-stores", projectedItem("a", "a"), projectedItem("b", "b"))},
		{"two stores from one operator Secret", []consolidate.StoreUse{{Name: "cm-id", Secret: cert}, {Name: "cm-ca", Secret: &spec.StoreSecret{Name: "broker-cert", Key: "truststore.p12"}}},
			projectedSource("broker-cert", projectedItem("keystore.p12", "cm-id"), projectedItem("truststore.p12", "cm-ca"))},
		{"a Secret first selected after an operator one", []consolidate.StoreUse{{Name: "cm-id", Secret: cert}, {Name: "mq-ca", File: "./m.p12"}, {Name: "x", Secret: &spec.StoreSecret{Name: "other"}}},
			projectedSource("solmq-stores", projectedItem("mq-ca", "mq-ca")) + projectedSource("broker-cert", projectedItem("keystore.p12", "cm-id")) + projectedSource("other", projectedItem("x", "x"))},
		{"a file beside a Secret is read from the Secret", []consolidate.StoreUse{{Name: "shared-ca", File: "./s.p12", Secret: &spec.StoreSecret{Name: "shared"}}},
			projectedSource("shared", projectedItem("shared-ca", "shared-ca"))},
		{"no store selected", nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := mustRender(t, input(baseKube(), one("x: 1\n", &consolidate.Model{Stores: c.uses})))
			if c.sources == "" {
				if strings.Contains(out, `- name: "stores"`) {
					t.Errorf("no store selected, no stores volume:\n%s", out)
				}
				return
			}
			if want := projectedVolume("stores") + c.sources; !strings.Contains(out, want) {
				t.Errorf("stores volume missing\n%s\nin:\n%s", want, out)
			}
			if want := readOnlyMount("stores", "/app/external/classpath/truststores"); !strings.Contains(out, want) {
				t.Errorf("stores not mounted at the store dir:\n%s", out)
			}
		})
	}
	if got := storeSources(Input{Kube: baseKube()}); got != nil {
		t.Errorf("storeSources with no model = %v, want nil", got)
	}
}

// TestStoresSecretCarriesTheRawBytes pins that the stores Secret is built from
// each store's bytes as read (a PKCS12 is binary), which the module
// base64-encodes under data, keyed by store name in sorted order.
func TestStoresSecretCarriesTheRawBytes(t *testing.T) {
	in := plainInput(baseKube())
	in.Stores = []StoreFile{{Name: "zeta", Data: []byte("z")}, {Name: "alpha", Data: []byte{0x00, 0xff, 'A'}}}
	out := mustRender(t, in)
	want := "metadata:\n  name: \"solmq-stores\"\n"
	data := "type: Opaque\ndata:\n  \"alpha\": \"AP9B\"\n  \"zeta\": \"eg==\"\n---\n"
	if !strings.Contains(out, want) || !strings.Contains(out, data) {
		t.Errorf("want the stores Secret with every store's bytes encoded\n%s\n---\n%s", data, out)
	}
}

// TestProbesSplitLivenessFromReadiness pins the deliberate asymmetry between
// the two probes, which is the whole reason they are not the same check.
//
// Readiness execs the same --health check the compose and quadlet artifacts
// run, so READY means the connector reports itself UP rather than merely that
// its port is open, and the verdict means the same thing on all three
// platforms.
//
// Liveness stays a tcpSocket probe, because it decides whether kubelet
// restarts the container. Running the health check there would turn a slow or
// flapping downstream into a restart loop.
func TestProbesSplitLivenessFromReadiness(t *testing.T) {
	out := mustRender(t, fullFixtureInput())

	live := strings.Index(out, "livenessProbe:")
	ready := strings.Index(out, "readinessProbe:")
	if live == -1 || ready == -1 || ready < live {
		t.Fatalf("expected livenessProbe then readinessProbe:\n%s", out)
	}
	if !strings.Contains(out[live:ready], "tcpSocket:") {
		t.Errorf("livenessProbe must stay a tcpSocket probe, or a slow downstream becomes a restart loop:\n%s", out[live:ready])
	}
	if strings.Contains(out[live:ready], "exec:") {
		t.Errorf("livenessProbe must not exec the health check:\n%s", out[live:ready])
	}

	readyBlock := out[ready:]
	if end := strings.Index(readyBlock, "resources:"); end != -1 {
		readyBlock = readyBlock[:end]
	}
	// Built from the shared constants, and passed to a shell: the config Secret
	// mounts the script through a subPath, which never carries the execute
	// bit, so exec'ing the path directly would fail with a permission error
	// that reads as an unhealthy connector.
	for _, want := range []string{
		"exec:",
		"command:",
		"- " + strconv.Quote(statusscript.HealthShell),
		"- " + strconv.Quote(statusscript.ContainerPath),
		"- " + strconv.Quote(statusscript.HealthArg),
	} {
		if !strings.Contains(readyBlock, want) {
			t.Errorf("readinessProbe missing %q:\n%s", want, readyBlock)
		}
	}
	// kubernetes defaults timeoutSeconds to 1s, which an HTTP round trip plus
	// a shell will lose -- an unset timeout reports a healthy connector as not
	// ready. The cadence stays the probe's own rather than the slower engine
	// interval, so a rollout is not dragged out.
	for _, want := range []string{
		"initialDelaySeconds: 15",
		"periodSeconds: 10",
		"timeoutSeconds: 5",
		"failureThreshold: 3",
	} {
		if !strings.Contains(readyBlock, want) {
			t.Errorf("readinessProbe missing %q:\n%s", want, readyBlock)
		}
	}
	// The probe execs a path the pod's own volumeMounts are what provide.
	if !strings.Contains(out, "mountPath: "+strconv.Quote(statusscript.ContainerPath)) {
		t.Errorf("readinessProbe execs %s but the pod does not mount it:\n%s", statusscript.ContainerPath, out)
	}
}

// TestManagementPort pins that ManagementPort is exactly
// Defaults.EffectiveManagementPort: kubernetes.service.ports plays no part, as
// an entry's targetPort is not necessarily the management port.
func TestManagementPort(t *testing.T) {
	if got := ManagementPort(Input{Kube: baseKube(), Defaults: &spec.Defaults{Management: spec.Management{Port: 9999}}}); got != 9999 {
		t.Errorf("mgmt = %d want 9999", got)
	}
	if got := ManagementPort(Input{Kube: baseKube(), Defaults: &spec.Defaults{}}); got != 8090 {
		t.Errorf("mgmt = %d want 8090 (default)", got)
	}
	if got := ManagementPort(Input{Kube: baseKube(), Defaults: nil}); got != 8090 {
		t.Errorf("mgmt = %d want 8090 (nil Defaults)", got)
	}
}

// TestRenderLeaderModeLabels covers the pod-template label per mode: standalone
// and active_active are statically "active", active_standby is not (only the
// actuator knows the live role there), and a nil Defaults behaves as standalone.
func TestRenderLeaderModeLabels(t *testing.T) {
	cases := []struct {
		name     string
		defs     *spec.Defaults
		mode     string
		wantRole bool
	}{
		{"nil Defaults behaves as standalone", nil, spec.LeaderStandalone, true},
		{"standalone", &spec.Defaults{}, spec.LeaderStandalone, true},
		{"active_active", &spec.Defaults{LeaderElection: spec.LeaderElection{Present: true, Mode: spec.LeaderActiveActive}}, spec.LeaderActiveActive, true},
		{"active_standby", &spec.Defaults{LeaderElection: spec.LeaderElection{Present: true, Mode: spec.LeaderActiveStby}}, spec.LeaderActiveStby, false},
	}
	for _, c := range cases {
		in := plainInput(baseKube())
		in.Defaults = c.defs
		out := mustRender(t, in)
		wantMode := "        \"" + spec.LabelModeKey + "\": \"" + c.mode + "\"\n"
		if !strings.Contains(out, wantMode) {
			t.Errorf("%s: missing %q\n%s", c.name, wantMode, out)
		}
		roleLine := "        \"" + spec.LabelRoleKey + "\": \"" + spec.LabelRoleActive + "\"\n"
		if has := strings.Contains(out, roleLine); has != c.wantRole {
			t.Errorf("%s: role label present=%v want %v\n%s", c.name, has, c.wantRole, out)
		}
	}
}

// TestRenderSelectorMatchLabelsAppOnly pins that spec.selector.matchLabels
// never grows the mode/role labels even when the pod template carries them:
// a selector must stay immutable for the life of the Deployment, and both
// labels above can change with configuration or the actuator-reported leader.
func TestRenderSelectorMatchLabelsAppOnly(t *testing.T) {
	in := plainInput(baseKube())
	in.Defaults = &spec.Defaults{LeaderElection: spec.LeaderElection{Present: true, Mode: spec.LeaderActiveActive}}
	out := mustRender(t, in)
	want := "  selector:\n    matchLabels:\n      \"app\": \"solmq\"\n  template:"
	if !strings.Contains(out, want) {
		t.Errorf("selector must be app-only:\n%s", out)
	}
}

func TestRenderNoResources(t *testing.T) {
	k := baseKube()
	k.Resources = spec.KubeResources{}
	if strings.Contains(mustRender(t, input(k, one("x\n", &consolidate.Model{}))), "resources:") {
		t.Error("no resources block expected when all empty")
	}
}

// TestRenderServicePort pins the Service: its type (ClusterIP when unset) and
// one port per kubernetes.service.ports entry, in order, each with its port and
// its targetPort as written, with no fallback to the management port, and its
// protocol when one is stated. The one entry of a single-port Service with no
// name is called management, as the one port of the Service always was, and
// one with no targetPort targets its port. No ports, no Service:
// TestRenderNoSecretsNoServiceNoTLS.
func TestRenderServicePort(t *testing.T) {
	entry := func(name string, port, target int, protocol string) string {
		e := "  - name: \"" + name + "\"\n    port: " + strconv.Itoa(port) + "\n    targetPort: " + strconv.Itoa(target) + "\n"
		if protocol != "" {
			e += "    protocol: " + protocol + "\n"
		}
		return e
	}
	cases := []struct {
		name  string
		svc   envblock.Service
		typ   string
		ports string // the Service's ports: block, which ends the manifest
	}{
		{"distinct port and targetPort",
			envblock.Service{Ports: []envblock.ServicePort{{Name: "management", Port: 8081, TargetPort: 9000}}},
			"ClusterIP", entry("management", 8081, 9000, "")},
		{"an unnamed single port is called management",
			envblock.Service{Ports: []envblock.ServicePort{{Port: 8090, TargetPort: 8090}}},
			"ClusterIP", entry("management", 8090, 8090, "")},
		{"no targetPort targets the port",
			envblock.Service{Ports: []envblock.ServicePort{{Name: "mgmt", Port: 9500}}},
			"ClusterIP", entry("mgmt", 9500, 9500, "")},
		{"two named ports in order, a stated protocol written",
			envblock.Service{Ports: []envblock.ServicePort{
				{Name: "management", Port: 8090, TargetPort: 8090},
				{Name: "metrics", Port: 9100, TargetPort: 9404, Protocol: "TCP"},
			}},
			"ClusterIP", entry("management", 8090, 8090, "") + entry("metrics", 9100, 9404, "TCP")},
		{"a stated type is written",
			envblock.Service{Type: "NodePort", Ports: []envblock.ServicePort{{Name: "management", Port: 8090, TargetPort: 8090}}},
			"NodePort", entry("management", 8090, 8090, "")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			k := baseKube()
			k.Service = c.svc
			out := mustRender(t, input(k, one("spring: {}\n", &consolidate.Model{})))
			_, svc, ok := strings.Cut(out, "kind: Service\n")
			if !ok {
				t.Fatalf("no Service rendered:\n%s", out)
			}
			want := "spec:\n  type: " + c.typ + "\n  selector:\n    \"app\": \"solmq\"\n  ports:\n" + c.ports
			if !strings.HasSuffix(svc, want) {
				t.Errorf("want the Service spec\n%s\ngot\n%s", want, svc)
			}
		})
	}
}

// TestRenderVersionAnnotation pins the metadata every document carries: the
// five ownership labels and the module's lib annotation always, and the tool's
// version right after it only when Input.Version is set.
func TestRenderVersionAnnotation(t *testing.T) {
	const owned = "  labels:\n" +
		"    \"app.kubernetes.io/managed-by\": \"solmq-conn-util\"\n" +
		"    \"services.solace.com/product\": \"solmq-conn-util\"\n" +
		"    \"services.solace.com/solution\": \"accelerator\"\n" +
		"    \"services.solace.com/developed-by\": \"apac-psg\"\n" +
		"    \"deploy.solace.com/instance\": \"solmq\"\n" +
		"  annotations:\n" +
		"    \"deploy.solace.com/lib\": \"go-deploy-devel\"\n"
	in := plainInput(baseKube())
	out := mustRender(t, in)
	docs := strings.Count(out, "---\n") + 1
	if got := strings.Count(out, owned); got != docs || docs != 4 {
		t.Errorf("want the ownership metadata on each of the 4 documents, found it on %d of %d:\n%s", got, docs, out)
	}
	if strings.Contains(out, "deploy.solace.com/version") {
		t.Errorf("no version set, so no version annotation:\n%s", out)
	}
	in.Version = "2.0.1"
	out = mustRender(t, in)
	if got := strings.Count(out, owned+"    \"deploy.solace.com/version\": \"2.0.1\"\n"); got != docs {
		t.Errorf("want the version annotation after the lib one on each of the %d documents, found %d:\n%s", docs, got, out)
	}
}

// TestRenderReturnsNothingOnAnError pins that Render returns no manifest when
// any part refuses: the module's kubernetes set (no image), the libs download
// image, and the module's renderer (an empty application.yml, a config of
// nothing).
func TestRenderReturnsNothingOnAnError(t *testing.T) {
	noImage := plainInput(baseKube())
	noImage.Image = nil
	k := baseKube()
	k.Libs = &spec.Libs{Download: &spec.LibsDownload{URLs: []string{"https://repo/a.jar"}, Image: envblock.ImageRef{Name: "Tools/BusyBox", Tag: "1"}}}
	badDownload := plainInput(k)
	emptyApp := input(baseKube(), one("", &consolidate.Model{}))
	for _, c := range []struct {
		name string
		in   Input
		want string // a part of the error
	}{
		{"no image", noImage, "image.name"},
		{"a download image the module refuses", badDownload, "kubernetes.libs.download.image.name"},
		{"an empty application.yml", emptyApp, "content"},
	} {
		out, err := Render(c.in)
		if err == nil || out != "" || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: Render = %q, %v, want no manifest and an error holding %q", c.name, out, err, c.want)
		}
	}
}

// TestRefsDropsTheNamespaceDocument pins what remove hands `kubectl delete -f
// -`: each object it is given, by kind and name alone, in the namespace and
// the order given -- and no Namespace. A manifest carrying one, piped to
// delete, deletes the namespace and cascades to every object inside it,
// including workloads this tool never deployed. apply needs the document;
// delete must not have it.
func TestRefsDropsTheNamespaceDocument(t *testing.T) {
	applyManifest := mustRender(t, plainInput(baseKube()))
	if !strings.Contains(applyManifest, "kind: Namespace") {
		t.Errorf("apply still needs the Namespace document, got:\n%s", applyManifest)
	}

	doc := func(api, kind, name string) string {
		return "apiVersion: " + api + "\nkind: " + kind + "\nmetadata:\n  name: \"" + name + "\"\n  namespace: \"ns\"\n"
	}
	objects := []nsgate.Object{
		{Kind: "Service", Name: "solmq"}, {Kind: "Deployment", Name: "solmq"},
		{Kind: "Secret", Name: "solmq-credentials"}, {Kind: "Secret", Name: "solmq-config"},
	}
	want := strings.Join([]string{
		doc("v1", "Service", "solmq"),
		doc("apps/v1", "Deployment", "solmq"),
		doc("v1", "Secret", "solmq-credentials"),
		doc("v1", "Secret", "solmq-config"),
	}, "---\n")
	if got := mustRefs(t, objects, ""); got != want {
		t.Errorf("Refs =\n%s\nwant:\n%s", got, want)
	}
}

// TestNamespaceGenerateWritesAndDeployCreates pins the two Namespace texts:
// `generate kubernetes` writes the module's Namespace first, with the
// ownership labels and annotations of every document, then a separator; a
// deploy omits it (OmitNamespace) and, when the namespace is absent, creates
// the bare kube.NamespaceManifest on its own.
func TestNamespaceGenerateWritesAndDeployCreates(t *testing.T) {
	k := baseKube()
	full := mustRender(t, plainInput(k))
	want := "apiVersion: v1\n" +
		"kind: Namespace\n" +
		"metadata:\n" +
		"  name: \"ns\"\n" +
		"  labels:\n" +
		"    \"app.kubernetes.io/managed-by\": \"solmq-conn-util\"\n" +
		"    \"services.solace.com/product\": \"solmq-conn-util\"\n" +
		"    \"services.solace.com/solution\": \"accelerator\"\n" +
		"    \"services.solace.com/developed-by\": \"apac-psg\"\n" +
		"    \"deploy.solace.com/instance\": \"solmq\"\n" +
		"  annotations:\n" +
		"    \"deploy.solace.com/lib\": \"go-deploy-devel\"\n" +
		"---\n"
	if !strings.HasPrefix(full, want) {
		t.Errorf("generate should start with the module's Namespace, got:\n%s\nwant prefix:\n%s", full, want)
	}
	shared, err := kube.NamespaceManifest(k.Namespace)
	if err != nil {
		t.Fatalf("kube.NamespaceManifest(%q): %v", k.Namespace, err)
	}
	if got, want := string(shared), "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: ns\n"; got != want {
		t.Errorf("deploy creates the namespace from\n%s\nwant:\n%s", got, want)
	}
}

// TestRenderRefusesANamespaceThatIsNotALabel: validate refuses such a namespace
// first, and Render, holding the kubernetes keys to the module's rules, refuses
// it too: no manifest, and an error naming the key and not the value.
func TestRenderRefusesANamespaceThatIsNotALabel(t *testing.T) {
	k := baseKube()
	k.Namespace = "Bad_NS"
	out, err := Render(plainInput(k))
	if err == nil || out != "" || !strings.Contains(err.Error(), "kubernetes.namespace") || strings.Contains(err.Error(), "Bad_NS") {
		t.Fatalf("Render = %q, %v, want no manifest and an error naming the key, not the value", out, err)
	}
}

// TestOmitNamespaceDropsOnlyTheNamespace: a deploy settles the namespace on its own
// (create it only when absent), so its manifest starts at the config Secret with no
// leading separator and carries everything else; `generate` leaves the flag off and
// keeps the Namespace first.
func TestOmitNamespaceDropsOnlyTheNamespace(t *testing.T) {
	in := plainInput(baseKube())
	withNS := mustRender(t, in)
	in.OmitNamespace = true
	out := mustRender(t, in)
	if strings.Contains(out, "kind: Namespace") || strings.HasPrefix(out, "---") {
		t.Fatalf("an omitted Namespace leaves no document and no leading separator, got:\n%s", out)
	}
	if !strings.HasPrefix(out, "apiVersion: v1\nkind: Secret\n") {
		t.Errorf("the config Secret should come first, got:\n%s", out)
	}
	if _, want, _ := strings.Cut(withNS, "---\n"); out != want {
		t.Errorf("only the Namespace document may differ:\n%s\nwant:\n%s", out, want)
	}
}

// TestWrittenIsWhatTheRenderEmits: a deploy's permission probes are asked about
// the kinds one render writes, which is CreatedNames narrowed by the same
// conditions Render uses -- the Service only when service.ports lists a port, the
// credentials Secret only when the config references a credential, the stores
// Secret only when a store is carried in it, the image-pull Secret only when its
// pull secret is built.
func TestWrittenIsWhatTheRenderEmits(t *testing.T) {
	kinds := func(os []nsgate.Object) string {
		var parts []string
		for _, o := range os {
			parts = append(parts, o.Kind+"/"+o.Name)
		}
		return strings.Join(parts, " ")
	}
	k := baseKube()
	k.Libs = &spec.Libs{PVC: &spec.LibsPVC{Create: &spec.PVCCreate{Storage: "1Gi", NFS: spec.NFS{Server: "nfs1", Path: "/libs"}}}}
	in := Input{Kube: k, Image: pullAccount(), Defaults: &spec.Defaults{},
		Instance: one("x: 1\n", &consolidate.Model{Secrets: []consolidate.SecretRef{credentialRef}})}

	if got, want := kinds(Written(in)), "Deployment/solmq Service/solmq Secret/solmq-config Secret/solmq-credentials PersistentVolumeClaim/solmq-libs"; got != want {
		t.Errorf("a deploy with no store and no pull secret written = %s, want %s", got, want)
	}
	in.Stores = []StoreFile{{Name: "mq-ca", Data: []byte("ABC")}}
	in.ImagePull = &PullSecret{Name: "solmq-image-pull"}
	if got := kinds(Written(in)); strings.Contains(got, "Secret/solmq-image-pull") {
		t.Errorf("a pull secret only referenced is not written, got %s", got)
	}
	in.ImagePull.Build = true
	if got, want := kinds(Written(in)), "Deployment/solmq Service/solmq Secret/solmq-config Secret/solmq-credentials Secret/solmq-stores Secret/solmq-image-pull PersistentVolumeClaim/solmq-libs"; got != want {
		t.Errorf("a deploy carrying a store and a pull secret written = %s, want %s", got, want)
	}
	in.Kube.Service.Ports = nil
	if got := kinds(Written(in)); strings.Contains(got, "Service") {
		t.Errorf("no service.ports, so no Service is written, got %s", got)
	}
	// A config referencing no credential has no credentials Secret to write, and
	// an image block with no account no pull Secret; the store still carried
	// keeps the stores Secret.
	in.Instance.Model, in.Image, in.ImagePull = &consolidate.Model{}, nil, nil
	if got, want := kinds(Written(in)), "Deployment/solmq Secret/solmq-config Secret/solmq-stores PersistentVolumeClaim/solmq-libs"; got != want {
		t.Errorf("a deploy with no credential and no registry account written = %s, want %s", got, want)
	}
}

// TestRefsPutsTheVolumeAfterItsClaim: the libs PersistentVolume,
// cluster-scoped, is written right after its claim and with no namespace, and
// only when one is given -- an instance that made none is never asked the
// cluster-wide permission deleting it needs.
func TestRefsPutsTheVolumeAfterItsClaim(t *testing.T) {
	objects := []nsgate.Object{
		{Kind: "Deployment", Name: "solmq"}, {Kind: "PersistentVolumeClaim", Name: "solmq-libs"}, {Kind: "Secret", Name: "solmq-config"},
	}
	pv := spec.LibsPVName("ns", "solmq-libs")
	del := mustRefs(t, objects, pv)
	want := "  name: \"solmq-libs\"\n  namespace: \"ns\"\n---\napiVersion: v1\nkind: PersistentVolume\nmetadata:\n  name: \"" + pv + "\"\n---\napiVersion: v1\nkind: Secret\n"
	if !strings.Contains(del, want) {
		t.Errorf("the PersistentVolume follows its claim, with no namespace:\n%s", del)
	}
	if !before(del, "kind: Deployment", "kind: PersistentVolumeClaim") || strings.Count(del, "---\n") != 3 {
		t.Errorf("the order given is kept, one separator between documents:\n%s", del)
	}
	if del = mustRefs(t, objects, ""); strings.Contains(del, "kind: PersistentVolume\n") {
		t.Errorf("no volume given, so none is written:\n%s", del)
	}
}

// TestRefsNamesSecretsOnly pins that a remove manifest carries names and
// nothing else: every line is an apiVersion, a kind, the metadata key, a name,
// a namespace or a separator -- no label, no type, no data, no spec -- so
// remove resolves no credential and opens no store to write one.
func TestRefsNamesSecretsOnly(t *testing.T) {
	objects := []nsgate.Object{
		{Kind: "Deployment", Name: "solmq"}, {Kind: "PersistentVolumeClaim", Name: "solmq-libs"},
		{Kind: "Secret", Name: "solmq-image-pull"}, {Kind: "Secret", Name: "solmq-stores"}, {Kind: "Secret", Name: "solmq-credentials"},
		{Kind: "Secret", Name: "solmq-config"},
	}
	del := mustRefs(t, objects, spec.LibsPVName("ns", "solmq-libs"))
	for _, ln := range strings.Split(strings.TrimSuffix(del, "\n"), "\n") {
		switch {
		case ln == "---", ln == "metadata:",
			strings.HasPrefix(ln, "apiVersion: "), strings.HasPrefix(ln, "kind: "),
			strings.HasPrefix(ln, "  name: "), strings.HasPrefix(ln, "  namespace: "):
		default:
			t.Errorf("a remove manifest carries names only, found %q in:\n%s", ln, del)
		}
	}
	for _, own := range []string{"solmq-image-pull", "solmq-stores", "solmq-credentials", "solmq-config"} {
		if !strings.Contains(del, "kind: Secret\nmetadata:\n  name: \""+own+"\"\n  namespace: \"ns\"\n") {
			t.Errorf("remove manifest missing the name-only Secret %s:\n%s", own, del)
		}
	}
}

// TestRefsRefusesAKindItNeverDeploys pins that Refs names only the kinds a
// remove set holds: any other kind, the PersistentVolume included (it comes
// only as the volume after its claim), is an error naming the kind, and no
// manifest is returned. A remove set always holds the Deployment, so an empty
// one is refused by the module as well.
func TestRefsRefusesAKindItNeverDeploys(t *testing.T) {
	for _, kind := range []string{"StatefulSet", "PersistentVolume", "Namespace"} {
		out, err := Refs("ns", []nsgate.Object{{Kind: "Deployment", Name: "solmq"}, {Kind: kind, Name: "x"}}, "")
		if err == nil || out != "" || !strings.Contains(err.Error(), kind+" is not a kind this tool deploys") {
			t.Errorf("Refs with a %s = %q, %v, want no manifest and an error naming the kind", kind, out, err)
		}
	}
	if out, err := Refs("ns", nil, ""); err == nil || out != "" {
		t.Errorf("nothing to delete: Refs = %q, %v, want no manifest and an error", out, err)
	}
}

// TestCredentialsSecretFollowsTheConfig pins when the tool's credentials
// Secret exists: it is built, as data, and mounted only when the config
// references a credential, one projected item per key the model references. A
// Secret the operator names is never rendered and is mounted the same way, per
// key the model references, so a config referencing none mounts nothing.
func TestCredentialsSecretFollowsTheConfig(t *testing.T) {
	render := func(k *spec.Kubernetes, kvs []KV, m *consolidate.Model) string {
		in := input(k, one("x: 1\n", m))
		in.CredKVs = kvs
		return mustRender(t, in)
	}
	mqRef := consolidate.SecretRef{Stable: "MQ_PASSWORD", EnvVar: "MQ_PASSWORD"}
	refs := &consolidate.Model{Secrets: []consolidate.SecretRef{credentialRef, mqRef}}
	kvs := []KV{{Key: "SOL_PASSWORD", Val: "x"}, {Key: "MQ_PASSWORD", Val: "z"}}
	items := projectedItem("SOL_PASSWORD", "SOL_PASSWORD") + projectedItem("MQ_PASSWORD", "MQ_PASSWORD")

	out := render(baseKube(), kvs, refs)
	for _, want := range []string{
		"kind: Secret\nmetadata:\n  name: \"solmq-credentials\"\n",
		"type: Opaque\ndata:\n  \"MQ_PASSWORD\": \"eg==\"\n  \"SOL_PASSWORD\": \"eA==\"\n",
		projectedVolume("secrets") + projectedSource("solmq-credentials", items),
		readOnlyMount("secrets", SecretsMountPath),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("a referenced credential builds and mounts the Secret, missing %q:\n%s", want, out)
		}
	}
	out = render(baseKube(), nil, &consolidate.Model{})
	for _, no := range []string{"solmq-credentials", `- name: "secrets"`, `mountPath: "` + SecretsMountPath} {
		if strings.Contains(out, no) {
			t.Errorf("no credential referenced, so no credentials Secret and no mount, found %q:\n%s", no, out)
		}
	}
	k := baseKube()
	k.Secrets.Credentials.Existing = "my-creds"
	out = render(k, nil, refs)
	if !strings.Contains(out, projectedSource("my-creds", items)) || strings.Count(out, "kind: Secret") != 1 {
		t.Errorf("an operator's Secret is mounted per referenced key and never rendered:\n%s", out)
	}
	out = render(k, nil, &consolidate.Model{})
	if strings.Contains(out, "my-creds") || strings.Contains(out, `- name: "secrets"`) {
		t.Errorf("an operator's Secret with no key referenced mounts nothing:\n%s", out)
	}
}

// before reports whether a appears ahead of b in s. Both must be present.
func before(s, a, b string) bool {
	i, j := strings.Index(s, a), strings.Index(s, b)
	return i >= 0 && j >= 0 && i < j
}

// TestLibsPVNameIsNamespaced is the root-cause test: a PersistentVolume is
// cluster-scoped, so two releases that pick the same libs.pvc.create.name in
// different namespaces must not derive the same PV name. They did, and the
// second apply rebound the volume out from under the first.
func TestLibsPVNameIsNamespaced(t *testing.T) {
	a := spec.LibsPVName("team-a", "jar-libs-pvc")
	b := spec.LibsPVName("team-b", "jar-libs-pvc")
	if a == b {
		t.Fatalf("two namespaces must not share a PV name, both got %q", a)
	}
	for _, n := range []string{a, b} {
		if !strings.HasSuffix(n, "-pv") {
			t.Errorf("%q should be suffixed -pv", n)
		}
	}
	if !strings.Contains(a, "team-a") {
		t.Errorf("%q should carry the namespace", a)
	}
}

// TestRenderDeploymentHostAliases pins the pod spec's hostAliases: one item
// per entry with its names listed, every address and name quoted, written
// after the image pull secrets and before the node selector, and absent when
// unset.
func TestRenderDeploymentHostAliases(t *testing.T) {
	k := baseKube()
	k.Placement.NodeSelector = map[string]string{"zone": "a"}
	in := plainInput(k)
	in.ExtraHosts = []spec.ExtraHost{
		{IP: "10.0.0.5", Hostnames: []string{"mq1.internal", "mq1"}},
		{IP: "2001:db8::5", Hostnames: []string{"mq2"}},
	}
	out := mustRender(t, in)
	want := "      automountServiceAccountToken: false\n" +
		"      hostAliases:\n" +
		"      - ip: \"10.0.0.5\"\n" +
		"        hostnames:\n" +
		"        - \"mq1.internal\"\n" +
		"        - \"mq1\"\n" +
		"      - ip: \"2001:db8::5\"\n" +
		"        hostnames:\n" +
		"        - \"mq2\"\n" +
		"      nodeSelector:\n"
	if !strings.Contains(out, want) {
		t.Errorf("hostAliases missing or misplaced, want:\n%s\ngot:\n%s", want, out)
	}
	in.ExtraHosts = nil
	if out := mustRender(t, in); strings.Contains(out, "hostAliases") {
		t.Errorf("no extra hosts set, so no hostAliases may be written:\n%s", out)
	}
}

// TestRenderDeploymentHostAliasesSkipsHostGateway pins that kubernetes has no
// host-gateway: that entry is left out while the address entries still render.
func TestRenderDeploymentHostAliasesSkipsHostGateway(t *testing.T) {
	in := plainInput(baseKube())
	in.ExtraHosts = []spec.ExtraHost{
		{IP: spec.HostGateway, Hostnames: []string{"host.docker.internal"}},
		{IP: "10.0.0.5", Hostnames: []string{"mq1"}},
	}
	out := mustRender(t, in)
	if want := "      hostAliases:\n      - ip: \"10.0.0.5\"\n        hostnames:\n        - \"mq1\"\n"; !strings.Contains(out, want) {
		t.Errorf("the address entry must render, want:\n%s\ngot:\n%s", want, out)
	}
	if strings.Contains(out, "host-gateway") || strings.Contains(out, "host.docker.internal") {
		t.Errorf("the host-gateway entry must be left out:\n%s", out)
	}
}

// TestRenderDeploymentHostAliasesOnlyHostGateway pins that a list holding only
// host-gateway entries writes no hostAliases block at all.
func TestRenderDeploymentHostAliasesOnlyHostGateway(t *testing.T) {
	in := plainInput(baseKube())
	in.ExtraHosts = []spec.ExtraHost{{IP: spec.HostGateway, Hostnames: []string{"host.docker.internal"}}}
	if out := mustRender(t, in); strings.Contains(out, "hostAliases") {
		t.Errorf("only host-gateway entries, so no hostAliases may be written:\n%s", out)
	}
}

// TestAffinityConversionRefusesWhatItCannotWrite: the user's affinity block is
// converted node by node (yamlEntries, yamlValue), and what cannot be written
// as a value is refused with a message that names no key or value: a key that
// is not plain text, an empty value at the top, inside a mapping or inside a
// list, and a node that is no mapping, list or scalar. An alias is followed.
func TestAffinityConversionRefusesWhatItCannotWrite(t *testing.T) {
	for _, c := range []struct {
		name, doc, want string
	}{
		{"key not plain text", "? - a\n: b\n", "a key is not plain text"},
		{"empty value", "a:\n", "a value is empty"},
		{"empty value in a mapping", "a:\n  b:\n", "a value is empty"},
		{"empty value in a list", "a:\n- x\n- \n", "a value is empty"},
	} {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(c.doc), &doc); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		_, err := yamlEntries(doc.Content[0], false)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
	if _, err := yamlValue(&yaml.Node{Kind: yaml.DocumentNode}, false); err == nil ||
		!strings.Contains(err.Error(), "not a mapping, a list or a scalar") {
		t.Errorf("document node: err = %v, want the refusal", err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("a: &w 100\nb: *w\n"), &doc); err != nil {
		t.Fatal(err)
	}
	if es, err := yamlEntries(doc.Content[0], false); err != nil || len(es) != 2 {
		t.Errorf("alias: entries = %d, err = %v, want 2 and nil", len(es), err)
	}
}

// TestPlainKeyQuotesWhatAReaderWouldMisread: an empty key and a word a YAML
// reader takes for a boolean or null are data, written quoted; a plain word is
// written bare.
func TestPlainKeyQuotesWhatAReaderWouldMisread(t *testing.T) {
	for key, want := range map[string]bool{
		"": false, "true": false, "No": false, "null": false, "1a": false, "a-b": false,
		"weight": true, "topologyKey": true, "k8s": true,
	} {
		if got := plainKey(key); got != want {
			t.Errorf("plainKey(%q) = %v, want %v", key, got, want)
		}
	}
}
