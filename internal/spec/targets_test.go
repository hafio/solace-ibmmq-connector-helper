package spec

import (
	"slices"
	"testing"
)

// TestParseEnvNetworkPortsKeepTheText pins that network.ports is a list of
// strings in the module's grammar: a bare YAML number lands as its text, and
// nothing is parsed or trimmed at load -- the module's check holds each entry
// to its grammar, and PortText writes it.
func TestParseEnvNetworkPortsKeepTheText(t *testing.T) {
	e, err := ParseEnv([]byte(`docker:
  network:
    mode: bridge
    ports:
    - 8090
    - "8080:8090"
    - 127.0.0.1:9000:9000/udp
podman:
  network:
    ports:
    - 8090
`))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := e.Docker.Network.Ports, []string{"8090", "8080:8090", "127.0.0.1:9000:9000/udp"}; !slices.Equal(got, want) {
		t.Errorf("docker ports = %q, want %q", got, want)
	}
	if e.Docker.Network.Mode != "bridge" {
		t.Errorf("docker network mode = %q, want bridge", e.Docker.Network.Mode)
	}
	if got, want := e.Podman.Network.Ports, []string{"8090"}; !slices.Equal(got, want) {
		t.Errorf("podman ports = %q, want %q", got, want)
	}
}

// TestPortText pins how a network.ports entry is published: a bare port N as
// N:N, a bind address and a protocol kept, and an entry the module's check
// refuses returned as written (validate has reported it before anything
// renders).
func TestPortText(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"8090", "8090:8090"},
		{"8080:8090", "8080:8090"},
		{"127.0.0.1:9000:9000", "127.0.0.1:9000:9000"},
		{"8090/udp", "8090:8090/udp"},
		{"abc", "abc"},
		{"1:2:3:4", "1:2:3:4"},
	} {
		if got := PortText(c.in); got != c.want {
			t.Errorf("PortText(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestApplyDockerDefaultsFillsMissing pins every docker default ParseEnv fills
// before the module's check: cli, name, projectName, runAs, imagePullPolicy
// and readOnlyRoot. restart, compose and context are left unset, and an
// omitted network.ports publishes nothing.
func TestApplyDockerDefaultsFillsMissing(t *testing.T) {
	e, err := ParseEnv([]byte("docker:\n  libs:\n    dir: /host/libs\n"))
	if err != nil {
		t.Fatal(err)
	}
	d := e.Docker
	if d == nil {
		t.Fatal("docker section not parsed")
	}
	for _, c := range []struct{ key, got, want string }{
		{"cli", d.CLI, DefaultDockerCommand},
		{"name", d.Name, DefaultConnectorName},
		// Unlike ports, projectName IS defaulted: the compose project is not an
		// exposure decision, and leaving it empty would hand the grouping back to
		// compose's basename-of-the-directory guess.
		{"projectName", d.ProjectName, DefaultComposeProject},
		// The module's compose renderer writes always for an unset restart, so
		// the tool fills none (TestRenderFull_Minimal pins the line).
		{"restart", d.Restart, ""},
		// The image declares no USER, so an unset runAs must not mean root.
		{"runAs", d.RunAs, DefaultRunAs},
		{"imagePullPolicy", d.ImagePullPolicy, DefaultPullPolicy},
		{"compose", d.Compose, ""},
		{"context", d.Context, ""},
	} {
		if c.got != c.want {
			t.Errorf("docker.%s = %q, want %q", c.key, c.got, c.want)
		}
	}
	if d.ReadOnlyRoot == nil || !*d.ReadOnlyRoot {
		t.Errorf("docker.readOnlyRoot = %v, want true", d.ReadOnlyRoot)
	}
	// Publishing a port is an exposure decision, so an omitted ports: stays
	// omitted rather than defaulting to the management port.
	if len(d.Network.Ports) != 0 || d.Network.Mode != "" {
		t.Errorf("network = %+v, want nothing published and the engine's own mode", d.Network)
	}
	if d.Libs == nil || d.Libs.Dir != "/host/libs" {
		t.Errorf("libs = %+v, want dir /host/libs", d.Libs)
	}
}

func TestApplyDockerDefaultsOverrideWins(t *testing.T) {
	e, err := ParseEnv([]byte(`docker:
  cli: docker
  compose: standalone
  context: foo
  name: custom-name
  projectName: custom-project
  restart: always
  runAs: default
  imagePullPolicy: always
  readOnlyRoot: false
`))
	if err != nil {
		t.Fatal(err)
	}
	d := e.Docker
	for _, c := range []struct{ key, got, want string }{
		{"cli", d.CLI, "docker"},
		{"compose", d.Compose, "standalone"},
		{"context", d.Context, "foo"},
		{"name", d.Name, "custom-name"},
		// projectName is its own key, not derived from name: a custom name must
		// not drag the project along with it.
		{"projectName", d.ProjectName, "custom-project"},
		{"restart", d.Restart, "always"},
		{"runAs", d.RunAs, RunAsDefault},
		{"imagePullPolicy", d.ImagePullPolicy, "always"},
	} {
		if c.got != c.want {
			t.Errorf("docker.%s = %q, want the written %q", c.key, c.got, c.want)
		}
	}
	if d.ReadOnlyRoot == nil || *d.ReadOnlyRoot {
		t.Errorf("docker.readOnlyRoot = %v, want the written false", d.ReadOnlyRoot)
	}
}

// TestApplyDefaultsNormalizeRunAs pins the runAs step before the module's
// check, which takes uid:gid or default only: a bare uid gains the image's
// group 0 on both engines, and a pair is kept as written.
func TestApplyDefaultsNormalizeRunAs(t *testing.T) {
	e, err := ParseEnv([]byte("docker:\n  runAs: 2000\npodman:\n  runAs: \"2000:3000\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if e.Docker.RunAs != "2000:0" {
		t.Errorf("docker.runAs = %q, want a bare uid read as 2000:0", e.Docker.RunAs)
	}
	if e.Podman.RunAs != "2000:3000" {
		t.Errorf("podman.runAs = %q, want the written pair", e.Podman.RunAs)
	}
}

// TestApplyPodmanDefaultsFillsMissing pins the podman defaults: name, restart
// (systemd's always), runAs, imagePullPolicy and readOnlyRoot; rootful stays
// false and nothing is published unless asked.
func TestApplyPodmanDefaultsFillsMissing(t *testing.T) {
	e, err := ParseEnv([]byte("podman: {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	p := e.Podman
	if p == nil {
		t.Fatal("podman section not parsed")
	}
	for _, c := range []struct{ key, got, want string }{
		{"name", p.Name, DefaultConnectorName},
		{"restart", p.Restart, DefaultPodmanRestart},
		{"runAs", p.RunAs, DefaultRunAs},
		{"imagePullPolicy", p.ImagePullPolicy, DefaultPullPolicy},
	} {
		if c.got != c.want {
			t.Errorf("podman.%s = %q, want %q", c.key, c.got, c.want)
		}
	}
	if p.ReadOnlyRoot == nil || !*p.ReadOnlyRoot || p.Rootful {
		t.Errorf("podman readOnlyRoot = %v, rootful = %v; want true and false", p.ReadOnlyRoot, p.Rootful)
	}
	if len(p.Network.Ports) != 0 || p.Libs != nil {
		t.Errorf("network = %+v, libs = %+v; want nothing published and no libs", p.Network, p.Libs)
	}
}

func TestApplyPodmanDefaultsOverrideWins(t *testing.T) {
	e, err := ParseEnv([]byte(`podman:
  rootful: true
  name: custom-name
  restart: on-failure
  runAs: "2000:2000"
  imagePullPolicy: newer
  readOnlyRoot: false
  network:
    ports:
    - 9000
`))
	if err != nil {
		t.Fatal(err)
	}
	p := e.Podman
	if p.Name != "custom-name" || p.Restart != "on-failure" || p.RunAs != "2000:2000" || p.ImagePullPolicy != "newer" {
		t.Errorf("name/restart/runAs/imagePullPolicy = %q/%q/%q/%q", p.Name, p.Restart, p.RunAs, p.ImagePullPolicy)
	}
	if !p.Rootful || p.ReadOnlyRoot == nil || *p.ReadOnlyRoot {
		t.Errorf("rootful = %v, readOnlyRoot = %v; want the written true and false", p.Rootful, p.ReadOnlyRoot)
	}
	if !slices.Equal(p.Network.Ports, []string{"9000"}) {
		t.Errorf("ports = %q, want [9000]", p.Network.Ports)
	}
}

// TestSectionCommand pins the command line the runner runs until the module's
// clients take the client keys over: each word of the cli, then --kubeconfig
// and --context, each only when stated, with a Windows file path's backslashes
// turned to '/'. Every value is one argv entry named by its key -- a context
// file holding a space stays one entry and is never split again.
func TestSectionCommand(t *testing.T) {
	for _, c := range []struct {
		name, cli, file, context string
		argv, keys               []string
	}{
		{"cli", "kubectl", "", "", []string{"kubectl"}, []string{"kubernetes.cli"}},
		{"kubeconfig", "oc", "/home/u/.kube/prod", "",
			[]string{"oc", "--kubeconfig", "/home/u/.kube/prod"},
			[]string{"kubernetes.cli", "kubernetes.contextFile", "kubernetes.contextFile"}},
		{"Windows path", "kubectl", `C:\Users\u\.kube\config`, "",
			[]string{"kubectl", "--kubeconfig", "C:/Users/u/.kube/config"},
			[]string{"kubernetes.cli", "kubernetes.contextFile", "kubernetes.contextFile"}},
		{"path with a space", "kubectl", "/home/u/my kube/config", "",
			[]string{"kubectl", "--kubeconfig", "/home/u/my kube/config"},
			[]string{"kubernetes.cli", "kubernetes.contextFile", "kubernetes.contextFile"}},
		{"context", "kubectl", "", "prod", []string{"kubectl", "--context", "prod"},
			[]string{"kubernetes.cli", "kubernetes.context", "kubernetes.context"}},
		{"both", "kubectl", "/k/config", "prod",
			[]string{"kubectl", "--kubeconfig", "/k/config", "--context", "prod"},
			[]string{"kubernetes.cli", "kubernetes.contextFile", "kubernetes.contextFile", "kubernetes.context", "kubernetes.context"}},
		{"words of the cli", "lima kubectl", "", "", []string{"lima", "kubectl"}, []string{"kubernetes.cli", "kubernetes.cli"}},
	} {
		got := SectionCommand("kubernetes", c.cli, c.file, c.context)
		if !slices.Equal(got.Argv, c.argv) || !slices.Equal(got.Keys, c.keys) {
			t.Errorf("%s: SectionCommand = %q named %q, want %q named %q", c.name, got.Argv, got.Keys, c.argv, c.keys)
		}
	}
}

// TestOverrideCommand pins a --command value as a command line: split on
// whitespace, every entry named by the flag, and String joins it back. A blank
// value is no entry, with the flag kept as its one key for the guard to name.
func TestOverrideCommand(t *testing.T) {
	got := OverrideCommand("--command", " lima  podman ")
	if !slices.Equal(got.Argv, []string{"lima", "podman"}) || !slices.Equal(got.Keys, []string{"--command", "--command"}) {
		t.Errorf("OverrideCommand = %q named %q, want [lima podman] named --command", got.Argv, got.Keys)
	}
	if got.String() != "lima podman" {
		t.Errorf("String() = %q, want %q", got.String(), "lima podman")
	}
	if empty := OverrideCommand("--command", "  "); len(empty.Argv) != 0 || !slices.Equal(empty.Keys, []string{"--command"}) {
		t.Errorf("a blank value is no entry named by the flag, got %q named %q", empty.Argv, empty.Keys)
	}
}

// TestSectionCommandLines pins each section's command line: docker's cli
// (docker when unset) with its context, podman always podman, and kubernetes'
// cli (kubectl when unset) with its context file and context. Each is nil-safe.
func TestSectionCommandLines(t *testing.T) {
	var nd *Docker
	var np *Podman
	var nk *Kubernetes
	e, err := ParseEnv([]byte(`docker:
  context: remote
podman:
  rootful: true
kubernetes:
  cli: oc
  contextFile: /k/config
  context: prod
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		what string
		got  Command
		want string
	}{
		{"nil docker", nd.CommandLine(), "docker"},
		{"nil podman", np.CommandLine(), "podman"},
		{"nil kubernetes", nk.CommandLine(), "kubectl"},
		{"zero docker", (&Docker{}).CommandLine(), "docker"},
		{"zero kubernetes", (&Kubernetes{}).CommandLine(), "kubectl"},
		{"docker", e.Docker.CommandLine(), "docker --context remote"},
		{"podman", e.Podman.CommandLine(), "podman"},
		{"kubernetes", e.Kubernetes.CommandLine(), "oc --kubeconfig /k/config --context prod"},
	} {
		if c.got.String() != c.want {
			t.Errorf("%s CommandLine() = %q, want %q", c.what, c.got.String(), c.want)
		}
		if len(c.got.Keys) != len(c.got.Argv) {
			t.Errorf("%s CommandLine() names %d entries of %d", c.what, len(c.got.Keys), len(c.got.Argv))
		}
	}
	if k := e.Docker.CommandLine().Keys; !slices.Equal(k, []string{"docker.cli", "docker.context", "docker.context"}) {
		t.Errorf("docker CommandLine() keys = %q", k)
	}
	if k := np.CommandLine().Keys; !slices.Equal(k, []string{"podman"}) {
		t.Errorf("podman CommandLine() keys = %q, want the section", k)
	}
}

// TestEffectiveHealthShowDetails pins the show-details default: always, for a
// nil Defaults and an unset key, so /actuator/health names its components;
// an operator's own value is kept as written.
func TestEffectiveHealthShowDetails(t *testing.T) {
	tests := []struct {
		name string
		d    *Defaults
		want string
	}{
		{"nil receiver", nil, DefaultHealthShowDetails},
		{"unset", &Defaults{}, DefaultHealthShowDetails},
		{"set", &Defaults{Management: Management{HealthShowDetails: "when-authorized"}}, "when-authorized"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.d.EffectiveHealthShowDetails(); got != tt.want {
				t.Errorf("EffectiveHealthShowDetails() = %q, want %q", got, tt.want)
			}
		})
	}
	if DefaultHealthShowDetails != "always" {
		t.Errorf("DefaultHealthShowDetails = %q, want always", DefaultHealthShowDetails)
	}
}

func TestEffectiveManagementPort(t *testing.T) {
	tests := []struct {
		name string
		d    *Defaults
		want int
	}{
		{"nil receiver", nil, DefaultMgmtPort},
		{"unset port", &Defaults{}, DefaultMgmtPort},
		{"set port", &Defaults{Management: Management{Port: 9091}}, 9091},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.d.EffectiveManagementPort(); got != tt.want {
				t.Errorf("EffectiveManagementPort() = %d, want %d", got, tt.want)
			}
		})
	}
}
