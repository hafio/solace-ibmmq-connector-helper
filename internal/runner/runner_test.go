package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/containercli"
	"github.com/hafio/go-deploy-utility/exitcode"
	"github.com/hafio/go-deploy-utility/kube"
	"github.com/hafio/go-deploy-utility/kube/nsgate"
	"github.com/hafio/go-deploy-utility/kube/rbac"
	"github.com/hafio/go-deploy-utility/output"
	"github.com/hafio/go-deploy-utility/podman"
	"github.com/hafio/go-deploy-utility/runner/runnertest"
	"github.com/hafio/go-deploy-utility/systemd"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// bg is the context the helper tests run under.
func bg() context.Context { return context.Background() }

// sysd builds the systemd client the tests run on, over the fake f.
func sysd(t *testing.T, f *runnertest.Fake, user bool, env ...string) *systemd.Client {
	t.Helper()
	c, err := systemd.New(f.Setup(nil, nil), systemd.Config{User: user, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// scopeEnv is a ScopeEnv for a test: a fixed euid, the given environment, home
// /home/alice, and a runtime directory that exists only where dirs says so. It
// reads nothing from the real process.
func scopeEnv(euid int, vars map[string]string, dirs ...string) ScopeEnv {
	return ScopeEnv{
		Euid:   euid,
		Getenv: func(k string) string { return vars[k] },
		Home:   func() (string, error) { return "/home/alice", nil },
		IsDir: func(p string) (bool, error) {
			for _, d := range dirs {
				if d == p {
					return true, nil
				}
			}
			return false, nil
		},
		Linux: true,
	}
}

// TestResolveQuadletScope pins the scope to the rootless rule, the quadlet
// directory and the user session, each read from the inputs it is given rather
// than from the process: so it needs no skip as root and redirects no HOME.
func TestResolveQuadletScope(t *testing.T) {
	const runtimeDir = "/run/user/1000"
	user := "/home/alice/.config/containers/systemd"
	sess := []string{"XDG_RUNTIME_DIR=" + runtimeDir, "DBUS_SESSION_BUS_ADDRESS=unix:path=" + runtimeDir + "/bus"}
	t.Run("the six rootless decisions", func(t *testing.T) {
		windows := scopeEnv(-1, nil)
		windows.Linux = false
		for _, c := range []struct {
			name    string
			env     ScopeEnv
			rootful bool
			want    QuadletScope
			wantErr string
		}{
			{"non-root, rootful unset: rootless", scopeEnv(1000, nil, runtimeDir), false,
				QuadletScope{Dir: user, UserMode: true, Euid: 1000, Env: sess}, ""},
			{"non-root asking for rootful: refused", scopeEnv(1000, nil, runtimeDir), true,
				QuadletScope{}, "podman.rootful=true requires root, but running as euid 1000"},
			{"root asking for rootful: rootful", scopeEnv(0, nil), true,
				QuadletScope{Dir: "/etc/containers/systemd", Euid: 0}, ""},
			{"root, rootful unset: refused", scopeEnv(0, nil), false,
				QuadletScope{}, "set podman.rootful=true to deploy the rootful engine"},
			{"no euid, rootful unset: rootless, no session", windows, false,
				QuadletScope{Dir: "/home/alice/.config/containers/systemd", UserMode: true, Euid: -1}, ""},
			{"no euid, rootful: rootful", windows, true,
				QuadletScope{Dir: "/etc/containers/systemd", Euid: -1}, ""},
		} {
			t.Run(c.name, func(t *testing.T) {
				got, err := ResolveQuadletScope(c.env, c.rootful)
				if c.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), c.wantErr) {
						t.Fatalf("err = %v, want it to contain %q", err, c.wantErr)
					}
					if !exitcode.IsUsage(err) {
						t.Errorf("a refused rootless rule is a usage error (exit 2), got %v", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, c.want) {
					t.Errorf("scope = %+v, want %+v", got, c.want)
				}
			})
		}
	})

	t.Run("XDG_CONFIG_HOME", func(t *testing.T) {
		// Windows calls a path absolute only with a drive, as an XDG_CONFIG_HOME set
		// on that host would carry.
		xdg := "/srv/xdg"
		if runtime.GOOS == "windows" {
			xdg = `C:\srv\xdg`
		}
		got, err := ResolveQuadletScope(scopeEnv(1000, map[string]string{"XDG_CONFIG_HOME": xdg}, runtimeDir), false)
		if err != nil || got.Dir != filepath.ToSlash(xdg)+"/containers/systemd" {
			t.Errorf("an absolute XDG_CONFIG_HOME is honoured: dir=%q err=%v", got.Dir, err)
		}
		_, err = ResolveQuadletScope(scopeEnv(1000, map[string]string{"XDG_CONFIG_HOME": "rel/xdg"}, runtimeDir), false)
		if err == nil || !strings.Contains(err.Error(), "XDG_CONFIG_HOME") || !exitcode.IsUsage(err) {
			t.Errorf("a relative XDG_CONFIG_HOME is a usage error naming it, got %v", err)
		}
		// Rootful never reads the user's config directory.
		got, err = ResolveQuadletScope(scopeEnv(0, map[string]string{"XDG_CONFIG_HOME": "rel/xdg"}), true)
		if err != nil || got.Dir != "/etc/containers/systemd" {
			t.Errorf("rootful ignores XDG_CONFIG_HOME: dir=%q err=%v", got.Dir, err)
		}
	})

	t.Run("unresolvable home", func(t *testing.T) {
		env := scopeEnv(1000, nil, runtimeDir)
		env.Home = func() (string, error) { return "", errors.New("$HOME is not defined") }
		_, err := ResolveQuadletScope(env, false)
		if err == nil || !strings.Contains(err.Error(), "$HOME is not defined") || !exitcode.IsUsage(err) {
			t.Errorf("an unresolvable home is a usage error carrying the cause, got %v", err)
		}
	})

	t.Run("session", func(t *testing.T) {
		got, err := ResolveQuadletScope(scopeEnv(1000, nil, runtimeDir), false)
		if err != nil || !reflect.DeepEqual(got.Env, sess) {
			t.Errorf("a stripped session is derived: env=%v err=%v", got.Env, err)
		}
		inherited := map[string]string{
			"XDG_RUNTIME_DIR":          "/run/user/1000",
			"DBUS_SESSION_BUS_ADDRESS": "unix:path=/run/user/1000/bus",
		}
		got, err = ResolveQuadletScope(scopeEnv(1000, inherited, runtimeDir), false)
		if err != nil || len(got.Env) != 0 {
			t.Errorf("an inherited session is left as it is: env=%v err=%v", got.Env, err)
		}
		_, err = ResolveQuadletScope(scopeEnv(1000, nil), false)
		if err == nil || exitcode.IsUsage(err) || !strings.Contains(err.Error(), runtimeDir) {
			t.Errorf("a missing runtime directory is a plain failure (exit 1) naming it, got %v", err)
		}
		probeFails := scopeEnv(1000, nil)
		probeFails.IsDir = func(string) (bool, error) { return false, errors.New("permission denied") }
		if _, err = ResolveQuadletScope(probeFails, false); err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("a probe that cannot run is an error carrying the cause, got %v", err)
		}
		// Off Linux there is no session to repair, and nothing is probed.
		other := scopeEnv(1000, nil)
		other.Linux = false
		other.IsDir = func(string) (bool, error) { t.Error("no probe off Linux"); return false, nil }
		if got, err = ResolveQuadletScope(other, false); err != nil || len(got.Env) != 0 {
			t.Errorf("non-Linux has no session: env=%v err=%v", got.Env, err)
		}
		// A rootful scope has no user session either.
		if got, err = ResolveQuadletScope(scopeEnv(0, nil), true); err != nil || len(got.Env) != 0 {
			t.Errorf("a rootful scope has no session: env=%v err=%v", got.Env, err)
		}
	})
}

// LiveScopeEnv reads this process, and statIsDir tells a missing path (no
// answer to give) from one that cannot be looked at (an error).
func TestLiveScopeEnv(t *testing.T) {
	env := LiveScopeEnv()
	if env.Euid != os.Geteuid() || env.Linux != (runtime.GOOS == "linux") || env.Getenv == nil || env.Home == nil {
		t.Errorf("LiveScopeEnv() = %+v, want this process's values", env)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path string
		want bool
	}{{dir, true}, {file, false}, {filepath.Join(dir, "gone"), false}} {
		if got, err := env.IsDir(c.path); err != nil || got != c.want {
			t.Errorf("IsDir(%q) = %v, %v, want %v, nil", c.path, got, err, c.want)
		}
	}
	if _, err := env.IsDir("bad\x00path"); err == nil {
		t.Error("a path that cannot be looked at is an error, not a missing directory")
	}
}

// EnsureLinger asks logind, makes no change when the user lingers, enables it for
// the user's own account when not, and says what to ask an administrator when
// that is refused. Every call carries the session.
func TestEnsureLinger(t *testing.T) {
	env := []string{"XDG_RUNTIME_DIR=/run/user/1000"}
	show := []string{"loginctl", "show-user", "1000", "--property=Linger"}
	enable := []string{"loginctl", "enable-linger"}
	for _, c := range []struct {
		name        string
		script      runnertest.Script
		wantEnabled bool
		wantErr     []string
		wantArgv    [][]string
	}{
		{"already lingers: no enable call", runnertest.Seq(runnertest.Reply{Stdout: "Linger=yes\n"}), false, nil,
			[][]string{show}},
		{"off: enabled", runnertest.Seq(runnertest.Reply{Stdout: "Linger=no\n"}), true, nil, [][]string{show, enable}},
		{"enable refused: the administrator form", runnertest.Seq(runnertest.Reply{Stdout: "Linger=no\n"},
			runnertest.Reply{Stderr: "Access denied", Err: errors.New("exit status 1")}), false,
			[]string{"Linger=no", "sudo loginctl enable-linger alice"}, [][]string{show, enable}},
		{"probe fails: an error naming what failed", runnertest.Seq(runnertest.Reply{Err: errors.New("exit status 1")}),
			false, []string{"cannot read the linger state"}, [][]string{show}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &runnertest.Fake{Script: c.script}
			enabled, err := EnsureLinger(bg(), sysd(t, f, true, env...), 1000, "alice")
			if enabled != c.wantEnabled {
				t.Errorf("enabled = %v, want %v", enabled, c.wantEnabled)
			}
			if len(c.wantErr) == 0 && err != nil {
				t.Fatal(err)
			}
			for _, w := range c.wantErr {
				if err == nil || !strings.Contains(err.Error(), w) {
					t.Errorf("err = %v, want it to contain %q", err, w)
				}
			}
			calls := f.Calls()
			if len(calls) != len(c.wantArgv) {
				t.Fatalf("calls = %+v, want %v", calls, c.wantArgv)
			}
			for i, w := range c.wantArgv {
				if !reflect.DeepEqual(calls[i].Argv, w) || !reflect.DeepEqual(calls[i].Env, env) {
					t.Errorf("call %d = %v env %v, want %v env %v", i, calls[i].Argv, calls[i].Env, w, env)
				}
			}
		})
	}
	f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{Stdout: "Linger=no\n", Stderr: "a warning\n"})}
	state, err := ProbeLinger(bg(), sysd(t, f, true), 1000)
	if err != nil || state != "no" {
		t.Errorf("ProbeLinger = %q, %v, want the stdout state alone", state, err)
	}
}

// deployFns are the seams PodmanDeploy takes, recording when they ran so a test can
// assert the order: the question comes before the write.
type deployFns struct {
	asked, wrote int
	answer       bool
	askErr       error
	writeErr     error
	callsAtWrite int
	f            *runnertest.Fake
	changed      bool
	verifyErr    error
	storeErr     error
	verified     int
	stored       int
	order        []string
}

func (d *deployFns) approve() (bool, error) { d.asked++; return d.answer, d.askErr }
func (d *deployFns) write() error {
	d.wrote++
	if d.f != nil { // nil where the test records calls on another runner
		d.callsAtWrite = len(d.f.Calls())
	}
	return d.writeErr
}
func (d *deployFns) verify() error {
	d.verified++
	d.order = append(d.order, "verify")
	return d.verifyErr
}
func (d *deployFns) store() error {
	d.stored++
	d.order = append(d.order, "store")
	return d.storeErr
}
func (d *deployFns) changedFor(map[string]bool) bool { return d.changed }

// PodmanDeploy asks systemd for the service's state, then restarts it when it is active
// or reloading (a running container keeps the secrets it was created with, so only a
// restart loads the new ones) and starts it for any other answer, or none.
func TestPodmanDeployReloadThenStart(t *testing.T) {
	for _, c := range []struct {
		name    string
		user    bool
		state   string
		changed bool
		verb    string // "" leaves the service alone
	}{
		{"inactive unit, user scope", true, "inactive\n", true, "start"},
		{"active unit, user scope", true, "active\n", true, "restart"},
		{"reloading unit, user scope", true, "reloading\n", true, "restart"},
		{"failed unit, user scope", true, "failed\n", true, "start"},
		{"unanswered probe starts, user scope", true, "", true, "start"},
		{"inactive unit, system scope", false, "inactive\n", true, "start"},
		{"active unit, system scope", false, "active\n", true, "restart"},
		{"reloading unit, system scope", false, "reloading\n", true, "restart"},
		{"unchanged inactive unit is started, nothing reloaded", true, "inactive\n", false, "start"},
		{"unchanged active unit is left running", true, "active\n", false, ""},
		{"unchanged reloading unit is left running", false, "reloading\n", false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			// is-active exits non-zero for every state but active, so a state
			// other than active or reloading arrives with an exit code.
			first := runnertest.Reply{Stdout: c.state}
			if c.state != "active\n" && c.state != "reloading\n" {
				first.Code = 3
			}
			f := &runnertest.Fake{Script: runnertest.Seq(first)}
			d := &deployFns{answer: true, f: f, changed: c.changed}
			env := []string{"XDG_RUNTIME_DIR=/run/user/1000"}
			var w strings.Builder
			cancelled, err := PodmanDeploy(bg(), sysd(t, f, c.user, env...), output.New(&w), []string{"solmq-connector.service"},
				d.changedFor, d.approve, d.write, d.verify, d.store)
			if err != nil || cancelled {
				t.Fatalf("err = %v, cancelled = %v", err, cancelled)
			}
			prefix := []string{"systemctl"}
			if c.user {
				prefix = append(prefix, "--user")
			}
			sysctl := func(args ...string) []string { return append(append([]string(nil), prefix...), args...) }
			want := [][]string{sysctl("is-active", "solmq-connector.service")}
			if c.changed {
				want = append(want, sysctl("daemon-reload"))
			}
			if c.verb != "" {
				want = append(want, sysctl(c.verb, "solmq-connector.service"))
			}
			calls := f.Calls()
			if len(calls) != len(want) {
				t.Fatalf("want %d calls, got %+v", len(want), calls)
			}
			for i, wantArgv := range want {
				if !reflect.DeepEqual(calls[i].Argv, wantArgv) {
					t.Errorf("call %d argv = %v, want %v", i, calls[i].Argv, wantArgv)
				}
				if !reflect.DeepEqual(calls[i].Env, env) {
					t.Errorf("call %d env = %v, want the session %v", i, calls[i].Env, env)
				}
			}
			running := c.state == "active\n" || c.state == "reloading\n"
			wantAsked := 0
			if c.changed && running {
				wantAsked = 1
			}
			wantWrote := 0
			if c.changed {
				wantWrote = 1
			}
			if d.asked != wantAsked || d.wrote != wantWrote {
				t.Errorf("asked %d times (want %d), wrote %d times (want %d)", d.asked, wantAsked, d.wrote, wantWrote)
			}
			if d.wrote == 1 && d.callsAtWrite != 1 {
				t.Errorf("write ran after %d calls, want after the is-active probe alone", d.callsAtWrite)
			}
			out := w.String()
			if said := strings.Contains(out, "was running; restarting it"); said != (c.verb == "restart") {
				t.Errorf("output %q: restart notice present = %v, want %v", out, said, c.verb == "restart")
			}
			if said := strings.Contains(out, "unchanged and left running"); said != (c.verb == "" && running) {
				t.Errorf("output %q: left-running note present = %v", out, said)
			}
			if c.verb == "" && !strings.Contains(out, "`solmq-conn-util restart`") {
				t.Errorf("output %q should say how to restart it", out)
			}
		})
	}
}

// changedFor is handed which services are running, so a tool can compare the running
// container of a running service only.
func TestPodmanDeployChangedForSeesTheRunningServices(t *testing.T) {
	f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{Stdout: "active\n"})}
	var seen map[string]bool
	d := &deployFns{answer: true, f: f}
	_, err := PodmanDeploy(bg(), sysd(t, f, false), nil, []string{"a.service"},
		func(running map[string]bool) bool { seen = running; return false }, d.approve, d.write, d.verify, d.store)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(seen, map[string]bool{"a.service": true}) {
		t.Errorf("running = %v, want a.service running", seen)
	}
}

// A running service that would restart asks first, and a "no" leaves the host
// exactly as it was: nothing written, nothing reloaded, nothing restarted.
func TestPodmanDeployDeclinedChangesNothing(t *testing.T) {
	f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{Stdout: "active\n"})}
	d := &deployFns{answer: false, f: f, changed: true}
	var w strings.Builder
	cancelled, err := PodmanDeploy(bg(), sysd(t, f, true), output.New(&w), []string{"a.service"}, d.changedFor, d.approve, d.write, d.verify, d.store)
	if err != nil || !cancelled || w.String() != "" {
		t.Fatalf("out = %q, cancelled = %v, err = %v; want a cancelled, silent deploy", w.String(), cancelled, err)
	}
	if d.asked != 1 || d.wrote != 0 {
		t.Errorf("asked %d, wrote %d; want one question and no write", d.asked, d.wrote)
	}
	calls := f.Calls()
	if len(calls) != 1 || calls[0].Argv[len(calls[0].Argv)-2] != "is-active" {
		t.Errorf("only the state probe may run, got %+v", calls)
	}
}

// A question that cannot be asked ends the deploy with its own error, before any
// write: no terminal and no --no-prompt is the typical cause.
func TestPodmanDeployUnaskableQuestionStopsBeforeAnyWrite(t *testing.T) {
	f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{Stdout: "active\n"})}
	d := &deployFns{askErr: fmt.Errorf("confirming the redeploy interactively: no terminal; pass --no-prompt instead"),
		f: f, changed: true}
	cancelled, err := PodmanDeploy(bg(), sysd(t, f, false), nil, []string{"a.service"},
		d.changedFor, d.approve, d.write, d.verify, d.store)
	if err == nil || cancelled || !strings.Contains(err.Error(), "--no-prompt") {
		t.Fatalf("err = %v, cancelled = %v; want the question's own error", err, cancelled)
	}
	if d.wrote != 0 || len(f.Calls()) != 1 {
		t.Errorf("wrote %d times, %d calls; want no write and only the probe", d.wrote, len(f.Calls()))
	}
}

// A write that fails stops the deploy where it fails: no reload, no start.
func TestPodmanDeployWriteFailureStopsBeforeSystemctl(t *testing.T) {
	f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{Stdout: "inactive\n", Code: 3})}
	d := &deployFns{writeErr: fmt.Errorf("boom"), f: f, changed: true}
	cancelled, err := PodmanDeploy(bg(), sysd(t, f, false), nil, []string{"a.service"},
		d.changedFor, d.approve, d.write, d.verify, d.store)
	if err == nil || err.Error() != "boom" || cancelled {
		t.Fatalf("err = %v, want the write's own", err)
	}
	if len(f.Calls()) != 1 {
		t.Errorf("%d calls; want only the probe run", len(f.Calls()))
	}
}

// verify runs after the unit is written and loaded and before any secret is stored or
// anything is started; its failure ends the deploy with neither done, and says what is
// true (the unit is in place). It runs for a start even when nothing changed, and not
// at all for an unchanged running service; store runs only when something changed.
func TestPodmanDeployVerifiesTheProgramBeforeSecretsAndStart(t *testing.T) {
	t.Run("order: write, reload, verify, store, start", func(t *testing.T) {
		f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{Stdout: "inactive\n", Code: 3})}
		d := &deployFns{answer: true, f: f, changed: true}
		if _, err := PodmanDeploy(bg(), sysd(t, f, false), nil, []string{"a.service"},
			d.changedFor, d.approve, d.write, d.verify, d.store); err != nil {
			t.Fatal(err)
		}
		if d.callsAtWrite != 1 || !reflect.DeepEqual(d.order, []string{"verify", "store"}) {
			t.Errorf("write at call %d, order %v", d.callsAtWrite, d.order)
		}
		calls := f.Calls()
		if len(calls) != 3 || calls[1].Argv[1] != "daemon-reload" || calls[2].Argv[1] != "start" {
			t.Errorf("want probe, reload, start, got %+v", calls)
		}
	})
	t.Run("a failed verify stores nothing and starts nothing", func(t *testing.T) {
		f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{Stdout: "inactive\n", Code: 3})}
		d := &deployFns{answer: true, f: f, changed: true, verifyErr: fmt.Errorf("different podman")}
		cancelled, err := PodmanDeploy(bg(), sysd(t, f, false), nil, []string{"a.service"},
			d.changedFor, d.approve, d.write, d.verify, d.store)
		if cancelled || err == nil || !strings.Contains(err.Error(), "different podman") ||
			!strings.Contains(err.Error(), "no secret was created and nothing was started") {
			t.Fatalf("err = %v, cancelled = %v", err, cancelled)
		}
		if d.stored != 0 || len(f.Calls()) != 2 {
			t.Errorf("stored %d, calls %+v; want none stored and only the probe and the reload", d.stored, f.Calls())
		}
	})
	t.Run("a failed store ends the deploy before the start", func(t *testing.T) {
		f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{Stdout: "inactive\n", Code: 3})}
		d := &deployFns{answer: true, f: f, changed: true, storeErr: fmt.Errorf("no space")}
		if _, err := PodmanDeploy(bg(), sysd(t, f, false), nil, []string{"a.service"},
			d.changedFor, d.approve, d.write, d.verify, d.store); err == nil || err.Error() != "no space" {
			t.Fatalf("err = %v, want the store's own", err)
		}
		if len(f.Calls()) != 2 {
			t.Errorf("calls %+v; want the probe and the reload only", f.Calls())
		}
	})
	t.Run("unchanged and stopped: verified for the start, nothing stored", func(t *testing.T) {
		f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{Stdout: "inactive\n", Code: 3})}
		d := &deployFns{answer: true, f: f}
		if _, err := PodmanDeploy(bg(), sysd(t, f, false), nil, []string{"a.service"},
			d.changedFor, d.approve, d.write, d.verify, d.store); err != nil {
			t.Fatal(err)
		}
		if d.verified != 1 || d.stored != 0 {
			t.Errorf("verified %d, stored %d; want 1 and 0", d.verified, d.stored)
		}
	})
	t.Run("unchanged and running: nothing to verify", func(t *testing.T) {
		f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{Stdout: "active\n"})}
		d := &deployFns{answer: true, f: f}
		if _, err := PodmanDeploy(bg(), sysd(t, f, false), nil, []string{"a.service"},
			d.changedFor, d.approve, d.write, d.verify, d.store); err != nil {
			t.Fatal(err)
		}
		if d.verified != 0 || d.stored != 0 {
			t.Errorf("verified %d, stored %d; want none", d.verified, d.stored)
		}
	})
}

func TestPodmanDeploySystemModeNoUserFlag(t *testing.T) {
	f := &runnertest.Fake{}
	d := &deployFns{answer: true, f: f, changed: true}
	if _, err := PodmanDeploy(bg(), sysd(t, f, false), nil, []string{"a.service"},
		d.changedFor, d.approve, d.write, d.verify, d.store); err != nil {
		t.Fatal(err)
	}
	calls := f.Calls()
	// Call 0 is the state probe, call 1 the reload.
	if reflect.DeepEqual(calls[1].Argv, []string{"systemctl", "--user", "daemon-reload"}) {
		t.Error("system mode must not pass --user")
	}
	if !reflect.DeepEqual(calls[1].Argv, []string{"systemctl", "daemon-reload"}) {
		t.Errorf("argv = %v", calls[1].Argv)
	}
}

func TestPodmanDeployStartFailureIsReported(t *testing.T) {
	// is-active is call 0 and decides the verb, daemon-reload is call 1 and the
	// start or restart is call 2; a failure injected at any step must surface
	// naming the step, and nothing after it may run.
	boom := fmt.Errorf("boom")
	for _, c := range []struct {
		name      string
		replies   []runnertest.Reply
		wantErr   string
		wantCalls int
	}{
		{"daemon-reload", []runnertest.Reply{{Stdout: "active\n"}, {Err: boom}}, "systemctl daemon-reload", 2},
		{"start", []runnertest.Reply{{Stdout: "inactive\n", Code: 3}, {}, {Err: boom}}, "systemctl start a.service", 3},
		{"restart", []runnertest.Reply{{Stdout: "active\n"}, {}, {Err: boom}}, "systemctl restart a.service", 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &runnertest.Fake{Script: runnertest.Seq(c.replies...)}
			d := &deployFns{answer: true, f: f, changed: true}
			_, err := PodmanDeploy(bg(), sysd(t, f, true), nil, []string{"a.service"},
				d.changedFor, d.approve, d.write, d.verify, d.store)
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("err = %v, want it to contain %q", err, c.wantErr)
			}
			if len(f.Calls()) != c.wantCalls {
				t.Fatalf("want %d calls, got %d", c.wantCalls, len(f.Calls()))
			}
		})
	}
}

func TestPodmanRemoveStopsRemovesReloads(t *testing.T) {
	f := &runnertest.Fake{}
	dir := t.TempDir()
	unit := "solmq-connector.container"
	if err := os.WriteFile(filepath.Join(dir, unit), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := PodmanRemove(bg(), sysd(t, f, false), dir, []string{"solmq-connector.service"}, []string{unit}); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"systemctl", "stop", "solmq-connector.service"},
		{"systemctl", "daemon-reload"},
	}
	calls := f.Calls()
	if len(calls) != len(want) {
		t.Fatalf("calls = %+v, want %v", calls, want)
	}
	for i, w := range want {
		if !reflect.DeepEqual(calls[i].Argv, w) {
			t.Errorf("call %d argv = %v, want %v", i, calls[i].Argv, w)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, unit)); !os.IsNotExist(err) {
		t.Error("unit file must be removed")
	}
}

func TestPodmanRemoveStopFailureIsReported(t *testing.T) {
	// The first call PodmanRemove makes is the per-service stop, so a runner that
	// fails every call exercises the stop-failure branch.
	f := &runnertest.Fake{Script: func(int, runnertest.Call) runnertest.Reply {
		return runnertest.Reply{Err: fmt.Errorf("boom")}
	}}
	err := PodmanRemove(bg(), sysd(t, f, false), t.TempDir(), []string{"solmq-connector.service"},
		[]string{"solmq-connector.container"})
	if err == nil {
		t.Fatal("a systemctl stop failure must surface")
	}
	if !strings.Contains(err.Error(), "stop solmq-connector.service") {
		t.Errorf("error should name the failed stop, got %v", err)
	}
}

func TestPodmanRemoveReloadFailureIsReported(t *testing.T) {
	f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{}, runnertest.Reply{Err: fmt.Errorf("boom")})}
	err := PodmanRemove(bg(), sysd(t, f, false), t.TempDir(), []string{"a.service"}, nil)
	if err == nil || !strings.Contains(err.Error(), "daemon-reload") {
		t.Fatalf("err = %v, want the failed daemon-reload named", err)
	}
}

func TestPodmanRemoveUnitFileErrorIsReported(t *testing.T) {
	dir := t.TempDir()
	// A directory of that name cannot be removed as a file: os.Remove fails on a
	// non-empty one.
	unit := filepath.Join(dir, "x.container")
	if err := os.MkdirAll(filepath.Join(unit, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := &runnertest.Fake{}
	err := PodmanRemove(bg(), sysd(t, f, false), dir, nil, []string{"x.container"})
	if err == nil || !strings.Contains(err.Error(), "removing unit x.container") {
		t.Fatalf("err = %v, want the failed removal named", err)
	}
}

// ServiceRunning reads the stdout word alone and ignores the exit code.
func TestServiceRunning(t *testing.T) {
	for _, c := range []struct {
		out  string
		code int
		want bool
	}{
		{"active\n", 0, true}, {"reloading\n", 0, true}, {"inactive\n", 3, false}, {"failed\n", 3, false}, {"", 1, false},
	} {
		f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{Stdout: c.out, Code: c.code})}
		if got := ServiceRunning(bg(), sysd(t, f, false), "a.service"); got != c.want {
			t.Errorf("ServiceRunning(%q, exit %d) = %v, want %v", c.out, c.code, got, c.want)
		}
	}
}

func TestPodmanHost(t *testing.T) {
	f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{
		Stdout: `{"cgroupControllers":["cpu","memory"],"cpus":8}`, Stderr: "a warning\n"})}
	pc, err := podman.New(f.Setup(nil, nil), podman.Config{})
	if err != nil {
		t.Fatal(err)
	}
	h, err := PodmanHost(bg(), pc)
	if err != nil {
		t.Fatal(err)
	}
	if h.CPUs != 8 || !reflect.DeepEqual(h.CgroupControllers, []string{"cpu", "memory"}) {
		t.Errorf("host = %+v, want the stdout document read", h)
	}
	if got := f.Calls()[0].Argv; !reflect.DeepEqual(got, []string{"podman", "info", "--format", "{{json .Host}}"}) {
		t.Errorf("argv = %v", got)
	}
}

func TestPodmanHostErrors(t *testing.T) {
	for _, c := range []struct {
		name  string
		reply runnertest.Reply
		want  string
	}{
		{"a failed read", runnertest.Reply{Err: fmt.Errorf("boom")}, "podman info"},
		{"not JSON", runnertest.Reply{Stdout: "not json"}, "not the JSON this tool reads"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &runnertest.Fake{Script: runnertest.Seq(c.reply)}
			pc, err := podman.New(f.Setup(nil, nil), podman.Config{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := PodmanHost(bg(), pc); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want it to contain %q", err, c.want)
			}
		})
	}
}

// ---- the status script -------------------------------------------------------

// capt is the capture the status script's target writes to in these tests.
type capt struct{ b strings.Builder }

func (c *capt) Write(p []byte) (int, error) { return c.b.Write(p) }
func (c *capt) String() string              { return c.b.String() }

// runPayload is the argv tail RunStatusScript sends after the engine's own flags: the
// presence check and the run in one sh -c program, with the path and any arguments as
// positional parameters rather than inside the program text.
func runPayload(args ...string) []string {
	return append([]string{"sh", "-c", `if [ -f "$0" ]; then exec sh "$0" "$@"; else echo ` + ScriptAbsentMarker + `; fi`,
		"/tmp/solmq-status.sh"}, args...)
}

func TestRunStatusScriptArgv(t *testing.T) {
	cases := []struct {
		name string
		kube *kube.Pod // nil: a container on docker
		want []string
		args []string
	}{
		{name: "kubernetes no namespace", kube: &kube.Pod{Name: "pod-0", Container: spec.ConnectorContainerName},
			want: append([]string{"kubectl", "exec", "pod-0", "-c", spec.ConnectorContainerName, "--"}, runPayload()...)},
		{name: "kubernetes with namespace and an argument",
			kube: &kube.Pod{Namespace: "solace", Name: "pod-0", Container: spec.ConnectorContainerName},
			args: []string{"--details"},
			want: append([]string{"kubectl", "exec", "pod-0", "-n", "solace", "-c", spec.ConnectorContainerName, "--"},
				runPayload("--details")...)},
		{name: "docker with an argument", args: []string{"--details"},
			want: append([]string{"docker", "exec", "solmq-connector"}, runPayload("--details")...)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &runnertest.Fake{}
			out := &capt{}
			var run func() (string, bool, error)
			if c.kube != nil {
				kc, err := kube.New(f.Setup(out, out), kube.Config{})
				if err != nil {
					t.Fatal(err)
				}
				run = func() (string, bool, error) {
					return RunStatusScript(bg(), kc.Pod(*c.kube), out, "/tmp/solmq-status.sh", c.args...)
				}
			} else {
				dc, err := containercli.New(f.Setup(out, out), containercli.Config{Engine: containercli.Docker})
				if err != nil {
					t.Fatal(err)
				}
				run = func() (string, bool, error) {
					return RunStatusScript(bg(), dc.Container("solmq-connector"), out, "/tmp/solmq-status.sh", c.args...)
				}
			}
			if _, _, err := run(); err != nil {
				t.Fatal(err)
			}
			if got := f.Calls()[0].Argv; !reflect.DeepEqual(got, c.want) {
				t.Errorf("argv = %v, want %v", got, c.want)
			}
		})
	}
}

// TestRunStatusScriptReadsTheAbsentMarker pins how one exec answers both questions: the
// marker on a line of its own means the script is not there and nothing ran, while
// anything else is the script's report.
func TestRunStatusScriptReadsTheAbsentMarker(t *testing.T) {
	cases := []struct {
		name        string
		out         string
		wantPresent bool
	}{
		{name: "absent marker", out: ScriptAbsentMarker + "\n", wantPresent: false},
		{name: "marker among engine chatter", out: "Defaulted container to connector\n" + ScriptAbsentMarker + "\r\n", wantPresent: false},
		{name: "a report is present", out: "leader-election state: active\n", wantPresent: true},
		{name: "marker inside a longer line is not absent", out: "health-detail: {\"x\":\"" + ScriptAbsentMarker + "\"}\n", wantPresent: true},
	}
	for _, c := range cases {
		f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{Stdout: c.out})}
		out := &capt{}
		kc, err := kube.New(f.Setup(out, out), kube.Config{})
		if err != nil {
			t.Fatal(err)
		}
		text, present, err := RunStatusScript(bg(), kc.Pod(kube.Pod{Name: "pod-0"}), out, "/tmp/solmq-status.sh")
		if err != nil {
			t.Fatalf("%s: unexpected error %v", c.name, err)
		}
		if present != c.wantPresent {
			t.Errorf("%s: present = %v, want %v", c.name, present, c.wantPresent)
		}
		if present && text != c.out {
			t.Errorf("%s: output = %q, want the report %q", c.name, text, c.out)
		}
		if !present && text != "" {
			t.Errorf("%s: an absent script has no report, got %q", c.name, text)
		}
	}
}

// TestRunStatusScriptReturnsOutputAlongsideNonZeroExit pins the contract: the script
// itself always exits 0, so a non-zero exit is the exec failing (an unreachable target),
// and whatever the engine printed must come back with the error for the message rather
// than being dropped.
func TestRunStatusScriptReturnsOutputAlongsideNonZeroExit(t *testing.T) {
	f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{
		Stderr: "Error: No such container: solmq-connector\n", Code: 1})}
	out := &capt{}
	dc, err := containercli.New(f.Setup(out, out), containercli.Config{Engine: containercli.Docker})
	if err != nil {
		t.Fatal(err)
	}
	text, present, err := RunStatusScript(bg(), dc.Container("solmq-connector"), out, "/tmp/solmq-status.sh")
	if err == nil {
		t.Fatal("a failed exec must be returned, not swallowed")
	}
	if !present {
		t.Error("a failed exec is not an absent script: no marker was seen, so nothing may be installed on its say-so")
	}
	if text != "Error: No such container: solmq-connector\n" {
		t.Errorf("output = %q, want the engine's message alongside the error", text)
	}
}

// InstallScript carries the script only on stdin, makes the directory first, and returns
// the target's failure.
func TestInstallScriptPassesScriptOnStdinNotArgv(t *testing.T) {
	f := &runnertest.Fake{}
	dc, err := containercli.New(f.Setup(nil, nil), containercli.Config{Engine: containercli.Docker})
	if err != nil {
		t.Fatal(err)
	}
	if err := InstallScript(bg(), dc.Container("solmq-connector"), "/tmp/solmq-status.sh", "echo hello\n"); err != nil {
		t.Fatal(err)
	}
	c := f.Calls()[0]
	if string(c.Stdin) != "echo hello\n" {
		t.Errorf("stdin = %q, want the script", c.Stdin)
	}
	if c.Has("echo hello") {
		t.Errorf("argv %v holds the script text; it must travel on stdin only", c.Argv)
	}
	if !c.Has("mkdir") {
		t.Errorf("argv %v should create the directory first", c.Argv)
	}
}

func TestInstallScriptFailureIsReturned(t *testing.T) {
	f := &runnertest.Fake{Script: runnertest.Seq(runnertest.Reply{Err: fmt.Errorf("boom")})}
	kc, err := kube.New(f.Setup(nil, nil), kube.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := InstallScript(bg(), kc.Pod(kube.Pod{Name: "pod-0"}), "/tmp/x.sh", "x"); err == nil {
		t.Fatal("a failed upload must be returned")
	}
}

func TestWriteFileCreatesDirsAndMode(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "nested", "creds.env")
	if err := WriteFile(p, "USER=admin\n", 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "USER=admin\n" {
		t.Errorf("content = %q", b)
	}
	// Unix perms are not faithfully reproduced on the windows-2025 CI runner.
	if runtime.GOOS != "windows" {
		if info.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v, want 0600", info.Mode().Perm())
		}
	}
}

// TestWriteFileDoesNotTightenExistingFileMode pins that os.WriteFile does not
// chmod a file that already exists: writing with mode 0600 over a file already
// present with 0644 replaces the content but leaves the mode untouched. Callers
// must not rely on WriteFile to tighten an existing file's mode (matters for
// creds.env secrets rewritten by a later deploy).
func TestWriteFileDoesNotTightenExistingFileMode(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "creds.env")
	if err := os.WriteFile(p, []byte("OLD=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(p, "NEW=2\n", 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "NEW=2\n" {
		t.Errorf("content = %q, want replaced", b)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Errorf("mode = %v, want unchanged 0644", info.Mode().Perm())
		}
	}
}

// TestWriteFileParentIsFileReturnsError covers the MkdirAll error branch: when
// the parent path already exists as a regular file, MkdirAll cannot create a
// directory there and the error must surface with the offending path.
func TestWriteFileParentIsFileReturnsError(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(blocker, "creds.env")
	err := WriteFile(p, "x", 0o600)
	if err == nil {
		t.Fatal("expected error when the parent path is an existing file")
	}
	if !strings.Contains(err.Error(), blocker) {
		t.Errorf("error should name the offending path %q, got %v", blocker, err)
	}
}

// TestWriteFileTargetIsDirectoryReturnsError covers the os.WriteFile error
// branch: when the target path already exists as a directory, the write fails
// and the error must surface with the offending path.
func TestWriteFileTargetIsDirectoryReturnsError(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "creds.env")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	err := WriteFile(target, "x", 0o600)
	if err == nil {
		t.Fatal("expected error when the target path is an existing directory")
	}
	if !strings.Contains(err.Error(), target) {
		t.Errorf("error should name the offending path %q, got %v", target, err)
	}
}

// ---- KubernetesProbes --------------------------------------------------------

// A read-only action asks for no permission up front: status, logs and cli probe nothing.
func TestKubernetesProbesReadOnlyActionsAskNothing(t *testing.T) {
	for _, action := range []string{ActionStatus, ActionLogs, ActionCLI} {
		if probes, err := KubernetesProbes(action, "ns", nil, false); err != nil || len(probes) != 0 {
			t.Errorf("%s: probes = %v, err = %v, want none", action, probes, err)
		}
	}
}

// start and stop scale the Deployment, which writes its scale subresource; restart
// patches the Deployment itself. Each asks for exactly one permission.
func TestKubernetesProbesLifecycleVerbs(t *testing.T) {
	for _, c := range []struct{ action, sub string }{{ActionStart, "scale"}, {ActionStop, "scale"}, {ActionRestart, ""}} {
		probes, err := KubernetesProbes(c.action, "ns", nil, false)
		if err != nil {
			t.Fatalf("%s: %v", c.action, err)
		}
		want := []rbac.Probe{{Verb: "patch", Resource: "deployments", Subresource: c.sub, Namespace: "ns"}}
		if !reflect.DeepEqual(probes, want) {
			t.Errorf("%s: probes = %+v, want %+v", c.action, probes, want)
		}
	}
}

func TestKubernetesProbesUnknownAction(t *testing.T) {
	if probes, err := KubernetesProbes("rollback", "", nil, false); err == nil || len(probes) != 0 {
		t.Fatalf("unknown action must be rejected, got %+v, %v", probes, err)
	}
	if _, err := KubernetesProbes(ActionDeploy, "", []nsgate.Object{{Kind: "CronJob", Name: "x"}}, false); err == nil ||
		!strings.Contains(err.Error(), "CronJob") {
		t.Fatalf("a kind with no resource mapped must be an error naming it, got %v", err)
	}
}

// The probe set of a deploy and a remove is the plural resource of every object the
// manifest writes, once each, plus persistentvolumes (cluster-wide) for the libs
// claim's volume, and never namespaces: the namespace flow asks for that only when
// the namespace is absent.
func TestKubernetesProbesDeployAndRemoveSets(t *testing.T) {
	base := []nsgate.Object{{Kind: "Deployment", Name: "d"}, {Kind: "Service", Name: "d"}, {Kind: "Secret", Name: "d-config"}}
	withSecrets := append(append([]nsgate.Object(nil), base...),
		nsgate.Object{Kind: "Secret", Name: "d-credentials"}, nsgate.Object{Kind: "Secret", Name: "d-stores"})
	withPVC := append(append([]nsgate.Object(nil), withSecrets...), nsgate.Object{Kind: "PersistentVolumeClaim", Name: "d-libs"})
	for _, c := range []struct {
		name    string
		written []nsgate.Object
		pv      bool
		want    []string
	}{
		{"only the config Secret, no volume", base, false, []string{"deployments", "services", "secrets"}},
		{"secrets are asked once", withSecrets, false, []string{"deployments", "services", "secrets"}},
		{"libs claim adds the claim and the volume", withPVC, true,
			[]string{"deployments", "services", "secrets", "persistentvolumeclaims", "persistentvolumes"}},
	} {
		for _, verb := range []struct{ action, can string }{{ActionDeploy, "create"}, {ActionRemove, "delete"}} {
			probes, err := KubernetesProbes(verb.action, "ns", c.written, c.pv)
			if err != nil {
				t.Fatalf("%s %s: %v", c.name, verb.action, err)
			}
			var got []string
			for _, p := range probes {
				got = append(got, p.Resource)
				if p.Verb != verb.can || p.Namespace != "ns" || p.Resource == "namespaces" {
					t.Errorf("%s %s: probe %+v, want verb %s in ns", c.name, verb.action, p, verb.can)
				}
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s %s: resources = %v, want %v", c.name, verb.action, got, c.want)
			}
		}
	}
}
