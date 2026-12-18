package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/capturetest"
	"github.com/hafio/go-deploy-utility/envblock"
	"github.com/hafio/go-deploy-utility/exitcode"
	"github.com/hafio/go-deploy-utility/filetest"
	"github.com/hafio/go-deploy-utility/podman/podmantest"
	"github.com/hafio/go-deploy-utility/runner/runnertest"
	"github.com/hafio/go-deploy-utility/systemd/systemdtest"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/dockergen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// The redeploy prompt: a deploy that would restart or recreate a running docker or
// podman service whose artifact or secrets changed asks first, and a "no" leaves
// the host exactly as it was. These tests pin the order -- compare, ask, write --
// and the answers: --no-prompt approves, no terminal fails naming the flag, and an
// unchanged deploy asks nothing.
//
// The reserved status account's password is inlined in the artifact. It is derived
// from the deployment's credentials and name (gen.resolveStatusPassword), so these
// specs render the same artifact on every deploy with no pin: an unchanged redeploy
// really is unchanged.

// ---- docker -----------------------------------------------------------------------

const (
	dockerRunningRow = "solmq-conn\timg:1\tUp 2 hours\n"
	dockerOtherRow   = "another-container\timg:1\tUp 2 hours\n"
)

// dockerSpec writes a docker env.yaml and returns its path.
func dockerSpec(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)
	return filepath.Join(dir, "env.yaml")
}

// dockerDigestOf deploys the spec once, with nothing running, and returns the
// deploy digest it handed compose: what an unchanged redeploy would compute again.
func dockerDigestOf(t *testing.T, envPath string) string {
	t.Helper()
	f := newFake()
	if code := dispatch([]string{"deploy", "--platform", "docker", "-e", envPath}, testApp(f)); code != 0 {
		t.Fatalf("first deploy exit=%d", code)
	}
	digest, ok := envValue(f.Calls()[2].Env, dockergen.DeployDigestVar)
	if !ok || len(digest) != 64 {
		t.Fatalf("deploy digest = %q, want 64 hex characters", digest)
	}
	return digest
}

// dockerInspectWithLabel is `docker container inspect` for the running container,
// carrying label as its deploy digest ("" for a container with no such label).
func dockerInspectWithLabel(label string) string {
	labels := `{}`
	if label != "" {
		labels = `{"` + spec.LabelDeployDigestKey + `":"` + label + `"}`
	}
	return `[{"Name":"/solmq-conn","State":{"Status":"running"},"Config":{"Image":"img:1","Labels":` + labels + `}}]`
}

// deployDocker runs a docker deploy against the queued answers: preflight, the
// listing, then (for a running container) the inspect. It returns the exit code,
// stderr and what the prompter was asked.
func deployDocker(t *testing.T, envPath string, q *runnertest.Fake, terminal bool, input string, extra ...string) (code int, stderr, asked string) {
	t.Helper()
	a := testApp(nil)
	out := withPrompter(&a, terminal, input)
	args := append([]string{"deploy", "--platform", "docker", "-e", envPath}, extra...)
	stderr = capturetest.Stderr(t, func() { code = dispatch(args, a.withRunner(q)) })
	return code, stderr, out.String()
}

// verbs is the docker subcommand of each recorded call, for asserting the order.
func verbs(calls []runnertest.Call) []string {
	var out []string
	for _, c := range calls {
		switch {
		case len(c.Argv) > 2 && c.Argv[1] == "container":
			out = append(out, c.Argv[2])
		case len(c.Argv) > 1:
			out = append(out, c.Argv[1])
		}
	}
	return out
}

// A running container whose label already holds this deploy's digest asks nothing:
// compose is told to bring it up, finds its configuration unchanged and leaves it
// running. Even with no terminal at all, since nothing is asked.
func TestDeployDockerUnchangedRunningAsksNothingAndRunsUp(t *testing.T) {
	envPath := dockerSpec(t)
	digest := dockerDigestOf(t, envPath)
	q := queueFake([]queuedResp{{"", nil}, {dockerRunningRow, nil}, {dockerInspectWithLabel(digest), nil}})
	code, stderr, asked := deployDocker(t, envPath, q, false, "")
	if code != 0 || asked != "" {
		t.Fatalf("exit=%d, asked %q; want 0 and no question:\n%s", code, asked, stderr)
	}
	if got, want := verbs(q.Calls()), []string{"info", "ps", "inspect", "compose"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	up := q.Calls()[3].Argv
	if up[len(up)-2] != "up" || up[len(up)-1] != "-d" || slices.Contains(up, "--force-recreate") {
		t.Errorf("up argv = %v, want a plain `up -d`: compose decides", up)
	}
	if got, _ := envValue(q.Calls()[3].Env, dockergen.DeployDigestVar); got != digest {
		t.Errorf("the child env carries digest %q, want the one it compared, %q", got, digest)
	}
}

// A container that is not running is never inspected and never asked about, so a
// deploy over a stopped or absent one is as quiet as a first deploy.
func TestDeployDockerNotRunningAsksNothing(t *testing.T) {
	envPath := dockerSpec(t)
	for name, list := range map[string]string{"absent": "", "another container": dockerOtherRow, "a sibling": "solmq-conn-2\timg:1\tUp 1 hour\n"} {
		t.Run(name, func(t *testing.T) {
			q := queueFake([]queuedResp{{"", nil}, {list, nil}})
			code, stderr, asked := deployDocker(t, envPath, q, false, "")
			if code != 0 || asked != "" {
				t.Fatalf("exit=%d, asked %q:\n%s", code, asked, stderr)
			}
			if got, want := verbs(q.Calls()), []string{"info", "ps", "compose"}; !reflect.DeepEqual(got, want) {
				t.Errorf("calls = %v, want %v", got, want)
			}
		})
	}
}

// A different label, a missing one (a container an earlier build created) and an
// inspect that fails each count as changed: compose would recreate the container,
// so the deploy asks first, naming it, and "y" lets compose run.
func TestDeployDockerChangedAsksBeforeCompose(t *testing.T) {
	envPath := dockerSpec(t)
	for _, c := range []struct {
		name    string
		inspect queuedResp
	}{
		{"a different digest", queuedResp{dockerInspectWithLabel("0000"), nil}},
		{"no label", queuedResp{dockerInspectWithLabel(""), nil}},
		{"the inspect fails", queuedResp{"no such container", errors.New("exit status 1")}},
		{"the inspect is not json", queuedResp{"not json", nil}},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := queueFake([]queuedResp{{"", nil}, {dockerRunningRow, nil}, c.inspect})
			code, stderr, asked := deployDocker(t, envPath, q, true, "y\n")
			if code != 0 {
				t.Fatalf("exit=%d:\n%s", code, stderr)
			}
			if !strings.Contains(asked, "container solmq-conn is running") || !strings.Contains(asked, "compose will recreate it") ||
				!strings.HasSuffix(asked, "[y/N] ") {
				t.Errorf("the question should name the container and what compose will do, got %q", asked)
			}
			if got, want := verbs(q.Calls()), []string{"info", "ps", "inspect", "compose"}; !reflect.DeepEqual(got, want) {
				t.Errorf("calls = %v, want %v", got, want)
			}
		})
	}
}

// --no-prompt approves without asking, so a script or CI job needs no terminal.
func TestDeployDockerNoPromptApproves(t *testing.T) {
	envPath := dockerSpec(t)
	q := queueFake([]queuedResp{{"", nil}, {dockerRunningRow, nil}, {dockerInspectWithLabel("0000"), nil}})
	code, stderr, asked := deployDocker(t, envPath, q, false, "", noPromptFlagName)
	if code != 0 || asked != "" {
		t.Fatalf("exit=%d, asked %q:\n%s", code, asked, stderr)
	}
	if got, want := verbs(q.Calls()), []string{"info", "ps", "inspect", "compose"}; !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
}

// With no terminal and no --no-prompt the question cannot be asked: exit 1 naming
// the flag, before compose runs.
func TestDeployDockerNonTTYFailsNamingTheFlag(t *testing.T) {
	envPath := dockerSpec(t)
	q := queueFake([]queuedResp{{"", nil}, {dockerRunningRow, nil}, {dockerInspectWithLabel("0000"), nil}})
	code, stderr, asked := deployDocker(t, envPath, q, false, "")
	if code != 1 || asked != "" {
		t.Fatalf("exit=%d, asked %q, want 1 and nothing written to the prompt:\n%s", code, asked, stderr)
	}
	if !strings.Contains(stderr, noPromptFlagName) || !strings.Contains(stderr, "the redeploy") {
		t.Errorf("the refusal must name %s and what it is for, got:\n%s", noPromptFlagName, stderr)
	}
	if got, want := verbs(q.Calls()), []string{"info", "ps", "inspect"}; !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %v, want %v: compose must not run", got, want)
	}
}

// Anything but y/yes declines: nothing runs after the probes, and exit 0.
func TestDeployDockerDeclinedRunsNothing(t *testing.T) {
	envPath := dockerSpec(t)
	for _, answer := range []string{"n\n", "\n", "maybe\n"} {
		q := queueFake([]queuedResp{{"", nil}, {dockerRunningRow, nil}, {dockerInspectWithLabel("0000"), nil}})
		code, stderr, _ := deployDocker(t, envPath, q, true, answer)
		if code != 0 || !strings.Contains(stderr, "[info] cancelled; nothing was changed") || strings.Contains(stderr, "[ ok ]") {
			t.Errorf("answer %q: exit=%d, want 0 and the cancelled message:\n%s", answer, code, stderr)
		}
		if got, want := verbs(q.Calls()), []string{"info", "ps", "inspect"}; !reflect.DeepEqual(got, want) {
			t.Errorf("answer %q: calls = %v, want %v: compose must not run", answer, got, want)
		}
	}
}

// A listing that cannot be read is an error, exit 1, with what the engine said: with
// no answer the deploy cannot say whether it would restart a running service, and it
// must not guess.
func TestDeployDockerFailedRunningProbeIsAnError(t *testing.T) {
	envPath := dockerSpec(t)
	q := queueFake([]queuedResp{{"", nil}, {"Cannot connect to the Docker daemon", errors.New("exit status 1")}})
	code, stderr, asked := deployDocker(t, envPath, q, true, "y\n")
	if code != 1 || asked != "" {
		t.Fatalf("exit=%d, asked %q, want 1 and no question:\n%s", code, asked, stderr)
	}
	for _, w := range []string{"the container listing failed", "Cannot connect to the Docker daemon"} {
		if !strings.Contains(stderr, w) {
			t.Errorf("stderr should carry %q, got:\n%s", w, stderr)
		}
	}
	if got, want := verbs(q.Calls()), []string{"info", "ps"}; !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
}

// ---- kubernetes -------------------------------------------------------------------

// kubernetes asks nothing -- kubectl apply and the rollout decide -- so a deploy
// never writes a prompt, and --no-prompt there is accepted and ignored: the deploy
// runs the same commands as it does without the flag.
func TestDeployKubernetesNeverPromptsAndAcceptsNoPrompt(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)
	filetest.Write(t, dir, "10.yaml", validWF)
	envPath := filepath.Join(dir, "env.yaml")

	f := newFake()
	a := testApp(nil)
	out := withPrompter(&a, true, "n\n")
	if code := dispatch([]string{"deploy", "--platform", "kubernetes", "-e", envPath}, a.withRunner(f)); code != 0 {
		t.Fatalf("deploy exit=%d, want 0", code)
	}
	if out.Len() != 0 {
		t.Errorf("a kubernetes deploy must never prompt, got %q", out.String())
	}

	f2 := newFake()
	out.Reset()
	if code := dispatch([]string{"deploy", "--platform", "kubernetes", noPromptFlagName, "-e", envPath}, a.withRunner(f2)); code != 0 {
		t.Fatalf("deploy %s: exit=%d, want 0 (the flag is ignored)", noPromptFlagName, code)
	}
	if out.Len() != 0 {
		t.Errorf("a kubernetes deploy must never prompt, got %q", out.String())
	}
	if len(f2.Calls()) == 0 || len(f2.Calls()) != len(f.Calls()) {
		t.Errorf("deploy %s ran %d commands, want the %d it runs without the flag", noPromptFlagName, len(f2.Calls()), len(f.Calls()))
	}
}

// ---- podman -----------------------------------------------------------------------

// podmanFake answers what a podman redeploy asks, by what each command is: the client
// version, the value stored under each secret (stored, by secret name; a name not in the map
// is a missing secret, which fails), the store's id of each secret (ids, read by `secret
// inspect` without --showsecret), the unit's state, and the running container (`container
// inspect`: its digest label and the secrets and ids it was created with). Every other
// command succeeds with no output. The fake it builds records every call; a test changes the
// fields after building it, and the script reads them per call. The deploy makes its calls
// one at a time, so the maps need no lock.
type podmanFake struct {
	stored  map[string]string
	state   string
	version string // "" answers 5.8.2

	// ids is the secret store's id of each name; nil gives every stored secret the id
	// "id-<name>". idsErr fails the read of the ids.
	ids    map[string]string
	idsErr bool

	// The running container: its deploy-digest label ("" for none), the secrets it was
	// created with (name to the id it recorded), and whether the inspect fails.
	digest    string
	refs      map[string]string
	noInspect bool

	// The program the unit runs (`systemctl show -p ExecStart`): "" answers
	// /usr/bin/podman; execErr fails the read.
	program string
	execErr bool

	fake *runnertest.Fake // the runner newPodmanFake built over this description
}

// newPodmanFake builds the recording runner (p.fake) that answers by p's fields, read on
// every call, and refuses Attach; it returns p.
func newPodmanFake(p *podmanFake) *podmanFake {
	p.fake = &runnertest.Fake{Script: p.script(), NoAttach: true}
	return p
}

// script answers the secret, container and unit-state reads with this fake's own rules, and
// hands the version and the unit's program to podmantest.Version and systemdtest.UnitProgram
// (the module's answers, in front of defaultScript).
func (p *podmanFake) script() runnertest.Script {
	return func(n int, c runnertest.Call) runnertest.Reply {
		switch {
		case slices.Contains(c.Argv, "secret") && slices.Contains(c.Argv, "inspect") && slices.Contains(c.Argv, "--showsecret"):
			v, ok := p.stored[c.Argv[len(c.Argv)-1]]
			if !ok {
				return runnertest.Reply{Err: exitcode.Exited("podman", 125)}
			}
			return runnertest.Reply{Stdout: v + "\n"}
		case slices.Contains(c.Argv, "secret") && slices.Contains(c.Argv, "inspect"):
			return p.readIDs(c.Argv)
		case slices.Contains(c.Argv, "container") && slices.Contains(c.Argv, "inspect"):
			if p.noInspect {
				return runnertest.Reply{Err: exitcode.Exited("podman", 125)}
			}
			return runnertest.Reply{Stdout: p.inspectJSON()}
		case slices.Contains(c.Argv, "ExecStart") && p.execErr:
			return runnertest.Reply{Err: exitcode.Exited("systemctl", 1)}
		case slices.Contains(c.Argv, "is-active"):
			r := runnertest.Reply{Stdout: p.state + "\n"}
			if p.state != "active" && p.state != "reloading" {
				r.Err = exitcode.Exited("systemctl", 3)
			}
			return r
		}
		return podmantest.Version(systemdtest.UnitProgram(defaultScript(nil), p.program), p.version)(n, c)
	}
}

// storeID is the secret store's id of name, and whether the store holds it.
func (p *podmanFake) storeID(name string) (string, bool) {
	if p.ids != nil {
		id, ok := p.ids[name]
		return id, ok
	}
	if _, ok := p.stored[name]; !ok {
		return "", false
	}
	return "id-" + name, true
}

// readIDs answers `secret inspect --format "{{.Spec.Name}} {{.ID}}" <names...>`: one
// "name id" line for each name the store holds, and a failed exit when one is missing,
// as podman does.
func (p *podmanFake) readIDs(argv []string) runnertest.Reply {
	if p.idsErr {
		return runnertest.Reply{Err: exitcode.Exited("podman", 125)}
	}
	var out strings.Builder
	missing := false
	for _, n := range argv[slices.Index(argv, "--format")+2:] {
		if id, ok := p.storeID(n); ok {
			out.WriteString(n + " " + id + "\n")
		} else {
			missing = true
		}
	}
	r := runnertest.Reply{Stdout: out.String()}
	if missing {
		r.Err = exitcode.Exited("podman", 125)
	}
	return r
}

// inspectJSON is `podman container inspect solmq-conn` for the running container.
func (p *podmanFake) inspectJSON() string {
	labels := `{}`
	if p.digest != "" {
		labels = fmt.Sprintf(`{%q:%q}`, spec.LabelDeployDigestKey, p.digest)
	}
	names := make([]string, 0, len(p.refs))
	for n := range p.refs {
		names = append(names, n)
	}
	slices.Sort(names)
	secrets := make([]string, len(names))
	for i, n := range names {
		secrets[i] = fmt.Sprintf(`{"Name":%q,"ID":%q}`, n, p.refs[n])
	}
	return `[{"Name":"solmq-conn","State":{"Status":"running"},"Config":{"Image":"img:1","Labels":` + labels +
		`,"Secrets":[` + strings.Join(secrets, ",") + `]}}]`
}

// did reports whether any call began with prefix.
func (p *podmanFake) did(prefix ...string) bool {
	for _, c := range p.fake.Calls() {
		if len(c.Argv) >= len(prefix) && reflect.DeepEqual(c.Argv[:len(prefix)], prefix) {
			return true
		}
	}
	return false
}

// removesSecret reports whether a `podman secret rm` named name.
func removesSecret(calls []runnertest.Call, name string) bool {
	for _, c := range calls {
		if len(c.Argv) > 3 && c.Argv[1] == "secret" && c.Argv[2] == "rm" && slices.Contains(c.Argv, name) {
			return true
		}
	}
	return false
}

// creates are the secrets a deploy stored: name -> the value on the create's stdin.
func creates(calls []runnertest.Call) map[string]string {
	out := map[string]string{}
	for _, c := range calls {
		if len(c.Argv) > 3 && c.Argv[1] == "secret" && c.Argv[2] == "create" {
			out[c.Argv[len(c.Argv)-2]] = string(c.Stdin)
		}
	}
	return out
}

// podmanRedeploy is a podman deploy that has already happened once: the unit is on
// disk, and podman holds every secret's value as the first deploy stored it.
type podmanRedeploy struct {
	envPath, unitPath string
	stored            map[string]string
	// host is the ordinary user whose quadlet directory holds the unit, which
	// every later run has to dispatch with to find it.
	host hostFacts
}

func deployedPodman(t *testing.T) podmanRedeploy {
	t.Helper()
	a := testApp(nil)
	quadletDir := podmanQuadletHome(t, &a)
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+podmanEnv())
	filetest.Write(t, dir, "10.yaml", validWF)
	r := podmanRedeploy{envPath: filepath.Join(dir, "env.yaml"), unitPath: filepath.Join(quadletDir, "solmq-conn.container"), host: a.host}
	f := newFake()
	if code := dispatch([]string{"deploy", "--platform", "podman", "-e", r.envPath}, a.withRunner(f)); code != 0 {
		t.Fatalf("first deploy exit=%d", code)
	}
	r.stored = creates(f.Calls())
	if len(r.stored) != 6 {
		t.Fatalf("the first deploy stored %d secrets, want 6 (four credentials, application.yml, the status script): %d names", len(r.stored), len(r.stored))
	}
	return r
}

func (r podmanRedeploy) run(t *testing.T, p *podmanFake, terminal bool, input string, extra ...string) (code int, stderr, asked string) {
	t.Helper()
	a := testApp(nil)
	useHost(&a, r.host)
	out := withPrompter(&a, terminal, input)
	args := append([]string{"deploy", "--platform", "podman", "-e", r.envPath}, extra...)
	stderr = capturetest.Stderr(t, func() { code = dispatch(args, a.withRunner(p.fake)) })
	return code, stderr, out.String()
}

func (r podmanRedeploy) unit(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(r.unitPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// digestLabelRE finds the deploy digest the unit stamps on its container, in the unit
// the first deploy wrote.
var digestLabelRE = regexp.MustCompile(`Label="` + regexp.QuoteMeta(spec.LabelDeployDigestKey) + `=([0-9a-f]+)"`)

// running is the runner of a redeploy whose unit is in state and whose container, when
// it runs, is exactly what the first deploy created: the unit's own digest and every
// secret under the id the store holds now. A test changes the one thing it is about.
func (r podmanRedeploy) running(t *testing.T, state string) *podmanFake {
	t.Helper()
	m := digestLabelRE.FindStringSubmatch(r.unit(t))
	if m == nil {
		t.Fatalf("the unit carries no deploy digest label:\n%s", r.unit(t))
	}
	p := newPodmanFake(&podmanFake{stored: r.stored, state: state, digest: m[1], refs: map[string]string{}, ids: map[string]string{}})
	for n := range r.stored {
		p.refs[n], p.ids[n] = "id-"+n, "id-"+n
	}
	return p
}

// An unchanged deploy of a running unit writes nothing and restarts nothing: the
// unit matches the file on disk, every stored secret reads back as this value, and the
// running container carries this unit's digest and the secrets the store holds now, so
// there is nothing to ask and nothing to do -- and it says how to restart.
func TestDeployPodmanUnchangedRunningIsLeftAlone(t *testing.T) {
	r := deployedPodman(t)
	before := r.unit(t)
	p := r.running(t, "active")
	code, stderr, asked := r.run(t, p, false, "")
	if code != 0 || asked != "" {
		t.Fatalf("exit=%d, asked %q; want 0 and no question (no terminal is needed):\n%s", code, asked, stderr)
	}
	for _, prefix := range [][]string{{"podman", "secret", "create"}, {"podman", "secret", "rm"},
		{"systemctl", "--user", "daemon-reload"}, {"systemctl", "--user", "start"}, {"systemctl", "--user", "restart"}} {
		if p.did(prefix...) {
			t.Errorf("an unchanged deploy ran %v: %+v", prefix, p.fake.Calls())
		}
	}
	if !strings.Contains(stderr, "solmq-conn.service is unchanged and left running") || !strings.Contains(stderr, "solmq-conn-util restart") {
		t.Errorf("stderr should say it is unchanged and how to restart it, got:\n%s", stderr)
	}
	if r.unit(t) != before {
		t.Error("the unit must not be rewritten")
	}
	if !p.did("systemctl", "--user", "is-active", "solmq-conn.service") {
		t.Errorf("the unit's state is always read, got %+v", p.fake.Calls())
	}
	if !p.did("podman", "container", "inspect", "solmq-conn") {
		t.Errorf("a running unit's container is compared with the unit, got %+v", p.fake.Calls())
	}
}

// An unchanged deploy of a unit that is not running starts it: nothing is written
// and nothing is reloaded, but a stopped service is brought up. There is no running
// container to compare, so none is inspected.
func TestDeployPodmanUnchangedStoppedIsStarted(t *testing.T) {
	r := deployedPodman(t)
	p := r.running(t, "inactive")
	code, stderr, asked := r.run(t, p, false, "")
	if code != 0 || asked != "" {
		t.Fatalf("exit=%d, asked %q:\n%s", code, asked, stderr)
	}
	if !p.did("systemctl", "--user", "start", "solmq-conn.service") {
		t.Errorf("a stopped unit is started, got %+v", p.fake.Calls())
	}
	for _, prefix := range [][]string{{"podman", "secret", "create"}, {"systemctl", "--user", "daemon-reload"}, {"systemctl", "--user", "restart"},
		{"podman", "container", "inspect"}} {
		if p.did(prefix...) {
			t.Errorf("nothing changed and nothing runs, yet the deploy ran %v", prefix)
		}
	}
}

// One changed secret asks, names the secret (never a value), writes only
// that secret -- the unchanged ones are skipped -- leaves the unchanged unit as it is,
// reloads and restarts. A secret with no label, or one that does not exist, is a
// change too. The secret is stored through the client's CreateSecret: one `secret create
// --replace` with the instance's ownership labels, the value on stdin alone.
func TestDeployPodmanChangedSecretAsksThenWritesOnlyIt(t *testing.T) {
	for _, c := range []struct {
		name  string
		stale func(stored map[string]string) map[string]string
	}{
		{"a different value", func(l map[string]string) map[string]string { l["solmq-conn-application.yml"] = "old"; return l }},
		{"no such secret", func(l map[string]string) map[string]string { delete(l, "solmq-conn-application.yml"); return l }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := deployedPodman(t)
			before := r.unit(t)
			stored := map[string]string{}
			for k, v := range r.stored {
				stored[k] = v
			}
			p := r.running(t, "active")
			p.stored = c.stale(stored)
			code, stderr, asked := r.run(t, p, true, "y\n")
			if code != 0 {
				t.Fatalf("exit=%d:\n%s", code, stderr)
			}
			if !strings.Contains(asked, "solmq-conn.service is running") || !strings.Contains(asked, "the secrets solmq-conn-application.yml") ||
				strings.Contains(asked, "its unit") || strings.Contains(asked, "its running container") {
				t.Errorf("the question should name the service and only the changed secret, got %q", asked)
			}
			if strings.Contains(asked+stderr, r.stored["solmq-conn-application.yml"]) {
				t.Errorf("a secret's value must never be printed, got %q / %q", asked, stderr)
			}
			got := creates(p.fake.Calls())
			if len(got) != 1 || got["solmq-conn-application.yml"] == "" {
				t.Errorf("only application.yml is stored, got %v", got)
			}
			if got["solmq-conn-application.yml"] != r.stored["solmq-conn-application.yml"] {
				t.Error("the stored value is the one the first deploy rendered")
			}
			for _, c := range p.fake.Calls() {
				if len(c.Argv) > 3 && c.Argv[2] == "create" {
					if slices.Contains(c.Argv, got["solmq-conn-application.yml"]) {
						t.Error("a value must never reach argv")
					}
					owned := false
					for _, tok := range c.Argv {
						owned = owned || strings.HasPrefix(tok, "deploy.solace.com/instance=")
					}
					if !slices.Contains(c.Argv, "--replace") || !owned {
						t.Errorf("the secret is created with --replace and the ownership labels, got %v", c.Argv)
					}
				}
			}
			if !p.did("systemctl", "--user", "daemon-reload") || !p.did("systemctl", "--user", "restart", "solmq-conn.service") || p.did("systemctl", "--user", "start") {
				t.Errorf("a changed, running unit is reloaded and restarted, got %+v", p.fake.Calls())
			}
			if r.unit(t) != before {
				t.Error("the unit did not change and must not be rewritten")
			}
		})
	}
}

// The running container is compared with what this deploy would start, and any
// difference asks first, naming the container and nothing else (the unit and every
// stored value are unchanged): another digest or none (a deploy that died half-way
// left a container the unit no longer describes), a secret the store holds under another
// id than the container was created with (replaced since), a secret the container uses
// that the store no longer holds, and a store or a container that cannot be read, each
// of which counts as changed. A yes reloads and restarts, and stores no secret.
func TestDeployPodmanRunningContainerDifferingAsksAndRestarts(t *testing.T) {
	const app = "solmq-conn-application.yml"
	for _, c := range []struct {
		name   string
		mutate func(p *podmanFake)
	}{
		{"a different digest", func(p *podmanFake) { p.digest = "0000" }},
		{"no digest label", func(p *podmanFake) { p.digest = "" }},
		{"a secret replaced since", func(p *podmanFake) { p.refs[app] = "an-older-id" }},
		{"a secret gone from the store", func(p *podmanFake) { delete(p.ids, app) }},
		{"the store cannot be read", func(p *podmanFake) { p.idsErr = true }},
		{"the inspect fails", func(p *podmanFake) { p.noInspect = true }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := deployedPodman(t)
			before := r.unit(t)
			p := r.running(t, "active")
			c.mutate(p)
			code, stderr, asked := r.run(t, p, true, "y\n")
			if code != 0 {
				t.Fatalf("exit=%d:\n%s", code, stderr)
			}
			if !strings.Contains(asked, "solmq-conn.service is running and its running container changed, so it will be restarted") ||
				strings.Contains(asked, "its unit") || strings.Contains(asked, "the secrets") {
				t.Errorf("the question should name only the running container, got %q", asked)
			}
			if !p.did("podman", "container", "inspect", "solmq-conn") {
				t.Errorf("the container is inspected, got %+v", p.fake.Calls())
			}
			// The one removal is the idempotent cleanup of the logback secret this spec does
			// not mount; no secret is created or replaced.
			if len(creates(p.fake.Calls())) != 0 || removesSecret(p.fake.Calls(), "solmq-conn-application.yml") {
				t.Errorf("no secret changed, yet the store was written: %+v", p.fake.Calls())
			}
			if !p.did("systemctl", "--user", "daemon-reload") || !p.did("systemctl", "--user", "restart", "solmq-conn.service") {
				t.Errorf("a differing running container is reloaded and restarted, got %+v", p.fake.Calls())
			}
			if r.unit(t) != before {
				t.Error("the unit did not change and must not be rewritten")
			}
		})
	}
}

// A differing running container is a change like any other: with no terminal and no
// --no-prompt the question cannot be asked, exit 1 naming the flag with nothing
// restarted, and --no-prompt approves it.
func TestDeployPodmanRunningContainerDifferingNonTTYAndNoPrompt(t *testing.T) {
	r := deployedPodman(t)
	p := r.running(t, "active")
	p.digest = "0000"
	code, stderr, _ := r.run(t, p, false, "")
	if code != 1 || !strings.Contains(stderr, noPromptFlagName) || !strings.Contains(stderr, "the redeploy") {
		t.Fatalf("exit=%d, want 1 naming %s:\n%s", code, noPromptFlagName, stderr)
	}
	if p.did("systemctl", "--user", "restart") || p.did("systemctl", "--user", "daemon-reload") {
		t.Errorf("nothing may be reloaded or restarted: %+v", p.fake.Calls())
	}

	p = r.running(t, "active")
	p.digest = "0000"
	if code, stderr, asked := r.run(t, p, false, "", noPromptFlagName); code != 0 || asked != "" || !p.did("systemctl", "--user", "restart", "solmq-conn.service") {
		t.Errorf("--no-prompt approves: exit=%d, asked %q, calls %+v\n%s", code, asked, p.fake.Calls(), stderr)
	}
}

// Reading a value back needs podman 4.7: below it, or with a version that cannot be
// read, every secret counts as changed and none is probed. A matching value on 4.7
// and newer is skipped, and a probe that fails (above, "no such secret") is a change.
func TestDeployPodmanOlderPodmanCountsEverySecretChangedAndProbesNone(t *testing.T) {
	for _, v := range []string{"4.6.2", "not a version"} {
		r := deployedPodman(t)
		p := r.running(t, "inactive")
		p.version = v
		code, stderr, asked := r.run(t, p, false, "")
		if code != 0 || asked != "" {
			t.Fatalf("version %q: exit=%d, asked %q:\n%s", v, code, asked, stderr)
		}
		for _, c := range p.fake.Calls() {
			if slices.Contains(c.Argv, "--showsecret") {
				t.Errorf("version %q: no secret may be read back, got %v", v, c.Argv)
			}
		}
		if len(creates(p.fake.Calls())) != 6 {
			t.Errorf("version %q: every secret is stored again, got %d", v, len(creates(p.fake.Calls())))
		}
		for _, c := range p.fake.Calls() {
			if len(c.Argv) > 3 && c.Argv[2] == "create" && slices.Contains(c.Argv, "--replace") {
				t.Errorf("version %q: no --replace below 4.7: %v", v, c.Argv)
			}
		}
		// Below 4.7 the client removes a secret before it creates it again.
		for name := range r.stored {
			if !p.did("podman", "secret", "rm", "--ignore", name) {
				t.Errorf("version %q: %s is removed before it is created again, got %+v", v, name, p.fake.Calls())
			}
		}
	}
}

// On 4.7 and newer the read-back is per secret, by the exact value, and the version
// is read before any comparison.
func TestDeployPodmanReadsTheVersionThenEachSecretBack(t *testing.T) {
	r := deployedPodman(t)
	p := r.running(t, "active")
	if code, stderr, _ := r.run(t, p, false, ""); code != 0 {
		t.Fatalf("exit=%d:\n%s", code, stderr)
	}
	var seq []string
	for _, c := range p.fake.Calls() {
		switch {
		case slices.Contains(c.Argv, "version"):
			seq = append(seq, "version")
		case slices.Contains(c.Argv, "--showsecret"):
			seq = append(seq, "read")
			if want := "{{.SecretData}}"; !slices.Contains(c.Argv, want) {
				t.Errorf("read-back argv %v lacks %s", c.Argv, want)
			}
		}
	}
	if want := []string{"version", "read", "read", "read", "read", "read", "read"}; !reflect.DeepEqual(seq, want) {
		t.Errorf("sequence = %v, want %v", seq, want)
	}
}

// A changed unit alone asks too, and is the one thing written: no secret is touched.
func TestDeployPodmanChangedUnitAsksAndWritesOnlyIt(t *testing.T) {
	r := deployedPodman(t)
	p := r.running(t, "reloading") // read before the unit is replaced below
	if err := os.WriteFile(r.unitPath, []byte("[Container]\nImage=old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stderr, asked := r.run(t, p, true, "yes\n")
	if code != 0 || !strings.Contains(asked, "its unit changed") {
		t.Fatalf("exit=%d, asked %q:\n%s", code, asked, stderr)
	}
	if p.did("podman", "secret", "create") {
		t.Errorf("no secret changed, yet one was stored: %+v", p.fake.Calls())
	}
	if got := r.unit(t); strings.Contains(got, "Image=old") {
		t.Errorf("the changed unit is replaced, got:\n%s", got)
	}
	if !p.did("systemctl", "--user", "restart", "solmq-conn.service") {
		t.Errorf("a reloading unit counts as running and is restarted, got %+v", p.fake.Calls())
	}
}

// A "no" leaves the host exactly as it was: no secret stored or removed, the unit
// as it was, nothing reloaded or restarted -- and exit 0, so the next deploy asks
// again.
func TestDeployPodmanDeclinedWritesNothing(t *testing.T) {
	r := deployedPodman(t)
	const old = "[Container]\nImage=old\n"
	if err := os.WriteFile(r.unitPath, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	p := newPodmanFake(&podmanFake{stored: map[string]string{}, state: "active"}) // every secret reads as missing: all changed
	code, stderr, asked := r.run(t, p, true, "n\n")
	if code != 0 || asked == "" || !strings.Contains(stderr, "[info] cancelled; nothing was changed") || strings.Contains(stderr, "[ ok ]") {
		t.Fatalf("exit=%d, asked %q, want 0 after a question and the cancelled message:\n%s", code, asked, stderr)
	}
	if r.unit(t) != old {
		t.Error("a declined deploy must leave the unit as it was")
	}
	for _, prefix := range [][]string{{"podman", "secret", "create"}, {"podman", "secret", "rm"},
		{"systemctl", "--user", "daemon-reload"}, {"systemctl", "--user", "start"}, {"systemctl", "--user", "restart"}} {
		if p.did(prefix...) {
			t.Errorf("a declined deploy ran %v: %+v", prefix, p.fake.Calls())
		}
	}
}

// With no terminal and no --no-prompt the question cannot be asked: exit 1 naming
// the flag, and nothing written.
func TestDeployPodmanNonTTYFailsNamingTheFlagAndWritesNothing(t *testing.T) {
	r := deployedPodman(t)
	const old = "[Container]\nImage=old\n"
	if err := os.WriteFile(r.unitPath, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	p := newPodmanFake(&podmanFake{stored: r.stored, state: "active"})
	code, stderr, _ := r.run(t, p, false, "")
	if code != 1 || !strings.Contains(stderr, noPromptFlagName) || !strings.Contains(stderr, "the redeploy") {
		t.Fatalf("exit=%d, want 1 naming %s:\n%s", code, noPromptFlagName, stderr)
	}
	if r.unit(t) != old || p.did("podman", "secret", "create") || p.did("systemctl", "--user", "restart") {
		t.Errorf("nothing may be written or restarted: %+v", p.fake.Calls())
	}
}

// --no-prompt approves without asking, so the changed unit is written and the
// running service restarted with no terminal.
func TestDeployPodmanNoPromptApproves(t *testing.T) {
	r := deployedPodman(t)
	if err := os.WriteFile(r.unitPath, []byte("[Container]\nImage=old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := newPodmanFake(&podmanFake{stored: r.stored, state: "active"})
	code, stderr, asked := r.run(t, p, false, "", noPromptFlagName)
	if code != 0 || asked != "" {
		t.Fatalf("exit=%d, asked %q:\n%s", code, asked, stderr)
	}
	if strings.Contains(r.unit(t), "Image=old") || !p.did("systemctl", "--user", "restart", "solmq-conn.service") {
		t.Errorf("the changed unit is written and the service restarted, got %+v", p.fake.Calls())
	}
}

// A changed deploy of a service that is not running asks nothing -- nothing running
// is disturbed -- and starts it.
func TestDeployPodmanChangedButStoppedAsksNothing(t *testing.T) {
	r := deployedPodman(t)
	p := newPodmanFake(&podmanFake{stored: map[string]string{}, state: "failed"})
	code, stderr, asked := r.run(t, p, false, "")
	if code != 0 || asked != "" {
		t.Fatalf("exit=%d, asked %q:\n%s", code, asked, stderr)
	}
	if len(creates(p.fake.Calls())) != 6 || !p.did("systemctl", "--user", "start", "solmq-conn.service") || p.did("systemctl", "--user", "restart") {
		t.Errorf("every secret is stored and the unit started, got %+v", p.fake.Calls())
	}
}

// podmanChangeSummary names what differs and nothing else.
func TestPodmanChangeSummary(t *testing.T) {
	two := []podmanSecret{{name: "a", value: "v1"}, {name: "b", value: "v2"}}
	for _, c := range []struct {
		unit    bool
		secrets []podmanSecret
		running bool
		want    string
	}{
		{true, nil, false, "its unit"},
		{false, two, false, "the secrets a, b"},
		{true, two[:1], false, "its unit and the secrets a"},
		// The running container is named only when it is the one thing that differs.
		{false, nil, true, "its running container"},
		{true, nil, true, "its unit"},
		{false, two, true, "the secrets a, b"},
	} {
		if got := podmanChangeSummary(c.unit, c.secrets, c.running); got != c.want {
			t.Errorf("podmanChangeSummary(%v, %v, %v) = %q, want %q", c.unit, c.secrets, c.running, got, c.want)
		}
	}
}

// A session's rootless answer only picks the hint a failed preflight carries: the
// rule deploy applies (rootless unless podman.rootful asks and root may), false off
// podman, and false rather than an error where the rule refuses -- the verbs that
// resolve the full scope report that refusal.
func TestSessionRootless(t *testing.T) {
	h := testHost(t.TempDir()) // euid 1000, not root
	podman := func(rootful bool) *spec.Env {
		return &spec.Env{Podman: &spec.Podman{Podman: envblock.Podman{Rootful: rootful}}}
	}
	for _, c := range []struct {
		name string
		s    instanceSession
		want bool
	}{
		{"podman, rootless by default", instanceSession{platform: "podman", env: podman(false), host: h}, true},
		{"podman with no env.yaml at all", instanceSession{platform: "podman", host: h}, true},
		{"podman with no podman section", instanceSession{platform: "podman", env: &spec.Env{}, host: h}, true},
		{"rootful asked by a non-root user is refused, so not rootless", instanceSession{platform: "podman", env: podman(true), host: h}, false},
		{"docker", instanceSession{platform: "docker", env: podman(false), host: h}, false},
		{"kubernetes", instanceSession{platform: "kubernetes", host: h}, false},
	} {
		if got := c.s.rootless(); got != c.want {
			t.Errorf("%s: rootless() = %v, want %v", c.name, got, c.want)
		}
	}
}

// A podman deploy holds podman.cli to the program the unit runs before it creates a
// secret or starts anything: the unit is written and loaded, its ExecStart program is
// read (`systemctl show -p ExecStart`), and a program that is another file, one that
// cannot be resolved or a read that fails ends the deploy with no secret created and
// nothing started, saying so. A podman.cli that is a link to the unit's program passes
// (TestCliKeysTakeAnyProgramAndSayWhich, podman /opt/bin/podman-remote).
func TestDeployPodmanRefusesAProgramOtherThanTheUnitsBeforeAnySecret(t *testing.T) {
	for _, c := range []struct {
		name   string
		mutate func(p *podmanFake)
		want   []string
	}{
		{"another program", func(p *podmanFake) { p.program = "/opt/bin/other" },
			[]string{"podman.cli runs /usr/bin/podman, but systemd runs /opt/bin/other", "set podman.cli to /opt/bin/other"}},
		{"a program that does not resolve", func(p *podmanFake) { p.program = "missing" },
			[]string{`the program systemd runs for the units, "missing", cannot be resolved`}},
		{"the program cannot be read", func(p *podmanFake) { p.execErr = true },
			[]string{"cannot read the program solmq-conn.service runs, so podman.cli cannot be compared with it"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := deployedPodman(t)
			stored := map[string]string{}
			for k, v := range r.stored {
				stored[k] = v
			}
			stored["solmq-conn-application.yml"] = "old" // a secret that would be replaced
			p := r.running(t, "inactive")
			p.stored = stored
			c.mutate(p)
			code, stderr, _ := r.run(t, p, false, "", "--no-prompt")
			if code != 1 {
				t.Fatalf("exit=%d, want 1:\n%s", code, stderr)
			}
			for _, w := range append(c.want, "the unit is in place but no secret was created and nothing was started") {
				if !strings.Contains(stderr, w) {
					t.Errorf("stderr should contain %q, got:\n%s", w, stderr)
				}
			}
			if !p.did("systemctl", "--user", "show", "solmq-conn.service", "-p", "ExecStart") {
				t.Errorf("the unit's program is read, got %+v", p.fake.Calls())
			}
			if len(creates(p.fake.Calls())) != 0 || p.did("podman", "secret", "rm") ||
				p.did("systemctl", "--user", "start") || p.did("systemctl", "--user", "restart") {
				t.Errorf("no secret command and no start after a refused program: %+v", p.fake.Calls())
			}
		})
	}
}
