package spec

import (
	"strings"
	"testing"
)

// ParseEnv's doc comment promises: "An empty/absent file yields a zero Env
// with default discovery (dir ".", "*")." Pin that contract exactly.
func TestParseEnvEmpty(t *testing.T) {
	e, err := ParseEnv([]byte(""))
	if err != nil {
		t.Fatal(err)
	}
	if e.Workflows == nil || e.Workflows.Dir != "." || e.Workflows.FilePattern != "*" {
		t.Errorf("workflows = %+v", e.Workflows)
	}
	if e.Kubernetes != nil || e.Docker != nil || e.Podman != nil {
		t.Errorf("sections should stay nil when absent: k=%+v d=%+v p=%+v", e.Kubernetes, e.Docker, e.Podman)
	}
	if e.Management != (Management{}) || e.Security.Enabled != nil || len(e.Security.Users) != 0 || e.LeaderElection.Present || e.TLS.Stores != nil {
		t.Errorf("defaults should be zero-valued: %+v", e.Defaults)
	}
}

func TestWorkflowsFromRawDefaultWhenAbsent(t *testing.T) {
	e, err := ParseEnv([]byte("docker:\n  name: x\n"))
	if err != nil {
		t.Fatal(err)
	}
	if e.Workflows.Dir != "." || e.Workflows.FilePattern != "*" {
		t.Errorf("workflows = %+v", e.Workflows)
	}
}

func TestWorkflowsFromRawDirOverride(t *testing.T) {
	e, err := ParseEnv([]byte("workflows:\n  dir: /custom/dir\n"))
	if err != nil {
		t.Fatal(err)
	}
	if e.Workflows.Dir != "/custom/dir" {
		t.Errorf("dir = %q want /custom/dir", e.Workflows.Dir)
	}
	if e.Workflows.FilePattern != "*" {
		t.Errorf("file pattern should stay default, got %q", e.Workflows.FilePattern)
	}
}

func TestWorkflowsFromRawFilePatternOverride(t *testing.T) {
	e, err := ParseEnv([]byte("workflows:\n  file_pattern: \"*.yaml\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if e.Workflows.FilePattern != "*.yaml" {
		t.Errorf("file pattern = %q want *.yaml", e.Workflows.FilePattern)
	}
	if e.Workflows.Dir != "." {
		t.Errorf("dir should stay default, got %q", e.Workflows.Dir)
	}
}

// TestParseEnvUnknownKeyIgnored documents current behavior: ParseEnv decodes
// with plain yaml.Unmarshal (no KnownFields(true)), so an unrecognized
// top-level key is silently dropped rather than erroring. This pins that
// behavior; it does not endorse non-strict parsing as desirable.
func TestParseEnvUnknownKeyIgnored(t *testing.T) {
	e, err := ParseEnv([]byte("bogus-key: 1\ndocker:\n  name: x\n"))
	if err != nil {
		t.Fatalf("unknown top-level key should not error: %v", err)
	}
	if e.Docker == nil || e.Docker.Name != "x" {
		t.Errorf("docker section should still parse: %+v", e.Docker)
	}
}

func TestParseEnvWrongScalarTypeErrors(t *testing.T) {
	_, err := ParseEnv([]byte("management:\n  port: not-a-number\n"))
	if err == nil {
		t.Fatal("expected error for non-integer management.port")
	}
	// yaml.v3 TypeError messages embed a line number, so pin only the stable
	// "cannot unmarshal" fragment rather than the full string.
	if !strings.Contains(err.Error(), "cannot unmarshal") {
		t.Errorf("error should name the type mismatch: %v", err)
	}
}

// TestParseEnvExtraHostsAndResources reads the new keys: the top-level
// extra-hosts list in hostAliases' shape, and the same resources block under
// docker, podman and kubernetes with its new cpuset.
func TestParseEnvExtraHostsAndResources(t *testing.T) {
	e, err := ParseEnv([]byte(`extra-hosts:
  - ip: 10.0.0.5
    hostnames: [mq1.internal, mq1]
  - ip: host-gateway
    hostnames: [host.docker.internal]
docker:
  resources: {cpu: "1.5", cpuset: "0-1", memory: 1g}
podman:
  resources: {cpu: "2", cpuset: "2,3", memory: 512m}
kubernetes:
  deployment:
    resources: {cpu: "1", cpuset: "0", memory: 1Gi}
`))
	if err != nil {
		t.Fatal(err)
	}
	want := []ExtraHost{
		{IP: "10.0.0.5", Hostnames: []string{"mq1.internal", "mq1"}},
		{IP: HostGateway, Hostnames: []string{"host.docker.internal"}},
	}
	if len(e.ExtraHosts) != 2 || e.ExtraHosts[0].IP != want[0].IP || strings.Join(e.ExtraHosts[0].Hostnames, ",") != "mq1.internal,mq1" ||
		e.ExtraHosts[1].IP != want[1].IP || strings.Join(e.ExtraHosts[1].Hostnames, ",") != "host.docker.internal" {
		t.Errorf("extra-hosts = %+v, want %+v", e.ExtraHosts, want)
	}
	if got := e.Docker.Resources; got != (Resources{CPU: "1.5", CPUSet: "0-1", Memory: "1g"}) {
		t.Errorf("docker resources = %+v", got)
	}
	if got := e.Podman.Resources; got != (Resources{CPU: "2", CPUSet: "2,3", Memory: "512m"}) {
		t.Errorf("podman resources = %+v", got)
	}
	if got := e.Kubernetes.Deployment.Resources; got != (Resources{CPU: "1", CPUSet: "0", Memory: "1Gi"}) {
		t.Errorf("kubernetes resources = %+v", got)
	}
}

// TestParseEnvExtraHostsAndResourcesUnsetAreZero pins that leaving the new
// keys out leaves them zero, which is what every renderer reads as "omit".
func TestParseEnvExtraHostsAndResourcesUnsetAreZero(t *testing.T) {
	e, err := ParseEnv([]byte("docker:\n  name: x\npodman:\n  name: y\n"))
	if err != nil {
		t.Fatal(err)
	}
	if e.ExtraHosts != nil {
		t.Errorf("extra-hosts = %+v, want nil", e.ExtraHosts)
	}
	if e.Docker.Resources != (Resources{}) || e.Podman.Resources != (Resources{}) {
		t.Errorf("resources should be zero: docker=%+v podman=%+v", e.Docker.Resources, e.Podman.Resources)
	}
}
