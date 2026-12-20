package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/capturetest"
	"github.com/hafio/go-deploy-utility/filetest"
	"github.com/hafio/go-deploy-utility/runner/runnertest"
)

// probeFake answers the probes a rootless podman deploy makes on a Linux host, by what each
// command is rather than by its position: loginctl's linger state, the enable call, and
// podman's uid and gid maps (one `podman info` that prints both, joined by '|'). Every other
// command succeeds with no output. The zero answers describe a healthy host. The fake it
// builds records every call.
type probeFake struct {
	linger    string // Linger= value; "" answers "yes"
	lingerErr error  // fails show-user
	enableErr error  // fails enable-linger
	uidMap    string // "" answers "0:1 1:65536 "
	gidMap    string
	noMaps    bool // answer the maps with nothing at all
	mapErr    error
	infoErr   error // fails the engine check, the plain `podman info`

	fake *runnertest.Fake // the runner newProbe built over this description
}

// newProbe builds the recording runner (p.fake) that answers by p's fields, read on every
// call, and refuses Attach; it returns p.
func newProbe(p *probeFake) *probeFake {
	p.fake = &runnertest.Fake{Script: defaultScript(p.answer), NoAttach: true}
	return p
}

// answer is the script behind defaultScript (which answers the unit's ExecStart).
func (p *probeFake) answer(_ int, c runnertest.Call) runnertest.Reply {
	joined := strings.Join(c.Argv, " ")
	stock := func(s string) string {
		if p.noMaps {
			return ""
		}
		if s == "" {
			return "0:1 1:65536 "
		}
		return s
	}
	switch {
	case c.Argv[0] == "loginctl" && c.Argv[1] == "show-user":
		state := p.linger
		if state == "" {
			state = "yes"
		}
		return runnertest.Reply{Stdout: "Linger=" + state + "\n", Err: p.lingerErr}
	case c.Argv[0] == "loginctl" && c.Argv[1] == "enable-linger":
		return runnertest.Reply{Err: p.enableErr}
	case p.infoErr != nil && c.Argv[len(c.Argv)-1] == "info":
		return runnertest.Reply{Err: p.infoErr}
	case strings.Contains(joined, "UIDMap") && strings.Contains(joined, "GIDMap"):
		return runnertest.Reply{Stdout: stock(p.uidMap) + "|" + stock(p.gidMap) + "\n", Err: p.mapErr}
	}
	return runnertest.Reply{}
}

// ran reports whether any command began with prefix.
func (p *probeFake) ran(prefix ...string) bool {
	return slices.ContainsFunc(p.fake.Calls(), func(c runnertest.Call) bool {
		return len(c.Argv) >= len(prefix) && reflect.DeepEqual(c.Argv[:len(prefix)], prefix)
	})
}

// idProbes counts the podman info calls that asked for the id maps: one call
// answers both the uid map and the gid map.
func (p *probeFake) idProbes() int {
	n := 0
	for _, c := range p.fake.Calls() {
		if j := strings.Join(c.Argv, " "); strings.Contains(j, "UIDMap") || strings.Contains(j, "GIDMap") {
			n++
		}
	}
	return n
}

// linuxHost is testHost on a Linux host whose session was stripped (as sudo or
// cron does), so the scope derives and carries it, with the given subid files.
func linuxHost(home string, files map[string]string) hostFacts {
	h := testHost(home)
	h.scope.Linux = true
	h.readFile = fakeHostFiles(files)
	return h
}

// derivedSession is the environment a stripped session for uid 1000 gets.
var derivedSession = []string{"XDG_RUNTIME_DIR=/run/user/1000", "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus"}

// runPodmanVerb runs verb with a against a podman env.yaml made of section and
// reports the exit code and stderr.
func runPodmanVerb(t *testing.T, verb, section string, a app) (int, string) {
	t.Helper()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+section)
	filetest.Write(t, dir, "10.yaml", validWF)
	args := []string{verb, "-e", filepath.Join(dir, "env.yaml")}
	if verb != "validate" { // validate reads every section; it takes no --platform
		args = append(args, "--platform", "podman")
	}
	if verb == "remove" { // remove asks first; this is about what follows the answer
		withPrompter(&a, true, "y\n")
	}
	var code int
	var stdout, stderr string
	stdout = capturetest.Stdout(t, func() { stderr = capturetest.Stderr(t, func() { code = dispatch(args, a) }) })
	return code, stdout + stderr // validate's report is on stdout, everything else on stderr
}

func unitWritten(quadletDir string) bool {
	_, err := os.Stat(filepath.Join(quadletDir, "solmq-conn.container"))
	return err == nil
}

// A rootless deploy on Linux asks logind about linger after the preflight and
// before it writes anything: a user that lingers is left alone, one that does
// not is enabled for its own account, a refused enable names what an
// administrator runs, and a probe that cannot run is an error. Every loginctl and
// systemctl call carries the repaired session, and so does every podman call,
// since the clients all take the scope's session.
func TestDeployPodmanRootlessLinger(t *testing.T) {
	for _, c := range []struct {
		name       string
		r          *probeFake
		wantCode   int
		wantErr    []string
		wantEnable bool
		wantUnit   bool
	}{
		{"already lingers: no enable call", newProbe(&probeFake{}), 0, nil, false, true},
		{"off: enabled for the user's own account", newProbe(&probeFake{linger: "no"}), 0,
			[]string{"[info] enabled linger for alice"}, true, true},
		{"enable refused: the administrator form", newProbe(&probeFake{linger: "no", enableErr: errors.New("exit status 1")}), 1,
			[]string{"linger is not enabled for alice (Linger=no)", "sudo loginctl enable-linger alice"}, true, false},
		{"probe fails: an error naming the command", newProbe(&probeFake{lingerErr: errors.New("exit status 1")}), 1,
			[]string{"cannot read the linger state: loginctl show-user: exit status 1"}, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			a := testApp(nil)
			useHost(&a, linuxHost(home, nil))
			code, stderr := runPodmanVerb(t, "deploy", podmanEnv(), a.withRunner(c.r.fake))
			if code != c.wantCode {
				t.Fatalf("exit=%d, want %d\n%s", code, c.wantCode, stderr)
			}
			for _, w := range c.wantErr {
				if !strings.Contains(stderr, w) {
					t.Errorf("stderr should carry %q, got:\n%s", w, stderr)
				}
			}
			if got := c.r.ran("loginctl", "enable-linger"); got != c.wantEnable {
				t.Errorf("enable-linger called = %v, want %v", got, c.wantEnable)
			}
			if got := unitWritten(filepath.Join(home, ".config", "containers", "systemd")); got != c.wantUnit {
				t.Errorf("unit written = %v, want %v", got, c.wantUnit)
			}
			if !c.wantUnit && c.r.ran("podman", "secret") {
				t.Errorf("nothing may be stored once linger is refused, got %+v", c.r.fake.Calls())
			}
			for i, call := range c.r.fake.Calls() {
				if !reflect.DeepEqual(call.Env, derivedSession) {
					t.Errorf("call %d %v env = %v, want the session %v", i, call.Argv, call.Env, derivedSession)
				}
			}
			// Linger is settled after the preflight and before the first secret is created.
			calls := c.r.fake.Calls()
			if calls[0].Name() != "podman" {
				t.Errorf("want the preflight first, got %+v", calls)
			}
			for i, call := range calls {
				if call.Name() == "loginctl" {
					break
				}
				if call.HasTokens("secret", "create") {
					t.Errorf("call %d %v creates a secret before the linger probe", i, call.Argv)
				}
			}
		})
	}
}

// validate changes nothing, so a user that does not linger is a host error
// (exit 1) and so is a probe that cannot run; enabling is deploy's.
func TestValidatePodmanRefusesWithoutLinger(t *testing.T) {
	for _, c := range []struct {
		name string
		r    *probeFake
		want string
	}{
		{"linger off", newProbe(&probeFake{linger: "no"}), "linger is not enabled for uid 1000 (Linger=no)"},
		{"probe fails", newProbe(&probeFake{lingerErr: errors.New("exit status 1")}), "cannot read the linger state"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := testApp(nil)
			useHost(&a, linuxHost(t.TempDir(), nil))
			code, stderr := runPodmanVerb(t, "validate", podmanEnv(), a.withRunner(c.r.fake))
			if code != 1 || !strings.Contains(stderr, c.want) {
				t.Errorf("exit=%d, want 1 naming %q:\n%s", code, c.want, stderr)
			}
			if c.r.ran("loginctl", "enable-linger") {
				t.Error("validate must not enable linger")
			}
		})
	}
	a := testApp(nil)
	useHost(&a, linuxHost(t.TempDir(), nil))
	r := newProbe(&probeFake{})
	if code, stderr := runPodmanVerb(t, "validate", podmanEnv(), a.withRunner(r.fake)); code != 0 {
		t.Errorf("a lingering user with a mappable runAs validates: exit=%d\n%s", code, stderr)
	}
}

// Deploy and validate ask podman for the user's id map and refuse a numeric
// runAs outside it, with the usermod fix naming both ranges computed from the
// subid files, then this tool's own alternative. Id 0 and runAs: default need no
// range, and unreadable files say the range was not computed.
func TestPodmanRunAsAgainstTheSubIDRanges(t *testing.T) {
	files := map[string]string{"/etc/subuid": "alice:100000:65536\n", "/etc/subgid": "other:165536:65536\n"}
	const fix = "sudo usermod --add-subuids 231072-301072 --add-subgids 231072-301072 alice"
	for _, c := range []struct {
		name    string
		runAs   string
		r       *probeFake
		files   map[string]string
		wantErr []string
		probes  int
	}{
		{"inside the range", "", newProbe(&probeFake{}), files, nil, 1},
		{"uid outside the range", "70000:0", newProbe(&probeFake{}), files,
			[]string{"podman.runAs 70000:0: container uid 70000 is outside this user's subuid ranges (0:1 1:65536).", fix,
				"podman system migrate", "or to default"}, 1},
		{"gid outside the range", "1000:70000", newProbe(&probeFake{}), files,
			[]string{"podman.runAs 1000:70000: container gid 70000 is outside this user's subgid ranges (0:1 1:65536)."}, 1},
		{"no allocation at all", "1000:0", newProbe(&probeFake{noMaps: true}), files,
			[]string{"podman.runAs 1000:0: this user has no subuid allocation, so container uid 1000 cannot be mapped"}, 1},
		{"id 0 needs no range", "0:0", newProbe(&probeFake{noMaps: true}), files, nil, 0},
		{"default needs no range", "default", newProbe(&probeFake{noMaps: true}), files, nil, 0},
		{"unreadable files: the range is not computed", "70000:0", newProbe(&probeFake{}), nil,
			[]string{"--add-subuids 100000-170000 --add-subgids 100000-170000 alice   # /etc/subuid unreadable: check this does not overlap"}, 1},
		{"probe fails", "1000:0", newProbe(&probeFake{mapErr: errors.New("exit status 125")}), files,
			[]string{`cannot check podman.runAs 1000:0 against this user's subuid and subgid ranges`, "exit status 125"}, 1},
	} {
		section := podmanEnv()
		if c.runAs != "" {
			section += "  runAs: \"" + c.runAs + "\"\n"
		}
		// Deploy exits 1 before it stores or writes anything.
		t.Run("deploy "+c.name, func(t *testing.T) {
			home := t.TempDir()
			a := testApp(nil)
			useHost(&a, linuxHost(home, c.files))
			code, stderr := runPodmanVerb(t, "deploy", section, a.withRunner(c.r.fake))
			if (len(c.wantErr) > 0) != (code == 1) || (len(c.wantErr) == 0 && code != 0) {
				t.Fatalf("exit=%d, want errors %q\n%s", code, c.wantErr, stderr)
			}
			for _, w := range c.wantErr {
				if !strings.Contains(stderr, w) {
					t.Errorf("stderr should carry %q, got:\n%s", w, stderr)
				}
			}
			if got := c.r.idProbes(); got != c.probes {
				t.Errorf("id map probes = %d, want %d", got, c.probes)
			}
			if wrote := unitWritten(filepath.Join(home, ".config", "containers", "systemd")); wrote != (len(c.wantErr) == 0) {
				t.Errorf("unit written = %v with errors %q", wrote, c.wantErr)
			}
			if len(c.wantErr) > 0 && c.r.ran("podman", "secret") {
				t.Errorf("nothing may be stored after a refusal, got %+v", c.r.fake.Calls())
			}
		})
		// validate reports it as a host error, exit 1.
		t.Run("validate "+c.name, func(t *testing.T) {
			a := testApp(nil)
			useHost(&a, linuxHost(t.TempDir(), c.files))
			code, stderr := runPodmanVerb(t, "validate", section, a.withRunner(c.r.fake))
			if (len(c.wantErr) > 0) != (code == 1) || (len(c.wantErr) == 0 && code != 0) {
				t.Fatalf("exit=%d, want errors %q\n%s", code, c.wantErr, stderr)
			}
			for _, w := range c.wantErr {
				if !strings.Contains(stderr, w) {
					t.Errorf("stderr should carry %q, got:\n%s", w, stderr)
				}
			}
		})
	}
}

// Rootless is the default. A non-root user who asks for rootful is refused, and
// so is root who does not, with exit 2 and no command run -- deploy, remove,
// start and validate alike. Root asking for rootful gets the system manager.
func TestPodmanRootfulRule(t *testing.T) {
	const rootful = "  rootful: true\n"
	asUser := func(h hostFacts) hostFacts { return h }
	asRoot := func(h hostFacts) hostFacts { h.scope.Euid = 0; return h }
	for _, c := range []struct {
		name    string
		host    func(hostFacts) hostFacts
		section string
		want    string
	}{
		{"non-root asking for rootful", asUser, podmanEnv() + rootful, "podman.rootful=true requires root, but running as euid 1000"},
		{"root without rootful", asRoot, podmanEnv(), "set podman.rootful=true to deploy the rootful engine"},
	} {
		for _, verb := range []string{"deploy", "remove", "start", "validate"} {
			t.Run(c.name+" "+verb, func(t *testing.T) {
				a := testApp(nil)
				useHost(&a, c.host(testHost(t.TempDir())))
				f := newFake()
				code, stderr := runPodmanVerb(t, verb, c.section, a.withRunner(f))
				if code != 2 || !strings.Contains(stderr, c.want) {
					t.Errorf("exit=%d, want 2 naming %q:\n%s", code, c.want, stderr)
				}
				if len(f.Calls()) != 0 {
					t.Errorf("nothing may run, got %+v", f.Calls())
				}
			})
		}
	}
	t.Run("root asking for rootful drives the system manager", func(t *testing.T) {
		a := testApp(nil)
		useHost(&a, asRoot(linuxHost(t.TempDir(), nil)))
		r := newProbe(&probeFake{})
		code, stderr := runPodmanVerb(t, "start", podmanEnv()+rootful, a.withRunner(r.fake))
		if code != 0 {
			t.Fatalf("exit=%d\n%s", code, stderr)
		}
		if want := []string{"systemctl", "start", "solmq-conn.service"}; !reflect.DeepEqual(r.fake.Last().Argv, want) {
			t.Errorf("calls = %+v, want a system-manager start", r.fake.Calls())
		}
		if r.fake.Last().Env != nil {
			t.Errorf("a rootful scope carries no session, got %v", r.fake.Last().Env)
		}
	})
}

// A relative XDG_CONFIG_HOME is refused like any usage mistake (exit 2, nothing
// run), and a session that cannot be repaired is a host failure (exit 1) before
// the preflight; both at deploy and, for the first, at validate.
func TestPodmanScopeRefusals(t *testing.T) {
	t.Run("relative XDG_CONFIG_HOME", func(t *testing.T) {
		for _, verb := range []string{"deploy", "validate"} {
			h := testHost(t.TempDir())
			h.scope.Getenv = func(k string) string {
				if k == "XDG_CONFIG_HOME" {
					return "rel/config"
				}
				return ""
			}
			a := testApp(nil)
			useHost(&a, h)
			f := newFake()
			code, stderr := runPodmanVerb(t, verb, podmanEnv(), a.withRunner(f))
			if code != 2 || !strings.Contains(stderr, `XDG_CONFIG_HOME is "rel/config"`) || len(f.Calls()) != 0 {
				t.Errorf("%s: exit=%d, calls=%+v, want 2 naming it with nothing run:\n%s", verb, code, f.Calls(), stderr)
			}
		}
	})
	t.Run("no user runtime directory", func(t *testing.T) {
		h := linuxHost(t.TempDir(), nil)
		h.scope.Stat = func(string) (fs.FileInfo, error) { return nil, fs.ErrNotExist }
		a := testApp(nil)
		useHost(&a, h)
		for _, verb := range []string{"deploy", "remove", "start"} {
			f := newFake()
			code, stderr := runPodmanVerb(t, verb, podmanEnv(), a.withRunner(f))
			if code != 1 || !strings.Contains(stderr, "/run/user/1000 does not exist") || len(f.Calls()) != 0 {
				t.Errorf("%s: exit=%d, calls=%+v, want 1 naming the directory with nothing run:\n%s", verb, code, f.Calls(), stderr)
			}
		}
		// validate reports it as a host error.
		f := newFake()
		if code, stderr := runPodmanVerb(t, "validate", podmanEnv(), a.withRunner(f)); code != 1 || !strings.Contains(stderr, "/run/user/1000 does not exist") {
			t.Errorf("validate: exit=%d, want 1 naming the directory:\n%s", code, stderr)
		}
	})
}

// lingerRedeploy deploys podman once on a Linux host that lingers, then edits the unit so a
// second deploy has a change to ask about, with the unit running. The second deploy runs on a
// host whose user does not linger (linger "no"); probes answers loginctl and the id maps and
// the podman fake answers everything else. It returns the recording runner of the second
// deploy, its exit code, stderr and what the question asked.
func lingerRedeploy(t *testing.T, terminal bool, input string, extra ...string) (f *runnertest.Fake, code int, stderr, asked string, unitPath string) {
	t.Helper()
	home := t.TempDir()
	a := testApp(nil)
	useHost(&a, linuxHost(home, nil))
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+podmanEnv())
	filetest.Write(t, dir, "10.yaml", validWF)
	envPath := filepath.Join(dir, "env.yaml")
	first := newProbe(&probeFake{})
	if c := dispatch([]string{"deploy", "--platform", "podman", "-e", envPath}, a.withRunner(first.fake)); c != 0 {
		t.Fatalf("first deploy exit=%d", c)
	}
	unitPath = filepath.Join(home, ".config", "containers", "systemd", "solmq-conn.container")
	if err := os.WriteFile(unitPath, []byte("[Container]\nImage=old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	probes := &probeFake{linger: "no"}
	pf := newPodmanFake(&podmanFake{stored: map[string]string{}, state: "active"})
	podmanScript := pf.script()
	f = &runnertest.Fake{NoAttach: true, Script: func(n int, c runnertest.Call) runnertest.Reply {
		j := strings.Join(c.Argv, " ")
		if c.Argv[0] == "loginctl" || strings.Contains(j, "UIDMap") {
			return probes.answer(n, c)
		}
		return podmanScript(n, c)
	}}
	b := testApp(nil)
	useHost(&b, linuxHost(home, nil))
	out := withPrompter(&b, terminal, input)
	args := append([]string{"deploy", "--platform", "podman", "-e", envPath}, extra...)
	stderr = capturetest.Stderr(t, func() { code = dispatch(args, b.withRunner(f)) })
	return f, code, stderr, out.String(), unitPath
}

// The deploy question comes before linger: a declined deploy enables no linger and writes
// nothing, and a yes enables it before the unit is written, secrets stored or anything
// reloaded.
func TestDeployPodmanLingerIsEnabledOnlyAfterTheQuestionIsAnswered(t *testing.T) {
	f, code, stderr, asked, unitPath := lingerRedeploy(t, true, "n\n")
	if code != 0 || asked == "" {
		t.Fatalf("declined: exit=%d, asked %q:\n%s", code, asked, stderr)
	}
	for _, prefix := range [][]string{{"loginctl", "enable-linger"}, {"podman", "secret", "create"}, {"systemctl", "--user", "daemon-reload"}} {
		if slices.ContainsFunc(f.Calls(), func(c runnertest.Call) bool { return c.HasPrefix(prefix...) }) {
			t.Errorf("a declined deploy ran %v:\n%s", prefix, f.Dump())
		}
	}
	if b, _ := os.ReadFile(unitPath); string(b) != "[Container]\nImage=old\n" {
		t.Errorf("a declined deploy must leave the unit as it was, got:\n%s", b)
	}

	f, code, stderr, asked, _ = lingerRedeploy(t, true, "y\n")
	if code != 0 || asked == "" {
		t.Fatalf("approved: exit=%d, asked %q:\n%s", code, asked, stderr)
	}
	calls := f.Calls()
	idx := func(prefix ...string) int {
		return slices.IndexFunc(calls, func(c runnertest.Call) bool { return c.HasPrefix(prefix...) })
	}
	enable, reload, create := idx("loginctl", "enable-linger"), idx("systemctl", "--user", "daemon-reload"), idx("podman", "secret", "create")
	if enable < 0 || reload < 0 || create < 0 || enable > reload || enable > create {
		t.Errorf("linger must be enabled (%d) before the unit is loaded (%d) and the secrets stored (%d):\n%s", enable, reload, create, f.Dump())
	}
}

// A refused enable-linger after a yes still stops the deploy before anything is written.
func TestDeployPodmanLingerRefusedAfterTheQuestionStopsBeforeAnyWrite(t *testing.T) {
	// Not reachable through lingerRedeploy's healthy enable, so the refusal is scripted here.
	home := t.TempDir()
	a := testApp(nil)
	useHost(&a, linuxHost(home, nil))
	p := newProbe(&probeFake{linger: "no", enableErr: errors.New("exit status 1")})
	code, stderr := runPodmanVerb(t, "deploy", podmanEnv(), a.withRunner(p.fake))
	if code != 1 || !strings.Contains(stderr, "sudo loginctl enable-linger alice") {
		t.Fatalf("exit=%d, want 1 naming the administrator form:\n%s", code, stderr)
	}
	if unitWritten(filepath.Join(home, ".config", "containers", "systemd")) || p.ran("podman", "secret", "create") {
		t.Errorf("nothing may be written once linger is refused:\n%s", p.fake.Dump())
	}
}
