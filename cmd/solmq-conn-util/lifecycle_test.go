package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/capturetest"
	"github.com/hafio/go-deploy-utility/filetest"
)

// start, stop and restart act on the instance env.yaml names, in place: the
// platform's preflight probe, then one call -- and on kubernetes, for start and
// restart, a wait for the rollout. They need no -env variable --
// the spec's credentials are all -env here and none is exported -- and no
// store file, since nothing is rendered or resolved.
func TestLifecycleVerbsActInPlace(t *testing.T) {
	a := testApp(nil)
	podmanQuadletHome(t, &a) // podman resolves to the invoking user's units
	envFile := func(t *testing.T, section string) string {
		dir := t.TempDir()
		filetest.Write(t, dir, "env.yaml", sharedEnv+"\ntls:\n  stores:\n    ts:\n      password-env: SOLMQ_UNSET_TS_PW\n      existing:\n        pkcs12: ./gone.p12\n"+section)
		filetest.Write(t, dir, "10.yaml", tlsWF)
		return filepath.Join(dir, "env.yaml")
	}
	kube := strings.Replace(kubeEnv, "namespace: solace-connectors\n", "namespace: solace-connectors\n  replicas: 2\n", 1)
	for _, c := range []struct {
		verb, platform, section string
		want                    [][]string
	}{
		// stop has nothing to wait for: the pods are going away, not rolling.
		{"stop", "kubernetes", kube, [][]string{
			{"kubectl", "auth", "can-i", "patch", "deployments", "--subresource", "scale", "-n", "solace-connectors"},
			{"kubectl", "scale", "deployment/solmq-connector", "-n", "solace-connectors", "--replicas=0"}}},
		{"start", "kubernetes", kube, [][]string{
			{"kubectl", "auth", "can-i", "patch", "deployments", "--subresource", "scale", "-n", "solace-connectors"},
			{"kubectl", "scale", "deployment/solmq-connector", "-n", "solace-connectors", "--replicas=2"},
			{"kubectl", "rollout", "status", "deployment/solmq-connector", "-n", "solace-connectors", "--timeout=300s"}}},
		{"restart", "kubernetes", kube, [][]string{
			{"kubectl", "auth", "can-i", "patch", "deployments", "-n", "solace-connectors"},
			{"kubectl", "rollout", "restart", "deployment/solmq-connector", "-n", "solace-connectors"},
			{"kubectl", "rollout", "status", "deployment/solmq-connector", "-n", "solace-connectors", "--timeout=300s"}}},
		{"stop", "docker", dockerEnv, [][]string{{"docker", "info"}, {"docker", "stop", "solmq-conn"}}},
		{"start", "docker", dockerEnv, [][]string{{"docker", "info"}, {"docker", "start", "solmq-conn"}}},
		{"restart", "docker", dockerEnv, [][]string{{"docker", "info"}, {"docker", "restart", "solmq-conn"}}},
		{"stop", "podman", podmanEnv(), [][]string{{"podman", "info"}, {"systemctl", "--user", "stop", "solmq-conn.service"}}},
		{"start", "podman", podmanEnv(), [][]string{{"podman", "info"}, {"systemctl", "--user", "start", "solmq-conn.service"}}},
		{"restart", "podman", podmanEnv(), [][]string{{"podman", "info"}, {"systemctl", "--user", "restart", "solmq-conn.service"}}},
	} {
		t.Run(c.verb+" "+c.platform, func(t *testing.T) {
			f := newFake()
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{c.verb, "--platform", c.platform, "-e", envFile(t, c.section)}, a.withRunner(f))
			})
			if code != 0 {
				t.Fatalf("exit=%d\n%s", code, stderr)
			}
			if len(f.Calls()) != len(c.want) {
				t.Fatalf("calls = %+v, want %v", f.Calls(), c.want)
			}
			for i, w := range c.want {
				if !reflect.DeepEqual(f.Calls()[i].Argv, w) {
					t.Errorf("call %d = %v, want %v", i, f.Calls()[i].Argv, w)
				}
			}
			if !strings.Contains(stderr, "[ ok ] "+c.verb+" "+c.platform) {
				t.Errorf("stderr = %q, want the ok line", stderr)
			}
		})
	}
}

// A failed preflight stops a lifecycle verb before it acts; a name env.yaml
// should never carry, and a positional argument, are refused before anything
// runs.
func TestLifecycleVerbsRefuseBeforeActing(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)
	env := filepath.Join(dir, "env.yaml")

	f := failingFake(errors.New("Cannot connect to the Docker daemon"), 0)
	if code := dispatch([]string{"stop", "--platform", "docker", "-e", env}, testApp(f)); code == 0 || len(f.Calls()) != 1 {
		t.Errorf("a failed preflight must stop before acting: exit %d, calls %+v", code, f.Calls())
	}

	filetest.Write(t, dir, "env.yaml", sharedEnv+strings.Replace(dockerEnv, "name: solmq-conn", "name: --all", 1))
	f = newFake()
	var code int
	stderr := capturetest.Stderr(t, func() { code = dispatch([]string{"restart", "--platform", "docker", "-e", env}, testApp(f)) })
	if code != 2 || len(f.Calls()) != 0 || !strings.Contains(stderr, `docker.name "--all" is not a valid DNS-1123 label`) {
		t.Errorf("an unsafe name must be refused before anything runs: exit %d, calls %+v\n%s", code, f.Calls(), stderr)
	}

	f = newFake()
	if code := dispatch([]string{"start", "docker", "-e", env}, testApp(f)); code != 2 || len(f.Calls()) != 0 {
		t.Errorf("a positional argument is a usage error: exit %d, calls %+v", code, f.Calls())
	}
	if _, err := os.Stat(filepath.Join(dir, "docker-compose.yml")); !os.IsNotExist(err) {
		t.Errorf("a lifecycle verb writes no compose file: %v", err)
	}
}

// A key only the shared module's check refuses -- here an imagePullPolicy no
// Kubernetes knows -- does not stop stop, which reads the names alone, while
// deploy, which runs that check, refuses it naming the key before anything runs.
func TestStopRunsPastAKeyDeployRefuses(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv+"  imagePullPolicy: sometimes\n")
	filetest.Write(t, dir, "10.yaml", validWF)
	env := filepath.Join(dir, "env.yaml")

	f := newFake()
	code, stderr := runKube(t, testApp(f), env, "stop")
	if code != 0 {
		t.Fatalf("stop: exit=%d, want 0\n%s", code, stderr)
	}
	scale := []string{"kubectl", "scale", "deployment/solmq-connector", "-n", "solace-connectors", "--replicas=0"}
	if len(f.Calls()) != 2 || !reflect.DeepEqual(f.Calls()[1].Argv, scale) {
		t.Errorf("stop: calls = %+v, want the probe then %v", f.Calls(), scale)
	}

	f = newFake()
	code, stderr = runKube(t, testApp(f), env, "deploy")
	if code != 2 || !strings.Contains(stderr, "kubernetes.imagePullPolicy") {
		t.Errorf("deploy: exit=%d, want 2 naming kubernetes.imagePullPolicy:\n%s", code, stderr)
	}
	if len(f.Calls()) != 0 {
		t.Errorf("deploy: nothing may run, got %+v", f.Calls())
	}
}

// The rollout wait after start and restart is a convenience, and the change is already
// made: a wait kubectl refuses warns and exits 0, while one that times out, or sees
// the rollout fail, is the verb's failure. stop never waits, so it never meets either.
func TestLifecycleRolloutWait(t *testing.T) {
	forbidden := `Error from server (Forbidden): deployments.apps "solmq-connector" is forbidden: User "u" cannot get resource "deployments"`
	exit1 := errors.New("exit status 1")
	for _, c := range []struct {
		name, verb string
		wait       queuedResp
		wantCode   int
		want       []string
	}{
		{"start, refused", "start", queuedResp{forbidden, exit1}, 0,
			[]string{"[warn] the wait for deployment/solmq-connector to roll out was refused", "the change was applied", "[ ok ] start kubernetes"}},
		{"restart, refused", "restart", queuedResp{forbidden, exit1}, 0,
			[]string{"[warn] the wait for deployment/solmq-connector to roll out was refused", "[ ok ] restart kubernetes"}},
		{"start, timed out", "start", queuedResp{"error: timed out waiting for the condition", exit1}, 1,
			[]string{"[fail] start kubernetes:", "deployment/solmq-connector did not finish rolling out"}},
		{"restart, rollout failed", "restart", queuedResp{`error: deployment "solmq-connector" exceeded its progress deadline`, exit1}, 1,
			[]string{"[fail] restart kubernetes:", "exceeded its progress deadline"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)
			filetest.Write(t, dir, "10.yaml", validWF)
			// patch probe, the scale or restart, then the wait.
			q := queueFake([]queuedResp{{"yes\n", nil}, {"", nil}, c.wait})
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{c.verb, "--platform", "kubernetes", "-e", filepath.Join(dir, "env.yaml")}, testApp(q))
			})
			if code != c.wantCode {
				t.Fatalf("exit = %d, want %d\n%s", code, c.wantCode, stderr)
			}
			for _, want := range c.want {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr lacks %q:\n%s", want, stderr)
				}
			}
			if len(q.Calls()) != 3 {
				t.Errorf("want probe, the verb and one wait, got %+v", q.Calls())
			}
		})
	}

	// stop makes no wait: two calls, and a refusal-shaped answer is never read.
	q := queueFake([]queuedResp{{"yes\n", nil}, {"", nil}, {forbidden, exit1}})
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)
	filetest.Write(t, dir, "10.yaml", validWF)
	if code := dispatch([]string{"stop", "--platform", "kubernetes", "-e", filepath.Join(dir, "env.yaml")}, testApp(q)); code != 0 || len(q.Calls()) != 2 {
		t.Errorf("stop must not wait: exit %d, calls %+v", code, q.Calls())
	}
}

// A client key that names a program other than the standard one is said once before
// the first command runs (noteClients: "[info] <key>: running <cli> in place of
// <standard>"), and the command then runs that program. A key the module refuses
// (here a privilege-escalation wrapper) is a usage error, exit 2, before anything runs.
func TestLifecycleNamesANonStandardCLIAndRefusesAWrapper(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "10.yaml", validWF)
	envWith := func(cli string) string {
		filetest.Write(t, dir, "env.yaml", sharedEnv+strings.Replace(kubeEnv, "cli: kubectl", "cli: "+cli, 1))
		return filepath.Join(dir, "env.yaml")
	}

	f := newFake()
	code, stderr := runKube(t, testApp(f), envWith("/opt/bin/kubectl"), "stop")
	if code != 0 || !strings.Contains(stderr, "[info] kubernetes.cli: running /opt/bin/kubectl in place of kubectl") {
		t.Errorf("exit=%d, want 0 with the info line:\n%s", code, stderr)
	}
	if len(f.Calls()) != 2 || f.Calls()[0].Name() != "/opt/bin/kubectl" || f.Calls()[1].Name() != "/opt/bin/kubectl" {
		t.Errorf("every call runs the named program, got %+v", f.Calls())
	}

	f = newFake()
	if _, stderr := runKube(t, testApp(f), envWith("kubectl"), "stop"); strings.Contains(stderr, "[info]") {
		t.Errorf("the standard program is not announced:\n%s", stderr)
	}

	f = newFake()
	code, stderr = runKube(t, testApp(f), envWith("sudo"), "stop")
	if code != 2 || !strings.Contains(stderr, "privilege-escalation wrapper") || len(f.Calls()) != 0 {
		t.Errorf("exit=%d, calls=%+v, want 2 naming the wrapper with nothing run:\n%s", code, f.Calls(), stderr)
	}
}

// --allow-command and --command are gone from every verb: each is an unknown flag, a
// usage error (exit 2), with nothing run.
func TestLifecycleVerbsTakeNoCommandFlags(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)
	for _, flag := range []string{"--allow-command", "--command"} {
		for _, verb := range []string{"start", "stop", "restart", "deploy", "remove"} {
			t.Run(verb+" "+flag, func(t *testing.T) {
				f := newFake()
				var code int
				stderr := capturetest.Stderr(t, func() {
					code = dispatch([]string{verb, "--platform", "docker", "-e", filepath.Join(dir, "env.yaml"), flag, "x"}, testApp(f))
				})
				if code != 2 || len(f.Calls()) != 0 || !strings.Contains(stderr, "flag provided but not defined") {
					t.Errorf("exit=%d, calls=%+v, want 2 and an unknown-flag error:\n%s", code, f.Calls(), stderr)
				}
			})
		}
	}
}
