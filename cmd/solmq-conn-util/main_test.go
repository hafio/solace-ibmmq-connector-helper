package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pkcs12 "software.sslmate.com/src/go-pkcs12"

	"github.com/hafio/go-deploy-utility/capturetest"
	"github.com/hafio/go-deploy-utility/confirm"
	"github.com/hafio/go-deploy-utility/containerart/compose"
	"github.com/hafio/go-deploy-utility/containerart/quadlet"
	"github.com/hafio/go-deploy-utility/containercli"
	"github.com/hafio/go-deploy-utility/envblock"
	"github.com/hafio/go-deploy-utility/exitcode"
	"github.com/hafio/go-deploy-utility/filetest"
	"github.com/hafio/go-deploy-utility/kube"
	"github.com/hafio/go-deploy-utility/kube/kubetest"
	"github.com/hafio/go-deploy-utility/notice"
	"github.com/hafio/go-deploy-utility/output"
	"github.com/hafio/go-deploy-utility/podman/podmantest"
	gdurunner "github.com/hafio/go-deploy-utility/runner"
	"github.com/hafio/go-deploy-utility/runner/runnertest"
	"github.com/hafio/go-deploy-utility/systemd/systemdtest"
	gduwatch "github.com/hafio/go-deploy-utility/watch"
	"github.com/hafio/go-deploy-utility/watch/watchtest"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/certfixture"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/dockergen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/gen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/libs"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/runner"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusreport"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusscript"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/storescript"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/validate"
)

// ---- fixtures -----------------------------------------------------------------

// validWF is a fully inline (no conn-ref, no TLS) workflow: IBM MQ -> Solace.
const validWF = `
source:
  mq:
    conn-name: mqhost(1414)
    queue-manager: QM1
    channel: CH
    user: app
    password: pw
    queue: Q.IN
target:
  solace:
    host: tcp://b:55555
    msg-vpn: prod
    client-username: connector
    client-password: pw
    queue: OUT
`

// tlsWF is validWF with its MQ source on TLS, validating the queue manager
// against the store named ts -- so the spec mounts that store.
var tlsWF = strings.Replace(validWF, "    queue: Q.IN\n", "    tls: true\n    cipher: TLS_RSA_WITH_AES_256_CBC_SHA256\n    truststore: ts\n    queue: Q.IN\n", 1)

// envCredWF mixes a literal MQ credential with a -env Solace credential, so the
// docker child-env test exercises both resolution paths through the real
// resolver (os.LookupEnv), not just literal passthrough.
const envCredWF = `
source:
  mq:
    conn-name: mqhost(1414)
    queue-manager: QM1
    channel: CH
    user: app
    password: pw
    queue: Q.IN
target:
  solace:
    host: tcp://b:55555
    msg-vpn: prod
    client-username-env: SOLACE_USER
    client-password-env: SOLACE_PASS
    queue: OUT
`

// invalidWF fails structural validation: conn-name does not match host(port).
const invalidWF = `
source:
  mq:
    conn-name: not-a-conn
    queue-manager: QM1
    channel: CH
    user: u
    password: p
    queue: Q
target:
  solace:
    host: tcp://b:1
    msg-vpn: v
    client-username: u
    client-password: p
    queue: Q
`

// bareEnv carries no deploy sections, just the (already-default) workflow
// discovery config, spelled out for clarity.
const bareEnv = `workflows:
  dir: .
  file_pattern: "*"
`

// sharedEnv carries the keys that are declared once for every platform. It is
// a separate const because the fixtures below get concatenated to build
// multi-section configs, and two copies of a top-level key is a yaml error --
// which is exactly what the tool would hit if these keys were still per-section.
const sharedEnv = `
image:
  name: img
  tag: "1"
timezone: UTC
`

// kubeEnv is a minimal-but-valid kubernetes: section for the deploy/remove/
// platform-resolution seam tests -- a safe cli and the two names the module's
// check requires. The credentials Secret needs no key: the tool builds it from
// the credentials the workflows reference.
const kubeEnv = `
kubernetes:
  cli: kubectl
  name: solmq-connector
  namespace: solace-connectors
`

// kubeEnvUnsafeCommand mirrors kubeEnv but with a cli containing a shell
// metacharacter -- the module's check of kubernetes.cli refuses it at validate
// and deploy, and the module's client (kube.New) on the verbs that skip that
// check, before anything reaches the runner. What the module refuses is its own
// to test; these tests pin that this tool stops with exit 2 and runs nothing.
const kubeEnvUnsafeCommand = `
kubernetes:
  cli: "kubectl; rm -rf /"
  name: solmq-connector
  namespace: solace-connectors
`

// ---- generic fixture helpers ---------------------------------------------------

// workflowDir writes a bare env.yaml plus wf as the sole workflow file (10.yaml)
// into a fresh temp dir (workflows.dir default "." picks it up alongside env.yaml).
func workflowDir(t *testing.T, wf string) string {
	t.Helper()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", bareEnv)
	filetest.Write(t, dir, "10.yaml", wf)
	return dir
}

// manyWorkflowsDir writes bareEnv plus an image block naming release 3.1.0, and
// n distinct, valid workflow files (literal passwords, so no environment is
// needed), into a fresh temp dir -- used to push the workflow count past the
// 3.1.0 cap (validate.MaxWorkflowsBefore320, 20), which is a fatal cap error
// rather than a sharding trigger. The release comes from image.tag; bareEnv has
// no image, so its count would go unchecked.
func manyWorkflowsDir(t *testing.T, n int) string {
	t.Helper()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", "image:\n  name: img\n  tag: 3.1.0\n"+bareEnv)
	for i := 0; i < n; i++ {
		filetest.Write(t, dir, fmt.Sprintf("wf-%02d.yaml", i), fmt.Sprintf(`
source:
  solace:
    host: tcp://b:55555
    msg-vpn: prod
    client-username: connector
    client-password: pw
    queue: Q.IN.%d
target:
  mq:
    conn-name: mqhost(1414)
    queue-manager: QM1
    channel: CH
    user: app
    password: pw
    queue: OUT.%d
`, i, i))
	}
	return dir
}

// ordinaryHost is the host a test runs on unless it sets one up for itself: an
// ordinary user with no session, never the euid of the machine the suite is on.
func ordinaryHost() hostFacts {
	h := liveHost()
	h.scope.Euid, h.scope.Linux = 1000, false
	h.resolveProgram = fakeResolve
	return h
}

// fakeResolve is the program resolver of a test host: podman and the link
// /opt/bin/podman-remote are the one real file /usr/bin/podman; "missing" does not
// resolve; anything else is itself.
var fakeResolve = podmantest.Resolver(map[string]string{
	"podman":                 "/usr/bin/podman",
	"/opt/bin/podman-remote": "/usr/bin/podman",
	"missing":                "",
})

// testApp is the app a test dispatches with: r as the runner, an ordinary host,
// a prompter over the real stdin (which go test never makes a terminal), the
// real stderr probe, the real downloader and the production worker count. A test
// that needs one of them to differ sets that field (withPrompter, useHost,
// useFakeDownload, withStderrTerminal, withScriptWorkers) rather than touching
// anything package-wide.
func testApp(r gdurunner.Runner) app {
	return app{
		r:                pinned(r),
		host:             ordinaryHost(),
		prompter:         confirm.New(confirm.Options{}),
		stderrIsTerminal: func() bool { return confirm.IsCharDevice(os.Stderr) },
		download:         libs.Download,
		statusWorkers:    4,

		progressFrameRate: 120 * time.Millisecond,
		now:               time.Now,
		stdout:            func() io.Writer { return os.Stdout },
		stderr:            func() io.Writer { return os.Stderr },
	}
}

// withRunner is a with r as its runner, for a test that has set up other fields
// on a and dispatches against several runners.
func (a app) withRunner(r gdurunner.Runner) app {
	a.r = pinned(r)
	return a
}

// testContext is the kubeconfig context of every test cluster: the answer of `kubectl config
// current-context`, which the run reads once before its first client is built (pinKubernetes).
const testContext = "test-ctx"

// pinnedRunner is a kubeconfig with one current context, in front of a test's fake. It answers
// the run's read of the context itself and takes the --context the client then writes out of
// every command it hands on, so a fake's calls, its queue of answers and its argv checks read as
// the commands of the verb alone; the read and the flag are pinned where they are the subject
// (TestKubernetesRunIsPinnedToOneContext and the tests beside it), on a runner that is not this
// one (rawApp).
type pinnedRunner struct{ gdurunner.Runner }

// pinned is r behind a kubeconfig with a current context; a nil r stays nil.
func pinned(r gdurunner.Runner) gdurunner.Runner {
	if r == nil {
		return nil
	}
	return pinnedRunner{r}
}

// rawApp is a with r as its runner as it is, with no kubeconfig in front of it: a run on
// kubernetes then reads its context from r, as it does from kubectl.
func (a app) rawApp(r gdurunner.Runner) app {
	a.r = r
	return a
}

// readsContext reports whether argv is `config current-context`.
func readsContext(argv []string) bool {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "config" && argv[i+1] == "current-context" {
			return true
		}
	}
	return false
}

// unpinned is c without the --context=testContext the pinned client writes after the program.
func unpinned(c gdurunner.Cmd) gdurunner.Cmd {
	c.Argv = slices.DeleteFunc(slices.Clone(c.Argv), func(t string) bool { return t == "--context="+testContext })
	return c
}

func (p pinnedRunner) Run(ctx context.Context, c gdurunner.Cmd, stdout, stderr io.Writer) error {
	if readsContext(c.Argv) {
		scriptOut(stdout, testContext+"\n")
		return nil
	}
	return p.Runner.Run(ctx, unpinned(c), stdout, stderr)
}

func (p pinnedRunner) Attach(c gdurunner.Cmd, stdin, stdout, stderr *os.File) (int, error) {
	return p.Runner.Attach(unpinned(c), stdin, stdout, stderr)
}

// withPrompter gives a a prompter (the seam behind the platform menu, the status
// install confirmation, both remove questions and cli's terminal check) whose
// terminal answer and input the test controls. input is every line the run may
// read, one per question: the prompter holds a single reader, so a run that asks
// twice needs two lines. It returns the buffer the questions are written to. It
// never touches the real os.Stdin, so it carries no risk of blocking on a read
// regardless of how the test binary itself was invoked.
func withPrompter(a *app, terminal bool, input string) *bytes.Buffer {
	out := &bytes.Buffer{}
	a.prompter = confirm.New(confirm.Options{
		IsTerminal: func() bool { return terminal },
		In:         strings.NewReader(input),
		Out:        out,
	})
	return out
}

// ---- deploy/remove seam helpers -------------------------------------------------

// The deploy/remove seam's fake is M's runnertest.Fake. The scripts below are what a test
// gives it: defaultScript is the answer to a command nothing else scripted, failingFake
// fails every call from an index on (runnertest.FailFrom), and queueScript answers each
// call in turn from a queue.

// scriptOut writes a fake's scripted output to the stream a caller handed it. A nil
// writer discards the stream, as the shared runner's does.
func scriptOut(w io.Writer, s string) {
	if w != nil && s != "" {
		fmt.Fprint(w, s)
	}
}

// defaultScript is what a fake says to a command a test did not script, in front of rest
// (which answers whatever is left, and the zero Reply when nil): M's default answers to
// the commands its own clients send -- "yes" to a kubectl auth can-i (rbac.Run refuses
// anything else), namespace/<ns> to the namespace read (an existing namespace, so a deploy
// has nothing more to ask) and the program `systemctl show -p ExecStart` names.
func defaultScript(rest runnertest.Script) runnertest.Script {
	return kubetest.CanI(kubetest.Namespaces(systemdtest.UnitProgram(rest, "/usr/bin/podman")))
}

// removeReads answers the two reads a docker or podman remove makes besides its engine calls: the
// unit's load state (loaded, so the unit is stopped, and with it unit file or none: the test says
// which) and the container (no such container: both engines print an empty list), in front of
// rest.
func removeReads(rest runnertest.Script) runnertest.Script {
	return func(n int, c runnertest.Call) runnertest.Reply {
		switch {
		case c.HasTokens("container", "inspect"):
			return runnertest.Reply{Stdout: "[]\n"}
		case c.Name() == "systemctl" && c.HasTokens("-p", "LoadState"):
			return runnertest.Reply{Stdout: "LoadState=loaded\n"}
		}
		return rest(n, c)
	}
}

// newRemoveFake is newFake for a docker or podman remove: removeReads in front of defaultScript.
func newRemoveFake() *runnertest.Fake {
	return &runnertest.Fake{Script: removeReads(defaultScript(outScript)), NoAttach: true}
}

// outScript answers "out" on stdout to every call it is handed.
func outScript(int, runnertest.Call) runnertest.Reply { return runnertest.Reply{Stdout: "out"} }

// newFake is a fake that records every call and answers by defaultScript, "out" otherwise.
// Pass it to dispatch (not run, which always uses the production gdurunner.Exec{}) so it
// reaches the deploy/remove seam as an explicit argument rather than through mutable
// package state. It refuses Attach.
func newFake() *runnertest.Fake {
	return &runnertest.Fake{Script: defaultScript(outScript), NoAttach: true}
}

// failingFake is newFake failing every call from index from onward with err (the failure
// of a command that ran and exited 1, its text on both streams: runnertest.FailFrom).
func failingFake(err error, from int) *runnertest.Fake {
	return &runnertest.Fake{Script: runnertest.FailFrom(defaultScript(outScript), from, err), NoAttach: true}
}

// queuedResp is one (out, err) pair a queued call returns.
type queuedResp struct {
	out string
	err error
}

// queueScript answers each call in turn from resp (e.g. probe-absent, then
// install-succeeds, then run-standby) rather than failingFake's uniform "fail from index
// N onward". Calls beyond len(resp) succeed with no output, except that a kubectl auth
// can-i still answers "yes" and the namespace read still finds the namespace
// (defaultScript).
//
// An err is a command that ran and exited 1 unless it already carries a status, and its
// out reaches both streams (runnertest.Fail).
func queueScript(resp []queuedResp) runnertest.Script {
	replies := make([]runnertest.Reply, len(resp))
	for i, r := range resp {
		if r.err != nil {
			replies[i] = runnertest.Fail(r.out, r.err)
		} else {
			replies[i] = runnertest.Reply{Stdout: r.out}
		}
	}
	return runnertest.SeqThen(defaultScript(nil), replies...)
}

// queueFake is a fake that answers by queueScript. It refuses Attach.
func queueFake(resp []queuedResp) *runnertest.Fake {
	return &runnertest.Fake{Script: queueScript(resp), NoAttach: true}
}

// ---- a) exit-code contract -----------------------------------------------------

func TestExitCodeContract(t *testing.T) {
	validDir := workflowDir(t, validWF)
	invalidDir := workflowDir(t, invalidWF)
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"nil args", nil, 2},
		{"unknown command", []string{"bogus"}, 2},
		{"help short", []string{"-h"}, 0},
		{"help long", []string{"--help"}, 0},
		{"help word", []string{"help"}, 0},
		// Requested help is never an error, wherever it is asked: after a verb,
		// as the help verb's argument, or somewhere among the flags (routed
		// through the flag parser as ErrHelp).
		{"verb help short", []string{"status", "-h"}, 0},
		{"cli help", []string{"cli", "-h"}, 0},
		{"verb help long", []string{"deploy", "--help"}, 0},
		{"verb help via flag parser", []string{"examples", "-f", "-h"}, 0},
		{"help with a command", []string{"help", "status"}, 0},
		{"help with an alias", []string{"help", "sts"}, 0},
		{"help with an unknown command", []string{"help", "bogus"}, 2},
		{"unknown flag", []string{"generate", "config", "-nope"}, 2},
		{"missing env file", []string{"generate", "config", "-e", filepath.Join(validDir, "does-not-exist.yaml")}, 2},
		{"invalid spec", []string{"generate", "config", "-e", filepath.Join(invalidDir, "env.yaml")}, 2},
		{"generate bogus target", []string{"generate", "bogus"}, 2},
		{"deploy bogus platform", []string{"deploy", "bogus"}, 2},
		{"download missing target", []string{"download"}, 2},
		// cli is the one verb whose exit code can leave this table, but only
		// once a session is actually running inside an instance. Everything
		// decided from the command line alone still answers 2.
		{"cli unexpected positional", []string{"cli", "bogus"}, 2},
		{"cli separator with no command", []string{"cli", "--platform", "docker", "--container", "c", "--"}, 2},
		{"download unknown target", []string{"download", "bogus"}, 2},
		{"download missing set", []string{"download", "jar"}, 2},
		{"download unknown set", []string{"download", "jar", "bogus"}, 2},
		{"auto-complete no shell", []string{"auto-complete"}, 2},
		{"auto-complete bogus shell", []string{"auto-complete", "bogus"}, 2},
		// "completion" was the verb's old name; the rename to "auto-complete" is a
		// deliberate clean break with no compatibility alias, so this now exits 2
		// as an unknown command rather than reaching runAutoComplete.
		{"completion is no longer a command", []string{"completion", "bash"}, 2},
		// Deliberately unassigned near misses for the alias table below: none of
		// these short forms were picked as an alias, so each must stay unknown.
		{"near miss d", []string{"d"}, 2},
		{"near miss v", []string{"v"}, 2},
		{"near miss s", []string{"s"}, 2},
		{"near miss g", []string{"g"}, 2},
		{"near miss comp", []string{"comp"}, 2},
		{"near miss h", []string{"h"}, 2},
		{"near miss hlp", []string{"hlp"}, 2},
		{"near miss stat", []string{"stat"}, 2},
		// "dep" was deploy's short form before it was aligned with solace-util's
		// "dp". Same clean-break rule as the "completion" rename above: the old
		// spelling is not kept as a compatibility alias, and pinning it here is
		// what stops it quietly coming back.
		{"dep is no longer deploy", []string{"dep"}, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake()
			if got := dispatch(c.args, testApp(f)); got != c.want {
				t.Errorf("dispatch(%v) = %d, want %d", c.args, got, c.want)
			}
			// Every case here is a rejection (bad usage or a missing deploy section):
			// none of them should ever reach the runner.
			if len(f.Calls()) != 0 {
				t.Errorf("dispatch(%v): runner must not be invoked on a rejection, got %d calls", c.args, len(f.Calls()))
			}
		})
	}
}

// TestFailFastPrintsEverySharedProblemOrTheFirst pins how a command other than
// validate stops on bad config, always with exit 2: when the first issue is one
// of the module's check (Shared, which validate.Run puts first), every Shared
// issue is printed and the tool's own findings are not; otherwise the first
// issue alone.
func TestFailFastPrintsEverySharedProblemOrTheFirst(t *testing.T) {
	own1 := validate.Issue{File: "10.yaml", Msg: "own one"}
	own2 := validate.Issue{File: "10.yaml", Msg: "own two"}
	shared1 := validate.Issue{File: "env.yaml", Msg: "shared one", Shared: true}
	shared2 := validate.Issue{File: "env.yaml", Msg: "shared two", Shared: true}
	for _, c := range []struct {
		name   string
		errs   []validate.Issue
		want   []string
		absent []string
	}{
		{"shared first: every shared problem", []validate.Issue{shared1, shared2, own1},
			[]string{"[fail] generate: env.yaml: shared one\n     > env.yaml: shared two\n"}, []string{"own one"}},
		{"own first: the first alone", []validate.Issue{own1, own2, shared1},
			[]string{"[fail] generate: 10.yaml: own one\n"}, []string{"own two", "shared one"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			code := -1
			stderr := capturetest.Stderr(t, func() {
				a := testApp(nil)
				code = a.failUsage("generate", issueErr(c.errs))
			})
			if code != 2 {
				t.Errorf("exit = %d, want 2", code)
			}
			for _, w := range c.want {
				if !strings.Contains(stderr, w) {
					t.Errorf("stderr should carry %q, got:\n%s", w, stderr)
				}
			}
			for _, a := range c.absent {
				if strings.Contains(stderr, a) {
					t.Errorf("stderr must not carry %q, got:\n%s", a, stderr)
				}
			}
		})
	}
}

// TestUsageExitEachPrintsEveryJoinedProblem pins how a refusal of the module
// that joins every problem it found (errors.Join) is printed: one "[fail]" closing
// line naming the command, the first problem after it and each other on a ">" line,
// exit 2, and a plain error as one line.
func TestUsageExitEachPrintsEveryJoinedProblem(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"joined", errors.Join(errors.New("first problem"), errors.New("second problem")), "[fail] remove kubernetes: first problem\n     > second problem\n"},
		{"plain", errors.New("one problem"), "[fail] remove kubernetes: one problem\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			code := -1
			stderr := capturetest.Stderr(t, func() {
				a := testApp(nil)
				code = a.failUsage("remove kubernetes", c.err)
			})
			if code != 2 || stderr != c.want {
				t.Errorf("exit = %d with stderr %q, want 2 with %q", code, stderr, c.want)
			}
		})
	}
}

// TestAutoCompleteDispatchPrintsScript covers the success path the exit-code
// table cannot: every modeled shell exits 0, writes its script to stdout
// (never a file), and never reaches the runner -- rendering is compiled-in, so
// it needs no env.yaml and no exec.
func TestAutoCompleteDispatchPrintsScript(t *testing.T) {
	for _, shell := range targetNames("auto-complete") {
		t.Run(shell, func(t *testing.T) {
			f := newFake()
			code := -1
			out := capturetest.Stdout(t, func() { code = dispatch([]string{"auto-complete", shell}, testApp(f)) })
			if code != 0 {
				t.Errorf("dispatch(auto-complete %s) = %d, want 0", shell, code)
			}
			if !strings.Contains(out, "solmq-conn-util") {
				t.Errorf("auto-complete %s: stdout does not look like a completion script: %q", shell, truncate(out))
			}
			if len(f.Calls()) != 0 {
				t.Errorf("auto-complete %s: runner must not be invoked, got %d calls", shell, len(f.Calls()))
			}
		})
	}
}

// truncate keeps a failure message readable when a whole script would otherwise
// be dumped into it.
func truncate(s string) string {
	const max = 120
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// ---- a1) alias resolution ---------------------------------------------------

// TestVerbAliasesDispatchLikeCanonical checks each of the nine modeled
// aliases (cliVerb.Aliases in commands.go) reaches exactly the same handler as
// its canonical verb: the same trailing args, dispatched once under the alias
// and once under the canonical name, must produce the same exit code, the
// same stdout/stderr, and the same runner calls. Each rest is picked to fail
// fast (a bad positional, a missing env file, an unknown flag) so the pair
// never reaches the runner or touches the filesystem beyond a failed open,
// keeping the comparison cheap and deterministic.
func TestVerbAliasesDispatchLikeCanonical(t *testing.T) {
	missingEnv := filepath.Join(t.TempDir(), "does-not-exist.yaml")
	cases := []struct {
		canonical string
		alias     string
		rest      []string
	}{
		{"generate", "gen", []string{"bogus"}},
		{"deploy", "dp", []string{"bogus"}},
		{"remove", "rm", []string{"bogus"}},
		{"status", "sts", []string{"bogus"}},
		{"logs", "lg", []string{"bogus"}},
		{"version", "ver", nil},
		{"validate", "vld", []string{"-e", missingEnv}},
		{"examples", "eg", []string{"-nope"}},
		{"download", "dl", []string{"jar", "bogus"}},
	}
	for _, c := range cases {
		t.Run(c.alias, func(t *testing.T) {
			fCanon, fAlias := newFake(), newFake()
			var canonCode, aliasCode int
			var canonErrOut, aliasErrOut string
			canonOut := capturetest.Stdout(t, func() {
				canonErrOut = capturetest.Stderr(t, func() {
					canonCode = dispatch(append([]string{c.canonical}, c.rest...), testApp(fCanon))
				})
			})
			aliasOut := capturetest.Stdout(t, func() {
				aliasErrOut = capturetest.Stderr(t, func() {
					aliasCode = dispatch(append([]string{c.alias}, c.rest...), testApp(fAlias))
				})
			})
			if aliasCode != canonCode {
				t.Errorf("dispatch(%s %v) = %d, want %d (canonical %s)", c.alias, c.rest, aliasCode, canonCode, c.canonical)
			}
			if aliasOut != canonOut {
				t.Errorf("dispatch(%s %v) stdout = %q, want %q (canonical %s)", c.alias, c.rest, aliasOut, canonOut, c.canonical)
			}
			if aliasErrOut != canonErrOut {
				t.Errorf("dispatch(%s %v) stderr = %q, want %q (canonical %s)", c.alias, c.rest, aliasErrOut, canonErrOut, c.canonical)
			}
			if !runnertest.SameCalls(fAlias.Calls(), fCanon.Calls()) {
				t.Errorf("dispatch(%s %v) runner calls = %v, want %v (canonical %s)", c.alias, c.rest, fAlias.Calls(), fCanon.Calls(), c.canonical)
			}
		})
	}
}

// ---- a2) command-model / dispatch drift guard ------------------------------------

// TestDispatchHandlersMatchModel guards against the class of drift task 2 fixed
// by hand (examples' default dir: the model and docs agreed while the code
// disagreed with both): the handler maps dispatch/runGenerate/runAction actually
// use must name exactly the verbs/targets cliVerbs (commands.go) documents, in
// both directions -- a modeled entry with no handler, or a handler with no
// modeled entry, must fail. deploy/remove no longer model a positional Targets
// list (the platform is resolved via --platform, not looked up from args[0]),
// so their platform-map coverage is gated separately by
// TestPlatformMapsCoverThreeNames instead of against cliVerbs here.
func TestDispatchHandlersMatchModel(t *testing.T) {
	verbNames := make(map[string]bool, len(cliVerbs))
	for _, v := range cliVerbs {
		verbNames[v.Name] = true
	}
	assertSameNameSet(t, "verb", verbNames, keySet(verbHandlers))
	assertSameNameSet(t, "generate target", nameSet(targetNames("generate")), keySet(genTargets))
	assertSameNameSet(t, "completion shell", nameSet(targetNames("auto-complete")), keySet(completionShellRenderers))
}

// TestPlatformMapsCoverThreeNames guards every platform-keyed map in this file
// (generate's platform fallback, deploy's and remove's platform dispatch)
// against the same platformNames list resolvePlatform validates --platform
// against, so a platform added to one and not the other fails here instead of
// drifting silently.
func TestPlatformMapsCoverThreeNames(t *testing.T) {
	assertSameNameSet(t, "generate platform renderer", nameSet(platformNames), keySet(platformGenerators))
	assertSameNameSet(t, "deploy platform handler", nameSet(platformNames), keySet(actTargets))
	assertSameNameSet(t, "remove platform handler", nameSet(platformNames), keySet(removeTargets))
}

func nameSet(names []string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

func keySet[V any](m map[string]V) map[string]bool {
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}

// assertSameNameSet fails if either set contains a name the other lacks.
func assertSameNameSet(t *testing.T, label string, modeled, handlers map[string]bool) {
	t.Helper()
	for name := range modeled {
		if !handlers[name] {
			t.Errorf("%s %q is modeled (commands.go) but has no handler", label, name)
		}
	}
	for name := range handlers {
		if !modeled[name] {
			t.Errorf("%s handler %q has no modeled (commands.go) entry", label, name)
		}
	}
}

// ---- b) generate config: stdout vs file ----------------------------------------

func TestGenerateConfigStdoutAndFileMatch(t *testing.T) {
	// Two separate runs: without pinning the status account's password each
	// would mint its own, so the comparison would fail on the one line that is
	// designed to differ. Pinning it via the documented override leaves the
	// rest of the document -- what this test is actually about -- comparable.
	t.Setenv(spec.StatusUserPasswordEnvVar, "pinned-for-reproducible-output")

	dir := workflowDir(t, validWF)
	envPath := filepath.Join(dir, "env.yaml")

	var code int
	stdout := capturetest.Stdout(t, func() { code = run([]string{"generate", "config", "-e", envPath}) })
	if code != 0 {
		t.Fatalf("stdout run exit=%d", code)
	}
	if !strings.Contains(stdout, "spring:") {
		t.Errorf("stdout missing spring:\n%s", stdout)
	}

	// Output outside the env dir: the workflow scanner reads every yaml there
	// (file_pattern "*") and would parse a previous run's output as a workflow.
	out := filepath.Join(t.TempDir(), "out.yml")
	if code := run([]string{"generate", "config", "-e", envPath, "-o", out}); code != 0 {
		t.Fatalf("file run exit=%d", code)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != stdout {
		t.Errorf("file content differs from stdout:\nfile=%q\nstdout=%q", b, stdout)
	}
}

// TestGenerateConfigTargetAliasResolves covers the `cfg` short spelling the same
// way TestStatusTargetAliasesResolve covers cnt/app: the model declares it, so
// the positional must reach genConfig through resolveTarget rather than a
// literal comparison against the canonical word. Without the resolve call the
// alias is documented but exits 2, which is the failure this pins.
func TestGenerateConfigTargetAliasResolves(t *testing.T) {
	t.Setenv(spec.StatusUserPasswordEnvVar, "pinned-for-reproducible-output")

	if got := resolveTarget("generate", "cfg"); got != tgtConfig {
		t.Errorf("resolveTarget(generate, cfg) = %q, want %q", got, tgtConfig)
	}

	envPath := filepath.Join(workflowDir(t, validWF), "env.yaml")
	var code int
	stdout := capturetest.Stdout(t, func() { code = run([]string{"gen", "cfg", "-e", envPath}) })
	if code != 0 {
		t.Fatalf("`gen cfg` exit=%d, want 0", code)
	}
	if !strings.Contains(stdout, "spring:") {
		t.Errorf("`gen cfg` stdout missing spring:\n%s", stdout)
	}
}

// ---- c) workflow count cap -------------------------------------------------------

// TestGenerateConfigWorkflowCapExceeded pins the new hard-validation behavior:
// a folder with more workflows than its image release runs (here 3.1.0, so 20)
// is a fatal error (checkWorkflowCount), not something the tool splits across instances, and
// generate config must write no output file at all in that case.
func TestGenerateConfigWorkflowCapExceeded(t *testing.T) {
	dir := manyWorkflowsDir(t, 21) // > the 3.1.0 cap (20)
	outDir := t.TempDir()          // outside the env dir, which the scanner reads wholesale
	out := filepath.Join(outDir, "out.yml")

	var code int
	stderr := capturetest.Stderr(t, func() {
		code = run([]string{"generate", "config", "-e", filepath.Join(dir, "env.yaml"), "-o", out})
	})
	if code != 2 {
		t.Fatalf("exit=%d, want 2", code)
	}
	if !strings.Contains(stderr, "21 workflows found") || !strings.Contains(stderr, "connector 3.1.0 runs at most 20") {
		t.Errorf("stderr missing cap error, got:\n%s", stderr)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("no output file should be written when the workflow cap is exceeded, stat err=%v", err)
	}
}

// ---- d) flags before/after the positional target --------------------------------

func TestGenerateFlagsBeforeAndAfterPositional(t *testing.T) {
	dir := workflowDir(t, validWF)
	envPath := filepath.Join(dir, "env.yaml")

	// Outputs go to a separate dir: the workflow scanner reads every yaml in
	// the env dir (file_pattern "*"), so an output written there would be
	// parsed as a workflow on the next run.
	outDir := t.TempDir()
	before := filepath.Join(outDir, "before.yml")
	if code := run([]string{"generate", "-e", envPath, "-o", before, "config"}); code != 0 {
		t.Fatalf("flags-before-target exit=%d", code)
	}
	if _, err := os.Stat(before); err != nil {
		t.Errorf("flags-before-target: output not written: %v", err)
	}

	after := filepath.Join(outDir, "after.yml")
	if code := run([]string{"generate", "config", "-e", envPath, "-o", after}); code != 0 {
		t.Fatalf("flags-after-target exit=%d", code)
	}
	if _, err := os.Stat(after); err != nil {
		t.Errorf("flags-after-target (documented usage): output not written: %v", err)
	}
}

// ---- e) emit write error via run() -----------------------------------------------

func TestGenerateConfigEmitWriteError(t *testing.T) {
	dir := workflowDir(t, validWF)
	bad := filepath.Join(dir, "no-such-subdir", "o.yml") // parent dir does not exist
	if code := run([]string{"generate", "config", "-e", filepath.Join(dir, "env.yaml"), "-o", bad}); code != 1 {
		t.Fatalf("emit to unwritable path should return 1, got %d", code)
	}
}

// ---- f) loadEnv path resolution --------------------------------------------------

func TestLoadEnvWorkflowsDirRelativeToEnvFile(t *testing.T) {
	base := t.TempDir()
	envDir := filepath.Join(base, "config")
	wfDir := filepath.Join(envDir, "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	filetest.Write(t, envDir, "env.yaml", "workflows:\n  dir: workflows\n")
	filetest.Write(t, wfDir, "10.yaml", validWF)

	// cwd differs from envDir, so a cwd-relative (rather than env-file-relative)
	// resolution of workflows.dir would miss the folder entirely.
	t.Chdir(t.TempDir())

	var code int
	stdout := capturetest.Stdout(t, func() {
		code = run([]string{"generate", "config", "-e", filepath.Join(envDir, "env.yaml")})
	})
	if code != 0 {
		t.Fatalf("exit=%d, stdout=%s", code, stdout)
	}
	if !strings.Contains(stdout, "spring:") {
		t.Errorf("expected rendered config, got:\n%s", stdout)
	}
}

func TestLoadEnvExcludesEnvFileFromWorkflowSet(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", bareEnv) // workflows.dir "." + file_pattern "*" also matches env.yaml itself
	filetest.Write(t, dir, "10.yaml", validWF)
	// If scan.Scan did not exclude the env file, it would be parsed as a malformed
	// workflow (no source:/target:) and validation would fail.
	if code := run([]string{"generate", "config", "-e", filepath.Join(dir, "env.yaml")}); code != 0 {
		t.Fatalf("env.yaml must be excluded from its own workflow scan, exit=%d", code)
	}
}

// ---- g) deploy/remove via the runner seam ----------------------------------------
//
// These tests call dispatch directly (not run) so they can pass a fake runner
// explicitly instead of mutating package-level state.

func TestDeployKubernetesSeamHappyPath(t *testing.T) {
	f := newFake()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)
	filetest.Write(t, dir, "10.yaml", validWF)

	if code := dispatch([]string{"deploy", "--platform", "kubernetes", "-e", filepath.Join(dir, "env.yaml")}, testApp(f)); code != 0 {
		t.Fatalf("exit=%d", code)
	}
	// The read-only probes come first, one per kind the manifest writes
	// (deployments and secrets: the config Secret and the credentials Secret), then the namespace
	// read (it exists, so nothing is created), the apply, and the rollout wait.
	if len(f.Calls()) != kubeProbes+3 {
		t.Fatalf("want %d calls to the runner (probes, namespace read, apply, rollout status), got %d: %+v", kubeProbes+3, len(f.Calls()), f.Calls())
	}
	for i, resource := range []string{"deployments", "secrets"} {
		want := []string{"kubectl", "auth", "can-i", "create", resource, "-n", "solace-connectors"}
		if !reflect.DeepEqual(f.Calls()[i].Argv, want) {
			t.Errorf("probe %d argv = %v, want %v", i, f.Calls()[i].Argv, want)
		}
	}
	if want := []string{"kubectl", "get", "namespace", "solace-connectors", "--ignore-not-found", "-o", "name"}; !reflect.DeepEqual(f.Calls()[kubeProbes].Argv, want) {
		t.Errorf("namespace read argv = %v, want %v", f.Calls()[kubeProbes].Argv, want)
	}
	apply := f.Calls()[kubeProbes+1]
	if want := []string{"kubectl", "apply", "-f", "-"}; !reflect.DeepEqual(apply.Argv, want) {
		t.Errorf("argv = %v, want %v", apply.Argv, want)
	}
	if !strings.Contains(string(apply.Stdin), "kind: Deployment") {
		t.Errorf("manifest on stdin missing kind: Deployment:\n%s", string(apply.Stdin))
	}
	if want := []string{"kubectl", "rollout", "status", "deployment/solmq-connector", "-n", "solace-connectors", "--timeout=300s"}; !reflect.DeepEqual(f.Calls()[kubeProbes+2].Argv, want) {
		t.Errorf("rollout wait argv = %v, want %v", f.Calls()[kubeProbes+2].Argv, want)
	}
}

func TestRemoveKubernetesSeamHappyPath(t *testing.T) {
	// The probes, the manifest delete, the namespace read (a kind listing, then the
	// objects of the empty namespace, so the run reaches the namespace questions),
	// the permission probe for deleting it, and the delete.
	f := queueFake(removeResp(gateResp()...))
	// remove asks before it tears down; this test is about the argv that
	// follows, so it answers yes, then yes and the name to the namespace. The
	// prompts themselves are covered below.
	a := testApp(nil)
	withPrompter(&a, true, "y\ny\n"+kubeNS+"\n")
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)
	filetest.Write(t, dir, "10.yaml", validWF)

	if code := dispatch([]string{"remove", "--platform", "kubernetes", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f)); code != 0 {
		t.Fatalf("exit=%d", code)
	}
	if len(f.Calls()) != removeCalls {
		t.Fatalf("want %d calls (probes, delete, kinds, listing, delete probe, namespace delete), got %d: %+v", removeCalls, len(f.Calls()), f.Calls())
	}
	// The teardown asks delete of exactly the kinds it deletes, in the order the
	// objects appear (gen.KubernetesRemoveSet): kubeEnv names the instance and its
	// namespace and nothing else, so the Deployment and the config Secret.
	for i, resource := range []string{"deployments", "secrets"} {
		want := []string{"kubectl", "auth", "can-i", "delete", resource, "-n", "solace-connectors"}
		if !reflect.DeepEqual(f.Calls()[i].Argv, want) {
			t.Errorf("probe %d argv = %v, want %v", i, f.Calls()[i].Argv, want)
		}
	}
	del := f.Calls()[removeProbes]
	if want := []string{"kubectl", "delete", "-f", "-", "--ignore-not-found", "--timeout=300s"}; !reflect.DeepEqual(del.Argv, want) {
		t.Errorf("argv = %v, want %v", del.Argv, want)
	}
	// What is deleted goes by kind and derived name alone, never by label, and a
	// name that is not there is no error (--ignore-not-found).
	if got := teardownObjects(string(del.Stdin)); !reflect.DeepEqual(got, kubeTeardownObjects) {
		t.Errorf("the teardown deletes %v, want %v:\n%s", got, kubeTeardownObjects, string(del.Stdin))
	}
}

// kubeProbes is how many permission probes a deploy of kubeEnv asks before its
// first write: deployments and secrets (kubeEnv lists no service port and no
// libs claim; the config Secret is always written, and the credentials of
// validWF make the tool build the credentials Secret too, which one probe covers).
const kubeProbes = 2

// removeProbes is how many a remove of kubeEnv asks: delete of each kind it
// deletes (gen.KubernetesRemoveSet) -- deployments and secrets, since kubeEnv
// states nothing past the names. validWF's credentials are in a workflow, which
// remove does not read.
const removeProbes = 2

// kubeNS is the namespace kubeEnv names, which the gate asks to have typed back.
const kubeNS = "solace-connectors"

// nsGateCalls is how many calls the namespace gate makes when it deletes: the kind
// listing and the objects listing (nsgate.Read), the delete permission and the delete.
const nsGateCalls = 4

// removeCalls is every call of a remove of kubeEnv that ends in the namespace delete:
// the probes, the manifest delete and the gate's calls.
const removeCalls = removeProbes + 1 + nsGateCalls

// yesProbes answers n permission probes with a yes.
func yesProbes(n int) []queuedResp {
	out := make([]queuedResp, n)
	for i := range out {
		out[i] = queuedResp{"yes\n", nil}
	}
	return out
}

// removeResp is the answers a kubernetes remove of kubeEnv reads: its probes, the
// manifest delete (no output), then rest, the namespace gate's calls.
func removeResp(rest ...queuedResp) []queuedResp {
	return append(append(yesProbes(removeProbes), queuedResp{"", nil}), rest...)
}

// nsReads are the two answers nsgate.Read gets: the kinds api-resources lists, then the
// listing the template prints for items (nsList).
func nsReads(items ...string) []queuedResp {
	return []queuedResp{{"pods\nsecrets\nconfigmaps\n", nil}, {nsList(items...), nil}}
}

// gateResp is every answer the namespace gate reads when it goes all the way: the reads
// of a namespace holding items, a yes to the delete permission and the delete's output.
func gateResp(items ...string) []queuedResp {
	return append(nsReads(items...), queuedResp{"yes\n", nil}, queuedResp{"", nil})
}

// TestDeployKubernetesProbesOperatorSecrets pins the deploy-time check of a
// Secret the operator manages and the pod mounts: after the permission probes,
// one read of the Secret's key names (kube.Client.CheckSecretKeys); a missing
// Secret or key stops the deploy before anything is applied, a Secret the
// identity may not read only warns, and a complete one lets the apply through.
// The read asks for the names of the keys and never for the Secret as JSON.
// remove never probes.
func TestDeployKubernetesProbesOperatorSecrets(t *testing.T) {
	env := sharedEnv + "tls:\n  stores:\n    ts:\n      password: pw\n      existing:\n        secret:\n          name: broker-cert\n          key: ca.p12\n" + kubeEnv
	notFound := errors.New("exit status 1")
	for _, c := range []struct {
		name      string
		reply     queuedResp
		wantCode  int
		wantApply bool
	}{
		{"missing Secret", queuedResp{`Error from server (NotFound): secrets "broker-cert" not found`, notFound}, 1, false},
		{"missing key", queuedResp{"tls.crt\n", nil}, 1, false},
		{"not allowed to read it", queuedResp{`Error from server (Forbidden): secrets "broker-cert" is forbidden`, notFound}, 0, true},
		{"complete", queuedResp{"ca.p12\n", nil}, 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := queueFake(append(yesProbes(kubeProbes), c.reply))
			dir := t.TempDir()
			filetest.Write(t, dir, "env.yaml", env)
			filetest.Write(t, dir, "10.yaml", tlsWF)
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{"deploy", "--platform", "kubernetes", "-e", filepath.Join(dir, "env.yaml")}, testApp(f))
			})
			if code != c.wantCode {
				t.Fatalf("exit = %d, want %d\n%s", code, c.wantCode, stderr)
			}
			if len(f.Calls()) <= kubeProbes {
				t.Fatalf("no call after the probes: %+v", f.Calls())
			}
			read := f.Calls()[kubeProbes].Argv
			if len(read) != 8 || !reflect.DeepEqual(read[:7], []string{"kubectl", "get", "secret", "broker-cert", "-n", "solace-connectors", "-o"}) ||
				!strings.HasPrefix(read[7], "go-template=") || strings.Contains(strings.Join(read, " "), "json") {
				t.Fatalf("call %d = %v, want a read of the key names of secret broker-cert in a go-template, never JSON", kubeProbes, read)
			}
			applied := false
			for _, call := range f.Calls() {
				applied = applied || reflect.DeepEqual(call.Argv, []string{"kubectl", "apply", "-f", "-"})
			}
			if applied != c.wantApply {
				t.Errorf("applied = %v, want %v: %+v\n%s", applied, c.wantApply, f.Calls(), stderr)
			}
			if c.name != "complete" && !strings.Contains(stderr, "the Secret broker-cert") {
				t.Errorf("stderr names no Secret:\n%s", stderr)
			}
		})
	}
}

// TestDeployKubernetesSeamRejectsUnsafeCommand mirrors the house pattern in
// internal/runner/runner_test.go's TestKubernetesRejectsUnsafeCommand: an unsafe
// command must fail before anything reaches the runner.
func TestDeployKubernetesSeamRejectsUnsafeCommand(t *testing.T) {
	f := newFake()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnvUnsafeCommand)
	filetest.Write(t, dir, "10.yaml", validWF)

	if code := dispatch([]string{"deploy", "--platform", "kubernetes", "-e", filepath.Join(dir, "env.yaml")}, testApp(f)); code != 2 {
		t.Fatalf("unsafe kubernetes.cli should exit 2, got %d", code)
	}
	if len(f.Calls()) != 0 {
		t.Fatalf("nothing must reach the runner when the command is rejected, got %d calls", len(f.Calls()))
	}
}

// TestDeployKubernetesRefusesAnExistingKeyOnASecretItWrites: credentials.existing
// on <name>-config, a Secret deploy writes itself, is a usage error that names the
// key, the Secret and the remedy, before a single call reaches kubectl. validate
// and generate refuse it too, and a docker deploy from the same file is not
// affected.
func TestDeployKubernetesRefusesAnExistingKeyOnASecretItWrites(t *testing.T) {
	f := newFake()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv+"  secrets:\n    credentials:\n      existing: solmq-connector-config\n"+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)
	env := filepath.Join(dir, "env.yaml")
	const msg = `kubernetes.secrets.credentials.existing names the Secret "solmq-connector-config", but deploy writes a Secret of that name itself: copy your Secret under another name, remove the old one from the namespace, name the new one in this key, then run again`

	code, stderr := runKube(t, testApp(f), env, "deploy")
	if code != 2 || !strings.Contains(stderr, msg) {
		t.Fatalf("deploy exit=%d, want 2 with the message\n%s", code, stderr)
	}
	if len(f.Calls()) != 0 {
		t.Fatalf("nothing must reach kubectl, got %d calls", len(f.Calls()))
	}
	for _, args := range [][]string{{"validate", "-e", env}, {"generate", "--platform", "kubernetes", "-e", env}} {
		var c int
		var se string
		so := capturetest.Stdout(t, func() { se = capturetest.Stderr(t, func() { c = dispatch(args, testApp(f)) }) })
		se += so
		if c != 2 || !strings.Contains(se, msg) {
			t.Errorf("%v exit=%d, want 2 with the message\n%s", args, c, se)
		}
	}
	var c int
	se := capturetest.Stderr(t, func() {
		c = dispatch([]string{"generate", "--platform", "docker", "-e", env}, testApp(f))
	})
	if strings.Contains(se, "deploy writes a Secret of that name itself") {
		t.Errorf("docker generate must not apply the kubernetes rule (exit %d)\n%s", c, se)
	}
}

// TestRemoveKubernetesSeamPromptsBeforeTearingDown is the confirmation half of
// TestRemoveKubernetesSeamHappyPath above: an accepted answer produces exactly
// the same calls, so the prompt gates the teardown without changing it.
func TestRemoveKubernetesSeamPromptsBeforeTearingDown(t *testing.T) {
	for _, answer := range []string{"y", "yes", "YES", "Y"} {
		t.Run(answer, func(t *testing.T) {
			f := queueFake(removeResp(gateResp()...))
			a := testApp(nil)
			withPrompter(&a, true, answer+"\n"+answer+"\n"+kubeNS+"\n")
			dir := t.TempDir()
			filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)
			filetest.Write(t, dir, "10.yaml", validWF)

			if code := dispatch([]string{"remove", "--platform", "kubernetes", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f)); code != 0 {
				t.Fatalf("exit=%d, want 0", code)
			}
			// The same answer approves the namespace question too, and the name is
			// typed, so every call happens: probes, delete, the namespace read, the
			// delete probe and the namespace delete.
			if len(f.Calls()) != removeCalls {
				t.Fatalf("want %d calls, got %d: %+v", removeCalls, len(f.Calls()), f.Calls())
			}
		})
	}
}

// TestRemoveDeclinedTouchesNothing pins the whole point of the prompt: a
// declined teardown runs nothing at all, not even the read-only preflight probe,
// because the question is asked before it. A blank line declines -- the safe
// answer is the one Enter gives.
func TestRemoveDeclinedTouchesNothing(t *testing.T) {
	for _, answer := range []string{"n", "no", "", "  ", "anything else"} {
		t.Run("answer="+answer, func(t *testing.T) {
			f := newFake()
			a := testApp(nil)
			withPrompter(&a, true, answer+"\n")
			dir := t.TempDir()
			filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)
			filetest.Write(t, dir, "10.yaml", validWF)

			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{"remove", "--platform", "kubernetes", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
			})
			if code != 0 {
				t.Fatalf("exit=%d, want 0 -- a teardown declined on purpose did not fail", code)
			}
			if len(f.Calls()) != 0 {
				t.Fatalf("nothing may run when the teardown is declined, got %d calls: %+v", len(f.Calls()), f.Calls())
			}
			if !strings.Contains(stderr, "cancelled") {
				t.Errorf("a declined teardown should say so, got:\n%s", stderr)
			}
		})
	}
}

// TestRemoveNoPromptSkipsThePromptEntirely covers the scripted path: --no-prompt must write
// no question at all, rather than asking it and ignoring the answer. Alone it never
// deletes the namespace, which stays with a warning naming the flag that would.
func TestRemoveNoPromptSkipsThePromptEntirely(t *testing.T) {
	f := queueFake(removeResp())
	a := testApp(nil)
	out := withPrompter(&a, true, "n\nn\n")

	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)
	filetest.Write(t, dir, "10.yaml", validWF)

	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"remove", "--platform", "kubernetes", noPromptFlagName, "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	// Probes and the delete: the namespace is kept before anything is read.
	if len(f.Calls()) != removeProbes+1 {
		t.Fatalf("want %d calls, got %d: %+v", removeProbes+1, len(f.Calls()), f.Calls())
	}
	if out.Len() != 0 {
		t.Errorf("--no-prompt must not prompt at all, got %q", out.String())
	}
	if want := "[warn] namespace solace-connectors was left in place: --no-prompt alone never deletes a namespace; pass --no-prompt --delete-namespace to delete it"; !strings.Contains(stderr, want) {
		t.Errorf("stderr lacks %q:\n%s", want, stderr)
	}
}

// TestRemoveNoPromptDeleteNamespaceRemovesAnEmptyNamespace is the other half: both flags
// answer every question, so an empty namespace is deleted with nothing asked, after the
// reads and the permission probe.
func TestRemoveNoPromptDeleteNamespaceRemovesAnEmptyNamespace(t *testing.T) {
	f := queueFake(removeResp(gateResp()...))
	a := testApp(nil)
	out := withPrompter(&a, true, "n\nn\n")

	code, stderr := runKube(t, a.withRunner(f), kubeFixture(t, kubeEnv), "remove", noPromptFlagName, deleteNamespaceFlagName)
	if code != 0 {
		t.Fatalf("exit=%d, want 0\n%s", code, stderr)
	}
	if len(f.Calls()) != removeCalls {
		t.Fatalf("want %d calls, got %d: %+v", removeCalls, len(f.Calls()), f.Calls())
	}
	if out.Len() != 0 {
		t.Errorf("both flags must not prompt at all, got %q", out.String())
	}
	if want := []string{"kubectl", "delete", "namespace", "solace-connectors", "--ignore-not-found", "--timeout=300s"}; !reflect.DeepEqual(f.Calls()[removeCalls-1].Argv, want) {
		t.Errorf("the namespace delete = %v, want %v", f.Calls()[removeCalls-1].Argv, want)
	}
	if !strings.Contains(stderr, "[ ok ] namespace solace-connectors removed") {
		t.Errorf("a deleted namespace reports ok:\n%s", stderr)
	}
}

// TestRemoveNonTTYFailsFastNamingTheFlag is the CI case: rather than blocking on
// a read that will never return, the prompt refuses and the error names the flag
// that skips it -- the same shape the platform menu and the status install
// confirmation use.
func TestRemoveNonTTYFailsFastNamingTheFlag(t *testing.T) {
	f := newFake()
	a := testApp(nil)
	out := withPrompter(&a, false, "y\ny\n")

	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)
	filetest.Write(t, dir, "10.yaml", validWF)

	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"remove", "--platform", "kubernetes", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
	})
	if code != 1 {
		t.Fatalf("exit=%d, want 1", code)
	}
	// The way out is the tool's own words: confirming the teardown names what to pass.
	if want := "confirming the teardown interactively"; !strings.Contains(stderr, want) || !strings.Contains(stderr, "pass "+noPromptFlagName+" instead") {
		t.Errorf("the refusal must say %q and \"pass %s instead\", got:\n%s", want, noPromptFlagName, stderr)
	}
	if len(f.Calls()) != 0 {
		t.Fatalf("nothing may run, got %d calls: %+v", len(f.Calls()), f.Calls())
	}
	if out.Len() != 0 {
		t.Errorf("a non-terminal must not be asked anything, got %q", out.String())
	}
}

// TestRemovePromptNamesWhatItWillDestroy is why the prompt is worth having: the
// question has to carry the identifier that tells one target from another, or an
// operator confirms "kubernetes" and loses production. On kubernetes that is the
// namespace.
func TestRemovePromptNamesWhatItWillDestroy(t *testing.T) {
	for _, c := range []struct {
		platform string
		env      string
		want     []string
	}{
		{"kubernetes", kubeEnv, []string{"solmq-connector", "solace-connectors"}},
		{"docker", dockerEnv, []string{"container"}},
		{"podman", podmanEnv(), []string{"container", ".service"}},
	} {
		t.Run(c.platform, func(t *testing.T) {
			f := newFake()
			a := testApp(nil)
			out := withPrompter(&a, true, "n\n")

			dir := t.TempDir()
			filetest.Write(t, dir, "env.yaml", sharedEnv+c.env)
			filetest.Write(t, dir, "10.yaml", validWF)

			capturetest.Stderr(t, func() {
				dispatch([]string{"remove", "--platform", c.platform, "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
			})
			asked := out.String()
			if !strings.Contains(asked, c.platform) {
				t.Errorf("the prompt should name the platform, got %q", asked)
			}
			for _, w := range c.want {
				if !strings.Contains(asked, w) {
					t.Errorf("the prompt should carry %q so the target is identifiable, got %q", w, asked)
				}
			}
		})
	}
}

// TestRemoveTargetDescriptions covers removeTarget directly, including the
// branches the end-to-end tests cannot reach: a section-less env (guards, since
// resolvePlatform demands the section for deploy/remove). A namespace-less
// kubernetes file never reaches the question (TestRemoveKubernetesNeedsTheNamespace).
func TestRemoveTargetDescriptions(t *testing.T) {
	kube := func(name, ns string) *spec.Env {
		e := &spec.Env{Kubernetes: &spec.Kubernetes{}}
		e.Kubernetes.Name = name
		e.Kubernetes.Namespace = ns
		return e
	}
	for _, c := range []struct {
		name     string
		platform string
		env      *spec.Env
		want     string
	}{
		{"kube with namespace", "kubernetes", kube("solmq", "prod"), "deployment solmq in namespace prod"},
		{"kube section missing", "kubernetes", &spec.Env{}, "the kubernetes deployment"},
		{"kube env nil", "kubernetes", nil, "the kubernetes deployment"},
		{"docker", "docker", &spec.Env{Docker: &spec.Docker{Docker: envblock.Docker{Name: "solmq-conn"}}}, "container solmq-conn"},
		{"docker section missing", "docker", &spec.Env{}, "the docker container"},
		{"podman", "podman", &spec.Env{Podman: &spec.Podman{Podman: envblock.Podman{Name: "solmq-conn"}}}, "container solmq-conn and its systemd unit solmq-conn.service"},
		{"podman section missing", "podman", &spec.Env{}, "the podman container"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := removeTarget(c.platform, c.env); got != c.want {
				t.Errorf("removeTarget(%q) = %q, want %q", c.platform, got, c.want)
			}
		})
	}
}

// ---- the namespace half of a kubernetes teardown ----

// nsList builds what the listing template of nsgate.Read prints for a namespace holding
// items (nsEntry, nsOwned): the quoted top kind, one line for each object, and the last
// line `end` that tells a cut answer from an empty namespace.
func nsList(items ...string) string {
	return "\"List\"\n" + strings.Join(items, "") + "end\n"
}

// nsEntry is one object of that listing: its apiVersion and kind, then its name (no uid, no
// deletion time). The apiVersion is the one the kind has in a cluster, which the
// counting of what a namespace holds reads (Events, the default ServiceAccount).
func nsEntry(kind, name string) string {
	api := "v1"
	switch kind {
	case "Deployment", "ReplicaSet", "StatefulSet", "DaemonSet":
		api = "apps/v1"
	case "Job":
		api = "batch/v1"
	}
	return fmt.Sprintf("%q\t%q\tn\t%q\t\"\"\t\"\"\n", api, kind, name)
}

// nsOwned is nsEntry for an object an ownerReference names ownerKind/ownerName as its owner.
func nsOwned(kind, name, ownerKind, ownerName string) string {
	return strings.TrimSuffix(nsEntry(kind, name), "\n") + fmt.Sprintf("\to\t%q\t%q\t\"\"\n", ownerKind, ownerName)
}

// kubeFixture writes env.yaml (the shared keys plus kube) and the valid workflow
// into a fresh directory and returns the env file's path.
func kubeFixture(t *testing.T, kube string) string {
	t.Helper()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kube)
	filetest.Write(t, dir, "10.yaml", validWF)
	return filepath.Join(dir, "env.yaml")
}

// runKube dispatches a kubernetes verb with a and returns its exit code and what
// it wrote to stderr.
func runKube(t *testing.T, a app, envPath string, args ...string) (int, string) {
	t.Helper()
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch(append(append([]string(nil), args...), "--platform", "kubernetes", "-e", envPath), a)
	})
	return code, stderr
}

// canIAsked lists the permission questions among calls, as "verb resource [flags]": every
// token after `auth can-i` as written, so an extra, missing or reordered flag shows (an A
// helper: kubetest.AskedBy keeps only the fields it parses).
func canIAsked(calls []runnertest.Call) []string {
	var out []string
	for _, c := range calls {
		for i := 0; i+1 < len(c.Argv); i++ {
			if c.Argv[i] == "auth" && c.Argv[i+1] == "can-i" {
				out = append(out, strings.Join(c.Argv[i+2:], " "))
				break
			}
		}
	}
	return out
}

// TestRemoveTeardownManifestOmitsTheNamespace is the bug this whole file exists
// for: the manifest piped to `kubectl delete -f -` used to carry a Namespace,
// which cascades to every object inside it -- including workloads this tool
// never deployed. The namespace is a separate, checked step now; the manifest
// must never carry it.
func TestRemoveTeardownManifestOmitsTheNamespace(t *testing.T) {
	f := queueFake(removeResp(gateResp()...))
	a := testApp(nil)
	withPrompter(&a, true, "y\ny\n"+kubeNS+"\n")
	env := kubeFixture(t, kubeEnv)

	if code, stderr := runKube(t, a.withRunner(f), env, "remove"); code != 0 {
		t.Fatalf("exit=%d, want 0\n%s", code, stderr)
	}
	if strings.Contains(string(f.Calls()[removeProbes].Stdin), "kind: Namespace") {
		t.Fatalf("a teardown manifest must not carry the namespace:\n%s", string(f.Calls()[removeProbes].Stdin))
	}
	// The namespace goes by its own `delete namespace`, not by a document piped
	// in, and only after the occupancy check and the permission probe passed.
	last := f.Last()
	if want := []string{"kubectl", "delete", "namespace", "solace-connectors", "--ignore-not-found", "--timeout=300s"}; !reflect.DeepEqual(last.Argv, want) || string(last.Stdin) != "" {
		t.Errorf("the namespace step = %v with stdin %q, want %v with none", last.Argv, string(last.Stdin), want)
	}
}

// TestDeployManifestOmitsTheNamespace: a deploy creates the namespace on its own,
// only when it is absent, so the manifest it applies carries no Namespace document
// whether or not the namespace exists -- and `generate kubernetes`, which is applied
// by hand, still does: the module's Namespace, first, owned like every other
// document and carrying the tool's version (main's version) as an annotation.
// The Namespace deploy creates carries the same ownership labels (TestDeployNamespaceFlow).
func TestDeployManifestOmitsTheNamespace(t *testing.T) {
	env := kubeFixture(t, kubeEnv)
	f := newFake()
	if code, stderr := runKube(t, testApp(f), env, "deploy"); code != 0 {
		t.Fatalf("deploy exit=%d\n%s", code, stderr)
	}
	if strings.Contains(string(f.Calls()[kubeProbes+1].Stdin), "kind: Namespace") {
		t.Errorf("the deploy manifest must carry no Namespace:\n%s", string(f.Calls()[kubeProbes+1].Stdin))
	}
	var code int
	out := capturetest.Stdout(t, func() { code = run([]string{"generate", "--platform", "kubernetes", "-e", env}) })
	nsDoc := "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: \"solace-connectors\"\n  labels:\n" +
		"    \"app.kubernetes.io/managed-by\": \"solmq-conn-util\"\n" +
		"    \"services.solace.com/product\": \"solmq-conn-util\"\n" +
		"    \"services.solace.com/solution\": \"accelerator\"\n" +
		"    \"services.solace.com/developed-by\": \"apac-psg\"\n" +
		"    \"deploy.solace.com/instance\": \"solmq-connector\"\n" +
		"  annotations:\n" +
		"    \"deploy.solace.com/lib\": \"go-deploy-devel\"\n" +
		"    \"deploy.solace.com/version\": \"" + version + "\"\n---\n"
	if code != 0 || !strings.HasPrefix(out, nsDoc) {
		t.Errorf("generate kubernetes keeps the module's Namespace first, exit %d; want it to open with\n%s\ngot:\n%s", code, nsDoc, out)
	}
}

// TestDeployNamespaceFlow is every branch of the namespace step, which runs after the
// probes and before the apply: nothing for a namespace that exists (no cluster
// permission asked), and otherwise the create probe, then the Namespace applied on
// its own before the manifest.
func TestDeployNamespaceFlow(t *testing.T) {
	notFoundErr := errors.New("exit status 1")
	nsDoc := "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: \"solace-connectors\"\n  labels:\n" +
		"    \"app.kubernetes.io/managed-by\": \"solmq-conn-util\"\n" +
		"    \"services.solace.com/product\": \"solmq-conn-util\"\n" +
		"    \"services.solace.com/solution\": \"accelerator\"\n" +
		"    \"services.solace.com/developed-by\": \"apac-psg\"\n" +
		"    \"deploy.solace.com/instance\": \"solmq-connector\"\n" +
		"  annotations:\n" +
		"    \"deploy.solace.com/lib\": \"go-deploy-devel\"\n" +
		"    \"deploy.solace.com/version\": \"" + version + "\"\n"
	exists := queuedResp{"namespace/solace-connectors\n", nil}
	absent := queuedResp{"", nil}
	unreadable := queuedResp{`Error from server (Forbidden): namespaces "solace-connectors" is forbidden`, notFoundErr}
	allowed := queuedResp{"yes\n", nil}
	refused := queuedResp{"no\n", notFoundErr}
	unanswered := queuedResp{"error: You must be logged in to the server (Unauthorized)\n", notFoundErr}
	for _, c := range []struct {
		name        string
		read, probe queuedResp // the namespace read, and the create probe when it is asked
		applyNS     queuedResp // the Namespace's own apply, when it is made
		wantCode    int
		wantProbe   bool   // `create namespaces` asked
		wantNSApply bool   // the Namespace applied on its own
		wantManif   bool   // the manifest applied
		wantStderr  string // contained in stderr
	}{
		{name: "exists asks nothing more", read: exists, wantManif: true},
		{name: "absent and allowed creates it first", read: absent, probe: allowed, wantProbe: true, wantNSApply: true, wantManif: true},
		{name: "absent and refused is MissingNamespace", read: absent, probe: refused, wantCode: 1, wantProbe: true,
			wantStderr: `namespace "solace-connectors" does not exist, and this identity may not create it`},
		{name: "absent and unanswered is its own error", read: absent, probe: unanswered, wantCode: 1, wantProbe: true,
			wantStderr: "cannot check permission to create namespaces"},
		{name: "unknown and allowed creates it", read: unreadable, probe: allowed, wantProbe: true, wantNSApply: true, wantManif: true},
		{name: "unknown and refused warns and carries on", read: unreadable, probe: refused, wantProbe: true, wantManif: true,
			wantStderr: "[warn] namespace solace-connectors could not be read (that needs get namespaces) and this identity may not create namespaces"},
		{name: "unknown and unanswered is an error", read: unreadable, probe: unanswered, wantCode: 1, wantProbe: true,
			wantStderr: "cannot check permission to create namespaces"},
		{name: "a failed Namespace apply stops the deploy", read: absent, probe: allowed, applyNS: queuedResp{"denied", notFoundErr},
			wantCode: 1, wantProbe: true, wantNSApply: true, wantStderr: "[fail] create namespace solace-connectors for kubernetes:"},
	} {
		t.Run(c.name, func(t *testing.T) {
			resp := append(yesProbes(kubeProbes), c.read)
			if c.wantProbe {
				resp = append(resp, c.probe)
			}
			if c.wantNSApply {
				resp = append(resp, c.applyNS)
			}
			q := queueFake(resp)
			code, stderr := runKube(t, testApp(q), kubeFixture(t, kubeEnv), "deploy")
			if code != c.wantCode {
				t.Fatalf("exit = %d, want %d\n%s", code, c.wantCode, stderr)
			}
			if c.wantStderr != "" && !strings.Contains(stderr, c.wantStderr) {
				t.Errorf("stderr lacks %q:\n%s", c.wantStderr, stderr)
			}
			var probed, nsApplied, applied int
			for _, call := range q.Calls() {
				switch {
				case reflect.DeepEqual(call.Argv, []string{"kubectl", "auth", "can-i", "create", "namespaces", "--all-namespaces"}):
					probed++
				case string(call.Stdin) == nsDoc:
					nsApplied++
				case reflect.DeepEqual(call.Argv, []string{"kubectl", "apply", "-f", "-"}):
					applied++
				}
			}
			if (probed == 1) != c.wantProbe || probed > 1 {
				t.Errorf("the create-namespaces probe was asked %d times, want %v", probed, c.wantProbe)
			}
			if (nsApplied == 1) != c.wantNSApply || nsApplied > 1 {
				t.Errorf("the Namespace was applied on its own %d times, want %v: %+v", nsApplied, c.wantNSApply, q.Calls())
			}
			if (applied == 1) != c.wantManif || applied > 1 {
				t.Errorf("the manifest was applied %d times, want %v", applied, c.wantManif)
			}
			if c.wantNSApply && c.wantManif {
				// The Namespace is its own apply, before the manifest's.
				ns := slices.IndexFunc(q.Calls(), func(fc runnertest.Call) bool { return string(fc.Stdin) == nsDoc })
				man := slices.IndexFunc(q.Calls(), func(fc runnertest.Call) bool { return strings.Contains(string(fc.Stdin), "kind: Deployment") })
				if ns < 0 || man < 0 || ns > man {
					t.Errorf("the Namespace apply (call %d) must come before the manifest (call %d)", ns, man)
				}
			}
		})
	}
}

// TestDeployWaitsForTheRollout: after a successful apply the deploy waits for the
// Deployment (kube.RolloutStatus, 300s), keeping the one ok: line at the end. A
// refused wait warns and succeeds, since the change is applied; a wait that times
// out or sees the rollout fail is the deploy's failure, exit 1.
func TestDeployWaitsForTheRollout(t *testing.T) {
	forbidden := `Error from server (Forbidden): deployments.apps "solmq-connector" is forbidden: User "u" cannot get resource "deployments/scale"`
	for _, c := range []struct {
		name       string
		wait       queuedResp
		wantCode   int
		wantStderr []string
		notStderr  string
	}{
		{"rolled out", queuedResp{`deployment "solmq-connector" successfully rolled out`, nil}, 0,
			[]string{`deployment "solmq-connector" successfully rolled out`, "[ ok ] deploy kubernetes"}, "[warn] the wait"},
		{"refused", queuedResp{forbidden, errors.New("exit status 1")}, 0,
			[]string{"[warn] the wait for deployment/solmq-connector to roll out was refused", "the change was applied", "[ ok ] deploy kubernetes"}, "[fail]"},
		{"timed out", queuedResp{"error: timed out waiting for the condition", errors.New("exit status 1")}, 1,
			[]string{"[fail] deploy kubernetes:", "deployment/solmq-connector did not finish rolling out"}, "[ ok ]"},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := queueFake(append(yesProbes(kubeProbes), queuedResp{"namespace/solace-connectors\n", nil}, queuedResp{"", nil}, c.wait))
			code, stderr := runKube(t, testApp(q), kubeFixture(t, kubeEnv), "deploy")
			if code != c.wantCode {
				t.Fatalf("exit = %d, want %d\n%s", code, c.wantCode, stderr)
			}
			for _, want := range c.wantStderr {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr lacks %q:\n%s", want, stderr)
				}
			}
			if strings.Contains(stderr, c.notStderr) {
				t.Errorf("stderr must not carry %q:\n%s", c.notStderr, stderr)
			}
			if len(q.Calls()) != kubeProbes+3 {
				t.Errorf("want probes, namespace read, apply and one wait, got %d calls: %+v", len(q.Calls()), q.Calls())
			}
		})
	}
	// A failed apply is not waited on.
	q := queueFake(append(yesProbes(kubeProbes), queuedResp{"namespace/solace-connectors\n", nil}, queuedResp{"denied", errors.New("exit status 1")}))
	if code, _ := runKube(t, testApp(q), kubeFixture(t, kubeEnv), "deploy"); code != 1 || len(q.Calls()) != kubeProbes+2 {
		t.Errorf("a failed apply must not wait: exit %d, calls %+v", code, q.Calls())
	}
}

// TestKubernetesProbeSets: every probe of a command is asked before its first write.
// A deploy asks create of each kind the manifest writes, once: the credentials
// Secret only when the tool builds it, the Service only when service.ports lists a
// port, and the libs claim and its cluster-scoped volume (asked cluster-wide) only
// for libs.pvc.create. A remove asks delete of exactly the kinds it deletes, which
// it derives from the keys the env file states (gen.KubernetesRemoveSet) -- the
// workflows' credentials are not among them -- so an identity whose Role covers
// only what was deployed passes. The Namespace is never among them.
func TestKubernetesProbeSets(t *testing.T) {
	const withLibs = `
kubernetes:
  cli: kubectl
  name: solmq-connector
  namespace: solace-connectors
  service:
    ports:
      - port: 8090
  libs:
    pvc:
      create:
        nfs:
          server: nfs1
          path: /libs
`
	const theirCreds = `
kubernetes:
  cli: kubectl
  name: solmq-connector
  namespace: solace-connectors
  secrets:
    credentials:
      existing: their-creds
`
	in := func(verb string, resources ...string) []string {
		var out []string
		for _, r := range resources {
			if r == "persistentvolumes" {
				out = append(out, verb+" "+r+" --all-namespaces")
				continue
			}
			out = append(out, verb+" "+r+" -n solace-connectors")
		}
		return out
	}
	for _, c := range []struct {
		name, env    string
		deploy, drop []string
	}{
		{"credentials secret, no service, no libs", kubeEnv,
			in("create", "deployments", "secrets"),
			in("delete", "deployments", "secrets")},
		{"a service and the libs claim with its volume", withLibs,
			in("create", "deployments", "services", "secrets", "persistentvolumeclaims", "persistentvolumes"),
			in("delete", "services", "deployments", "persistentvolumeclaims", "secrets", "persistentvolumes")},
		// The credentials Secret is the operator's, so the config Secret is the one
		// Secret a deploy writes and a teardown deletes.
		{"only the config Secret", theirCreds, in("create", "deployments", "secrets"),
			in("delete", "deployments", "secrets")},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake()
			runKube(t, testApp(f), kubeFixture(t, c.env), "deploy")
			if got := canIAsked(f.Calls()); !reflect.DeepEqual(got, c.deploy) {
				t.Errorf("deploy asked %v, want %v", got, c.deploy)
			}
			f = newFake()
			a := testApp(nil)
			withPrompter(&a, true, "n\ny\n")
			runKube(t, a.withRunner(f), kubeFixture(t, c.env), "remove", noPromptFlagName)
			// --no-prompt alone keeps the namespace before anything about it is
			// asked, so the questions are the teardown's alone.
			if got := canIAsked(f.Calls()); !reflect.DeepEqual(got, c.drop) {
				t.Errorf("remove asked %v, want %v", got, c.drop)
			}
			// With both flags the gate adds its one question, the delete of the namespace
			// itself, asked in that namespace and not cluster-wide.
			q := queueFake(append(append(yesProbes(len(c.drop)), queuedResp{"", nil}), gateResp()...))
			runKube(t, testApp(q), kubeFixture(t, c.env), "remove", noPromptFlagName, deleteNamespaceFlagName)
			want := append(append([]string(nil), c.drop...), "delete namespaces/solace-connectors -n solace-connectors")
			if got := canIAsked(q.Calls()); !reflect.DeepEqual(got, want) {
				t.Errorf("remove with both flags asked %v, want %v", got, want)
			}
		})
	}
}

// Every probe runs before the first write, and the first refusal stops the command:
// nothing is applied, and the later probes are not asked.
func TestKubernetesRefusedProbeStopsBeforeAnyWrite(t *testing.T) {
	resp := append(yesProbes(1), queuedResp{"no\n", errors.New("exit status 1")})
	q := queueFake(resp)
	code, stderr := runKube(t, testApp(q), kubeFixture(t, kubeEnv), "deploy")
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, stderr)
	}
	if want := `not allowed to create secrets in namespace "solace-connectors"`; !strings.Contains(stderr, want) {
		t.Errorf("stderr lacks %q:\n%s", want, stderr)
	}
	if len(q.Calls()) != 2 {
		t.Errorf("want the first two probes only, got %+v", q.Calls())
	}
}

// TestRemoveNamespaceOccupiedLeavesItAlone is the case that motivated the flag:
// another connector, or anything else, living in the same namespace.
func TestRemoveNamespaceOccupiedLeavesItAlone(t *testing.T) {
	q := queueFake(removeResp(nsReads(
		nsEntry("Deployment", "billing-api"),
		nsEntry("StatefulSet", "postgres"),
		nsEntry("PersistentVolumeClaim", "billing-data"),
	)...))
	a := testApp(nil)
	withPrompter(&a, true, "y\n")
	env := kubeFixture(t, kubeEnv)

	code, stderr := runKube(t, a.withRunner(q), env, "remove")
	if code != 0 {
		t.Fatalf("exit=%d, want 0 -- the teardown succeeded", code)
	}
	// probes, delete, the two reads of the occupancy listing -- and nothing after it.
	if len(q.Calls()) != removeProbes+1+2 {
		t.Fatalf("the namespace must not be deleted, got %d calls: %+v", len(q.Calls()), q.Calls())
	}
	for _, want := range []string{"deployment/billing-api", "statefulset/postgres", "persistentvolumeclaim/billing-data", "[warn] namespace solace-connectors was left in place: it still holds"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr should carry %q, got:\n%s", want, stderr)
		}
	}
}

// TestRemoveNamespaceEmptyPromptsSeparately covers the second and third question. Saying
// yes to tearing down a deployment is not saying yes to removing the namespace
// around it, so it is asked on its own -- after the permission probe, which is
// never wasted on a question that would be refused -- and a yes is followed by the
// namespace's name typed back: a name typed wrong keeps the namespace.
func TestRemoveNamespaceEmptyPromptsSeparately(t *testing.T) {
	for _, c := range []struct {
		answer, typed string
		deleted       bool
	}{
		{"y", kubeNS, true},
		{"y", "another-namespace", false},
		{"n", "", false},
		{"", "", false},
	} {
		t.Run("answer="+c.answer+" typed="+c.typed, func(t *testing.T) {
			q := queueFake(removeResp(gateResp()...))
			// Three reads: yes to the teardown, the case's answer to the namespace, and
			// the name typed after a yes. That separation is the point of the feature.
			a := testApp(nil)
			withPrompter(&a, true, "y\n"+c.answer+"\n"+c.typed+"\n")
			env := kubeFixture(t, kubeEnv)

			code, stderr := runKube(t, a.withRunner(q), env, "remove")
			if code != 0 {
				t.Fatalf("exit=%d, want 0\n%s", code, stderr)
			}
			// The delete permission is asked before the question, so it is always
			// there; the delete itself only after a yes and the right name.
			want := removeCalls - 1
			if c.deleted {
				want = removeCalls
			}
			if len(q.Calls()) != want {
				t.Fatalf("want %d calls, got %d: %+v", want, len(q.Calls()), q.Calls())
			}
			if c.deleted {
				if got, want := q.Calls()[removeCalls-1].Argv, []string{"kubectl", "delete", "namespace", "solace-connectors", "--ignore-not-found", "--timeout=300s"}; !reflect.DeepEqual(got, want) {
					t.Errorf("the namespace delete = %v, want %v", got, want)
				}
				return
			}
			if c.typed != "" && !strings.Contains(stderr, "namespace solace-connectors was left in place: the name typed is not solace-connectors") {
				t.Errorf("a wrong name should keep the namespace and say so:\n%s", stderr)
			}
		})
	}
}

// TestRemoveSharesOneReaderAcrossBothQuestions pins the one-prompter-per-run
// rule: the teardown, the namespace and the typed-name questions read from the same
// buffered reader, so one write answering all three ("y\ny\n<name>\n") is not half lost
// to the first question's read-ahead.
func TestRemoveSharesOneReaderAcrossBothQuestions(t *testing.T) {
	q := queueFake(removeResp(gateResp()...))
	a := testApp(nil)
	out := withPrompter(&a, true, "y\ny\n"+kubeNS+"\n")
	env := kubeFixture(t, kubeEnv)

	if code, stderr := runKube(t, a.withRunner(q), env, "remove"); code != 0 {
		t.Fatalf("exit=%d, want 0\n%s", code, stderr)
	}
	if n := strings.Count(out.String(), "[y/N]"); n != 2 {
		t.Errorf("want 2 yes/no questions asked, got %d: %q", n, out.String())
	}
	if !strings.Contains(out.String(), "type the namespace name (solace-connectors) to confirm its removal: ") {
		t.Errorf("the typed name is asked after the yes, got %q", out.String())
	}
	if len(q.Calls()) != removeCalls {
		t.Fatalf("every answer must be read, want %d calls (probes, delete, the gate's four), got %d: %+v", removeCalls, len(q.Calls()), q.Calls())
	}
}

// TestRemoveNoPromptNeverRemovesAnOccupiedNamespace is the invariant, and the
// case that must never regress: no flag removes a namespace that still holds
// someone else's work.
//
// --no-prompt with --delete-namespace approves every question a teardown asks. It
// does not approve a cascade -- the occupancy check runs first and an occupant of any
// kind ends it, whatever the flags say.
func TestRemoveNoPromptNeverRemovesAnOccupiedNamespace(t *testing.T) {
	q := queueFake(removeResp(nsReads(nsEntry("Deployment", "billing-api"))...))
	a := testApp(nil)
	out := withPrompter(&a, true, "n\nn\n")
	env := kubeFixture(t, kubeEnv)

	code, stderr := runKube(t, a.withRunner(q), env, "remove", noPromptFlagName, deleteNamespaceFlagName)
	if code != 0 {
		t.Fatalf("exit=%d, want 0 -- the teardown succeeded", code)
	}
	if out.Len() != 0 {
		t.Errorf("--no-prompt must not prompt at all, got %q", out.String())
	}
	// probes, delete, the two reads -- and nothing after them, whatever the flags say.
	if len(q.Calls()) != removeProbes+1+2 {
		t.Fatalf("an occupied namespace must never be deleted, got %d calls: %+v", len(q.Calls()), q.Calls())
	}
	for _, want := range []string{"deployment/billing-api", "[warn] namespace solace-connectors was left in place: it still holds"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr should carry %q, got:\n%s", want, stderr)
		}
	}
}

// TestRemovePlainRunChecksTheNamespace is the regression this change exists for:
// a plain `remove` used to skip the namespace step entirely, so nothing was
// checked and nothing was offered. It is part of what remove does now, not
// something to opt into.
func TestRemovePlainRunChecksTheNamespace(t *testing.T) {
	q := queueFake(removeResp(gateResp()...))
	a := testApp(nil)
	out := withPrompter(&a, true, "y\ny\n"+kubeNS+"\n")
	env := kubeFixture(t, kubeEnv)

	if code, stderr := runKube(t, a.withRunner(q), env, "remove"); code != 0 {
		t.Fatalf("exit=%d, want 0\n%s", code, stderr)
	}
	// Two yes/no questions with no flags at all: the teardown, then the namespace.
	asked := out.String()
	if n := strings.Count(asked, "[y/N]"); n != 2 {
		t.Fatalf("want 2 prompts (teardown, namespace), got %d: %q", n, asked)
	}
	if !strings.Contains(asked, "remove the namespace too?") {
		t.Errorf("the second question should be about the namespace, got %q", asked)
	}
	if len(q.Calls()) != removeCalls {
		t.Fatalf("want %d calls (probes, delete, the gate's four), got %d: %+v", removeCalls, len(q.Calls()), q.Calls())
	}
	first := removeProbes + 1
	if want := []string{"kubectl", "api-resources", "--verbs=list", "--namespaced", "-o", "name"}; !reflect.DeepEqual(q.Calls()[first].Argv, want) {
		t.Errorf("call %d should be the list of kinds, got %v, want %v", first, q.Calls()[first].Argv, want)
	}
	if got := q.Calls()[first+1].Argv; len(got) < 5 || got[1] != "get" || got[2] != "pods,secrets,configmaps" || got[3] != "-n" || got[4] != kubeNS {
		t.Errorf("call %d should be the occupancy listing in %s, got %v", first+1, kubeNS, got)
	}
	if want := []string{"kubectl", "auth", "can-i", "delete", "namespaces/solace-connectors", "-n", "solace-connectors"}; !reflect.DeepEqual(q.Calls()[first+2].Argv, want) {
		t.Errorf("call %d should be the delete probe of the one namespace, got %v, want %v", first+2, q.Calls()[first+2].Argv, want)
	}
}

// TestRemoveNamespaceRefusesClusterNamespaces pins the guard that no occupancy
// result can override. Deleting one of these breaks the cluster rather than an
// application, and a wrong namespace in env.yaml is the likeliest way to get here.
func TestRemoveNamespaceRefusesClusterNamespaces(t *testing.T) {
	for _, ns := range []string{"default", "kube-system", "kube-public", "kube-node-lease"} {
		t.Run(ns, func(t *testing.T) {
			env := strings.Replace(kubeEnv, "namespace: solace-connectors", "namespace: "+ns, 1)

			q := queueFake(removeResp())
			code, stderr := runKube(t, testApp(q), kubeFixture(t, env), "remove", noPromptFlagName)
			if code != 0 {
				t.Fatalf("exit=%d, want 0", code)
			}
			// Refused before the occupancy listing: the probes and the delete only.
			if len(q.Calls()) != removeProbes+1 {
				t.Fatalf("%s must be refused without even being listed, got %d calls: %+v", ns, len(q.Calls()), q.Calls())
			}
			if !strings.Contains(stderr, "never removed") {
				t.Errorf("the refusal should say so, got:\n%s", stderr)
			}
		})
	}
}

// TestRemoveNamespaceProbeFailureLeavesItAlone: a namespace is not worth
// deleting on a guess. A read that fails -- the kind list or the objects, even when
// kubectl printed some of them -- keeps it.
func TestRemoveNamespaceProbeFailureLeavesItAlone(t *testing.T) {
	for _, c := range []struct {
		name  string
		reads []queuedResp
		calls int
	}{
		{"the kind list fails", []queuedResp{{"boom", fmt.Errorf("forbidden")}}, 1},
		{"the listing fails", []queuedResp{nsReads()[0], {"boom", fmt.Errorf("forbidden")}}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := queueFake(removeResp(c.reads...))
			code, stderr := runKube(t, testApp(q), kubeFixture(t, kubeEnv), "remove", noPromptFlagName, deleteNamespaceFlagName)
			if code != 0 {
				t.Fatalf("exit=%d, want 0 -- the teardown itself succeeded", code)
			}
			if len(q.Calls()) != removeProbes+1+c.calls {
				t.Fatalf("the namespace must not be deleted after a failed listing, got %d calls: %+v", len(q.Calls()), q.Calls())
			}
			if !strings.Contains(stderr, "namespace solace-connectors was left in place: could not check what is in it") {
				t.Errorf("stderr should say the namespace was left alone, got:\n%s", stderr)
			}
		})
	}
}

// TestRemoveFailedTeardownSkipsTheNamespace: whatever did not come down is still
// in there, so the namespace is not even considered.
func TestRemoveFailedTeardownSkipsTheNamespace(t *testing.T) {
	q := queueFake(append(yesProbes(removeProbes), queuedResp{"boom", fmt.Errorf("denied")}))
	code, _ := runKube(t, testApp(q), kubeFixture(t, kubeEnv), "remove", noPromptFlagName, deleteNamespaceFlagName)
	if code != 1 {
		t.Fatalf("exit=%d, want 1", code)
	}
	if len(q.Calls()) != removeProbes+1 {
		t.Fatalf("a failed teardown must not list or delete the namespace, got %d calls: %+v", len(q.Calls()), q.Calls())
	}
}

// TestRemoveKubernetesSeamRejectsUnsafeCommand: the namespace gate takes the client the
// command built, so a program the module refuses (kube.New) fails the remove as a usage
// error before anything reaches the runner -- there is no second path around it.
func TestRemoveKubernetesSeamRejectsUnsafeCommand(t *testing.T) {
	f := newFake()
	code, stderr := runKube(t, testApp(f), kubeFixture(t, kubeEnvUnsafeCommand), "remove", noPromptFlagName)
	if code != 2 {
		t.Fatalf("exit=%d, want 2\n%s", code, stderr)
	}
	if len(f.Calls()) != 0 {
		t.Errorf("nothing may run, got %d calls", len(f.Calls()))
	}
}

// gateKube is the section the direct calls to removeNamespace use.
func gateKube(ns string) *spec.Kubernetes {
	k := &spec.Kubernetes{}
	k.Name = "solmq-connector"
	k.Namespace = ns
	return k
}

// gateClient is the kubectl client a direct call to removeNamespace takes, over r and
// writing nowhere (the gate's reads are quiet and its delete has a capture of its own).
func gateClient(t *testing.T, r gdurunner.Runner) *kube.Client {
	t.Helper()
	kc, err := newKube(r, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	return kc
}

// gateBoth is the options of a remove run with --no-prompt --delete-namespace: the gate
// answers every question itself.
var gateBoth = actionOpts{action: "remove", noPrompt: true, deleteNamespace: true}

// gateOwned is what a remove of gateKube with a credential stated deletes, and
// so what the gate counts as the release's own.
var gateOwned = []kube.Object{
	{Kind: "Deployment", Name: "solmq-connector"}, {Kind: "Secret", Name: "solmq-connector-credentials"}, {Kind: "Secret", Name: "solmq-connector-config"},
}

// TestRemoveNamespaceDiscountsWhatTheReleaseOwnsByKind is the live half of the
// occupancy check, now nsgate's: the objects the remove deleted are passed with
// their kinds, so the Deployment and what it owns do not count, but another kind
// of object that merely shares a name does. An object the env file does not name
// was not deleted, so it is an occupant even under a derived name: here the
// credentials Secret, once it is not in the set.
func TestRemoveNamespaceDiscountsWhatTheReleaseOwnsByKind(t *testing.T) {
	items := []string{
		nsEntry("Deployment", "solmq-connector"),
		nsEntry("Secret", "solmq-connector-config"),
		nsEntry("Secret", "solmq-connector-credentials"),
		nsOwned("ReplicaSet", "solmq-connector-7d4", "Deployment", "solmq-connector"),
		nsOwned("Pod", "solmq-connector-7d4-abc", "ReplicaSet", "solmq-connector-7d4"),
		// Not ours, though the name is: a ConfigMap is not our Deployment.
		nsEntry("ConfigMap", "solmq-connector"),
	}
	q := queueFake(nsReads(items...))
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = removeNamespace(gateClient(t, q), gateBoth, gateKube("prod"), gateOwned)
	})
	if code != 0 || len(q.Calls()) != 2 {
		t.Fatalf("exit=%d, calls %+v, want 0 and the two reads only", code, q.Calls())
	}
	if !strings.Contains(stderr, "still holds 1 resource(s)") || !strings.Contains(stderr, "configmap/solmq-connector") ||
		strings.Contains(stderr, "pod/") || strings.Contains(stderr, "deployment/") {
		t.Errorf("only the foreign ConfigMap is an occupant, got:\n%s", stderr)
	}

	q = queueFake(nsReads(items...))
	stderr = capturetest.Stderr(t, func() {
		removeNamespace(gateClient(t, q), gateBoth, gateKube("prod"), gateOwned[:1])
	})
	if !strings.Contains(stderr, "still holds 3 resource(s)") || !strings.Contains(stderr, "secret/solmq-connector-credentials") ||
		!strings.Contains(stderr, "secret/solmq-connector-config") {
		t.Errorf("an object the remove did not delete is an occupant, got:\n%s", stderr)
	}
}

// TestOwnedObjectsCoverEverythingThisReleaseCreates is the safety net behind the
// occupancy check. The check runs after the teardown, so these objects are
// normally gone -- but one that has not finished terminating and carries no
// deletionTimestamp yet must not be mistaken for someone else's workload and
// keep the namespace alive forever. The list remove discounts is the one it
// deletes (gen.KubernetesRemoveSet), so a file stating every key that makes an
// object carries them all, with their kinds, under the names deploy gives them.
func TestOwnedObjectsCoverEverythingThisReleaseCreates(t *testing.T) {
	const everything = `
image:
  name: img
  tag: "1"
  user: svc
  passEnv: REG_PW
tls:
  stores:
    ts:
      existing:
        pkcs12: ./t.p12
connections:
  sol:
    solace:
      host: tcp://b:55555
      client-password-env: SOL_PW
kubernetes:
  name: solmq-connector
  namespace: prod
  service:
    ports:
    - port: 8090
  libs:
    pvc:
      create:
        nfs:
          server: nfs1
          path: /libs
`
	ownedBy := func(env string) map[kube.Object]bool {
		t.Helper()
		e, err := spec.ParseEnv([]byte(env))
		if err != nil {
			t.Fatalf("ParseEnv: %v", err)
		}
		set, err := gen.KubernetesRemoveSet(e)
		if err != nil {
			t.Fatalf("KubernetesRemoveSet: %v", err)
		}
		owned := map[kube.Object]bool{}
		for _, o := range set.Objects {
			owned[o] = true
		}
		return owned
	}
	owned := ownedBy(everything)
	for _, want := range []kube.Object{
		{Kind: "Deployment", Name: "solmq-connector"}, {Kind: "Service", Name: "solmq-connector"},
		{Kind: "Secret", Name: "solmq-connector-config"}, {Kind: "Secret", Name: "solmq-connector-credentials"},
		{Kind: "Secret", Name: "solmq-connector-stores"}, {Kind: "Secret", Name: "solmq-connector-image-pull"},
		{Kind: "PersistentVolumeClaim", Name: "solmq-connector-libs"},
	} {
		if !owned[want] {
			t.Errorf("the remove set should carry %v, got %v", want, owned)
		}
	}

	// Referenced-but-not-created objects are NOT ours: the operator manages
	// them, the teardown does not delete them, and their presence is a real
	// reason to keep the namespace. That holds for an operator Secret that
	// carries a derived name too.
	for _, c := range []struct{ creds, pull string }{
		{"their-creds", "their-pull"},
		{"solmq-connector-credentials", "solmq-connector-image-pull"},
	} {
		env := strings.Replace(everything, "  libs:\n    pvc:\n      create:\n        nfs:\n          server: nfs1\n          path: /libs\n",
			"  libs:\n    pvc:\n      existing: their-pvc\n  secrets:\n    credentials:\n      existing: "+c.creds+"\n    imagePull:\n      existing: "+c.pull+"\n", 1)
		for o := range ownedBy(env) {
			for _, no := range []string{c.creds, c.pull, "their-pvc"} {
				if o.Name == no {
					t.Errorf("%q is the operator's, so it is not ours to delete or discount", no)
				}
			}
		}
	}
}

// TestRemoveNamespaceWithoutANamespaceSaysSo covers the guard for a kubernetes
// section carrying no namespace: there is nothing to remove, and that is worth
// saying rather than deleting something named "".
func TestRemoveNamespaceWithoutANamespaceSaysSo(t *testing.T) {
	f := newFake()

	var code int
	stderr := capturetest.Stderr(t, func() {
		code = removeNamespace(gateClient(t, f), actionOpts{action: "remove"}, gateKube(""), gateOwned)
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if !strings.Contains(stderr, "no namespace") {
		t.Errorf("stderr should say there is no namespace, got:\n%s", stderr)
	}
	if len(f.Calls()) != 0 {
		t.Errorf("nothing may run, got %d calls", len(f.Calls()))
	}
}

// TestRemoveNamespaceUnreadableProbeLeavesItAlone: output that cannot be read, or a
// listing with nothing in it to read, must not read as "empty" and authorise the delete
// -- nsgate.Read errors on each, and the namespace is kept with a warning naming why.
func TestRemoveNamespaceUnreadableProbeLeavesItAlone(t *testing.T) {
	kinds := nsReads()[0]
	for _, c := range []struct {
		name  string
		reads []queuedResp
		want  string
	}{
		{"no kind listed", []queuedResp{{"  \n", nil}}, "names no resource"},
		{"not a listing", []queuedResp{kinds, {"not json at all", nil}}, "is not the namespace listing"},
		{"cut short", []queuedResp{kinds, {"\"List\"\n", nil}}, "is not the namespace listing"},
		{"empty", []queuedResp{kinds, {"  ", nil}}, "is not the namespace listing"},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := queueFake(c.reads)
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = removeNamespace(gateClient(t, q), gateBoth, gateKube("prod"), gateOwned)
			})
			if code != 0 {
				t.Fatalf("exit=%d, want 0", code)
			}
			if len(q.Calls()) != len(c.reads) {
				t.Fatalf("the namespace must not be deleted, got %d calls: %+v", len(q.Calls()), q.Calls())
			}
			if !strings.Contains(stderr, "left in place") || !strings.Contains(stderr, c.want) {
				t.Errorf("stderr should say the namespace was left alone and why (%q), got:\n%s", c.want, stderr)
			}
		})
	}
}

// TestRemoveNamespaceNonTTYKeepsItNamingTheFlag: the namespace question has no
// terminal to ask on, which used to fail the remove. The gate never fails the
// remove: the namespace is kept with a warning that names the flags that answer
// without a terminal, before anything is read or probed, and the exit code stays 0.
func TestRemoveNamespaceNonTTYKeepsItNamingTheFlag(t *testing.T) {
	q := queueFake(gateResp())
	a := testApp(nil)
	withPrompter(&a, false, "y\n")

	var code int
	stderr := capturetest.Stderr(t, func() {
		code = removeNamespace(gateClient(t, q), actionOpts{action: "remove", prompter: a.prompter}, gateKube("prod"), gateOwned)
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0 -- the teardown succeeded", code)
	}
	if want := "[warn] namespace prod was left in place: there is no terminal to ask at; pass --no-prompt --delete-namespace to delete it"; !strings.Contains(stderr, want) {
		t.Errorf("the warning must name both flags (%q), got:\n%s", want, stderr)
	}
	if len(q.Calls()) != 0 {
		t.Errorf("a kept namespace spares the reads and the probe, got %d calls: %+v", len(q.Calls()), q.Calls())
	}
}

// TestRemoveNamespaceAsksThePermissionBeforeTheQuestion: the delete probe runs after
// the occupancy check and before the prompt, so nobody is asked a question that would
// be refused. A refusal, and a probe that could not be answered, keep the namespace
// with a warning and exit 0, without asking.
func TestRemoveNamespaceAsksThePermissionBeforeTheQuestion(t *testing.T) {
	for _, c := range []struct {
		name  string
		probe queuedResp
		want  string
	}{
		{"refused", queuedResp{"no\n", errors.New("exit status 1")}, `not allowed to delete namespaces/prod in namespace "prod" (auth can-i answered "no")`},
		{"unanswered", queuedResp{"error: no context\n", errors.New("exit status 1")}, "cannot check permission to delete namespaces/prod"},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := queueFake(append(nsReads(), c.probe))
			a := testApp(nil)
			out := withPrompter(&a, true, "y\n")
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = removeNamespace(gateClient(t, q), actionOpts{action: "remove", prompter: a.prompter}, gateKube("prod"), gateOwned)
			})
			if code != 0 {
				t.Fatalf("exit=%d, want 0", code)
			}
			if out.Len() != 0 {
				t.Errorf("nobody is asked a question that would be refused, got %q", out.String())
			}
			if len(q.Calls()) != 3 {
				t.Fatalf("want the two reads and the probe only, got %+v", q.Calls())
			}
			if want := []string{"kubectl", "auth", "can-i", "delete", "namespaces/prod", "-n", "prod"}; !reflect.DeepEqual(q.Calls()[2].Argv, want) {
				t.Errorf("probe argv = %v, want %v", q.Calls()[2].Argv, want)
			}
			for _, want := range []string{"[warn]", "left in place", c.want} {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr lacks %q:\n%s", want, stderr)
				}
			}
		})
	}
}

// TestRemoveNamespaceDeleteOutcome: a confirmed delete reports ok:, and one that
// fails is a warning that keeps the namespace -- the remove already succeeded, so the
// exit stays 0.
func TestRemoveNamespaceDeleteOutcome(t *testing.T) {
	q := queueFake(append(gateResp()[:3], queuedResp{"namespace \"prod\" deleted", nil}))
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = removeNamespace(gateClient(t, q), gateBoth, gateKube("prod"), gateOwned)
	})
	if code != 0 || !strings.Contains(stderr, "[ ok ] namespace prod removed") {
		t.Errorf("a deleted namespace reports ok, exit %d:\n%s", code, stderr)
	}

	q = queueFake(append(gateResp()[:3], queuedResp{"Error from server (Forbidden): namespaces \"prod\" is forbidden", errors.New("exit status 1")}))
	stderr = capturetest.Stderr(t, func() {
		code = removeNamespace(gateClient(t, q), gateBoth, gateKube("prod"), gateOwned)
	})
	if code != 0 {
		t.Fatalf("a failed namespace delete must not fail the remove: exit %d\n%s", code, stderr)
	}
	for _, want := range []string{"[warn] namespace prod was left in place, since deleting it failed", "is forbidden"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	if strings.Contains(stderr, "[ ok ] namespace") || strings.Contains(stderr, "[fail]") {
		t.Errorf("a kept namespace is neither ok nor an error:\n%s", stderr)
	}
}

// TestRemoveNamespaceProbeArgvIsReadOnlyAndNamesOnly pins the shape of the occupancy
// query: two quiet reads -- the kinds that can be listed, then every object of those
// kinds in the namespace being considered -- asked for through a template that prints
// metadata alone, never as JSON, so no Secret or ConfigMap value leaves kubectl.
func TestRemoveNamespaceProbeArgvIsReadOnlyAndNamesOnly(t *testing.T) {
	q := queueFake(nsReads(nsEntry("Deployment", "other")))

	capturetest.Stderr(t, func() {
		removeNamespace(gateClient(t, q), gateBoth, gateKube("prod"), gateOwned)
	})
	if len(q.Calls()) != 2 {
		t.Fatalf("want 2 reads, got %d", len(q.Calls()))
	}
	if want := []string{"kubectl", "api-resources", "--verbs=list", "--namespaced", "-o", "name"}; !reflect.DeepEqual(q.Calls()[0].Argv, want) {
		t.Errorf("kinds argv = %v, want %v", q.Calls()[0].Argv, want)
	}
	got := q.Calls()[1].Argv
	if len(got) != 8 || !reflect.DeepEqual(got[:5], []string{"kubectl", "get", "pods,secrets,configmaps", "-n", "prod"}) ||
		!strings.HasPrefix(got[7], "go-template=") || strings.Contains(strings.Join(got, " "), "json") || strings.Contains(got[7], ".data") {
		t.Errorf("listing argv = %v, want a get of the kinds in prod through a template that reads no data", got)
	}
}

// TestRemoveNamespaceGateDecisions is the gate's first step through the real flow, one row
// of nsgate.Decide each: the flags and the terminal alone settle whether the namespace is
// kept before any read, asked about, or deleted without asking.
func TestRemoveNamespaceGateDecisions(t *testing.T) {
	for _, c := range []struct {
		name                         string
		terminal, noPrompt, deleteNS bool
		input                        string
		wantCalls                    int
		wantDeleted                  bool
		wantStderr, wantAsked        string
	}{
		{name: "no terminal, no flags: kept", wantStderr: "there is no terminal to ask at"},
		{name: "no terminal, --delete-namespace alone: kept", deleteNS: true, wantStderr: "there is no terminal to ask at"},
		{name: "--no-prompt alone: kept", terminal: true, noPrompt: true, wantStderr: "--no-prompt alone never deletes a namespace"},
		{name: "both flags without a terminal: deleted", noPrompt: true, deleteNS: true, wantCalls: 4, wantDeleted: true},
		{name: "both flags at a terminal: deleted without asking", terminal: true, noPrompt: true, deleteNS: true,
			wantCalls: 4, wantDeleted: true, input: "n\nn\n"},
		{name: "a terminal and no flags: asked", terminal: true, input: "y\nprod\n", wantCalls: 4, wantDeleted: true,
			wantAsked: "remove the namespace too?"},
		{name: "--delete-namespace alone at a terminal: still asked", terminal: true, deleteNS: true, input: "y\nprod\n",
			wantCalls: 4, wantDeleted: true, wantAsked: "remove the namespace too?"},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := queueFake(gateResp())
			a := testApp(nil)
			out := withPrompter(&a, c.terminal, c.input)
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = removeNamespace(gateClient(t, q), actionOpts{action: "remove", noPrompt: c.noPrompt, deleteNamespace: c.deleteNS,
					prompter: a.prompter}, gateKube("prod"), gateOwned)
			})
			if code != 0 {
				t.Fatalf("exit=%d, want 0 -- the gate never fails the remove\n%s", code, stderr)
			}
			if len(q.Calls()) != c.wantCalls {
				t.Fatalf("calls = %d, want %d: %+v", len(q.Calls()), c.wantCalls, q.Calls())
			}
			deleted := len(q.Calls()) == 4 && reflect.DeepEqual(q.Calls()[3].Argv[:3], []string{"kubectl", "delete", "namespace"})
			if deleted != c.wantDeleted {
				t.Errorf("deleted = %v, want %v: %+v", deleted, c.wantDeleted, q.Calls())
			}
			if c.wantStderr != "" && !strings.Contains(stderr, c.wantStderr) {
				t.Errorf("stderr lacks %q:\n%s", c.wantStderr, stderr)
			}
			if c.wantAsked != "" && !strings.Contains(out.String(), c.wantAsked) {
				t.Errorf("the prompt lacks %q: %q", c.wantAsked, out.String())
			}
			if c.wantAsked == "" && out.Len() != 0 {
				t.Errorf("nothing may be asked, got %q", out.String())
			}
		})
	}
}

// readFunc is an io.Reader made of a function.
type readFunc func(p []byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

// TestRemoveNamespaceQuestionsHaveTheirOwnWayOut pins the way out each namespace question
// names when it cannot be answered: with a terminal but no input, the yes asks for
// `--no-prompt --delete-namespace` (not the teardown's `--no-prompt` alone, which never
// deletes a namespace), and so does the typed name that never comes, or a terminal that goes away
// after the yes. Whichever, the namespace stays, with a warning, and the remove exits 0.
func TestRemoveNamespaceQuestionsHaveTheirOwnWayOut(t *testing.T) {
	instead := "pass --no-prompt --delete-namespace instead"
	for _, c := range []struct {
		name, input, want string
		termLost          bool // the terminal goes away once the yes is read
	}{
		{"the yes is never answered", "", "confirming the namespace removal interactively", false},
		{"the name is never typed", "y\n", "no name was typed; " + instead, false},
		{"the terminal is lost after the yes", "y\n", "could not be asked about: " + confirm.ErrNotTerminal.Error(), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := queueFake(gateResp())
			a := testApp(nil)
			withPrompter(&a, true, c.input)
			if c.termLost {
				term := true
				a.prompter = confirm.New(confirm.Options{
					IsTerminal: func() bool { return term },
					In:         readFunc(func(p []byte) (int, error) { term = false; return strings.NewReader(c.input).Read(p) }),
					Out:        &bytes.Buffer{},
				})
			}
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = removeNamespace(gateClient(t, q), actionOpts{action: "remove", prompter: a.prompter}, gateKube("prod"), gateOwned)
			})
			if code != 0 {
				t.Fatalf("exit=%d, want 0\n%s", code, stderr)
			}
			if !strings.Contains(stderr, c.want) || !strings.Contains(stderr, instead) || !strings.Contains(stderr, "left in place") {
				t.Errorf("stderr should carry %q and %q and say the namespace was left in place, got:\n%s", c.want, instead, stderr)
			}
			if len(q.Calls()) != 3 {
				t.Errorf("want the reads and the probe only, got %d calls: %+v", len(q.Calls()), q.Calls())
			}
		})
	}
}

// ---- h) validate subcommand -------------------------------------------------------

func TestValidateOKAndErrors(t *testing.T) {
	validDir := workflowDir(t, validWF)
	if code := run([]string{"validate", "-e", filepath.Join(validDir, "env.yaml")}); code != 0 {
		t.Errorf("valid spec should validate, exit=%d", code)
	}
	invalidDir := workflowDir(t, invalidWF)
	if code := run([]string{"validate", "-e", filepath.Join(invalidDir, "env.yaml")}); code != 2 {
		t.Errorf("invalid spec should fail validate, exit=%d", code)
	}
}

// validate makes the checks a docker deploy makes on its host: each
// bind-mounted store that is missing, or a directory where its PKCS12 belongs,
// is an error, every one reported in the same run, and nothing is executed.
func TestValidateChecksDockerHost(t *testing.T) {
	f := newFake()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "certs", "ks.p12"), 0o755); err != nil {
		t.Fatal(err)
	}
	stores := "\ntls:\n  stores:\n    ts:\n      password: ts\n      existing:\n        pkcs12: ./certs/missing.p12\n" +
		"    ks:\n      password: ks\n      existing:\n        pkcs12: ./certs/ks.p12\n"
	filetest.Write(t, dir, "env.yaml", sharedEnv+stores+dockerEnv)
	filetest.Write(t, dir, "10.yaml", strings.Replace(tlsWF, "    truststore: ts\n", "    truststore: ts\n    keystore: ks\n", 1))
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"validate", "-e", filepath.Join(dir, "env.yaml")}, testApp(f))
	})
	for _, want := range []string{
		"[fail] docker host : docker mounts tls.stores.ts.existing.pkcs12 " + filepath.Join(dir, "certs", "missing.p12") + ", which does not exist",
		"[fail] docker host : docker mounts tls.stores.ks.existing.pkcs12 " + filepath.Join(dir, "certs", "ks.p12") + ", which is a directory",
		"[fail] validate: 1 ok, 1 warn, 0 skip, 2 fail",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("validate does not report %q:\n%s", want, stdout)
		}
	}
	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	if len(f.Calls()) != 0 {
		t.Errorf("validate must run nothing, got %+v", f.Calls())
	}
}

// validate warns, as deploy does, about each host mount the connector could
// not read: a 0600 docker truststore owned by another uid than its runAs, and
// a rootless podman libs.dir only its owner may enter. Warnings alone exit 0,
// and nothing is executed. Linux only, like the deploy check.
func TestValidateWarnsAboutHostMountsTheConnectorCannotRead(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the mount check runs on Linux only")
	}
	f := newFake()
	a := testApp(nil)
	podmanQuadletHome(t, &a) // podman is rootless, as an ordinary user
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "certs"), 0o755); err != nil {
		t.Fatal(err)
	}
	truststore := filepath.Join(dir, "certs", "truststore.p12")
	// A real store its password opens: validate opens every store podman
	// loads, and this test is about the mode, not the content.
	filetest.Write(t, filepath.Join(dir, "certs"), "truststore.p12", string(certfixture.TrustStorePKCS12(t, "ts", certfixture.CA(t, "Root"))))
	if err := os.Chmod(truststore, 0o600); err != nil {
		t.Fatal(err)
	}
	libs := filepath.Join(dir, "libs")
	if err := os.Mkdir(libs, 0o700); err != nil {
		t.Fatal(err)
	}
	runAs := fmt.Sprintf("%d:%d", os.Getuid()+1, os.Getgid()+1)
	filetest.Write(t, dir, "env.yaml", sharedEnv+"\ntls:\n  stores:\n    ts:\n      password: ts\n      existing:\n        pkcs12: ./certs/truststore.p12\n"+
		dockerEnv+"  runAs: \""+runAs+"\"\n"+podmanEnv()+"  libs:\n    dir: ./libs\n")
	filetest.Write(t, dir, "10.yaml", tlsWF)
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"validate", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want warnings only:\n%s", code, stdout)
	}
	for _, want := range []string{
		"[warn] docker host : docker mounts tls.stores.ts.existing.pkcs12 " + truststore + " (mode 0600) is not readable by the connector, which runs as " + runAs,
		"[warn] podman host : podman mounts libs.dir " + libs + " (mode 0700) is not readable by the connector",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("validate does not warn %q:\n%s", want, stdout)
		}
	}
	if len(f.Calls()) != 0 {
		t.Errorf("validate must run nothing, got %+v", f.Calls())
	}
}

// ---- i) examples CLI contract ------------------------------------------------------

func TestExamplesWriteSkipForceThenGenerate(t *testing.T) {
	// The shipped example's connections/workflows/tls all reference their
	// credentials via -env (never a literal), so generating it for real needs
	// every one of those host variables set. The reserved status account needs
	// nothing here: its password is generated when the override is unset.
	for _, v := range []string{
		"SOL_PASSWORD", "MQ_ARCHIVE_PASSWORD", "MQ_CORE_PASSWORD", "EDGE_SOL_PASSWORD",
		"SOLACE_TRUSTSTORE_PASSWORD", "SOLACE_KEYSTORE_PASSWORD", "MQ_TRUSTSTORE_PASSWORD", "MQ_KEYSTORE_PASSWORD",
	} {
		t.Setenv(v, "x")
	}
	dir := filepath.Join(t.TempDir(), "ex")
	if code := run([]string{"examples", dir}); code != 0 {
		t.Fatalf("first exit=%d", code)
	}
	f := filepath.Join(dir, "env.yaml")
	if err := os.WriteFile(f, []byte("touched\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"examples", dir}); code != 0 { // no -f: must skip existing
		t.Fatalf("re-run exit=%d", code)
	}
	if b, _ := os.ReadFile(f); string(b) != "touched\n" {
		t.Error("existing file should be skipped without -f")
	}
	if code := run([]string{"examples", "-f", dir}); code != 0 { // -f before dir
		t.Fatalf("force exit=%d", code)
	}
	if b, _ := os.ReadFile(f); string(b) == "touched\n" {
		t.Error("-f should overwrite the existing file")
	}
	// The shipped examples must generate cleanly through the CLI; the
	// package-level equivalent lives in
	// internal/examples/examples_test.go's TestShippedExamplesGenerateConfig.
	if code := run([]string{"generate", "config", "-e", f}); code != 0 {
		t.Fatalf("generate on shipped examples exit=%d", code)
	}
}

func TestExamplesDefaultDir(t *testing.T) {
	tmp := t.TempDir()
	t.Chdir(tmp)
	if code := run([]string{"examples"}); code != 0 {
		t.Fatalf("default-dir exit=%d", code)
	}
	if _, err := os.Stat(filepath.Join(tmp, "workflow-0.yaml")); err != nil {
		t.Errorf("default dir '.' (current directory) not written to: %v", err)
	}
}

// ---- j) download subcommand -------------------------------------------------------

// fakeDownload records every Input reaching the app's download seam
// (see main.go) so tests can assert exactly what runDownload built, without
// ever touching the network or internal/libs's own Maven/HTTP behavior --
// mirrors fakeRunner's role for the deploy/remove seam. resp/err are returned
// to every call.
type fakeDownload struct {
	calls []libs.Input
	resp  libs.Report
	err   error
}

func (f *fakeDownload) call(in libs.Input) (libs.Report, error) {
	f.calls = append(f.calls, in)
	return f.resp, f.err
}

// useFakeDownload makes f the downloader a runs, in place of libs.Download.
func useFakeDownload(a *app, f *fakeDownload) {
	a.download = f.call
}

// TestDownloadMissingAndUnknownWordsRejected covers all three command-level
// validations runDownload enforces before ever calling the downloader: a missing
// or unknown target, and a missing or unknown set -- mirroring
// runAutoComplete's messages and exit codes for the same shape of error.
func TestDownloadMissingAndUnknownWordsRejected(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"missing target", []string{"download"}, "missing target"},
		{"unknown target", []string{"download", "bogus"}, `unknown target "bogus"`},
		{"missing set", []string{"download", "jar"}, "missing set"},
		{"unknown set", []string{"download", "jar", "bogus"}, `unknown set "bogus"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeDownload{}
			a := testApp(nil)
			useFakeDownload(&a, f)
			r := newFake()
			var code int
			stderr := capturetest.Stderr(t, func() { code = dispatch(c.args, a.withRunner(r)) })
			if code != 2 {
				t.Errorf("dispatch(%v) = %d, want 2", c.args, code)
			}
			if !strings.Contains(stderr, c.want) {
				t.Errorf("dispatch(%v) stderr = %q, want substring %q", c.args, stderr, c.want)
			}
			if len(f.calls) != 0 {
				t.Errorf("dispatch(%v): the downloader must not be invoked on a rejection, got %d calls", c.args, len(f.calls))
			}
			if len(r.Calls()) != 0 {
				t.Errorf("dispatch(%v): runner must not be invoked, got %d calls", c.args, len(r.Calls()))
			}
		})
	}
}

// TestDownloadDirDefaultAndPositionalOverride covers the trailing [dir]
// positional: "./libs" when omitted, and the given value when present.
func TestDownloadDirDefaultAndPositionalOverride(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"default dir", []string{"download", "jar", "mq"}, "./libs"},
		{"explicit dir", []string{"download", "jar", "mq", "mylibs"}, "mylibs"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeDownload{}
			a := testApp(nil)
			useFakeDownload(&a, f)
			if code := dispatch(c.args, a.withRunner(newFake())); code != 0 {
				t.Fatalf("dispatch(%v) = %d, want 0", c.args, code)
			}
			if len(f.calls) != 1 {
				t.Fatalf("the downloader calls = %d, want 1", len(f.calls))
			}
			if f.calls[0].Dir != c.want {
				t.Errorf("Input.Dir = %q, want %q", f.calls[0].Dir, c.want)
			}
		})
	}
}

// TestDownloadSetReachesInput covers both modeled sets threading through to
// libs.Input.Set unchanged.
func TestDownloadSetReachesInput(t *testing.T) {
	cases := []struct {
		name string
		set  string
		want string
	}{
		{"mq", "mq", libs.SetMQ},
		{"syslog", "syslog", libs.SetSyslog},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeDownload{}
			a := testApp(nil)
			useFakeDownload(&a, f)
			args := []string{"download", "jar", c.set}
			if code := dispatch(args, a.withRunner(newFake())); code != 0 {
				t.Fatalf("dispatch(%v) = %d, want 0", args, code)
			}
			if f.calls[0].Set != c.want {
				t.Errorf("Input.Set = %q, want %q", f.calls[0].Set, c.want)
			}
		})
	}
}

// TestDownloadURLFlagRepeatable covers --url collecting every occurrence, in
// order, into libs.Input.URLs.
func TestDownloadURLFlagRepeatable(t *testing.T) {
	f := &fakeDownload{}
	a := testApp(nil)
	useFakeDownload(&a, f)
	args := []string{"download", "jar", "mq", "--url", "https://example.com/a.jar", "--url", "https://example.com/b.jar"}
	if code := dispatch(args, a.withRunner(newFake())); code != 0 {
		t.Fatalf("dispatch(%v) = %d, want 0", args, code)
	}
	want := []string{"https://example.com/a.jar", "https://example.com/b.jar"}
	if !reflect.DeepEqual(f.calls[0].URLs, want) {
		t.Errorf("Input.URLs = %v, want %v", f.calls[0].URLs, want)
	}
}

// TestDownloadForceFlagReachesInput covers -f/--force defaulting to false and
// both spellings reaching libs.Input.Force.
func TestDownloadForceFlagReachesInput(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want bool
	}{
		{"default false", []string{"download", "jar", "syslog"}, false},
		{"-f short", []string{"download", "jar", "syslog", "-f"}, true},
		{"--force long", []string{"download", "jar", "syslog", "--force"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeDownload{}
			a := testApp(nil)
			useFakeDownload(&a, f)
			if code := dispatch(c.args, a.withRunner(newFake())); code != 0 {
				t.Fatalf("dispatch(%v) = %d, want 0", c.args, code)
			}
			if f.calls[0].Force != c.want {
				t.Errorf("Input.Force = %v, want %v", f.calls[0].Force, c.want)
			}
		})
	}
}

// TestDownloadVersionFlagReachesInput covers --version defaulting to "" (the
// libs.Input contract for "latest stable") and an explicit value reaching
// libs.Input.Version unchanged -- pinning the SEED release, per task 1.
func TestDownloadVersionFlagReachesInput(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"default empty", []string{"download", "jar", "mq"}, ""},
		{"explicit pin", []string{"download", "jar", "mq", "--version", "9.4.2.0"}, "9.4.2.0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeDownload{}
			a := testApp(nil)
			useFakeDownload(&a, f)
			if code := dispatch(c.args, a.withRunner(newFake())); code != 0 {
				t.Fatalf("dispatch(%v) = %d, want 0", c.args, code)
			}
			if f.calls[0].Version != c.want {
				t.Errorf("Input.Version = %q, want %q", f.calls[0].Version, c.want)
			}
		})
	}
}

// TestDownloadOmitLibFileFlagReachesInput covers --omit-lib-file defaulting to
// "" (the libs.Input contract for the embedded jar list) and an explicit path
// reaching libs.Input.OmitLibFile unchanged.
func TestDownloadOmitLibFileFlagReachesInput(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"default empty", []string{"download", "jar", "mq"}, ""},
		{"explicit path", []string{"download", "jar", "mq", "--omit-lib-file", "other-image-libs.txt"}, "other-image-libs.txt"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeDownload{}
			a := testApp(nil)
			useFakeDownload(&a, f)
			if code := dispatch(c.args, a.withRunner(newFake())); code != 0 {
				t.Fatalf("dispatch(%v) = %d, want 0", c.args, code)
			}
			if f.calls[0].OmitLibFile != c.want {
				t.Errorf("Input.OmitLibFile = %q, want %q", f.calls[0].OmitLibFile, c.want)
			}
		})
	}
}

// TestDownloadIncludeProvidedFlagReachesInput covers --include-provided
// defaulting to false and reaching libs.Input.IncludeProvided true when given.
func TestDownloadIncludeProvidedFlagReachesInput(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want bool
	}{
		{"default false", []string{"download", "jar", "syslog"}, false},
		{"--include-provided", []string{"download", "jar", "syslog", "--include-provided"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeDownload{}
			a := testApp(nil)
			useFakeDownload(&a, f)
			if code := dispatch(c.args, a.withRunner(newFake())); code != 0 {
				t.Fatalf("dispatch(%v) = %d, want 0", c.args, code)
			}
			if f.calls[0].IncludeProvided != c.want {
				t.Errorf("Input.IncludeProvided = %v, want %v", f.calls[0].IncludeProvided, c.want)
			}
		})
	}
}

// TestDownloadReportExitCode covers reportDownload's exit contract: a
// systemic error (the downloader's own error return) and a non-empty
// Report.Failed both exit non-zero; a clean write, a skip-only run, and a
// run where everything was omitted (the image already has all of it -- see
// task 2's version-aware omission) all exit 0.
//
// Exit-code convention (the finding's decision): a non-empty Report.Failed
// always exits 1, whether it holds one failure among several successes or
// every requested artifact -- the two "per-artifact failure" cases below
// (one of two written, and all failed) both exit 1 identically. This tool
// does not mint a distinct code for "partial" vs "total" failure, matching
// the documented exit codes (0 success, 1 processing error, 2 usage error)
// in docs/commands.md; a caller that must tell partial from total reads the
// written/skipped/omitted/failed counts reportDownload prints to stderr, not
// the exit code (see reportDownload's doc comment).
func TestDownloadReportExitCode(t *testing.T) {
	cases := []struct {
		name string
		rep  libs.Report
		err  error
		want int
	}{
		{"clean write", libs.Report{Written: []string{"libs/a.jar"}}, nil, 0},
		{"skip only", libs.Report{Skipped: []string{"libs/a.jar"}}, nil, 0},
		{"omitted only", libs.Report{Omitted: []string{"bcprov-jdk18on-1.84.jar: the image has 1.84"}}, nil, 0},
		{"partial failure", libs.Report{Written: []string{"libs/a.jar"}, Failed: []libs.Failure{{Name: "b.jar", Err: fmt.Errorf("404")}}}, nil, 1},
		{"total failure", libs.Report{Failed: []libs.Failure{{Name: "a.jar", Err: fmt.Errorf("404")}, {Name: "b.jar", Err: fmt.Errorf("404")}}}, nil, 1},
		{"systemic error", libs.Report{}, fmt.Errorf("boom"), 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeDownload{resp: c.rep, err: c.err}
			a := testApp(nil)
			useFakeDownload(&a, f)
			var code int
			stderr := capturetest.Stderr(t, func() { code = dispatch([]string{"download", "jar", "mq"}, a.withRunner(newFake())) })
			if code != c.want {
				t.Errorf("dispatch = %d, want %d\nstderr:\n%s", code, c.want, stderr)
			}
		})
	}
}

// TestDownloadReportPrintsWrittenSkippedFailedAndFallback pins
// reportDownload's line shapes, mirroring runExamples' "wrote:"/"exists (use
// -f to overwrite):" convention plus a "failed:" line and a Fallback note
// clearly labelled as a guessed version.
func TestDownloadReportPrintsWrittenSkippedFailedAndFallback(t *testing.T) {
	f := &fakeDownload{resp: libs.Report{
		Written:  []string{"libs/a.jar"},
		Skipped:  []string{"libs/b.jar"},
		Failed:   []libs.Failure{{Name: "c.jar", Err: fmt.Errorf("404")}},
		Fallback: []string{"c.jar: version could not be resolved from the POM chain, used latest stable"},
	}}
	a := testApp(nil)
	useFakeDownload(&a, f)
	var code int
	stderr := capturetest.Stderr(t, func() { code = dispatch([]string{"download", "jar", "mq"}, a.withRunner(newFake())) })
	if code != 1 {
		t.Errorf("dispatch = %d, want 1 (Report.Failed non-empty)", code)
	}
	for _, want := range []string{
		"[ ok ] wrote libs/a.jar",
		"[skip] exists (use -f to overwrite): libs/b.jar",
		"[fail] c.jar: 404",
		"[warn] guessed version:",
		"[fail] download: 1 ok, 1 warn, 1 skip, 1 fail",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q, got:\n%s", want, stderr)
		}
	}
}

// TestDownloadReportPrintsOmittedBlockDistinctFromFallback covers the
// Report.Omitted, Report.Fallback, and Report.Unverified blocks: each is
// printed under its own prefix, so an operator can see at a glance that an
// artifact was skipped because the connector image already provides it
// ("omitted:"), had its version guessed ("guessed version:"), or could not be
// verified against a digest ("unverified:") -- never confusing any of those
// three with each other or with a "failed:" (something went wrong) line.
// Exit is 0: none of the three is a failure.
func TestDownloadReportPrintsOmittedBlockDistinctFromFallback(t *testing.T) {
	f := &fakeDownload{resp: libs.Report{
		Written:    []string{"libs/com.ibm.mq.jakarta.client-10.0.0.0.jar"},
		Omitted:    []string{"bcprov-jdk18on-1.84.jar: the image has 1.84", "jakarta.jms-api-3.0.0.jar: the image has 3.1.0"},
		Fallback:   []string{"logstash-logback-encoder-9.0.jar: version could not be resolved from the POM chain, used latest stable"},
		Unverified: []string{"custom.jar: no .sha1 sidecar was published for this url"},
	}}
	a := testApp(nil)
	useFakeDownload(&a, f)
	var code int
	stderr := capturetest.Stderr(t, func() { code = dispatch([]string{"download", "jar", "mq"}, a.withRunner(newFake())) })
	if code != 0 {
		t.Errorf("dispatch = %d, want 0 (no Failed entries)", code)
	}
	for _, want := range []string{
		"omitted: bcprov-jdk18on-1.84.jar: the image has 1.84",
		"omitted: jakarta.jms-api-3.0.0.jar: the image has 3.1.0",
		"guessed version: logstash-logback-encoder-9.0.jar",
		"unverified: custom.jar: no .sha1 sidecar was published for this url",
		"2 omitted",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q, got:\n%s", want, stderr)
		}
	}
	if strings.Contains(stderr, "failed:") {
		t.Errorf("an omission, fallback, or unverified note must never be reported as a failure, got:\n%s", stderr)
	}
}

// TestDownloadReportExitZeroWhenEverythingOmitted pins the requirement that
// "you already have all of it" is success: a Report whose every artifact was
// omitted (nothing written, nothing skipped, nothing failed) must still exit
// 0, the counts footer must say so, and the "next:" hint must name
// --include-provided as the way to download anyway rather than the normal
// dir-pointing hint -- an operator naturally reaches for -f there, which does
// not apply: -f only overwrites a file already on disk, never an artifact the
// omission step already dropped.
func TestDownloadReportExitZeroWhenEverythingOmitted(t *testing.T) {
	f := &fakeDownload{resp: libs.Report{
		Omitted: []string{
			"bcprov-jdk18on-1.84.jar: the image has 1.84",
			"bcpkix-jdk18on-1.84.jar: the image has 1.84",
			"bcutil-jdk18on-1.84.jar: the image has 1.84",
			"jakarta.jms-api-3.0.0.jar: the image has 3.1.0",
		},
	}}
	a := testApp(nil)
	useFakeDownload(&a, f)
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"download", "jar", "mq", "--version", "9.4.2.0"}, a.withRunner(newFake()))
	})
	if code != 0 {
		t.Fatalf("dispatch = %d, want 0 when every artifact was omitted, stderr:\n%s", code, stderr)
	}
	if !strings.Contains(stderr, "0 written, 0 skipped, 4 omitted, 0 unverified, 0 failed") {
		t.Errorf("stderr counts footer missing the omitted count, got:\n%s", stderr)
	}
	if !strings.Contains(stderr, "--include-provided") {
		t.Errorf("stderr missing the --include-provided hint when everything was omitted, got:\n%s", stderr)
	}
	if strings.Contains(stderr, "point the docker/podman") {
		t.Errorf("the dir-pointing hint must not appear when everything was omitted (there is nothing to point at), got:\n%s", stderr)
	}
}

// TestDownloadReportNextHint pins the previously-uncovered "next:" hint: the
// base line always appears, and the omitted-jars clause appears only when
// Report.Omitted is non-empty (and something else was also written or
// skipped -- the all-omitted case is covered separately by
// TestDownloadReportExitZeroWhenEverythingOmitted, which takes the other
// "next:" branch entirely).
func TestDownloadReportNextHint(t *testing.T) {
	const base = "next: point the docker/podman libs.dir or kubernetes libs: config key at"
	const omittedClause = "the omitted jars are already on the connector image and need no copy"

	t.Run("no omissions", func(t *testing.T) {
		f := &fakeDownload{resp: libs.Report{Written: []string{"libs/a.jar"}}}
		a := testApp(nil)
		useFakeDownload(&a, f)
		stderr := capturetest.Stderr(t, func() { dispatch([]string{"download", "jar", "mq"}, a.withRunner(newFake())) })
		if !strings.Contains(stderr, base) {
			t.Errorf("stderr missing base next: hint, got:\n%s", stderr)
		}
		if strings.Contains(stderr, omittedClause) {
			t.Errorf("omitted-jars clause must be absent with an empty Report.Omitted, got:\n%s", stderr)
		}
	})

	t.Run("with omissions", func(t *testing.T) {
		f := &fakeDownload{resp: libs.Report{
			Written: []string{"libs/a.jar"},
			Omitted: []string{"bcprov-jdk18on-1.84.jar: the image has 1.84"},
		}}
		a := testApp(nil)
		useFakeDownload(&a, f)
		stderr := capturetest.Stderr(t, func() { dispatch([]string{"download", "jar", "mq"}, a.withRunner(newFake())) })
		if !strings.Contains(stderr, base) {
			t.Errorf("stderr missing base next: hint, got:\n%s", stderr)
		}
		if !strings.Contains(stderr, omittedClause) {
			t.Errorf("stderr missing the omitted-jars clause, got:\n%s", stderr)
		}
	})
}

// TestDownloadReportPrintsOmitListProvenance covers the "omit list:" line:
// annotated "(built in; describes <range>)" from Report.OmitListRange for a
// built-in list (Report.OmitListProvenance then names it), printed bare when
// an explicit path was given, and any per-line Report.OmitListWarnings
// (entries the omit list loader rejected as unparseable) surfaced as their
// own lines.
//
// The annotation carries the range because the filename alone names one
// tag, and an operator reading "2.13.0" while deploying 2.14.1 would
// reasonably conclude the omissions were judged against the wrong image.
func TestDownloadReportPrintsOmitListProvenance(t *testing.T) {
	t.Run("built in", func(t *testing.T) {
		f := &fakeDownload{resp: libs.Report{
			Written:            []string{"libs/a.jar"},
			OmitListProvenance: "solace-pubsub-connector-ibmmq-2.13.0",
			OmitListRange:      "2.10.0 and later, before 3.0.0",
		}}
		a := testApp(nil)
		useFakeDownload(&a, f)
		stderr := capturetest.Stderr(t, func() { dispatch([]string{"download", "jar", "mq"}, a.withRunner(newFake())) })
		want := "omit list: solace-pubsub-connector-ibmmq-2.13.0 (built in; describes 2.10.0 and later, before 3.0.0)"
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q, got:\n%s", want, stderr)
		}
	})

	t.Run("explicit file", func(t *testing.T) {
		f := &fakeDownload{resp: libs.Report{
			Written:               []string{"libs/a.jar"},
			OmitListProvenance:    "./my-image-libs.txt",
			OmitListWarnings:      []string{"jackson-core-9zzz.jar: version \"9zzz\" rejected as unparseable -- treated as not provided by the image"},
			OmitListImageMismatch: "the list describes 3.1.x but the image is 3.2.4",
		}}
		a := testApp(nil)
		useFakeDownload(&a, f)
		args := []string{"download", "jar", "mq", "--omit-lib-file", "./my-image-libs.txt"}
		stderr := capturetest.Stderr(t, func() { dispatch(args, a.withRunner(newFake())) })
		if !strings.Contains(stderr, "omit list: ./my-image-libs.txt") {
			t.Errorf("stderr missing the explicit-file provenance line, got:\n%s", stderr)
		}
		if strings.Contains(stderr, "./my-image-libs.txt (built in)") {
			t.Errorf("an explicit --omit-lib-file must not be annotated (built in), got:\n%s", stderr)
		}
		if !strings.Contains(stderr, "[warn] omit list: jackson-core-9zzz.jar") {
			t.Errorf("stderr missing the omit list warning line, got:\n%s", stderr)
		}
		if !strings.Contains(stderr, "[warn] omit list: the list describes 3.1.x but the image is 3.2.4") {
			t.Errorf("stderr missing the image mismatch warning, got:\n%s", stderr)
		}
	})
}

// TestDownloadReportPrintsSeedChoice pins the "seed:" line: why the syslog
// encoder resolved to the release it did, printed when the connector line
// picked it and absent otherwise, so a pinned --version or the mq set reads
// as it always has.
func TestDownloadReportPrintsSeedChoice(t *testing.T) {
	const why = "logstash-logback-encoder 8.1, the newest 8.x: connector 2.14.1 ships Jackson 2"
	a := testApp(nil)
	useFakeDownload(&a, &fakeDownload{resp: libs.Report{Written: []string{"libs/a.jar"}, SeedChoice: why}})
	stderr := capturetest.Stderr(t, func() { dispatch([]string{"download", "jar", "syslog"}, a.withRunner(newFake())) })
	if !strings.Contains(stderr, "seed: "+why+"\n") {
		t.Errorf("stderr missing the seed line, got:\n%s", stderr)
	}

	useFakeDownload(&a, &fakeDownload{resp: libs.Report{Written: []string{"libs/a.jar"}}})
	stderr = capturetest.Stderr(t, func() { dispatch([]string{"download", "jar", "mq"}, a.withRunner(newFake())) })
	if strings.Contains(stderr, "seed:") {
		t.Errorf("a report with no SeedChoice printed a seed line:\n%s", stderr)
	}
}

// TestDownloadSetMapMatchesModel guards download/jar's third command level
// the same way TestDispatchHandlersMatchModel guards verbs and generate's
// target: downloadSets (main.go's set-name dispatch table) must name exactly
// the sets cliVerbs models under download's "jar" target, and both must name
// exactly internal/libs's own SetNames() -- so the CLI model, dispatch, and
// the package can never quietly disagree about what "mq" or "syslog" means.
func TestDownloadSetMapMatchesModel(t *testing.T) {
	assertSameNameSet(t, "download jar set", nameSet(targetSetNames("download", "jar")), keySet(downloadSets))
	assertSameNameSet(t, "download jar set (libs)", nameSet(libs.SetNames()), keySet(downloadSets))
}

// TestDownloadJMSFlagIsGone pins the removal itself. --jms selected between the
// jakarta and javax IBM MQ clients; the javax build cannot satisfy the image's
// jakarta.jms binder, so the flag could only ever be set wrong, and both
// clients in one directory is worse still (they carry the same com.ibm.mq.*
// classes, and load order decides).
//
// The failure mode worth pinning is the quiet one: a script still passing the
// flag must fail as a usage error rather than appear to work while the argument
// is ignored. Go's flag package reports it as an unknown flag, which is exit 2
// here, and the downloader is never reached.
func TestDownloadJMSFlagIsGone(t *testing.T) {
	for _, args := range [][]string{
		{"download", "jar", "mq", "--jms", "jakarta"},
		{"download", "jar", "mq", "--jms", "javax"},
		{"download", "jar", "syslog", "--jms", "jakarta"},
	} {
		f := &fakeDownload{}
		a := testApp(nil)
		useFakeDownload(&a, f)
		if code := dispatch(args, a.withRunner(newFake())); code != 2 {
			t.Errorf("dispatch(%v) = %d, want 2 (unknown flag)", args, code)
		}
		if len(f.calls) != 0 {
			t.Errorf("dispatch(%v): the downloader must not run, got %d calls", args, len(f.calls))
		}
	}
}

// downloadEnvWithImage writes an env.yaml carrying just the top-level image
// block, which is the only part download reads.
func downloadEnvWithImage(t *testing.T, dir, tag string) string {
	t.Helper()
	body := "image:\n  name: solace/solace-pubsub-connector-ibmmq\n  tag: " + tag + "\n"
	filetest.Write(t, dir, "env.yaml", body)
	return filepath.Join(dir, "env.yaml")
}

// TestDownloadReadsDeployedImageFromEnv pins the five precedence rows for the
// config read download just gained.
//
// The read exists only so the command can say when the jar list it omits
// against was captured from a different image than the one being deployed. It
// is advisory by design: download is the command you run BEFORE you have a
// deployment, so it has to work in an empty directory. That is why an absent
// default env.yaml is silent while a file the operator NAMED failing to load
// is systemic -- the same split --omit-lib-file already draws.
func TestDownloadReadsDeployedImageFromEnv(t *testing.T) {
	const wantRef = "solace/solace-pubsub-connector-ibmmq:2.14.1"

	t.Run("default env.yaml present: the image reaches libs", func(t *testing.T) {
		dir := t.TempDir()
		downloadEnvWithImage(t, dir, "2.14.1")
		f := &fakeDownload{}
		a := testApp(nil)
		useFakeDownload(&a, f)
		t.Chdir(dir)
		if code := dispatch([]string{"download", "jar", "mq"}, a.withRunner(newFake())); code != 0 {
			t.Fatalf("exit=%d, want 0", code)
		}
		if got := f.calls[0].DeployedImage; got != wantRef {
			t.Errorf("DeployedImage = %q, want %q", got, wantRef)
		}
	})

	t.Run("no env.yaml at all: silent, and still runs", func(t *testing.T) {
		f := &fakeDownload{}
		a := testApp(nil)
		useFakeDownload(&a, f)
		t.Chdir(t.TempDir())
		if code := dispatch([]string{"download", "jar", "mq"}, a.withRunner(newFake())); code != 0 {
			t.Fatalf("exit=%d, want 0: download must work with no config at all", code)
		}
		if got := f.calls[0].DeployedImage; got != "" {
			t.Errorf("DeployedImage = %q, want empty", got)
		}
	})

	t.Run("explicit -e that cannot be read is systemic", func(t *testing.T) {
		f := &fakeDownload{}
		a := testApp(nil)
		useFakeDownload(&a, f)
		args := []string{"download", "jar", "mq", "-e", filepath.Join(t.TempDir(), "nope.yaml")}
		if code := dispatch(args, a.withRunner(newFake())); code != 2 {
			t.Errorf("exit=%d, want 2: the operator named this file", code)
		}
		if len(f.calls) != 0 {
			t.Errorf("the downloader must not run, got %d calls", len(f.calls))
		}
	})

	t.Run("defaulted env.yaml that is malformed does not stop the download", func(t *testing.T) {
		dir := t.TempDir()
		filetest.Write(t, dir, "env.yaml", "image: [this is not a mapping\n")
		f := &fakeDownload{}
		a := testApp(nil)
		useFakeDownload(&a, f)
		t.Chdir(dir)
		if code := dispatch([]string{"download", "jar", "mq"}, a.withRunner(newFake())); code != 0 {
			t.Fatalf("exit=%d, want 0: a broken config must not break a download that does not need it", code)
		}
		if got := f.calls[0].DeployedImage; got != "" {
			t.Errorf("DeployedImage = %q, want empty", got)
		}
	})

	t.Run("env.yaml with no image block", func(t *testing.T) {
		dir := t.TempDir()
		filetest.Write(t, dir, "env.yaml", "workflows:\n  dir: .\n")
		f := &fakeDownload{}
		a := testApp(nil)
		useFakeDownload(&a, f)
		t.Chdir(dir)
		if code := dispatch([]string{"download", "jar", "mq"}, a.withRunner(newFake())); code != 0 {
			t.Fatalf("exit=%d, want 0", code)
		}
		if got := f.calls[0].DeployedImage; got != "" {
			t.Errorf("DeployedImage = %q, want empty: nothing to compare", got)
		}
	})
}

// ---- generate kubernetes / docker / podman ---------------------------------------

// dockerEnv is a minimal-but-valid docker: section (the module's check needs a
// docker cli, a name and ports it can parse; the image is a top-level key).
const dockerEnv = `
docker:
  cli: docker
  name: solmq-conn
  network:
    ports:
      - 8090
`

// dirInfo is the FileInfo of a directory, the only part of a Stat the session repair reads.
type dirInfo struct{ fs.FileInfo }

func (dirInfo) IsDir() bool { return true }

// testHost is the host a podman test runs on unless it says otherwise: an
// ordinary user (euid 1000, "alice") whose home is home, with an empty
// environment, no session to repair (not Linux, so no linger or subordinate-id
// probe) and no subuid or subgid file. It reads nothing from the real process, so
// a podman test passes the same as root, as another user, or on Windows.
func testHost(home string) hostFacts {
	return hostFacts{
		scope: runner.ScopeEnv{
			Euid:   1000,
			Getenv: func(string) string { return "" },
			Home:   func() (string, error) { return home, nil },
			Stat:   func(string) (fs.FileInfo, error) { return dirInfo{}, nil },
			Linux:  false,
		},
		readFile:       func(string) ([]byte, error) { return nil, os.ErrNotExist },
		userName:       func() string { return "alice" },
		resolveProgram: fakeResolve,
	}
}

// useHost makes h the host the podman paths of a read.
func useHost(a *app, h hostFacts) {
	a.host = h
}

// podmanQuadletHome runs the test as an ordinary user whose home is a temp
// directory (testHost) and returns the unit directory the scope derives from it.
//
// There is no config key for the unit directory -- it is $XDG_CONFIG_HOME or
// $HOME/.config -- so a test keeps its units out of the developer's real
// ~/.config by redirecting the home, through the host seam and, for whatever
// else reads it, the environment, with XDG_CONFIG_HOME cleared so a developer's
// own does not move the directory. It no longer depends on the euid of the
// process, so nothing is skipped as root.
func podmanQuadletHome(t *testing.T, a *app) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)        // unix
	t.Setenv("USERPROFILE", home) // windows
	t.Setenv("XDG_CONFIG_HOME", "")
	useHost(a, testHost(home))
	return filepath.Join(home, ".config", "containers", "systemd")
}

// podmanEnv renders a minimal-but-valid podman: section. It names no directory:
// the unit's comes from the invoking user (see podmanQuadletHome), and
// everything else the unit mounts comes from podman's secret store. It names no
// program either: podman is always podman.
func podmanEnv() string {
	return `
podman:
  name: solmq-conn
  network:
    ports:
      - 8090
`
}

func TestGenerateKubernetesStdout(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)
	filetest.Write(t, dir, "10.yaml", validWF)
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = run([]string{"generate", "--platform", "kubernetes", "-e", filepath.Join(dir, "env.yaml")})
	})
	if code != 0 {
		t.Fatalf("exit=%d", code)
	}
	if !strings.Contains(stdout, "kind: Deployment") {
		t.Errorf("manifest missing kind: Deployment:\n%s", stdout)
	}
}

func TestGenerateDockerToFile(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)
	out := filepath.Join(t.TempDir(), "compose.yml")
	if code := run([]string{"generate", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml"), "-o", out}); code != 0 {
		t.Fatalf("exit=%d", code)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	// dockerEnv sets no projectName, so this is the defaulted value, and it is
	// the document's first line -- the compose project this stack belongs to.
	if want := "name: \"" + spec.DefaultComposeProject + "\"\n"; !strings.HasPrefix(string(b), want) {
		t.Errorf("compose must open with %q:\n%s", want, b)
	}
	for _, w := range []string{"services:", `image: "img:1"`} {
		if !strings.Contains(string(b), w) {
			t.Errorf("compose missing %q:\n%s", w, b)
		}
	}
}

// TestGeneratePodmanQuadletStdout drives genPodman's quadlet arm, which now
// prints the single rendered unit's content directly (no per-unit banner --
// there is only ever one instance).
func TestGeneratePodmanQuadletStdout(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+podmanEnv())
	filetest.Write(t, dir, "10.yaml", validWF)
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = run([]string{"generate", "--platform", "podman", "-e", filepath.Join(dir, "env.yaml")})
	})
	if code != 0 {
		t.Fatalf("exit=%d", code)
	}
	for _, w := range []string{"[Container]", "ContainerName=solmq-conn"} {
		if !strings.Contains(stdout, w) {
			t.Errorf("quadlet preview missing %q:\n%s", w, stdout)
		}
	}
}

// TestGeneratePodmanOnlyLibsIsAHostPath pins the one host path a podman unit
// still names, against the way an operator actually invokes the tool: `-e
// env.yaml` from the file's own directory, which used to leave envDir as "."
// and emit a relative source.
//
// A relative source is not a near-miss in a quadlet unit. systemd starts the unit
// with no useful cwd, and podman reads a source with no ./ or / prefix as a NAMED
// VOLUME -- so `Volume=libs:/app/external/libs:ro` silently mounts an empty volume
// over the jars instead of failing, and the connector dies looking for classes
// that were never mounted. The relative spelling has to be impossible to emit,
// which is why this asserts on the rendered unit rather than on absPath. The
// store, selected in the same spec, must not be a Volume= at all: it comes from
// podman's secret store.
func TestGeneratePodmanOnlyLibsIsAHostPath(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+`
tls:
  stores:
    ts:
      existing:
        pkcs12: ./certs/truststore.jks
      password: ts
`+podmanEnv()+"  libs:\n    dir: ./libs\n")
	filetest.Write(t, dir, "10.yaml", tlsWF)
	t.Chdir(dir)

	var code int
	stdout := capturetest.Stdout(t, func() {
		code = run([]string{"generate", "--platform", "podman", "-e", "env.yaml"})
	})
	if code != 0 {
		t.Fatalf("exit=%d", code)
	}
	var volumes []string
	for _, line := range strings.Split(stdout, "\n") {
		if strings.HasPrefix(line, "Volume=") {
			volumes = append(volumes, line)
		}
	}
	if want := "Volume=" + filepath.Join(dir, "libs") + ":/app/external/libs:ro"; len(volumes) != 1 || volumes[0] != want {
		t.Errorf("Volume= lines = %q, want only %q", volumes, want)
	}
	if want := "Secret=solmq-conn-tls-ts,type=mount,target=/app/external/classpath/truststores/ts\n"; !strings.Contains(stdout, want) {
		t.Errorf("missing %q in:\n%s", want, stdout)
	}
}

// TestDeployPodmanUnresolvedInputFailsBeforeAnyWrite pins where deploy
// resolves what the unit mounts -- the credentials' variables and the TLS
// stores -- before anything with a side effect outside this process: secrets
// placed in podman's store, then the unit, then systemctl. A missing variable
// or store found late would leave a half-built deployment behind.
//
// So each case asserts exit 2 naming what is missing, no runner call
// beyond the read-only preflight probe, and nothing written to the quadlet
// directory.
func TestDeployPodmanUnresolvedInputFailsBeforeAnyWrite(t *testing.T) {
	const unsetVar = "SOLMQ_TEST_PODMAN_UNSET_PW"
	for _, c := range []struct {
		name, env, wf, want string
	}{
		{"unreadable store", sharedEnv + `
tls:
  stores:
    ts:
      existing:
        pkcs12: ./certs/missing.jks
      password: ts
` + podmanEnv(), tlsWF, `tls.stores.ts.existing.pkcs12 "./certs/missing.jks"`},
		{"unset credential variable", sharedEnv + podmanEnv(),
			strings.Replace(validWF, "    password: pw\n", "    password-env: "+unsetVar+"\n", 1),
			"environment variable " + unsetVar + ", which is not set"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// t.Setenv restores whatever was there; Unsetenv makes sure the
			// variable is absent for the deploy, whatever the shell exported.
			t.Setenv(unsetVar, "")
			os.Unsetenv(unsetVar)
			f := newFake()
			dir := t.TempDir()
			a := testApp(nil)
			quadletDir := podmanQuadletHome(t, &a)
			filetest.Write(t, dir, "env.yaml", c.env)
			filetest.Write(t, dir, "10.yaml", c.wf)

			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{"deploy", "--platform", "podman", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
			})
			if code != 2 {
				t.Fatalf("exit=%d, want 2: a deploy with an unresolved input is refused for what env.yaml names", code)
			}
			if !strings.Contains(stderr, c.want) {
				t.Errorf("the error should name %q, got %q", c.want, stderr)
			}
			if len(f.Calls()) != 1 || !reflect.DeepEqual(f.Calls()[0].Argv, []string{"podman", "info"}) {
				t.Errorf("only the preflight probe may run before the inputs are resolved, got %+v", f.Calls())
			}
			// The directory is only created by a write, so "does not exist" is
			// the strongest form of "nothing was written".
			ents, rerr := os.ReadDir(quadletDir)
			if rerr != nil && !os.IsNotExist(rerr) {
				t.Fatal(rerr)
			}
			if len(ents) != 0 {
				t.Errorf("no file should be written on a rejected deploy, got %d", len(ents))
			}
		})
	}
}

// TestDeployPodmanSetButEmptyCredentialFailsBeforeAnyWrite pins the empty half
// of the -env rule: a variable that is set but empty is refused at deploy like an
// unset one (exit 2, only the preflight probe run, nothing written), and validate
// warns about it, since a blank password is worse than refusing to deploy.
func TestDeployPodmanSetButEmptyCredentialFailsBeforeAnyWrite(t *testing.T) {
	const emptyVar = "SOLMQ_TEST_PODMAN_EMPTY_PW"
	t.Setenv(emptyVar, "")
	f := newFake()
	dir := t.TempDir()
	a := testApp(nil)
	quadletDir := podmanQuadletHome(t, &a)
	filetest.Write(t, dir, "env.yaml", sharedEnv+podmanEnv())
	filetest.Write(t, dir, "10.yaml", strings.Replace(validWF, "    password: pw\n", "    password-env: "+emptyVar+"\n", 1))
	envPath := filepath.Join(dir, "env.yaml")

	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"deploy", "--platform", "podman", "-e", envPath}, a.withRunner(f))
	})
	if code != 2 {
		t.Fatalf("exit=%d, want 2: a set but empty credential variable is refused like an unset one", code)
	}
	if want := "environment variable " + emptyVar + ", which is set but empty"; !strings.Contains(stderr, want) {
		t.Errorf("the error should say %q, got %q", want, stderr)
	}
	if len(f.Calls()) != 1 || !reflect.DeepEqual(f.Calls()[0].Argv, []string{"podman", "info"}) {
		t.Errorf("only the preflight probe may run before the inputs are resolved, got %+v", f.Calls())
	}
	if ents, rerr := os.ReadDir(quadletDir); rerr != nil && !os.IsNotExist(rerr) {
		t.Fatal(rerr)
	} else if len(ents) != 0 {
		t.Errorf("no file should be written on a rejected deploy, got %d", len(ents))
	}

	vstderr := capturetest.Stdout(t, func() { run([]string{"validate", "-e", envPath}) })
	if want := "environment variable " + emptyVar + ", which is set but empty; export it before running"; !strings.Contains(vstderr, want) {
		t.Errorf("validate should warn %q, got %q", want, vstderr)
	}
}

// TestDeployPodmanFailureStopsBeforeSystemctl pins that a failing step --
// storing a credential, storing a document, deleting a file secret the spec no
// longer mounts, or writing the unit -- stops the deploy where it fails, and
// systemctl never reloads or starts anything: the unit would mount a secret that
// is missing or stale, or be the one left from the previous deploy. With validWF
// and no stores or syslog the calls run: 0 preflight, 1 the podman version (the
// fake's "out" is no version, so no value is read back and a secret is replaced
// by a remove and a create), 2 the state probe, 3-10 the four credentials (rm,
// create), 11-14 application.yml and the status script, 15 the one batched rm of
// the three unmounted file secrets; the unit is written after that.
func TestDeployPodmanFailureStopsBeforeSystemctl(t *testing.T) {
	for _, c := range []struct {
		name      string
		failFrom  int // the fake fails every call from this index on; -1 never
		blockUnit bool
		want      string
		wantCalls int
	}{
		// The unit is written, loaded and its program checked first (calls 3 and 4 are the
		// reload and the ExecStart read), so the secrets start at call 5.
		{"credential remove", 5, false, "podman secret rm: boom", 6},
		{"credential create", 6, false, "podman secret create: boom", 7},
		{"document", 13, false, "podman secret rm: boom", 14},
		{"unmounted file secret", 17, false, "podman secret rm: boom", 18},
		{"unit write", -1, true, "writing the quadlet unit ", 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake()
			if c.failFrom >= 0 {
				f = failingFake(fmt.Errorf("boom"), c.failFrom)
			}
			a := testApp(nil)
			quadletDir := podmanQuadletHome(t, &a)
			want := c.want
			if c.blockUnit {
				// A file where ~/.config should be makes the unit directory
				// impossible to create, on every OS.
				if err := os.WriteFile(filepath.Dir(filepath.Dir(quadletDir)), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
				want += quadletDir
			}
			dir := t.TempDir()
			filetest.Write(t, dir, "env.yaml", sharedEnv+podmanEnv())
			filetest.Write(t, dir, "10.yaml", validWF)

			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{"deploy", "--platform", "podman", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
			})
			if code != 1 {
				t.Fatalf("exit=%d, want 1", code)
			}
			if !strings.Contains(stderr, want) {
				t.Errorf("the error should name the failed step %q, got %q", want, stderr)
			}
			if len(f.Calls()) != c.wantCalls {
				t.Errorf("deploy must stop after %d calls, got %d: %+v", c.wantCalls, len(f.Calls()), f.Calls())
			}
			for _, call := range f.Calls() {
				// The state probe and, once the unit is written, the reload and the
				// program read run; nothing is ever started after a failed step.
				if call.Name() == "systemctl" && (slices.Contains(call.Argv, "start") || slices.Contains(call.Argv, "restart")) {
					t.Errorf("systemctl must not start after a failed step, got %v", call.Argv)
				}
			}
			// A failed secret leaves the unit written and loaded; a failed unit write
			// stops before any secret and before the reload.
			if _, err := os.Stat(filepath.Join(quadletDir, "solmq-conn.container")); (err == nil) == c.blockUnit {
				t.Errorf("the unit is written exactly when its own write did not fail (blockUnit=%v, stat err=%v)", c.blockUnit, err)
			}
		})
	}
}

// ---- deploy / remove: docker and podman seams -------------------------------------

// TestDeployDockerSeamPipesComposeAndRuns is CR-0003: the compose file inlines
// application.yml and the status account's password, so it reaches compose on
// stdin and never the disk -- it used to sit beside env.yaml at 0644, kept
// whenever compose failed, where the next run read it as a workflow (the
// default workflows.dir is env.yaml's own).
func TestDeployDockerSeamPipesComposeAndRuns(t *testing.T) {
	f := newFake()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)

	if code := dispatch([]string{"deploy", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, testApp(f)); code != 0 {
		t.Fatalf("exit=%d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "docker-compose.yml")); !os.IsNotExist(err) {
		t.Errorf("deploy must write no compose file, stat err=%v", err)
	}
	// Call 0 is the read-only preflight probe (docker info), call 1 the
	// listing that says whether the container is running (it is not: the fake
	// answers no row), call 2 compose up.
	if len(f.Calls()) != 3 {
		t.Fatalf("want 3 runner calls (preflight, ps, up), got %d: %+v", len(f.Calls()), f.Calls())
	}
	if want := []string{"docker", "info"}; !reflect.DeepEqual(f.Calls()[0].Argv, want) {
		t.Errorf("preflight argv = %v, want %v", f.Calls()[0].Argv, want)
	}
	if want := []string{"docker", "ps", "--all", "--no-trunc", "--filter", "status=running", "--format", "{{.Names}}\t{{.Image}}\t{{.Status}}"}; !reflect.DeepEqual(f.Calls()[1].Argv, want) {
		t.Errorf("running probe argv = %v, want %v", f.Calls()[1].Argv, want)
	}
	// The module's client names the project with -p, the same name the file's own
	// top-level name: key carries (docker.projectName, defaulted), and
	// --project-directory is env.yaml's directory, the one compose took from the
	// file's location when it was written there.
	want := []string{"docker", "compose", "-f", "-", "-p", spec.DefaultComposeProject, "--project-directory", dir, "up", "-d"}
	if !reflect.DeepEqual(f.Calls()[2].Argv, want) {
		t.Errorf("argv = %v, want %v", f.Calls()[2].Argv, want)
	}
	in := string(f.Calls()[2].Stdin)
	if !strings.Contains(in, "\nservices:\n") || strings.Contains(in, "content: |") || strings.Contains(in, "\nconfigs:\n") {
		t.Errorf("the compose file must reach compose on stdin, holding no file text, got:\n%s", in)
	}
	// The file carries the deploy-digest label, and its value is the digest of the
	// file and of the child's environment taken before the variable was added.
	if !strings.Contains(in, "      \""+spec.LabelDeployDigestKey+"\": \"${"+dockergen.DeployDigestVar+":-}\"\n") {
		t.Errorf("the compose file lacks the deploy digest label:\n%s", in)
	}
	env := f.Calls()[2].Env
	digest, ok := envValue(env, dockergen.DeployDigestVar)
	if !ok || env[len(env)-1] != dockergen.DeployDigestVar+"="+digest {
		t.Fatalf("the digest is the last entry of the child env, got %v", env)
	}
	if want := containercli.ComposeDigest([]byte(in), env[:len(env)-1]); digest != want {
		t.Errorf("deploy digest = %q, want ComposeDigest of the file and the rest of the env %q", digest, want)
	}
}

// TestDeployDockerSeamFailedRunLeavesNoComposeFile: a failed `up` used to keep
// the compose file -- password and all -- for a `down` that remove renders
// afresh anyway. failFrom: 2 lets the preflight probe (call 0) and the running
// probe (call 1) succeed and fails only the real `up` call (call 2).
func TestDeployDockerSeamFailedRunLeavesNoComposeFile(t *testing.T) {
	f := failingFake(fmt.Errorf("boom"), 2)
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)

	if code := dispatch([]string{"deploy", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, testApp(f)); code != 1 {
		t.Fatalf("exit=%d, want 1 for a failed deploy", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "docker-compose.yml")); !os.IsNotExist(err) {
		t.Errorf("a failed run must leave no compose file behind, stat err=%v", err)
	}
	if len(f.Calls()) != 3 || string(f.Calls()[2].Stdin) == "" {
		t.Errorf("the failed up still had its file on stdin: %+v", f.Calls())
	}
}

// TestDeployDockerSeamChildEnvCarriesCredentials asserts the credential values
// reach the docker child process's environment as NAME=value pairs (never in
// argv or on disk), covering both a literal credential (mq) and a -env one
// (solace) resolved from the real process environment.
//
// It also shows why an operator-chosen mount name cannot smuggle a dangerous
// variable into that child: an -env credential is keyed by the same variable it
// is read from, so the pair only ever restates what the child already inherited
// (SOLACE_PASS=envpass, from SOLACE_PASS). Literals keep a derived name.
func TestDeployDockerSeamChildEnvCarriesCredentials(t *testing.T) {
	t.Setenv("SOLACE_USER", "envuser")
	t.Setenv("SOLACE_PASS", "envpass")
	f := newFake()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", envCredWF)

	if code := dispatch([]string{"deploy", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, testApp(f)); code != 0 {
		t.Fatalf("exit=%d", code)
	}
	// Call 0 is the preflight probe (no Env), call 1 the running probe; call 2 is
	// the real `up`, which carries the resolved credentials and, last, the deploy
	// digest.
	if len(f.Calls()) != 3 {
		t.Fatalf("want 3 runner calls, got %d: %+v", len(f.Calls()), f.Calls())
	}
	want := []string{
		"_GEN_MQ_CONN_1_USER=app",
		"_GEN_MQ_CONN_1_PASSWORD=pw",
		"SOLACE_USER=envuser",
		"SOLACE_PASS=envpass",
	}
	env := f.Calls()[2].Env
	// Then the text of each generated file under its variable, and last the digest.
	if len(env) != len(want)+3 || !reflect.DeepEqual(env[:len(want)], want) ||
		!strings.HasPrefix(env[len(want)], "_GEN_APPLICATION_YML=") || !strings.HasPrefix(env[len(want)+1], "_GEN_STATUS_SCRIPT=") ||
		!strings.HasPrefix(env[len(want)+2], "_GEN_DEPLOY_SHA256=") {
		t.Errorf("child env keys = %v, want %v, the two files and then the deploy digest", envKeys(env), want)
	}
}

// envKeys is the names of the KEY=VALUE entries, for a failure message that must
// not show a value.
func envKeys(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		out = append(out, k)
	}
	return out
}

// TestDeployDockerSeamKeepsFileTextOutOfEveryPrintedPlace is the leak check for
// the generated files, the status account's password above all (application.yml
// holds it as a literal): its real value reaches the compose child's environment
// and nowhere else -- not the compose document on stdin, not an argument, not
// the line `runner.Echo` prints for that very command, not the deploy's own
// output -- and it is in the deploy digest's input, so a changed file is noticed.
func TestDeployDockerSeamKeepsFileTextOutOfEveryPrintedPlace(t *testing.T) {
	f := newFake()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)
	var code int
	out := capturetest.Stderr(t, func() {
		code = dispatch([]string{"deploy", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, testApp(f))
	})
	if code != 0 || len(f.Calls()) != 3 {
		t.Fatalf("exit=%d, calls=%d\n%s", code, len(f.Calls()), out)
	}
	up := f.Calls()[2]
	yml, ok := envValue(up.Env, dockergen.AppYAMLVar)
	if !ok {
		t.Fatalf("the child env lacks %s: %v", dockergen.AppYAMLVar, envKeys(up.Env))
	}
	m := regexp.MustCompile(`name: ` + spec.StatusUserName + `\n\s+password: (\S+)\n`).FindStringSubmatch(yml)
	if m == nil {
		t.Fatalf("application.yml in the child env holds no password for %s", spec.StatusUserName)
	}
	password := m[1]
	var echoed strings.Builder
	cmd := gdurunner.Cmd{Argv: up.Argv, Stdin: up.Stdin, Env: up.Env}
	if err := (gdurunner.Echo{W: &echoed}).Run(context.Background(), cmd, nil, nil); err != nil {
		t.Fatal(err)
	}
	for place, text := range map[string]string{
		"the compose document": string(up.Stdin), "the arguments": strings.Join(up.Argv, " "), "the echoed command": echoed.String(),
		"the deploy's output": out,
	} {
		if strings.Contains(text, password) {
			t.Errorf("the status password is in %s", place)
		}
	}
	if !strings.Contains(echoed.String(), dockergen.AppYAMLVar+"=***") {
		t.Errorf("the echoed command should name %s with its value masked: %s", dockergen.AppYAMLVar, echoed.String())
	}
	// The digest covers the files: a different application.yml changes it.
	digest, _ := envValue(up.Env, dockergen.DeployDigestVar)
	rest := up.Env[:len(up.Env)-1]
	changed := append([]string(nil), rest...)
	for i, kv := range changed {
		if strings.HasPrefix(kv, dockergen.AppYAMLVar+"=") {
			changed[i] += "x"
		}
	}
	if containercli.ComposeDigest([]byte(string(up.Stdin)), changed) == digest {
		t.Error("the deploy digest does not change with application.yml")
	}
}

// TestDeployDockerWarnsAboutMountsTheConnectorCannotRead pins the deploy-time
// readability check on docker: a 0600 truststore and a 0600 jar under libs.dir,
// owned by a uid and gid other than the runAs ones, are each named on stderr
// with their mode, and the deploy still goes ahead. Linux only: elsewhere Docker
// Desktop's file sharing does not carry the host's modes into the container, so
// nothing is checked.
func TestDeployDockerWarnsAboutMountsTheConnectorCannotRead(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the mount check runs on Linux only")
	}
	f := newFake()
	dir := t.TempDir()
	libs := filepath.Join(dir, "libs")
	for _, d := range []string{filepath.Join(dir, "certs"), libs} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(d, 0o755); err != nil { // umask aside
			t.Fatal(err)
		}
	}
	truststore := filepath.Join(dir, "certs", "truststore.jks")
	// A real store its password opens, since deploy opens it before the
	// digest; the mode is what this test is about.
	filetest.Write(t, filepath.Join(dir, "certs"), "truststore.jks", string(certfixture.TrustStorePKCS12(t, "ts", certfixture.CA(t, "Root"))))
	if err := os.Chmod(truststore, 0o600); err != nil {
		t.Fatal(err)
	}
	jar := filepath.Join(libs, "com.ibm.mq.jakarta.client.jar")
	writeMode(t, jar, 0o600)
	runAs := fmt.Sprintf("%d:%d", os.Getuid()+1, os.Getgid()+1)
	filetest.Write(t, dir, "env.yaml", sharedEnv+`
tls:
  stores:
    ts:
      existing:
        pkcs12: `+filepath.ToSlash(truststore)+`
      password: ts
`+dockerEnv+"  libs:\n    dir: "+filepath.ToSlash(libs)+"\n  runAs: \""+runAs+"\"\n")
	filetest.Write(t, dir, "10.yaml", tlsWF)

	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"deploy", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, testApp(f))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want the deploy to go ahead:\n%s", code, stderr)
	}
	for _, want := range []string{
		"[warn] docker mounts tls.stores.ts.existing.pkcs12 " + truststore + " (mode 0600) is not readable by the connector, which runs as " + runAs,
		"[warn] docker mounts libs.dir jar " + jar + " (mode 0600) is not readable by the connector, which runs as " + runAs,
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr should carry %q, got:\n%s", want, stderr)
		}
	}
	if len(f.Calls()) != 3 {
		t.Errorf("want the preflight, the running probe and the up call, got %+v", f.Calls())
	}
}

func TestRemoveDockerSeam(t *testing.T) {
	f := newRemoveFake()
	// remove asks before it tears down; this test is about the argv that
	// follows, so it answers yes. The prompt itself is covered in section g.
	a := testApp(nil)
	withPrompter(&a, true, "y\n")
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)

	if code := dispatch([]string{"remove", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f)); code != 0 {
		t.Fatalf("exit=%d", code)
	}
	wantCalls := [][]string{
		{"docker", "info"},
		{"docker", "compose", "-f", "-", "-p", spec.DefaultComposeProject, "--project-directory", dir, "down"},
		{"docker", "container", "inspect", "solmq-conn"}, // is the container gone
	}
	if len(f.Calls()) != len(wantCalls) {
		t.Fatalf("calls = %+v, want %v", f.Calls(), wantCalls)
	}
	for i, w := range wantCalls {
		if !reflect.DeepEqual(f.Calls()[i].Argv, w) {
			t.Errorf("call %d argv = %v, want %v", i, f.Calls()[i].Argv, w)
		}
	}
	// down reads the file the module's compose.Teardown renders -- the project and
	// the service alone -- and the child gets no environment: nothing is rendered
	// and no credential resolved.
	teardown, terr := compose.Teardown(spec.DefaultComposeProject, "solmq-conn")
	if terr != nil {
		t.Fatal(terr)
	}
	if down := f.Calls()[1]; string(down.Stdin) != string(teardown) || len(down.Env) != 0 {
		t.Errorf("down read %q with env %v, want %q and no environment", string(down.Stdin), down.Env, teardown)
	}
	for _, w := range []string{"solmq-conn", spec.DefaultComposeProject} {
		if !strings.Contains(string(f.Calls()[1].Stdin), w) {
			t.Errorf("the teardown file should name %q, got:\n%s", w, string(f.Calls()[1].Stdin))
		}
	}
}

func TestDeployPodmanSeamWritesUnitsAndStarts(t *testing.T) {
	f := newFake()
	a := testApp(nil)
	quadletDir := podmanQuadletHome(t, &a)
	dir := t.TempDir()
	// A binary truststore -- a real PKCS12, which deploy opens with its
	// password before loading it -- to show the bytes reach podman unchanged.
	truststore := string(certfixture.TrustStorePKCS12(t, "ts", certfixture.CA(t, "Root")))
	if err := os.MkdirAll(filepath.Join(dir, "certs"), 0o755); err != nil {
		t.Fatal(err)
	}
	filetest.Write(t, filepath.Join(dir, "certs"), "truststore.p12", truststore)
	filetest.Write(t, dir, "env.yaml", sharedEnv+`
tls:
  stores:
    ts:
      existing:
        pkcs12: ./certs/truststore.p12
      password: ts
`+podmanEnv())
	filetest.Write(t, dir, "10.yaml", tlsWF)
	// The unit an earlier deploy left, mounting a store this spec no longer
	// selects: deploy reads it before replacing it and deletes that secret.
	if err := os.MkdirAll(quadletDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// An older deploy left it 0644; the install replaces it by rename, so the new unit is 0600.
	filetest.Write(t, quadletDir, "solmq-conn.container", "[Container]\nSecret=solmq-conn-tls-old-ca,type=mount,target=/app/external/classpath/truststores/old-ca\n")
	if err := os.Chmod(filepath.Join(quadletDir, "solmq-conn.container"), 0o644); err != nil {
		t.Fatal(err)
	}

	if code := dispatch([]string{"deploy", "--platform", "podman", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f)); code != 0 {
		t.Fatalf("exit=%d", code)
	}
	// The unit is the one file deploy writes, to the quadlet dir the invoking
	// user resolves to, at quadlet.FileMode (0600) over the 0644 unit that was there.
	unit := filepath.Join(quadletDir, "solmq-conn.container")
	if _, err := os.Stat(unit); err != nil {
		t.Fatalf("unit not written to %s: %v", quadletDir, err)
	}
	// AssertMode skips Windows, where perms are not faithfully reproduced on the CI runner.
	filetest.AssertMode(t, unit, quadlet.FileMode)
	if ents, _ := os.ReadDir(quadletDir); len(ents) != 1 {
		t.Errorf("the quadlet dir should hold only the unit, got %d entries", len(ents))
	}
	// tlsWF's five credentials (mq user/password, the ts store's literal
	// password, solace client-username/client-password), then
	// application.yml, the ts store and the status script. Call 0 is the read-only
	// preflight probe. Then the version is read BEFORE anything is compared; the
	// fake answers every call with "out", which is not a version (so no value is
	// read back and every secret counts as changed) and not a running state (so
	// the unit is started); the unit's `is-active` follows. Only then is each
	// secret stored (below podman 4.7, `secret rm --ignore` and `secret create`
	// with the instance's ownership labels) AFTER the unit is written, loaded and its
	// program checked, and BEFORE the start: the unit being started references these
	// secrets by name, so they must already exist.
	// What the previous unit mounted and this one does not (the old-ca store) is
	// deleted in one call, then the file secret this spec does not mount (no syslog)
	// in another.
	names := []string{
		"solmq-conn-_GEN_MQ_CONN_1_USER", "solmq-conn-_GEN_MQ_CONN_1_PASSWORD", "solmq-conn-_GEN_TLS_TS_PASSWORD",
		"solmq-conn-_GEN_SOL_CONN_1_CLIENT_USERNAME", "solmq-conn-_GEN_SOL_CONN_1_CLIENT_PASSWORD",
		"solmq-conn-application.yml", "solmq-conn-tls-ts", "solmq-conn-status-script",
	}
	create := []string{"podman", "secret", "create"}
	for _, l := range spec.Owner("solmq-conn", "").Labels() {
		create = append(create, "--label", l.Key+"="+l.Value)
	}
	wantCalls := [][]string{
		{"podman", "info"},
		{"podman", "version", "--format", "{{.Client.Version}}"},
		{"systemctl", "--user", "is-active", "solmq-conn.service"},
		// The unit is written first, loaded, and the program it runs read back and held
		// to podman.cli before a secret is created.
		{"systemctl", "--user", "daemon-reload"},
		{"systemctl", "--user", "show", "solmq-conn.service", "-p", "ExecStart"},
	}
	first := len(wantCalls)
	for _, n := range names {
		wantCalls = append(wantCalls, []string{"podman", "secret", "rm", "--ignore", n}, append(append([]string(nil), create...), n, "-"))
	}
	wantCalls = append(wantCalls,
		[]string{"podman", "secret", "rm", "--ignore", "solmq-conn-tls-old-ca"},
		[]string{"podman", "secret", "rm", "--ignore", "solmq-conn-logback-spring.xml"},
		[]string{"systemctl", "--user", "start", "solmq-conn.service"},
	)
	if len(f.Calls()) != len(wantCalls) {
		t.Fatalf("want %d runner calls, got %+v", len(wantCalls), f.Calls())
	}
	for i, w := range wantCalls {
		if !reflect.DeepEqual(f.Calls()[i].Argv, w) {
			t.Errorf("call %d argv = %v, want %v", i, f.Calls()[i].Argv, w)
		}
	}
	// The values travel on stdin, never argv: the rendered application.yml, and
	// the truststore byte for byte.
	if app := string(f.Calls()[first+2*5+1].Stdin); !strings.Contains(app, "solace:") || !strings.Contains(app, "conn-name: mqhost(1414)") {
		t.Errorf("application.yml secret should carry the rendered document, got %q", app)
	}
	if got := string(f.Calls()[first+2*6+1].Stdin); got != truststore {
		t.Errorf("truststore secret = %q, want the file's bytes %q", got, truststore)
	}
}

// TestDeployPodmanRemovesACredentialSecretTheNewUnitDropped pins that a redeploy
// removes every secret the previous unit mounted and the new one does not, a
// credential's included (the store-prefix filter of earlier releases missed it).
func TestDeployPodmanRemovesACredentialSecretTheNewUnitDropped(t *testing.T) {
	f := newFake()
	a := testApp(nil)
	quadletDir := podmanQuadletHome(t, &a)
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+podmanEnv())
	filetest.Write(t, dir, "10.yaml", validWF)
	if err := os.MkdirAll(quadletDir, 0o755); err != nil {
		t.Fatal(err)
	}
	filetest.Write(t, quadletDir, "solmq-conn.container", "[Container]\n"+
		"Secret=solmq-conn-_GEN_MQ_CONN_9_PASSWORD,type=mount,target=/run/secrets/x\n")
	if code := dispatch([]string{"deploy", "--platform", "podman", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f)); code != 0 {
		t.Fatalf("exit=%d", code)
	}
	want := []string{"podman", "secret", "rm", "--ignore", "solmq-conn-_GEN_MQ_CONN_9_PASSWORD"}
	n := 0
	for _, c := range f.Calls() {
		if reflect.DeepEqual(c.Argv, want) {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the dropped credential secret is removed once by %v, got %d in %+v", want, n, f.Calls())
	}
}

// TestDeployPodmanRootlessWarnsAboutAnUnlistableLibsDir pins the deploy-time
// check on rootless podman: the default runAs 1000:0 maps to no host uid and
// to the invoking user's own group, so a libs.dir only its owner may enter
// (0700) is named on stderr with the remedy, and the deploy still goes ahead.
// Linux only, like the docker check.
func TestDeployPodmanRootlessWarnsAboutAnUnlistableLibsDir(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the mount check runs on Linux only")
	}
	f := newFake()
	a := testApp(nil)
	podmanQuadletHome(t, &a) // an ordinary user, so this deploy is rootless
	dir := t.TempDir()
	libs := filepath.Join(dir, "libs")
	if err := os.Mkdir(libs, 0o700); err != nil {
		t.Fatal(err)
	}
	filetest.Write(t, dir, "env.yaml", sharedEnv+podmanEnv()+"  libs:\n    dir: "+filepath.ToSlash(libs)+"\n")
	filetest.Write(t, dir, "10.yaml", validWF)

	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"deploy", "--platform", "podman", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want the deploy to go ahead:\n%s", code, stderr)
	}
	want := "[warn] podman mounts libs.dir " + libs + " (mode 0700) is not readable by the connector, which runs as 1000:0 with no capability to bypass file permissions: it would start and then fail when it needs it. Make it listable: chmod o+rx, or give it to group " + fmt.Sprint(os.Getgid()) + " with g+rx -- or change podman.runAs"
	if !strings.Contains(stderr, want) {
		t.Errorf("stderr should carry %q, got:\n%s", want, stderr)
	}
}

func TestRemovePodmanSeamStopsRemovesReloads(t *testing.T) {
	f := newRemoveFake()
	a := testApp(nil)
	quadletDir := podmanQuadletHome(t, &a)
	dir := t.TempDir()
	// remove asks before it tears down; this test is about the argv that
	// follows, so it answers yes. The prompt itself is covered in section g.
	withPrompter(&a, true, "y\n")
	filetest.Write(t, dir, "env.yaml", sharedEnv+podmanEnv())
	filetest.Write(t, dir, "10.yaml", validWF)
	// Pre-seed the unit a deploy would have written. The quadlet dir is under a
	// redirected HOME that does not exist yet, and filetest.Write does not create
	// parents -- deploy gets that for free from atomicfile.Install's MkdirAll. It
	// mounts the credentials of an earlier config, a store this spec no longer
	// names, a secret not named after the container and one name that is not a
	// safe argv token.
	if err := os.MkdirAll(quadletDir, 0o755); err != nil {
		t.Fatal(err)
	}
	filetest.Write(t, quadletDir, "solmq-conn.container", `[Container]
Secret=solmq-conn-_GEN_MQ_CONN_1_USER,type=mount,target=/app/external/var/secrets/_GEN_MQ_CONN_1_USER
Secret=solmq-conn-_GEN_MQ_CONN_1_PASSWORD,type=mount,target=/app/external/var/secrets/_GEN_MQ_CONN_1_PASSWORD
Secret=solmq-conn-_GEN_SOL_CONN_1_CLIENT_USERNAME,type=mount,target=/app/external/var/secrets/_GEN_SOL_CONN_1_CLIENT_USERNAME
Secret=solmq-conn-_GEN_SOL_CONN_1_CLIENT_PASSWORD,type=mount,target=/app/external/var/secrets/_GEN_SOL_CONN_1_CLIENT_PASSWORD
Secret=solmq-conn-application.yml,type=mount,target=/app/external/spring/config/application.yml
Secret=solmq-conn-tls-old-ca,type=mount,target=/app/external/classpath/truststores/old-ca
Secret=solmq-conn-status-script,type=mount,target=/app/external/.status-script
Secret=billing-db-password,type=mount,target=/app/external/var/secrets/billing
Secret=solmq-conn-bad;rm,type=mount,target=/app/external/var/secrets/bad
`)

	if code := dispatch([]string{"remove", "--platform", "podman", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f)); code != 0 {
		t.Fatalf("exit=%d", code)
	}
	// Secrets are removed from podman's store only AFTER the unit is stopped and
	// the generator reloaded, mirroring deploy's create-before-start ordering in
	// reverse: a failure removing them still surfaces (see remove.go's
	// removePodman), but the units referencing them are gone first. They are
	// found by name alone (gen.PodmanRemoveSecrets): those env.yaml names -- here
	// the two document secrets deploy always loads, since it states no
	// credential, syslog or store -- then every secret the deployed unit mounts
	// that is named after the container, in the unit's order, each once. The
	// workflow's credentials are known only from the unit. Call 0 is the
	// read-only preflight probe, which runs before any of that; the unit's load
	// state is read before it is stopped, and the engine says the container is
	// gone before a secret is removed.
	wantCalls := [][]string{
		{"podman", "info"},
		{"systemctl", "--user", "show", "solmq-conn.service", "-p", "LoadState"},
		{"systemctl", "--user", "stop", "solmq-conn.service"},
		{"systemctl", "--user", "daemon-reload"},
		{"podman", "container", "inspect", "solmq-conn"},
		{"podman", "secret", "rm", "--ignore",
			"solmq-conn-application.yml", "solmq-conn-status-script",
			"solmq-conn-_GEN_MQ_CONN_1_USER", "solmq-conn-_GEN_MQ_CONN_1_PASSWORD",
			"solmq-conn-_GEN_SOL_CONN_1_CLIENT_USERNAME", "solmq-conn-_GEN_SOL_CONN_1_CLIENT_PASSWORD",
			"solmq-conn-tls-old-ca"},
	}
	if len(f.Calls()) != len(wantCalls) {
		t.Fatalf("want %d runner calls, got %+v", len(wantCalls), f.Calls())
	}
	for i, w := range wantCalls {
		if !reflect.DeepEqual(f.Calls()[i].Argv, w) {
			t.Errorf("call %d argv = %v, want %v", i, f.Calls()[i].Argv, w)
		}
	}
	if _, err := os.Stat(filepath.Join(quadletDir, "solmq-conn.container")); !os.IsNotExist(err) {
		t.Errorf("the unit should be removed by the remove verb")
	}
}

// ---- j) the cli keys and the removed command flags -----------------------------

// TestCommandFlagsAreGone pins the removal of --allow-command and --command from every
// verb. Which program a client runs is the cli keys' business now, checked by the
// module's client (any one program, never an escalation wrapper), so neither flag
// exists: passing one is an unknown flag, a usage error (exit 2) before anything is
// read or run.
func TestCommandFlagsAreGone(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)
	filetest.Write(t, dir, "10.yaml", validWF)
	envPath := filepath.Join(dir, "env.yaml")

	for _, verb := range [][]string{
		{"deploy"}, {"remove"}, {"start"}, {"stop"}, {"restart"}, {"status", "container"}, {"logs"}, {"cli"},
		{"generate", "config"}, {"validate"},
	} {
		for _, flagName := range []string{"--allow-command", "--command"} {
			args := append(append([]string(nil), verb...), "--platform", "kubernetes", "-e", envPath, flagName, "lima")
			t.Run(strings.Join(verb, " ")+" "+flagName, func(t *testing.T) {
				f := newFake()
				var code int
				stderr := capturetest.Stderr(t, func() { code = dispatch(args, testApp(f)) })
				if code != 2 {
					t.Errorf("%v: exit=%d, want 2 (the flag is not defined on any verb)", args, code)
				}
				if !strings.Contains(stderr, "not defined") {
					t.Errorf("%v: stderr should say the flag is not defined, got:\n%s", args, stderr)
				}
				if len(f.Calls()) != 0 {
					t.Errorf("%v: runner must not be invoked, got %d calls", args, len(f.Calls()))
				}
			})
		}
	}
}

// TestCliKeysRefuseEscalatorsAndMultiWordCommands pins what the cli keys no longer allow
// and still must not: an env file whose docker.cli is `sudo docker` is refused at deploy by
// the module's check of docker.cli, and at restart -- which reads env.yaml without
// validating it -- by the module's client, which names a wrapper and the supported
// alternative, or says the value is not one word. Every case exits 2 with the runner never
// reached. The only supported way to run elevated is `sudo solmq-conn-util`.
func TestCliKeysRefuseEscalatorsAndMultiWordCommands(t *testing.T) {
	for _, c := range []struct {
		verb, cli string
		want      []string
	}{
		{"deploy", "sudo docker", []string{"docker.cli"}},
		{"restart", "sudo docker", []string{"Config.CLI is not one word"}},
		{"restart", "sudo", []string{"Config.CLI is a privilege-escalation wrapper", "run the tool itself under it instead"}},
		{"restart", "/usr/bin/Doas.EXE", []string{"privilege-escalation wrapper"}},
		{"restart", "lima nerdctl", []string{"Config.CLI is not one word"}},
	} {
		t.Run(c.verb+" "+c.cli, func(t *testing.T) {
			dir := t.TempDir()
			filetest.Write(t, dir, "env.yaml", sharedEnv+strings.Replace(dockerEnv, "cli: docker", "cli: "+c.cli, 1))
			filetest.Write(t, dir, "10.yaml", validWF)
			f := newFake()
			args := []string{c.verb, "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}
			var code int
			stderr := capturetest.Stderr(t, func() { code = dispatch(args, testApp(f)) })
			if code != 2 {
				t.Errorf("%v: exit=%d, want 2", args, code)
			}
			for _, want := range c.want {
				if !strings.Contains(stderr, want) {
					t.Errorf("%v: stderr should carry %q, got:\n%s", args, want, stderr)
				}
			}
			if len(f.Calls()) != 0 {
				t.Errorf("%v: runner must not be invoked, got %d calls", args, len(f.Calls()))
			}
		})
	}
}

// TestCliKeysTakeAnyProgramAndSayWhich pins the opposite of the removed allow-list: a cli
// key may name any one program, by a bare name or an absolute path, and the tool says once
// per run which one runs in place of the standard (noteClients). The standard names say
// nothing, and the deploy runs the named program.
func TestCliKeysTakeAnyProgramAndSayWhich(t *testing.T) {
	for _, c := range []struct {
		platform, section, cli string
		note                   string // "" for none
	}{
		{"kubernetes", kubeEnv, "kubectl", ""},
		{"kubernetes", kubeEnv, "oc", ""},
		{"kubernetes", kubeEnv, "/opt/bin/kubectl", "[info] kubernetes.cli: running /opt/bin/kubectl in place of kubectl"},
		{"kubernetes", kubeEnv, "microk8s-kubectl", "[info] kubernetes.cli: running microk8s-kubectl in place of kubectl"},
		{"docker", dockerEnv, "docker", ""},
		{"docker", dockerEnv, "/opt/bin/nerdctl", "[info] docker.cli: running /opt/bin/nerdctl in place of docker"},
		{"podman", podmanEnv(), "podman", ""},
		{"podman", podmanEnv(), "/opt/bin/podman-remote", "[info] podman.cli: running /opt/bin/podman-remote in place of podman"},
	} {
		t.Run(c.platform+" "+c.cli, func(t *testing.T) {
			section := c.section
			if strings.Contains(section, "cli: ") {
				section = strings.Replace(section, "cli: "+map[string]string{"kubernetes": "kubectl", "docker": "docker"}[c.platform], "cli: "+c.cli, 1)
			} else {
				section = strings.Replace(section, "podman:\n", "podman:\n  cli: "+c.cli+"\n", 1)
			}
			a := testApp(nil)
			if c.platform == "podman" {
				podmanQuadletHome(t, &a)
			}
			f := newFake()
			dir := t.TempDir()
			filetest.Write(t, dir, "env.yaml", sharedEnv+section)
			filetest.Write(t, dir, "10.yaml", validWF)
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{"deploy", "--platform", c.platform, "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
			})
			if code != 0 {
				t.Fatalf("exit=%d, want 0\n%s", code, stderr)
			}
			if n := strings.Count(stderr, "[info] "); c.note == "" && n != 0 || c.note != "" && strings.Count(stderr, c.note+"\n") != 1 {
				t.Errorf("want %q said once (none when empty), got:\n%s", c.note, stderr)
			}
			if len(f.Calls()) == 0 || f.Calls()[0].Name() != c.cli {
				t.Errorf("the first command should run %q, got %+v", c.cli, f.Calls())
			}
		})
	}
}

// TestClientNoticesNameEachKeyOfThePlatform covers clientNotices directly, including the
// platform with no section and the nil env, which say nothing.
func TestClientNoticesNameEachKeyOfThePlatform(t *testing.T) {
	k := &spec.Kubernetes{}
	k.CLI = "/opt/bin/oc-wrapper"
	d := &spec.Docker{}
	d.CLI = "/opt/bin/nerdctl"
	p := &spec.Podman{}
	p.CLI = "/opt/bin/podman-remote"
	e := &spec.Env{Kubernetes: k, Docker: d, Podman: p}
	for _, c := range []struct {
		platform string
		env      *spec.Env
		want     []string
	}{
		{validate.PlatformKubernetes, e, []string{"kubernetes.cli: running /opt/bin/oc-wrapper in place of kubectl"}},
		{validate.PlatformDocker, e, []string{"docker.cli: running /opt/bin/nerdctl in place of docker"}},
		{validate.PlatformPodman, e, []string{"podman.cli: running /opt/bin/podman-remote in place of podman"}},
		{validate.PlatformPodman, &spec.Env{}, nil},
		{validate.PlatformKubernetes, nil, nil},
		{"config", e, nil},
	} {
		if got := clientNotices(c.platform, c.env); !reflect.DeepEqual(got, c.want) {
			t.Errorf("clientNotices(%s) = %v, want %v", c.platform, got, c.want)
		}
	}
}

// ---- k) preflight ordering -----------------------------------------------------
//
// These pin preflight's placement (main.go): after generate/validate, before any
// file write or mutating exec. A failing probe must stop the action with
// nothing written to disk and nothing beyond the probe itself reaching the
// runner.

func TestDeployKubernetesPreflightFailureStopsBeforeApply(t *testing.T) {
	f := failingFake(fmt.Errorf("not logged in"), 0)
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)
	filetest.Write(t, dir, "10.yaml", validWF)

	if code := dispatch([]string{"deploy", "--platform", "kubernetes", "-e", filepath.Join(dir, "env.yaml")}, testApp(f)); code != 1 {
		t.Fatalf("exit=%d, want 1", code)
	}
	if len(f.Calls()) != 1 {
		t.Fatalf("want exactly 1 runner call (the preflight probe), got %d: %+v", len(f.Calls()), f.Calls())
	}
	want := []string{"kubectl", "auth", "can-i", "create", "deployments", "-n", "solace-connectors"}
	if !reflect.DeepEqual(f.Calls()[0].Argv, want) {
		t.Errorf("preflight argv = %v, want %v", f.Calls()[0].Argv, want)
	}
}

func TestDeployDockerPreflightFailureStopsBeforeWrite(t *testing.T) {
	f := failingFake(fmt.Errorf("daemon unreachable"), 0)
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)

	if code := dispatch([]string{"deploy", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, testApp(f)); code != 1 {
		t.Fatalf("exit=%d, want 1", code)
	}
	compose := filepath.Join(dir, "docker-compose.yml")
	if _, err := os.Stat(compose); !os.IsNotExist(err) {
		t.Errorf("compose file must not be written when preflight fails, stat err=%v", err)
	}
	if len(f.Calls()) != 1 {
		t.Fatalf("want exactly 1 runner call (the preflight probe), got %d: %+v", len(f.Calls()), f.Calls())
	}
	if want := []string{"docker", "info"}; !reflect.DeepEqual(f.Calls()[0].Argv, want) {
		t.Errorf("preflight argv = %v, want %v", f.Calls()[0].Argv, want)
	}
}

func TestDeployPodmanPreflightFailureStopsBeforeWrite(t *testing.T) {
	f := failingFake(fmt.Errorf("podman unreachable"), 0)
	a := testApp(nil)
	quadletDir := podmanQuadletHome(t, &a)
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+podmanEnv())
	filetest.Write(t, dir, "10.yaml", validWF)

	if code := dispatch([]string{"deploy", "--platform", "podman", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f)); code != 1 {
		t.Fatalf("exit=%d, want 1", code)
	}
	// The unit is the one file deploy writes, and preflight runs before it.
	if _, err := os.Stat(filepath.Join(quadletDir, "solmq-conn.container")); !os.IsNotExist(err) {
		t.Errorf("the unit must not be written when preflight fails")
	}
	if len(f.Calls()) != 1 {
		t.Fatalf("want exactly 1 runner call (the preflight probe), got %d: %+v", len(f.Calls()), f.Calls())
	}
	if want := []string{"podman", "info"}; !reflect.DeepEqual(f.Calls()[0].Argv, want) {
		t.Errorf("preflight argv = %v, want %v", f.Calls()[0].Argv, want)
	}
}

// ---- l) --platform resolution ----------------------------------------------------
//
// These pin resolvePlatform's shared order (platformResolutionDetail in
// commands.go): --platform, then single-section inference, then an
// interactive menu, then a loud error -- shared by generate/deploy/remove
// (status has its own matrix further down, since it also has the
// explicit-target exception).

// TestPlatformFlagHitOverridesInference asserts --platform wins even when a
// different section could have been inferred (kubernetes is also present).
func TestPlatformFlagHitOverridesInference(t *testing.T) {
	f := newFake()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)

	if code := dispatch([]string{"deploy", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, testApp(f)); code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if want := []string{"docker", "info"}; len(f.Calls()) == 0 || !reflect.DeepEqual(f.Calls()[0].Argv, want) {
		t.Errorf("explicit --platform docker should be used even though kubernetes is also present, got %+v", f.Calls())
	}
}

// TestPlatformAliasesResolveToCanonical asserts each short --platform spelling
// selects the same platform as its canonical name. Resolution happens before
// validation and before the section lookup, so an alias works anywhere the full
// name does. The assertion is on the binary the run reaches for rather than the
// whole argv: which platform got selected is the claim, and the exact preflight
// arguments are pinned by the per-platform deploy tests already.
func TestPlatformAliasesResolveToCanonical(t *testing.T) {
	for _, c := range []struct{ alias, wantBinary string }{
		{alias: "kube", wantBinary: "kubectl"},
		{alias: "dk", wantBinary: "docker"},
		{alias: "pm", wantBinary: "podman"},
	} {
		t.Run(c.alias, func(t *testing.T) {
			a := testApp(nil)
			if c.wantBinary == "podman" {
				// A podman deploy writes its unit to the invoking user's quadlet
				// directory, so it is redirected like every other podman deploy
				// test -- or this one would install a fixture unit for real.
				podmanQuadletHome(t, &a)
			}
			f := newFake()
			dir := t.TempDir()
			filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv+dockerEnv+podmanEnv())
			filetest.Write(t, dir, "10.yaml", validWF)

			if code := dispatch([]string{"deploy", "--platform", c.alias, "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f)); code != 0 {
				t.Fatalf("--platform %s: exit=%d, want 0", c.alias, code)
			}
			if len(f.Calls()) == 0 {
				t.Fatalf("--platform %s reached no command", c.alias)
			}
			if got := f.Calls()[0].Name(); got != c.wantBinary {
				t.Errorf("--platform %s reached %q, want %q", c.alias, got, c.wantBinary)
			}
		})
	}
}

// TestPlatformAliasMissingSectionNamesCanonicalSection asserts the alias is
// resolved before the section check, so the error tells the operator which
// section: key to add rather than echoing the alias they typed.
func TestPlatformAliasMissingSectionNamesCanonicalSection(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	f := newFake()
	stderr := capturetest.Stderr(t, func() {
		code := dispatch([]string{"deploy", "--platform", "kube", "-e", filepath.Join(dir, "env.yaml")}, testApp(f))
		if code != 2 {
			t.Fatalf("exit=%d, want 2", code)
		}
	})
	if !strings.Contains(stderr, "kubernetes") {
		t.Errorf("error should name the kubernetes section, not just the alias, got:\n%s", stderr)
	}
	if len(f.Calls()) != 0 {
		t.Errorf("runner must not be invoked, got %d calls", len(f.Calls()))
	}
}

// TestPlatformUnknownValueListsEverySpelling asserts a bogus --platform value
// is rejected with all accepted spellings, canonical and short, so the operator
// can see the alias set without reaching for the docs.
func TestPlatformUnknownValueListsEverySpelling(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	f := newFake()
	stderr := capturetest.Stderr(t, func() {
		code := dispatch([]string{"deploy", "--platform", "k8s", "-e", filepath.Join(dir, "env.yaml")}, testApp(f))
		if code != 2 {
			t.Fatalf("exit=%d, want 2", code)
		}
	})
	for _, want := range []string{"kubernetes", "docker", "podman", "kube", "dk", "pm"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("rejection should list %q, got:\n%s", want, stderr)
		}
	}
	if len(f.Calls()) != 0 {
		t.Errorf("runner must not be invoked, got %d calls", len(f.Calls()))
	}
}

// TestPlatformSpellingsAreDeterministic pins the ordering contract behind the
// rejection message: platformSpellings is built from an ordered slice, not from
// map iteration, so the message cannot vary between runs.
func TestPlatformSpellingsAreDeterministic(t *testing.T) {
	first := platformSpellings()
	for i := 0; i < 20; i++ {
		if got := platformSpellings(); !reflect.DeepEqual(got, first) {
			t.Fatalf("platformSpellings varies between calls: %v then %v", first, got)
		}
	}
	// Canonical names lead, so the message reads as names-then-shorthand.
	for i, want := range platformNames {
		if first[i] != want {
			t.Errorf("position %d = %q, want the canonical %q first", i, first[i], want)
		}
	}
	if len(first) != len(platformNames)+len(platformAliasList) {
		t.Errorf("spellings = %v, want every canonical name plus every alias", first)
	}
}

// TestPlatformAliasesCoverEveryPlatformExactlyOnce guards the table itself: an
// alias pointing at an unknown platform, or a duplicate alias, would silently
// misroute a --platform value.
func TestPlatformAliasesCoverEveryPlatformExactlyOnce(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range platformAliasList {
		if !contains(platformNames, e.Canonical) {
			t.Errorf("alias %q maps to %q, which is not a platform", e.Alias, e.Canonical)
		}
		if seen[e.Alias] {
			t.Errorf("alias %q is declared twice", e.Alias)
		}
		seen[e.Alias] = true
		if contains(platformNames, e.Alias) {
			t.Errorf("alias %q collides with a canonical platform name", e.Alias)
		}
	}
	if got := platformAbbrev.Shorts(); len(got) != len(platformAliasList) {
		t.Errorf("platform set has %d short forms for %d declared aliases", len(got), len(platformAliasList))
	}
}

// TestAliasDeclarationsFollowTheSharedRules builds the real sets -- the verbs,
// each verb's targets and the platforms -- through the same builders the binary
// uses. abbrev.New panics on a declaration that breaks the shared rule (lower-case
// letters and digits, shorter than the word, unique, never a canonical name), so
// building them here is the check; the loop then pins that every declared alias
// expands to its canonical word.
func TestAliasDeclarationsFollowTheSharedRules(t *testing.T) {
	commands := newCommandAbbrev()
	for _, v := range cliVerbs {
		for _, a := range v.Aliases {
			if got, ok := commands.Expand(a); !ok || got != v.Name {
				t.Errorf("verb alias %q expands to %q (known=%v), want %q", a, got, ok, v.Name)
			}
		}
	}
	sets := newTargetAbbrev()
	for _, v := range cliVerbs {
		set, ok := sets[v.Name]
		if len(v.Targets) == 0 {
			if ok {
				t.Errorf("%s models no targets but has a target set", v.Name)
			}
			continue
		}
		if !ok {
			t.Errorf("%s models targets but has no target set", v.Name)
			continue
		}
		for _, tg := range v.Targets {
			for _, a := range tg.Aliases {
				if got, ok := set.Expand(a); !ok || got != tg.Name {
					t.Errorf("%s target alias %q expands to %q (known=%v), want %q", v.Name, a, got, ok, tg.Name)
				}
			}
		}
	}
	platforms := newPlatformAbbrev()
	for _, e := range platformAliasList {
		if got, ok := platforms.Expand(e.Alias); !ok || got != e.Canonical {
			t.Errorf("platform alias %q expands to %q (known=%v), want %q", e.Alias, got, ok, e.Canonical)
		}
	}
}

// TestPlatformFlagMissingSectionIsLoudError asserts a --platform value with no
// matching section in env.yaml fails loudly and names the sections that ARE
// present, before anything reaches the runner.
func TestPlatformFlagMissingSectionIsLoudError(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	f := newFake()
	stderr := capturetest.Stderr(t, func() {
		code := dispatch([]string{"deploy", "--platform", "kubernetes", "-e", filepath.Join(dir, "env.yaml")}, testApp(f))
		if code != 2 {
			t.Fatalf("exit=%d, want 2", code)
		}
	})
	if !strings.Contains(stderr, "kubernetes") || !strings.Contains(stderr, "docker") {
		t.Errorf("stderr should name both the requested and the present sections, got:\n%s", stderr)
	}
	if len(f.Calls()) != 0 {
		t.Errorf("runner must not be invoked, got %d calls", len(f.Calls()))
	}
}

// TestPlatformSingleSectionInferred asserts that with no --platform and
// exactly one section present, that section is used and echoed to stderr.
func TestPlatformSingleSectionInferred(t *testing.T) {
	f := newFake()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)
	filetest.Write(t, dir, "10.yaml", validWF)

	stderr := capturetest.Stderr(t, func() {
		code := dispatch([]string{"deploy", "-e", filepath.Join(dir, "env.yaml")}, testApp(f))
		if code != 0 {
			t.Fatalf("exit=%d, want 0", code)
		}
	})
	if !strings.Contains(stderr, "platform: kubernetes") {
		t.Errorf("stderr should echo the inferred platform, got:\n%s", stderr)
	}
	if len(f.Calls()) != kubeProbes+3 {
		t.Errorf("want %d runner calls (probes, namespace read, apply, rollout wait), got %d: %+v", kubeProbes+3, len(f.Calls()), f.Calls())
	}
}

// TestPlatformMenuOnMultipleSections asserts that with no --platform and more
// than one section present, the interactive menu (via the injected prompter
// seam) picks the platform.
func TestPlatformMenuOnMultipleSections(t *testing.T) {
	a := testApp(nil)
	withPrompter(&a, true, "2\n") // present order is [kubernetes, docker]; 2 = docker
	f := newFake()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)

	if code := dispatch([]string{"deploy", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f)); code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if want := []string{"docker", "info"}; len(f.Calls()) == 0 || !reflect.DeepEqual(f.Calls()[0].Argv, want) {
		t.Errorf("menu choice 2 should select docker, got %+v", f.Calls())
	}
}

// TestPlatformMenuNonTTYRefusesWithPlatformHint asserts the menu refuses to
// block when stdin is not a terminal, instead of hanging on a read that would
// never return, and that the resulting error points at --platform. The
// prompter is told it has no terminal rather than relying on whatever terminal
// state the test binary happened to inherit, so this cannot flake or block
// regardless of how the tests are invoked.
func TestPlatformMenuNonTTYRefusesWithPlatformHint(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv+dockerEnv)

	a := testApp(nil)
	withPrompter(&a, false, "")

	f := newFake()
	stderr := capturetest.Stderr(t, func() {
		code := dispatch([]string{"deploy", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
		if code != 2 {
			t.Fatalf("exit=%d, want 2", code)
		}
	})
	if !strings.Contains(stderr, "--platform") {
		t.Errorf("non-tty menu error should mention --platform, got:\n%s", stderr)
	}
	if len(f.Calls()) != 0 {
		t.Errorf("runner must not be invoked, got %d calls", len(f.Calls()))
	}
}

// TestPlatformZeroSectionsIsLoudError asserts that with no --platform and no
// section present at all, the error names all three section keys.
func TestPlatformZeroSectionsIsLoudError(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", bareEnv)
	f := newFake()
	stderr := capturetest.Stderr(t, func() {
		code := dispatch([]string{"deploy", "-e", filepath.Join(dir, "env.yaml")}, testApp(f))
		if code != 2 {
			t.Fatalf("exit=%d, want 2", code)
		}
	})
	for _, want := range []string{"kubernetes:", "docker:", "podman:"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr should name %q, got:\n%s", want, stderr)
		}
	}
	if len(f.Calls()) != 0 {
		t.Errorf("runner must not be invoked, got %d calls", len(f.Calls()))
	}
}

// TestOldPositionalFormsRejectedWithPlatformHint asserts the pre-rework
// positional grammar (deploy kubernetes, generate docker, ...) is now a usage
// error (exit 2) that points at --platform, rather than being resolved.
func TestOldPositionalFormsRejectedWithPlatformHint(t *testing.T) {
	cases := [][]string{
		{"deploy", "kubernetes"},
		{"remove", "docker"},
		{"generate", "podman"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := newFake()
			stderr := capturetest.Stderr(t, func() {
				code := dispatch(args, testApp(f))
				if code != 2 {
					t.Errorf("%v: exit=%d, want 2", args, code)
				}
			})
			if !strings.Contains(stderr, "--platform") {
				t.Errorf("%v: stderr should hint at --platform, got:\n%s", args, stderr)
			}
			if len(f.Calls()) != 0 {
				t.Errorf("%v: runner must not be invoked, got %d calls", args, len(f.Calls()))
			}
		})
	}
}

// ---- m) status ------------------------------------------------------------------
//
// status now answers two questions behind a target word, so these cases come in
// three groups: the word itself and the flag combinations that cannot mean
// anything (rejected before any query runs), the container view (engine facts,
// no exec into anything), and the application view (the in-container script,
// still through the probe/install/run dance).
//
// The engine queries are asserted by their argv and their COUNT: one call for
// many instances is the whole cost argument for collecting engine facts by
// default, and a regression to one call per instance would pass every content
// assertion while quietly multiplying the cost.

// podsJSON is the `kubectl get pods -o json` answer these cases work from: one
// running pod and one crash-looping pod of the same deployment.
const podsJSON = `{"items":[
	  {"metadata":{"name":"pod-a","namespace":"prod"},
	   "spec":{"nodeName":"node-a","containers":[{"name":"connector","image":"solace/x:2.14.1",
	     "readinessProbe":{"tcpSocket":{"port":8090}},
	     "resources":{"limits":{"cpu":"1","memory":"1Gi"}},
	     "volumeMounts":[{"name":"config","mountPath":"/app/external/spring/config/application.yml"}]}],
	   "volumes":[{"name":"config","configMap":{"name":"solmq-connector-config"}}]},
	   "status":{"phase":"Running","containerStatuses":[{"name":"connector","ready":true,"restartCount":0,
	     "image":"solace/x:2.14.1","imageID":"docker-pullable://solace/x@sha256:9f2a1c",
	     "state":{"running":{"startedAt":"2026-08-18T04:12:07Z"}}}]}},
	  {"metadata":{"name":"pod-b","namespace":"prod"},
	   "spec":{"containers":[{"name":"connector","image":"solace/x:2.14.1",
	     "readinessProbe":{"tcpSocket":{"port":8090}}}]},
	   "status":{"phase":"Running","startTime":"2026-08-18T04:11:05Z",
	    "containerStatuses":[{"name":"connector","ready":false,"restartCount":7,
	     "image":"solace/x:2.14.1",
	     "state":{"waiting":{"reason":"CrashLoopBackOff"}},
	     "lastState":{"terminated":{"exitCode":137,"reason":"OOMKilled"}}}]}}]}`

// onePodJSON is the same document narrowed to one healthy pod, for the cases
// that are about the application half rather than the table.
const onePodJSON = `{"items":[{"metadata":{"name":"pod-a"},
	  "spec":{"containers":[{"name":"connector","image":"solace/x:2.14.1"}]},
	  "status":{"phase":"Running","containerStatuses":[{"name":"connector","ready":true,"restartCount":0,
	    "image":"solace/x:2.14.1","state":{"running":{"startedAt":"2026-08-18T04:12:07Z"}}}]}}]}`

// dockerInspect is the `docker inspect` answer for one composed container.
const dockerInspect = `[{"Name":"/solmq-connector","State":{"Status":"running","StartedAt":"2026-08-18T04:12:07Z","Health":{"Status":"healthy"}},
  "RestartCount":0,"Config":{"Image":"solace/x:2.14.1","Labels":{"com.docker.compose.project":"eg"}},
  "HostConfig":{"NanoCpus":0,"Memory":0}}]`

const appReport = "leader-election mode: active_standby\nleader-election state: active\nhealth: UP\n"

// ---- the target word and the flag combinations that cannot mean anything ----

// TestStatusTargetWordIsRequired covers the deliberate breaking change: the two
// views answer different questions, so neither is a safe default and a bare
// `status` prints the verb's own usage instead of guessing.
func TestStatusTargetWordIsRequired(t *testing.T) {
	f := newFake()
	var code int
	stderr := capturetest.Stderr(t, func() { code = dispatch([]string{"status"}, testApp(f)) })
	if code != 2 {
		t.Errorf("exit=%d, want 2", code)
	}
	for _, want := range []string{"missing target", "container", "application", "all", "Targets:"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr should carry %q, got:\n%s", want, stderr)
		}
	}
	// The short spellings (cnt, app) are deliberately absent: aliases keep
	// working but are documented only in the markdown docs, and this page is
	// rendered by the same verbUsage the no-alias gate covers
	// (TestVerbUsagePages).
	for _, alias := range []string{" cnt ", " app "} {
		if strings.Contains(stderr, alias) {
			t.Errorf("the help page should not show alias %q, got:\n%s", strings.TrimSpace(alias), stderr)
		}
	}
	if len(f.Calls()) != 0 {
		t.Errorf("nothing must run, got %d calls", len(f.Calls()))
	}
}

func TestStatusUnknownAndExtraTargetWords(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"unknown word", []string{"status", "bogus"}, "unknown target"},
		{"a second word", []string{"status", "all", "extra"}, "unexpected argument"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake()
			var code int
			stderr := capturetest.Stderr(t, func() { code = dispatch(c.args, testApp(f)) })
			if code != 2 {
				t.Errorf("exit=%d, want 2", code)
			}
			if !strings.Contains(stderr, c.want) {
				t.Errorf("stderr should say %q, got:\n%s", c.want, stderr)
			}
			if len(f.Calls()) != 0 {
				t.Errorf("nothing must run, got %d calls", len(f.Calls()))
			}
		})
	}
}

// TestStatusTargetsMatchModel is the drift gate between the words the model
// documents, the constants the views switch on, and the bracket every usage
// line and doc renders. statusTargetArgBracket cannot be built from the model
// (cliVerbs' own initialiser uses it), so this is what keeps them in step.
func TestStatusTargetsMatchModel(t *testing.T) {
	modeled := targetNames("status")
	want := []string{statusTargetContainer, statusTargetApplication, statusTargetAll}
	if strings.Join(modeled, ",") != strings.Join(want, ",") {
		t.Errorf("modeled target words = %v, want %v", modeled, want)
	}
	if got := "<" + pipeList(modeled) + ">"; got != statusTargetArgBracket {
		t.Errorf("statusTargetArgBracket = %q, want %q", statusTargetArgBracket, got)
	}
	// Every word the views accept has to be a modeled word, and every modeled
	// word has to reach a view.
	for _, w := range modeled {
		if _, code := statusView([]string{w}, testApp(nil)); code != 0 {
			t.Errorf("modeled word %q does not resolve to a view", w)
		}
	}
}

func TestStatusTargetAliasesResolve(t *testing.T) {
	cases := []struct{ typed, want string }{
		{"cnt", statusTargetContainer},
		{"app", statusTargetApplication},
		{"container", statusTargetContainer},
		{"all", statusTargetAll},
		{"bogus", "bogus"}, // unknown words pass through for the caller to reject
	}
	for _, c := range cases {
		if got := resolveTarget("status", c.typed); got != c.want {
			t.Errorf("resolveTarget(%q) = %q, want %q", c.typed, got, c.want)
		}
	}
	// And an alias really drives the view: cnt runs the container half, which
	// never execs into anything.
	q := queueFake([]queuedResp{{podsJSON, nil}})
	var code int
	capturetest.Stdout(t, func() {
		code = dispatch([]string{"sts", "cnt", "--platform", "kubernetes", "--pod", "pod-a", "--pod", "pod-b"}, testApp(q))
	})
	if code != 1 {
		t.Fatalf("exit=%d, want 1 (pod-b is a crash loop, which needs a person)", code)
	}
	if len(q.Calls()) != 1 {
		t.Errorf("the container view should cost one get, got %d calls: %+v", len(q.Calls()), q.Calls())
	}
}

// TestStatusRejectsImpossibleFlagCombinations covers every combination that
// cannot mean anything. Each is refused before a single query runs, rather than
// being silently ignored -- an operator who typed --install on the container
// view expects it to do something.
func TestStatusRejectsImpossibleFlagCombinations(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"unknown output format", []string{"status", "all", "--output", "yaml"}, "unknown --output"},
		{"json and watch", []string{"status", "all", "--output", "json", "-w"}, "cannot be combined with --watch"},
		{"all with an explicit pod", []string{"status", "all", "--all", "--pod", "pod-a"}, "cannot be combined with --pod/--container"},
		{"all with an explicit container", []string{"status", "all", "--all", "--container", "c1"}, "cannot be combined with --pod/--container"},
		{"install on the container view", []string{"status", "container", "--install"}, "--install applies to the application"},
		{"user on the container view", []string{"status", "cnt", "--user", "ops"}, "--user applies to the application"},
		{"management port on the container view", []string{"status", "container", "--management-port", "9090"}, "--management-port applies to the application"},
		{"raw on the container view", []string{"status", "container", "--raw"}, "--raw applies to the application"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake()
			var code int
			stderr := capturetest.Stderr(t, func() { code = dispatch(c.args, testApp(f)) })
			if code != 2 {
				t.Errorf("exit=%d, want 2", code)
			}
			if !strings.Contains(stderr, c.want) {
				t.Errorf("stderr should explain the conflict (%q), got:\n%s", c.want, stderr)
			}
			if len(f.Calls()) != 0 {
				t.Errorf("nothing must run, got %d calls", len(f.Calls()))
			}
		})
	}
}

// TestWatchFlagAcceptsBareAndInterval covers the flag that is boolean in every
// documented sense but also takes an interval. The =<seconds> form is
// deliberately undocumented (see watchFlag), so this is the only place it is
// asserted at all.
func TestWatchFlagAcceptsBareAndInterval(t *testing.T) {
	var w watchFlag
	if !w.IsBoolFlag() {
		t.Fatal("the bare -w spelling needs IsBoolFlag")
	}
	if err := w.Set("true"); err != nil || !w.on || w.interval != time.Duration(watchDefaultSeconds)*time.Second {
		t.Errorf("bare -w = %+v, err %v", w, err)
	}
	if err := w.Set("30"); err != nil || !w.on || w.interval != 30*time.Second {
		t.Errorf("-w=30 = %+v, err %v", w, err)
	}
	if err := w.Set("false"); err != nil || w.on {
		t.Errorf("-w=false should turn it off, got %+v err %v", w, err)
	}
	for _, bad := range []string{"0", "3601", "soon"} {
		if err := (&watchFlag{}).Set(bad); err == nil {
			t.Errorf("-w=%s should be rejected", bad)
		}
	}
}

// ---- --watch -------------------------------------------------------------------

// watchTestCollector is a docker container-view collector over one scripted
// runner, so a watch refresh costs one inspect call and prints one table.
func watchTestCollector(r gdurunner.Runner, view statusreport.View) (*statusCollector, statusOpts) {
	o := statusOpts{view: view, conts: []string{"solmq-connector"}, watch: watchFlag{on: true, interval: 5 * time.Second}}
	a := testApp(r)
	cc, err := newDocker(r, nil, nil)
	if err != nil {
		panic(err)
	}
	return &statusCollector{opts: o, platform: validate.PlatformDocker, cont: cc, r: r, host: a.host, prompter: a.prompter, workers: a.statusWorkers, now: a.now, what: "status docker", stderr: a.errw}, o
}

// newInspect is a fake that answers every call with the same inspect document, or fails
// every call with err. onRun, when set, runs at the start of every call, so a test can look
// at what the loop has written by the time a collection begins, or interrupt it. The number
// of collections is len(Calls()).
func newInspect(err error, onRun func()) *runnertest.Fake {
	return &runnertest.Fake{NoAttach: true, Script: func(int, runnertest.Call) runnertest.Reply {
		if onRun != nil {
			onRun()
		}
		if err != nil {
			return runnertest.Reply{Err: err}
		}
		return runnertest.Reply{Stdout: dockerInspect}
	}}
}

// TestWatchStatusRedrawsUnderTheHeader covers a terminal: each refresh starts
// with the shared clear-screen sequence and the header naming the interval, the
// view and the time, and the report follows it.
func TestWatchStatusRedrawsUnderTheHeader(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sleep, _ := watchtest.StopAfter(1, cancel)
	c, o := watchTestCollector(newInspect(nil, nil), statusreport.ViewContainer)
	o.view = statusreport.ViewAll // the title only; the collector stays on the engine view
	var out bytes.Buffer
	code := watchStatus(ctx, o, c, watchIO{redraw: true, out: &out, sleep: sleep})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	got := out.String()
	if !strings.HasPrefix(got, gduwatch.ClearScreen+"Every 5s: solmq-conn-util status all   ") {
		t.Errorf("a redraw should open with the clear and the header, got:\n%q", got)
	}
	if !strings.Contains(got, "   Ctrl-C to stop\n\n") || !strings.Contains(got, "solmq-connector") {
		t.Errorf("the header should end the line and the report follow, got:\n%q", got)
	}
}

// TestWatchStatusAppendsSectionsWhenNotATerminal covers a pipe or a file: each
// refresh is appended under a timestamped section line and no escape byte is
// written.
func TestWatchStatusAppendsSectionsWhenNotATerminal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sleep, _ := watchtest.StopAfter(2, cancel)
	c, o := watchTestCollector(newInspect(nil, nil), statusreport.ViewContainer)
	var out bytes.Buffer
	code := watchStatus(ctx, o, c, watchIO{out: &out, sleep: sleep})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	got := out.String()
	if strings.Contains(got, "\x1b") {
		t.Errorf("no escape byte belongs in a pipe, got:\n%q", got)
	}
	if n := strings.Count("\n"+got, "\n=== docker "); n != 2 {
		t.Errorf("want one section per refresh (2), got %d in:\n%s", n, got)
	}
	if n := strings.Count(got, "--- summary "); n != 2 {
		t.Errorf("every refresh ends with its own summary (2), got %d in:\n%s", n, got)
	}
	if strings.Contains(got, "Every ") {
		t.Errorf("the redraw header is for a terminal only, got:\n%s", got)
	}
}

// TestWatchStatusSleepsTheIntervalAfterEachRefresh pins that the pause is the
// flag's interval and is taken once per refresh, after the report.
func TestWatchStatusSleepsTheIntervalAfterEachRefresh(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sleep, slept := watchtest.StopAfter(3, cancel)
	r := newInspect(nil, nil)
	c, o := watchTestCollector(r, statusreport.ViewContainer)
	o.watch.interval = 7 * time.Second
	watchStatus(ctx, o, c, watchIO{out: io.Discard, sleep: sleep})
	if !reflect.DeepEqual(slept(), []time.Duration{7 * time.Second, 7 * time.Second, 7 * time.Second}) {
		t.Errorf("slept %v, want 7s after each of 3 refreshes", slept())
	}
	if len(r.Calls()) != 3 {
		t.Errorf("want one collection per refresh (3), got %d", len(r.Calls()))
	}
}

// TestWatchStatusReportsAFailedCollectionOnceAndCarriesOn covers a refresh the
// engine refuses: the collection error goes back to the shared loop, which warns
// once per refresh on stderr naming the retry, nothing else reports it, and the
// next refresh still runs.
func TestWatchStatusReportsAFailedCollectionOnceAndCarriesOn(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sleep, _ := watchtest.StopAfter(2, cancel)
	r := newInspect(errors.New("engine down"), nil)
	c, o := watchTestCollector(r, statusreport.ViewContainer)
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = watchStatus(ctx, o, c, watchIO{out: io.Discard, sleep: sleep})
	})
	if code != 0 {
		t.Errorf("exit=%d, want 0: a watch ended on purpose did not fail", code)
	}
	if n := strings.Count(stderr, "engine down"); n != 2 {
		t.Errorf("want the failure once per refresh (2), got %d in:\n%s", n, stderr)
	}
	if n := strings.Count(stderr, "[warn] inspecting solmq-connector: docker container inspect: engine down -- trying again in 5s\n"); n != 2 {
		t.Errorf("want the loop's warning naming the retry once per refresh (2), each on one line, got %d in:\n%s", n, stderr)
	}
	if strings.Contains(stderr, "[fail]") {
		t.Errorf("a failed refresh is a warning, not a failure, got:\n%s", stderr)
	}
	if len(r.Calls()) != 2 {
		t.Errorf("the loop should carry on after a failure, got %d collections", len(r.Calls()))
	}
}

// TestWatchStatusCancelledContextExitsZero covers Ctrl-C arriving while the
// loop is paused: the real sleep returns the interruption and the exit is 0.
func TestWatchStatusCancelledContextExitsZero(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c, o := watchTestCollector(newInspect(nil, nil), statusreport.ViewContainer)
	if code := watchStatus(ctx, o, c, watchIO{out: io.Discard}); code != 0 {
		t.Errorf("exit=%d, want 0", code)
	}
}

// TestWatchStatusKeepsTheLastReportUntilTheNextIsCollected covers the redraw
// order: a refresh collects before it clears, so while the next collection runs
// the previous report is still the whole screen.
func TestWatchStatusKeepsTheLastReportUntilTheNextIsCollected(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sleep, _ := watchtest.StopAfter(2, cancel)
	var out bytes.Buffer
	var onScreen []string
	r := newInspect(nil, func() { onScreen = append(onScreen, out.String()) })
	c, o := watchTestCollector(r, statusreport.ViewContainer)
	if code := watchStatus(ctx, o, c, watchIO{redraw: true, out: &out, sleep: sleep}); code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if len(onScreen) != 2 {
		t.Fatalf("want 2 collections, got %d", len(onScreen))
	}
	if onScreen[0] != "" {
		t.Errorf("nothing may be drawn before the first report is collected, got %q", onScreen[0])
	}
	if n := strings.Count(onScreen[1], gduwatch.ClearScreen); n != 1 || !strings.Contains(onScreen[1], "solmq-connector") {
		t.Errorf("the second collection should run under the first report, got:\n%q", onScreen[1])
	}
	// Each frame is still the clear, the header, then the report.
	frames := strings.Split(out.String(), gduwatch.ClearScreen)
	if len(frames) != 3 || frames[0] != "" {
		t.Fatalf("want two frames, each opening with the clear, got:\n%q", out.String())
	}
	for _, f := range frames[1:] {
		if !strings.HasPrefix(f, "Every 5s: solmq-conn-util status container   ") || !strings.Contains(f, "solmq-connector") {
			t.Errorf("a frame should be the header and then the report, got:\n%q", f)
		}
	}
}

// TestWatchStatusDrawsNothingForARefreshCutShort covers Ctrl-C arriving during a
// collection: whatever came back was cut short, so nothing is drawn, not even
// the header, and the watch still exits 0.
func TestWatchStatusDrawsNothingForARefreshCutShort(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := newInspect(nil, cancel)
	c, o := watchTestCollector(r, statusreport.ViewContainer)
	var out bytes.Buffer
	if code := watchStatus(ctx, o, c, watchIO{redraw: true, out: &out}); code != 0 {
		t.Errorf("exit=%d, want 0", code)
	}
	if out.Len() != 0 {
		t.Errorf("a refresh cut short must draw nothing, got:\n%q", out.String())
	}
	if len(r.Calls()) != 1 {
		t.Errorf("want the one interrupted collection, got %d", len(r.Calls()))
	}
}

// TestWatchStatusRejectsAnIntervalTheLoopCannotUse covers options the shared
// loop refuses before any refresh: the error goes through errExit and nothing
// is collected.
func TestWatchStatusRejectsAnIntervalTheLoopCannotUse(t *testing.T) {
	r := newInspect(nil, nil)
	c, o := watchTestCollector(r, statusreport.ViewContainer)
	o.watch.interval = 0
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = watchStatus(context.Background(), o, c, watchIO{out: io.Discard})
	})
	if code == 0 || !strings.Contains(stderr, "[fail] status docker: ") || len(r.Calls()) != 0 {
		t.Errorf("exit=%d, collections=%d, stderr:\n%s", code, len(r.Calls()), stderr)
	}
}

// TestWatchTitleNamesTheViewAndItsFlags pins what follows "Every <interval>: ".
func TestWatchTitleNamesTheViewAndItsFlags(t *testing.T) {
	cases := []struct {
		name string
		opts statusOpts
		want string
	}{
		{"container", statusOpts{view: statusreport.ViewContainer}, "solmq-conn-util status container"},
		{"application", statusOpts{view: statusreport.ViewApplication}, "solmq-conn-util status application"},
		{"all", statusOpts{view: statusreport.ViewAll}, "solmq-conn-util status all"},
		{"details", statusOpts{view: statusreport.ViewAll, level: statusreport.LevelDetails}, "solmq-conn-util status all --details"},
		{"all instances", statusOpts{view: statusreport.ViewContainer, all: true}, "solmq-conn-util status container --all"},
		{"both", statusOpts{view: statusreport.ViewApplication, level: statusreport.LevelDetails, all: true}, "solmq-conn-util status application --details --all"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := watchTitle(c.opts); got != c.want {
				t.Errorf("title = %q, want %q", got, c.want)
			}
		})
	}
}

// ---- the container view ---------------------------------------------------------

// TestStatusContainerViewReadsEngineFactsWithoutExecing is the shape of the new
// view: one read-only query answers discovery and the whole table, and nothing
// is ever exec'd into -- the in-container script is not involved at all.
func TestStatusContainerViewReadsEngineFactsWithoutExecing(t *testing.T) {
	q := queueFake([]queuedResp{
		{podsJSON, nil}, // get pods -o json: discovery and facts together; no permission probe first
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "container", "--platform", "kubernetes", "--pod", "pod-a", "--pod", "pod-b"}, testApp(q))
	})
	// pod-b is a crash loop: a [fail] row, so the run exits 1.
	if code != 1 {
		t.Fatalf("exit=%d, want 1", code)
	}
	for _, want := range []string{
		// Both pods share a namespace, so it rides in the heading rather than
		// repeating down a column of its own.
		"=== kubernetes  prod ====",
		"[ ok ] pod-a", "[fail] pod-b",
		"--- summary ", "[fail] status: 1 ok, 0 warn, 0 skip, 1 fail",
		"NAME", "STATE", "READY", "RESTARTS", "AGE", "IMAGE",
		"pod-a", "running", "yes",
		"pod-b", "restarting (CrashLoopBackOff)", "no", "7",
		"solace/x:2.14.1",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("table is missing %q, got:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "NAMESPACE") {
		t.Errorf("one namespace belongs in the heading, not in a column, got:\n%s", stdout)
	}
	if len(q.Calls()) != 1 {
		t.Fatalf("want 1 call (get pods), got %d: %+v", len(q.Calls()), q.Calls())
	}
	// Nothing was exec'd: no probe, no install, no script run.
	for _, c := range q.Calls() {
		for _, tok := range c.Argv {
			if tok == "exec" {
				t.Errorf("the container view must not exec into anything: %v", c.Argv)
			}
		}
	}
	if got := q.Calls()[0].Argv; got[len(got)-1] != "json" {
		t.Errorf("discovery should ask for json, got %v", got)
	}
}

// TestStatusContainerDetailsSamplesAndChecksComponents covers what --details
// adds on kubernetes: one sampling call for the whole run, and one presence
// check per distinct referenced object -- deduplicated, since every pod of a
// deployment references the same ones.
func TestStatusContainerDetailsSamplesAndChecksComponents(t *testing.T) {
	q := queueFake([]queuedResp{
		{podsJSON, nil}, // get pods
		{"pod-a   connector   120m   512Mi\n", nil},                                // top pod --containers
		{`{"kind":"ConfigMap","metadata":{"name":"solmq-connector-config"}}`, nil}, // get configmap (pod-a's only reference)
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "container", "-d", "--platform", "kubernetes", "--pod", "pod-a", "--pod", "pod-b"}, testApp(q))
	})
	if code != 1 {
		t.Fatalf("exit=%d, want 1 (pod-b is a crash loop)", code)
	}
	for _, want := range []string{
		"NODE", "node-a",
		"digest", "sha256:9f2a1c",
		"cpu", "120m of 1 (12%)",
		"memory", "512Mi of 1Gi (50%)",
		"components", "configmap", "solmq-connector-config", "present",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("details view is missing %q, got:\n%s", want, stdout)
		}
	}
	if len(q.Calls()) != 3 {
		t.Fatalf("want 3 calls (get pods, top, one component check), got %d: %+v", len(q.Calls()), q.Calls())
	}
	if !slices.Contains(q.Calls()[1].Argv, "--containers") {
		t.Errorf("the sample must be per container, got %v", q.Calls()[1].Argv)
	}
}

// TestStatusContainerDetailsWithoutMetricsServerDegradesToANote covers the
// cluster with no metrics API: an optional add-on being absent must cost the
// resource lines and nothing else -- the report still prints, and the exit code
// is still about the instances, not about the collection. kube.Client.Top reads
// the metrics refusal off the kept stderr as runner.ErrUnsupported, so the note
// is the one that says what to install.
func TestStatusContainerDetailsWithoutMetricsServerDegradesToANote(t *testing.T) {
	pod := strings.Replace(onePodJSON, `"name":"pod-a"`, `"name":"pod-a","namespace":"prod"`, 1)
	f := funcFake(func(c gdurunner.Cmd, stdout, stderr io.Writer) error {
		if slices.Contains(c.Argv, "top") {
			scriptOut(stderr, "error: Metrics API not available\n")
			return runnertest.Exit("exit status 1", 1)
		}
		scriptOut(stdout, pod)
		return nil
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "container", "-d", "--platform", "kubernetes", "--pod", "pod-a"}, testApp(f))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0 (a missing add-on is not a failed status run)", code)
	}
	if !strings.Contains(stdout, "[warn] no resource usage: the cluster has no metrics API") {
		t.Errorf("the report should carry a note, got:\n%s", stdout)
	}
	if !strings.Contains(stdout, "metrics-server") {
		t.Errorf("the note should say what to install, got:\n%s", stdout)
	}
	if !strings.Contains(stdout, "pod-a") {
		t.Errorf("the table must still print, got:\n%s", stdout)
	}
}

// TestStatusContainerDetailsTopFailureNamesTheNamespace covers a top read that
// fails for any other reason: the note names the namespace it was reading, since
// under --all each namespace is a call of its own and one can fail alone.
func TestStatusContainerDetailsTopFailureNamesTheNamespace(t *testing.T) {
	pod := strings.Replace(onePodJSON, `"name":"pod-a"`, `"name":"pod-a","namespace":"prod"`, 1)
	f := funcFake(func(c gdurunner.Cmd, stdout, stderr io.Writer) error {
		if slices.Contains(c.Argv, "top") {
			scriptOut(stderr, "error: the server is currently unable to handle the request\n")
			return runnertest.Exit("exit status 1", 1)
		}
		scriptOut(stdout, pod)
		return nil
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "container", "-d", "--platform", "kubernetes", "--pod", "pod-a"}, testApp(f))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if !strings.Contains(stdout, `[warn] no resource usage in namespace "prod"`) {
		t.Errorf("the note should name the namespace, got:\n%s", stdout)
	}
}

// TestStatusTopIsReadOneNamespaceAtATime covers --all across namespaces: the
// metrics read takes one namespace per call (kube.Client.Top), so two pods of the
// same name in two namespaces each get the sample of their own.
func TestStatusTopIsReadOneNamespaceAtATime(t *testing.T) {
	img := "reg/" + statusreport.ImageMatch + ":2.14.1"
	pod := func(ns string) string {
		return `{"kind":"Pod","metadata":{"name":"pod-a","namespace":"` + ns + `"},
		  "spec":{"containers":[{"name":"connector","image":"` + img + `"}]},
		  "status":{"phase":"Running","containerStatuses":[{"name":"connector","ready":true,"state":{"running":{"startedAt":"2026-08-18T04:12:07Z"}}}]}}`
	}
	f := funcFake(func(c gdurunner.Cmd, stdout, _ io.Writer) error {
		switch {
		case slices.Contains(c.Argv, "top") && slices.Contains(c.Argv, "prod"):
			scriptOut(stdout, "pod-a   connector   120m   512Mi\n")
		case slices.Contains(c.Argv, "top") && slices.Contains(c.Argv, "dev"):
			scriptOut(stdout, "pod-a   connector   7m   64Mi\n")
		default:
			scriptOut(stdout, `{"items":[`+pod("prod")+`,`+pod("dev")+`]}`)
		}
		return nil
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "container", "-d", "--all", "--platform", "kubernetes"}, testApp(f))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	tops := f.CallsWith("top")
	if len(tops) != 2 {
		t.Fatalf("want one top call per namespace (2), got %d: %+v", len(tops), tops)
	}
	for _, ns := range []string{"prod", "dev"} {
		found := false
		for _, c := range tops {
			found = found || slices.Contains(c.Argv, ns)
		}
		if !found {
			t.Errorf("no top call for namespace %s: %+v", ns, tops)
		}
	}
	for _, want := range []string{"120m", "512Mi", "7m", "64Mi"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("each namespace's sample should reach the report, missing %q in:\n%s", want, stdout)
		}
	}
}

// TestStatusComponentSecretsAreReadAsNamesOnly covers the presence check on a
// referenced Secret: it is asked as a name (`-o name`, absent is empty), never as
// JSON, so no Secret value is ever requested; every other kind is read as JSON.
func TestStatusComponentSecretsAreReadAsNamesOnly(t *testing.T) {
	pod := `{"items":[{"metadata":{"name":"pod-a","namespace":"prod"},
	  "spec":{"containers":[{"name":"connector","image":"solace/x:2.14.1",
	    "volumeMounts":[{"name":"creds","mountPath":"/app/external/var/secrets"}]}],
	   "volumes":[{"name":"creds","secret":{"secretName":"solmq-connector-credentials"}},
	              {"name":"gone","secret":{"secretName":"solmq-connector-gone"}}]},
	  "status":{"phase":"Running","containerStatuses":[{"name":"connector","ready":true,"state":{"running":{"startedAt":"2026-08-18T04:12:07Z"}}}]}}]}`
	f := funcFake(func(c gdurunner.Cmd, stdout, _ io.Writer) error {
		switch {
		case slices.Contains(c.Argv, "secret") && slices.Contains(c.Argv, "solmq-connector-credentials"):
			scriptOut(stdout, "secret/solmq-connector-credentials\n")
		case slices.Contains(c.Argv, "secret"):
			// --ignore-not-found: an absent Secret is an empty answer.
		default:
			scriptOut(stdout, pod)
		}
		return nil
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "container", "-d", "--platform", "kubernetes", "--pod", "pod-a"}, testApp(f))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	secrets := f.CallsWith("secret")
	if len(secrets) != 2 {
		t.Fatalf("want one presence read per distinct Secret (2), got %d: %+v", len(secrets), secrets)
	}
	for _, c := range secrets {
		if slices.Contains(c.Argv, "json") || slices.Contains(c.Argv, "yaml") {
			t.Errorf("a Secret must never be read as a document, got %v", c.Argv)
		}
		for _, want := range []string{"--ignore-not-found", "name"} {
			if !slices.Contains(c.Argv, want) {
				t.Errorf("the Secret read should carry %q, got %v", want, c.Argv)
			}
		}
	}
	if !strings.Contains(stdout, "present") || !strings.Contains(stdout, "MISSING") {
		t.Errorf("one Secret is there and one is not, got:\n%s", stdout)
	}
}

// TestStatusDockerContainerViewIsOneInspect covers docker: one inspect answers
// every target, and the compose project comes off the container's own label in
// that same call rather than costing a second lookup per target.
func TestStatusDockerContainerViewIsOneInspect(t *testing.T) {
	q := queueFake([]queuedResp{
		{"", nil},            // preflight: docker info
		{dockerInspect, nil}, // inspect
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "container", "--platform", "docker", "--container", "solmq-connector"}, testApp(q))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	// docker reports a healthcheck verdict where kubernetes reports readiness.
	for _, want := range []string{"HEALTH", "healthy", "solmq-connector", "solace/x:2.14.1"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("table is missing %q, got:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "READY") {
		t.Errorf("docker has no readiness concept, got:\n%s", stdout)
	}
	if len(q.Calls()) != 2 {
		t.Fatalf("want 2 calls (preflight, inspect), got %d: %+v", len(q.Calls()), q.Calls())
	}
}

// TestStatusPodmanRestartCountComesFromSystemd covers the quadlet truth: podman
// recreates the container on restart, so its own counter reads 0 and systemd is
// the only thing that remembers.
func TestStatusPodmanRestartCountComesFromSystemd(t *testing.T) {
	podmanInspect := `[{"Name":"solmq-connector","State":{"Status":"running","StartedAt":"2026-08-18T04:12:07Z",
	  "Health":{"Status":"healthy","FailingStreak":0,"Log":[{"ExitCode":0,"Output":"UP\n"}]}},
	  "RestartCount":0,"Config":{"Image":"solace/x:2.14.1"},"HostConfig":{}}]`
	q := queueFake([]queuedResp{
		{"", nil},                                // preflight: podman info
		{podmanInspect, nil},                     // inspect
		{"LoadState=loaded\nNRestarts=7\n", nil}, // systemctl show ... LoadState NRestarts
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "container", "--platform", "podman", "--container", "solmq-connector"}, testApp(q))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if !strings.Contains(stdout, "7") {
		t.Errorf("the systemd count should reach the table, got:\n%s", stdout)
	}
	// The quadlet this tool generates declares a HealthCmd, so a running
	// instance reports a real verdict rather than the n/a the column showed
	// while no healthcheck was emitted at all.
	if !strings.Contains(stdout, "healthy") {
		t.Errorf("the podman healthcheck verdict should reach the HEALTH column, got:\n%s", stdout)
	}
	last := q.Last().Argv
	if last[0] != "systemctl" || !slices.Contains(last, "NRestarts") {
		t.Errorf("last call = %v, want a systemctl NRestarts read", last)
	}
}

// TestStatusPodmanRestartCountIsUnknownWhenSystemdCannotAnswer covers a unit systemd
// does not report on (not quadlet-managed, or no systemd on the host): the container's
// own 0 would read as "never restarted", so the count is unknown -- `unknown` in the
// table, a detail row saying systemd did not report it, no `restarts` field in the JSON
// -- and nothing fails.
func TestStatusPodmanRestartCountIsUnknownWhenSystemdCannotAnswer(t *testing.T) {
	podmanInspect := `[{"Name":"solmq-connector","State":{"Status":"running","StartedAt":"2026-08-18T04:12:07Z"},
	  "RestartCount":3,"Config":{"Image":"solace/x:2.14.1"},"HostConfig":{}}]`
	run := func(extra ...string) (int, string) {
		q := queueFake([]queuedResp{
			{"", nil},
			{podmanInspect, nil},
			{"", fmt.Errorf("systemctl: not found")},
			{"", nil},
		})
		var code int
		stdout := capturetest.Stdout(t, func() {
			code = dispatch(append([]string{"status", "container", "--platform", "podman", "--container", "solmq-connector"}, extra...), testApp(q))
		})
		return code, stdout
	}
	code, stdout := run()
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if !strings.Contains(stdout, "unknown") || strings.Contains(stdout, "[warn]") {
		t.Errorf("the count should read unknown and never [warn], got:\n%s", stdout)
	}
	if strings.Contains(stdout, "|3|") || strings.Contains(stdout, " 3 ") {
		t.Errorf("podman's own count must not stand in for systemd's, got:\n%s", stdout)
	}
	// This fixture declares no healthcheck, which is what a container created
	// before the quadlet carried HealthCmd looks like: the column has to fall
	// back rather than show an empty cell.
	if !strings.Contains(stdout, statusreport.NotApplicable) {
		t.Errorf("a container with no healthcheck should read %q, got:\n%s", statusreport.NotApplicable, stdout)
	}
	code, doc := run("--output", "json")
	if code != 0 || strings.Contains(doc, `"restarts"`) || !strings.Contains(doc, `"schemaVersion": 2`) {
		t.Errorf("the JSON leaves restarts out (schemaVersion 2): exit=%d\n%s", code, doc)
	}
}

// TestStatusAllKeepsTheEnginesCountForAContainerTheEnvFileDoesNotName: --all lists
// containers that are not the deployment's, and systemd saying nothing about one of those
// is no reason to call its count unknown.
func TestStatusAllKeepsTheEnginesCountForAContainerTheEnvFileDoesNotName(t *testing.T) {
	c := &statusCollector{platform: validate.PlatformPodman, opts: statusOpts{all: true},
		env: &spec.Env{Podman: &spec.Podman{Name: "mine"}}, host: ordinaryHost()}
	three, one := 3, 1
	rep := &statusreport.Report{Instances: []statusreport.Instance{
		{Name: "mine", Container: &statusreport.Container{Restarts: &one}},
		{Name: "other", Container: &statusreport.Container{Restarts: &three}},
		{Name: "noengine"},
	}}
	c.r = queueFake([]queuedResp{{"", fmt.Errorf("systemctl: not found")}, {"", fmt.Errorf("systemctl: not found")}})
	c.applyPodmanRestarts(rep)
	if rep.Instances[0].Container.Restarts != nil {
		t.Errorf("the deployment's own instance is unknown, got %d", *rep.Instances[0].Container.Restarts)
	}
	if got := rep.Instances[1].Container.Restarts; got == nil || *got != 3 {
		t.Errorf("another container --all lists keeps the engine's count, got %v", got)
	}
}

// TestStatusPodmanRestartCountIsUnknownWhenTheScopeIsRefused: podman.rootful on a
// host that is not root refuses the quadlet scope, so systemd is never asked and the
// deployment's own instance has no count; an instance with no container facts is left as
// it is.
func TestStatusPodmanRestartCountIsUnknownWhenTheScopeIsRefused(t *testing.T) {
	q := queueFake(nil)
	c := &statusCollector{platform: validate.PlatformPodman, r: q, host: ordinaryHost(),
		env: &spec.Env{Podman: &spec.Podman{Name: "mine", Rootful: true}}}
	two := 2
	rep := &statusreport.Report{Instances: []statusreport.Instance{
		{Name: "mine", Container: &statusreport.Container{Restarts: &two}},
		{Name: "noengine"},
	}}
	c.applyPodmanRestarts(rep)
	if rep.Instances[0].Container.Restarts != nil || rep.Instances[0].Container.RestartSource != "" {
		t.Errorf("a refused scope leaves the count unknown, got %v", rep.Instances[0].Container.Restarts)
	}
	if rep.Instances[1].Container != nil {
		t.Error("an instance with no container facts stays as it is")
	}
	if len(q.Calls()) != 0 {
		t.Errorf("systemd must not be asked without a scope, got %v", q.Calls())
	}
}

// TestStatusAllSearchesByImage covers --all on both kinds of platform: the
// operator names nothing, so the image name (the last path element of the
// reference, tag removed) is one of the keys that identifies an instance. The
// filter is the module's find: kube.Client.Find and containercli.Client.Find.
func TestStatusAllSearchesByImage(t *testing.T) {
	t.Run("kubernetes searches every namespace", func(t *testing.T) {
		pods := `{"items":[
		  {"kind":"Pod","metadata":{"name":"ours","namespace":"prod"},
		   "spec":{"containers":[{"name":"connector","image":"reg/solace-pubsub-connector-ibmmq:2.14.1"}]},
		   "status":{"phase":"Running","containerStatuses":[{"name":"connector","ready":true,"state":{"running":{"startedAt":"2026-08-18T04:12:07Z"}}}]}},
		  {"kind":"Pod","metadata":{"name":"another-teams","namespace":"other"},
		   "spec":{"containers":[{"name":"connector","image":"reg/solace-pubsub-connector-ibmmq:2.13.0"}]},
		   "status":{"phase":"Running","containerStatuses":[{"name":"connector","ready":true,"state":{"running":{"startedAt":"2026-08-18T04:12:07Z"}}}]}},
		  {"kind":"Pod","metadata":{"name":"theirs","namespace":"other"},
		   "spec":{"containers":[{"name":"app","image":"nginx:1.27"}]},
		   "status":{"phase":"Running"}}]}`
		q := queueFake([]queuedResp{{pods, nil}})
		var code int
		stdout := capturetest.Stdout(t, func() {
			code = dispatch([]string{"status", "container", "--platform", "kubernetes", "--all"}, testApp(q))
		})
		if code != 0 {
			t.Fatalf("exit=%d, want 0", code)
		}
		if !slices.Contains(q.Calls()[0].Argv, "--all-namespaces") {
			t.Errorf("--all must search the whole cluster, got %v", q.Calls()[0].Argv)
		}
		for _, want := range []string{"ours", "another-teams"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("connector pod %q should be reported, got:\n%s", want, stdout)
			}
		}
		if strings.Contains(stdout, "theirs") {
			t.Errorf("an unrelated pod must be filtered out, got:\n%s", stdout)
		}
		// Instances found in different namespaces cannot share one banner, so each
		// row carries its own.
		if !strings.Contains(stdout, "NAMESPACE") {
			t.Errorf("a cluster-wide table spanning namespaces needs the namespace column, got:\n%s", stdout)
		}
		for _, want := range []string{"prod", "other"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("namespace %q should appear, got:\n%s", want, stdout)
			}
		}
	})

	t.Run("docker lists then inspects the matches", func(t *testing.T) {
		list := "solmq-connector\tsolace/solace-pubsub-connector-ibmmq:2.14.1\tUp 3 days\nredis\tredis:7\tUp 3 days\n"
		inspect := `[{"Name":"/solmq-connector","State":{"Status":"running","StartedAt":"2026-08-18T04:12:07Z"},
		  "Config":{"Image":"solace/solace-pubsub-connector-ibmmq:2.14.1"},"HostConfig":{}}]`
		// preflight, the name and image listing, the label listing (nothing more), inspect
		q := queueFake([]queuedResp{{"", nil}, {list, nil}, {"", nil}, {inspect, nil}})
		var code int
		stdout := capturetest.Stdout(t, func() {
			code = dispatch([]string{"status", "container", "--platform", "docker", "--all"}, testApp(q))
		})
		if code != 0 {
			t.Fatalf("exit=%d, want 0", code)
		}
		if len(q.Calls()) != 4 {
			t.Fatalf("want 4 calls (preflight, two listings, inspect), got %d: %+v", len(q.Calls()), q.Calls())
		}
		if !slices.Contains(q.Calls()[1].Argv, "ps") || !slices.Contains(q.Calls()[1].Argv, "--all") {
			t.Errorf("discovery should list every container, got %v", q.Calls()[1].Argv)
		}
		// Only the matching name reaches the inspect argv.
		if !slices.Contains(q.Calls()[3].Argv, "solmq-connector") || slices.Contains(q.Calls()[3].Argv, "redis") {
			t.Errorf("only matches should be inspected, got %v", q.Calls()[3].Argv)
		}
		if !strings.Contains(stdout, "solmq-connector") {
			t.Errorf("got:\n%s", stdout)
		}
	})
}

// TestStatusAllWithNoMatchIsActionable covers the empty search: it names what
// it looked for, since there is no env.yaml in play to point at.
func TestStatusAllWithNoMatchIsActionable(t *testing.T) {
	q := queueFake([]queuedResp{{`{"items":[]}`, nil}})
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"status", "container", "--platform", "kubernetes", "--all"}, testApp(q))
	})
	if code != 1 {
		t.Errorf("exit=%d, want 1", code)
	}
	for _, want := range []string{"solace-pubsub-connector-ibmmq", allLabel, `"connector"`} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the error should name every key it searched for (%q), got:\n%s", want, stderr)
		}
	}
}

// TestStatusAllAndNamedReadsFailActionably covers the reads a status makes that can fail
// or come back empty: docker's find (the listing fails; nothing matches the three keys)
// and kubernetes' named pods (the read fails). Each is exit 1 naming what failed, never a
// silent empty report.
func TestStatusAllAndNamedReadsFailActionably(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		fn   func(c gdurunner.Cmd, stdout, stderr io.Writer) error
		want string
	}{
		{"the docker find cannot list", []string{"--platform", "docker", "--all"},
			func(c gdurunner.Cmd, stdout, stderr io.Writer) error {
				if slices.Contains(c.Argv, "ps") {
					scriptOut(stderr, "Cannot connect to the Docker daemon\n")
					return runnertest.Exit("exit status 1", 1)
				}
				return nil
			}, "listing containers:"},
		{"nothing on docker matches any key", []string{"--platform", "docker", "--all"},
			func(c gdurunner.Cmd, stdout, stderr io.Writer) error { return nil },
			"no container on this host matched the " + allLabel},
		{"the named pods cannot be read", []string{"--platform", "kubernetes", "--namespace", "prod", "--pod", "pod-a"},
			func(c gdurunner.Cmd, stdout, stderr io.Writer) error {
				if slices.Contains(c.Argv, "get") {
					scriptOut(stderr, "Error from server (Forbidden): pods is forbidden\n")
					return runnertest.Exit("exit status 1", 1)
				}
				return nil
			}, "listing pods:"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := funcFake(c.fn)
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch(append([]string{"status", "container"}, c.args...), testApp(f))
			})
			if code != 1 || !strings.Contains(stderr, c.want) {
				t.Errorf("exit=%d, want 1 with %q in:\n%s", code, c.want, stderr)
			}
		})
	}
}

// A lifecycle verb names its target by the env file's names, so an unsafe name is refused
// as a usage error (exit 2) before any client or command: the deployment, its namespace,
// the docker container and the podman unit.
func TestLifecycleRefusesUnsafeNamesBeforeAnyCommand(t *testing.T) {
	for _, c := range []struct {
		name, platform, section string
	}{
		{"kubernetes.name", "kubernetes", strings.Replace(kubeEnv, "name: solmq-connector", "name: Bad_Name", 1)},
		{"kubernetes.namespace", "kubernetes", strings.Replace(kubeEnv, "namespace: solace-connectors", "namespace: Bad_NS", 1)},
		{"docker.name", "docker", strings.Replace(dockerEnv, "name: solmq-conn", "name: Bad_Name", 1)},
		{"podman.name", "podman", strings.Replace(podmanEnv(), "name: solmq-conn", "name: Bad_Name", 1)},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake()
			a := testApp(nil)
			podmanQuadletHome(t, &a)
			dir := t.TempDir()
			filetest.Write(t, dir, "env.yaml", sharedEnv+c.section)
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{"start", "--platform", c.platform, "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
			})
			if code != 2 || !strings.Contains(stderr, c.name) || len(f.Calls()) != 0 {
				t.Errorf("exit=%d, calls=%d, want 2, the key %s named and no command run:\n%s", code, len(f.Calls()), c.name, stderr)
			}
		})
	}
}

// An index given where the instances cannot be listed (the deployment's pods cannot be
// read) is an error that says the index needed the list and why it failed, not a pick of
// nothing.
func TestIndexNeedsTheListOfInstances(t *testing.T) {
	f := funcFake(func(c gdurunner.Cmd, stdout, stderr io.Writer) error {
		if slices.Contains(c.Argv, "get") {
			scriptOut(stderr, "Error from server (Forbidden): pods is forbidden\n")
			return runnertest.Exit("exit status 1", 1)
		}
		return nil
	})
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"logs", "--platform", "kubernetes", "--pod", "0", "-e", filepath.Join(dir, "env.yaml")}, testApp(f))
	})
	if code != 1 || !strings.Contains(stderr, "--pod was given an index, which needs the list of instances to index into: listing pods:") {
		t.Errorf("exit=%d, want 1 naming the index and the failed listing, got:\n%s", code, stderr)
	}
	// status resolves the same index before it reads anything else.
	stderr = capturetest.Stderr(t, func() {
		code = dispatch([]string{"status", "container", "--platform", "kubernetes", "--pod", "0", "-e", filepath.Join(dir, "env.yaml")}, testApp(f))
	})
	if code != 1 || !strings.Contains(stderr, "--pod was given an index, which needs the list of instances to index into: listing pods:") {
		t.Errorf("status: exit=%d, want 1 naming the index and the failed listing, got:\n%s", code, stderr)
	}
}

// ---- the test fakes of the client era --------------------------------------------

// funcScript answers each call from fn, which writes to the two streams the call was given
// and returns the command's error. What fn wrote becomes the reply's Stdout and Stderr, and
// the error its Err. The Fake's own lock makes it safe for the status workers to share.
func funcScript(fn func(c gdurunner.Cmd, stdout, stderr io.Writer) error) runnertest.Script {
	return func(_ int, c runnertest.Call) runnertest.Reply {
		var out, errw strings.Builder
		err := fn(gdurunner.Cmd{Argv: c.Argv, Stdin: c.Stdin, Env: c.Env}, &out, &errw)
		return runnertest.Reply{Stdout: out.String(), Stderr: errw.String(), Err: err}
	}
}

// funcFake is a fake that answers by funcScript. It refuses Attach.
func funcFake(fn func(c gdurunner.Cmd, stdout, stderr io.Writer) error) *runnertest.Fake {
	return &runnertest.Fake{Script: funcScript(fn), NoAttach: true}
}

// forbiddenRead is what kubectl prints for a read RBAC refuses.
const forbiddenRead = `Error from server (Forbidden): pods is forbidden: User "u" cannot list resource "pods" in API group "" at the cluster scope` + "\n"

// podOf is a running connector pod for the --all and discovery cases: its namespace,
// its image, and the labels (a JSON object body such as `"k":"v"`, or "").
func podOf(name, ns, image, labels string) string {
	meta := `"name":"` + name + `","namespace":"` + ns + `"`
	if labels != "" {
		meta += `,"labels":{` + labels + `}`
	}
	return `{"kind":"Pod","metadata":{` + meta + `},
	  "spec":{"containers":[{"name":"connector","image":"` + image + `"}]},
	  "status":{"phase":"Running","containerStatuses":[{"name":"connector","ready":true,"state":{"running":{"startedAt":"2026-08-18T04:12:07Z"}}}]}}`
}

// TestStatusAllFindsByAnyOfThreeKeys covers the --all find on kubernetes: one read
// of every namespace (no selector), and a pod is reported when ANY of the three keys
// matches -- the ownership label this tool stamps, a part of the name, or the image's
// own name -- and only then.
func TestStatusAllFindsByAnyOfThreeKeys(t *testing.T) {
	list := `{"items":[` + strings.Join([]string{
		podOf("by-label", "prod", "other/img:1", `"app.kubernetes.io/managed-by":"`+spec.ToolName+`"`),
		podOf("my-connector-x", "prod", "other/img:1", ""),
		podOf("by-image", "prod", "reg.example/solace/"+statusreport.ImageMatch+":2.14.1", ""),
		podOf("unrelated", "prod", "nginx:1.27", `"app.kubernetes.io/managed-by":"helm"`),
	}, ",") + `]}`
	f := funcFake(func(_ gdurunner.Cmd, stdout, _ io.Writer) error {
		scriptOut(stdout, list)
		return nil
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "container", "--platform", "kubernetes", "--all"}, testApp(f))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	for _, want := range []string{"by-label", "my-connector-x", "by-image"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("%s matches one of the three keys and should be reported, got:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "unrelated") {
		t.Errorf("a pod that matches no key must be left out, got:\n%s", stdout)
	}
	if len(f.Calls()) != 1 {
		t.Fatalf("want one read, got %d: %+v", len(f.Calls()), f.Calls())
	}
	argv := f.Calls()[0].Argv
	for _, want := range []string{"get", "pod", "--all-namespaces", "json"} {
		if !slices.Contains(argv, want) {
			t.Errorf("the find should be `get pod --all-namespaces -o json`, got %v", argv)
		}
	}
	for _, tok := range argv {
		if tok == "-l" || strings.HasPrefix(tok, "app=") || strings.HasPrefix(tok, "--selector") {
			t.Errorf("a find reads no selector, got %v", argv)
		}
	}
}

// TestStatusAllFindsContainersByAnyOfThreeKeys is the same find on docker: one
// listing for the name and image keys, one with the engine's label filter, and only
// the containers found are inspected.
func TestStatusAllFindsContainersByAnyOfThreeKeys(t *testing.T) {
	img := "reg.example/solace/" + statusreport.ImageMatch + ":2.14.1"
	inspected := func(name string) string {
		return `{"Name":"/` + name + `","State":{"Status":"running","StartedAt":"2026-08-18T04:12:07Z"},
		  "RestartCount":0,"Config":{"Image":"` + img + `"},"HostConfig":{}}`
	}
	f := funcFake(func(c gdurunner.Cmd, stdout, _ io.Writer) error {
		switch {
		case slices.Contains(c.Argv, "info"):
		case slices.Contains(c.Argv, "inspect"):
			scriptOut(stdout, "["+inspected("by-image")+","+inspected("by-label")+","+inspected("my-connector-x")+"]")
		case slices.Contains(c.Argv, "--filter") && slices.Contains(c.Argv, "label="+allLabel):
			scriptOut(stdout, "by-label\tother/img:1\tUp 3 days\n")
		case slices.Contains(c.Argv, "ps"):
			scriptOut(stdout, "my-connector-x\tother/img:1\tUp 3 days\nby-image\t"+img+"\tUp 3 days\nunrelated\tnginx:1.27\tUp 3 days\n")
		}
		return nil
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "container", "--platform", "docker", "--all"}, testApp(f))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if got := len(f.CallsWith("ps")); got != 2 {
		t.Errorf("want two listings (name and image, then the label filter), got %d", got)
	}
	if got := len(f.CallsWith("--filter", "label="+allLabel)); got != 1 {
		t.Errorf("want one listing on the ownership label %q, got %d", allLabel, got)
	}
	ins := f.CallsWith("inspect")
	if len(ins) != 1 {
		t.Fatalf("want one inspect of everything found, got %d: %+v", len(ins), ins)
	}
	for _, want := range []string{"by-image", "by-label", "my-connector-x"} {
		if !slices.Contains(ins[0].Argv, want) {
			t.Errorf("%s was found by a key and should be inspected, got %v", want, ins[0].Argv)
		}
	}
	if slices.Contains(ins[0].Argv, "unrelated") {
		t.Errorf("a container that matches no key must not be inspected, got %v", ins[0].Argv)
	}
	if strings.Contains(stdout, "unrelated") {
		t.Errorf("got:\n%s", stdout)
	}
}

// TestStatusAllFallsBackToTheNamespaceWhenEveryNamespaceIsRefused covers a view-only
// operator whose cluster refuses the every-namespace read: the refusal is read as
// kube.IsForbidden, said out loud, and the find is repeated in the namespace the run
// resolved. With no namespace to fall back on the refusal is the error.
func TestStatusAllFallsBackToTheNamespaceWhenEveryNamespaceIsRefused(t *testing.T) {
	newRunner := func() *runnertest.Fake {
		return funcFake(func(c gdurunner.Cmd, stdout, stderr io.Writer) error {
			if slices.Contains(c.Argv, "--all-namespaces") {
				scriptOut(stderr, forbiddenRead)
				return runnertest.Exit("exit status 1", 1)
			}
			scriptOut(stdout, `{"items":[`+podOf("pod-a", "prod", "reg/"+statusreport.ImageMatch+":2.14.1", "")+`]}`)
			return nil
		})
	}

	t.Run("a namespace to look in", func(t *testing.T) {
		f := newRunner()
		var code int
		stdout := capturetest.Stdout(t, func() {
			code = dispatch([]string{"status", "container", "--platform", "kubernetes", "--all", "--namespace", "prod"}, testApp(f))
		})
		if code != 0 {
			t.Fatalf("exit=%d, want 0", code)
		}
		if len(f.Calls()) != 2 || !slices.Contains(f.Calls()[0].Argv, "--all-namespaces") ||
			slices.Contains(f.Calls()[1].Argv, "--all-namespaces") || !slices.Contains(f.Calls()[1].Argv, "-n") || !slices.Contains(f.Calls()[1].Argv, "prod") {
			t.Fatalf("want the every-namespace read, then one in prod, got %+v", f.Calls())
		}
		if !strings.Contains(stdout, `[warn] listing pods in every namespace is refused; looking in namespace "prod" only`) {
			t.Errorf("the fallback should be said in the report, got:\n%s", stdout)
		}
		if !strings.Contains(stdout, "pod-a") {
			t.Errorf("the namespace's pods should still be reported, got:\n%s", stdout)
		}
	})

	t.Run("no namespace is a failed read", func(t *testing.T) {
		f := newRunner()
		var code int
		stderr := capturetest.Stderr(t, func() {
			code = dispatch([]string{"status", "container", "--platform", "kubernetes", "--all"}, testApp(f))
		})
		if code != 1 {
			t.Fatalf("exit=%d, want 1", code)
		}
		if !strings.Contains(stderr, "listing pods:") || !strings.Contains(stderr, "forbidden") {
			t.Errorf("the refusal should be the error, got:\n%s", stderr)
		}
		if len(f.Calls()) != 1 {
			t.Errorf("nothing to fall back on: want one read, got %d", len(f.Calls()))
		}
	})

	t.Run("another failure is not a refusal", func(t *testing.T) {
		f := funcFake(func(_ gdurunner.Cmd, _, stderr io.Writer) error {
			scriptOut(stderr, "Unable to connect to the server: dial tcp: i/o timeout\n")
			return runnertest.Exit("exit status 1", 1)
		})
		var code int
		capturetest.Stderr(t, func() {
			code = dispatch([]string{"status", "container", "--platform", "kubernetes", "--all", "--namespace", "prod"}, testApp(f))
		})
		if code != 1 {
			t.Fatalf("exit=%d, want 1", code)
		}
		if len(f.Calls()) != 1 {
			t.Errorf("only a refusal falls back to the namespace, got %d calls", len(f.Calls()))
		}
	})
}

// TestStatusPodsComeFromTheDeploymentNameNotASelector covers discovery from env.yaml
// on kubernetes: the pods of the deployment are the ones kube.Client.Pods names by the
// naming convention (a listing of names, no selector), and only those are read.
func TestStatusPodsComeFromTheDeploymentNameNotASelector(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnvForLogs)
	envPath := filepath.Join(dir, "env.yaml")
	const mine = "solmq-connector-6f7d8b9c5-x2n4q"
	f := funcFake(func(c gdurunner.Cmd, stdout, _ io.Writer) error {
		if slices.Contains(c.Argv, "name") {
			scriptOut(stdout, "pod/"+mine+"\npod/other-app-6f7d8b9c5-abcde\npod/solmq-connector-extra\n")
			return nil
		}
		scriptOut(stdout, strings.Replace(onePodJSON, `"name":"pod-a"`, `"name":"`+mine+`"`, 1))
		return nil
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "container", "-e", envPath, "--platform", "kubernetes"}, testApp(f))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if len(f.Calls()) < 2 {
		t.Fatalf("want a name listing and then a read of the pods named, got %+v", f.Calls())
	}
	list, read := f.Calls()[0].Argv, f.Calls()[1].Argv
	for _, want := range []string{"get", "pods", "-n", "prod", "name"} {
		if !slices.Contains(list, want) {
			t.Errorf("the first call should list pod names in prod, got %v", list)
		}
	}
	if !slices.Contains(read, mine) || slices.Contains(read, "other-app-6f7d8b9c5-abcde") || slices.Contains(read, "solmq-connector-extra") {
		t.Errorf("only the pods that fit the deployment's name are read, got %v", read)
	}
	for _, c := range f.Calls() {
		for _, tok := range c.Argv {
			if tok == "-l" || tok == "--selector" || strings.HasPrefix(tok, "app=") {
				t.Errorf("no call may use a selector, got %v", c.Argv)
			}
		}
	}
	if !strings.Contains(stdout, mine) {
		t.Errorf("the pod should be reported, got:\n%s", stdout)
	}
}

// TestStatusPodsByNameEmptyAndRefused covers the ways the name listing can end
// without a pod: it names none (which cannot say whether the deployment is empty or
// absent, so neither is claimed), the cluster refuses the read, and the run was not
// told which namespace to list in.
func TestStatusPodsByNameEmptyAndRefused(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnvForLogs)
	envPath := filepath.Join(dir, "env.yaml")

	t.Run("no pod fits the name", func(t *testing.T) {
		f := funcFake(func(_ gdurunner.Cmd, stdout, _ io.Writer) error {
			scriptOut(stdout, "pod/other-app-6f7d8b9c5-abcde\n")
			return nil
		})
		var code int
		stderr := capturetest.Stderr(t, func() {
			code = dispatch([]string{"status", "container", "-e", envPath, "--platform", "kubernetes"}, testApp(f))
		})
		if code != 1 {
			t.Fatalf("exit=%d, want 1", code)
		}
		for _, want := range []string{"no pods found for deployment/solmq-connector", `"prod"`, "--pod"} {
			if !strings.Contains(stderr, want) {
				t.Errorf("the error should carry %q, got:\n%s", want, stderr)
			}
		}
		if strings.Contains(stderr, "does not exist") || strings.Contains(stderr, "no deployment") {
			t.Errorf("a name listing cannot tell no pods from no deployment, got:\n%s", stderr)
		}
		if len(f.Calls()) != 1 {
			t.Errorf("nothing is read when no pod fits, got %d calls", len(f.Calls()))
		}
	})

	t.Run("the read is refused", func(t *testing.T) {
		f := funcFake(func(_ gdurunner.Cmd, _, stderr io.Writer) error {
			scriptOut(stderr, forbiddenRead)
			return runnertest.Exit("exit status 1", 1)
		})
		var code int
		stderr := capturetest.Stderr(t, func() {
			code = dispatch([]string{"status", "container", "-e", envPath, "--platform", "kubernetes"}, testApp(f))
		})
		if code != 1 {
			t.Fatalf("exit=%d, want 1", code)
		}
		if !strings.Contains(stderr, "listing pods:") || !strings.Contains(stderr, "forbidden") {
			t.Errorf("the refusal should be reported in the cluster's words, got:\n%s", stderr)
		}
	})

	t.Run("no namespace to list in", func(t *testing.T) {
		bare := t.TempDir()
		filetest.Write(t, bare, "env.yaml", sharedEnv+"\nkubernetes:\n  name: solmq-connector\n")
		f := funcFake(func(_ gdurunner.Cmd, _, _ io.Writer) error { return nil })
		var code int
		stderr := capturetest.Stderr(t, func() {
			code = dispatch([]string{"status", "container", "-e", filepath.Join(bare, "env.yaml"), "--platform", "kubernetes"}, testApp(f))
		})
		if code != 2 {
			t.Fatalf("exit=%d, want 2: the run was not told where to look", code)
		}
		if !strings.Contains(stderr, "no namespace") || !strings.Contains(stderr, namespaceFlagName) {
			t.Errorf("the error should say how to name a namespace, got:\n%s", stderr)
		}
		if len(f.Calls()) != 0 {
			t.Errorf("nothing may run, got %d calls", len(f.Calls()))
		}
	})
}

// ---- the application view -------------------------------------------------------

// TestStatusApplicationViewRunsTheScriptAndRendersItsFacts covers the path this
// verb has always had, now rendered from the parsed model rather than echoed
// verbatim: the values line up, and the banner is unchanged.
func TestStatusApplicationViewRunsTheScriptAndRendersItsFacts(t *testing.T) {
	q := queueFake([]queuedResp{
		{onePodJSON, nil}, // get pods
		{appReport + "workflows:\n   0: running\n  10: stopped\n", nil}, // run
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "application", "--platform", "kubernetes", "--pod", "pod-a"}, testApp(q))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	want := "=== kubernetes  pod-a ======================================\n" +
		"       leader-election mode  : active_standby\n" +
		"       leader-election state : active\n" +
		"[ ok ] health                : UP\n" +
		"       workflows\n" +
		"[ ok ]   0  : running\n" +
		"[warn]   10 : stopped\n" +
		"--- summary ------------------------------------------------\n" +
		"[ ok ] status: 2 ok, 1 warn, 0 skip, 0 fail\n"
	if stdout != want {
		t.Errorf("stdout =\n%q\nwant\n%q", stdout, want)
	}
	// The application view prints no table, even though it collected the engine
	// facts it needs to explain a failure.
	if strings.Contains(stdout, "STATE") {
		t.Errorf("the application view must not print the container table, got:\n%s", stdout)
	}
}

// TestStatusApplicationDetailsAddsTheEnrichmentLines covers -d on the
// application side: the script always prints every line it can, and the level
// decides which of them reach the operator.
func TestStatusApplicationDetailsAddsTheEnrichmentLines(t *testing.T) {
	full := appReport +
		"health components:\n  solace: UP\n  ibmmq: UP\n" +
		"uptime: 3d 4h 31m\nversion: 2.14.1\njava: openjdk 17.0.9\n" +
		"config: /app/external/spring/config/application.yml\n" +
		"heap: 432013312 of 1073741824\n"

	// report returns what was printed and the argv the script was run with.
	report := func(args ...string) (string, []string) {
		q := queueFake([]queuedResp{{onePodJSON, nil}, {full, nil}})
		out := capturetest.Stdout(t, func() {
			if code := dispatch(args, testApp(q)); code != 0 {
				t.Fatalf("%v: exit=%d, want 0", args, code)
			}
		})
		return out, q.Last().Argv
	}

	details, argv := report("status", "app", "-d", "--platform", "kubernetes", "--pod", "pod-a")
	// The details level asks the script for what it renders, so the script
	// spends its extra actuator calls and the JVM start only here. Both levels
	// ask for the raw documents the connection verdict is read from.
	if !slices.Contains(argv, statusscript.DetailsArg) || !slices.Contains(argv, statusscript.RawArg) {
		t.Errorf("-d should run the script with %s and %s, got argv %v", statusscript.DetailsArg, statusscript.RawArg, argv)
	}
	for _, want := range []string{
		"uptime", "3d 4h 31m",
		"version", "2.14.1",
		"java", "openjdk 17.0.9",
		"config", "/app/external/spring/config/application.yml",
		// The script hands over raw bytes on purpose; the rendering happens here.
		"heap", "412Mi of 1Gi (40%)",
		"health components", "[ ok ]   solace : UP", "[ ok ]   ibmmq  : UP",
	} {
		if !strings.Contains(details, want) {
			t.Errorf("details block is missing %q, got:\n%s", want, details)
		}
	}

	// The basic level prints none of it, even from a script that still reports
	// it: an instance deployed by an older release ignores the argument.
	basic, argv := report("status", "app", "--platform", "kubernetes", "--pod", "pod-a")
	if slices.Contains(argv, statusscript.DetailsArg) || !slices.Contains(argv, statusscript.RawArg) {
		t.Errorf("the basic level must ask for %s and not for the details calls, got argv %v", statusscript.RawArg, argv)
	}
	for _, mustNot := range []string{"uptime", "version", "java", "config", "heap", "health components"} {
		if strings.Contains(basic, mustNot) {
			t.Errorf("the basic level must not carry %q, got:\n%s", mustNot, basic)
		}
	}
}

// TestStatusFailedScriptRunStillGetsItsOwnBlock is the other half of the
// rework: an instance whose script could not run keeps its banner, with the
// failure as a body line under the container facts that explain it. Before this
// change that instance produced one stderr line and no block at all.
func TestStatusFailedScriptRunStillGetsItsOwnBlock(t *testing.T) {
	a := testApp(nil)
	withScriptWorkers(&a, 1) // the answers below are in report order
	q := queueFake([]queuedResp{
		{podsJSON, nil},  // get pods: pod-a fine, pod-b crash looping
		{appReport, nil}, // pod-a run
		{"command terminated with exit code 126\n", fmt.Errorf("exit status 126")}, // pod-b run
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "all", "--platform", "kubernetes", "--pod", "pod-a", "--pod", "pod-b"}, a.withRunner(q))
	})
	if code != 1 {
		t.Fatalf("exit=%d, want 1 (an instance that could not be run)", code)
	}
	if !strings.Contains(stdout, "=== kubernetes  prod / pod-b ====") {
		t.Errorf("the failed instance needs its own banner, got:\n%s", stdout)
	}
	if !strings.Contains(stdout, "[fail] could not run the status script") {
		t.Errorf("the failure belongs in the block, got:\n%s", stdout)
	}
	// And the table above it says why: restarting, 7 restarts.
	if !strings.Contains(stdout, "restarting (CrashLoopBackOff)") {
		t.Errorf("the container facts should explain it, got:\n%s", stdout)
	}
	// A reachable instance in the same run still reports normally.
	if !strings.Contains(stdout, "=== kubernetes  prod / pod-a ====") {
		t.Errorf("one failure must not hide the rest, got:\n%s", stdout)
	}
}

func TestStatusInstallPaths(t *testing.T) {
	base := func(extra ...queuedResp) *runnertest.Fake {
		return queueFake(append([]queuedResp{
			{onePodJSON, nil},                       // get pods
			{runner.ScriptAbsentMarker + "\n", nil}, // run: the script is absent
		}, extra...))
	}

	t.Run("--install installs without asking", func(t *testing.T) {
		q := base(queuedResp{"", nil}, queuedResp{appReport, nil})
		capturetest.Stdout(t, func() {
			if code := dispatch([]string{"status", "app", "--install", "--platform", "kubernetes", "--pod", "pod-a"}, testApp(q)); code != 0 {
				t.Fatalf("exit=%d, want 0", code)
			}
		})
		if len(q.Calls()) != 4 {
			t.Fatalf("want 4 calls (get, run finding it absent, install, run), got %d: %+v", len(q.Calls()), q.Calls())
		}
	})

	t.Run("prompt answered yes installs", func(t *testing.T) {
		a := testApp(nil)
		withPrompter(&a, true, "y\n")
		q := base(queuedResp{"", nil}, queuedResp{appReport, nil})
		capturetest.Stdout(t, func() {
			if code := dispatch([]string{"status", "app", "--platform", "kubernetes", "--pod", "pod-a"}, a.withRunner(q)); code != 0 {
				t.Fatalf("exit=%d, want 0", code)
			}
		})
		if len(q.Calls()) != 4 {
			t.Fatalf("want 4 calls, got %d: %+v", len(q.Calls()), q.Calls())
		}
	})

	t.Run("prompt declined skips the instance and exits 0", func(t *testing.T) {
		a := testApp(nil)
		withPrompter(&a, true, "n\n")
		q := base()
		var code int
		stdout := capturetest.Stdout(t, func() {
			code = dispatch([]string{"status", "app", "--platform", "kubernetes", "--pod", "pod-a"}, a.withRunner(q))
		})
		if code != 0 {
			t.Fatalf("exit=%d, want 0 (a declined question is exit 0, nothing failed)", code)
		}
		// The reason travels with the instance, as a skip row, not on stderr where
		// nothing explains it.
		if !strings.Contains(stdout, "[skip] the status script is not installed") || strings.Contains(stdout, "[fail]") {
			t.Errorf("the skip should be reported in the block, got:\n%s", stdout)
		}
		if len(q.Calls()) != 2 {
			t.Fatalf("nothing should be installed or run, got %d calls: %+v", len(q.Calls()), q.Calls())
		}
	})
}

// TestStatusInstallPromptNonTTYRefusesWithInstallHint is the confirmInstall
// counterpart to TestPlatformMenuNonTTYRefusesWithPlatformHint: the install
// confirmation shares the same prompter, so it must refuse rather than block
// on a read that would never return, and point at --install.
func TestStatusInstallPromptNonTTYRefusesWithInstallHint(t *testing.T) {
	a := testApp(nil)
	withPrompter(&a, false, "")

	q := queueFake([]queuedResp{
		{onePodJSON, nil},
		{runner.ScriptAbsentMarker + "\n", nil},
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "app", "--platform", "kubernetes", "--pod", "pod-a"}, a.withRunner(q))
	})
	if code != 1 {
		t.Fatalf("exit=%d, want 1", code)
	}
	if !strings.Contains(stdout, "pass --install") {
		t.Errorf("the refusal should give the way out, pass --install, got:\n%s", stdout)
	}
	if len(q.Calls()) != 2 {
		t.Fatalf("nothing installed or run, got %d calls: %+v", len(q.Calls()), q.Calls())
	}
}

// TestConfirmInstallWaysOut covers the three answers of the install question
// (Prompter.Confirm): --install approves without reading a line, a terminal is
// asked and only y or yes installs, and with no terminal and no --install the error
// carries the way out in the tool's own words.
func TestConfirmInstallWaysOut(t *testing.T) {
	missing := []string{"pod-a", "pod-b"}

	t.Run("approved by --install reads nothing", func(t *testing.T) {
		a := testApp(nil)
		out := withPrompter(&a, false, "")
		ok, err := confirmInstall(a.prompter, missing, true)
		if err != nil || !ok {
			t.Fatalf("= %v, %v, want true, nil", ok, err)
		}
		if out.Len() != 0 {
			t.Errorf("an approved install asks nothing, got %q", out.String())
		}
	})

	t.Run("no terminal and not approved names pass --install", func(t *testing.T) {
		a := testApp(nil)
		out := withPrompter(&a, false, "y\n")
		ok, err := confirmInstall(a.prompter, missing, false)
		if ok || err == nil {
			t.Fatalf("= %v, %v, want false and an error", ok, err)
		}
		for _, want := range []string{"the status script install", "pass --install"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("the error should carry %q, got %v", want, err)
			}
		}
		if out.Len() != 0 {
			t.Errorf("nothing may be asked without a terminal, got %q", out.String())
		}
	})

	for _, c := range []struct {
		name, input string
		want        bool
	}{
		{"y installs", "y\n", true},
		{"YES installs", "YES\n", true},
		{"n declines", "n\n", false},
		{"a blank line declines", "\n", false},
	} {
		t.Run("terminal: "+c.name, func(t *testing.T) {
			a := testApp(nil)
			out := withPrompter(&a, true, c.input)
			ok, err := confirmInstall(a.prompter, missing, false)
			if err != nil || ok != c.want {
				t.Fatalf("= %v, %v, want %v, nil", ok, err, c.want)
			}
			if !strings.Contains(out.String(), "pod-a, pod-b") {
				t.Errorf("the question should name the instances, got %q", out.String())
			}
		})
	}
}

// TestStatusScriptStillMissingAfterInstallFails covers an install that reported
// success while the run after it still found nothing at the path: the instance
// says so in its block and the run exits 1, rather than being offered the same
// install again.
func TestStatusScriptStillMissingAfterInstallFails(t *testing.T) {
	q := queueFake([]queuedResp{
		{onePodJSON, nil},
		{runner.ScriptAbsentMarker + "\n", nil}, // run: absent
		{"", nil},                               // install
		{runner.ScriptAbsentMarker + "\n", nil}, // run: still absent
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "app", "--install", "--platform", "kubernetes", "--pod", "pod-a"}, testApp(q))
	})
	if code != 1 {
		t.Fatalf("exit=%d, want 1", code)
	}
	if !strings.Contains(stdout, "[fail] the status script is still missing after the install") {
		t.Errorf("the instance should say the install did not take, got:\n%s", stdout)
	}
	if len(q.Calls()) != 4 {
		t.Fatalf("want 4 calls (get, run, install, run) and no second install, got %d: %+v", len(q.Calls()), q.Calls())
	}
}

// TestStatusStandbyIsAnAnswerNotAFailure keeps the contract the whole verb is
// built on: the script always exits 0 and carries the state in its output, so a
// standby instance prints like any other and the run still exits 0.
func TestStatusStandbyIsAnAnswerNotAFailure(t *testing.T) {
	a := testApp(nil)
	withScriptWorkers(&a, 1) // the answers below are in report order
	q := queueFake([]queuedResp{
		{podsJSON, nil},
		{"leader-election mode: active_standby\nleader-election state: standby\n", nil},
		{"leader-election mode: active_standby\nleader-election state: active\n", nil},
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "app", "--platform", "kubernetes", "--pod", "pod-a", "--pod", "pod-b"}, a.withRunner(q))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0 (standby is an answer, not a failure)", code)
	}
	for _, want := range []string{"leader-election state : standby", "leader-election state : active"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout missing %q, got:\n%s", want, stdout)
		}
	}
}

// reconnectingReport is the script's --raw report from an instance whose MQ
// binder is reconnecting, with workflow 0 riding on it in the given state.
func reconnectingReport(leState, wfState string) string {
	doc := `{"status":"RECONNECTING","components":{"binders":{"status":"RECONNECTING","components":{` +
		`"mq-conn-1":{"status":"RECONNECTING","details":{"error":"JMSWMQ0018: Failed to connect to queue manager 'QM1'"}},` +
		`"prod-solace":{"status":"UP"}}}}}`
	return "leader-election mode: active_standby\nleader-election state: " + leState + "\n" +
		"health: RECONNECTING\nhealth-detail: " + doc + "\nhealth-json: " + doc + "\n" +
		"binding: input-0 mq-conn-1\nbinding: output-0 prod-solace\n" +
		"workflows:\n  0: " + wfState + "\n"
}

// TestStatusRunningWorkflowNotConnectedFailsTheRun covers the one answer the
// report treats as a failure: a workflow that reads running while a connection
// it rides on is not UP. The row says which connection, the basic level shows
// the failing binder with its error, and the run exits 1. A standby beside the
// same binder is an answer, since its workflows are stopped.
func TestStatusRunningWorkflowNotConnectedFailsTheRun(t *testing.T) {
	run := func(t *testing.T, leState, wfState string) (string, int) {
		t.Helper()
		q := queueFake([]queuedResp{{onePodJSON, nil}, {reconnectingReport(leState, wfState), nil}})
		var code int
		stdout := capturetest.Stdout(t, func() {
			code = dispatch([]string{"status", "app", "--platform", "kubernetes", "--pod", "pod-a"}, testApp(q))
		})
		return stdout, code
	}

	t.Run("active", func(t *testing.T) {
		stdout, code := run(t, "active", "running")
		if code != 1 {
			t.Errorf("exit=%d, want 1 for a running workflow that is not connected", code)
		}
		for _, want := range []string{
			"       connections\n[warn]   mq-conn-1 : RECONNECTING  JMSWMQ0018: Failed to connect to queue manager 'QM1'\n",
			"[fail]   0 : running (mq-conn-1: RECONNECTING)\n",
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("stdout missing %q, got:\n%s", want, stdout)
			}
		}
	})

	t.Run("stopped workflow on a standby", func(t *testing.T) {
		stdout, code := run(t, "standby", "stopped")
		if code != 0 {
			t.Errorf("exit=%d, want 0: a stopped workflow holds no connection to judge", code)
		}
		if !strings.Contains(stdout, "[warn]   0 : stopped\n") || strings.Contains(stdout, "(mq-conn-1") {
			t.Errorf("a stopped workflow must not be marked, got:\n%s", stdout)
		}
	})
}

// TestStatusRawPrintsTheHealthDocumentInFull covers status --raw: the health
// document the instance answered is printed whole under its block, and is the
// healthDocument object of the JSON output. Without --raw neither appears, and
// an instance whose script sent no document says so instead of printing
// nothing.
func TestStatusRawPrintsTheHealthDocumentInFull(t *testing.T) {
	run := func(t *testing.T, report string, args ...string) (string, int) {
		t.Helper()
		q := queueFake([]queuedResp{{onePodJSON, nil}, {report, nil}})
		var code int
		stdout := capturetest.Stdout(t, func() {
			code = dispatch(append([]string{"status", "app", "--platform", "kubernetes", "--pod", "pod-a"}, args...), testApp(q))
		})
		return stdout, code
	}

	t.Run("table", func(t *testing.T) {
		stdout, _ := run(t, reconnectingReport("active", "running"), "--raw")
		for _, want := range []string{
			"       health document\n         {\n           \"status\": \"RECONNECTING\",\n",
			"\"error\": \"JMSWMQ0018: Failed to connect to queue manager 'QM1'\"",
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("stdout missing %q, got:\n%s", want, stdout)
			}
		}
		// The document in full makes the one-line copy redundant.
		if strings.Contains(stdout, "health-detail") {
			t.Errorf("health-detail must give way to the full document, got:\n%s", stdout)
		}
	})

	t.Run("json", func(t *testing.T) {
		stdout, _ := run(t, reconnectingReport("active", "running"), "--raw", "--output", "json")
		var doc struct {
			Instances []struct {
				Application struct {
					HealthDocument map[string]any `json:"healthDocument"`
				} `json:"application"`
			} `json:"instances"`
		}
		if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
			t.Fatalf("stdout must be one json document: %v\n%s", err, stdout)
		}
		if len(doc.Instances) != 1 || doc.Instances[0].Application.HealthDocument["status"] != "RECONNECTING" {
			t.Errorf("healthDocument should be the instance's document as an object, got:\n%s", stdout)
		}
	})

	t.Run("without raw", func(t *testing.T) {
		stdout, _ := run(t, reconnectingReport("active", "running"), "--output", "json")
		if strings.Contains(stdout, "healthDocument") {
			t.Errorf("the document is only kept under --raw, got:\n%s", stdout)
		}
		table, _ := run(t, reconnectingReport("active", "running"))
		if strings.Contains(table, "health document") {
			t.Errorf("the document is only printed under --raw, got:\n%s", table)
		}
	})

	t.Run("an older script sends no document", func(t *testing.T) {
		stdout, code := run(t, appReport, "--raw")
		if code != 0 {
			t.Errorf("exit=%d, want 0: a missing document is a note, not a failure", code)
		}
		if !strings.Contains(stdout, "[warn] no health document from this instance") {
			t.Errorf("the missing document should be said in the block, got:\n%s", stdout)
		}
	})
}

// podListJSON is onePodJSON's running pod under each of names, for a test that
// needs more instances than the fixed fixtures carry.
func podListJSON(names ...string) string {
	item := strings.TrimSuffix(strings.TrimPrefix(onePodJSON, `{"items":[`), `]}`)
	items := make([]string, len(names))
	for i, n := range names {
		items[i] = strings.Replace(item, `"name":"pod-a"`, `"name":"`+n+`"`, 1)
	}
	return `{"items":[` + strings.Join(items, ",") + `]}`
}

// newTargetFake is a fake that answers each exec with a report naming the pod it reached,
// and any other call with its pod list. It is safe to call from several goroutines at once
// and counts how many execs are in flight together. It holds the first `together` execs
// until that many have arrived, which a serial run never reaches, and records a timeout
// instead of hanging when they do not. seen reports the most execs in flight at once and
// whether the rendezvous timed out.
func newTargetFake(pods string, together int) (f *runnertest.Fake, seen func() (maxInFlight int, timedOut bool)) {
	var (
		mu                sync.Mutex
		arrived, inFlight int
		maxSeen           int
		timedOut          bool
	)
	met := make(chan struct{})
	f = &runnertest.Fake{NoAttach: true, Script: func(_ int, c runnertest.Call) runnertest.Reply {
		if len(c.Argv) < 3 || c.Argv[1] != "exec" {
			return runnertest.Reply{Stdout: pods}
		}
		pod := c.Argv[2]
		mu.Lock()
		arrived++
		inFlight++
		maxSeen = max(maxSeen, inFlight)
		if arrived == together {
			close(met)
		}
		mu.Unlock()
		if together > 0 {
			select {
			case <-met:
			case <-time.After(5 * time.Second):
				mu.Lock()
				timedOut = true
				mu.Unlock()
			}
		}
		mu.Lock()
		inFlight--
		mu.Unlock()
		return runnertest.Reply{Stdout: "leader-election mode: mode-" + pod + "\nleader-election state: active\n"}
	}}
	seen = func() (int, bool) {
		mu.Lock()
		defer mu.Unlock()
		return maxSeen, timedOut
	}
	return f, seen
}

// TestStatusRunsTheScriptsConcurrently covers the batch the application half
// runs in: the execs overlap, never more of them than the worker limit, and
// each answer still lands on the instance that gave it.
func TestStatusRunsTheScriptsConcurrently(t *testing.T) {
	names := []string{"pod-a", "pod-b", "pod-c", "pod-d", "pod-e"}
	a := testApp(nil)
	withScriptWorkers(&a, 2)
	r, seen := newTargetFake(podListJSON(names...), 2)
	args := []string{"status", "app", "--output", "json", "--platform", "kubernetes"}
	for _, n := range names {
		args = append(args, "--pod", n)
	}
	var code int
	stdout := capturetest.Stdout(t, func() { code = dispatch(args, a.withRunner(r)) })
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	maxInFlight, timedOut := seen()
	if timedOut {
		t.Error("the first two execs never overlapped: the scripts ran one after another")
	}
	if maxInFlight != 2 {
		t.Errorf("%d execs were in flight at once, want exactly the 2-worker limit", maxInFlight)
	}
	var doc struct {
		Instances []struct {
			Name        string `json:"name"`
			Application struct {
				Mode string `json:"leaderElectionMode"`
			} `json:"application"`
		} `json:"instances"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("stdout must be one json document: %v\n%s", err, stdout)
	}
	if len(doc.Instances) != len(names) {
		t.Fatalf("want %d instances, got %d:\n%s", len(names), len(doc.Instances), stdout)
	}
	for _, inst := range doc.Instances {
		if inst.Application.Mode != "mode-"+inst.Name {
			t.Errorf("%s carries %q, another instance's answer", inst.Name, inst.Application.Mode)
		}
	}
}

// ---- the verdict rows and the exit code ----------------------------------------------

// dockerInspectWith is dockerInspect with its state and health spelled out, for the cases
// where the verdict on the container is the point.
func dockerInspectWith(state, health string) string {
	return strings.Replace(strings.Replace(dockerInspect, `"Status":"running"`, `"Status":"`+state+`"`, 1),
		`"Health":{"Status":"healthy"}`, `"Health":{"Status":"`+health+`"}`, 1)
}

// TestStatusContainerFailRowsExitOne pins choice 1a on docker: a container that is stopped
// or whose own health check fails is a [fail] row and exits 1, one that is only starting
// is a [warn] row and exits 0, and the summary says which.
func TestStatusContainerFailRowsExitOne(t *testing.T) {
	cases := []struct {
		name, state, health string
		wantCode            int
		wantRow, wantTally  string
	}{
		{"exited", "exited", "healthy", 1, "[fail] solmq-connector", "0 ok, 0 warn, 0 skip, 1 fail"},
		{"unhealthy", "running", "unhealthy", 1, "[fail] solmq-connector", "0 ok, 0 warn, 0 skip, 1 fail"},
		{"starting", "running", "starting", 0, "[warn] solmq-connector", "0 ok, 1 warn, 0 skip, 0 fail"},
		{"healthy", "running", "healthy", 0, "[ ok ] solmq-connector", "1 ok, 0 warn, 0 skip, 0 fail"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			q := queueFake([]queuedResp{{"", nil}, {dockerInspectWith(c.state, c.health), nil}})
			var code int
			stdout := capturetest.Stdout(t, func() {
				code = dispatch([]string{"status", "container", "--platform", "docker", "--container", "solmq-connector"}, testApp(q))
			})
			if code != c.wantCode {
				t.Errorf("exit=%d, want %d", code, c.wantCode)
			}
			if !strings.Contains(stdout, c.wantRow) || !strings.Contains(stdout, "status: "+c.wantTally) {
				t.Errorf("want the row %q and the tally %q, got:\n%s", c.wantRow, c.wantTally, stdout)
			}
		})
	}
}

// TestStatusJSONCountsTheRowsButPrintsNoneOfThem is the --output json half of the exit rule:
// the exit code follows the [fail] rows the table would have printed, while stdout stays
// the one document, with no row and no summary line in it.
func TestStatusJSONCountsTheRowsButPrintsNoneOfThem(t *testing.T) {
	q := queueFake([]queuedResp{{podsJSON, nil}})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "container", "--output", "json", "--platform", "kubernetes", "--pod", "pod-a", "--pod", "pod-b"}, testApp(q))
	})
	if code != 1 {
		t.Errorf("exit=%d, want 1: pod-b is a crash loop", code)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("stdout must stay one json document: %v\n%s", err, stdout)
	}
	if strings.Contains(stdout, "--- summary") || strings.Contains(stdout, "[fail]") {
		t.Errorf("the json document carries no row and no summary, got:\n%s", stdout)
	}
}

// TestWatchStatusEndsWithZeroWhateverTheRowsSay covers the watch rule: every frame is a full
// report with its own summary, a [fail] row in it included, and the loop still ends with 0.
func TestWatchStatusEndsWithZeroWhateverTheRowsSay(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sleep, _ := watchtest.StopAfter(1, cancel)
	r := queueFake([]queuedResp{{dockerInspectWith("exited", "healthy"), nil}})
	c, o := watchTestCollector(r, statusreport.ViewContainer)
	var out bytes.Buffer
	code := watchStatus(ctx, o, c, watchIO{out: &out, sleep: sleep})
	if code != 0 {
		t.Errorf("exit=%d, want 0", code)
	}
	if got := out.String(); !strings.Contains(got, "[fail] solmq-connector") || !strings.Contains(got, "[fail] status: 0 ok, 0 warn, 0 skip, 1 fail") {
		t.Errorf("the frame should carry the row and its summary, got:\n%s", got)
	}
}

// TestStatusCollectorWithoutAWriterStillReturnsItsExitCode covers a collector built with no
// stderr writer: the closing line is discarded, and the exit code is still the error's.
func TestStatusCollectorWithoutAWriterStillReturnsItsExitCode(t *testing.T) {
	c := &statusCollector{}
	if c.errSink() != nil {
		t.Error("no writer means no sink")
	}
	if code := c.finish(errors.New("engine down")); code != 1 {
		t.Errorf("exit=%d, want 1", code)
	}
	if code := c.finish(exitcode.Usagef("bad flag")); code != 2 {
		t.Errorf("exit=%d, want 2 for a usage error", code)
	}
}

// TestPrintNodesPrintsEveryKindThroughTheSink is the printer on plain data: a section, a
// table, rows on one key width, a note of each level, a group one indent further in and a
// raw line, with a blank line between two sections and the tagged rows counted.
func TestPrintNodesPrintsEveryKindThroughTheSink(t *testing.T) {
	nodes := []statusreport.Node{
		{Kind: statusreport.NodeSection, Title: "one", Nodes: []statusreport.Node{
			{Kind: statusreport.NodeTable, Header: []string{"NAME"}, Rows: []output.Row{{Level: output.LevelOK, Cells: []string{"a"}}}},
			{Kind: statusreport.NodeRow, Level: output.LevelNone, Key: "k", Value: "v"},
			{Kind: statusreport.NodeRow, Level: output.LevelWarn, Key: "longer", Value: "w"},
			{Kind: statusreport.NodeNote, Level: output.LevelOK, Text: "fine"},
			{Kind: statusreport.NodeNote, Level: output.LevelWarn, Text: "careful"},
			{Kind: statusreport.NodeNote, Level: output.LevelFail, Text: "broken"},
			{Kind: statusreport.NodeNote, Level: output.LevelSkip, Text: "left out"},
			{Kind: statusreport.NodeNote, Level: output.LevelInfo, Text: "fyi"},
			{Kind: statusreport.NodeGroup, Title: "grp", Nodes: []statusreport.Node{
				{Kind: statusreport.NodeRow, Level: output.LevelFail, Key: "x", Value: "y"},
			}},
			{Kind: statusreport.NodeLine, Text: "  raw %s line"},
		}},
		{Kind: statusreport.NodeSection, Title: "two"},
	}
	var buf bytes.Buffer
	var tally output.Tally
	printNodes(output.New(&buf).Counting(&tally), nodes)
	want := "=== one ====================================================\n" +
		"       NAME\n" +
		"[ ok ] a\n" +
		"       k      : v\n" +
		"[warn] longer : w\n" +
		"[ ok ] fine\n" +
		"[warn] careful\n" +
		"[fail] broken\n" +
		"[skip] left out\n" +
		"[info] fyi\n" +
		"       grp\n" +
		"[fail]   x : y\n" +
		"  raw %s line\n" +
		"\n" +
		"=== two ====================================================\n"
	if buf.String() != want {
		t.Errorf("printed:\n%q\nwant:\n%q", buf.String(), want)
	}
	if !tally.Failed() {
		t.Error("the fail rows should have been counted")
	}
}

// ---- output format ---------------------------------------------------------------

// TestStatusJSONOutputIsOneDocument covers --output json: the same model the
// tables render, as one parseable document on stdout.
func TestStatusJSONOutputIsOneDocument(t *testing.T) {
	q := queueFake([]queuedResp{
		{onePodJSON, nil},
		{appReport, nil},
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "all", "--output", "json", "--platform", "kubernetes", "--pod", "pod-a"}, testApp(q))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("stdout must be one json document: %v\n%s", err, stdout)
	}
	if doc["schemaVersion"] != float64(statusreport.SchemaVersion) {
		t.Errorf("schemaVersion = %v", doc["schemaVersion"])
	}
	insts, ok := doc["instances"].([]any)
	if !ok || len(insts) != 1 {
		t.Fatalf("instances = %v", doc["instances"])
	}
	inst := insts[0].(map[string]any)
	if inst["name"] != "pod-a" {
		t.Errorf("name = %v", inst["name"])
	}
	if _, ok := inst["container"]; !ok {
		t.Error("the container half belongs in the document")
	}
	if _, ok := inst["application"]; !ok {
		t.Error("the application half belongs in the document")
	}
}

// TestStatusImageMismatchIsReportedAtBothLevels covers the failed-rollout
// finding: a pod still on the old tag looks healthy in every other line of the
// report, so the comparison against `image:` in env.yaml has to surface at the
// basic level too -- where the per-instance detail block is not printed at all.
func TestStatusImageMismatchIsReportedAtBothLevels(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "env.yaml")
	env := "image:\n  name: solace/x\n  tag: \"2.15.0\"\nkubernetes:\n  name: solmq-connector\n  namespace: prod\n"
	if err := os.WriteFile(envPath, []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	deployment := `{"kind":"Deployment","metadata":{"name":"solmq-connector"},"spec":{"replicas":1},"status":{"readyReplicas":1,"updatedReplicas":1,"availableReplicas":1}}`

	t.Run("basic reports it as a note", func(t *testing.T) {
		q := queueFake([]queuedResp{{onePodJSON, nil}, {deployment, nil}})
		var code int
		stdout := capturetest.Stdout(t, func() {
			code = dispatch([]string{"status", "container", "-e", envPath, "--platform", "kubernetes", "--pod", "pod-a"}, testApp(q))
		})
		if code != 0 {
			t.Fatalf("exit=%d, want 0 (a wrong image is a finding, not a failed run)", code)
		}
		for _, want := range []string{"[warn] ", "not running the image env.yaml configures", "solace/x:2.15.0", "--details"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("the note should carry %q, got:\n%s", want, stdout)
			}
		}
	})

	t.Run("details reports it per instance", func(t *testing.T) {
		q := queueFake([]queuedResp{
			{onePodJSON, nil}, {deployment, nil},
			{"pod-a   connector   120m   512Mi\n", nil}, // top
		})
		var code int
		stdout := capturetest.Stdout(t, func() {
			code = dispatch([]string{"status", "container", "-d", "-e", envPath, "--platform", "kubernetes", "--pod", "pod-a"}, testApp(q))
		})
		if code != 0 {
			t.Fatalf("exit=%d, want 0", code)
		}
		if !strings.Contains(stdout, "[warn]   image-expected : solace/x:2.15.0") {
			t.Errorf("the per-instance line is missing, got:\n%s", stdout)
		}
		// One statement of the finding, not two.
		if strings.Contains(stdout, "instance(s) are not running") {
			t.Errorf("the run-level note is redundant at the details level, got:\n%s", stdout)
		}
	})

	t.Run("a matching image says nothing at all", func(t *testing.T) {
		matching := "image:\n  name: solace/x\n  tag: \"2.14.1\"\nkubernetes:\n  name: solmq-connector\n"
		matchPath := filepath.Join(dir, "match.yaml")
		if err := os.WriteFile(matchPath, []byte(matching), 0o600); err != nil {
			t.Fatal(err)
		}
		q := queueFake([]queuedResp{{onePodJSON, nil}, {deployment, nil}})
		var code int
		stdout := capturetest.Stdout(t, func() {
			code = dispatch([]string{"status", "container", "-e", matchPath, "--platform", "kubernetes", "--pod", "pod-a"}, testApp(q))
		})
		if code != 0 {
			t.Fatalf("exit=%d, want 0", code)
		}
		if strings.Contains(stdout, "not running the image") {
			t.Errorf("a correct image must be silent, got:\n%s", stdout)
		}
	})
}

// TestStatusDockerProjectMismatchIsReported covers the compose-project finding.
// A stack brought up before docker.projectName existed is labelled with the
// basename of the directory its compose file was in, so `remove` -- which runs
// `compose down` against the configured project -- would tear down nothing and
// still report success. Nothing else in the report would say so, which is why
// the mismatch is a note.
func TestStatusDockerProjectMismatchIsReported(t *testing.T) {
	dir := t.TempDir()
	// dockerInspect labels the container with project "eg"; each env below names a
	// different project, so the arms differ only in whether they agree with it.
	writeEnv := func(t *testing.T, name, project string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		env := "image:\n  name: solace/x\n  tag: \"2.14.1\"\ndocker:\n  cli: docker\n  name: solmq-connector\n  projectName: " + project + "\n"
		if err := os.WriteFile(path, []byte(env), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	t.Run("a different project is a note", func(t *testing.T) {
		envPath := writeEnv(t, "other.yaml", "solace-ibmmq-connectors")
		q := queueFake([]queuedResp{{"", nil}, {dockerInspect, nil}})
		var code int
		stdout := capturetest.Stdout(t, func() {
			code = dispatch([]string{"status", "container", "-e", envPath, "--platform", "docker", "--container", "solmq-connector"}, testApp(q))
		})
		if code != 0 {
			t.Fatalf("exit=%d, want 0 (a project mismatch is a finding, not a failed run)", code)
		}
		// The note must name both projects and the way out, so an operator can act
		// on it without reading the source.
		for _, want := range []string{"status:", "compose project", "eg", "solace-ibmmq-connectors", "docker.projectName"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("the note should carry %q, got:\n%s", want, stdout)
			}
		}
	})

	t.Run("the configured project says nothing at all", func(t *testing.T) {
		envPath := writeEnv(t, "match.yaml", "eg")
		q := queueFake([]queuedResp{{"", nil}, {dockerInspect, nil}})
		var code int
		stdout := capturetest.Stdout(t, func() {
			code = dispatch([]string{"status", "container", "-e", envPath, "--platform", "docker", "--container", "solmq-connector"}, testApp(q))
		})
		if code != 0 {
			t.Fatalf("exit=%d, want 0", code)
		}
		if strings.Contains(stdout, "compose project") {
			t.Errorf("a matching project must be silent, got:\n%s", stdout)
		}
	})

	// A container compose never created carries no project label at all. That is
	// not the wrong project, it is a container outside compose entirely, and
	// reporting it as drift would be the likeliest false positive.
	t.Run("no compose label is not a mismatch", func(t *testing.T) {
		envPath := writeEnv(t, "nolabel.yaml", "solace-ibmmq-connectors")
		bare := `[{"Name":"/solmq-connector","State":{"Status":"running","StartedAt":"2026-08-18T04:12:07Z"},
		  "RestartCount":0,"Config":{"Image":"solace/x:2.14.1"},"HostConfig":{}}]`
		q := queueFake([]queuedResp{{"", nil}, {bare, nil}})
		var code int
		stdout := capturetest.Stdout(t, func() {
			code = dispatch([]string{"status", "container", "-e", envPath, "--platform", "docker", "--container", "solmq-connector"}, testApp(q))
		})
		if code != 0 {
			t.Fatalf("exit=%d, want 0", code)
		}
		if strings.Contains(stdout, "compose project") {
			t.Errorf("an unlabelled container must be silent, got:\n%s", stdout)
		}
	})
}

// TestStatusDockerDetailsAddsDigestAndStats covers what --details costs on
// docker and podman: the digest lives on the image rather than on the container
// there, so it is a second call, and the resource sample is a third.
func TestStatusDockerDetailsAddsDigestAndStats(t *testing.T) {
	imageInspect := `[{"Id":"sha256:local","RepoDigests":["solace/x@sha256:9f2a1c4d8e"]}]`
	stats := "solmq-connector\t0.15%\t512MiB / 1GiB\t50.00%\n"
	q := queueFake([]queuedResp{
		{"", nil},            // preflight: docker info
		{dockerInspect, nil}, // inspect
		{imageInspect, nil},  // image inspect: the registry digest
		{stats, nil},         // stats --no-stream
	})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "container", "-d", "--platform", "docker", "--container", "solmq-connector"}, testApp(q))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	for _, want := range []string{"digest", "sha256:9f2a1c4d8e", "cpu", "0.15%", "memory", "512MiB / 1GiB", "(50.00%)"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("details block is missing %q, got:\n%s", want, stdout)
		}
	}
	if len(q.Calls()) != 4 {
		t.Fatalf("want 4 calls (preflight, inspect, image inspect, stats), got %d: %+v", len(q.Calls()), q.Calls())
	}
	if !slices.Contains(q.Calls()[3].Argv, "--no-stream") {
		t.Errorf("the sample must not stream, got %v", q.Calls()[3].Argv)
	}
}

// ---- boundary checks, unchanged in intent -----------------------------------------

// TestStatusRejectsUnsafeUserBeforeAnyExec pins the boundary check on --user:
// the account name reaches a sed address inside the generated script, so a
// value carrying a regex or path metacharacter must be refused up front rather
// than silently producing an unauthenticated request.
func TestStatusRejectsUnsafeUserBeforeAnyExec(t *testing.T) {
	for _, user := range []string{"bad/user", "who$e", "a b", "quote'd"} {
		f := newFake()
		code := dispatch([]string{"status", "app", "--platform", "docker", "--container", "c1", "--user", user}, testApp(f))
		if code != 2 {
			t.Errorf("--user %q: exit=%d, want 2", user, code)
		}
		if len(f.Calls()) != 0 {
			t.Errorf("--user %q: runner must not be invoked, got %d calls", user, len(f.Calls()))
		}
	}
}

// TestStatusTargetValidationRejectsBadPodAndNamespace asserts a bad
// operator-supplied --pod or --namespace value is rejected before any exec,
// reusing validate.SafeToken rather than a hand-rolled check.
func TestStatusTargetValidationRejectsBadPodAndNamespace(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{"bad pod name", []string{"status", "all", "--platform", "kubernetes", "--pod", "bad pod name"}},
		{"bad namespace", []string{"status", "all", "--platform", "kubernetes", "--pod", "goodpod", "--namespace", "bad;ns"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake()
			if code := dispatch(c.args, testApp(f)); code != 2 {
				t.Errorf("%s: exit=%d, want 2", c.name, code)
			}
			if len(f.Calls()) != 0 {
				t.Errorf("%s: runner must not be invoked, got %d calls", c.name, len(f.Calls()))
			}
		})
	}
}

// TestStatusManagementPortBounds asserts an out-of-range --management-port is
// rejected before any exec (0 is not tested: it is the "not given, use the
// default" sentinel, not a value an operator would pass to mean "port 0").
func TestStatusManagementPortBounds(t *testing.T) {
	for _, p := range []string{"-1", "65536"} {
		t.Run(p, func(t *testing.T) {
			f := newFake()
			args := []string{"status", "app", "--platform", "kubernetes", "--pod", "pod-a", "--management-port", p}
			if code := dispatch(args, testApp(f)); code != 2 {
				t.Errorf("--management-port %s: exit=%d, want 2", p, code)
			}
			if len(f.Calls()) != 0 {
				t.Errorf("--management-port %s: runner must not be invoked, got %d calls", p, len(f.Calls()))
			}
		})
	}
}

// TestStatusNoPodsFoundNamesTheSelector covers discovery from env.yaml with
// nothing matching: the message has to carry the deployment and namespace it
// used, since those are what the operator would fix. There is no selector any
// more; the pods are found by name.
func TestStatusNoPodsFoundNamesTheSelector(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "env.yaml")
	if err := os.WriteFile(envPath, []byte("kubernetes:\n  name: solmq-connector\n  namespace: prod\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	q := queueFake([]queuedResp{{"", nil}}) // the name listing: no pod
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"status", "container", "--platform", "kubernetes", "-e", envPath}, testApp(q))
	})
	if code != 1 {
		t.Fatalf("exit=%d, want 1", code)
	}
	for _, want := range []string{"deployment/solmq-connector", "prod", "--pod"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the error should carry %q, got:\n%s", want, stderr)
		}
	}
}

// TestStatusAllSkipsAnUnsafeNameOutLoud covers the re-validation on the way back
// from the engine: under --all the container names come from `ps` rather than
// from the operator, so one that could not go into an argv is skipped with a
// note naming it, never passed on, and the instances around it are still
// reported.
//
// This lives here rather than under logs because --all is a status flag: logs
// reads one instance and has no image search.
func TestStatusAllSkipsAnUnsafeNameOutLoud(t *testing.T) {
	img := "reg/" + statusreport.ImageMatch + ":2.14.1"
	list := "bad;name\t" + img + "\tUp 3 days\nev\x1b[2Jil\t" + img + "\tUp 3 days\nsolmq-connector\t" + img + "\tUp 3 days\n"
	// The inspect doc carries the matching image too, as a real engine's does.
	inspect := `[{"Name":"/solmq-connector","State":{"Status":"running","StartedAt":"2026-08-18T04:12:07Z"},
	  "RestartCount":0,"Config":{"Image":"` + img + `"},"HostConfig":{}}]`
	// preflight, the name and image listing, the label listing (nothing more), inspect
	q := queueFake([]queuedResp{{"", nil}, {list, nil}, {"", nil}, {inspect, nil}})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "container", "--platform", "docker", "--all"}, testApp(q))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	for _, want := range []string{"bad;name", "unsafe character"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the skip should name the container and why, got:\n%s", want+"\n"+stdout)
		}
	}
	for _, c := range q.Calls() {
		if slices.Contains(c.Argv, "bad;name") || slices.Contains(c.Argv, "ev\x1b[2Jil") {
			t.Errorf("an unsafe name must never reach an argv: %v", c.Argv)
		}
	}
	// A name carrying a terminal escape is skipped too (containercli.ValidName),
	// and the note quotes it, so the escape is printed as text, never sent.
	if strings.Contains(stdout, "\x1b") {
		t.Errorf("a control character from the engine reached the terminal: %q", stdout)
	}
	if !strings.Contains(stdout, "solmq-connector") {
		t.Errorf("the safe instance should still be reported, got:\n%s", stdout)
	}
}

// TestStatusAllSortsRowsAlphabetically pins the ordering an index depends on.
// docker ps returns creation order, so without the sort --pod/--container <n>
// would select a different instance than the row the operator counted to.
func TestStatusAllSortsRowsAlphabetically(t *testing.T) {
	img := "reg/" + statusreport.ImageMatch + ":2.14.1"
	// Newest first, which is what ps gives -- deliberately not alphabetical.
	list := "zeta\t" + img + "\tUp 3 days\nalpha\t" + img + "\tUp 3 days\n"
	inspect := `[{"Name":"/zeta","State":{"Status":"running","StartedAt":"2026-08-18T04:12:07Z"},
	  "RestartCount":0,"Config":{"Image":"` + img + `"},"HostConfig":{}},
	 {"Name":"/alpha","State":{"Status":"running","StartedAt":"2026-08-18T04:12:07Z"},
	  "RestartCount":0,"Config":{"Image":"` + img + `"},"HostConfig":{}}]`
	q := queueFake([]queuedResp{{"", nil}, {list, nil}, {"", nil}, {inspect, nil}})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"status", "container", "--platform", "docker", "--all"}, testApp(q))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if i, j := strings.Index(stdout, "alpha"), strings.Index(stdout, "zeta"); i < 0 || j < 0 || i > j {
		t.Errorf("rows must be sorted by name so an index means the same thing in both verbs, got:\n%s", stdout)
	}
}

// ---- progress: the spinner, and --verbose steps ---------------------------------
//
// The surface is stderr-only, so the cases here always assert two things: what
// the operator sees while collection runs, and that stdout is untouched by it.
// The report is the artifact, and a `1>` capture has to be byte-identical with
// and without a terminal to spin on.

// withStderrTerminal gives a an answer for the stderr terminal check so a test
// can ask for the spinner: go test's own stderr is a pipe, which would otherwise
// make the default rendering unreachable. withPrompter is the stdin counterpart.
func withStderrTerminal(a *app, yes bool) {
	a.stderrIsTerminal = func() bool { return yes }
}

// withProgressClock pins a's clock to one that advances by step on every read,
// so an elapsed time is arithmetic rather than timing: each step reports exactly
// one step's worth whatever the machine was doing. Atomic because the frame
// goroutine reads the same clock.
func withProgressClock(a *app, step time.Duration) {
	base := time.Date(2026, 8, 18, 4, 0, 0, 0, time.UTC)
	var reads int64
	a.now = func() time.Time {
		return base.Add(time.Duration(atomic.AddInt64(&reads, 1)) * step)
	}
}

// progressOn is a progress writing to w in mode, with a's clock and frame rate,
// built the way newProgress builds one but without the choosing.
func progressOn(a app, w *os.File, mode progressMode) *progress {
	return &progress{w: w, mode: mode, frameRate: a.progressFrameRate, now: a.now}
}

// withProgressFrameRate replaces the spinner's tick. A case wants one of two
// extremes: an hour, so only the draws the call itself makes are captured, or a
// millisecond, so the goroutine's own redraw is observable without a sleep.
func withProgressFrameRate(a *app, d time.Duration) {
	a.progressFrameRate = d
}

// withScriptWorkers sets how many instances the status script runs on at once.
// 1 pins the calls to report order, which a queued fake's ordered answers need
// once a test has more than one instance.
func withScriptWorkers(a *app, n int) {
	a.statusWorkers = n
}

// progressErase is what blanking a live line of n columns looks like on the
// wire: back to column 0, n spaces, back again. Spelled out here so the
// expectations below read as sequences of draws and erases.
func progressErase(n int) string { return "\r" + strings.Repeat(" ", n) + "\r" }

// pipeReader is an os.Pipe with an incremental drain, for the one case
// capturetest.Stderr cannot serve: the spinner's goroutine writes while the call
// under test is still running, so the test has to see what has been written so
// far rather than only the total.
type pipeReader struct {
	w     *os.File
	seen  string
	chunk chan string
}

func newPipeReader(t *testing.T) *pipeReader {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	p := &pipeReader{w: w, chunk: make(chan string, 64)}
	go func() {
		buf := make([]byte, 512)
		for {
			n, rerr := r.Read(buf)
			if n > 0 {
				p.chunk <- string(buf[:n])
			}
			if rerr != nil {
				close(p.chunk)
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = w.Close()
		_ = r.Close()
	})
	return p
}

// waitFor accumulates writes until want appears and returns everything seen so
// far. Bounded rather than a sleep: what it waits for is a goroutine's next
// tick, and a fixed sleep would be both slower and flakier.
func (p *pipeReader) waitFor(t *testing.T, want string) string {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for !strings.Contains(p.seen, want) {
		select {
		case c, ok := <-p.chunk:
			if !ok {
				t.Fatalf("the stream closed before %q appeared, got:\n%q", want, p.seen)
			}
			p.seen += c
		case <-deadline:
			t.Fatalf("timed out waiting for %q, got:\n%q", want, p.seen)
		}
	}
	return p.seen
}

// TestNewProgressPicksOneRendering pins the precedence the flags were settled
// with: --watch owns the screen, --verbose is an explicit request and so does
// not need a terminal, and only the spinner does.
func TestNewProgressPicksOneRendering(t *testing.T) {
	cases := []struct {
		name string
		opts statusOpts
		tty  bool
		want progressMode
	}{
		{"watch beats verbose and a terminal", statusOpts{watch: watchFlag{on: true}, verbose: true}, true, progressOff},
		{"verbose prints without a terminal", statusOpts{verbose: true}, false, progressSteps},
		{"a terminal gets the spinner", statusOpts{}, true, progressSpinner},
		{"no terminal and no verbose: nothing", statusOpts{}, false, progressOff},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := testApp(nil)
			withStderrTerminal(&a, c.tty)
			if got := newProgress(c.opts, os.Stderr, a).mode; got != c.want {
				t.Errorf("mode=%d, want %d", got, c.want)
			}
		})
	}
}

// TestStderrIsTerminalReportsAPipe covers the real probe every other case
// injects over: a redirected stderr is not a screen, which is what keeps a
// rewritten line out of `2>steps.log`.
func TestStderrIsTerminalReportsAPipe(t *testing.T) {
	var got bool
	capturetest.Stderr(t, func() { got = testApp(nil).stderrIsTerminal() })
	if got {
		t.Error("a pipe is not a terminal")
	}
}

// TestProgressOffAndNilWriteNothing is the rule every call site depends on:
// nothing branches on the mode, so both the nil receiver and progressOff have to
// be silent -- and pause still has to run what it was given.
func TestProgressOffAndNilWriteNothing(t *testing.T) {
	var nilp *progress
	paused := 0
	out := capturetest.Stderr(t, func() {
		nilp.step("preflight")
		nilp.pause(func() { paused++ })
		nilp.stop()

		off := progressOn(testApp(nil), os.Stderr, progressOff)
		off.step("preflight")
		off.pause(func() { paused++ })
		off.stop()
	})
	if out != "" {
		t.Errorf("nothing should reach stderr, got %q", out)
	}
	if paused != 2 {
		t.Errorf("pause must still run its function, ran %d/2", paused)
	}
}

// TestProgressSpinnerRewritesOneLineAndErases pins the whole rendering as bytes:
// one line, rewritten in place, and erased when the step ends -- no ANSI, so it
// needs no VT processing, and nothing on stdout.
func TestProgressSpinnerRewritesOneLineAndErases(t *testing.T) {
	a := testApp(nil)
	withProgressFrameRate(&a, time.Hour) // only the draws step and stop make themselves
	withProgressClock(&a, 0)             // a pinned clock: no seconds counter in this case
	var p *progress
	stdout := capturetest.Stdout(t, func() {
		stderr := capturetest.Stderr(t, func() {
			p = progressOn(a, os.Stderr, progressSpinner)
			p.step("list pods")
			p.step("read service solmq-connector")
			p.stop()
			p.stop() // idempotent: the second one has nothing left to end
		})
		const first, second = "- list pods", "- read service solmq-connector"
		want := "\r" + first + progressErase(len(first)) + "\r" + second + progressErase(len(second))
		if stderr != want {
			t.Errorf("stderr:\n%q\nwant:\n%q", stderr, want)
		}
	})
	if stdout != "" {
		t.Errorf("the spinner must never reach stdout, got %q", stdout)
	}
	// stop joined the goroutine rather than leaving it to draw over whatever is
	// written next -- which in this suite includes a swapped-back os.Stderr.
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.quit != nil || p.joined != nil {
		t.Error("stop must leave no frame goroutine running")
	}
}

// TestProgressSpinnerGoroutineAdvancesAndCountsSeconds is the one case that has
// to watch the live line while it is still live, so it writes to its own pipe:
// capturetest.Stderr only hands back what was written in total.
func TestProgressSpinnerGoroutineAdvancesAndCountsSeconds(t *testing.T) {
	a := testApp(nil)
	withProgressFrameRate(&a, time.Millisecond)
	withProgressClock(&a, 600*time.Millisecond)
	const label = "status script pod-a 1/2"
	pr := newPipeReader(t)
	p := progressOn(a, pr.w, progressSpinner)

	p.step(label)
	// The second frame is the goroutine's work, not step's own first draw.
	pr.waitFor(t, "\\ "+label)
	// And once the step passes a second the counter appears -- whole seconds, so
	// what an operator watches is a number that changes once a second.
	pr.waitFor(t, label+"  1s")

	p.stop()
	fmt.Fprint(pr.w, "the report")
	seen := pr.waitFor(t, "the report")
	// Whatever width the line had reached, the bytes before the report are an
	// erase: spaces, then back to column 0.
	if before := seen[:strings.LastIndex(seen, "the report")]; !strings.HasSuffix(before, " \r") {
		t.Errorf("the live line should be blanked before the report, got:\n%q", before)
	}
}

// TestProgressPauseHandsBackTheStream pins the ordering the install prompt
// needs: the live line is gone before the question is asked, no frame is drawn
// over it while it waits for an answer, and the next step opens a fresh line.
func TestProgressPauseHandsBackTheStream(t *testing.T) {
	a := testApp(nil)
	withProgressFrameRate(&a, time.Hour)
	withProgressClock(&a, 0)
	const runs = "- status script on 1 instance(s)"
	const installs = "- install script pod-a 1/1"
	const question = "install the status script on pod-a? [y/N] "
	stderr := capturetest.Stderr(t, func() {
		p := progressOn(a, os.Stderr, progressSpinner)
		p.step("status script on 1 instance(s)")
		p.pause(func() { fmt.Fprint(os.Stderr, question) })
		p.step("install script pod-a 1/1")
		p.stop()
	})
	want := "\r" + runs + progressErase(len(runs)) + question + "\r" + installs + progressErase(len(installs))
	if stderr != want {
		t.Errorf("stderr:\n%q\nwant:\n%q", stderr, want)
	}
}

// TestProgressStepsPauseFinishesTheStepFirst is the same handover under
// --verbose: the step ends before the question, so its line reports the time the
// call took rather than the time the operator took to answer.
func TestProgressStepsPauseFinishesTheStepFirst(t *testing.T) {
	a := testApp(nil)
	withProgressClock(&a, 600*time.Millisecond)
	const question = "install the status script on pod-a? [y/N] "
	stderr := capturetest.Stderr(t, func() {
		p := progressOn(a, os.Stderr, progressSteps)
		p.step("status script on 1 instance(s)")
		p.pause(func() { fmt.Fprint(os.Stderr, question) })
		p.stop()
	})
	want := "    :: status script on 1 instance(s) 0.6s\n" + question
	if stderr != want {
		t.Errorf("stderr:\n%q\nwant:\n%q", stderr, want)
	}
}

// TestProgressDoneLinesCarryTheirOwnTime pins the line a call run alongside
// others gets: under --verbose its own time, printed at once, while the batch
// step stays in flight and is timed as a whole. The spinner and the off mode
// print nothing for it.
func TestProgressDoneLinesCarryTheirOwnTime(t *testing.T) {
	a := testApp(nil)
	withProgressFrameRate(&a, time.Hour)
	withProgressClock(&a, 600*time.Millisecond)
	steps := capturetest.Stderr(t, func() {
		p := progressOn(a, os.Stderr, progressSteps)
		p.step("status script on 2 instance(s)")
		p.done(2100*time.Millisecond, "status script %s %d/%d", "pod-b", 1, 2)
		p.done(90*time.Second, "status script %s %d/%d", "pod-a", 2, 2)
		p.stop()
	})
	want := "    :: status script pod-b 1/2 2.1s\n" +
		"    :: status script pod-a 2/2 1m30s\n" +
		"    :: status script on 2 instance(s) 0.6s\n"
	if steps != want {
		t.Errorf("stderr:\n%q\nwant:\n%q", steps, want)
	}

	for _, mode := range []progressMode{progressSpinner, progressOff} {
		got := capturetest.Stderr(t, func() {
			p := progressOn(a, os.Stderr, mode)
			p.step("status script on 1 instance(s)")
			p.done(time.Second, "status script %s %d/%d", "pod-a", 1, 1)
			p.stop()
		})
		if strings.Contains(got, "pod-a") {
			t.Errorf("mode %d printed a done line, got:\n%q", mode, got)
		}
	}
	var none *progress
	none.done(time.Second, "status script %s %d/%d", "pod-a", 1, 1) // a nil progress is a no-op
}

// TestProgressElapsedShapes pins the two shapes a step's duration is printed in.
// The negative case is not hypothetical: the clock is a seam, and a clock that
// goes backwards should read as no time at all rather than as a minus sign.
func TestProgressElapsedShapes(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{-time.Second, "0.0s"},
		{0, "0.0s"},
		{300 * time.Millisecond, "0.3s"},
		{4100 * time.Millisecond, "4.1s"},
		{59500 * time.Millisecond, "59.5s"},
		{time.Minute, "1m00s"},
		{125 * time.Second, "2m05s"},
	}
	for _, c := range cases {
		if got := progressElapsed(c.d); got != c.want {
			t.Errorf("progressElapsed(%s)=%s, want %s", c.d, got, c.want)
		}
	}
}

// TestProgressTrimElidesTheMiddle covers the one-row cap. The tail is the half
// that has to survive: it carries the instance and its i/N, which is what says
// the run is advancing rather than stuck on the same exec.
func TestProgressTrimElidesTheMiddle(t *testing.T) {
	const full = "status script solmq-connector-7d9f8c-x2n4q 1/2"
	for _, c := range []struct {
		name  string
		label string
		width int
		want  string
	}{
		{"shorter than the line", "list pods", 20, "list pods"},
		{"exactly the line", "list pods", 9, "list pods"},
		{"middle elided, both ends kept", "abcdefghij", 9, "abc...hij"},
		{"odd remainder favours the head", "abcdefghij", 8, "abc...ij"},
		{"a real label keeps its i/N", full, 20, "status sc...2n4q 1/2"},
		{"no room for the elision", "abcdefghij", 3, "abc"},
		{"one column", "abcdefghij", 1, "a"},
		{"no columns", "abcdefghij", 0, ""},
		{"negative, which the head and tail widths can produce", "abcdefghij", -4, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := progressTrim(c.label, c.width)
			if got != c.want {
				t.Errorf("progressTrim(%q, %d) = %q, want %q", c.label, c.width, got, c.want)
			}
			if len(got) > c.width && c.width >= 0 {
				t.Errorf("%q is wider than the %d columns asked for", got, c.width)
			}
		})
	}
}

// TestProgressSpinnerNeverExceedsOneRow is why the trim exists: a line that
// wraps leaves a row above the cursor that \r cannot reach, so the erase would
// leave residue for the report to land under. Nothing the spinner writes --
// neither a draw nor the blanking that follows it -- may be wider than the cap.
func TestProgressSpinnerNeverExceedsOneRow(t *testing.T) {
	a := testApp(nil)
	withProgressFrameRate(&a, time.Hour)
	withProgressClock(&a, 0)
	label := "status script " + strings.Repeat("a", 100) + " 12/34"
	stderr := capturetest.Stderr(t, func() {
		p := progressOn(a, os.Stderr, progressSpinner)
		p.step("%s", label) // step is printf-like, and this label is built, not constant
		p.stop()
	})
	for _, seg := range strings.Split(stderr, "\r") {
		if len(seg) > progressLineWidth {
			t.Errorf("segment is %d columns, over the %d cap:\n%q", len(seg), progressLineWidth, seg)
		}
	}
	if !strings.Contains(stderr, "...") || !strings.Contains(stderr, "12/34") {
		t.Errorf("the label should be elided with its i/N kept, got:\n%q", stderr)
	}
}

// TestStatusVerboseNamesEverySlowCall is the point of --verbose on a slow
// environment: one durable line per call, in the order they were made, each with
// the time it took -- and nothing on stdout for a parser to trip over.
func TestStatusVerboseNamesEverySlowCall(t *testing.T) {
	a := testApp(nil)
	withProgressClock(&a, 600*time.Millisecond)
	withStderrTerminal(&a, false) // --verbose prints whether or not there is a screen
	withScriptWorkers(&a, 1)      // one worker reads the clock in a fixed order
	q := queueFake([]queuedResp{
		{podsJSON, nil},  // get pods
		{appReport, nil}, // pod-a run
		{appReport, nil}, // pod-b run
	})
	var code int
	var stderr string
	stdout := capturetest.Stdout(t, func() {
		stderr = capturetest.Stderr(t, func() {
			code = dispatch([]string{"status", "app", "-v", "--platform", "kubernetes", "--pod", "pod-a", "--pod", "pod-b"}, a.withRunner(q))
		})
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	var steps []string
	for _, ln := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(ln, "    :: ") {
			steps = append(steps, ln)
		}
	}
	// No "preflight" line: kubernetes asks no permission up front, so there is no
	// call for the step to name. No "resolve instance names" line either: both
	// --pod values here are names, and resolveIndexes only enumerates when an
	// index was typed. Each script run gets its own line with its own time as it
	// finishes, and the batch they ran in is one step around them: its 3.0s is
	// the five clock reads between its start and its end.
	want := []string{
		"    :: list pods 0.6s",
		"    :: status script pod-a 1/2 0.6s",
		"    :: status script pod-b 2/2 0.6s",
		"    :: status script on 2 instance(s) 3.0s",
	}
	if !reflect.DeepEqual(steps, want) {
		t.Errorf("steps:\n%s\nwant:\n%s", strings.Join(steps, "\n"), strings.Join(want, "\n"))
	}
	if strings.Contains(stdout, "    :: ") {
		t.Errorf("no step line may reach stdout, got:\n%s", stdout)
	}
}

// TestStatusVerboseUnderWatchIsAUsageError keeps the pair from being silently
// ignored: the redraw owns the screen, so --verbose would have no effect, and a
// flag with no effect is refused with exit 2 before anything runs.
func TestStatusVerboseUnderWatchIsAUsageError(t *testing.T) {
	for _, spelling := range []string{"-v", "--verbose"} {
		t.Run(spelling, func(t *testing.T) {
			f := failingFake(fmt.Errorf("no engine"), 0)
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{"status", "container", "-w", spelling, "--platform", "docker", "--container", "solmq-connector"}, testApp(f))
			})
			if code != 2 {
				t.Fatalf("exit=%d, want 2", code)
			}
			if !strings.Contains(stderr, "[fail] status: --verbose prints no steps under --watch") {
				t.Errorf("the refusal should name the pair, got:\n%s", stderr)
			}
			if len(f.Calls()) != 0 {
				t.Errorf("nothing may run before the refusal, got %d calls", len(f.Calls()))
			}
		})
	}
}

// TestStatusStdoutIsIdenticalWithAndWithoutTheSpinner is the stream contract the
// whole feature rests on: the document is the artifact, so a redirected stdout
// cannot depend on whether there was a terminal to spin on.
func TestStatusStdoutIsIdenticalWithAndWithoutTheSpinner(t *testing.T) {
	a := testApp(nil)
	withProgressFrameRate(&a, time.Hour)
	withProgressClock(&a, 0)
	run := func(t *testing.T, tty bool) (string, string) {
		a := a // a copy, so each run sets its own terminal answer
		withStderrTerminal(&a, tty)
		q := queueFake([]queuedResp{
			{onePodJSON, nil},
			{appReport, nil},
		})
		var out string
		errs := capturetest.Stderr(t, func() {
			out = capturetest.Stdout(t, func() {
				if code := dispatch([]string{"status", "app", "--output", "json", "--platform", "kubernetes", "--pod", "pod-a"}, a.withRunner(q)); code != 0 {
					t.Fatalf("exit=%d, want 0", code)
				}
			})
		})
		return out, errs
	}
	spinning, frames := run(t, true)
	quiet, silence := run(t, false)
	if spinning != quiet {
		t.Errorf("stdout differs with the spinner on:\n%q\nwithout:\n%q", spinning, quiet)
	}
	if !strings.Contains(frames, "\r- ") {
		t.Errorf("the terminal case should have spun, got:\n%q", frames)
	}
	if silence != "" {
		t.Errorf("a redirected stderr should stay empty, got:\n%q", silence)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(spinning), &doc); err != nil {
		t.Errorf("the document must still parse with the spinner on: %v", err)
	}
}

// ---- n) logs --------------------------------------------------------------------
//
// logs shares status's platform resolution and instance discovery (instances.go),
// so these cases concentrate on what is its own: the per-platform argv it builds,
// the flag combinations it refuses, and the fact that every operator-supplied
// name is rejected before a process starts.
//
// Like the status cases, the assertions pin argv AND call count: discovery is one
// query for every instance, and a regression to one query per instance would pass
// every content assertion while quietly multiplying the cost.

// streamed is one log read's canned result. interrupt makes the fake deliver
// an os.Interrupt to this process once the read is running and then wait for the
// follow's context to end, as an operator's Ctrl-C does.
type streamed struct {
	stdout    string
	stderr    string
	err       error
	interrupt bool
}

// streamFake is the fake logs needs: logs reads every log with Run writing to the process's
// own stdout and stderr (so the platform's own diagnostics stay on stderr rather than
// landing in a redirected log), while the preflight probe and discovery capture theirs.
// Both kinds of call are recorded in one ordered list, while the canned answers are queued
// per kind, told apart by the stdout writer the call carries (Call.Streamed): captured
// calls are served from resp (as queueFake serves them), reads from streams. It refuses
// Attach. A read past the end of streams succeeds with no output.
//
// The answer is a ContextScript only because an interrupt has to wait for the context of
// the read; the captured calls go through runnertest.ByKind.
func streamFake(resp []queuedResp, streams []streamed) *runnertest.Fake {
	captured := runnertest.ByKind(queueScript(resp), nil, nil)
	var (
		mu      sync.Mutex
		streamN int
	)
	return &runnertest.Fake{NoAttach: true, ContextScript: func(ctx context.Context, n int, c runnertest.Call) runnertest.Reply {
		if !c.Streamed() {
			return captured(n, c)
		}
		mu.Lock()
		i := streamN
		streamN++
		mu.Unlock()
		if i >= len(streams) {
			return runnertest.Reply{}
		}
		st := streams[i]
		rep := runnertest.Reply{Stdout: st.stdout, Stderr: st.stderr, Err: st.err}
		if st.interrupt {
			p, err := os.FindProcess(os.Getpid())
			if err == nil {
				err = p.Signal(os.Interrupt)
			}
			if err != nil {
				rep.Err = fmt.Errorf("sending the interrupt: %w", err)
				return rep
			}
			select {
			case <-ctx.Done():
				rep.Err = fmt.Errorf("%s: stopped: %w", c.Name(), ctx.Err())
			case <-time.After(5 * time.Second):
				rep.Err = errors.New("the interrupt never ended the follow")
			}
		}
		return rep
	}}
}

// streamedCalls is how many of f's calls were log reads (streamed to the process's stdout).
func streamedCalls(f *runnertest.Fake) int {
	n := 0
	for _, c := range f.Calls() {
		if c.Streamed() {
			n++
		}
	}
	return n
}

// logsImage is an image reference carrying statusreport.ImageMatch, for the
// --all cases that find instances by image rather than by name.
var logsImage = "registry.example/solace/" + statusreport.ImageMatch + ":2.14.1"

// ---- the argv each platform gets ----

// TestLogsDockerArgvShape pins the docker read, which differs from kubernetes in
// more than spelling: the options come first and the container name last, and
// there is no namespace or container flag at all. It also pins that --since
// reaches the argv in the form the client writes (whole seconds), never the
// operator's spelling.
func TestLogsDockerArgvShape(t *testing.T) {
	q := streamFake([]queuedResp{{"", nil}}, []streamed{{stdout: "one line\n"}})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"logs", "--platform", "docker", "--container", "solmq-conn",
			"--tail", "100", "--since", "10m", "--timestamps"}, testApp(q))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if len(q.Calls()) != 2 {
		t.Fatalf("want 2 calls (preflight, one log read), got %d: %+v", len(q.Calls()), q.Calls())
	}
	want := []string{"docker", "logs", "--timestamps", "--tail", "100", "--since", "600s", "solmq-conn"}
	if !reflect.DeepEqual(q.Calls()[1].Argv, want) {
		t.Errorf("log argv = %v, want %v", q.Calls()[1].Argv, want)
	}
	// One instance prints its log and nothing else, so the output pipes cleanly.
	if stdout != "one line\n" {
		t.Errorf("a single instance must print no heading, got %q", stdout)
	}
}

// TestLogsPodmanReadsTheContainerNotTheJournal pins that the quadlet path needs
// no new binary: podman logs reads a quadlet-managed container's output like any
// other, so journalctl never enters the picture.
func TestLogsPodmanReadsTheContainerNotTheJournal(t *testing.T) {
	q := streamFake([]queuedResp{{"", nil}}, []streamed{{stdout: "p\n"}})
	if code := dispatch([]string{"logs", "--platform", "podman", "--container", "solmq-conn"}, testApp(q)); code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	want := []string{"podman", "logs", "solmq-conn"}
	if !reflect.DeepEqual(q.Calls()[1].Argv, want) {
		t.Errorf("log argv = %v, want %v", q.Calls()[1].Argv, want)
	}
	for _, c := range q.Calls() {
		for _, tok := range c.Argv {
			if tok == "journalctl" || tok == "systemctl" {
				t.Errorf("logs must read the container, not the unit journal: %v", c.Argv)
			}
		}
	}
}

// TestLogsTailAllAndZero covers the two ends of --tail: leaving it out is the whole log and
// adds no flag at all, while 0 is a real request (the flags only, no history) and so cannot
// double as the unset marker. The word "all" is not a count and is refused
// (TestLogsTailRefusesTheWordAll).
func TestLogsTailAllAndZero(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		want []string
	}{
		{"default", nil, []string{"docker", "logs", "solmq-conn"}},
		{"zero", []string{"--tail", "0"}, []string{"docker", "logs", "--tail", "0", "solmq-conn"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := streamFake([]queuedResp{{"", nil}}, nil)
			args := append([]string{"logs", "--platform", "docker", "--container", "solmq-conn"}, c.args...)
			if code := dispatch(args, testApp(q)); code != 0 {
				t.Fatalf("exit=%d, want 0", code)
			}
			if !reflect.DeepEqual(q.Calls()[1].Argv, c.want) {
				t.Errorf("log argv = %v, want %v", q.Calls()[1].Argv, c.want)
			}
		})
	}
}

// TestLogsTailRefusesTheWordAll pins that --tail takes a count and never a word: all is a
// usage error (exit 2) that says what --tail takes and how to read the whole log, nothing
// runs, and the flag's own help no longer offers the word.
func TestLogsTailRefusesTheWordAll(t *testing.T) {
	q := streamFake(nil, nil)
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"logs", "--platform", "docker", "--container", "solmq-conn", "--tail", "all"}, testApp(q))
	})
	if code != 2 {
		t.Fatalf("exit=%d, want 2\n%s", code, stderr)
	}
	if want := `--tail takes a whole number of lines, got "all"; leave it out to read the whole log`; !strings.Contains(stderr, want) {
		t.Errorf("stderr lacks %q:\n%s", want, stderr)
	}
	if len(q.Calls()) != 0 {
		t.Errorf("nothing may run, got %d calls: %+v", len(q.Calls()), q.Calls())
	}
	for _, f := range cliFlags {
		if f.Long == tailFlagName && (strings.Contains(f.Meaning, "all") || strings.Contains(f.Usage, "all")) {
			t.Errorf("--tail's help still offers the word all: %q / %q", f.Meaning, f.Usage)
		}
	}
}

// TestLogsFollowShortForm pins -f as the short form of --follow: it reads the log the way
// --follow does, on logs only (examples and download keep -f for --force), and the model offers
// both spellings.
func TestLogsFollowShortForm(t *testing.T) {
	for _, flagName := range []string{"-f", "--follow"} {
		t.Run(flagName, func(t *testing.T) {
			q := streamFake([]queuedResp{{"", nil}}, []streamed{{stdout: "one line\n"}})
			code := dispatch([]string{"logs", "--platform", "docker", "--container", "solmq-conn", flagName}, testApp(q))
			if code != 0 {
				t.Fatalf("exit=%d, want 0", code)
			}
			if want := []string{"docker", "logs", "-f", "solmq-conn"}; !reflect.DeepEqual(q.Calls()[1].Argv, want) {
				t.Errorf("log argv = %v, want %v", q.Calls()[1].Argv, want)
			}
		})
	}
	var follow, force cliFlag
	for _, f := range cliFlags {
		switch f.Long {
		case followFlagName:
			follow = f
		case "--force":
			force = f
		}
	}
	if follow.Short != "-f" || force.Short != "-f" || follow.key() == force.key() {
		t.Errorf("--follow (%q, key %q) and --force (%q, key %q) must share -f and differ in key", follow.Short, follow.key(), force.Short, force.key())
	}
	if got := flagOffered(follow); !reflect.DeepEqual(got, []string{"-f", "--follow"}) {
		t.Errorf("--follow is offered as %v, want -f and --follow", got)
	}
}

// ---- the combinations that cannot mean anything ----

// TestLogsPreviousIsKubernetesOnly covers the one refusal that cannot be made
// until the platform is known: neither docker nor podman keeps a prior run's log
// under the same name, so --previous there is refused by name rather than
// silently ignored -- and refused before the preflight probe, since a flag that
// cannot work should not first make the operator wait on a daemon.
func TestLogsPreviousIsKubernetesOnly(t *testing.T) {
	for _, platform := range []string{"docker", "podman"} {
		t.Run(platform, func(t *testing.T) {
			q := streamFake(nil, nil)
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{"logs", "--platform", platform, "--container", "solmq-conn", "--previous"}, testApp(q))
			})
			if code != 2 {
				t.Fatalf("exit=%d, want 2", code)
			}
			if want := "--previous is not supported on " + platform + ": it applies to kubernetes"; !strings.Contains(stderr, want) {
				t.Errorf("stderr should say %q, got:\n%s", want, stderr)
			}
			if len(q.Calls()) != 0 {
				t.Errorf("nothing may run, got %d calls: %+v", len(q.Calls()), q.Calls())
			}
		})
	}
}

// TestLogsPreviousReachesTheKubernetesArgv is the other half of the rule: where
// the concept exists, the flag arrives as kubectl's own -p.
func TestLogsPreviousReachesTheKubernetesArgv(t *testing.T) {
	q := streamFake(nil, nil)
	if code := dispatch([]string{"logs", "--platform", "kubernetes", "--pod", "pod-a", "--previous"}, testApp(q)); code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if !slices.Contains(q.Calls()[0].Argv, "-p") {
		t.Errorf("--previous should reach the argv as -p, got %v", q.Calls()[0].Argv)
	}
}

// TestLogsFollowReadsTheOneInstance is the accepted case, pinning that -f
// reaches the argv and that a clean end is exit 0.
func TestLogsFollowReadsTheOneInstance(t *testing.T) {
	q := streamFake([]queuedResp{{"", nil}}, []streamed{{stdout: "tailing\n"}})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"logs", "--platform", "docker", "--container", "solmq-conn", "--follow"}, testApp(q))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	want := []string{"docker", "logs", "-f", "solmq-conn"}
	if !reflect.DeepEqual(q.Calls()[1].Argv, want) {
		t.Errorf("log argv = %v, want %v", q.Calls()[1].Argv, want)
	}
	if stdout != "tailing\n" {
		t.Errorf("stdout = %q, want the streamed log", stdout)
	}
}

// TestLogsFollowCancelledByTheOperatorEndsClean pins the A-specific policy over
// the shared runner's cancel rule: the runner reports an interrupted follow as an
// error wrapping context.Canceled, and logs reads that as the operator ending
// the follow, so it exits 0 with nothing on stderr.
func TestLogsFollowCancelledByTheOperatorEndsClean(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a process cannot be sent os.Interrupt on windows")
	}
	q := streamFake([]queuedResp{{"", nil}}, []streamed{{interrupt: true}})
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"logs", "--platform", "docker", "--container", "solmq-conn", "--follow"}, testApp(q))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0 (Ctrl-C is how a follow ends)", code)
	}
	if stderr != "" {
		t.Errorf("a clean end should print nothing, got:\n%s", stderr)
	}
}

// TestLogsFollowFailureIsNotACleanEnd pins the other half: a follow that fails
// without the operator cancelling it exits 1 and names the instance -- including
// a failure that merely wraps context.Canceled while the follow's own context
// is still live -- and a one-shot read is never a clean end whatever it wraps.
func TestLogsFollowFailureIsNotACleanEnd(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		err  error
	}{
		{"follow, engine failure", []string{"--follow"}, fmt.Errorf("docker: exit status 1")},
		{"follow, canceled error but a live context", []string{"--follow"}, fmt.Errorf("docker: %w", context.Canceled)},
		{"one-shot read, canceled error", nil, fmt.Errorf("docker: %w", context.Canceled)},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := streamFake([]queuedResp{{"", nil}}, []streamed{{stderr: "daemon said no\n", err: c.err}})
			args := append([]string{"logs", "--platform", "docker", "--container", "solmq-conn"}, c.args...)
			var code int
			stderr := capturetest.Stderr(t, func() { code = dispatch(args, testApp(q)) })
			if code != 1 {
				t.Fatalf("exit=%d, want 1", code)
			}
			if !strings.Contains(stderr, "reading solmq-conn") {
				t.Errorf("the error should name the instance, got:\n%s", stderr)
			}
		})
	}
}

// ---- nothing unsafe reaches an argv ----

// TestLogsRejectsUnsafeNamesBeforeAnyCall pins that every operator-supplied name
// is checked before a process starts -- the preflight probe included, so a
// rejected name cannot even be observed by the platform.
func TestLogsRejectsUnsafeNamesBeforeAnyCall(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
	}{
		{"pod", []string{"logs", "--platform", "kubernetes", "--pod", "pod-a;rm -rf /"}},
		{"container", []string{"logs", "--platform", "docker", "--container", "solmq|nc"}},
		{"namespace", []string{"logs", "--platform", "kubernetes", "--pod", "pod-a", "--namespace", "prod$(id)"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := streamFake(nil, nil)
			var code int
			stderr := capturetest.Stderr(t, func() { code = dispatch(c.args, testApp(q)) })
			if code != 2 {
				t.Fatalf("exit=%d, want 2", code)
			}
			if !strings.Contains(stderr, "unsafe character") {
				t.Errorf("stderr should say why, got:\n%s", stderr)
			}
			if len(q.Calls()) != 0 {
				t.Errorf("nothing may run, got %d calls: %+v", len(q.Calls()), q.Calls())
			}
		})
	}
}

// TestLogsSinceAndTailAreValidatedAtParse covers the two flags that take a value
// this tool then puts in an argv. --since never travels as the operator typed it
// (it is parsed and re-spelled), and --tail is bounded, so neither can carry a
// surprise onward.
func TestLogsSinceAndTailAreValidatedAtParse(t *testing.T) {
	for _, c := range []struct{ name, flag, value string }{
		{"since not a duration", "--since", "yesterday"},
		{"since not positive", "--since", "-5m"},
		{"since with a metacharacter", "--since", "10m;id"},
		{"tail not a number", "--tail", "lots"},
		{"tail the word all", "--tail", "all"},
		{"tail above the ceiling", "--tail", "9999999"},
		{"tail negative", "--tail", "-3"},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := streamFake(nil, nil)
			var code int
			capturetest.Stderr(t, func() {
				code = dispatch([]string{"logs", "--platform", "docker", "--container", "solmq-conn", c.flag, c.value}, testApp(q))
			})
			if code != 2 {
				t.Fatalf("exit=%d, want 2", code)
			}
			if len(q.Calls()) != 0 {
				t.Errorf("nothing may run, got %d calls: %+v", len(q.Calls()), q.Calls())
			}
		})
	}
}

// ---- reporting across several instances ----

// TestLogsUnexpectedPositionalArgument pins that logs has no target word: an
// instance is named with a flag, so a bare word is a mistake worth naming rather
// than a name to guess at.
func TestLogsUnexpectedPositionalArgument(t *testing.T) {
	q := streamFake(nil, nil)
	var code int
	stderr := capturetest.Stderr(t, func() { code = dispatch([]string{"logs", "pod-a"}, testApp(q)) })
	if code != 2 {
		t.Fatalf("exit=%d, want 2", code)
	}
	for _, w := range []string{"pod-a", "--pod", "--container"} {
		if !strings.Contains(stderr, w) {
			t.Errorf("stderr should name %q, got:\n%s", w, stderr)
		}
	}
	if len(q.Calls()) != 0 {
		t.Errorf("nothing may run, got %d calls: %+v", len(q.Calls()), q.Calls())
	}
}

// ---- platform resolution ----

// TestLogsPlatformMenuWhenSeveralSectionsArePresent covers the case --platform
// exists for: an env.yaml describing more than one platform cannot be resolved on
// its own, so the operator is asked. The answer then decides which binary the run
// reaches for and which instances it discovers.
func TestLogsPlatformMenuWhenSeveralSectionsArePresent(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv+dockerEnv)
	a := testApp(nil)
	withPrompter(&a, true, "1\n") // kubernetes, the first section present

	q := streamFake([]queuedResp{{deployPodNames, nil}, {onePodJSON, nil}}, nil)
	var code int
	capturetest.Stdout(t, func() {
		capturetest.Stderr(t, func() {
			code = dispatch([]string{"logs", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(q))
		})
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if got := q.Calls()[0].Name(); got != "kubectl" {
		t.Errorf("the menu answer should select kubernetes, got %q", got)
	}
	// Discovery came from the deployment in env.yaml, not from a guess: a listing
	// of pod names in its namespace, and no selector.
	if !slices.Contains(q.Calls()[0].Argv, "pods") || !slices.Contains(q.Calls()[0].Argv, "name") {
		t.Errorf("discovery should list the pod names, got %v", q.Calls()[0].Argv)
	}
	if !slices.Contains(q.Calls()[0].Argv, "solace-connectors") {
		t.Errorf("discovery should use the deployment namespace, got %v", q.Calls()[0].Argv)
	}
	for _, tok := range q.Calls()[0].Argv {
		if tok == "-l" || strings.HasPrefix(tok, "app=") {
			t.Errorf("discovery must not use a selector, got %v", q.Calls()[0].Argv)
		}
	}
}

// TestLogsPlatformFlagSkipsTheMenu is the same env.yaml with the flag given: the
// flag is the first step of the resolution order, so nothing is asked.
func TestLogsPlatformFlagSkipsTheMenu(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv+dockerEnv)
	// Answering the menu with kubernetes would be wrong; the flag must win
	// before the prompter is ever consulted.
	a := testApp(nil)
	withPrompter(&a, true, "1\n")

	q := streamFake([]queuedResp{{"", nil}}, nil)
	var code int
	capturetest.Stdout(t, func() {
		code = dispatch([]string{"logs", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(q))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if got := q.Calls()[0].Name(); got != "docker" {
		t.Errorf("--platform docker should win over the menu, got %q", got)
	}
	// The container name still comes from the docker: section.
	if got := q.Calls()[1].Argv; got[len(got)-1] != "solmq-conn" {
		t.Errorf("the instance should come from the docker section, got %v", got)
	}
}

// TestLogsWithoutEnvFileNeedsAnExplicitPlatform covers the explicit-target
// exception: when the operator names the instance and the platform, there is
// nothing left to read from env.yaml, so a missing file is fine. That is how an
// instance this tool never deployed is reached.
func TestLogsWithoutEnvFileNeedsAnExplicitPlatform(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-env.yaml")

	q := streamFake([]queuedResp{{"", nil}}, []streamed{{stdout: "x\n"}})
	if code := dispatch([]string{"logs", "--platform", "docker", "--container", "foreign", "-e", missing}, testApp(q)); code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if got := q.Calls()[1].Argv; got[len(got)-1] != "foreign" {
		t.Errorf("log argv should name the container given, got %v", got)
	}

	// Without --platform there is nothing to fall back on, and the missing file
	// is reported rather than shrugged off.
	q2 := streamFake(nil, nil)
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"logs", "--container", "foreign", "-e", missing}, testApp(q2))
	})
	if code != 2 {
		t.Fatalf("exit=%d, want 2", code)
	}
	if !strings.Contains(stderr, "no-such-env.yaml") {
		t.Errorf("the error should name the file it could not read, got:\n%s", stderr)
	}
	if len(q2.Calls()) != 0 {
		t.Errorf("nothing may run, got %d calls: %+v", len(q2.Calls()), q2.Calls())
	}
}

// TestLogsNoInstancesFoundNamesTheFix covers discovery finding nothing: the
// message has to carry the deployment and namespace it used, since those are what
// the operator would change.
func TestLogsNoInstancesFoundNamesTheFix(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)

	q := streamFake([]queuedResp{{"", nil}}, nil) // the name listing: no pod
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"logs", "-e", filepath.Join(dir, "env.yaml")}, testApp(q))
	})
	if code != 1 {
		t.Fatalf("exit=%d, want 1", code)
	}
	for _, w := range []string{"deployment/solmq-connector", "solace-connectors", "--pod"} {
		if !strings.Contains(stderr, w) {
			t.Errorf("the error should carry %q, got:\n%s", w, stderr)
		}
	}
}

// TestLogsPlatformWithNoSectionAtAllIsLoud is the earlier failure: an env.yaml
// that parses but describes no platform cannot answer --platform either, and
// says so before discovery is even attempted.
func TestLogsPlatformWithNoSectionAtAllIsLoud(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv)

	q := streamFake(nil, nil)
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"logs", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, testApp(q))
	})
	if code != 2 {
		t.Fatalf("exit=%d, want 2", code)
	}
	for _, w := range []string{"kubernetes:", "docker:", "podman:"} {
		if !strings.Contains(stderr, w) {
			t.Errorf("the error should name the sections it looked for, got:\n%s", stderr)
		}
	}
	if len(q.Calls()) != 0 {
		t.Errorf("nothing may run, got %d calls: %+v", len(q.Calls()), q.Calls())
	}
}

// TestReadVerbsAskKubernetesNoPermissionFirst is CR-0006 taken to its end: status,
// logs and cli change nothing, so on kubernetes they ask for no permission up front.
// The first call is the read itself, and a view-only operator is never turned away by
// a question -- what the cluster refuses, the read reports in the platform's own
// words.
func TestReadVerbsAskKubernetesNoPermissionFirst(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv)
	t.Chdir(dir)
	forbidden := `Error from server (Forbidden): pods is forbidden: User "u" cannot list resource "pods" in namespace "prod"`
	refused := fmt.Errorf("exit status 1")
	status := queueFake([]queuedResp{{forbidden, refused}})
	logs := streamFake(nil, []streamed{{stderr: forbidden, err: refused}})
	cli := attachFake(nil, []attached{{code: 1, err: refused}})
	a := testApp(nil)
	withPrompter(&a, true, "")
	for _, c := range []struct {
		args  []string
		r     gdurunner.Runner
		calls func() []runnertest.Call
		want  []string // the first call's leading arguments after the command
	}{
		{[]string{"status", "container", "--platform", "kubernetes", "--namespace", "prod"}, status, status.Calls, []string{"get", "pods"}},
		{[]string{"logs", "--platform", "kubernetes", "--pod", "p", "--namespace", "prod"}, logs, logs.Calls, []string{"logs", "p"}},
		{[]string{"cli", "--platform", "kubernetes", "--pod", "p", "--namespace", "prod"}, cli, cli.Calls, []string{"exec"}},
	} {
		var code int
		capturetest.Stderr(t, func() { code = dispatch(c.args, a.withRunner(c.r)) })
		if code == 0 {
			t.Errorf("%s: a refused read must not exit 0", c.args[0])
		}
		calls := c.calls()
		if len(calls) == 0 || !slices.Contains(calls[0].Argv, c.want[0]) || (len(c.want) > 1 && !slices.Contains(calls[0].Argv, c.want[1])) {
			t.Errorf("%s: the first call should be the read itself (%v), got %+v", c.args[0], c.want, calls)
		}
		if asked := canIAsked(calls); len(asked) != 0 {
			t.Errorf("%s: kubernetes asks no permission up front, got %v", c.args[0], asked)
		}
	}
}

// TestLogsNamedPodIsNotPreChecked pins what naming a pod outright now costs,
// and what it no longer does. A name is taken at its word: there is no
// `get pods <name>` first, because the only thing that lookup ever established
// was which container to read, and that is a constant now. A pod that is not
// there is reported by the platform on the read itself, rather than by a probe
// this tool paid for on every run that named one.
func TestLogsNamedPodIsNotPreChecked(t *testing.T) {
	q := streamFake(nil, []streamed{{stderr: "Error from server (NotFound): pods \"ghost\" not found\n", err: fmt.Errorf("exit status 1")}})
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"logs", "--platform", "kubernetes", "--pod", "ghost", "--namespace", "prod"}, testApp(q))
	})
	if code != 1 {
		t.Fatalf("exit=%d, want 1", code)
	}
	// No permission question either: the read is the whole run.
	if len(q.Calls()) != 1 {
		t.Fatalf("want 1 call (the read), got %d: %+v", len(q.Calls()), q.Calls())
	}
	for _, c := range q.Calls() {
		if slices.Contains(c.Argv, "get") {
			t.Errorf("a named pod must not cost a discovery query, got %v", c.Argv)
		}
	}
	if !strings.Contains(stderr, "ghost") {
		t.Errorf("the failure should name the instance, got:\n%s", stderr)
	}
}

// TestLogsUsesTheSectionCommandOverride pins that logs reaches for the program
// env.yaml names in kubernetes.cli, not just the platform default -- the client
// every read verb builds from the section (newKube).
func TestLogsUsesTheSectionCommandOverride(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+"\nkubernetes:\n  cli: oc\n  name: solmq-connector\n  namespace: prod\n")

	q := streamFake([]queuedResp{{deployPodNames, nil}, {onePodJSON, nil}}, nil)
	var code int
	capturetest.Stdout(t, func() {
		capturetest.Stderr(t, func() {
			code = dispatch([]string{"logs", "-e", filepath.Join(dir, "env.yaml")}, testApp(q))
		})
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	for i, c := range q.Calls() {
		if c.Name() != "oc" {
			t.Errorf("call %d should use the section cli oc, got %v", i, c.Argv)
		}
	}
}

// TestRemovedCommandFlagsAreUnknownFlags pins the removal of --command and
// --allow-command: the program is env.yaml's cli key, any program, so neither flag
// exists on any verb that reached for one. Each is now an unknown flag, a usage
// error that starts nothing.
func TestRemovedCommandFlagsAreUnknownFlags(t *testing.T) {
	for _, verb := range [][]string{
		{"status", "container", "--platform", "kubernetes", "--pod", "pod-a"},
		{"logs", "--platform", "kubernetes", "--pod", "pod-a"},
		{"cli", "--platform", "kubernetes", "--pod", "pod-a"},
	} {
		for _, flagArgs := range [][]string{{"--command", "oc"}, {"--allow-command", "lima"}} {
			t.Run(verb[0]+" "+flagArgs[0], func(t *testing.T) {
				q := attachFake(nil, nil)
				var code int
				stderr := capturetest.Stderr(t, func() {
					code = dispatch(append(slices.Clone(verb), flagArgs...), testApp(q))
				})
				if code != 2 {
					t.Fatalf("exit=%d, want 2", code)
				}
				if !strings.Contains(stderr, "not defined") || !strings.Contains(stderr, flagArgs[0][2:]) {
					t.Errorf("the flag should be reported as not defined, got:\n%s", stderr)
				}
				if len(q.Calls()) != 0 {
					t.Errorf("nothing may run, got %d calls: %+v", len(q.Calls()), q.Calls())
				}
			})
		}
	}
}

// TestReadVerbsPrintTheClientNoticeOnce covers the program notice: a kubernetes.cli
// that is not kubectl (or oc) runs in place of it, said once as an info line on
// stderr -- the module words it -- before the first client runs, and the program
// is the one run.
func TestReadVerbsPrintTheClientNoticeOnce(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+"\nkubernetes:\n  cli: /opt/bin/kubectl\n  name: solmq-connector\n  namespace: prod\n")
	q := streamFake(nil, []streamed{{stdout: "x\n"}})
	var code int
	var stderr string
	capturetest.Stdout(t, func() {
		stderr = capturetest.Stderr(t, func() {
			code = dispatch([]string{"logs", "-e", filepath.Join(dir, "env.yaml"), "--platform", "kubernetes", "--pod", "pod-a"}, testApp(q))
		})
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	const want = "[info] kubernetes.cli: running /opt/bin/kubectl in place of kubectl\n"
	if n := strings.Count(stderr, want); n != 1 {
		t.Errorf("want the notice once, got %d in:\n%s", n, stderr)
	}
	if q.Calls()[0].Name() != "/opt/bin/kubectl" {
		t.Errorf("the program named should be the one run, got %v", q.Calls()[0].Argv)
	}
}

// ---- one instance per run: the picker, and index selection ----

// TestLogsKubernetesArgvShape pins the kubernetes read: a named pod costs no
// discovery at all, and the log is read with the namespace and the connector
// container both named explicitly, so a pod carrying a sidecar cannot have the
// wrong half of it read.
func TestLogsKubernetesArgvShape(t *testing.T) {
	q := streamFake(nil, []streamed{{stdout: "line-a\n"}})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"logs", "--platform", "kubernetes", "--namespace", "prod", "--pod", "pod-a"}, testApp(q))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if len(q.Calls()) != 1 {
		t.Fatalf("want 1 call (the log read), got %d: %+v", len(q.Calls()), q.Calls())
	}
	if want := []string{"kubectl", "logs", "pod-a", "-n", "prod", "-c", spec.ConnectorContainerName}; !reflect.DeepEqual(q.Calls()[0].Argv, want) {
		t.Errorf("log argv = %v, want %v", q.Calls()[0].Argv, want)
	}
	// One instance prints its log and nothing else, so the output pipes cleanly.
	if stdout != "line-a\n" {
		t.Errorf("stdout should be the log alone, got:\n%s", stdout)
	}
}

// TestLogsRejectsImpossibleFlagCombinations covers the combinations refused
// before anything runs. --pod/--container given twice is among them: logs reads
// one instance, so a second is a question it cannot answer, and losing the first
// silently would be worse than saying so.
func TestLogsRejectsImpossibleFlagCombinations(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		want []string
	}{
		{
			name: "follow with previous",
			args: []string{"logs", "--platform", "kubernetes", "--follow", "--previous"},
			want: []string{"--previous", "--follow"},
		},
		{
			name: "two pods",
			args: []string{"logs", "--platform", "kubernetes", "--pod", "a", "--pod", "b"},
			want: []string{"--pod", "once"},
		},
		{
			name: "two containers",
			args: []string{"logs", "--platform", "docker", "--container", "a", "--container", "b"},
			want: []string{"--container", "once"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := streamFake(nil, nil)
			var code int
			stderr := capturetest.Stderr(t, func() { code = dispatch(c.args, testApp(q)) })
			if code != 2 {
				t.Fatalf("exit=%d, want 2", code)
			}
			for _, w := range c.want {
				if !strings.Contains(stderr, w) {
					t.Errorf("the refusal should name %q, got:\n%s", w, stderr)
				}
			}
			if len(q.Calls()) != 0 {
				t.Errorf("nothing may run, got %d calls: %+v", len(q.Calls()), q.Calls())
			}
		})
	}
}

// TestLogsAllIsNotALogsFlag pins the removal: --all searches by image and
// returns many, which is the one thing logs cannot do, so it is an unknown flag
// here rather than one that is accepted and then refused.
func TestLogsAllIsNotALogsFlag(t *testing.T) {
	q := streamFake(nil, nil)
	var code int
	capturetest.Stderr(t, func() {
		code = dispatch([]string{"logs", "--platform", "kubernetes", "--all"}, testApp(q))
	})
	if code != 2 {
		t.Fatalf("exit=%d, want 2", code)
	}
	if len(q.Calls()) != 0 {
		t.Errorf("nothing may run, got %d calls", len(q.Calls()))
	}
}

// TestLogsWithoutASectionToDiscoverFrom covers the discovery branch with nothing
// to work from, reached by naming an instance with the other platform's flag
// (--container on kubernetes, --pod on docker/podman): enough to make the run
// explicit, but leaving no name and no section.
//
// It also pins the verb-aware wording. status offers --all as a way out; logs
// does not have that flag, so naming it here would send an operator to a flag
// their verb does not accept.
func TestLogsWithoutASectionToDiscoverFrom(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-env.yaml")
	for _, c := range []struct {
		platform, wrongFlag, wrongVal, wantSection, wantFix string
	}{
		{"kubernetes", containerFlagName, "solmq-conn", "no kubernetes: section", podFlagName},
		{"docker", podFlagName, "pod-a", "no docker: section", containerFlagName},
		{"podman", podFlagName, "pod-a", "no podman: section", containerFlagName},
	} {
		t.Run(c.platform, func(t *testing.T) {
			q := streamFake([]queuedResp{{"", nil}}, nil)
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{"logs", "--platform", c.platform, c.wrongFlag, c.wrongVal, "-e", missing}, testApp(q))
			})
			if code != 2 {
				t.Fatalf("exit=%d, want 2", code)
			}
			for _, w := range []string{c.wantSection, c.wantFix} {
				if !strings.Contains(stderr, w) {
					t.Errorf("the error should carry %q, got:\n%s", w, stderr)
				}
			}
			if strings.Contains(stderr, allFlagName) {
				t.Errorf("logs has no %s, so the hint must not name it, got:\n%s", allFlagName, stderr)
			}
			if streamedCalls(q) != 0 {
				t.Errorf("no log may be read, got %d stream calls", streamedCalls(q))
			}
		})
	}
}

// unsortedPodsJSON lists three pods in an order kubectl would not return them
// in, so anything relying on the sort has to do the sorting itself.
const unsortedPodsJSON = `{"items":[
 {"metadata":{"name":"pod-c","namespace":"prod"},"spec":{"nodeName":"n1","containers":[{"name":"connector","image":"img:1"}]},"status":{"phase":"Running","containerStatuses":[{"name":"connector","image":"img:1","restartCount":0,"state":{"running":{"startedAt":"2026-01-01T00:00:00Z"}}}]}},
 {"metadata":{"name":"pod-a","namespace":"prod"},"spec":{"nodeName":"n1","containers":[{"name":"connector","image":"img:1"}]},"status":{"phase":"Running","containerStatuses":[{"name":"connector","image":"img:1","restartCount":0,"state":{"running":{"startedAt":"2026-01-01T00:00:00Z"}}}]}},
 {"metadata":{"name":"pod-b","namespace":"prod"},"spec":{"nodeName":"n1","containers":[{"name":"connector","image":"img:1"}]},"status":{"phase":"Running","containerStatuses":[{"name":"connector","image":"img:1","restartCount":0,"state":{"running":{"startedAt":"2026-01-01T00:00:00Z"}}}]}}
]}`

// deployPodNames is the name listing (`get pods -o name`) of a deployment
// solmq-connector with one pod: kube.Client.Pods keeps the names that fit the
// deployment's name, and the pods are then read by those names. The pods the next
// answer carries are what the report is about.
const deployPodNames = "pod/solmq-connector-6f7d8b9c5-x2n4q\n"

// kubeEnvForLogs is a kubernetes section whose deployment name gives discovery the
// pods to find by name, so a bare logs run has something to discover.
const kubeEnvForLogs = `
kubernetes:
  cli: kubectl
  name: solmq-connector
  namespace: prod
`

// TestLogsPickerListsPasteableCommands is the whole point of reading one
// instance: when discovery finds several and none was named, nothing is read and
// the operator is handed exactly what to type next.
func TestLogsPickerListsPasteableCommands(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnvForLogs)
	envPath := filepath.Join(dir, "env.yaml")

	q := streamFake([]queuedResp{{deployPodNames, nil}, {unsortedPodsJSON, nil}}, nil)
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"logs", "-e", envPath, "--tail", "50", "--follow"}, testApp(q))
	})
	// The request was ambiguous: a usage error that answers with what to type next.
	if code != 2 {
		t.Fatalf("exit=%d, want 2", code)
	}
	if streamedCalls(q) != 0 {
		t.Fatalf("the picker must read no log, got %d stream calls", streamedCalls(q))
	}
	// Listed in sorted order, one pasteable command each, carrying the flags
	// already typed and the resolved platform so a paste cannot re-open the menu.
	for _, want := range []string{
		"3 pods match",
		"solmq-conn-util logs --platform kubernetes -e " + envPath + " --follow --tail 50 --pod pod-a",
		"--pod pod-b",
		"--pod pod-c",
		"or by index, 0-2",
		"--pod 0",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the picker is missing %q, got:\n%s", want, stdout)
		}
	}
	if i, j := strings.Index(stdout, "pod-a"), strings.Index(stdout, "pod-b"); i > j {
		t.Errorf("the picker must list in sorted order, got:\n%s", stdout)
	}
}

// TestLogsOneDiscoveredInstanceIsJustRead pins that the picker is for ambiguity
// only: a single match needs no choosing, so it is read directly.
func TestLogsOneDiscoveredInstanceIsJustRead(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnvForLogs)

	q := streamFake([]queuedResp{{deployPodNames, nil}, {onePodJSON, nil}}, []streamed{{stdout: "only-line\n"}})
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"logs", "-e", filepath.Join(dir, "env.yaml")}, testApp(q))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if stdout != "only-line\n" {
		t.Errorf("a single match should print its log alone, got:\n%s", stdout)
	}
}

// TestLogsIndexSelectsFromTheSortedList is why the sort is load-bearing: the
// pod list comes back unsorted, and index 0 must still be the instance an
// operator counts to in the picker and in the status table.
func TestLogsIndexSelectsFromTheSortedList(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnvForLogs)

	for _, c := range []struct{ index, want string }{
		{"0", "pod-a"},
		{"1", "pod-b"},
		{"2", "pod-c"},
	} {
		t.Run(c.index, func(t *testing.T) {
			q := streamFake([]queuedResp{{deployPodNames, nil}, {unsortedPodsJSON, nil}}, []streamed{{stdout: "x\n"}})
			if code := dispatch([]string{"logs", "-e", filepath.Join(dir, "env.yaml"), "--pod", c.index}, testApp(q)); code != 0 {
				t.Fatalf("exit=%d, want 0", code)
			}
			read := q.Last().Argv
			if !slices.Contains(read, c.want) {
				t.Errorf("--pod %s should read %s, got %v", c.index, c.want, read)
			}
		})
	}
}

// TestLogsNameWinsOverIndex covers the rule that keeps indexes from stealing a
// legitimate name: a pod genuinely called "0" is reachable by name, and the
// index reading only applies when nothing is actually named that.
func TestLogsNameWinsOverIndex(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnvForLogs)

	// Two pods, the second literally named "0".
	podsNamedZero := `{"items":[
 {"metadata":{"name":"pod-a","namespace":"prod"},"spec":{"containers":[{"name":"connector","image":"img:1"}]},"status":{"phase":"Running","containerStatuses":[{"name":"connector","image":"img:1","restartCount":0,"state":{"running":{"startedAt":"2026-01-01T00:00:00Z"}}}]}},
 {"metadata":{"name":"0","namespace":"prod"},"spec":{"containers":[{"name":"connector","image":"img:1"}]},"status":{"phase":"Running","containerStatuses":[{"name":"connector","image":"img:1","restartCount":0,"state":{"running":{"startedAt":"2026-01-01T00:00:00Z"}}}]}}
]}`
	q := streamFake([]queuedResp{{deployPodNames, nil}, {podsNamedZero, nil}}, []streamed{{stdout: "x\n"}})
	if code := dispatch([]string{"logs", "-e", filepath.Join(dir, "env.yaml"), "--pod", "0"}, testApp(q)); code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	// Sorted, "0" is index 0 anyway -- so assert the name matched rather than
	// the position: the read must be for the pod called "0".
	read := q.Last().Argv
	if !slices.Contains(read, "0") {
		t.Errorf("the pod named 0 should be read, got %v", read)
	}
}

// TestLogsIndexOutOfRangeNamesTheRange keeps the error actionable: the operator
// needs to know how many there were, not just that the number was wrong.
func TestLogsIndexOutOfRangeNamesTheRange(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnvForLogs)

	q := streamFake([]queuedResp{{deployPodNames, nil}, {unsortedPodsJSON, nil}}, nil)
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"logs", "-e", filepath.Join(dir, "env.yaml"), "--pod", "3"}, testApp(q))
	})
	if code != 1 {
		t.Fatalf("exit=%d, want 1", code)
	}
	for _, want := range []string{"3 pods match", "0-2"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the error should carry %q, got:\n%s", want, stderr)
		}
	}
	if streamedCalls(q) != 0 {
		t.Errorf("no log may be read, got %d stream calls", streamedCalls(q))
	}
}

// TestLogsIndexWithNothingToIndexInto covers an index given where discovery has
// no list to offer: the message has to say that is the problem, rather than
// reporting a missing pod named "0". With no env file there is nothing to
// discover from, which is about what the tool was given, so the exit is 2.
func TestLogsIndexWithNothingToIndexInto(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-env.yaml")
	q := streamFake(nil, nil)
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"logs", "--platform", "kubernetes", "-e", missing, "--pod", "0"}, testApp(q))
	})
	if code != 2 {
		t.Fatalf("exit=%d, want 2", code)
	}
	if !strings.Contains(stderr, "index") {
		t.Errorf("the error should say an index needs a list, got:\n%s", stderr)
	}
	if streamedCalls(q) != 0 {
		t.Errorf("no log may be read, got %d stream calls", streamedCalls(q))
	}
}

// TestStatusAcceptsAnIndexToo pins that the two verbs share one vocabulary: the
// same --pod 1 means the same instance, resolved to a real name before status
// queries anything.
func TestStatusAcceptsAnIndexToo(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnvForLogs)

	q := queueFake([]queuedResp{
		{deployPodNames, nil},   // the name listing for the index
		{unsortedPodsJSON, nil}, // the pods it names, to count them
		{unsortedPodsJSON, nil}, // the report query itself
	})
	if code := dispatch([]string{"status", "container", "-e", filepath.Join(dir, "env.yaml"), "--pod", "1"}, testApp(q)); code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	// calls: 0 the name listing and 1 the read of the pods for the index, 2 the
	// report query. Later calls are the workload summary, which is not what this
	// pins.
	report := q.Calls()[2].Argv
	if !slices.Contains(report, "pod-b") {
		t.Errorf("--pod 1 should resolve to pod-b, got %v", report)
	}
	if slices.Contains(report, "1") {
		t.Errorf("the index must not reach the argv, got %v", report)
	}
}

// TestStatusKeepsPodRepeatable is the other half of the arity split: status
// reports many instances by design, so the one-entry limit is a logs rule only.
func TestStatusKeepsPodRepeatable(t *testing.T) {
	q := queueFake([]queuedResp{{podsJSON, nil}})
	if code := dispatch([]string{"status", "container", "--platform", "kubernetes", "--pod", "pod-a", "--pod", "pod-b"}, testApp(q)); code != 1 {
		t.Fatalf("exit=%d, want 1 (pod-b is a crash loop)", code)
	}
	argv := q.Calls()[0].Argv
	for _, want := range []string{"pod-a", "pod-b"} {
		if !slices.Contains(argv, want) {
			t.Errorf("both pods should be queried, got %v", argv)
		}
	}
}

// ---- the pieces the picker and indexes are built from ----

// TestIsIndex pins what counts as an index. Only a bare run of digits does: a
// name that merely starts with one is a name, or an instance called 0-abc could
// never be reached.
func TestIsIndex(t *testing.T) {
	for _, c := range []struct {
		in   string
		want bool
	}{
		{"0", true},
		{"12", true},
		{"", false},
		{"0-abc", false},
		{"abc", false},
		{"-1", false},
		{"1.0", false},
		{" 1", false},
	} {
		if got := isIndex(c.in); got != c.want {
			t.Errorf("isIndex(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

// TestResolveOneIndexRules covers the three outcomes in one place: an exact name
// always wins, a digit run in range selects positionally, and one past the end
// says how many there were.
func TestResolveOneIndexRules(t *testing.T) {
	refs := []instanceRef{{name: "alpha"}, {name: "0"}, {name: "zeta"}}
	for _, c := range []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{"a plain name passes through", "alpha", "alpha", false},
		{"a name that is digits wins over the index", "0", "0", false},
		{"an index selects positionally", "2", "zeta", false},
		{"an unknown name passes through for discovery to judge", "ghost", "ghost", false},
		{"past the end is an error", "3", "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := resolveOneIndex(c.in, refs, podFlagName, validate.PlatformKubernetes)
			if c.wantErr {
				if err == nil {
					t.Fatalf("want an error for %q", c.in)
				}
				for _, w := range []string{"3 pods match", "0-2"} {
					if !strings.Contains(err.Error(), w) {
						t.Errorf("the error should carry %q, got %v", w, err)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != c.want {
				t.Errorf("resolveOneIndex(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// TestSortIsByNameThenNamespace pins the order an index selects into. The
// namespace tie-break matters for a cross-namespace status --all, where two
// deployments can run pods of the same name.
func TestSortIsByNameThenNamespace(t *testing.T) {
	refs := []instanceRef{
		{name: "b", namespace: "prod"},
		{name: "a", namespace: "prod"},
		{name: "a", namespace: "dev"},
	}
	sortRefs(refs)
	want := []string{"a/dev", "a/prod", "b/prod"}
	for i, w := range want {
		if got := refs[i].name + "/" + refs[i].namespace; got != w {
			t.Errorf("refs[%d] = %s, want %s", i, got, w)
		}
	}

	insts := []statusreport.Instance{
		{Name: "b", Namespace: "prod"},
		{Name: "a", Namespace: "prod"},
		{Name: "a", Namespace: "dev"},
	}
	sortInstances(insts)
	for i, w := range want {
		if got := insts[i].Name + "/" + insts[i].Namespace; got != w {
			t.Errorf("insts[%d] = %s, want %s", i, got, w)
		}
	}
}

// TestNamingHintIsVerbAware pins that a hint never names a flag the verb it came
// from does not accept: status offers --all as a way out, logs has no such flag.
func TestNamingHintIsVerbAware(t *testing.T) {
	for _, c := range []struct {
		verb, platform string
		wantFlag       string
		wantAll        bool
	}{
		{verbStatus, validate.PlatformKubernetes, podFlagName, true},
		{verbStatus, validate.PlatformDocker, containerFlagName, true},
		{verbLogs, validate.PlatformKubernetes, podFlagName, false},
		{verbLogs, validate.PlatformPodman, containerFlagName, false},
		{verbShell, validate.PlatformKubernetes, podFlagName, false},
		{verbShell, validate.PlatformDocker, containerFlagName, false},
	} {
		t.Run(c.verb+"/"+c.platform, func(t *testing.T) {
			got := namingHint(instanceSession{verb: c.verb, platform: c.platform})
			if !strings.Contains(got, c.wantFlag) {
				t.Errorf("hint should name %s, got %q", c.wantFlag, got)
			}
			if strings.Contains(got, allFlagName) != c.wantAll {
				t.Errorf("hint mentions %s = %v, want %v: %q", allFlagName, !c.wantAll, c.wantAll, got)
			}
		})
	}
}

// TestLogsPickerCarriesEveryFlagBack is what makes the picker worth printing:
// every flag already typed has to come back in the suggested command, or pasting
// one silently drops what the operator asked for.
func TestLogsPickerCarriesEveryFlagBack(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnvForLogs)
	envPath := filepath.Join(dir, "env.yaml")

	q := streamFake([]queuedResp{{deployPodNames, nil}, {unsortedPodsJSON, nil}}, nil)
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{
			"logs", "-e", envPath,
			"--namespace", "prod",
			"--previous",
			"--timestamps",
			"--since", "10m",
			"--tail", "50",
		}, testApp(q))
	})
	if code != 2 {
		t.Fatalf("exit=%d, want 2 (an ambiguous request)", code)
	}
	for _, mustNot := range []string{"--command", "--allow-command"} {
		if strings.Contains(stdout, mustNot) {
			t.Errorf("the flag %s is gone and must not be suggested, got:\n%s", mustNot, stdout)
		}
	}
	for _, want := range []string{
		"--platform kubernetes",
		"-e " + envPath,
		"--namespace prod",
		"--previous",
		"--timestamps",
		"--tail 50",
		"--since 10m0s",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the suggested command is missing %q, got:\n%s", want, stdout)
		}
	}
}

// TestInstanceCommandResolution covers the program each platform's client runs,
// as the notice says it (clientNotices): the standard program and kubectl's own
// cousin oc say nothing; any other program, a name or an absolute path, is named
// with the key that set it; podman's own cli is one more key. The section is
// absent on a run with explicit targets, where defaults apply and nothing is said.
func TestInstanceCommandResolution(t *testing.T) {
	kubeOf := func(cli string) *spec.Env {
		return &spec.Env{Kubernetes: &spec.Kubernetes{Kubernetes: envblock.Kubernetes{CLI: cli}}}
	}
	dockerOf := func(cli string) *spec.Env { return &spec.Env{Docker: &spec.Docker{Docker: envblock.Docker{CLI: cli}}} }
	podmanOf := func(cli string) *spec.Env { return &spec.Env{Podman: &spec.Podman{Podman: envblock.Podman{CLI: cli}}} }

	for _, c := range []struct {
		name     string
		platform string
		env      *spec.Env
		want     []string
	}{
		{"kubectl is the standard", validate.PlatformKubernetes, kubeOf("kubectl"), nil},
		{"unset is the standard", validate.PlatformKubernetes, kubeOf(""), nil},
		{"oc is kubectl's own cousin", validate.PlatformKubernetes, kubeOf("oc"), nil},
		{"any other program", validate.PlatformKubernetes, kubeOf("microk8s-kubectl"), []string{"kubernetes.cli: running microk8s-kubectl in place of kubectl"}},
		{"an absolute path", validate.PlatformKubernetes, kubeOf("/opt/bin/kubectl"), []string{"kubernetes.cli: running /opt/bin/kubectl in place of kubectl"}},
		{"docker is the standard", validate.PlatformDocker, dockerOf("docker"), nil},
		{"another docker program", validate.PlatformDocker, dockerOf("nerdctl"), []string{"docker.cli: running nerdctl in place of docker"}},
		{"podman is the standard", validate.PlatformPodman, podmanOf("podman"), nil},
		{"another podman program", validate.PlatformPodman, podmanOf("/usr/local/bin/podman"), []string{"podman.cli: running /usr/local/bin/podman in place of podman"}},
		{"another platform's key says nothing", validate.PlatformPodman, kubeOf("oc2"), nil},
		{"no section", validate.PlatformKubernetes, &spec.Env{}, nil},
		{"nil env", validate.PlatformDocker, nil, nil},
		{"unknown platform", "nonsense", dockerOf("nerdctl"), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := clientNotices(c.platform, c.env); !slices.Equal(got, c.want) {
				t.Errorf("clientNotices(%q) = %q, want %q", c.platform, got, c.want)
			}
		})
	}

	// The kubeconfig path a Windows config writes is read with '/', which every
	// kubectl reads the same.
	kc := kubeConfig(&spec.Kubernetes{Kubernetes: envblock.Kubernetes{ContextFile: `C:\kube\config`, Context: "prod"}})
	if kc.ContextFile != "C:/kube/config" || kc.Context != "prod" {
		t.Errorf("kubeConfig = %+v, want the file with '/' and the context", kc)
	}
	if kc := kubeConfig(nil); kc.CLI != "" || kc.ContextFile != "" || kc.Context != "" {
		t.Errorf("a nil section is the defaults, got %+v", kc)
	}
}

// TestInstanceNamespaceResolution is the same three steps for the namespace,
// including that it stays empty on docker/podman, which have no such concept.
func TestInstanceNamespaceResolution(t *testing.T) {
	e := &spec.Env{Kubernetes: &spec.Kubernetes{}}
	e.Kubernetes.Namespace = "prod"

	for _, c := range []struct {
		name     string
		platform string
		override string
		env      *spec.Env
		want     string
	}{
		{"override wins", validate.PlatformKubernetes, "other", e, "other"},
		{"from the section", validate.PlatformKubernetes, "", e, "prod"},
		{"no section", validate.PlatformKubernetes, "", &spec.Env{}, ""},
		{"nil env", validate.PlatformKubernetes, "", nil, ""},
		{"docker has none", validate.PlatformDocker, "", e, ""},
		{"podman has none", validate.PlatformPodman, "", e, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := instanceNamespace(c.platform, c.override, c.env); got != c.want {
				t.Errorf("instanceNamespace(%q, %q) = %q, want %q", c.platform, c.override, got, c.want)
			}
		})
	}
}

// TestConfiguredInstanceName covers both engines and both missing-section
// errors, including that the message names the section that is absent rather
// than just reporting that nothing was found.
func TestConfiguredInstanceName(t *testing.T) {
	for _, c := range []struct {
		name    string
		sess    instanceSession
		want    string
		wantErr string
	}{
		{
			name: "docker",
			sess: instanceSession{platform: validate.PlatformDocker, env: &spec.Env{Docker: &spec.Docker{Docker: envblock.Docker{Name: "solmq-dk"}}}},
			want: "solmq-dk",
		},
		{
			name: "podman",
			sess: instanceSession{platform: validate.PlatformPodman, env: &spec.Env{Podman: &spec.Podman{Podman: envblock.Podman{Name: "solmq-pm"}}}},
			want: "solmq-pm",
		},
		{
			name:    "docker section absent",
			sess:    instanceSession{verb: verbStatus, platform: validate.PlatformDocker, env: &spec.Env{}},
			wantErr: "no docker: section",
		},
		{
			name:    "podman section absent",
			sess:    instanceSession{verb: verbStatus, platform: validate.PlatformPodman, env: &spec.Env{}},
			wantErr: "no podman: section",
		},
		{
			name:    "nil env",
			sess:    instanceSession{verb: verbLogs, platform: validate.PlatformDocker},
			wantErr: "no docker: section",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := configuredInstanceName(c.sess)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("want an error carrying %q, got %v", c.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != c.want {
				t.Errorf("= %q, want %q", got, c.want)
			}
		})
	}
}

// TestNoPodsFoundExplainsTheBranchItCameFrom pins that an empty result is
// explained in the terms of whichever discovery produced it: a cluster-wide
// find (all three keys named), the deployment whose pods were listed by name, or
// pods named outright. Quoting the deployment back at someone who named pods
// directly would be noise.
func TestNoPodsFoundExplainsTheBranchItCameFrom(t *testing.T) {
	for _, c := range []struct {
		name     string
		workload string
		ns       string
		all      bool
		want     []string
	}{
		{"find", "", "", true, []string{"anywhere in the cluster", allLabel, `"` + allNameStem + `"`, statusreport.ImageMatch}},
		{"deployment", "solmq", "prod", false, []string{"no pods found for deployment/solmq", "prod", podFlagName}},
		{"named pods", "", "prod", false, []string{"none of the named pods", "prod"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := noPodsFound(c.workload, c.ns, c.all)
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("the error should carry %q, got %v", w, err)
				}
			}
		})
	}
}

// ---- o) version -------------------------------------------------------------------

// TestVersionOutputShape pins the exact printed shape in an un-injected test
// build, where the package-level version var still holds its "dev" default.
// The first line is the one a script reads the version from, so the support
// notice follows it (after one blank line) rather than changing it.
func TestVersionOutputShape(t *testing.T) {
	var code int
	stdout := capturetest.Stdout(t, func() { code = run([]string{"version"}) })
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	first := fmt.Sprintf("solmq-conn-util dev %s %s/%s\n", runtime.Version(), runtime.GOOS, runtime.GOARCH)
	want := strings.Join(notice.VersionBlock("solmq-conn-util", "dev"), "\n") + "\n"
	if stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
	if !strings.HasPrefix(stdout, first) {
		t.Errorf("the version line must come first and unchanged, got %q", stdout)
	}
}

// ---- absPath ----------------------------------------------------------------------

func TestAbsPath(t *testing.T) {
	// t.TempDir is absolute on every platform; a rooted path without a volume
	// (a bare backslash prefix) is NOT absolute on Windows, so it cannot serve here.
	abs := t.TempDir()
	if got := absPath("base", abs); got != abs {
		t.Errorf("absolute input must pass through: got %q", got)
	}
	if got := absPath("base", "rel.yaml"); got != filepath.Join("base", "rel.yaml") {
		t.Errorf("relative input must join onto dir: got %q", got)
	}
}

// ---- j) the cli verb: a session inside one instance ----------------------------

// attached is one Attach call's canned result: the status the session ended
// with, and an error only for a session that could not be started at all.
type attached struct {
	code int
	err  error
}

// attachFake is the fake cli needs: cli reaches its instance through Attach while the
// preflight probe and discovery go through Run. Both kinds of call are recorded in one
// ordered list, while the canned answers are queued per kind (runnertest.ByKind) -- the
// same split streamFake uses for logs.
//
// The three *os.File values are ignored outright, and that is exactly why the seam takes
// them as parameters instead of reading os.Stdin itself: the fake needs no terminal, no
// pipe, and no temp file standing in for one.
func attachFake(resp []queuedResp, attaches []attached) *runnertest.Fake {
	replies := make([]runnertest.Reply, len(attaches))
	for i, a := range attaches {
		replies[i] = runnertest.Reply{Code: a.code, Err: a.err}
	}
	return &runnertest.Fake{Script: runnertest.ByKind(queueScript(resp), nil, runnertest.Seq(replies...))}
}

// attachCalls is how many of f's calls opened a session.
func attachCalls(f *runnertest.Fake) int {
	n := 0
	for _, c := range f.Calls() {
		if c.Attach {
			n++
		}
	}
	return n
}

// TestCliRefusesAShellWithoutATerminal is the same non-TTY contract the
// platform menu, the status install prompt and the remove confirmation keep:
// fail with the next step rather than open a session nobody can type into. The
// next step here is the one-shot form, so the message has to name it.
func TestCliRefusesAShellWithoutATerminal(t *testing.T) {
	a := testApp(nil)
	withPrompter(&a, false, "")
	q := attachFake(nil, nil)
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"cli", "--platform", "docker", "--container", "solmq-conn"}, a.withRunner(q))
	})
	if code != 1 {
		t.Fatalf("exit=%d, want 1", code)
	}
	if !strings.Contains(stderr, "cli -- <command>") {
		t.Errorf("the refusal should name the one-shot form, got:\n%s", stderr)
	}
	if len(q.Calls()) != 0 {
		t.Errorf("nothing may run, got %d calls: %+v", len(q.Calls()), q.Calls())
	}
}

// TestCliKubernetesArgvShape pins the session argv: -i and -t both asked for,
// the namespace and the connector container both named, and the "--" that tells
// kubectl where the in-container command starts. Naming a pod costs no
// discovery call, and kubernetes asks no permission first, so the whole run is
// the attach.
func TestCliKubernetesArgvShape(t *testing.T) {
	a := testApp(nil)
	withPrompter(&a, true, "")
	q := attachFake(nil, nil)
	if code := dispatch([]string{"cli", "--platform", "kubernetes", "--pod", "pod-a", "--namespace", "prod"}, a.withRunner(q)); code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if len(q.Calls()) != 1 {
		t.Fatalf("want 1 call (the attach), got %d: %+v", len(q.Calls()), q.Calls())
	}
	want := []string{"kubectl", "exec", "-i", "-t", "pod-a", "-n", "prod", "-c", spec.ConnectorContainerName, "--", runner.ContainerShell}
	if !reflect.DeepEqual(q.Calls()[0].Argv, want) {
		t.Errorf("session argv = %v, want %v", q.Calls()[0].Argv, want)
	}
}

// TestCliEngineArgvShape is the other half: docker and podman stop parsing
// their own flags at the container name, so the options come first and there is
// no "--" and no -c to add.
func TestCliEngineArgvShape(t *testing.T) {
	for _, platform := range []string{"docker", "podman"} {
		t.Run(platform, func(t *testing.T) {
			a := testApp(nil)
			withPrompter(&a, true, "")
			q := attachFake(nil, nil)
			if code := dispatch([]string{"cli", "--platform", platform, "--container", "solmq-conn"}, a.withRunner(q)); code != 0 {
				t.Fatalf("exit=%d, want 0", code)
			}
			if len(q.Calls()) != 2 {
				t.Fatalf("want 2 calls (preflight, the attach), got %d: %+v", len(q.Calls()), q.Calls())
			}
			want := []string{platform, "exec", "-i", "-t", "solmq-conn", runner.ContainerShell}
			if !reflect.DeepEqual(q.Calls()[1].Argv, want) {
				t.Errorf("session argv = %v, want %v", q.Calls()[1].Argv, want)
			}
		})
	}
}

// TestCliOneShotRunsTheCommandWithNoTerminal pins the form a script uses:
// everything after "--" replaces the shell, no -t is asked for because there is
// no prompt to draw, and no -i either while stdin is a terminal -- a command
// that reads stdin would otherwise wait on one that never sends EOF.
func TestCliOneShotRunsTheCommandWithNoTerminal(t *testing.T) {
	a := testApp(nil)
	withPrompter(&a, true, "")
	q := attachFake(nil, nil)
	code := dispatch([]string{"cli", "--platform", "docker", "--container", "solmq-conn", "--", "ls", "-la", "/app/external"}, a.withRunner(q))
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	want := []string{"docker", "exec", "solmq-conn", "ls", "-la", "/app/external"}
	if !reflect.DeepEqual(q.Calls()[1].Argv, want) {
		t.Errorf("one-shot argv = %v, want %v", q.Calls()[1].Argv, want)
	}
}

// TestCliOneShotAttachesStdinWhenSomethingIsPiped is the other side of that
// rule: a stdin that is not a terminal is a stdin something is being piped
// into, so -i is what makes `echo hi | cli -- cat` work. It is also the case
// that proves the one-shot form is allowed without a terminal at all.
func TestCliOneShotAttachesStdinWhenSomethingIsPiped(t *testing.T) {
	a := testApp(nil)
	withPrompter(&a, false, "")
	q := attachFake(nil, nil)
	code := dispatch([]string{"cli", "--platform", "docker", "--container", "solmq-conn", "--", "cat"}, a.withRunner(q))
	if code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	want := []string{"docker", "exec", "-i", "solmq-conn", "cat"}
	if !reflect.DeepEqual(q.Calls()[1].Argv, want) {
		t.Errorf("one-shot argv = %v, want %v", q.Calls()[1].Argv, want)
	}
}

// TestCliPropagatesTheSessionExitStatus is cli's one departure from the 0/1/2
// contract: once the session ran, its own status is the answer, so `exit 3`
// inside the shell reaches the operator as 3.
func TestCliPropagatesTheSessionExitStatus(t *testing.T) {
	a := testApp(nil)
	withPrompter(&a, true, "")
	q := attachFake(nil, []attached{{code: 3}})
	if code := dispatch([]string{"cli", "--platform", "docker", "--container", "solmq-conn"}, a.withRunner(q)); code != 3 {
		t.Errorf("exit=%d, want the session status 3", code)
	}
}

// TestCliSessionThatCouldNotStartIsAnError separates the two: a session that
// never began is this tool failing, which is exit 1 and names the instance.
func TestCliSessionThatCouldNotStartIsAnError(t *testing.T) {
	a := testApp(nil)
	withPrompter(&a, true, "")
	q := attachFake(nil, []attached{{err: fmt.Errorf("docker: not found")}})
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"cli", "--platform", "docker", "--container", "solmq-conn"}, a.withRunner(q))
	})
	if code != 1 {
		t.Fatalf("exit=%d, want 1", code)
	}
	if !strings.Contains(stderr, "solmq-conn") {
		t.Errorf("the failure should name the instance, got:\n%s", stderr)
	}
}

// TestCliRejectsWhatCannotMeanAnything gathers the refusals that are decided
// from the command line alone. Every one of them must reach no process at all:
// a mistake in the invocation costs nothing.
func TestCliRejectsWhatCannotMeanAnything(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		want []string
		code int
	}{
		{
			name: "a bare word is not a target",
			args: []string{"cli", "bogus"},
			want: []string{"unexpected argument", "--pod", "--"},
			code: 2,
		},
		{
			name: "a separator with no command",
			args: []string{"cli", "--platform", "docker", "--container", "c", "--"},
			want: []string{"no command after it"},
			code: 2,
		},
		{
			name: "two pods",
			args: []string{"cli", "--platform", "kubernetes", "--pod", "a", "--pod", "b"},
			want: []string{"--pod may be given once"},
			code: 2,
		},
		{
			name: "two containers",
			args: []string{"cli", "--platform", "docker", "--container", "a", "--container", "b"},
			want: []string{"--container may be given once"},
			code: 2,
		},
		{
			// cli runs an argv and never a shell line, so a glob has nothing to
			// expand it -- which makes one in the command a mistake, and the
			// message has to say where it can be written instead.
			name: "an unsafe command token",
			args: []string{"cli", "--platform", "docker", "--container", "c", "--", "ls", "*"},
			want: []string{"unsafe character", "argv, not a shell line"},
			code: 2,
		},
		{
			name: "an unsafe instance name",
			args: []string{"cli", "--platform", "kubernetes", "--pod", "pod-a;rm -rf /"},
			want: []string{"unsafe character"},
			code: 2,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := testApp(nil)
			withPrompter(&a, true, "")
			q := attachFake(nil, nil)
			var code int
			stderr := capturetest.Stderr(t, func() { code = dispatch(c.args, a.withRunner(q)) })
			if code != c.code {
				t.Fatalf("exit=%d, want %d; stderr:\n%s", code, c.code, stderr)
			}
			for _, w := range c.want {
				if !strings.Contains(stderr, w) {
					t.Errorf("the refusal should mention %q, got:\n%s", w, stderr)
				}
			}
			if len(q.Calls()) != 0 {
				t.Errorf("nothing may run, got %d calls: %+v", len(q.Calls()), q.Calls())
			}
		})
	}
}

// TestCliPickerCarriesTheCommandBehindTheSeparator is the picker's cli-specific
// twist: the in-container command has to stay behind its "--", and therefore
// behind the --pod the picker is telling the operator to add. A line that
// pasted the flag after the command would not parse.
func TestCliPickerCarriesTheCommandBehindTheSeparator(t *testing.T) {
	a := testApp(nil)
	withPrompter(&a, true, "")
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnvForLogs)
	envPath := filepath.Join(dir, "env.yaml")

	q := attachFake([]queuedResp{{deployPodNames, nil}, {unsortedPodsJSON, nil}}, nil)
	var code int
	stdout := capturetest.Stdout(t, func() {
		code = dispatch([]string{"cli", "-e", envPath, "--", "ls", "-la"}, a.withRunner(q))
	})
	// An ambiguous request answered with what to type next is a usage error.
	if code != 2 {
		t.Fatalf("exit=%d, want 2", code)
	}
	if attachCalls(q) != 0 {
		t.Fatalf("the picker must open no session, got %d attaches", attachCalls(q))
	}
	for _, want := range []string{
		"3 pods match; cli takes one",
		"solmq-conn-util cli --platform kubernetes -e " + envPath + " --pod pod-a -- ls -la",
		"--pod pod-b -- ls -la",
		"or by index, 0-2",
		"--pod 0 -- ls -la",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the picker is missing %q, got:\n%s", want, stdout)
		}
	}
}

// TestCliIndexSelectsFromTheSortedList pins that cli indexes into the same
// order logs and status print, so a number copied off one verb means the same
// instance in another.
func TestCliIndexSelectsFromTheSortedList(t *testing.T) {
	a := testApp(nil)
	withPrompter(&a, true, "")
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnvForLogs)

	q := attachFake([]queuedResp{{deployPodNames, nil}, {unsortedPodsJSON, nil}}, nil)
	if code := dispatch([]string{"cli", "-e", filepath.Join(dir, "env.yaml"), "--pod", "1"}, a.withRunner(q)); code != 0 {
		t.Fatalf("exit=%d, want 0", code)
	}
	if len(q.Calls()) != 3 {
		t.Fatalf("want 3 calls (the name listing, get pods, the attach), got %d: %+v", len(q.Calls()), q.Calls())
	}
	// pod-b: the middle of the sorted list, not the middle of the JSON.
	if !slices.Contains(q.Calls()[2].Argv, "pod-b") {
		t.Errorf("index 1 should select pod-b from the sorted list, got %v", q.Calls()[2].Argv)
	}
}

// TestCliPreflightFailureOpensNothing keeps cli on the same contract as status
// and logs: an engine that cannot be reached is reported once, up front, and no
// session is attempted.
func TestCliPreflightFailureOpensNothing(t *testing.T) {
	a := testApp(nil)
	withPrompter(&a, true, "")
	q := attachFake([]queuedResp{{"cannot connect to the docker daemon", fmt.Errorf("exit status 1")}}, nil)
	var code int
	capturetest.Stderr(t, func() {
		code = dispatch([]string{"cli", "--platform", "docker", "--container", "solmq-conn"}, a.withRunner(q))
	})
	if code == 0 {
		t.Fatal("a failed preflight must not exit 0")
	}
	if attachCalls(q) != 0 {
		t.Errorf("no session may be opened, got %d attaches", attachCalls(q))
	}
}

// ---- docker: created stores ---------------------------------------------------

// createdStoreDockerSpec writes env.yaml with a docker section and one created
// truststore, ts, built from ca.pem beside it with its password in
// SOLMQ_TEST_TS_PW, and tlsWF selecting it.
func createdStoreDockerSpec(t *testing.T, dir string) {
	t.Helper()
	filetest.Write(t, dir, "ca.pem", string(certfixture.PEM(certfixture.CA(t, "Root"))))
	filetest.Write(t, dir, "env.yaml", sharedEnv+`
tls:
  stores:
    ts:
      password-env: SOLMQ_TEST_TS_PW
      create:
        certs:
          - ./ca.pem
`+dockerEnv)
	filetest.Write(t, dir, "10.yaml", tlsWF)
}

// envValue is the value of key in a child environment, as KEY=VALUE pairs.
func envValue(env []string, key string) (string, bool) {
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			return v, true
		}
	}
	return "", false
}

// imageStartReply is what `image inspect` prints for an image that starts the
// way storescript records: a JSON list of one image whose config holds its
// entrypoint and its command (containercli.Client.InspectImage decodes it).
func imageStartReply(t *testing.T) string {
	t.Helper()
	ep, err := json.Marshal(storescript.ImageEntrypoint)
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := json.Marshal(storescript.ImageCmd)
	if err != nil {
		t.Fatal(err)
	}
	return `[{"Id":"sha256:img","Config":{"Entrypoint":` + string(ep) + `,"Cmd":` + string(cmd) + `}}]`
}

// A docker deploy carrying a created store builds it and hands it to compose
// in the child environment -- base64-encoded under its secret's name, with the
// digest the stores label is filled from -- never in argv. The image is
// inspected first and starts the way the storescript hands over to.
func TestDeployDockerCarriesCreatedStores(t *testing.T) {
	f := queueFake([]queuedResp{{out: "ok"}, {out: imageStartReply(t)}})
	dir := t.TempDir()
	createdStoreDockerSpec(t, dir)
	t.Setenv("SOLMQ_TEST_TS_PW", "store-pass-123")
	if code := dispatch([]string{"deploy", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, testApp(f)); code != 0 {
		t.Fatalf("exit=%d", code)
	}
	if len(f.Calls()) != 4 || f.Calls()[0].Argv[1] != "info" || !reflect.DeepEqual(f.Calls()[1].Argv[:3], []string{"docker", "image", "inspect"}) ||
		f.Calls()[2].Argv[1] != "ps" || f.Calls()[3].Argv[len(f.Calls()[3].Argv)-2] != "up" {
		t.Fatalf("calls = %+v, want info, image inspect, ps, compose up", f.Calls())
	}
	up := f.Calls()[3]
	enc, ok := envValue(up.Env, "_GEN_TLS_TS_STORE")
	if !ok {
		t.Fatalf("compose up env carries no _GEN_TLS_TS_STORE: %v", up.Env)
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		t.Fatal(err)
	}
	if certs, err := pkcs12.DecodeTrustStore(raw, "store-pass-123"); err != nil || len(certs) != 1 {
		t.Errorf("the environment does not carry the built truststore: %d certificates, err %v", len(certs), err)
	}
	if digest, ok := envValue(up.Env, "_GEN_TLS_STORES_SHA256"); !ok || len(digest) != 64 {
		t.Errorf("stores digest = %q, want 64 hex characters", digest)
	}
	for _, a := range up.Argv {
		if strings.Contains(a, enc[:16]) {
			t.Errorf("store bytes reached argv: %q", a)
		}
	}
}

// An image the engine does not have yet is pulled and then inspected, so the
// check always compares something; one it still cannot describe after the
// pull stops the deploy before anything is written.
func TestDeployDockerPullsAnImageItCannotInspect(t *testing.T) {
	noImage := queuedResp{out: "Error: No such image: img:1", err: errors.New("exit status 1")}
	for _, c := range []struct {
		name  string
		resp  []queuedResp
		code  int
		calls []string // the verb after "docker" in each call
	}{
		{"pulled, then it starts as expected", []queuedResp{{out: "ok"}, noImage, {out: "pulled"}, {out: imageStartReply(t)}}, 0, []string{"info", "image", "pull", "image", "ps", "compose"}},
		{"pulled, still not described", []queuedResp{{out: "ok"}, noImage, {out: "pulled"}, noImage}, 1, []string{"info", "image", "pull", "image"}},
		{"the pull fails", []queuedResp{{out: "ok"}, noImage, {out: "denied", err: errors.New("exit status 1")}}, 1, []string{"info", "image", "pull"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := queueFake(c.resp)
			dir := t.TempDir()
			createdStoreDockerSpec(t, dir)
			t.Setenv("SOLMQ_TEST_TS_PW", "store-pass-123")
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{"deploy", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, testApp(q))
			})
			if code != c.code {
				t.Fatalf("exit=%d, want %d:\n%s", code, c.code, stderr)
			}
			if len(q.Calls()) != len(c.calls) {
				t.Fatalf("calls = %+v, want %v", q.Calls(), c.calls)
			}
			for i, v := range c.calls {
				if q.Calls()[i].Argv[1] != v {
					t.Errorf("call %d = %v, want docker %s ...", i, q.Calls()[i].Argv, v)
				}
			}
			if len(q.Calls()) > 2 && !reflect.DeepEqual(q.Calls()[2].Argv, []string{"docker", "pull", "img:1"}) {
				t.Errorf("call 2 = %v, want the pull", q.Calls()[2].Argv)
			}
		})
	}
}

// An image the engine reports starting any other way than the command the
// storescript hands over to fails the deploy before a compose file is written
// or anything is started.
func TestDeployDockerRefusesAnImageStartingOtherwise(t *testing.T) {
	q := queueFake([]queuedResp{{out: "ok"}, {out: `[{"Id":"sha256:img","Config":{"Entrypoint":["java","-jar","/app.jar"],"Cmd":[]}}]`}})
	dir := t.TempDir()
	createdStoreDockerSpec(t, dir)
	t.Setenv("SOLMQ_TEST_TS_PW", "store-pass-123")
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"deploy", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, testApp(q))
	})
	if code == 0 || !strings.Contains(stderr, `the image img:1 starts with entrypoint ["java" "-jar" "/app.jar"] and command []`) {
		t.Fatalf("exit=%d, stderr:\n%s", code, stderr)
	}
	if len(q.Calls()) != 2 {
		t.Errorf("calls = %+v, want only info and image inspect", q.Calls())
	}
	if _, err := os.Stat(filepath.Join(dir, "docker-compose.yml")); !os.IsNotExist(err) {
		t.Errorf("no compose file may be written: %v", err)
	}
}

// remove needs neither a created store's sources nor any credential: down reads
// a file naming the project and the service alone (compose.Teardown), so the
// store's certificate may be gone and its password-env unset, and the child gets
// no environment at all.
func TestRemoveDockerNeedsNoCreatedStoreSources(t *testing.T) {
	f := newRemoveFake()
	a := testApp(nil)
	withPrompter(&a, true, "y\n")
	dir := t.TempDir()
	createdStoreDockerSpec(t, dir)
	if err := os.Remove(filepath.Join(dir, "ca.pem")); err != nil {
		t.Fatal(err)
	}
	if code := dispatch([]string{"remove", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f)); code != 0 {
		t.Fatalf("exit=%d", code)
	}
	down := f.Calls()[len(f.Calls())-2] // the container check follows it
	if down.Argv[len(down.Argv)-1] != "down" || !slices.Contains(down.Argv, "compose") || !slices.Contains(down.Argv, "-p") {
		t.Errorf("the call before the container check should be `docker compose ... -p <project> down`, got %v", down.Argv)
	}
	if len(down.Env) != 0 {
		t.Errorf("down must get no environment, got %v", down.Env)
	}
	if !strings.Contains(string(down.Stdin), "solmq-conn") {
		t.Errorf("the teardown file should name the service, got:\n%s", string(down.Stdin))
	}
	if strings.Contains(string(down.Stdin), "secrets:") || strings.Contains(string(down.Stdin), "_GEN_") {
		t.Errorf("the teardown file declares no secret, got:\n%s", string(down.Stdin))
	}
}

// podman remove deletes a created store's secret even when the unit that
// mounted it is already gone -- a deploy that failed before writing it, or a
// unit deleted by hand -- and needs no store source to do so: the name comes
// from the tls.stores key. With no unit to read, the names are env.yaml's
// alone: the store password's secret, the two document secrets and the store's.
func TestRemovePodmanDeletesACreatedStoreSecretWithoutTheUnit(t *testing.T) {
	f := newRemoveFake()
	a := testApp(nil)
	podmanQuadletHome(t, &a) // no unit written: the fallback is what is tested
	withPrompter(&a, true, "y\n")
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+`
tls:
  stores:
    ts:
      password-env: SOLMQ_TEST_TS_PW
      create:
        certs:
          - ./gone.pem
`+podmanEnv())
	filetest.Write(t, dir, "10.yaml", tlsWF)
	if code := dispatch([]string{"remove", "--platform", "podman", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f)); code != 0 {
		t.Fatalf("exit=%d", code)
	}
	rm := f.Last().Argv
	want := []string{"podman", "secret", "rm", "--ignore",
		"solmq-conn-SOLMQ_TEST_TS_PW", "solmq-conn-application.yml", "solmq-conn-status-script", "solmq-conn-tls-ts"}
	if !reflect.DeepEqual(rm, want) {
		t.Errorf("last call = %v, want %v", rm, want)
	}
}

// A docker deploy whose existing store is missing stops before anything runs
// -- docker would otherwise create an empty directory in its place -- while
// remove, which mounts nothing, still tears down.
func TestDeployDockerRefusesAMissingStoreFile(t *testing.T) {
	f := newFake()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+"\ntls:\n  stores:\n    ts:\n      password: ts\n      existing:\n        pkcs12: ./certs/missing.p12\n"+dockerEnv)
	filetest.Write(t, dir, "10.yaml", tlsWF)
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"deploy", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, testApp(f))
	})
	if code != 1 || !strings.Contains(stderr, "docker mounts tls.stores.ts.existing.pkcs12 "+filepath.Join(dir, "certs", "missing.p12")+", which does not exist") {
		t.Fatalf("exit=%d, stderr:\n%s", code, stderr)
	}
	if len(f.Calls()) != 0 {
		t.Errorf("nothing may run before the store is there, got %+v", f.Calls())
	}
	a := testApp(nil)
	withPrompter(&a, true, "y\n")
	if code := dispatch([]string{"remove", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(newRemoveFake())); code != 0 {
		t.Errorf("remove must not need the store: exit=%d", code)
	}
}

// ---- one Kubernetes context for the whole run ----

// contextFake is a kubectl whose `config current-context` answers read and which answers every
// other call as newFake does. A test runs it on rawApp, so the run reads its context from it.
func contextFake(read runnertest.Reply) *runnertest.Fake {
	rest := defaultScript(outScript)
	return &runnertest.Fake{NoAttach: true, Script: func(n int, c runnertest.Call) runnertest.Reply {
		if readsContext(c.Argv) {
			return read
		}
		return rest(n, c)
	}}
}

// carriesContext fails t for any call after the first that does not carry --context=name as the
// token after the program, and says how many calls read the context.
func carriesContext(t *testing.T, calls []runnertest.Call, name string) (reads int) {
	t.Helper()
	for i, c := range calls {
		if readsContext(c.Argv) {
			reads++
			continue
		}
		if len(c.Argv) < 2 || c.Argv[1] != "--context="+name {
			t.Errorf("call %d = %v, want --context=%s after the program", i, c.Argv, name)
		}
	}
	return reads
}

// The run reads kubectl's current context once, before its first client is built, and every
// kubectl call of the run carries it, so a context switched in another terminal while the run
// goes cannot move a later call to another cluster. The platform line names the context.
func TestKubernetesRunIsPinnedToOneContext(t *testing.T) {
	f := contextFake(runnertest.Reply{Stdout: "prod\n"})
	code, stderr := runKube(t, testApp(nil).rawApp(f), kubeFixture(t, kubeEnv), "stop")
	if code != 0 {
		t.Fatalf("exit=%d, want 0\n%s", code, stderr)
	}
	calls := f.Calls()
	if len(calls) < 3 || !reflect.DeepEqual(calls[0].Argv, []string{"kubectl", "config", "current-context"}) {
		t.Fatalf("the first call must read the context, got %+v", calls)
	}
	if reads := carriesContext(t, calls, "prod"); reads != 1 {
		t.Errorf("the context was read %d times, want once: %+v", reads, calls)
	}
	if want := ":: platform: kubernetes (context prod)\n"; !strings.Contains(stderr, want) {
		t.Errorf("stderr lacks %q:\n%s", want, stderr)
	}
}

// With kubernetes.context set the run reads nothing: that context is the one every call carries.
func TestKubernetesRunWithAContextKeyReadsNoContext(t *testing.T) {
	f := contextFake(runnertest.Reply{Stdout: "other\n"})
	code, stderr := runKube(t, testApp(nil).rawApp(f), kubeFixture(t, kubeEnv+"  context: ctx-from-file\n"), "stop")
	if code != 0 {
		t.Fatalf("exit=%d, want 0\n%s", code, stderr)
	}
	if reads := carriesContext(t, f.Calls(), "ctx-from-file"); reads != 0 {
		t.Errorf("the context was read %d times, want never: %+v", reads, f.Calls())
	}
	if want := ":: platform: kubernetes (context ctx-from-file)\n"; !strings.Contains(stderr, want) {
		t.Errorf("stderr lacks %q:\n%s", want, stderr)
	}
}

// A kubeconfig with no current context, as kubectl inside a pod has, is not an error: the line
// says the run acts as the pod's service account, and the run goes on with nothing pinned.
func TestKubernetesRunWithNoContextCarriesOnUnpinned(t *testing.T) {
	f := contextFake(runnertest.Fail("error: current-context is not set", errors.New("exit status 1")))
	code, stderr := runKube(t, testApp(nil).rawApp(f), kubeFixture(t, kubeEnv), "stop")
	if code != 0 {
		t.Fatalf("exit=%d, want 0\n%s", code, stderr)
	}
	if want := ":: platform: kubernetes (no kubeconfig context; acting as the pod's service account)\n"; !strings.Contains(stderr, want) {
		t.Errorf("stderr lacks %q:\n%s", want, stderr)
	}
	if len(f.Calls()) < 3 {
		t.Fatalf("the run stopped after the read: %+v", f.Calls())
	}
	for i, c := range f.Calls() {
		for _, tok := range c.Argv {
			if strings.HasPrefix(tok, "--context") {
				t.Errorf("call %d = %v carries a context, want none", i, c.Argv)
			}
		}
	}
}

// A context that cannot be read for any other reason fails the run before a probe or a
// change is made: exit 1, one closing line, one call.
func TestKubernetesRunFailsWhenTheContextCannotBeRead(t *testing.T) {
	f := contextFake(runnertest.Fail("error: unable to read kubeconfig", errors.New("exit status 1")))
	code, stderr := runKube(t, testApp(nil).rawApp(f), kubeFixture(t, kubeEnv), "stop")
	if code != 1 || !strings.Contains(stderr, "[fail] stop kubernetes: the kubeconfig context could not be read: ") ||
		!strings.Contains(stderr, "> set kubernetes.context in env.yaml, or fix the kubeconfig") {
		t.Fatalf("exit=%d, want 1 with the closing line and the hint:\n%s", code, stderr)
	}
	if len(f.Calls()) != 1 {
		t.Errorf("nothing runs after the read that failed, got %+v", f.Calls())
	}
	if strings.Contains(stderr, ":: platform:") {
		t.Errorf("the platform line is not printed for a run that cannot start:\n%s", stderr)
	}
}

// The read verbs treat a context that cannot be read as the live system's failure too: exit 1
// with the same closing line and hint as deploy, not a usage error, and one call only.
func TestReadVerbsFailWithExitOneWhenTheContextCannotBeRead(t *testing.T) {
	for _, tc := range []struct {
		name string
		args func(env string) []string
		what string
	}{
		{"status", func(env string) []string {
			return []string{"status", "container", "--platform", "kubernetes", "-e", env}
		}, "status"},
		{"logs", func(env string) []string { return []string{"logs", "--platform", "kubernetes", "-e", env} }, "logs"},
		{"cli", func(env string) []string { return []string{"cli", "--platform", "kubernetes", "-e", env, "--", "ls"} }, "cli"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := contextFake(runnertest.Fail("error: unable to read kubeconfig", errors.New("exit status 1")))
			env := kubeFixture(t, kubeEnv)
			var code int
			stderr := capturetest.Stderr(t, func() { code = dispatch(tc.args(env), testApp(nil).rawApp(f)) })
			if code != 1 || !strings.Contains(stderr, "[fail] "+tc.what+": the kubeconfig context could not be read: ") ||
				!strings.Contains(stderr, "> set kubernetes.context in env.yaml, or fix the kubeconfig") {
				t.Fatalf("exit=%d, want 1 with the closing line and the hint:\n%s", code, stderr)
			}
			if len(f.Calls()) != 1 {
				t.Errorf("nothing runs after the read that failed, got %+v", f.Calls())
			}
		})
	}
}

// A platform picked because it is the only section says so inside the same parentheses.
func TestKubernetesPlatformLineNamesTheOnlySectionAndTheContext(t *testing.T) {
	f := contextFake(runnertest.Reply{Stdout: "prod\n"})
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", minimalKubeEnv)
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"stop", "-e", filepath.Join(dir, "env.yaml")}, testApp(nil).rawApp(f))
	})
	if code != 0 {
		t.Fatalf("exit=%d, want 0\n%s", code, stderr)
	}
	if want := ":: platform: kubernetes (the only section present in env.yaml; context prod)\n"; !strings.Contains(stderr, want) {
		t.Errorf("stderr lacks %q:\n%s", want, stderr)
	}
}

// status, logs and cli build their client from the session (resolveInstanceSession), which reads
// the context once too: the one client every read of the run goes through carries it.
func TestKubernetesReadVerbsCarryTheRunsContext(t *testing.T) {
	f := contextFake(runnertest.Reply{Stdout: "prod\n"})
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", minimalKubeEnv)
	s, err := resolveInstanceSession(instanceRequest{verb: verbStatus, envPath: filepath.Join(dir, "env.yaml"), platform: "kubernetes"}, testApp(nil).rawApp(f))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.kube.Get(bg(), kube.GetOptions{Namespace: "solace-connectors", Output: "name"}, "pods"); err != nil {
		t.Fatal(err)
	}
	if got := len(f.Calls()); got != 2 {
		t.Fatalf("want the read of the context and one get, got %d: %+v", got, f.Calls())
	}
	if reads := carriesContext(t, f.Calls(), "prod"); reads != 1 {
		t.Errorf("the context was read %d times, want once", reads)
	}
}

// A word that names a platform is not an argument: the usage error says so and names
// --platform, and any other word is refused the same way.
func TestPlatformWordIsNotAnArgument(t *testing.T) {
	for _, verb := range []string{"deploy", "remove", "generate"} {
		t.Run(verb, func(t *testing.T) {
			f := newFake()
			var code int
			stderr := capturetest.Stderr(t, func() { code = dispatch([]string{verb, "kubernetes"}, testApp(f)) })
			if want := `"kubernetes" is not an argument; the platform is selected with --platform kubernetes`; code != 2 || !strings.Contains(stderr, want) {
				t.Errorf("exit=%d, want 2 with %q:\n%s", code, want, stderr)
			}
			if len(f.Calls()) != 0 {
				t.Errorf("nothing may run, got %+v", f.Calls())
			}
		})
	}
	for _, verb := range []string{"deploy", "remove"} {
		stderr := capturetest.Stderr(t, func() { dispatch([]string{verb, "extra"}, testApp(newFake())) })
		if want := `unexpected argument "extra" (the platform is selected with --platform)`; !strings.Contains(stderr, want) {
			t.Errorf("%s: stderr lacks %q:\n%s", verb, want, stderr)
		}
	}
}
