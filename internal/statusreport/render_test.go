package statusreport

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/output"
)

// sample builds a two-instance kubernetes report: one healthy, one crash
// looping. Every rendering test works from this, so a change in one view's
// shape is visible against the same facts in the other.
func sample() Report {
	code := 137
	return Report{
		Platform:  "kubernetes",
		Namespace: "prod",
		Group:     "solmq-connector",
		Workload: &Workload{
			Deployment: "solmq-connector", Ready: 1, Desired: 2, UpToDate: 1, Available: 2,
			Service: "solmq-connector", ServicePorts: []string{"8090/TCP"},
		},
		Instances: []Instance{
			{
				Name: "pod-a", Namespace: "prod",
				Container: &Container{
					State: StateRunning, Ready: "yes", Health: NotApplicable, Restarts: intp(0),
					Age: "3d7h", Image: "solace/x:2.14.1", Digest: "sha256:9f2a1c",
					Node: "node-a", StartedAt: "2026-08-18T04:12:07Z",
					CPU:    &Resource{Used: "120m", Limit: "1", Percent: "12%"},
					Memory: &Resource{Used: "512Mi", Limit: "1Gi", Percent: "50%"},
					Components: []Component{
						{Kind: "configmap", Name: "solmq-connector-config", Status: "present", Detail: "/app/external/spring/config/application.yml"},
						{Kind: "secret", Name: "solmq-connector-stores", Status: "MISSING"},
					},
				},
				Application: &Application{
					LeaderElectionMode: "active_standby", LeaderElectionState: "active",
					Health: "UP", Uptime: "3d 4h 31m", Version: "2.14.1",
					Java: "openjdk 17.0.9", Config: "/app/external/spring/config/application.yml",
					Heap:             &Resource{Used: "412Mi", Limit: "1Gi", Percent: "40%"},
					HealthComponents: []NameStatus{{"solace", "UP"}, {"ibmmq", "UP"}},
					Workflows:        []Workflow{{ID: "0", State: "running"}, {ID: "10", State: "stopped"}},
				},
			},
			{
				Name: "pod-b", Namespace: "prod",
				Container: &Container{
					State: StateRestarting, Reason: "CrashLoopBackOff", Ready: "no", Health: NotApplicable,
					Restarts: intp(7), ExitCode: &code, Age: "3d7h",
					Image: "solace/x:2.13.0", ImageExpected: "solace/x:2.14.1",
				},
				Error: "could not run the status script: command terminated with exit code 126",
			},
		},
	}
}

// levelName spells a level for a dump: the tag it prints with, or "none" for a value only read.
func levelName(l output.Level) string {
	switch l {
	case output.LevelNone:
		return "none"
	case output.LevelOK:
		return "ok"
	case output.LevelWarn:
		return "warn"
	case output.LevelFail:
		return "fail"
	case output.LevelSkip:
		return "skip"
	}
	return "info"
}

// dump writes the nodes as one line each, children indented two columns, so a test reads the
// data the way a person reads the report: its headings, its rows and the level of each.
func dump(nodes []Node, depth int) string {
	var b strings.Builder
	pad := strings.Repeat("  ", depth)
	for _, n := range nodes {
		switch n.Kind {
		case NodeSection:
			b.WriteString(pad + "== " + n.Title + "\n")
			b.WriteString(dump(n.Nodes, depth+1))
		case NodeGroup:
			b.WriteString(pad + "-- " + n.Title + "\n")
			b.WriteString(dump(n.Nodes, depth+1))
		case NodeRow:
			b.WriteString(pad + "[" + levelName(n.Level) + "] " + n.Key + " = " + n.Value + "\n")
		case NodeTable:
			b.WriteString(pad + "table " + strings.Join(n.Header, "|") + "\n")
			for _, r := range n.Rows {
				b.WriteString(pad + "  [" + levelName(r.Level) + "] " + strings.Join(r.Cells, "|") + "\n")
			}
		case NodeNote:
			b.WriteString(pad + "[" + levelName(n.Level) + "] " + n.Text + "\n")
		case NodeLine:
			b.WriteString(pad + "line " + n.Text + "\n")
		}
	}
	return b.String()
}

func render(t *testing.T, r Report, v View, l Level) string {
	t.Helper()
	return dump(Build(r, v, l), 0)
}

func TestBuildContainerViewBasic(t *testing.T) {
	got := render(t, sample(), ViewContainer, LevelBasic)
	for _, must := range []string{
		"== kubernetes  prod / solmq-connector\n",
		"  table NAME|STATE|READY|RESTARTS|AGE|IMAGE\n",
		"    [ok] pod-a|running|yes|0|3d7h|solace/x:2.14.1\n",
		// A crash loop needs a person.
		"    [fail] pod-b|restarting (CrashLoopBackOff)|no|7|3d7h|solace/x:2.13.0\n",
		// One of two replicas is ready: not there yet. The service is only read.
		"  [warn] deployment = solmq-connector  1/2 ready, 1 up-to-date, 2 available\n",
		"  [none] service = solmq-connector  8090/TCP\n",
	} {
		if !strings.Contains(got, must) {
			t.Errorf("container view is missing %q, got:\n%s", must, got)
		}
	}
	// The basic level has no NODE column and no per-instance detail group.
	if strings.Contains(got, "NODE") || strings.Contains(got, "digest") {
		t.Errorf("basic level must not carry the details columns, got:\n%s", got)
	}
	// A kubernetes table reports readiness, never a healthcheck verdict.
	if strings.Contains(got, "HEALTH") {
		t.Errorf("kubernetes reports READY, not HEALTH, got:\n%s", got)
	}
}

func TestBuildContainerViewDetails(t *testing.T) {
	got := render(t, sample(), ViewContainer, LevelDetails)
	for _, must := range []string{
		"NODE",
		"node-a",
		"  -- pod-a\n",
		"    [none] digest = sha256:9f2a1c\n",
		"    [none] cpu = 120m of 1 (12%)\n",
		"    [none] memory = 512Mi of 1Gi (50%)\n",
		"    -- components\n",
		"      table KIND|NAME|STATUS|MOUNT\n",
		"        [none] configmap|solmq-connector-config|present|/app/external/spring/config/application.yml\n",
		"        [none] secret|solmq-connector-stores|MISSING|\n",
		// Only ever set on a mismatch, so its presence is the finding, and it is not there yet.
		"    [warn] image-expected = solace/x:2.14.1  (env.yaml -- this instance is not running the configured image)\n",
	} {
		if !strings.Contains(got, must) {
			t.Errorf("details view is missing %q, got:\n%s", must, got)
		}
	}
	// pod-b collected no resources, so its group carries no resource rows at all rather
	// than rows saying unknown.
	detail := got[strings.Index(got, "-- pod-b\n"):]
	if strings.Contains(detail, "cpu") {
		t.Errorf("an instance with no sample must not carry a cpu row:\n%s", detail)
	}
}

func TestBuildContainerViewDockerUsesHealthColumn(t *testing.T) {
	r := Report{
		Platform: "docker",
		Instances: []Instance{{
			Name: "solmq-connector", Group: "eg",
			Container: &Container{State: StateRunning, Health: "healthy", Ready: NotApplicable, Age: "3d7h", Image: "solace/x:2.14.1"},
		}},
	}
	got := render(t, r, ViewContainer, LevelBasic)
	if !strings.Contains(got, "HEALTH") {
		t.Errorf("docker reports the engine healthcheck verdict, got:\n%s", got)
	}
	if strings.Contains(got, "READY") {
		t.Errorf("docker has no readiness concept, got:\n%s", got)
	}
	if strings.Contains(got, "NODE") {
		t.Errorf("only kubernetes has nodes, got:\n%s", got)
	}
}

// TestBuildContainerViewPodmanReportsTheHealthVerdict is the podman half of
// the pair with the docker test above. The two platforms share one build
// branch, so this pins that the verdict a quadlet's HealthCmd produces
// actually reaches the table -- and that a container without a healthcheck
// still falls back to n/a rather than an empty cell.
func TestBuildContainerViewPodmanReportsTheHealthVerdict(t *testing.T) {
	r := Report{
		Platform: "podman",
		Instances: []Instance{
			{
				Name: "solmq-connector", Group: "eg",
				Container: &Container{State: StateRunning, Health: "healthy", Ready: NotApplicable, Age: "3d7h", Image: "solace/x:2.14.1"},
			},
			{
				Name: "solmq-legacy", Group: "eg",
				Container: &Container{State: StateRunning, Health: NotApplicable, Ready: NotApplicable, Age: "1h", Image: "solace/x:2.14.1"},
			},
		},
	}
	got := render(t, r, ViewContainer, LevelBasic)
	if !strings.Contains(got, "HEALTH") {
		t.Errorf("podman reports the engine healthcheck verdict, got:\n%s", got)
	}
	if !strings.Contains(got, "[ok] solmq-connector|running|healthy|") {
		t.Errorf("the verdict the quadlet healthcheck produced is missing, got:\n%s", got)
	}
	if !strings.Contains(got, "[ok] solmq-legacy|running|"+NotApplicable+"|") {
		t.Errorf("a container with no healthcheck must still read %q, got:\n%s", NotApplicable, got)
	}
	if strings.Contains(got, "READY") {
		t.Errorf("podman has no readiness concept, got:\n%s", got)
	}
}

func TestBuildContainerViewAllNamespacesLeadsWithNamespace(t *testing.T) {
	// Under --all instances come from anywhere, so the run has no one namespace
	// to put in the heading and each row carries its own.
	r := Report{
		Platform: "kubernetes",
		Instances: []Instance{
			{Name: "pod-a", Namespace: "prod", Container: &Container{State: StateRunning, Ready: "yes", Age: "1h0m", Image: "solace/x:1"}},
			{Name: "pod-b", Namespace: "dev", Container: &Container{State: StateRunning, Ready: "yes", Age: "2h0m", Image: "solace/x:1"}},
		},
	}
	got := render(t, r, ViewContainer, LevelBasic)
	if !strings.Contains(got, "table NAMESPACE|NAME|") {
		t.Errorf("a cluster-wide report needs the namespace column, got:\n%s", got)
	}
	if !strings.Contains(got, "[ok] prod|pod-a|") || !strings.Contains(got, "[ok] dev|pod-b|") {
		t.Errorf("both namespaces should appear, got:\n%s", got)
	}
}

// intp is a known restart count.
func intp(n int) *int { return &n }

// TestRestartsNotKnownReadsUnknownEverywhere pins G4: a count systemd did not report is
// `unknown` in the table, a detail row says why, the JSON leaves the field out, and a known
// 0 still prints as 0.
func TestRestartsNotKnownReadsUnknownEverywhere(t *testing.T) {
	r := Report{
		Platform: "podman",
		Instances: []Instance{
			{Name: "solmq-a", Container: &Container{State: StateRunning, Health: "healthy", Ready: NotApplicable, Age: "1h", Image: "solace/x:1"}},
			{Name: "solmq-b", Container: &Container{State: StateRunning, Health: "healthy", Ready: NotApplicable, Age: "1h", Image: "solace/x:1",
				Restarts: intp(0), RestartSource: "systemd"}},
		},
	}
	got := render(t, r, ViewContainer, LevelDetails)
	for _, must := range []string{
		"[ok] solmq-a|running|healthy|unknown|1h|solace/x:1\n",
		"[ok] solmq-b|running|healthy|0|1h|solace/x:1\n",
		"    [none] restarts = (unknown: systemd did not report NRestarts)\n",
		"    [none] restarts = 0 (from systemd)\n",
	} {
		if !strings.Contains(got, must) {
			t.Errorf("view is missing %q, got:\n%s", must, got)
		}
	}
	doc, err := JSON(r)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(doc, `"restarts"`); n != 1 || !strings.Contains(doc, `"restarts": 0`) {
		t.Errorf("only the known count belongs in the document, as 0, got:\n%s", doc)
	}
	var round Report
	if err := json.Unmarshal([]byte(doc), &round); err != nil {
		t.Fatal(err)
	}
	if round.Instances[0].Container.Restarts != nil || round.Instances[1].Container.Restarts == nil {
		t.Errorf("the unknown count must stay unknown and the known 0 known across the document")
	}
}

// TestContainerLevelFollowsTheTable pins choice 1a, condition by condition: what needs a
// person is fail, what is on its way is warn, and a healthy instance is ok.
func TestContainerLevelFollowsTheTable(t *testing.T) {
	code := 137
	cases := []struct {
		name string
		kube bool
		c    Container
		want output.Level
	}{
		{"kubernetes running and ready", true, Container{State: StateRunning, Ready: "yes"}, output.LevelOK},
		{"kubernetes running, not ready yet", true, Container{State: StateRunning, Ready: "no"}, output.LevelWarn},
		{"kubernetes restarted while serving", true, Container{State: StateRunning, Ready: "yes", Restarts: intp(2)}, output.LevelWarn},
		{"docker healthy", false, Container{State: StateRunning, Health: "healthy"}, output.LevelOK},
		{"docker with no healthcheck", false, Container{State: StateRunning, Health: NotApplicable}, output.LevelOK},
		{"docker starting", false, Container{State: StateRunning, Health: "starting"}, output.LevelWarn},
		{"docker unhealthy", false, Container{State: StateRunning, Health: "unhealthy"}, output.LevelFail},
		{"docker restarted while serving", false, Container{State: StateRunning, Health: "healthy", Restarts: intp(1)}, output.LevelWarn},
		{"podman restarts known to be 0", false, Container{State: StateRunning, Health: "healthy", Restarts: intp(0)}, output.LevelOK},
		{"podman restarts not known is never a warning", false, Container{State: StateRunning, Health: "healthy"}, output.LevelOK},
		{"exited", false, Container{State: StateExited, ExitCode: &code}, output.LevelFail},
		{"a crash loop is restarting", true, Container{State: StateRestarting, Reason: "CrashLoopBackOff"}, output.LevelFail},
		{"docker restarting", false, Container{State: StateRestarting}, output.LevelFail},
		{"waiting with a crash loop reason", true, Container{State: StateWaiting, Reason: "CrashLoopBackOff"}, output.LevelFail},
		{"waiting on an image pull", true, Container{State: StateWaiting, Reason: "ImagePullBackOff"}, output.LevelFail},
		{"waiting on a bad config", true, Container{State: StateWaiting, Reason: "CreateContainerConfigError"}, output.LevelFail},
		{"waiting while created", true, Container{State: StateWaiting, Reason: "ContainerCreating"}, output.LevelWarn},
		{"waiting while initialising", true, Container{State: StateWaiting, Reason: "PodInitializing"}, output.LevelWarn},
		{"waiting with no reason (a pending pod, a created container)", false, Container{State: StateWaiting}, output.LevelWarn},
		{"paused", false, Container{State: StatePaused}, output.LevelWarn},
		{"unknown", true, Container{State: StateUnknown}, output.LevelFail},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := containerLevel(c.kube, &c.c); got != c.want {
				t.Errorf("containerLevel = %s, want %s", levelName(got), levelName(c.want))
			}
		})
	}
}

func TestWorkloadLevelIsFailWhenNoReplicaIsReady(t *testing.T) {
	cases := []struct {
		name string
		w    Workload
		want output.Level
	}{
		{"all ready", Workload{Ready: 2, Desired: 2}, output.LevelOK},
		{"short of replicas", Workload{Ready: 1, Desired: 2}, output.LevelWarn},
		{"none ready", Workload{Ready: 0, Desired: 2}, output.LevelFail},
		{"scaled to zero", Workload{}, output.LevelOK},
	}
	for _, c := range cases {
		if got := workloadLevel(&c.w); got != c.want {
			t.Errorf("%s: level = %s, want %s", c.name, levelName(got), levelName(c.want))
		}
	}
}

func TestHealthAndPartLevels(t *testing.T) {
	cases := []struct {
		status           string
		wantHealth, part output.Level
	}{
		{"UP", output.LevelOK, output.LevelOK},
		{"up", output.LevelOK, output.LevelOK},
		{"DOWN", output.LevelFail, output.LevelWarn},
		{"RECONNECTING", output.LevelWarn, output.LevelWarn},
		{"OUT_OF_SERVICE", output.LevelWarn, output.LevelWarn},
	}
	for _, c := range cases {
		if got := healthLevel(c.status); got != c.wantHealth {
			t.Errorf("healthLevel(%q) = %s, want %s", c.status, levelName(got), levelName(c.wantHealth))
		}
		if got := partLevel(c.status); got != c.part {
			t.Errorf("partLevel(%q) = %s, want %s", c.status, levelName(got), levelName(c.part))
		}
	}
}

func TestWorkflowLevelFailsOnlyARunningWorkflowThatIsNotConnected(t *testing.T) {
	down := []NameStatus{{Name: "mq", Status: "DOWN"}}
	cases := []struct {
		name string
		w    Workflow
		want output.Level
	}{
		{"running and connected", Workflow{State: "running"}, output.LevelOK},
		{"running, not connected", Workflow{State: "running", Degraded: down}, output.LevelFail},
		{"stopped", Workflow{State: "stopped"}, output.LevelWarn},
		{"stopped with a binder down", Workflow{State: "stopped", Degraded: down}, output.LevelWarn},
	}
	for _, c := range cases {
		if got := workflowLevel(c.w); got != c.want {
			t.Errorf("%s: level = %s, want %s", c.name, levelName(got), levelName(c.want))
		}
	}
}

func TestBuildApplicationViewBasicAndDetails(t *testing.T) {
	basic := render(t, sample(), ViewApplication, LevelBasic)
	if !strings.Contains(basic, "== kubernetes  prod / solmq-connector / pod-a\n") {
		t.Errorf("instance heading missing, got:\n%s", basic)
	}
	for _, must := range []string{
		// The leader-election answer is read, not judged: a standby is as healthy as the active.
		"  [none] leader-election mode = active_standby\n",
		"  [none] leader-election state = active\n",
		"  [ok] health = UP\n",
		"  -- workflows\n",
		"    [ok] 0 = running\n",
		"    [warn] 10 = stopped\n",
	} {
		if !strings.Contains(basic, must) {
			t.Errorf("basic application block is missing %q, got:\n%s", must, basic)
		}
	}
	// Enrichment is opt-in.
	for _, mustNot := range []string{"uptime", "version", "java", "config", "heap", "health components"} {
		if strings.Contains(basic, mustNot) {
			t.Errorf("basic level must not carry %q, got:\n%s", mustNot, basic)
		}
	}
	// The container view is not in this rendering at all.
	if strings.Contains(basic, "table ") || strings.Contains(basic, "== kubernetes  prod / solmq-connector\n") {
		t.Errorf("the application view must not print the container table, got:\n%s", basic)
	}

	details := render(t, sample(), ViewApplication, LevelDetails)
	for _, must := range []string{
		"  [none] uptime = 3d 4h 31m\n",
		"  [none] version = 2.14.1\n",
		"  [none] java = openjdk 17.0.9\n",
		"  [none] config = /app/external/spring/config/application.yml\n",
		"  [none] heap = 412Mi of 1Gi (40%)\n",
		"  -- health components\n",
		"    [ok] solace = UP\n",
		"    [ok] ibmmq = UP\n",
	} {
		if !strings.Contains(details, must) {
			t.Errorf("details application block is missing %q, got:\n%s", must, details)
		}
	}
}

func TestBuildHealthDownIsFailAndOtherWordsWarn(t *testing.T) {
	r := Report{Platform: "docker", Instances: []Instance{
		{Name: "a", Application: &Application{Health: "DOWN"}},
		{Name: "b", Application: &Application{Health: "RECONNECTING"}},
	}}
	got := render(t, r, ViewApplication, LevelBasic)
	if !strings.Contains(got, "[fail] health = DOWN\n") || !strings.Contains(got, "[warn] health = RECONNECTING\n") {
		t.Errorf("health DOWN fails and another word warns, got:\n%s", got)
	}
}

// connectionsReport is one active instance whose MQ binder is reconnecting:
// workflow 0 rides on it, workflow 1 does not.
func connectionsReport(conns []Connection, wfs []Workflow) Report {
	return Report{Platform: "kubernetes", Namespace: "prod", Group: "solmq-connector", Instances: []Instance{{
		Name: "pod-a", Namespace: "prod",
		Application: &Application{
			LeaderElectionMode: "active_standby", LeaderElectionState: "active",
			Health: "RECONNECTING", HealthDetail: `{"status":"RECONNECTING"}`,
			Connections: conns,
			Workflows:   wfs,
		},
	}}}
}

// TestBuildConnectionsAndDegradedWorkflows covers how a running workflow that
// is not connected reads: its row fails and names what holds it down, the basic
// level gets a connections group only when a binder is not UP and lists only
// those, and the details level lists every binder.
func TestBuildConnectionsAndDegradedWorkflows(t *testing.T) {
	conns := []Connection{
		{Name: "mq-conn-1", Status: "RECONNECTING", Error: "JMSWMQ0018: Failed to connect to queue manager 'QM1'"},
		{Name: "prod-solace", Status: "UP"},
	}
	wfs := []Workflow{
		{ID: "0", State: "running", Health: "UP", Degraded: []NameStatus{{Name: "mq-conn-1", Status: "RECONNECTING"}}},
		{ID: "1", State: "running", Health: "UP"},
	}

	basic := render(t, connectionsReport(conns, wfs), ViewApplication, LevelBasic)
	for _, must := range []string{
		"  -- connections\n    [warn] mq-conn-1 = RECONNECTING  JMSWMQ0018: Failed to connect to queue manager 'QM1'\n",
		"    [fail] 0 = running (mq-conn-1: RECONNECTING)\n",
		"    [ok] 1 = running\n",
	} {
		if !strings.Contains(basic, must) {
			t.Errorf("basic block is missing %q, got:\n%s", must, basic)
		}
	}
	// The group names the failing binder; the raw document is detail now.
	for _, mustNot := range []string{"prod-solace", "health-detail"} {
		if strings.Contains(basic, mustNot) {
			t.Errorf("basic level must not carry %q, got:\n%s", mustNot, basic)
		}
	}

	details := render(t, connectionsReport(conns, wfs), ViewApplication, LevelDetails)
	for _, must := range []string{
		"    [warn] mq-conn-1 = RECONNECTING  JMSWMQ0018",
		"    [ok] prod-solace = UP\n",
		"health-detail",
	} {
		if !strings.Contains(details, must) {
			t.Errorf("details block is missing %q, got:\n%s", must, details)
		}
	}

	// Every binder UP: the basic report carries no connections group at all.
	healthy := render(t, connectionsReport([]Connection{{Name: "mq-conn-1", Status: "UP"}}, wfs[1:]), ViewApplication, LevelBasic)
	if strings.Contains(healthy, "connections") {
		t.Errorf("a healthy basic report must not carry the group, got:\n%s", healthy)
	}

	// An older script sends no health document, so the raw detail is the only
	// explanation and stays at the basic level.
	old := render(t, connectionsReport(nil, []Workflow{{ID: "0", State: "running"}}), ViewApplication, LevelBasic)
	if !strings.Contains(old, `[none] health-detail = {"status":"RECONNECTING"}`) || strings.Contains(old, "connections") {
		t.Errorf("without connections the raw detail stays at the basic level, got:\n%s", old)
	}

	doc, err := JSON(connectionsReport(conns, wfs))
	if err != nil {
		t.Fatal(err)
	}
	for _, must := range []string{`"connections"`, `"degraded"`, `"health": "UP"`} {
		if !strings.Contains(doc, must) {
			t.Errorf("the json document is missing %s:\n%s", must, doc)
		}
	}
}

// TestBuildHealthDocumentInFull covers what status --raw prints: the document
// indented as JSON under its own heading, after the workflows, in place of the
// one-line health-detail copy, as lines of the document and not as rows.
func TestBuildHealthDocumentInFull(t *testing.T) {
	r := connectionsReport(nil, []Workflow{{ID: "0", State: "running"}})
	r.Instances[0].Application.HealthDocument = []byte(`{"status":"DOWN","components":{"binders":{"status":"DOWN"}}}`)
	nodes := Build(r, ViewApplication, LevelBasic)
	var lines []string
	for _, n := range nodes[0].Nodes {
		if n.Kind == NodeLine {
			lines = append(lines, n.Text)
		}
	}
	want := []string{
		"       health document",
		"         {",
		"           \"status\": \"DOWN\",",
		"           \"components\": {",
		"             \"binders\": {",
		"               \"status\": \"DOWN\"",
		"             }",
		"           }",
		"         }",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("want the document in full:\n%s\ngot:\n%s", strings.Join(want, "\n"), strings.Join(lines, "\n"))
	}
	got := dump(nodes, 0)
	if strings.Contains(got, "health-detail") {
		t.Errorf("the full document replaces the one-line copy, got:\n%s", got)
	}
	if strings.Index(got, "health document") < strings.Index(got, "-- workflows") {
		t.Errorf("the document belongs after the workflows, got:\n%s", got)
	}
}

func TestBuildFailedInstanceKeepsItsSection(t *testing.T) {
	// The whole point of the rework: an instance whose script could not run
	// still gets a section, with the failure as a fail row under the container
	// facts that explain it.
	got := render(t, sample(), ViewAll, LevelBasic)
	if !strings.Contains(got, "== kubernetes  prod / solmq-connector / pod-b\n") {
		t.Errorf("a failed instance must still get a section, got:\n%s", got)
	}
	if !strings.Contains(got, "  [fail] could not run the status script: command terminated with exit code 126\n") {
		t.Errorf("the failure should read as a fail row, got:\n%s", got)
	}
	// And the container table above it says why.
	if strings.Index(got, "restarting (CrashLoopBackOff)") > strings.Index(got, "could not run the status script") {
		t.Error("the container table should come before the application sections")
	}
}

// TestBuildADeclinedInstallIsASkipRow covers the one failure that is a choice: the operator
// said no to the install question, so the report says what it lacks without failing.
func TestBuildADeclinedInstallIsASkipRow(t *testing.T) {
	r := sample()
	r.Instances[1].Error = "the status script is not installed, and the install prompt was declined"
	r.Instances[1].Skipped = true
	got := render(t, r, ViewApplication, LevelBasic)
	if !strings.Contains(got, "  [skip] the status script is not installed, and the install prompt was declined\n") {
		t.Errorf("a declined install is a skip row, got:\n%s", got)
	}
	if strings.Contains(got, "[fail]") {
		t.Errorf("a declined install must not fail the report, got:\n%s", got)
	}
	doc, err := JSON(r)
	if err != nil || strings.Contains(doc, "Skipped") || strings.Contains(doc, "skipped") {
		t.Errorf("the choice is not part of the json document (err %v):\n%s", err, doc)
	}
}

func TestBuildNotesAreWarnRowsWithoutTheStatusLeadIn(t *testing.T) {
	r := sample()
	r.Notes = []string{"no resource usage: metrics API not available"}
	r.Instances[0].Application.Notes = []string{"status: workflows is not exposed", "a line the parser did not know"}
	got := render(t, r, ViewAll, LevelBasic)
	// A note the CLI made and a note the in-container script made read the same.
	for _, must := range []string{
		"  [warn] workflows is not exposed\n",
		"  [warn] a line the parser did not know\n",
		"[warn] no resource usage: metrics API not available\n",
	} {
		if !strings.Contains(got, must) {
			t.Errorf("missing %q, got:\n%s", must, got)
		}
	}
	if strings.Contains(got, "status:") {
		t.Errorf("the tag replaces the lead-in, got:\n%s", got)
	}
	// Run-level notes are about the collection, so they come last.
	if strings.Index(got, "no resource usage") < strings.Index(got, "leader-election mode") {
		t.Error("run-level notes belong after the facts they qualify")
	}
}

func TestBuildEmptyReport(t *testing.T) {
	if got := Build(Report{Platform: "docker"}, ViewAll, LevelBasic); len(got) != 0 {
		t.Errorf("a report with no instances builds nothing, got %v", got)
	}
}

func TestBuildInstanceWithNoContainerFactsStillReportsItsApplication(t *testing.T) {
	// An engine query that failed leaves the container half nil; the
	// application half is still worth printing, and the row is left out rather
	// than filled with dashes.
	r := Report{
		Platform:  "kubernetes",
		Namespace: "prod",
		Instances: []Instance{{Name: "pod-a", Namespace: "prod", Application: &Application{LeaderElectionState: "active"}}},
		Notes:     []string{"could not read the pod list"},
	}
	got := render(t, r, ViewAll, LevelBasic)
	if strings.Contains(got, "table ") {
		t.Errorf("no table should be built when nothing was collected, got:\n%s", got)
	}
	if !strings.Contains(got, "[none] leader-election state = active") {
		t.Errorf("the application half should still report, got:\n%s", got)
	}
}

func TestJSONIsTheSameModelTheRowsAreBuiltFrom(t *testing.T) {
	doc, err := JSON(sample())
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	var round Report
	if err := json.Unmarshal([]byte(doc), &round); err != nil {
		t.Fatalf("the document must parse back: %v", err)
	}
	if round.SchemaVersion != SchemaVersion {
		t.Errorf("schemaVersion = %d, want %d", round.SchemaVersion, SchemaVersion)
	}
	if len(round.Instances) != 2 {
		t.Fatalf("instances = %d", len(round.Instances))
	}
	if round.Instances[0].Application.Workflows[1].ID != "10" {
		t.Errorf("workflows did not survive the round trip: %+v", round.Instances[0].Application)
	}
	if round.Instances[1].Error == "" {
		t.Error("a failed instance's reason belongs in the document too")
	}
	if !strings.HasSuffix(doc, "\n") {
		t.Error("the document should end in a newline")
	}
	// Field names are a compatibility contract: assert the spellings a consumer
	// would key off, so a rename has to bump SchemaVersion deliberately.
	for _, key := range []string{
		`"schemaVersion": 2`,
		`"platform": "kubernetes"`,
		`"namespace": "prod"`,
		`"workload"`,
		`"upToDate"`,
		`"servicePorts"`,
		`"instances"`,
		`"container"`,
		`"application"`,
		`"leaderElectionState"`,
		`"healthComponents"`,
		`"workflows"`,
		`"exitCode"`,
		`"imageExpected"`,
		`"components"`,
		`"error"`,
	} {
		if !strings.Contains(doc, key) {
			t.Errorf("json document is missing %s, got:\n%s", key, doc)
		}
	}
	// A field with nothing in it is left out entirely rather than emitted as
	// null or an empty string, so a consumer can test for presence.
	if strings.Contains(doc, `"restartSource"`) {
		t.Errorf("an unset field should be omitted, got:\n%s", doc)
	}
}

func TestJSONEmptyRunIsAnEmptyList(t *testing.T) {
	doc, err := JSON(Report{Platform: "docker"})
	if err != nil {
		t.Fatal(err)
	}
	// A consumer must be able to iterate instances without a nil check.
	if !strings.Contains(doc, `"instances": []`) {
		t.Errorf("want an empty list, got:\n%s", doc)
	}
}
