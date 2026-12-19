// Command solmq-conn-util generates and deploys the Solace PubSub+ Connector for IBM
// MQ from a single env.yaml: it consolidates a folder of per-workflow YAML files
// into an application.yml and, per platform, into Kubernetes manifests, a docker
// compose file, or a podman quadlet unit -- and can apply, tear down, check the
// status of, or read the logs of those by shelling out to kubectl/oc, docker, or
// podman/systemctl.
//
//	solmq-conn-util generate [config] [--no-prompt] [--platform kubernetes|docker|podman] [-e env.yaml] [-o out]
//	solmq-conn-util deploy   [--no-prompt] [--platform kubernetes|docker|podman] [-e env.yaml]
//	solmq-conn-util remove   [--no-prompt] [--platform kubernetes|docker|podman] [-e env.yaml]
//	solmq-conn-util status   <container|application|all> [-d] [-w] [--all] [--output table|json] [--install] [--platform kubernetes|docker|podman] [-e env.yaml]
//	solmq-conn-util logs     [--follow] [--previous] [--tail N] [--since d] [--timestamps] [--pod name|index] [--container name|index] [--platform kubernetes|docker|podman] [-e env.yaml]
//	solmq-conn-util version
//	solmq-conn-util validate [-e env.yaml]
//	solmq-conn-util examples [dir] [-f]
//	solmq-conn-util download jar mq|syslog [dir] [--url u] [--version v] [--omit-lib-file file] [--include-provided] [-f]
//	solmq-conn-util auto-complete bash|zsh|fish|powershell
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hafio/go-deploy-utility/abbrev"
	"github.com/hafio/go-deploy-utility/atomicfile"
	"github.com/hafio/go-deploy-utility/confirm"
	"github.com/hafio/go-deploy-utility/containerart/quadlet"
	"github.com/hafio/go-deploy-utility/containercli"
	"github.com/hafio/go-deploy-utility/exitcode"
	"github.com/hafio/go-deploy-utility/kube"
	"github.com/hafio/go-deploy-utility/kube/nsgate"
	"github.com/hafio/go-deploy-utility/kube/rbac"
	"github.com/hafio/go-deploy-utility/notice"
	"github.com/hafio/go-deploy-utility/output"
	"github.com/hafio/go-deploy-utility/podman"
	gdurunner "github.com/hafio/go-deploy-utility/runner"
	"github.com/hafio/go-deploy-utility/systemd"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/dockergen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/examples"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/gen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/libs"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/runner"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/scan"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/storescript"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/validate"
)

const (
	defaultEnvFile = "env.yaml"

	tgtConfig     = "config"
	tgtKubernetes = "kubernetes"
	tgtDocker     = "docker"
	tgtPodman     = "podman"
)

// platformNames lists the three deploy-platform section keys, in the order
// commands.go's --platform meaning documents them. generate (without
// "config"), deploy, remove, and status all resolve to one of these three via
// resolvePlatform; every platform-keyed map in this file (platformGenerators,
// actTargets, removeTargets) is gated against this same list by
// TestPlatformMapsCoverThreeNames.
var platformNames = []string{tgtKubernetes, tgtDocker, tgtPodman}

// platformAliasList is the accepted short spellings of a --platform value,
// paired with the canonical section key each resolves to. A slice rather than
// a bare map so the order is fixed: platformSpellings renders it into the
// "must be" error, and map iteration order would make that message -- and any
// test asserting it -- vary between runs once a platform has more than one
// alias.
//
// Curated rather than derived from a prefix rule, for the same reason the verb
// aliases are (cliVerb.Aliases): a prefix scheme silently changes meaning when
// a name is added. Only kubernetes has a widely recognized short form; dk and
// pm are this tool's own, which is why the --platform meaning and the user
// guide spell them out rather than leaving them to be guessed.
var platformAliasList = []struct{ Alias, Canonical string }{
	{"kube", tgtKubernetes},
	{"dk", tgtDocker},
	{"pm", tgtPodman},
}

// platformAbbrev is platformNames and platformAliasList as the shared module's
// abbreviation set, which enforces the alias rule when it is built: lower-case
// letters and digits, shorter than the word, unique, never a canonical name.
var platformAbbrev = newPlatformAbbrev()

func newPlatformAbbrev() *abbrev.Set {
	entries := make([]abbrev.Entry, 0, len(platformNames))
	for _, name := range platformNames {
		e := abbrev.Entry{Canonical: name}
		for _, a := range platformAliasList {
			if a.Canonical == name {
				e.Short = append(e.Short, a.Alias)
			}
		}
		entries = append(entries, e)
	}
	return abbrev.New("platform", entries)
}

// platformSpellings lists every accepted --platform value, canonical names
// first, for the "must be" error so a rejected value names its alternatives.
func platformSpellings() []string {
	out := append([]string(nil), platformNames...)
	for _, e := range platformAliasList {
		out = append(out, e.Alias)
	}
	return out
}

// resolvePlatformAlias returns val's canonical platform name when val is a
// known alias, otherwise val unchanged -- resolvePlatform's validation is what
// rejects an unknown value.
func resolvePlatformAlias(val string) string {
	if canon, ok := platformAbbrev.Expand(val); ok {
		return canon
	}
	return val
}

// version is solmq-conn-util's own version, stamped at build time via
// -ldflags "-X main.version=<tag>"; "dev" is what an un-injected local build
// reports.
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:]))
}

// app is what a command reads from the process and the machine rather than
// from its arguments: the runner, the host facts, the prompter, the stderr
// terminal check, the library downloader and how many status scripts run at
// once. run builds the live one once (liveApp); a test builds its own
// (testApp) instead of overwriting package variables.
type app struct {
	// r is the runner every command shells out through: gdurunner.Exec in
	// production, a fake in tests that inspect what would run.
	r gdurunner.Runner
	// host is how deploy, remove, the lifecycle verbs, status and validate learn
	// the effective uid, the environment and the subordinate-id files, so a test
	// supplies its own rather than depending on the machine it runs on.
	host hostFacts
	// prompter is the run's one confirmation seam: the platform menu, the status
	// install prompt and both remove questions go through it, so a single
	// buffered reader serves every question in the run. A test supplies one whose
	// terminal answer and input it controls, because go test's own stdin is never
	// a character device.
	prompter *confirm.Prompter
	// stderrIsTerminal reports whether there is a screen to draw a progress line
	// on. Deliberately separate from the prompter's terminal answer (stdin),
	// because the two differ in exactly the cases that matter -- `status app >
	// report.txt` still has a terminal to spin on, and `status app 2>steps.log`
	// still has an operator to prompt. A function so a test can answer for it:
	// go test's own stderr is a pipe, so a hard-coded probe would make the
	// spinner unreachable from a test.
	stderrIsTerminal func() bool
	// download is the seam behind runDownload's call into internal/libs, so this
	// package's own tests stay decoupled from its HTTP/Maven behavior: a fake
	// captures the Input it received instead of touching the network. download
	// never shells out, so it carries no runner of its own; this is its only
	// injected boundary.
	download func(libs.Input) (libs.Report, error)
	// statusWorkers is how many instances the status script runs on at once. The
	// script is the run's dominant cost, so running it side by side makes the
	// wall time the slowest instance's rather than the sum of all of them. Four
	// keeps an --all over many pods from opening dozens of exec streams against
	// one API server at once. A test sets it to 1 to pin the order the calls are
	// made in.
	statusWorkers int
	// progressFrameRate and now are the two seams under the progress line: how
	// often the spinner redraws and the clock each step is timed with. Fields for
	// the same reason stderrIsTerminal is: a hard-coded 120ms tick and a real
	// clock would make the rendered output untestable and the elapsed times
	// unpinnable.
	progressFrameRate time.Duration
	now               func() time.Time
	// stdout and stderr are the writers the printing sinks (print.go) write to. Functions, read
	// at call time, so a test that swaps os.Stdout or os.Stderr is still heard.
	stdout func() io.Writer
	stderr func() io.Writer
	// kubeContext is the Kubernetes context the run is pinned to, read once (pinKubernetes) and
	// carried by every kubectl client of the run (kubeClient). Empty is no pin: not
	// kubernetes, or no kubeconfig context.
	kubeContext string
}

// liveApp is the production app: the real runner, the machine's own host facts,
// one prompter for the whole run, the real stderr check and the real downloader.
func liveApp() app {
	return app{
		r:                gdurunner.Exec{},
		host:             liveHost(),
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

// run is the CLI entry point: it dispatches with the production app. Tests that
// need to inspect what would run call dispatch directly with their own.
func run(args []string) int {
	return dispatch(args, liveApp())
}

// bg is the context every runner helper call outside logs --follow runs under.
// Ctrl-C keeps its default effect there: the process ends, and Exec's children
// share the terminal's process group and see the same interrupt.
func bg() context.Context { return context.Background() }

// verbHandlers maps each modeled verb (cliVerbs in commands.go) to its
// implementation, threading a down to whichever action ends up shelling out.
// Keying dispatch off the model instead of a parallel switch is what
// TestDispatchHandlersMatchModel gates: a verb added to one side and not the
// other fails that test rather than drifting silently (see task 2's
// examples-default-dir drift for what this class of bug looks like).
var verbHandlers = map[string]func(args []string, a app) int{
	"generate":      func(args []string, a app) int { return runGenerate(args, a) },
	"deploy":        func(args []string, a app) int { return runAction(runner.ActionDeploy, args, a) },
	"remove":        func(args []string, a app) int { return runAction(runner.ActionRemove, args, a) },
	"start":         func(args []string, a app) int { return runLifecycle(runner.ActionStart, args, a) },
	"stop":          func(args []string, a app) int { return runLifecycle(runner.ActionStop, args, a) },
	"restart":       func(args []string, a app) int { return runLifecycle(runner.ActionRestart, args, a) },
	"status":        func(args []string, a app) int { return runStatus(args, a) },
	"logs":          func(args []string, a app) int { return runLogs(args, a) },
	"cli":           func(args []string, a app) int { return runShell(args, a) },
	"version":       func(args []string, a app) int { return actVersion(args, a) },
	"validate":      func(args []string, a app) int { return runValidate(args, a) },
	"examples":      func(args []string, a app) int { return runExamples(args, a) },
	"download":      func(args []string, a app) int { return runDownload(args, a) },
	"auto-complete": func(args []string, a app) int { return runAutoComplete(args, a) },
	"help":          func(args []string, a app) int { return runHelp(args, a) },
}

// commandAbbrev is cliVerbs (Name and Aliases in commands.go) as the shared
// module's abbreviation set. Built from the model instead of hand-written so it
// can never drift from cliVerbs -- see resolveVerb.
var commandAbbrev = newCommandAbbrev()

func newCommandAbbrev() *abbrev.Set {
	entries := make([]abbrev.Entry, 0, len(cliVerbs))
	for _, v := range cliVerbs {
		entries = append(entries, abbrev.Entry{Canonical: v.Name, Short: v.Aliases})
	}
	return abbrev.New("command", entries)
}

// resolveVerb returns name's canonical verb if name is a modeled alias,
// otherwise name unchanged (already canonical, or unknown -- either way
// dispatch's verbHandlers lookup is what decides that).
func resolveVerb(name string) string {
	if canon, ok := commandAbbrev.Expand(name); ok {
		return canon
	}
	return name
}

// dispatch resolves args[0] against verbHandlers. -h/--help are aliases of the
// modeled "help" verb, handled before the lookup since they are not spellable
// as args[0] in the model itself. An alias from cliVerb.Aliases is resolved to
// its canonical verb the same way, right after that -h/--help normalization;
// the unknown-command message below still echoes args[0] as typed, never the
// resolved name.
func dispatch(args []string, a app) int {
	if len(args) == 0 {
		usage(a.errw())
		return exitcode.Usage
	}
	if args[0] == "-h" || args[0] == "--help" {
		usage(a.outw())
		return exitcode.OK
	}
	verb := resolveVerb(args[0])
	h, ok := verbHandlers[verb]
	if !ok {
		a.progress().Fail("unknown command %q", args[0])
		usage(a.errw())
		return exitcode.Usage
	}
	// `<command> -h` straight after the verb prints that command's own page --
	// for every verb, including the ones that parse no flags of their own
	// (version, help). A -h later among the arguments reaches the same page
	// through the flag parser; see flagExit.
	if len(args) > 1 && (args[1] == "-h" || args[1] == "--help") {
		fmt.Fprint(a.outw(), verbUsage(verb))
		return exitcode.OK
	}
	return h(args[1:], a)
}

// runHelp implements the help verb: the top-level summary, or -- with a
// command name -- that command's own page, exactly what `<command> -h` prints.
// Requested help goes to stdout; only an unknown name is a usage error.
//
// The name is checked against the model (verbUsage answers "" for a verb it
// does not know) rather than against verbHandlers: this function is itself a
// verbHandlers entry, and consulting the map it lives in would be an
// initialization cycle. TestDispatchHandlersMatchModel keeps the two sets
// equal, so the answer is the same either way.
func runHelp(args []string, a app) int {
	if len(args) == 0 {
		usage(a.outw())
		return exitcode.OK
	}
	if len(args) > 1 {
		return a.usageMsg("help", "help takes one command name, got %d words; run 'solmq-conn-util help' for the list", len(args))
	}
	page := verbUsage(resolveVerb(args[0]))
	if page == "" {
		a.progress().Fail("unknown command %q", args[0])
		usage(a.errw())
		return exitcode.Usage
	}
	fmt.Fprint(a.outw(), page)
	return exitcode.OK
}

// verbFlagSet is the flag set every verb parses with. Its Usage is silenced
// deliberately: Go's default dump lists both spellings of every flag
// alphabetically, with no targets and no examples, so a parse error is
// answered by flagExit's one-line hint and -h by the verb's own modeled page
// instead of that dump.
func verbFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.Usage = func() {}
	// The flag package's own message goes nowhere: flagExit prints the parse error as a
	// [fail] row, so it carries a tag and is printed once.
	fs.SetOutput(io.Discard)
	return fs
}

// flagExit routes a flag-parse failure. -h/--help is a request, not a mistake:
// the verb's own page goes to stdout and the exit is 0. Anything else is a
// usage error -- a [fail] row says what was wrong, and one hint naming the help
// page follows it, rather than a page nobody asked for scrolling the error away.
func (a *app) flagExit(verb string, err error) int {
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(a.outw(), verbUsage(verb))
		return exitcode.OK
	}
	a.failUsage(verb, err)
	s := a.progress()
	s.Info("run 'solmq-conn-util help %s' for its arguments and flags", verb)
	return exitcode.Usage
}

// targetNames returns the modeled target/platform names for verb, in the order
// cliVerbs declares them ("" for a leaf verb with none).
func targetNames(verb string) []string {
	for _, v := range cliVerbs {
		if v.Name != verb {
			continue
		}
		names := make([]string, 0, len(v.Targets))
		for _, tg := range v.Targets {
			names = append(names, tg.Name)
		}
		return names
	}
	return nil
}

// targetSetNames returns the modeled Sets names for verb's target, in the
// order cliVerbs declares them ("" for an unknown verb/target, or a target
// with no Sets). Mirrors targetNames one level deeper, for download/jar's
// third command level.
func targetSetNames(verb, target string) []string {
	for _, v := range cliVerbs {
		if v.Name != verb {
			continue
		}
		for _, tg := range v.Targets {
			if tg.Name != target {
				continue
			}
			names := make([]string, 0, len(tg.Sets))
			for _, s := range tg.Sets {
				names = append(names, s.Name)
			}
			return names
		}
	}
	return nil
}

// pipeList joins names as "a|b|c", matching the wording of the existing
// "missing target/platform" messages.
func pipeList(names []string) string { return strings.Join(names, "|") }

// wantList joins names as "a, b, or c" (or "a or b" for two), matching the
// wording of the existing "unknown target/platform" messages.
func wantList(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " or " + names[1]
	default:
		return strings.Join(names[:len(names)-1], ", ") + ", or " + names[len(names)-1]
	}
}

// ---- generate ----------------------------------------------------------------

// genTargets maps generate's one modeled positional target ("config", in
// cliVerbs -- kubernetes/docker/podman are no longer positional, see
// platformGenerators) to its renderer, so runGenerate's accepted set can
// never drift from the model -- see TestDispatchHandlersMatchModel.
var genTargets = map[string]func(a app, envPath, out string, noPrompt bool) int{
	tgtConfig: genConfig,
}

// platformGenerators maps each of platformNames to the renderer generate
// falls back to when no positional target is given: the resolved platform's
// artifacts instead of application.yml. Gated against platformNames by
// TestPlatformMapsCoverThreeNames.
var platformGenerators = map[string]func(a app, envPath, out string, noPrompt bool) int{
	tgtKubernetes: genKubernetes,
	tgtDocker:     genDocker,
	tgtPodman:     genPodman,
}

// runGenerate handles both of generate's forms: the "config" positional
// (application.yml, no platform involved) and the platform form, which
// resolves --platform (or infers/prompts, see resolvePlatform) and renders
// that platform's artifacts. A positional naming an old-grammar platform
// (generate kubernetes, ...) is rejected with a hint at --platform instead of
// being resolved, per platformResolutionDetail in commands.go.
func runGenerate(args []string, a app) int {
	fs := verbFlagSet("generate")
	env := envFlag(fs)
	out := outFlag(fs)
	noPrompt := noPromptFlag(fs)
	platform := platformFlag(fs)
	pos, err := collectFlagsAndDirs(fs, args)
	if err != nil {
		return a.flagExit("generate", err)
	}
	if len(pos) > 0 {
		// Through resolveTarget, so the modeled short spelling (`cfg`) reaches the
		// same branch as the canonical word, the way status resolves its own target.
		switch {
		case resolveTarget("generate", pos[0]) == tgtConfig:
			if len(pos) > 1 {
				return a.usageMsg("generate", "unexpected argument %q after %s", pos[1], pos[0])
			}
			return genConfig(a, *env, *out, *noPrompt)
		case contains(platformNames, pos[0]):
			return a.usagePage("generate", "%q is not an argument; the platform is selected with --platform %s", pos[0], pos[0])
		default:
			return a.usageMsg("generate", "unknown target %q (want %s)", pos[0], wantList(append(targetNames("generate"), platformNames...)))
		}
	}
	if *out != "" {
		a.progress().Step("env file: %s", *env)
	}
	e, lerr := loadEnvFile(*env)
	if lerr != nil {
		return a.failUsage("generate", lerr)
	}
	platformName, perr := a.resolvePlatform(*platform, presentPlatforms(e), true, *out != "")
	if perr != nil {
		return a.failUsage("generate", perr)
	}
	return platformGenerators[platformName](a, *env, *out, *noPrompt)
}

func genConfig(a app, envPath, out string, noPrompt bool) int {
	if out != "" {
		a.progress().Step("env file: %s", envPath)
	}
	req, _, envDir, err := loadEnv(envPath)
	if err != nil {
		return a.failUsage("generate config", err)
	}
	doc, errs, warns := gen.Config(req, resolver(envDir))
	a.printWarnings(warns)
	if len(errs) > 0 {
		return a.failUsage("generate config", issueErr(errs)) // config: stop at the first error
	}
	return a.emit("generate config", out, doc, noPrompt)
}

func genKubernetes(a app, envPath, out string, noPrompt bool) int {
	req, _, envDir, err := loadEnv(envPath)
	if err != nil {
		return a.failUsage("generate kubernetes", err)
	}
	manifest, errs, warns := gen.GenerateKubernetes(req, resolver(envDir), gen.KubeOpts{Version: version})
	a.printWarnings(warns)
	if len(errs) > 0 {
		return a.failUsage("generate kubernetes", issueErr(errs))
	}
	return a.emit("generate kubernetes", out, manifest, noPrompt)
}

func genDocker(a app, envPath, out string, noPrompt bool) int {
	req, _, envDir, err := loadEnv(envPath)
	if err != nil {
		return a.failUsage("generate docker", err)
	}
	plan, errs, warns := gen.GenerateDocker(req, resolver(envDir))
	a.printWarnings(warns)
	if len(errs) > 0 {
		return a.failUsage("generate docker", issueErr(errs))
	}
	return a.emit("generate docker", out, plan.Compose, noPrompt)
}

func genPodman(a app, envPath, out string, noPrompt bool) int {
	req, _, envDir, err := loadEnv(envPath)
	if err != nil {
		return a.failUsage("generate podman", err)
	}
	plan, errs, warns := gen.GeneratePodman(req, resolver(envDir))
	a.printWarnings(warns)
	if len(errs) > 0 {
		return a.failUsage("generate podman", issueErr(errs))
	}
	return a.emit("generate podman", out, plan.Unit.Content, noPrompt)
}

// ---- deploy / remove ---------------------------------------------------------

// actionOpts is one deploy/remove invocation, as an options struct rather than
// a growing positional list: removeNamespace applies to exactly one platform,
// and threading it as a fourth argument through all three would put a
// kubernetes-only concern in the docker and podman signatures.
//
// deleteNamespace is remove's --delete-namespace. With noPrompt it deletes the
// namespace without asking, once the gate's checks pass; without it the questions
// are asked at a terminal either way.
type actionOpts struct {
	action  string
	envPath string
	// noPrompt skips the questions: the teardown confirmation and the one a docker
	// or podman deploy asks before it restarts or recreates a running service. It
	// no longer deletes a namespace: that takes deleteNamespace as well.
	//
	// It cannot authorise more than that. A namespace holding anything this
	// release does not own is never removed, with or without these set -- the
	// occupancy check runs first and an occupant of any kind ends it.
	noPrompt        bool
	deleteNamespace bool
	// host and prompter are the run's, carried here so the three targets keep
	// one signature: only podman reads the host, and only the paths that ask a
	// question read the prompter.
	host     hostFacts
	prompter *confirm.Prompter
	// a is the run's app, for the writers the printing sinks use (print.go). The zero value
	// prints to the process's own stderr and stdout.
	a app
}

// actTargets maps each of platformNames to its deploy implementation, and
// removeTargets to its remove. Both are gated against platformNames by
// TestPlatformMapsCoverThreeNames (deploy/remove no longer model a positional
// Targets list in commands.go -- the platform is resolved by resolvePlatform,
// not looked up from args[0]). deploy reads the whole env file and renders the
// artifacts; remove reads only the names, from the env file runAction has
// already decoded (remove.go).
var actTargets = map[string]func(o actionOpts, r gdurunner.Runner) int{
	tgtKubernetes: actKubernetes,
	tgtDocker:     actDocker,
	tgtPodman:     actPodman,
}

var removeTargets = map[string]func(o actionOpts, e *spec.Env, r gdurunner.Runner) int{
	tgtKubernetes: removeKubernetes,
	tgtDocker:     removeDocker,
	tgtPodman:     removePodman,
}

// runAction resolves --platform (or infers/prompts, see resolvePlatform) for
// deploy/remove and dispatches to actTargets or removeTargets. The env file is
// decoded strictly here; only deploy goes on to the full load (loadEnv). A positional argument is never
// a platform anymore: one naming an old-grammar platform (deploy kubernetes,
// ...) is rejected with a hint at --platform, and anything else is an
// unexpected argument -- both usage errors (exit 2), per
// platformResolutionDetail in commands.go.
func runAction(action string, args []string, a app) int {
	fs := verbFlagSet(action)
	env := envFlag(fs)
	platform := platformFlag(fs)
	noPrompt := noPromptFlag(fs)
	delNS := new(bool)
	if action == runner.ActionRemove {
		delNS = deleteNamespaceFlag(fs)
	}
	pos, err := collectFlagsAndDirs(fs, args)
	if err != nil {
		return a.flagExit(action, err)
	}
	if len(pos) > 0 {
		if contains(platformNames, pos[0]) {
			return a.usagePage(action, "%q is not an argument; the platform is selected with --platform %s", pos[0], pos[0])
		}
		return a.usageMsg(action, "unexpected argument %q (the platform is selected with --platform)", pos[0])
	}
	a.progress().Step("env file: %s", *env)
	e, lerr := loadEnvFile(*env)
	if lerr != nil {
		return a.failUsage(action, lerr)
	}
	platformName, how, perr := a.choosePlatform(*platform, presentPlatforms(e), true)
	if perr != nil {
		return a.failUsage(action, perr)
	}
	if aerr := a.announcePlatform(platformName, how, e); aerr != nil {
		return a.fail(action+" "+platformName, aerr)
	}
	// A flag that would do nothing is refused, --no-prompt apart: only kubernetes has a
	// namespace to delete.
	if *delNS && platformName != validate.PlatformKubernetes {
		return a.failUsage(action+" "+platformName, fmt.Errorf("%s has no effect on a %s remove, which has no namespace to delete; leave it off", deleteNamespaceFlagName, platformName))
	}
	// Which program each client runs, when it is not the standard one: said once, before
	// the first client runs.
	a.noteClients(platformName, e)
	// What remove reads from the file is held before the question, so a file
	// it would refuse is refused without asking (checkRemoveNames).
	if action == runner.ActionRemove {
		if err := checkRemoveNames(platformName, e); err != nil {
			return a.failUsage(action+" "+platformName, err)
		}
	}
	// The one destructive verb asks before it acts, and asks here -- ahead of
	// the per-platform preflight probe -- so a cancelled teardown touches the
	// cluster not at all, not even with a read.
	if action == runner.ActionRemove && !*noPrompt {
		ok, cerr := confirmRemove(a.prompter, platformName, removeTarget(platformName, e))
		if cerr != nil {
			return a.fail(action+" "+platformName, cerr)
		}
		if !ok {
			// Declining is an answer, not a failure -- the same reasoning
			// watchStatus records for a deliberate Ctrl-C.
			return a.declined()
		}
	}
	opts := actionOpts{
		action:          action,
		envPath:         *env,
		noPrompt:        *noPrompt,
		deleteNamespace: *delNS,
		host:            a.host,
		prompter:        a.prompter,
		a:               a,
	}
	if action == runner.ActionRemove {
		return removeTargets[platformName](opts, e, a.r)
	}
	return actTargets[platformName](opts, a.r)
}

// preflight runs the read-only probes before any generate-write or mutating exec: the
// engine's info on docker and podman (cc), and on kubernetes each of probes
// (runner.KubernetesProbes) through kc, the writes the command is about to make, the first
// refusal stopping it. On failure it prints the closing line with the error, which already
// says what to do, and the caller must stop without writing or executing anything further.
// What the clients wrote already showed as it happened. kc is nil off kubernetes and cc is nil
// on it.
func (a *app) preflight(action, platform string, kc *kube.Client, cc *containercli.Client, probes []rbac.Probe) (code int, ok bool) {
	var err error
	if platform == validate.PlatformKubernetes {
		for _, p := range probes {
			if _, perr := rbac.Run(bg(), kc, p); perr != nil {
				err = fmt.Errorf("preflight failed for %s: %w", platform, perr)
				break
			}
		}
	} else {
		_, err = cc.Info(bg())
	}
	if err != nil {
		return a.finish(action+" "+platform, err), false
	}
	return exitcode.OK, true
}

// preflightRead is preflight for the read verbs (status, logs, cli): the engine
// check on docker and podman, nothing on kubernetes, which asks for no permission
// ahead of a read (runner.KubernetesProbes). It reports whether a probe ran, so a
// caller announces its step only when there is a call behind it.
func (a *app) preflightRead(action, platform string, kc *kube.Client, cc *containercli.Client) (code int, ok bool) {
	if platform == validate.PlatformKubernetes {
		return exitcode.OK, true
	}
	return a.preflight(action, platform, kc, cc, nil)
}

func actKubernetes(o actionOpts, r gdurunner.Runner) int {
	action, envPath := o.action, o.envPath
	req, e, envDir, err := loadEnv(envPath)
	if err != nil {
		return o.a.failUsage(action+" "+tgtKubernetes, err)
	}
	if e.Kubernetes == nil {
		return o.a.failUsage(action+" "+tgtKubernetes, fmt.Errorf("env.yaml has no kubernetes: section to %s", action))
	}
	// A deploy renders without the Namespace document (OmitNamespace):
	// ensureNamespace creates it, and only when it is absent.
	var probes []gen.SecretProbe
	var written []nsgate.Object
	res := resolver(envDir)
	manifest, errs, warns := gen.GenerateKubernetes(req, res, gen.KubeOpts{OmitNamespace: true, Written: &written, Probes: &probes, Version: version})
	o.a.printWarnings(warns)
	if len(errs) > 0 {
		return o.a.failUsage(action+" "+tgtKubernetes, issueErr(errs))
	}
	k := e.Kubernetes
	ns := k.Namespace
	out := o.a.capture()
	kc, cerr := o.a.kubeClient(k, out)
	if cerr != nil {
		return o.a.fail(action+" "+tgtKubernetes, cerr)
	}
	// Every probe of the command runs before its first write, the first refusal
	// stopping it: the kinds the manifest writes, and persistentvolumes (cluster
	// scoped) for the libs claim's volume.
	kprobes, kerr := runner.KubernetesProbes(action, ns, written, k.LibsPVCName() != "")
	if kerr != nil {
		return o.a.fail(action+" "+tgtKubernetes, kerr)
	}
	if code, ok := o.a.preflight(action, validate.PlatformKubernetes, kc, nil, kprobes); !ok {
		return code
	}
	if len(probes) > 0 {
		perrs, pwarns := probeOperatorSecrets(kc.With(nil, nil), k, probes)
		for _, w := range pwarns {
			o.a.progress().Warn("%s", w)
		}
		if len(perrs) > 0 {
			return o.a.fail(action+" "+tgtKubernetes, errors.Join(perrs...))
		}
	}
	if code, ok := o.a.ensureNamespace(kc, ns); !ok {
		return code
	}
	_, rerr := kc.Apply(bg(), []byte(manifest))
	o.a.warnIfPVUnchanged(out.String())
	if rerr == nil {
		rerr = o.a.waitForRollout(kc, k)
	}
	return o.a.finish(action+" "+tgtKubernetes, rerr)
}

func actDocker(o actionOpts, r gdurunner.Runner) int {
	action, envPath := o.action, o.envPath
	req, e, envDir, err := loadEnv(envPath)
	if err != nil {
		return o.a.failUsage(action+" "+tgtDocker, err)
	}
	if e.Docker == nil {
		return o.a.failUsage(action+" "+tgtDocker, fmt.Errorf("env.yaml has no docker: section to %s", action))
	}
	res := resolver(envDir)
	plan, errs, warns := gen.GenerateDocker(req, res)
	o.a.printWarnings(warns)
	if len(errs) > 0 {
		return o.a.failUsage(action+" "+tgtDocker, issueErr(errs))
	}
	// Resolve before writing anything: an unset credential should fail with a
	// named variable, not leave a compose file behind for a run that never began.
	kvs, cerr := gen.ResolveCredentials(plan.Secrets, res)
	if cerr != nil {
		return o.a.failUsage(action+" "+tgtDocker, cerr)
	}
	// docker bind-mounts the TLS stores and the libs jars, which the connector
	// reads as its run-as identity with the host's own ids. The paths are the
	// plan's, as the compose file mounts them: expanded and absolute. Checked
	// before the stores are read below, so a missing store is reported here,
	// with its remedy.
	herrs, hwarns := dockerHostChecks(plan)
	if len(herrs) > 0 {
		return o.a.fail(action+" "+tgtDocker, errors.Join(herrs...))
	}
	for _, w := range hwarns {
		o.a.progress().Warn("%s", w)
	}
	// The created stores travel in the same environment, built and encoded by
	// deploy, beside the digest of every selected store.
	storeKVs, swarns, serr := gen.ResolveDockerStores(plan, res, gen.EnvVarMax(runtime.GOOS), runtime.GOOS)
	o.a.printWarnings(swarns)
	if serr != nil {
		return o.a.failUsage(action+" "+tgtDocker, serr)
	}
	out := o.a.capture()
	dc, derr := newDocker(r, e.Docker, out)
	if derr != nil {
		return o.a.fail(action+" "+tgtDocker, derr)
	}
	if code, ok := o.a.preflight(action, validate.PlatformDocker, nil, dc, nil); !ok {
		return code
	}
	if len(plan.Stores) > 0 {
		if err := checkImageCommand(dc, plan.Image); err != nil {
			return o.a.fail(action+" "+tgtDocker, err)
		}
	}
	// The generated files travel the same way, each text under the variable
	// the compose file reads it from, and are held to the digest with the rest.
	env := envPairs(slices.Concat(kvs, storeKVs, gen.DockerFileKVs(plan)))
	// One digest covers the file and every value the compose child receives
	// (credentials, generated files, created stores, the stores digest), computed
	// before the digest variable itself is added. Compose fills the deploy-digest label from
	// it, so a changed file or a rotated credential recreates the container and an
	// unchanged deploy changes nothing; compose decides, and the digest only
	// predicts whether it is about to recreate a running container, so as to ask
	// first.
	digest := containercli.ComposeDigest([]byte(plan.Compose), env)
	if code, ok := confirmDockerRedeploy(dc, o, e.Docker, digest); !ok {
		return code
	}
	env = append(env, dockergen.DeployDigestVar+"="+digest)
	// The compose file goes to compose on stdin and never touches the disk:
	// every deploy renders it afresh, so nothing needs it kept, and
	// `generate --platform docker -o` writes one (0600) for a hand-run compose.
	_, rerr := dc.ComposeUp(bg(), containercli.ComposeOptions{
		File: []byte(plan.Compose), Project: e.Docker.ProjectName, Dir: envDir, Env: env})
	return o.a.finish(action+" "+tgtDocker, rerr)
}

// confirmDockerRedeploy asks before a deploy that compose is about to answer by
// recreating a running container. It is asked nothing of when the container is
// not running, or when its deploy-digest label is the digest this deploy would
// stamp: compose then starts it or leaves it alone, and nothing running changes.
// A label that is missing (a container an earlier build created) or an inspect
// that fails counts as changed, since neither proves the container is current.
//
// A listing that cannot be read is an error, exit 1: without it the deploy cannot
// say whether it would restart a running service. A declined question leaves
// everything as it was and exits 0. ok is false when the deploy must stop, with
// the exit code to return.
func confirmDockerRedeploy(dc *containercli.Client, o actionOpts, d *spec.Docker, digest string) (code int, ok bool) {
	q := dc.With(nil, nil)
	rows, _, err := q.List(bg(), containercli.ListOptions{RunningOnly: true})
	if err != nil {
		return o.a.fail(o.action+" "+tgtDocker, err), false
	}
	if _, running := containercli.FindRow(rows, d.Name); !running {
		return exitcode.OK, true
	}
	have := ""
	if cs, _, ierr := q.Inspect(bg(), d.Name); ierr == nil && len(cs) > 0 {
		have = cs[0].Labels[spec.LabelDeployDigestKey]
	}
	if have == digest {
		return exitcode.OK, true
	}
	approved, cerr := confirmRedeploy(o.prompter, o.noPrompt, fmt.Sprintf(
		"container %s is running and its compose file or credentials changed (or cannot be compared), so compose will recreate it", d.Name))
	if cerr != nil {
		return o.a.fail(o.action+" "+tgtDocker, cerr), false
	}
	if !approved {
		return o.a.declined(), false
	}
	return exitcode.OK, true
}

// checkImageCommand holds a docker deploy that carries created stores to the
// image it runs: the service's entrypoint decodes the stores and then execs
// the command recorded in storescript, so an image the engine reports starting
// any other way fails the deploy before anything is written. An image the
// engine does not have yet, or cannot answer for, is pulled first and then
// inspected, so the check never passes without comparing anything.
func checkImageCommand(dc *containercli.Client, image string) error {
	q := dc.With(nil, nil)
	inspectImage := func() (entrypoint, cmd []string, found bool) {
		img, _, err := q.InspectImage(bg(), image)
		if err != nil {
			return nil, nil, false
		}
		return img.Entrypoint, img.Cmd, true
	}
	entrypoint, cmd, found := inspectImage()
	if !found {
		pulled := &capture{}
		if _, perr := dc.With(pulled, pulled).Pull(bg(), image, "always"); perr != nil {
			return fmt.Errorf("pulling %s to check how it starts before deploying a created store: %w\n%s", image, perr, strings.TrimSpace(pulled.String()))
		}
		if entrypoint, cmd, found = inspectImage(); !found {
			return fmt.Errorf("%s was pulled, but `docker image inspect %s` still does not say how it starts, which a docker service carrying a created store relies on; select existing: stores on docker, or check the engine", image, image)
		}
	}
	if !slices.Equal(entrypoint, storescript.ImageEntrypoint) || !slices.Equal(cmd, storescript.ImageCmd) {
		return fmt.Errorf("the image %s starts with entrypoint %q and command %q, not the %q and %q the docker service hands over to after decoding its created stores; select existing: stores on docker, or report the image's new command", image, entrypoint, cmd, storescript.ImageEntrypoint, storescript.ImageCmd)
	}
	return nil
}

// envPairs renders resolved credentials as KEY=VALUE entries for a child
// process's environment. The result is secret material: it goes straight to the
// runner and is never printed.
func envPairs(kvs []gen.KV) []string {
	out := make([]string, 0, len(kvs))
	for _, kv := range kvs {
		out = append(out, kv.Key+"="+kv.Val)
	}
	return out
}

func actPodman(o actionOpts, r gdurunner.Runner) int {
	action, envPath := o.action, o.envPath
	req, e, envDir, err := loadEnv(envPath)
	if err != nil {
		return o.a.failUsage(action+" "+tgtPodman, err)
	}
	if e.Podman == nil {
		return o.a.failUsage(action+" "+tgtPodman, fmt.Errorf("env.yaml has no podman: section to %s", action))
	}
	// The refusals from the rootless rule and the quadlet directory exit 2, a
	// session that cannot be repaired exits 1: see runner.ResolveQuadletScope.
	h := o.host
	sc, serr := runner.ResolveQuadletScope(h.scope, e.Podman.Rootful)
	if serr != nil {
		return o.a.fail(action+" "+tgtPodman, serr)
	}
	res := resolver(envDir)
	plan, errs, warns := gen.GeneratePodman(req, res)
	o.a.printWarnings(warns)
	if len(errs) > 0 {
		return o.a.failUsage(action+" "+tgtPodman, issueErr(errs))
	}
	out := o.a.capture()
	ec, eerr := newPodmanEngine(r, e.Podman, sc, out)
	if eerr != nil {
		return o.a.fail(action+" "+tgtPodman, eerr)
	}
	pc, perr := newPodman(r, e.Podman, sc, out)
	if perr != nil {
		return o.a.fail(action+" "+tgtPodman, perr)
	}
	sd, derr := newSystemd(r, sc, out)
	if derr != nil {
		return o.a.fail(action+" "+tgtPodman, derr)
	}
	if code, ok := o.a.preflight(action, validate.PlatformPodman, nil, ec, nil); !ok {
		return code
	}
	// Everything but libs.dir reaches the container from podman's secret store,
	// readable by any uid; the libs jars are a bind mount, read with the host's
	// ids when deployed as root and through the subordinate ranges rootless --
	// which also have to exist for the run-as ids to be mapped at all. A rootless
	// unit also needs the user's manager to outlive its login. The sub-id check is
	// settled here, before anything is written; linger is enabled by podmanDeploy
	// after the deploy question, since enabling it changes the host.
	if sc.UserMode && h.scope.Linux {
		if err := checkSubIDs(pc.With(nil, nil), e.Podman, plan.RunAs, h); err != nil {
			return o.a.fail(action+" "+tgtPodman, err)
		}
	}
	for _, w := range podmanHostChecks(plan, sc) {
		o.a.progress().Warn("%s", w)
	}
	// Before anything is created: a limit this host cannot honour would
	// otherwise fail only when the unit starts, after its secrets are already
	// in podman's store. A podman below the extraHosts floor is a warning here,
	// and the deploy goes on.
	lerrs, lwarns := podmanLiveChecks(pc.With(nil, nil), e.Podman, e.ExtraHosts, sc, false)
	for _, w := range lwarns {
		o.a.progress().Warn("%s", w)
	}
	if len(lerrs) > 0 {
		return o.a.fail(action+" "+tgtPodman, errors.Join(lerrs...))
	}
	return podmanDeploy(sc, plan, e.Podman, res, o, podmanClients{engine: ec, podman: pc, systemd: sd, out: out, linger: sc.UserMode && h.scope.Linux, host: h, scope: sc})
}

// podmanClients are the clients a podman deploy runs through, built over one capture
// (out) that shows what they write as it happens.
type podmanClients struct {
	engine  *containercli.Client
	podman  *podman.Client
	systemd *systemd.Client
	out     *capture
	// linger says the rootless user's manager must outlive its login (a rootless
	// unit on Linux); host and scope are what ensureLinger asks about.
	linger bool
	host   hostFacts
	scope  runner.QuadletScope
}

// podmanSecret is one secret the unit mounts: its name in podman's store and the
// value to store under it. The value is never printed.
type podmanSecret struct{ name, value string }

func podmanDeploy(sc runner.QuadletScope, plan gen.PodmanPlan, p *spec.Podman, res gen.Resolver, o actionOpts, c podmanClients) int {
	// Everything the unit mounts is resolved first -- the credentials, then the
	// documents and stores -- so a missing variable or an unreadable or
	// oversized store stops the deploy before anything is created: the unit
	// references secrets that must already exist.
	kvs, cerr := gen.ResolveCredentials(plan.Secrets, res)
	if cerr != nil {
		return o.a.failUsage(o.action+" "+tgtPodman, cerr)
	}
	files, fwarns, ferr := gen.ResolvePodmanFiles(plan.Files, res)
	o.a.printWarnings(fwarns)
	if ferr != nil {
		return o.a.failUsage(o.action+" "+tgtPodman, ferr)
	}
	// Read before the new unit replaces it: what the last deploy mounted (nil when
	// there is no unit yet), so the secrets this unit drops can be removed.
	previousUnit, _ := os.ReadFile(filepath.Join(sc.Dir, plan.Unit.Filename))
	// application.yml carries a live credential (the reserved status account's
	// password, read back out of this same file by the status script at run
	// time -- see statusscript.Render) and the stores are key material, so the
	// documents and stores travel like the credentials, on stdin into podman's
	// secret store, and deploy writes none of them to a file of its own. Only
	// the unit is written, to the quadlet directory, the one place systemd
	// scans; where podman keeps the secrets is its secret driver's business.
	var secrets []podmanSecret
	for _, kv := range kvs {
		secrets = append(secrets, podmanSecret{name: gen.PodmanSecretStoreName(p.Name, kv.Key), value: kv.Val})
	}
	mounted := make(map[string]bool, len(files))
	for _, kv := range files {
		mounted[kv.Key] = true
		secrets = append(secrets, podmanSecret{name: kv.Key, value: kv.Val})
	}
	// Nothing is written before the answer, so first compare: the unit with the
	// file on disk (a missing or unreadable one is a change), and each secret's
	// stored value, read back from podman, with the one about to be written (a
	// missing secret and a probe that fails are changes; reading a value back needs
	// podman 4.7, so below that, or with a version that cannot be read, every secret
	// counts as changed, which the client answers by itself). Then, for a service that
	// is running, the container it runs against the unit about to be written
	// (podmanRunningChanged): a deploy that failed half-way is redeployed next time.
	quiet := c.podman.With(nil, nil)
	unitPath := filepath.Join(sc.Dir, plan.Unit.Filename)
	installed, rerr := os.ReadFile(unitPath)
	unitChanged := rerr != nil || string(installed) != plan.Unit.Content
	var changed []podmanSecret
	for _, s := range secrets {
		if same, _, merr := quiet.SecretMatches(bg(), s.name, []byte(s.value)); merr != nil || !same {
			changed = append(changed, s)
		}
	}
	// Every secret the previous unit mounted that this one does not is removed after
	// the creates (RemoveStaleSecrets), and so is a file secret of this instance that
	// this spec no longer mounts -- syslog dropped, say -- even if no unit named it,
	// so the store holds what the unit uses.
	stale := quadlet.StaleSecrets(previousUnit, []byte(plan.Unit.Content))
	var unmounted []string
	for _, n := range gen.PodmanFileSecretNames(p.Name) {
		if !mounted[n] && !slices.Contains(stale, n) {
			unmounted = append(unmounted, n)
		}
	}
	runningDiffers := false
	changedFor := func(running map[string]bool) bool {
		if unitChanged || len(changed) > 0 {
			return true
		}
		if running[plan.Service] {
			runningDiffers = podmanRunningChanged(c.engine, quiet, p.Name, plan.Unit.Digest)
		}
		return runningDiffers
	}
	// The identity the secrets carry as labels, the same the unit's own labels hold.
	id := spec.Owner(p.Name, "")
	// The unit is written and loaded first; then podman.cli is held to the program the
	// unit runs (verify), and only then are the secrets stored (store).
	write := func() error {
		if unitChanged {
			if err := atomicfile.Install(unitPath, []byte(plan.Unit.Content), quadlet.FileMode); err != nil {
				return fmt.Errorf("writing the quadlet unit %s: %w", unitPath, err)
			}
		}
		return nil
	}
	verify := func() error {
		prog, _, err := c.systemd.With(nil, nil).UnitProgram(bg(), plan.Service, systemd.ShowOptions{})
		if err != nil {
			return fmt.Errorf("cannot read the program %s runs, so podman.cli cannot be compared with it: %w", plan.Service, err)
		}
		return podman.CheckSameProgram(p.CLI, prog, o.host.resolveProgram)
	}
	store := func() error {
		// CreateSecret replaces a secret in one step on podman 4.7 or later and keeps to
		// remove-then-create below it, or when the version cannot be read.
		for _, s := range changed {
			if _, err := c.podman.CreateSecret(bg(), s.name, []byte(s.value), id); err != nil {
				return err
			}
		}
		if _, _, err := c.podman.RemoveStaleSecrets(bg(), previousUnit, []byte(plan.Unit.Content)); err != nil {
			return err
		}
		_, err := c.podman.RemoveSecrets(bg(), unmounted...)
		return err
	}
	approve := func() (bool, error) {
		return confirmRedeploy(o.prompter, o.noPrompt, fmt.Sprintf("%s is running and %s changed, so it will be restarted",
			plan.Service, podmanChangeSummary(unitChanged, changed, runningDiffers)))
	}
	// Linger is enabled after the question and before the first file, secret or unit is
	// written, so a declined deploy changes nothing; a refusal still stops the deploy.
	ready := func() error {
		if !c.linger {
			return nil
		}
		return o.a.ensureLinger(c.systemd.With(nil, nil), c.scope, c.host)
	}
	cancelled, err := runner.PodmanDeployAfter(bg(), c.systemd, o.a.progress(), []string{plan.Service}, changedFor, approve, ready, write, verify, store)
	if cancelled {
		return o.a.declined()
	}
	return o.a.finish(runner.ActionDeploy+" "+tgtPodman, err)
}

// podmanRunningChanged reports whether the running container name differs from the unit
// about to be deployed: its digest label against digest, and each secret it was created
// with against the store's current ID (podman.Changed). Any read that fails counts as
// changed, since neither proves the container is current.
func podmanRunningChanged(ec *containercli.Client, pc *podman.Client, name, digest string) bool {
	cs, _, err := ec.With(nil, nil).Inspect(bg(), name)
	if err != nil || len(cs) == 0 {
		return true
	}
	ru := podman.RunningUnit{Labels: cs[0].Labels, SecretIDs: make(map[string]string, len(cs[0].SecretRefs))}
	names := make([]string, 0, len(cs[0].SecretRefs))
	for _, s := range cs[0].SecretRefs {
		ru.SecretIDs[s.Name] = s.ID
		names = append(names, s.Name)
	}
	store, _, serr := pc.SecretIDs(bg(), names...)
	if serr != nil {
		store = nil
	}
	changed, _ := podman.Changed(ru, spec.LabelDeployDigestKey, digest, store)
	return changed
}

// podmanChangeSummary names what differs, for the redeploy question: the unit, and
// the secrets by name -- never a value or a digest -- and, when only the running
// container differs, that.
func podmanChangeSummary(unit bool, secrets []podmanSecret, running bool) string {
	var parts []string
	if unit {
		parts = append(parts, "its unit")
	}
	if len(secrets) > 0 {
		names := make([]string, len(secrets))
		for i, s := range secrets {
			names[i] = s.name
		}
		parts = append(parts, "the secrets "+strings.Join(names, ", "))
	}
	if running && len(parts) == 0 {
		parts = append(parts, "its running container")
	}
	return strings.Join(parts, " and ")
}

// ---- platform resolution (shared by generate/deploy/remove/status) ----------

// contains reports whether s appears in names.
func contains(names []string, s string) bool {
	for _, n := range names {
		if n == s {
			return true
		}
	}
	return false
}

// presentPlatforms returns which of platformNames have a section in e, in
// platformNames order. A nil e (status with no env.yaml at all -- see
// loadStatusEnv) reports none present.
func presentPlatforms(e *spec.Env) []string {
	if e == nil {
		return nil
	}
	var out []string
	if e.Kubernetes != nil {
		out = append(out, tgtKubernetes)
	}
	if e.Docker != nil {
		out = append(out, tgtDocker)
	}
	if e.Podman != nil {
		out = append(out, tgtPodman)
	}
	return out
}

// resolvePlatform implements the order platformResolutionDetail (commands.go)
// documents for generate/deploy/remove/status: flagVal if set; otherwise the
// single entry in present, echoed to stderr so the operator sees what ran;
// otherwise an interactive numbered menu over present; zero entries in
// present is a loud error naming all three section keys.
//
// requireSection gates whether a given flagVal must name an entry actually in
// present: true for every caller except status with explicit --pod/--container
// targets, which names its own targets and so needs no section to run
// against them (see actStatus).
func (a *app) resolvePlatform(flagVal string, present []string, requireSection, announce bool) (string, error) {
	name, how, err := a.choosePlatform(flagVal, present, requireSection)
	if err == nil && announce {
		a.progress().Step("platform: %s%s", name, parenthesis(how))
	}
	return name, err
}

// parenthesis is " (" and s and ")", or nothing for an empty s.
func parenthesis(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

// choosePlatform is resolvePlatform without the platform line: it returns the platform and,
// when the choice was not the operator's own word, why it was made ("the only section present
// in env.yaml"), for the caller that prints the line.
func (a *app) choosePlatform(flagVal string, present []string, requireSection bool) (name, how string, err error) {
	if flagVal != "" {
		// Resolved first so the section check, the messages below, and every
		// caller see a canonical name -- an operator who typed an alias is told
		// which section: key to add, not which alias they used.
		flagVal = resolvePlatformAlias(flagVal)
		if !contains(platformNames, flagVal) {
			return "", "", fmt.Errorf("--platform %q must be %s", flagVal, wantList(platformSpellings()))
		}
		if requireSection && !contains(present, flagVal) {
			if len(present) == 0 {
				return "", "", fmt.Errorf("--platform %s: env.yaml has no kubernetes:, docker:, or podman: section", flagVal)
			}
			return "", "", fmt.Errorf("--platform %s: env.yaml has no %s: section (present: %s)", flagVal, flagVal, strings.Join(present, ", "))
		}
		return flagVal, "", nil
	}
	switch len(present) {
	case 0:
		return "", "", fmt.Errorf("env.yaml has no kubernetes:, docker:, or podman: section; pass --platform to select one")
	case 1:
		return present[0], "the only section present in env.yaml", nil
	default:
		chosen, err := a.promptPlatformMenu(present)
		return chosen, "", err
	}
}

// announcePlatform is the platform line of a verb that acts on the platform, and on kubernetes
// the one place the run's context is read: pinKubernetes asks kubectl once, and the line says
// which context every call of the run carries, or that there is none. A failed read is the
// error to end the run with, the line not printed.
func (a *app) announcePlatform(name, how string, e *spec.Env) error {
	notes := []string{}
	if how != "" {
		notes = append(notes, how)
	}
	if name == validate.PlatformKubernetes {
		ctx, err := a.pinKubernetes(e.Kubernetes)
		if err != nil {
			return err
		}
		if ctx == "" {
			notes = append(notes, noContextNote)
		} else {
			notes = append(notes, "context "+ctx)
		}
	}
	a.progress().Step("platform: %s%s", name, parenthesis(strings.Join(notes, "; ")))
	return nil
}

// promptPlatformMenu lists present as a numbered menu and reads the operator's
// choice through the prompter's Choose. A non-TTY refusal, an unanswered prompt or a reply
// that is no choice is wrapped with a --platform hint so the operator has an immediate next
// step instead of a bare "not a terminal" error.
func (a *app) promptPlatformMenu(present []string) (string, error) {
	i, answered, err := a.prompter.Choose("multiple platforms are configured in env.yaml; choose one:", present)
	if err == nil && !answered {
		err = confirm.Unanswered()
	}
	if err != nil {
		return "", fmt.Errorf("choosing a platform interactively: %w; pass --platform instead", err)
	}
	return present[i], nil
}

// platformFlag registers the shared --platform selector (generate/deploy/
// remove/status; no short alias) and returns its raw value for
// resolvePlatform to interpret.
func platformFlag(fs *flag.FlagSet) *string {
	const u = "the platform: kubernetes, docker, or podman (default: resolved from env.yaml, or an interactive menu)"
	return fs.String("platform", "", u)
}

// loadEnvFile reads env.yaml and decodes it strictly, with no workflow scan and
// neither the shared module's check nor the tool's own rules: platform
// resolution, remove, start, stop and restart need the parsed sections' names
// and client keys, never the workflow set loadEnv additionally reads for
// generate and deploy, so a file holding only those keys is enough.
func loadEnvFile(envPath string) (*spec.Env, error) {
	data, err := os.ReadFile(envPath)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", envPath, err)
	}
	return spec.LoadEnv(data, os.UserHomeDir)
}

// ---- version ---------------------------------------------------------------

// actVersion prints notice.VersionBlock: solmq-conn-util's own version (see the package-level
// version var), the Go toolchain and OS/arch it was built with on the first line, a blank line
// and the support statement. It takes no flags and no words.
func actVersion(args []string, a app) int {
	if len(args) > 0 {
		return a.usageMsg("version", "unexpected argument %q (it takes none)", args[0])
	}
	s := a.results()
	for _, ln := range notice.VersionBlock("solmq-conn-util", version) {
		s.Line("%s", ln)
	}
	return exitcode.OK
}

// ---- validate / examples -----------------------------------------------------

func runValidate(args []string, a app) int {
	fs := verbFlagSet("validate")
	env := envFlag(fs)
	pos, err := collectFlagsAndDirs(fs, args)
	if err != nil {
		return a.flagExit("validate", err)
	}
	if len(pos) > 0 {
		return a.usageMsg("validate", "unexpected argument %q (the env file is chosen with -e)", pos[0])
	}
	req, e, envDir, lerr := loadEnv(*env)
	if lerr != nil {
		return a.failUsage("validate", lerr)
	}
	res := resolver(envDir)
	verrs, warns := gen.Validate(req, res)
	hosts := hostChecks(req, e, res, a.r, a.host)

	// One row per check, keyed by what was checked: the env file, the workflows, and the host
	// of each container section the file has. A check that found something prints a row for
	// each problem in place of its [ ok ] row.
	var rows []validateRow
	envName := req.Env.Name
	issueRows := func(key string, errs, warns []gen.Issue) []validateRow {
		var out []validateRow
		for _, i := range errs {
			out = append(out, validateRow{output.LevelFail, key, i.Msg})
		}
		for _, i := range warns {
			out = append(out, validateRow{output.LevelWarn, key, i.Msg})
		}
		return out
	}
	pick := func(list []gen.Issue, env bool) (in []gen.Issue) {
		for _, i := range list {
			if (i.File == envName || i.File == "") == env {
				in = append(in, i)
			}
		}
		return in
	}
	envRows := issueRows(envName, pick(verrs, true), pick(warns, true))
	if len(envRows) == 0 {
		envRows = []validateRow{{output.LevelOK, envName, "valid"}}
	}
	rows = append(rows, envRows...)
	// Everything that is not the env file's own is a workflow file's, keyed by its name.
	var wfRows []validateRow
	for _, i := range pick(verrs, false) {
		wfRows = append(wfRows, validateRow{output.LevelFail, i.File, i.Msg})
	}
	for _, i := range pick(warns, false) {
		wfRows = append(wfRows, validateRow{output.LevelWarn, i.File, i.Msg})
	}
	if len(wfRows) == 0 {
		wfRows = []validateRow{{output.LevelOK, "workflows", workflowsValid(len(req.Workflows))}}
	}
	rows = append(rows, wfRows...)
	usageProblem := len(verrs) > 0
	for _, h := range hosts {
		if h.skipped {
			rows = append(rows, validateRow{output.LevelSkip, h.key, "not checked until the file above is valid"})
			continue
		}
		hr := append(issueRows(h.key, h.envErrs, h.warns), issueRows(h.key, h.errs, nil)...)
		if len(hr) == 0 {
			hr = []validateRow{{output.LevelOK, h.key, "ready"}}
		}
		rows = append(rows, hr...)
		usageProblem = usageProblem || len(h.envErrs) > 0
	}

	var t output.Tally
	s := a.results().Counting(&t)
	width := 0
	for _, r := range rows {
		width = max(width, utf8.RuneCountInString(r.key))
	}
	for _, r := range rows {
		s.KVRowAt(r.level, width, r.key, r.text)
	}
	serr := s.Summary("validate", &t)
	// A problem in what env.yaml and the workflows say is a usage error; a host that is not
	// ready for a deploy that would otherwise generate is a failure, the same as the deploy's
	// own host check.
	if serr != nil && usageProblem {
		return exitcode.Usage
	}
	return exitcode.Code(serr)
}

// validateRow is one row of validate's report: its tag, what was checked and what was found.
type validateRow struct {
	level     output.Level
	key, text string
}

func workflowsValid(n int) string {
	if n == 1 {
		return "1 file, valid"
	}
	return fmt.Sprintf("%d files, each valid", n)
}

// hostReport is what validate found out about the host of one container section: the problems
// that are a usage error (envErrs: what env.yaml or the user running validate got wrong), the
// ones that are a host not ready (errs) and the warnings. skipped is true when the check
// cannot run until the spec generates.
type hostReport struct {
	key           string
	skipped       bool
	envErrs, errs []gen.Issue
	warns         []gen.Issue
}

// hostChecks runs, for validate, the checks a docker or podman deploy makes on
// this host before it starts anything, for each of those sections env.yaml
// has: dockerHostChecks and podmanHostChecks, and for a rootless podman unit on
// Linux the linger and subordinate-id probes, run through clients built over r. Each needs its
// platform's plan, so it runs only once the spec generates for that platform;
// until then gen.Validate's own errors are the ones to fix, and the section's report is
// skipped.
//
// envErrs are what env.yaml or the user running validate got wrong (the
// rootless rule, the quadlet directory), which is a usage error like any other
// validate error; errs are a host that is not ready, a failure.
func hostChecks(req gen.Request, e *spec.Env, res gen.Resolver, r gdurunner.Runner, h hostFacts) []hostReport {
	var out []hostReport
	if e.Docker != nil {
		rep := hostReport{key: "docker host"}
		issue := func(msg string) gen.Issue { return gen.Issue{Msg: msg} }
		if plan, perrs, _ := gen.GenerateDocker(req, res); len(perrs) == 0 {
			herrs, hwarns := dockerHostChecks(plan)
			for _, err := range herrs {
				rep.errs = append(rep.errs, issue(err.Error()))
			}
			for _, w := range hwarns {
				rep.warns = append(rep.warns, issue(w))
			}
		} else {
			rep.skipped = true
		}
		out = append(out, rep)
	}
	if e.Podman != nil {
		rep := hostReport{key: "podman host"}
		issue := func(msg string) gen.Issue { return gen.Issue{Msg: msg} }
		sc, serr := runner.ResolveQuadletScope(h.scope, e.Podman.Rootful)
		plan, perrs, _ := gen.GeneratePodman(req, res)
		switch {
		case serr != nil && exitcode.IsUsage(serr):
			rep.envErrs = append(rep.envErrs, issue(serr.Error()))
		case serr != nil:
			rep.errs = append(rep.errs, issue(serr.Error()))
		case len(perrs) == 0:
			for _, w := range podmanHostChecks(plan, sc) {
				rep.warns = append(rep.warns, issue(w))
			}
			pc, perr := newPodman(r, e.Podman, sc, nil)
			if perr != nil {
				rep.envErrs = append(rep.envErrs, issue(perr.Error()))
				break
			}
			// podman is asked by the sub-id check and by the live checks, so the engine
			// is checked once before the first of them, and only when one is to be asked.
			// A podman that does not answer is one warning -- validate may run on a
			// machine that is not the deploy host -- and every question to it is skipped.
			subIDs := sc.UserMode && h.scope.Linux && subIDsAsksPodman(plan.RunAs)
			if subIDs || liveChecksAskPodman(e.Podman, e.ExtraHosts) {
				ec, eerr := newPodmanEngine(r, e.Podman, sc, nil)
				if eerr != nil {
					rep.envErrs = append(rep.envErrs, issue(eerr.Error()))
					break
				}
				if _, ierr := ec.Info(bg()); ierr != nil {
					rep.warns = append(rep.warns, issue(fmt.Sprintf("podman was not checked on this host: %v", ierr)))
					pc = nil
				}
			}
			if sc.UserMode && h.scope.Linux {
				sd, derr := newSystemd(r, sc, nil)
				if derr != nil {
					rep.errs = append(rep.errs, issue(derr.Error()))
				} else {
					for _, err := range rootlessHostErrors(sd, pc, e.Podman, plan.RunAs, sc, h) {
						rep.errs = append(rep.errs, issue(err.Error()))
					}
				}
			}
			if pc != nil {
				lerrs, lwarns := podmanLiveChecks(pc, e.Podman, e.ExtraHosts, sc, true)
				for _, err := range lerrs {
					rep.errs = append(rep.errs, issue(err.Error()))
				}
				for _, w := range lwarns {
					rep.warns = append(rep.warns, issue(w))
				}
			}
		default:
			rep.skipped = true
		}
		out = append(out, rep)
	}
	return out
}

// runExamples writes the embedded starter env.yaml + workflows to dir (default
// the current directory).
func runExamples(args []string, a app) int {
	fs := verbFlagSet("examples")
	force := fs.Bool("f", false, "overwrite existing files")
	fs.BoolVar(force, "force", false, "overwrite existing files")
	pos, err := collectFlagsAndDirs(fs, args)
	if err != nil {
		return a.flagExit("examples", err)
	}
	dir := "."
	if len(pos) > 1 {
		return a.usageMsg("examples", "unexpected argument %q (it takes one directory)", pos[1])
	}
	if len(pos) > 0 {
		dir = pos[0]
	}
	written, skipped, werr := examples.Write(dir, *force)
	if werr != nil {
		return a.fail("examples", werr)
	}
	s := a.progress()
	for _, p := range written {
		s.OK("wrote %s", p)
	}
	for _, p := range skipped {
		s.Skip("exists (use -f to overwrite): %s", p)
	}
	s.Info("%d written, %d skipped in %q", len(written), len(skipped), dir)
	s.Line("next: solmq-conn-util generate config -e %s", filepath.Join(dir, defaultEnvFile))
	return a.finish("examples", nil)
}

// ---- download --------------------------------------------------------------

// downloadSets maps each modeled download-jar set name (cliVerbs's "jar"
// target Sets in commands.go) to the libs.Input.Set value it selects, so
// runDownload's accepted set names can never drift from the model -- see
// TestDispatchHandlersMatchModel and TestDownloadSetMapMatchesModel, which
// also gate this map against internal/libs.SetNames() directly.
var downloadSets = map[string]string{
	libs.SetMQ:     libs.SetMQ,
	libs.SetSyslog: libs.SetSyslog,
}

// runDownload parses download's flags and validates all three positional
// words (target, set, optional dir) against the model before calling
// internal/libs -- mirrors runAutoComplete's missing/unknown-word handling
// (including its usage()-only-on-missing asymmetry) so the words accepted by
// help, completion, and dispatch can never drift from what actually runs.
// downloadDeployedImage reads the connector image reference out of env.yaml:
// its release picks the built-in jar list download omits against and, for
// syslog with no --version, the encoder line, and a reference no built-in list
// describes is reported rather than silently judged. It is the only thing
// download reads config for -- never credentials, a platform, or workflows --
// and the value only ever reaches libs.Input.DeployedImage.
//
// The read is advisory because download is the command you run BEFORE you have
// a deployment: it must work in an empty directory with no config at all. So
// the failure modes follow the precedent --omit-lib-file already sets, where a
// file the operator NAMED failing to load is systemic but an absent default is
// not:
//
//   - -e given explicitly and unreadable or malformed -> error, nothing runs.
//   - -e defaulted and env.yaml absent -> "", no error, no warning.
//   - -e defaulted and env.yaml malformed -> "", and a note on stderr, because
//     silently ignoring a config that IS there would hide the very mismatch
//     this exists to surface.
//   - parsed but no image: block -> "", nothing to compare.
//
// fs.Visit is what separates the first two: comparing *envPath against the
// default would read a deliberately typed "-e env.yaml" as if it were implicit.
func (a *app) downloadDeployedImage(fs *flag.FlagSet, envPath string) (string, error) {
	explicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "e" || f.Name == "env" {
			explicit = true
		}
	})

	e, err := loadEnvFile(envPath)
	if err != nil {
		if explicit {
			return "", fmt.Errorf("reading the image reference from %s: %w", envPath, err)
		}
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		a.progress().Info("%s could not be read (%v), so the omit list cannot be checked against the image you deploy", envPath, err)
		return "", nil
	}
	return e.Image.Ref(), nil
}

func runDownload(args []string, a app) int {
	fs := verbFlagSet("download")
	var urls []string
	urlVal := repeatableName{&urls}
	fs.Var(urlVal, "url", "exact URL to download instead of Maven resolution (repeatable)")
	version := fs.String("version", "", "pin the seed release instead of resolving latest stable (default: latest stable; for syslog, the newest that fits the connector's Jackson)")
	omitLibFile := fs.String("omit-lib-file", "", "a jar list that replaces the built-in list the omission rule compares against (default: the built-in list for the release env.yaml deploys; an empty file omits nothing)")
	includeProvided := fs.Bool("include-provided", false, "download the whole closure even where the connector image already provides a jar")
	envPath := envFlag(fs)
	force := fs.Bool("f", false, "overwrite existing files")
	fs.BoolVar(force, "force", false, "overwrite existing files")
	pos, err := collectFlagsAndDirs(fs, args)
	if err != nil {
		return a.flagExit("download", err)
	}

	if len(pos) == 0 {
		return a.usagePage("download", "missing target (%s)", pipeList(targetNames("download")))
	}
	target := pos[0]
	if !contains(targetNames("download"), target) {
		return a.usageMsg("download", "unknown target %q (want %s)", target, wantList(targetNames("download")))
	}

	setWords := targetSetNames("download", target)
	if len(pos) < 2 {
		return a.usagePage("download", "missing set (%s)", pipeList(setWords))
	}
	setArg := pos[1]
	set, ok := downloadSets[setArg]
	if !ok {
		return a.usageMsg("download", "unknown set %q (want %s)", setArg, wantList(setWords))
	}

	dir := "./libs"
	if len(pos) > 2 {
		dir = pos[2]
	}
	if len(pos) > 3 {
		return a.usageMsg("download", "unexpected argument %q", pos[3])
	}

	deployedImage, ierr := a.downloadDeployedImage(fs, *envPath)
	if ierr != nil {
		return a.failUsage("download", ierr)
	}

	rep, derr := a.download(libs.Input{
		Dir:             dir,
		Set:             set,
		Version:         *version,
		URLs:            urls,
		Force:           *force,
		OmitLibFile:     *omitLibFile,
		IncludeProvided: *includeProvided,
		DeployedImage:   deployedImage,
	})
	if derr != nil {
		return a.fail("download", derr)
	}
	return a.reportDownload(rep, dir)
}

// reportDownload prints libs.Download's Report mirroring runExamples' shape:
// "wrote:"/"exists (use -f to overwrite):"/"failed:" lines, then three
// clearly distinct blocks that must never blur together -- "omitted:" for an
// artifact the connector image already provides (Report.Omitted; not a
// problem, so it never affects the exit code), "guessed version:" for one
// whose POM chain never resolved a version and fell back to latest stable
// (Report.Fallback), and "unverified:" for one written without a digest
// match, e.g. an explicit --url whose ".sha1" sidecar 404s (Report.Unverified;
// also not a failure, but worth an operator's attention) -- then why the seed
// resolved to the release it did when the connector line picked it
// (Report.SeedChoice, as "seed:"), which omit list was in effect
// (Report.OmitListProvenance, annotated "(built in; describes <range>)" from
// Report.OmitListRange for a built-in list) and any per-line omit list
// warnings (Report.OmitListWarnings), then a counts footer, then a "next:"
// hint pointing at
// the docker/podman libs.dir and kubernetes libs: config keys. When every
// resolved artifact was omitted, the hint instead names --include-provided,
// since there is no dir to point deployment config at and -f cannot revive a
// jar the omission step already dropped.
//
// Exit code convention: this returns 1 whenever Report.Failed is non-empty,
// whether one artifact failed among many or every one of them did -- the
// exit code only ever signals "at least one failure"; a caller that needs to
// tell a partial failure from a total one reads the written/skipped/omitted/
// failed counts in the footer, not the exit code. A run where every artifact
// was omitted (the image already has all of it) has an empty Failed and so
// exits 0: that is success, not failure.
func (a *app) reportDownload(rep libs.Report, dir string) int {
	var t output.Tally
	s := a.progress().Counting(&t)
	for _, p := range rep.Written {
		s.OK("wrote %s", p)
	}
	for _, p := range rep.Skipped {
		s.Skip("exists (use -f to overwrite): %s", p)
	}
	for _, f := range rep.Failed {
		s.Fail("%s: %v", f.Name, f.Err)
	}
	for _, note := range rep.Omitted {
		s.Info("omitted: %s", note)
	}
	for _, note := range rep.Fallback {
		s.Warn("guessed version: %s", note)
	}
	for _, note := range rep.Unverified {
		s.Warn("unverified: %s", note)
	}
	if rep.SeedChoice != "" {
		s.Info("seed: %s", rep.SeedChoice)
	}
	if rep.OmitListProvenance != "" {
		line := "omit list: " + rep.OmitListProvenance
		if rep.OmitListRange != "" {
			line += " (built in; describes " + rep.OmitListRange + ")"
		}
		s.Info("%s", line)
	}
	for _, w := range rep.OmitListWarnings {
		s.Warn("omit list: %s", w)
	}
	if rep.OmitListImageMismatch != "" {
		s.Warn("omit list: %s", rep.OmitListImageMismatch)
	}
	s.Info("%d written, %d skipped, %d omitted, %d unverified, %d failed in %q",
		len(rep.Written), len(rep.Skipped), len(rep.Omitted), len(rep.Unverified), len(rep.Failed), dir)

	everythingOmitted := len(rep.Omitted) > 0 && len(rep.Written) == 0 && len(rep.Skipped) == 0 && len(rep.Failed) == 0
	if everythingOmitted {
		s.Line("next: every resolved jar is already on the connector image, so nothing was downloaded; --include-provided downloads the full closure anyway (-f only overwrites a file already on disk, it never revives an omitted jar)")
	} else {
		next := fmt.Sprintf("next: point the docker/podman libs.dir or kubernetes libs: config key at %q", dir)
		if len(rep.Omitted) > 0 {
			next += "; the omitted jars are already on the connector image and need no copy"
		}
		s.Line("%s", next)
	}
	return exitcode.Code(s.Summary("download", &t))
}

// ---- auto-complete -------------------------------------------------------

// completionShellRenderers maps each modeled "auto-complete" shell (cliVerbs in
// commands.go) to its renderer, so runAutoComplete's accepted set can never
// drift from the model -- see TestDispatchHandlersMatchModel.
var completionShellRenderers = map[string]func() string{
	"bash":       renderBashCompletion,
	"zsh":        renderZshCompletion,
	"fish":       renderFishCompletion,
	"powershell": renderPowerShellCompletion,
}

// runAutoComplete prints the named shell's completion script on stdout, for
// the caller to redirect or source. Nothing is read or written beyond that:
// the script is rendered from the compiled-in command model, so it needs no
// env.yaml and matches the binary that printed it.
func runAutoComplete(args []string, a app) int {
	fs := verbFlagSet("auto-complete")
	pos, err := collectFlagsAndDirs(fs, args)
	if err != nil {
		return a.flagExit("auto-complete", err)
	}
	if len(pos) == 0 {
		return a.usagePage("auto-complete", "missing shell (%s)", pipeList(targetNames("auto-complete")))
	}
	h, ok := completionShellRenderers[pos[0]]
	if !ok {
		return a.usageMsg("auto-complete", "unknown shell %q (want %s)", pos[0], wantList(targetNames("auto-complete")))
	}
	if len(pos) > 1 {
		return a.usageMsg("auto-complete", "unexpected argument %q (it takes one shell)", pos[1])
	}
	return a.emit("", "", h(), false)
}

// ---- shared flags + loading --------------------------------------------------

// envFlag registers the shared -e/--env config-file selector (default env.yaml).
func envFlag(fs *flag.FlagSet) *string {
	const u = "config file; relative or absolute path (default: env.yaml)"
	e := fs.String("e", defaultEnvFile, u)
	fs.StringVar(e, "env", defaultEnvFile, u)
	return e
}

// outFlag registers the shared -o/--out generate destination (default stdout).
func outFlag(fs *flag.FlagSet) *string {
	const u = "write output to a file (default: stdout)"
	o := fs.String("o", "", u)
	fs.StringVar(o, "out", "", u)
	return o
}

// noPromptFlag registers the --no-prompt skip of generate, remove and deploy. On generate it
// approves replacing an existing -o file (confirmOverwrite).
//
// On remove it answers the teardown confirmation; it no longer deletes a namespace
// (that takes --delete-namespace as well). On deploy it approves restarting
// or recreating a docker or podman service that is running and whose artifact or
// secrets changed (confirmRedeploy). Kubernetes asks nothing on deploy, so the flag
// is accepted there and ignored, as it is on every platform a command takes it on.
func noPromptFlag(fs *flag.FlagSet) *bool {
	return fs.Bool("no-prompt", false, "approve without asking (generate: replacing an existing -o file; remove: the teardown; deploy: restarting a changed service; ignored where nothing is asked)")
}

// deleteNamespaceFlag registers remove's --delete-namespace: with --no-prompt it
// deletes the namespace without asking, once the gate's checks pass (nsgate.Decide).
func deleteNamespaceFlag(fs *flag.FlagSet) *bool {
	return fs.Bool("delete-namespace", false, "with --no-prompt, remove the namespace too, when it holds nothing this deployment does not own")
}

// confirmRedeploy asks before a deploy restarts or recreates a service that is
// running, through the same prompter p and non-TTY refusal confirmRemove uses.
// "y"/"yes" proceeds; anything else, a blank line included, declines.
//
// what is the service and the reason it would restart, so a run pointed at the
// wrong env.yaml is caught here. With noPrompt it approves without asking; a
// non-TTY with no flag is an error naming --no-prompt, exit 1.
func confirmRedeploy(p *confirm.Prompter, noPrompt bool, what string) (bool, error) {
	return p.Confirm(fmt.Sprintf("deploy: %s -- continue? [y/N] ", what), confirm.Lenient,
		noPrompt, "the redeploy", "pass "+noPromptFlagName)
}

// confirmOverwrite asks before generate -o replaces an existing file, through the same prompter
// and non-TTY refusal as confirmRedeploy. "y"/"yes" proceeds; anything else declines. With
// noPrompt it approves without asking; a non-TTY with no flag is an error naming --no-prompt.
func confirmOverwrite(p *confirm.Prompter, noPrompt bool, path string) (bool, error) {
	return p.Confirm(fmt.Sprintf("generate: %s exists and will be replaced -- continue? [y/N] ", path), confirm.Lenient,
		noPrompt, "the overwrite", "pass "+noPromptFlagName)
}

// confirmRemove asks once before anything is torn down, through the same
// prompter and non-TTY refusal promptPlatformMenu and confirmInstall use.
// "y"/"yes" (case-insensitive) proceeds; anything else, a blank line included,
// cancels -- the safe answer is the one you get by pressing Enter.
//
// what names the actual target so a run pointed at the wrong env.yaml is caught
// here: on kubernetes that means the namespace, which is usually the only thing
// distinguishing production from a scratch cluster.
func confirmRemove(p *confirm.Prompter, platform, what string) (bool, error) {
	return p.Confirm(fmt.Sprintf("remove %s: this tears down %s -- continue? [y/N] ", platform, what), confirm.Lenient,
		false, "the teardown", "pass "+noPromptFlagName)
}

// removeTarget describes what remove is about to destroy on the resolved
// platform, for the confirmation prompt. It names the identifier that tells one
// deployment from another -- the namespace on kubernetes, the container name on
// docker/podman -- rather than just the platform, which the operator already
// typed.
//
// The section is present because resolvePlatform demanded it (requireSection is
// true for deploy/remove), so the nil branches are guards, not expected paths.
// The names are held before the question (checkRemoveNames), so a kubernetes
// namespace is always there to name.
func removeTarget(platform string, e *spec.Env) string {
	switch platform {
	case validate.PlatformKubernetes:
		if e == nil || e.Kubernetes == nil {
			return "the kubernetes deployment"
		}
		k := e.Kubernetes
		return fmt.Sprintf("deployment %s in namespace %s", k.Name, k.Namespace)
	case validate.PlatformDocker:
		if e == nil || e.Docker == nil {
			return "the docker container"
		}
		return "container " + e.Docker.Name
	default:
		if e == nil || e.Podman == nil {
			return "the podman container"
		}
		return fmt.Sprintf("container %s and its systemd unit %s", e.Podman.Name, gen.PodmanServiceName(e.Podman.Name))
	}
}

// collectFlagsAndDirs parses fs while tolerating flags before, after, or between
// positional args (a bare flag.Parse stops at the first non-flag token). It
// returns the positional args in order.
func collectFlagsAndDirs(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	return pos, nil
}

// envDirOf is env.yaml's directory, grounded absolutely, not left as the
// operator spelled -e. It is what every host path in a generated artifact
// resolves against (Resolver.Abs -> absPath), and those land in a podman quadlet
// Volume= (libs.dir, the one host path a unit names) or a compose volumes:
// entry. `-e env.yaml` would otherwise give "." and emit `Volume=libs:...`,
// which systemd cannot resolve -- it runs the unit with no useful cwd -- and
// which podman reads as a NAMED VOLUME when the source has no ./ or / prefix,
// silently mounting an empty volume over the libs directory instead of failing.
// It is also where deploy reads the tls.stores files from (Resolver.ReadFile),
// and the project directory compose is handed on deploy and remove.
//
// Abs only fails when the process has no working directory, which is also when
// the relative form would be meaningless; the raw dir is kept in that case
// rather than a wrong one substituted.
func envDirOf(envPath string) string {
	if abs, err := filepath.Abs(envPath); err == nil {
		return filepath.Dir(abs)
	}
	return filepath.Dir(envPath)
}

// loadEnv reads+parses env.yaml, scans workflows.dir (resolved relative to the
// env file) for the matching workflow files, and returns the request plus the
// parsed Env (for deploy commands) and the env file's directory (for path
// resolution).
func loadEnv(envPath string) (gen.Request, *spec.Env, string, error) {
	data, err := os.ReadFile(envPath)
	if err != nil {
		return gen.Request{}, nil, "", fmt.Errorf("reading %s: %w", envPath, err)
	}
	e, err := spec.LoadEnv(data, os.UserHomeDir)
	if err != nil {
		return gen.Request{}, nil, "", err
	}
	envDir := envDirOf(envPath)
	absEnv, _ := filepath.Abs(envPath)
	wfDir := e.Workflows.Dir
	if !filepath.IsAbs(wfDir) {
		wfDir = filepath.Join(envDir, wfDir)
	}
	sr, err := scan.Scan(wfDir, e.Workflows.FilePattern, absEnv)
	if err != nil {
		return gen.Request{}, nil, "", err
	}
	req := gen.Request{Env: &gen.File{Name: filepath.Base(envPath), Data: data}}
	for _, p := range sr.WorkflowFiles {
		wd, rerr := os.ReadFile(p)
		if rerr != nil {
			return gen.Request{}, nil, "", rerr
		}
		req.Workflows = append(req.Workflows, gen.File{Name: filepath.Base(p), Data: wd})
	}
	return req, e, envDir, nil
}

func resolver(envDir string) gen.Resolver {
	return gen.Resolver{Env: os.LookupEnv, ReadFile: fileReader(envDir), Abs: absResolver(envDir), Home: os.UserHomeDir}
}

// fileReader reads the files env.yaml names -- an existing store's PKCS12, a
// created store's sources -- resolving a relative path against the env file's
// dir.
func fileReader(dir string) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) { return os.ReadFile(absPath(dir, p)) }
}

func absResolver(dir string) func(string) string {
	return func(p string) string { return absPath(dir, p) }
}

func absPath(dir, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(dir, p)
}

// ---- output helpers ----------------------------------------------------------

// warnIfPVUnchanged says so when a deploy re-applied a PersistentVolume that
// already existed.
//
// A PV's capacity and its nfs server/path are immutable once the object is
// there: kubectl answers "configured" and changes nothing, so raising
// libs.pvc.create.storage and re-deploying looks like it worked and leaves the
// claim asking for more than the volume has -- which surfaces much later as a
// pod that cannot schedule on an unbound claim.
//
// Read off the apply output rather than queried, because the only fact needed
// is one kubectl has already reported. Advisory only: nothing is refused, since
// an unchanged PV is the normal case for every redeploy that did not touch it.
func (a *app) warnIfPVUnchanged(out string) {
	for _, ln := range strings.Split(out, "\n") {
		ln = strings.TrimSpace(ln)
		if strings.HasPrefix(ln, "persistentvolume/") && strings.HasSuffix(ln, " configured") {
			a.progress().Warn("%s already existed; a PersistentVolume's capacity and nfs server/path cannot be changed by re-applying it, so any change to libs.pvc.create is not in effect. Delete the volume and deploy again to change them", strings.TrimSuffix(ln, " configured"))
		}
	}
}

// usage prints the top-level summary. The stream is the caller's statement of
// intent: stdout when help was asked for (help, -h, --help -- pipeable, exit
// 0), stderr when it is the side effect of a usage mistake (exit 2).
func usage(w io.Writer) {
	fmt.Fprint(w, usageText())
}
