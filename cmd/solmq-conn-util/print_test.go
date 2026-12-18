package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/capturetest"
	"github.com/hafio/go-deploy-utility/exitcode"
	"github.com/hafio/go-deploy-utility/filetest"
	"github.com/hafio/go-deploy-utility/output"
)

// appOver is a testApp whose two writers are buffers, so a test sees which stream a line
// reached without swapping the process's own.
func appOver(out, errw *bytes.Buffer) app {
	a := testApp(nil)
	a.stdout = func() io.Writer { return out }
	a.stderr = func() io.Writer { return errw }
	return a
}

// finish prints the one closing line a command that changes something ends with, on stderr,
// and returns the code its error stands for; an error already on the screen as a summary is
// not printed again.
func TestFinishPrintsTheClosingLineOnceAndReturnsTheCode(t *testing.T) {
	var t0 output.Tally
	summarised := output.New(nil).Counting(&t0)
	summarised.Fail("x")
	for _, c := range []struct {
		name     string
		err      error
		wantCode int
		want     string
	}{
		{"success", nil, 0, "[ ok ] deploy podman\n"},
		{"a failure", errors.New("pull failed"), 1, "[fail] deploy podman: pull failed\n"},
		{"a usage error", exitcode.Usagef("no such platform"), 2, "[fail] deploy podman: no such platform\n"},
		{"already on the screen", summarised.Summary("validate", &t0), 1, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			var out, errw bytes.Buffer
			a := appOver(&out, &errw)
			if code := a.finish("deploy podman", c.err); code != c.wantCode {
				t.Errorf("exit = %d, want %d", code, c.wantCode)
			}
			if errw.String() != c.want || out.Len() != 0 {
				t.Errorf("stderr = %q, stdout = %q, want %q and nothing", errw.String(), out.String(), c.want)
			}
		})
	}
}

// A question answered no says so on stderr, with no closing line, and the exit is 0.
func TestDeclinedSaysNothingWasChanged(t *testing.T) {
	var out, errw bytes.Buffer
	a := appOver(&out, &errw)
	if code := a.declined(); code != 0 {
		t.Errorf("exit = %d, want 0", code)
	}
	if errw.String() != "[info] cancelled; nothing was changed\n" || out.Len() != 0 {
		t.Errorf("stderr = %q, stdout = %q", errw.String(), out.String())
	}
}

// progress goes to the stderr writer and results to the stdout writer; an app with neither set
// falls back to the process's own streams, so an actionOpts built without one still prints.
func TestPrintersFollowTheAppsWriters(t *testing.T) {
	var out, errw bytes.Buffer
	a := appOver(&out, &errw)
	a.progress().Warn("careful")
	a.results().OK("done")
	if errw.String() != "[warn] careful\n" || out.String() != "[ ok ] done\n" {
		t.Errorf("stderr = %q, stdout = %q", errw.String(), out.String())
	}

	var zero app
	var stderr string
	stdout := capturetest.Stdout(t, func() {
		stderr = capturetest.Stderr(t, func() {
			zero.progress().Info("to stderr")
			zero.results().Info("to stdout")
		})
	})
	if stderr != "[info] to stderr\n" || stdout != "[info] to stdout\n" {
		t.Errorf("zero app: stderr = %q, stdout = %q", stderr, stdout)
	}
}

// What a client writes through the app's capture shows as it happens, and the capture still
// holds it for the code that reads it.
func TestCaptureShowsOutputAsItHappensAndKeepsIt(t *testing.T) {
	var out, errw bytes.Buffer
	a := appOver(&out, &errw)
	c := a.capture()
	_, _ = c.Write([]byte("pulling\n"))
	if errw.String() != "pulling\n" || c.String() != "pulling\n" || out.Len() != 0 {
		t.Errorf("stderr = %q, capture = %q, stdout = %q", errw.String(), c.String(), out.String())
	}
}

// A flag the verb does not know is a [fail] row with the hint, on stderr; the flag package's
// own untagged message is not printed.
func TestAnUnknownFlagIsATaggedFailRowWithTheHint(t *testing.T) {
	var out, errw bytes.Buffer
	a := appOver(&out, &errw)
	if code := dispatch([]string{"deploy", "--nope"}, a); code != 2 {
		t.Errorf("exit = %d, want 2", code)
	}
	want := "[fail] deploy: flag provided but not defined: -nope\n[info] run 'solmq-conn-util help deploy' for its arguments and flags\n"
	if errw.String() != want || out.Len() != 0 {
		t.Errorf("stderr = %q, want %q (stdout %q)", errw.String(), want, out.String())
	}
}

// Help for an exit 2 goes to stderr, help that was asked for to stdout.
func TestHelpGoesToTheStreamTheExitCodeImplies(t *testing.T) {
	var out, errw bytes.Buffer
	if code := dispatch(nil, appOver(&out, &errw)); code != 2 || out.Len() != 0 || !strings.Contains(errw.String(), "Usage:") {
		t.Errorf("no command: exit %d, stdout %q, stderr %q", code, out.String(), errw.String())
	}
	out.Reset()
	errw.Reset()
	if code := dispatch([]string{"help", "nope"}, appOver(&out, &errw)); code != 2 || out.Len() != 0 ||
		!strings.Contains(errw.String(), "[fail] unknown command \"nope\"") {
		t.Errorf("help nope: exit %d, stdout %q, stderr %q", code, out.String(), errw.String())
	}
	out.Reset()
	errw.Reset()
	if code := dispatch([]string{"help", "deploy"}, appOver(&out, &errw)); code != 0 || errw.Len() != 0 || !strings.Contains(out.String(), "Usage:") {
		t.Errorf("help deploy: exit %d, stdout %q, stderr %q", code, out.String(), errw.String())
	}
}

// validate prints one row per check on stdout, keyed by what was checked, and ends with the
// summary: a valid env file is an [ok] row, a warning in a workflow is a [warn] row keyed by its
// file in place of the workflows row, and warnings alone exit 0.
func TestValidatePrintsOneRowPerCheckAndTheSummary(t *testing.T) {
	var out, errw bytes.Buffer
	dir := workflowDir(t, validWF)
	a := appOver(&out, &errw)
	if code := dispatch([]string{"validate", "-e", filepath.Join(dir, "env.yaml")}, a); code != 0 {
		t.Fatalf("exit = %d:\n%s%s", code, out.String(), errw.String())
	}
	for _, want := range []string{"[ ok ] env.yaml : valid\n", "[warn] 10.yaml  : target solace:", "--- summary ---", "[ ok ] validate: 1 ok, 1 warn, 0 skip, 0 fail\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, out.String())
		}
	}
	if errw.Len() != 0 {
		t.Errorf("a valid validate prints nothing on stderr, got %q", errw.String())
	}
}

// A problem in a workflow is a [fail] row keyed by its file in place of the workflows row, exit 2,
// and a host check that cannot run until the file is valid is a [skip] row, not silence.
func TestValidateSkipsTheHostCheckOfAFileThatDoesNotGenerate(t *testing.T) {
	var out, errw bytes.Buffer
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", invalidWF)
	a := appOver(&out, &errw)
	if code := dispatch([]string{"validate", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(newFake())); code != 2 {
		t.Fatalf("exit = %d, want 2:\n%s%s", code, out.String(), errw.String())
	}
	for _, want := range []string{"[fail] 10.yaml", "[skip] docker host : not checked until the file above is valid", "--- summary ---", "[fail] validate: "} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "[ ok ] workflows") {
		t.Errorf("a failing workflow must not also be an [ok] row:\n%s", out.String())
	}
}

// A validate that finds only a failed host check exits 1, not 2.
func TestValidateExitsOneForAFailedHostCheckAlone(t *testing.T) {
	var out, errw bytes.Buffer
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+"\ntls:\n  stores:\n    ts:\n      password: ts\n      existing:\n        pkcs12: ./certs/missing.p12\n"+dockerEnv)
	filetest.Write(t, dir, "10.yaml", strings.Replace(tlsWF, "    truststore: ts\n", "    truststore: ts\n", 1))
	a := appOver(&out, &errw)
	if code := dispatch([]string{"validate", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(newFake())); code != 1 {
		t.Errorf("exit = %d, want 1:\n%s%s", code, out.String(), errw.String())
	}
	if !strings.Contains(out.String(), "[fail] docker host : ") {
		t.Errorf("stdout lacks the docker host row:\n%s", out.String())
	}
}

// generate -o writes the file, says which env file and platform it used as steps and ends with
// the closing line; stdout stays empty. Without -o the artifact alone is on stdout.
func TestGenerateToAFileEndsWithTheClosingLine(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)
	target := filepath.Join(t.TempDir(), "compose.yaml")
	var out, errw bytes.Buffer
	a := appOver(&out, &errw)
	if code := dispatch([]string{"generate", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml"), "-o", target}, a); code != 0 {
		t.Fatalf("exit = %d:\n%s", code, errw.String())
	}
	for _, want := range []string{":: env file: " + filepath.Join(dir, "env.yaml"), ":: platform: docker", "[ ok ] generate docker\n"} {
		if !strings.Contains(errw.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, errw.String())
		}
	}
	if _, err := os.Stat(target); err != nil || out.Len() != 0 {
		t.Errorf("the file must be written and stdout empty: %v, %q", err, out.String())
	}

	out.Reset()
	errw.Reset()
	if code := dispatch([]string{"generate", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml"), "-o", filepath.Join(dir, "no", "such", "dir", "c.yaml")}, a); code != 1 ||
		!strings.Contains(errw.String(), "[fail] generate docker: ") {
		t.Errorf("an unwritable -o is a [fail] closing line and exit 1, got %q", errw.String())
	}
}

// overwriteRun renders docker's compose file to an -o path that already holds "old\n" and returns
// the exit code, the prompter's question text, stderr and the file's content afterwards.
func overwriteRun(t *testing.T, terminal bool, input string, extra ...string) (code int, asked, errw, content string) {
	t.Helper()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)
	target := filepath.Join(t.TempDir(), "compose.yaml")
	if err := os.WriteFile(target, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, eb bytes.Buffer
	a := appOver(&out, &eb)
	q := withPrompter(&a, terminal, input)
	args := append([]string{"generate", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml"), "-o", target}, extra...)
	code = dispatch(args, a)
	b, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	return code, q.String(), eb.String(), string(b)
}

// generate -o on an existing file asks after the rendering; a yes replaces it.
func TestGenerateOverwriteAsksAndReplacesOnYes(t *testing.T) {
	code, asked, errw, got := overwriteRun(t, true, "y\n")
	if code != 0 || got == "old\n" || !strings.Contains(got, "solmq-conn") {
		t.Errorf("a yes must replace the file: exit %d, content %q, stderr %q", code, got, errw)
	}
	if !strings.Contains(asked, "compose.yaml exists and will be replaced -- continue? [y/N]") {
		t.Errorf("the question must name the file, got %q", asked)
	}
	if !strings.Contains(errw, "[ ok ] generate docker\n") {
		t.Errorf("stderr lacks the closing line:\n%s", errw)
	}
}

// A decline ends as the other declines do: exit 0, "cancelled", the old file whole.
func TestGenerateOverwriteDeclinedKeepsTheFile(t *testing.T) {
	code, _, errw, got := overwriteRun(t, true, "n\n")
	if code != 0 || got != "old\n" || !strings.Contains(errw, "cancelled; nothing was changed") {
		t.Errorf("a no must keep the file: exit %d, content %q, stderr %q", code, got, errw)
	}
}

// --no-prompt approves without asking, even where there is no terminal to ask on.
func TestGenerateOverwriteNoPromptApproves(t *testing.T) {
	code, asked, errw, got := overwriteRun(t, false, "", "--no-prompt")
	if code != 0 || got == "old\n" || asked != "" {
		t.Errorf("--no-prompt must replace without a question: exit %d, asked %q, content %q, stderr %q", code, asked, got, errw)
	}
}

// With no terminal and no flag the run fails, names --no-prompt and leaves the file alone.
func TestGenerateOverwriteOffATerminalNamesNoPrompt(t *testing.T) {
	code, _, errw, got := overwriteRun(t, false, "")
	if code != 1 || got != "old\n" || !strings.Contains(errw, "--no-prompt") {
		t.Errorf("exit %d, content %q, stderr %q; want exit 1, the old file and a hint at --no-prompt", code, got, errw)
	}
}

// A new file asks nothing, and a symbolic link is refused before any question and not written through.
func TestGenerateOutputNewFileAsksNothingAndLinkIsRefused(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)
	var out, errw bytes.Buffer
	a := appOver(&out, &errw)
	q := withPrompter(&a, true, "")
	target := filepath.Join(t.TempDir(), "compose.yaml")
	if code := dispatch([]string{"generate", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml"), "-o", target}, a); code != 0 || q.Len() != 0 {
		t.Fatalf("a new file asks nothing: exit %d, asked %q", code, q.String())
	}

	real := filepath.Join(t.TempDir(), "real.yaml")
	if err := os.WriteFile(real, []byte("real\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link.yaml")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symbolic links are not available here: %v", err)
	}
	errw.Reset()
	if code := dispatch([]string{"generate", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml"), "-o", link}, a); code != 1 ||
		!strings.Contains(errw.String(), "symbolic link") || q.Len() != 0 {
		t.Errorf("a link is refused before any question: exit %d, stderr %q, asked %q", code, errw.String(), q.String())
	}
	if b, _ := os.ReadFile(real); string(b) != "real\n" {
		t.Errorf("the link's target must stay as it was, got %q", b)
	}
}

// A platform reply that is no choice is exit 2 with the --platform hint.
func TestPlatformMenuBadReplyNamesThePlatformFlag(t *testing.T) {
	var out, errw bytes.Buffer
	a := appOver(&out, &errw)
	withPrompter(&a, true, "9\n")
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)
	if code := dispatch([]string{"deploy", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(newFake())); code != 2 {
		t.Errorf("exit = %d, want 2:\n%s", code, errw.String())
	}
	if !strings.Contains(errw.String(), "pass --platform instead") {
		t.Errorf("stderr should name --platform, got %q", errw.String())
	}
}

// examples ends with its closing line and keeps stdout empty.
func TestExamplesEndsWithItsClosingLine(t *testing.T) {
	var out, errw bytes.Buffer
	a := appOver(&out, &errw)
	if code := dispatch([]string{"examples", filepath.Join(t.TempDir(), "ex")}, a); code != 0 {
		t.Fatalf("examples exit = %d:\n%s", code, errw.String())
	}
	if !strings.HasSuffix(errw.String(), "[ ok ] examples\n") || out.Len() != 0 {
		t.Errorf("examples: stderr %q, stdout %q", errw.String(), out.String())
	}
}

// workflowsValid words the ok row of the workflows check by count.
func TestWorkflowsValidWordsTheOkRowByCount(t *testing.T) {
	if got := workflowsValid(1); got != "1 file, valid" {
		t.Errorf("one file = %q", got)
	}
	if got := workflowsValid(3); got != "3 files, each valid" {
		t.Errorf("three files = %q", got)
	}
}

// A PersistentVolume kubectl answers "configured" for is a [warn] row that says the change
// to libs.pvc.create is not in effect; one that was created, or any other object, is not.
func TestWarnIfPVUnchangedIsAWarnRowForAConfiguredVolume(t *testing.T) {
	var out, errw bytes.Buffer
	a := appOver(&out, &errw)
	a.warnIfPVUnchanged("persistentvolume/solmq-libs configured\npersistentvolume/other created\ndeployment.apps/x configured\n")
	want := "[warn] persistentvolume/solmq-libs already existed; "
	if !strings.HasPrefix(errw.String(), want) || strings.Count(errw.String(), "[warn]") != 1 {
		t.Errorf("stderr = %q, want one row starting %q", errw.String(), want)
	}
}

// A podman section whose spec does not generate has its host check skipped, like docker's.
func TestValidateSkipsThePodmanHostCheckOfAFileThatDoesNotGenerate(t *testing.T) {
	var out, errw bytes.Buffer
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+podmanEnv())
	filetest.Write(t, dir, "10.yaml", invalidWF)
	a := appOver(&out, &errw)
	if code := dispatch([]string{"validate", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(newFake())); code != 2 {
		t.Fatalf("exit = %d, want 2:\n%s%s", code, out.String(), errw.String())
	}
	if !strings.Contains(out.String(), "[skip] podman host : not checked until the file above is valid") {
		t.Errorf("stdout lacks the skip row:\n%s", out.String())
	}
}

// A menu whose input ends before a reply is exit 2 with the --platform hint.
func TestPlatformMenuWithNoReplyNamesThePlatformFlag(t *testing.T) {
	var out, errw bytes.Buffer
	a := appOver(&out, &errw)
	withPrompter(&a, true, "")
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+kubeEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", validWF)
	if code := dispatch([]string{"deploy", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(newFake())); code != 2 ||
		!strings.Contains(errw.String(), "pass --platform instead") {
		t.Errorf("exit = %d, stderr %q", code, errw.String())
	}
}

// Every failure ends with one closing line that names its command: "<command>" before the
// platform is known, "<command> <platform>" after, and several problems are one line with the
// others on ">" lines. The exit codes are the contract's.
func TestEveryFailureLineNamesItsCommand(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent.yaml")
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+dockerEnv)
	filetest.Write(t, dir, "10.yaml", invalidWF)
	for _, c := range []struct {
		name     string
		args     []string
		wantCode int
		want     string
	}{
		{"validate, missing file", []string{"validate", "-e", missing}, 2, "[fail] validate: reading " + missing},
		{"deploy, missing file", []string{"deploy", "-e", missing}, 2, "[fail] deploy: reading " + missing},
		{"generate, missing file", []string{"generate", "-e", missing}, 2, "[fail] generate: reading " + missing},
		{"generate config, bad workflow", []string{"generate", "config", "-e", filepath.Join(dir, "env.yaml")}, 2, "[fail] generate config: "},
		{"generate docker, bad workflow", []string{"generate", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, 2, "[fail] generate docker: "},
		{"deploy docker, bad workflow", []string{"deploy", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, 2, "[fail] deploy docker: "},
		{"logs, extra word", []string{"logs", "x"}, 2, "[fail] logs: unexpected argument \"x\""},
		{"cli, extra word", []string{"cli", "x"}, 2, "[fail] cli: unexpected argument \"x\""},
		{"download, unknown set", []string{"download", "jar", "nope"}, 2, "[fail] download: unknown set \"nope\""},
		{"auto-complete, unknown shell", []string{"auto-complete", "nope"}, 2, "[fail] auto-complete: unknown shell \"nope\""},
		{"start, unknown platform", []string{"start", "--platform", "nope", "-e", filepath.Join(dir, "env.yaml")}, 2, "[fail] start: --platform \"nope\""},
	} {
		t.Run(c.name, func(t *testing.T) {
			var out, errw bytes.Buffer
			a := appOver(&out, &errw)
			if code := dispatch(c.args, a.withRunner(newFake())); code != c.wantCode {
				t.Errorf("exit = %d, want %d:\n%s", code, c.wantCode, errw.String())
			}
			if !strings.Contains(errw.String(), c.want) || strings.Count(errw.String(), "[fail]") != 1 {
				t.Errorf("stderr should carry one [fail] line starting %q, got:\n%s", c.want, errw.String())
			}
		})
	}
}
