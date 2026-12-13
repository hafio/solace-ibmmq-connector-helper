// Command solmq-conn-util generates and deploys the Solace PubSub+ Connector for IBM
// MQ from a single env.yaml: it consolidates a folder of per-workflow YAML files
// into an application.yml and, per platform, into Kubernetes manifests, a docker
// compose file, or a podman quadlet unit -- and can apply, tear down, check the
// status of, or read the logs of those by shelling out to kubectl/oc, docker, or
// podman/systemctl.
//
//	solmq-conn-util generate [config] [--platform kubernetes|docker|podman] [-e env.yaml] [-o out]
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
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hafio/go-deploy-utility/abbrev"
	"github.com/hafio/go-deploy-utility/confirm"
	"github.com/hafio/go-deploy-utility/containercli"
	"github.com/hafio/go-deploy-utility/execguard"
	"github.com/hafio/go-deploy-utility/exitcode"
	"github.com/hafio/go-deploy-utility/kube/nsgate"
	"github.com/hafio/go-deploy-utility/kube/rbac"
	"github.com/hafio/go-deploy-utility/notice"
	"github.com/hafio/go-deploy-utility/podman"
	gdurunner "github.com/hafio/go-deploy-utility/runner"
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
// actTargets) is gated against this same list by TestPlatformMapsCoverThreeNames.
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
	"generate":      func(args []string, a app) int { return runGenerate(args, a.prompter) },
	"deploy":        func(args []string, a app) int { return runAction(runner.ActionDeploy, args, a) },
	"remove":        func(args []string, a app) int { return runAction(runner.ActionRemove, args, a) },
	"start":         func(args []string, a app) int { return runLifecycle(runner.ActionStart, args, a) },
	"stop":          func(args []string, a app) int { return runLifecycle(runner.ActionStop, args, a) },
	"restart":       func(args []string, a app) int { return runLifecycle(runner.ActionRestart, args, a) },
	"status":        func(args []string, a app) int { return runStatus(args, a) },
	"logs":          func(args []string, a app) int { return runLogs(args, a) },
	"cli":           func(args []string, a app) int { return runShell(args, a) },
	"version":       func(args []string, a app) int { return actVersion() },
	"validate":      func(args []string, a app) int { return runValidate(args, a) },
	"examples":      func(args []string, a app) int { return runExamples(args) },
	"download":      func(args []string, a app) int { return runDownload(args, a.download) },
	"auto-complete": func(args []string, a app) int { return runAutoComplete(args) },
	"help":          func(args []string, a app) int { return runHelp(args) },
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
		usage(os.Stderr)
		return exitcode.Usage
	}
	if args[0] == "-h" || args[0] == "--help" {
		usage(os.Stdout)
		return exitcode.OK
	}
	verb := resolveVerb(args[0])
	h, ok := verbHandlers[verb]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", args[0])
		usage(os.Stderr)
		return exitcode.Usage
	}
	// `<command> -h` straight after the verb prints that command's own page --
	// for every verb, including the ones that parse no flags of their own
	// (version, help). A -h later among the arguments reaches the same page
	// through the flag parser; see flagExit.
	if len(args) > 1 && (args[1] == "-h" || args[1] == "--help") {
		fmt.Fprint(os.Stdout, verbUsage(verb))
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
func runHelp(args []string) int {
	if len(args) == 0 {
		usage(os.Stdout)
		return exitcode.OK
	}
	page := verbUsage(resolveVerb(args[0]))
	if page == "" {
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", args[0])
		usage(os.Stderr)
		return exitcode.Usage
	}
	fmt.Fprint(os.Stdout, page)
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
	return fs
}

// flagExit routes a flag-parse failure. -h/--help is a request, not a mistake:
// the verb's own page goes to stdout and the exit is 0. Anything else is a
// usage error -- the flag package has already said what was wrong on stderr,
// so one hint naming the help page follows it, rather than a page nobody asked
// for scrolling the error away.
func flagExit(verb string, err error) int {
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(os.Stdout, verbUsage(verb))
		return exitcode.OK
	}
	fmt.Fprintf(os.Stderr, "run 'solmq-conn-util help %s' for its arguments and flags\n", verb)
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
var genTargets = map[string]func(envPath, out string) int{
	tgtConfig: genConfig,
}

// platformGenerators maps each of platformNames to the renderer generate
// falls back to when no positional target is given: the resolved platform's
// artifacts instead of application.yml. Gated against platformNames by
// TestPlatformMapsCoverThreeNames.
var platformGenerators = map[string]func(envPath, out string) int{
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
func runGenerate(args []string, p *confirm.Prompter) int {
	fs := verbFlagSet("generate")
	env := envFlag(fs)
	out := outFlag(fs)
	platform := platformFlag(fs)
	pos, err := collectFlagsAndDirs(fs, args)
	if err != nil {
		return flagExit("generate", err)
	}
	if len(pos) > 0 {
		// Through resolveTarget, so the modeled short spelling (`cfg`) reaches the
		// same branch as the canonical word, the way status resolves its own target.
		switch {
		case resolveTarget("generate", pos[0]) == tgtConfig:
			return genConfig(*env, *out)
		case contains(platformNames, pos[0]):
			fmt.Fprintf(os.Stderr, "generate: %q is no longer a positional target; pass --platform %s instead\n", pos[0], pos[0])
			fmt.Fprint(os.Stderr, verbUsage("generate"))
			return exitcode.Usage
		default:
			fmt.Fprintf(os.Stderr, "generate: unknown target %q (want %s)\n", pos[0], wantList(append(targetNames("generate"), platformNames...)))
			return exitcode.Usage
		}
	}
	e, lerr := loadEnvFile(*env)
	if lerr != nil {
		return usageExit(lerr)
	}
	platformName, perr := resolvePlatform(*platform, presentPlatforms(e), true, p)
	if perr != nil {
		return usageExit(perr)
	}
	return platformGenerators[platformName](*env, *out)
}

func genConfig(envPath, out string) int {
	req, _, envDir, err := loadEnv(envPath)
	if err != nil {
		return usageExit(err)
	}
	doc, errs, warns := gen.Config(req, resolver(envDir))
	printWarnings(warns)
	if len(errs) > 0 {
		return failFast(errs) // config: stop at the first error
	}
	return emit(out, doc)
}

func genKubernetes(envPath, out string) int {
	req, _, envDir, err := loadEnv(envPath)
	if err != nil {
		return usageExit(err)
	}
	manifest, errs, warns := gen.GenerateKubernetes(req, resolver(envDir), gen.KubeOpts{})
	printWarnings(warns)
	if len(errs) > 0 {
		return failFast(errs)
	}
	return emit(out, manifest)
}

func genDocker(envPath, out string) int {
	req, _, envDir, err := loadEnv(envPath)
	if err != nil {
		return usageExit(err)
	}
	plan, errs, warns := gen.GenerateDocker(req, resolver(envDir))
	printWarnings(warns)
	if len(errs) > 0 {
		return failFast(errs)
	}
	return emit(out, plan.Compose)
}

func genPodman(envPath, out string) int {
	req, _, envDir, err := loadEnv(envPath)
	if err != nil {
		return usageExit(err)
	}
	plan, errs, warns := gen.GeneratePodman(req, resolver(envDir))
	printWarnings(warns)
	if len(errs) > 0 {
		return failFast(errs)
	}
	return emit(out, plan.Unit.Content)
}

// ---- deploy / remove ---------------------------------------------------------

// actTargets maps each of platformNames to its deploy/remove implementation.
// Gated against platformNames by TestPlatformMapsCoverThreeNames (deploy/
// remove no longer model a positional Targets list in commands.go -- the
// platform is resolved by resolvePlatform, not looked up from args[0]).
// actionOpts is one deploy/remove invocation, as an options struct rather than
// a growing positional list: removeNamespace applies to exactly one platform,
// and threading it as a fourth argument through all three would put a
// kubernetes-only concern in the docker and podman signatures.
//
// approvals carries the operator's repeatable --allow-command values, already
// checked by execguard.Approve (the zero value when the flag was not given).
type actionOpts struct {
	action    string
	envPath   string
	approvals execguard.Approvals
	// noPrompt skips the questions: both a teardown asks (the confirmation and,
	// when the namespace turns out to be empty, whether to remove it too) and the
	// one a docker or podman deploy asks before it restarts or recreates a
	// running service.
	//
	// It cannot authorise more than that. A namespace holding anything this
	// release does not own is never removed, with or without this set -- the
	// occupancy check runs first and an occupant of any kind ends it.
	noPrompt bool
	// host and prompter are the run's, carried here so the three targets keep
	// one signature: only podman reads the host, and only the paths that ask a
	// question read the prompter.
	host     hostFacts
	prompter *confirm.Prompter
}

var actTargets = map[string]func(o actionOpts, r gdurunner.Runner) int{
	tgtKubernetes: actKubernetes,
	tgtDocker:     actDocker,
	tgtPodman:     actPodman,
}

// runAction resolves --platform (or infers/prompts, see resolvePlatform) for
// deploy/remove and dispatches to actTargets. A positional argument is never
// a platform anymore: one naming an old-grammar platform (deploy kubernetes,
// ...) is rejected with a hint at --platform, and anything else is an
// unexpected argument -- both usage errors (exit 2), per
// platformResolutionDetail in commands.go.
func runAction(action string, args []string, a app) int {
	fs := verbFlagSet(action)
	env := envFlag(fs)
	platform := platformFlag(fs)
	allow := allowCommandFlag(fs)
	noPrompt := noPromptFlag(fs)
	pos, err := collectFlagsAndDirs(fs, args)
	if err != nil {
		return flagExit(action, err)
	}
	approvals, aerr := approvalsFrom(*allow)
	if aerr != nil {
		return usageExit(aerr)
	}
	if len(pos) > 0 {
		if contains(platformNames, pos[0]) {
			fmt.Fprintf(os.Stderr, "%s: %q is no longer a positional platform; pass --platform %s instead\n", action, pos[0], pos[0])
			fmt.Fprint(os.Stderr, verbUsage(action))
			return exitcode.Usage
		}
		fmt.Fprintf(os.Stderr, "%s: unexpected argument %q (the platform is now selected with --platform)\n", action, pos[0])
		return exitcode.Usage
	}
	e, lerr := loadEnvFile(*env)
	if lerr != nil {
		return usageExit(lerr)
	}
	platformName, perr := resolvePlatform(*platform, presentPlatforms(e), true, a.prompter)
	if perr != nil {
		return usageExit(perr)
	}
	// A flag that would do nothing is refused, as solace-util refuses it: a
	// kubernetes deploy asks nothing, so there is no question for it to answer.
	if action == runner.ActionDeploy && platformName == validate.PlatformKubernetes && *noPrompt {
		return usageExit(fmt.Errorf("%s has no effect on a kubernetes deploy, which asks nothing (kubectl apply and the rollout decide); leave it off", noPromptFlagName))
	}
	// The one destructive verb asks before it acts, and asks here -- ahead of
	// the per-platform preflight probe -- so a cancelled teardown touches the
	// cluster not at all, not even with a read.
	if action == runner.ActionRemove && !*noPrompt {
		ok, cerr := confirmRemove(a.prompter, platformName, removeTarget(platformName, e))
		if cerr != nil {
			return errExit(cerr)
		}
		if !ok {
			// Declining is an answer, not a failure -- the same reasoning
			// watchStatus records for a deliberate Ctrl-C.
			fmt.Fprintln(os.Stderr, "remove: cancelled")
			return exitcode.OK
		}
	}
	return actTargets[platformName](actionOpts{
		action:    action,
		envPath:   *env,
		approvals: approvals,
		noPrompt:  *noPrompt,
		host:      a.host,
		prompter:  a.prompter,
	}, a.r)
}

// preflight runs the read-only probes (runner.Preflight) before any
// generate-write or mutating exec: the engine's info on docker and podman, and on
// kubernetes each of probes (runner.KubernetesProbes), the writes the command is
// about to make. On failure it reports the probe's output and wrapped error (which
// already names the platform and says what to do) and the caller must stop without
// writing or executing anything further.
//
// rootless is whether a podman deployment runs rootless, which picks the hint the
// failure carries; it is false on every other platform.
func preflight(r gdurunner.Runner, action, platform, command string, rootless bool, probes []rbac.Probe, approvals execguard.Approvals) (code int, ok bool) {
	out, err := runner.Preflight(bg(), r, platform, command, rootless, probes, approvals)
	if err != nil {
		return report(action, platform, out, err), false
	}
	return exitcode.OK, true
}

// preflightRead is preflight for the read verbs (status, logs, cli): the engine
// check on docker and podman, nothing on kubernetes, which asks for no permission
// ahead of a read (runner.KubernetesProbes). It reports whether a probe ran, so a
// caller announces its step only when there is a call behind it.
func preflightRead(r gdurunner.Runner, action, platform, command string, rootless bool, approvals execguard.Approvals) (code int, ok bool) {
	if platform == validate.PlatformKubernetes {
		return exitcode.OK, true
	}
	return preflight(r, action, platform, command, rootless, nil, approvals)
}

func actKubernetes(o actionOpts, r gdurunner.Runner) int {
	action, envPath, approvals := o.action, o.envPath, o.approvals
	req, e, envDir, err := loadEnv(envPath)
	if err != nil {
		return usageExit(err)
	}
	if e.Kubernetes == nil {
		return usageExit(fmt.Errorf("env.yaml has no kubernetes: section to %s", action))
	}
	// A teardown renders differently in three ways -- no Namespace document,
	// the documents reversed so kubectl does not block deleting a PVC a running
	// pod still holds, and every Secret by name alone, so nothing is resolved.
	// See deploy.Input.Teardown. A deploy renders without the Namespace too
	// (OmitNamespace): ensureNamespace creates it, and only when it is absent.
	var probes []gen.SecretProbe
	var written []nsgate.Object
	res := resolver(envDir)
	res.Approvals = approvals
	manifest, errs, warns := gen.GenerateKubernetes(req, res, gen.KubeOpts{Teardown: action == runner.ActionRemove,
		OmitNamespace: action == runner.ActionDeploy, Written: &written, Probes: &probes})
	printWarnings(warns)
	if len(errs) > 0 {
		return failFast(errs)
	}
	k := e.Kubernetes
	ns := k.Deployment.Namespace
	base, berr := runner.ParseCommand(validate.PlatformKubernetes, k.Command, approvals)
	if berr != nil {
		return report(action, tgtKubernetes, "", berr)
	}
	// Every probe of the command runs before its first write, the first refusal
	// stopping it: the kinds the manifest writes, and persistentvolumes (cluster
	// scoped) for the libs claim's volume.
	kprobes, kerr := runner.KubernetesProbes(action, ns, written, k.LibsPVCName() != "")
	if kerr != nil {
		return errExit(kerr)
	}
	if code, ok := preflight(r, action, validate.PlatformKubernetes, k.Command, false, kprobes, approvals); !ok {
		return code
	}
	if action == runner.ActionDeploy && len(probes) > 0 {
		perrs, pwarns := probeOperatorSecrets(r, e.Kubernetes, probes, approvals)
		for _, w := range pwarns {
			fmt.Fprintln(os.Stderr, "warning:", w)
		}
		if len(perrs) > 0 {
			return failAll(perrs)
		}
	}
	if action == runner.ActionDeploy {
		if code, ok := ensureNamespace(r, base, k.Command, ns, approvals); !ok {
			return code
		}
	}
	out, rerr := runner.Kubernetes(bg(), r, k.Command, action, manifest, approvals)
	warnIfPVUnchanged(action, out)
	if action == runner.ActionDeploy && rerr == nil {
		out, rerr = waitForRollout(r, k, out, approvals)
	}
	if code := report(action, tgtKubernetes, out, rerr); code != 0 {
		// A failed teardown leaves the namespace alone: whatever did not come
		// down is still in there.
		return code
	}
	if action == runner.ActionRemove {
		return removeNamespace(r, o, k, base)
	}
	return exitcode.OK
}

func actDocker(o actionOpts, r gdurunner.Runner) int {
	action, envPath, approvals := o.action, o.envPath, o.approvals
	req, e, envDir, err := loadEnv(envPath)
	if err != nil {
		return usageExit(err)
	}
	if e.Docker == nil {
		return usageExit(fmt.Errorf("env.yaml has no docker: section to %s", action))
	}
	res := resolver(envDir)
	res.Approvals = approvals
	plan, errs, warns := gen.GenerateDocker(req, res)
	printWarnings(warns)
	if len(errs) > 0 {
		return failFast(errs)
	}
	// Resolve before writing anything: an unset credential should fail with a
	// named variable, not leave a compose file behind for a run that never began.
	kvs, cerr := gen.ResolveCredentials(plan.Secrets, res)
	if cerr != nil {
		return usageExit(cerr)
	}
	if action == runner.ActionDeploy {
		// docker bind-mounts the TLS stores and the libs jars, which the
		// connector reads as its run-as identity with the host's own ids. The
		// paths are the plan's, as the compose file mounts them: expanded and
		// absolute. Checked before the stores are read below, so a missing
		// store is reported here, with its remedy.
		herrs, hwarns := dockerHostChecks(plan)
		if len(herrs) > 0 {
			return failAll(herrs)
		}
		for _, w := range hwarns {
			fmt.Fprintln(os.Stderr, "warning:", w)
		}
	}
	// The created stores travel in the same environment, built and encoded by
	// deploy, beside the digest of every selected store; down resolves the
	// secrets the file declares but never reads them, so remove passes
	// placeholders and needs no store's sources.
	storeKVs := gen.DockerStorePlaceholders(plan)
	if action == runner.ActionDeploy {
		skvs, swarns, serr := gen.ResolveDockerStores(plan, res, gen.EnvVarMax(runtime.GOOS), runtime.GOOS)
		printWarnings(swarns)
		if serr != nil {
			return usageExit(serr)
		}
		storeKVs = skvs
	}
	if code, ok := preflight(r, action, validate.PlatformDocker, e.Docker.Command, false, nil, approvals); !ok {
		return code
	}
	if action == runner.ActionDeploy && len(plan.Stores) > 0 {
		if err := checkImageCommand(r, e.Docker.Command, plan.Image, approvals); err != nil {
			return errExit(err)
		}
	}
	env := envPairs(append(kvs, storeKVs...))
	if action == runner.ActionDeploy {
		// One digest covers the file and every value the compose child receives
		// (credentials, created stores, the stores digest), computed before the
		// digest variable itself is added. Compose fills the deploy-digest label
		// from it, so a changed file or a rotated credential recreates the
		// container and an unchanged deploy changes nothing; compose decides, and
		// the digest only predicts whether it is about to recreate a running
		// container, so as to ask first.
		digest := containercli.ComposeDigest([]byte(plan.Compose), env)
		if code, ok := confirmDockerRedeploy(r, o, e.Docker, digest); !ok {
			return code
		}
		env = append(env, dockergen.DeployDigestVar+"="+digest)
	}
	// The compose file goes to compose on stdin and never touches the disk:
	// every deploy and remove renders it afresh, so nothing needs it kept, and
	// `generate --platform docker -o` writes one (0600) for a hand-run compose.
	out, rerr := runner.Docker(bg(), r, e.Docker.Command, action, plan.Compose, envDir, env, approvals)
	return report(action, tgtDocker, out, rerr)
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
func confirmDockerRedeploy(r gdurunner.Runner, o actionOpts, d *spec.Docker, digest string) (code int, ok bool) {
	running, have, err := runner.DockerDeployDigest(bg(), r, d.Command, d.Name, spec.LabelDeployDigestKey, o.approvals)
	if err != nil {
		return errExit(err), false
	}
	if !running || have == digest {
		return exitcode.OK, true
	}
	approved, cerr := confirmRedeploy(o.prompter, o.noPrompt, fmt.Sprintf(
		"container %s is running and its compose file or credentials changed (or cannot be compared), so compose will recreate it", d.Name))
	if cerr != nil {
		return errExit(cerr), false
	}
	if !approved {
		return redeployCancelled(), false
	}
	return exitcode.OK, true
}

// checkImageCommand holds a docker deploy that carries created stores to the
// image it runs: the service's entrypoint decodes the stores and then execs
// the command recorded in storescript, so an image the engine reports starting
// any other way fails the deploy before anything is written. An image the
// engine does not have yet is pulled first and then inspected, so the check
// never passes without comparing anything.
func checkImageCommand(r gdurunner.Runner, command, image string, approvals execguard.Approvals) error {
	entrypoint, cmd, found, err := runner.DockerImageCommand(bg(), r, command, image, approvals)
	if err != nil {
		return err
	}
	if !found {
		if out, perr := runner.DockerImagePull(bg(), r, command, image, approvals); perr != nil {
			return fmt.Errorf("pulling %s to check how it starts before deploying a created store: %w\n%s", image, perr, strings.TrimSpace(out))
		}
		if entrypoint, cmd, found, err = runner.DockerImageCommand(bg(), r, command, image, approvals); err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("%s was pulled, but `%s image inspect %s` still does not say how it starts, which a docker service carrying a created store relies on; select existing: stores on docker, or check the engine", image, command, image)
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
	action, envPath, approvals := o.action, o.envPath, o.approvals
	req, e, envDir, err := loadEnv(envPath)
	if err != nil {
		return usageExit(err)
	}
	if e.Podman == nil {
		return usageExit(fmt.Errorf("env.yaml has no podman: section to %s", action))
	}
	// The refusals from the rootless rule and the quadlet directory exit 2, a
	// session that cannot be repaired exits 1: see runner.ResolveQuadletScope.
	h := o.host
	sc, serr := runner.ResolveQuadletScope(h.scope, e.Podman.Rootful)
	if serr != nil {
		return errExit(serr)
	}
	res := resolver(envDir)
	res.Approvals = approvals
	plan, errs, warns := gen.GeneratePodman(req, res)
	printWarnings(warns)
	if len(errs) > 0 {
		return failFast(errs)
	}
	if code, ok := preflight(r, action, validate.PlatformPodman, e.Podman.Command, sc.UserMode, nil, approvals); !ok {
		return code
	}
	if action == runner.ActionRemove {
		return podmanRemove(sc, plan, e.Podman, r, approvals)
	}
	// Everything but libs.dir reaches the container from podman's secret store,
	// readable by any uid; the libs jars are a bind mount, read with the host's
	// ids when deployed as root and through the subordinate ranges rootless --
	// which also have to exist for the run-as ids to be mapped at all. A rootless
	// unit also needs the user's manager to outlive its login. Both are settled
	// before anything is written.
	if sc.UserMode && h.scope.Linux {
		if err := ensureLinger(r, sc, h); err != nil {
			return errExit(err)
		}
		if err := checkSubIDs(r, e.Podman, plan.RunAs, h, approvals); err != nil {
			return errExit(err)
		}
	}
	for _, w := range podmanHostChecks(plan, sc) {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	// Before anything is created: a limit this host cannot honour, or an
	// extra-hosts address this podman rejects, would otherwise fail only when
	// the unit starts, after its secrets are already in podman's store.
	lerrs, lwarns := podmanLiveChecks(r, e.Podman, e.ExtraHosts, sc, approvals)
	for _, w := range lwarns {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	if len(lerrs) > 0 {
		return failAll(lerrs)
	}
	return podmanDeploy(sc, plan, e.Podman, res, r, approvals, o)
}

// podmanSecret is one secret the unit mounts: its name in podman's store and the
// value to store under it. The value is never printed.
type podmanSecret struct{ name, value string }

func podmanDeploy(sc runner.QuadletScope, plan gen.PodmanPlan, p *spec.Podman, res gen.Resolver, r gdurunner.Runner, approvals execguard.Approvals, o actionOpts) int {
	// Everything the unit mounts is resolved first -- the credentials, then the
	// documents and stores -- so a missing variable or an unreadable or
	// oversized store stops the deploy before anything is created: the unit
	// references secrets that must already exist.
	kvs, cerr := gen.ResolveCredentials(plan.Secrets, res)
	if cerr != nil {
		return usageExit(cerr)
	}
	files, fwarns, ferr := gen.ResolvePodmanFiles(plan.Files, res)
	printWarnings(fwarns)
	if ferr != nil {
		return usageExit(ferr)
	}
	// Read before the new unit replaces it: the stores the last deploy mounted.
	previous := previousStoreSecrets(sc, plan, p)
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
	// missing secret and a probe that fails are changes). Reading a value back
	// needs podman 4.7, the release that also brings `secret create --replace`;
	// an older podman, or a version that cannot be read, counts every secret as
	// changed and probes none. The version is read first for that reason.
	version, _ := runner.PodmanVersion(bg(), r, p.Command, approvals)
	replace := podman.SupportsReplace(version)
	unitPath := filepath.Join(sc.Dir, plan.Unit.Filename)
	installed, rerr := os.ReadFile(unitPath)
	unitChanged := rerr != nil || string(installed) != plan.Unit.Content
	var changed []podmanSecret
	for _, s := range secrets {
		if !replace || !runner.PodmanSecretMatches(bg(), r, p.Command, s.name, s.value, approvals) {
			changed = append(changed, s)
		}
	}
	// A file secret this spec no longer mounts -- syslog dropped, or a store no
	// connection selects any more -- is deleted, so the store holds what the
	// unit uses.
	var stale []string
	for _, n := range append(gen.PodmanFileSecretNames(p.Name), previous...) {
		if !mounted[n] {
			stale = append(stale, n)
		}
	}
	write := func() (string, error) {
		var out strings.Builder
		// podman 4.7 replaces a secret in one step; an older one, or a version that
		// cannot be read, keeps to remove-then-create (runner.PodmanSecretCreate).
		for _, s := range changed {
			o, err := runner.PodmanSecretCreate(bg(), r, p.Command, s.name, s.value, replace, approvals)
			out.WriteString(o)
			if err != nil {
				return out.String(), err
			}
		}
		o, err := runner.PodmanSecretRemove(bg(), r, p.Command, stale, approvals)
		out.WriteString(o)
		if err != nil {
			return out.String(), err
		}
		if unitChanged {
			if err := runner.WriteFile(unitPath, plan.Unit.Content, 0o644); err != nil {
				return out.String(), err
			}
		}
		return out.String(), nil
	}
	approve := func() (bool, error) {
		return confirmRedeploy(o.prompter, o.noPrompt, fmt.Sprintf("%s is running and %s changed, so it will be restarted",
			plan.Service, podmanChangeSummary(unitChanged, changed)))
	}
	out, cancelled, err := runner.PodmanDeploy(bg(), r, sc, []string{plan.Service}, unitChanged || len(changed) > 0, approve, write)
	if cancelled {
		return redeployCancelled()
	}
	return report(runner.ActionDeploy, tgtPodman, out, err)
}

// podmanChangeSummary names what differs, for the redeploy question: the unit,
// and the secrets by name -- never a value or a digest.
func podmanChangeSummary(unit bool, secrets []podmanSecret) string {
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
	return strings.Join(parts, " and ")
}

func podmanRemove(sc runner.QuadletScope, plan gen.PodmanPlan, p *spec.Podman, r gdurunner.Runner, approvals execguard.Approvals) int {
	// The stores the deployed unit mounts, read before the unit is deleted, and
	// the ones this spec mounts, in case the unit is already gone.
	stores := previousStoreSecrets(sc, plan, p)
	for _, f := range plan.Files {
		// Every store file, existing or created: a created store's secret is
		// the instance's to remove as much as an existing one's.
		if (f.Source != "" || f.Build != nil) && !contains(stores, f.StoreName) {
			stores = append(stores, f.StoreName)
		}
	}
	out, rerr := runner.PodmanRemove(bg(), r, sc, []string{plan.Service}, []string{plan.Unit.Filename})
	// The secrets go last, after the unit that mounted them is gone: the
	// credentials, and every file secret the instance can own, whether or not
	// this spec still mounts it. Leaving credential or key material behind is
	// worth reporting even when the teardown itself succeeded. Files an old
	// podman.base-dir still holds are not touched; validate names them.
	names := make([]string, 0, len(plan.Secrets))
	for _, s := range plan.Secrets {
		names = append(names, gen.PodmanSecretStoreName(p.Name, s.Stable))
	}
	names = append(names, gen.PodmanFileSecretNames(p.Name)...)
	names = append(names, stores...)
	so, serr := runner.PodmanSecretRemove(bg(), r, p.Command, names, approvals)
	out += so
	if rerr == nil {
		rerr = serr
	}
	return report(runner.ActionRemove, tgtPodman, out, rerr)
}

// previousStoreSecrets reads the store secrets the unit this instance last
// deployed mounts, from its Secret= lines. Store secrets are named after
// tls.stores entries the spec may since have dropped, so only the unit knows
// them; no unit yet (a first deploy) means none to clean up.
func previousStoreSecrets(sc runner.QuadletScope, plan gen.PodmanPlan, p *spec.Podman) []string {
	b, err := os.ReadFile(filepath.Join(sc.Dir, plan.Unit.Filename))
	if err != nil {
		return nil
	}
	return gen.PodmanUnitStoreSecrets(string(b), p.Name)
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
func resolvePlatform(flagVal string, present []string, requireSection bool, p *confirm.Prompter) (string, error) {
	if flagVal != "" {
		// Resolved first so the section check, the messages below, and every
		// caller see a canonical name -- an operator who typed an alias is told
		// which section: key to add, not which alias they used.
		flagVal = resolvePlatformAlias(flagVal)
		if !contains(platformNames, flagVal) {
			return "", fmt.Errorf("--platform %q must be %s", flagVal, wantList(platformSpellings()))
		}
		if requireSection && !contains(present, flagVal) {
			if len(present) == 0 {
				return "", fmt.Errorf("--platform %s: env.yaml has no kubernetes:, docker:, or podman: section", flagVal)
			}
			return "", fmt.Errorf("--platform %s: env.yaml has no %s: section (present: %s)", flagVal, flagVal, strings.Join(present, ", "))
		}
		return flagVal, nil
	}
	switch len(present) {
	case 0:
		return "", fmt.Errorf("env.yaml has no kubernetes:, docker:, or podman: section; pass --platform to select one")
	case 1:
		fmt.Fprintf(os.Stderr, "platform: %s (the only section present in env.yaml)\n", present[0])
		return present[0], nil
	default:
		return promptPlatformMenu(p, present)
	}
}

// promptPlatformMenu lists present as a numbered menu and reads the operator's
// choice via the prompter p. A non-TTY refusal or an unanswered prompt is wrapped
// with a --platform hint so the operator has an immediate next step instead of
// a bare "not a terminal" error.
func promptPlatformMenu(p *confirm.Prompter, present []string) (string, error) {
	var b strings.Builder
	b.WriteString("multiple platforms are configured in env.yaml; choose one:\n")
	for i, p := range present {
		fmt.Fprintf(&b, "  %d) %s\n", i+1, p)
	}
	b.WriteString("> ")
	line, answered, err := p.ReadLine(b.String())
	if err == nil && !answered {
		err = confirm.Unanswered()
	}
	if err != nil {
		return "", fmt.Errorf("choosing a platform interactively: %w; pass --platform instead", err)
	}
	n, cerr := strconv.Atoi(line)
	if cerr != nil || n < 1 || n > len(present) {
		return "", fmt.Errorf("%q is not a valid choice (want 1-%d); pass --platform instead", line, len(present))
	}
	return present[n-1], nil
}

// platformFlag registers the shared --platform selector (generate/deploy/
// remove/status; no short alias) and returns its raw value for
// resolvePlatform to interpret.
func platformFlag(fs *flag.FlagSet) *string {
	const u = "the platform: kubernetes, docker, or podman (default: resolved from env.yaml, or an interactive menu)"
	return fs.String("platform", "", u)
}

// loadEnvFile reads and parses env.yaml only, with no workflow scan: platform
// resolution and status need the parsed sections but never the workflow set
// loadEnv additionally reads for generate/deploy/remove.
func loadEnvFile(envPath string) (*spec.Env, error) {
	data, err := os.ReadFile(envPath)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", envPath, err)
	}
	return spec.ParseEnv(data)
}

// ---- version ---------------------------------------------------------------

// actVersion prints solmq-conn-util's own version (see the package-level
// version var) plus the Go toolchain and OS/arch it was built with. It takes
// no flags and always succeeds.
func actVersion() int {
	fmt.Println("solmq-conn-util", version, runtime.Version(), runtime.GOOS+"/"+runtime.GOARCH)
	// The support statement goes under the version line, never into it: this
	// is the output people paste into a problem report, and the first line is
	// still the only thing a script needs to read.
	for _, ln := range notice.Short() {
		fmt.Println(ln)
	}
	return exitcode.OK
}

// ---- validate / examples -----------------------------------------------------

func runValidate(args []string, a app) int {
	fs := verbFlagSet("validate")
	env := envFlag(fs)
	if _, err := collectFlagsAndDirs(fs, args); err != nil {
		return flagExit("validate", err)
	}
	req, e, envDir, lerr := loadEnv(*env)
	if lerr != nil {
		return usageExit(lerr)
	}
	res := resolver(envDir)
	verrs, warns := gen.Validate(req, res)
	eerrs, herrs, hwarns := hostChecks(req, e, res, a.r, a.host)
	nverr := len(verrs) + len(eerrs)
	errs, warns := append(append(verrs, eerrs...), herrs...), append(warns, hwarns...)
	printWarnings(warns)
	if len(errs) > 0 {
		for _, e := range errs { // validate: report every error
			fmt.Fprintln(os.Stderr, "error:", e.String())
		}
		fmt.Fprintf(os.Stderr, "\n%d error(s)\n", len(errs))
		// A problem in what env.yaml and the workflows say is a usage error; a
		// host that is not ready for a deploy that would otherwise generate is
		// a failure, the same as the deploy's own host check.
		if nverr > 0 {
			return exitcode.Usage
		}
		return exitcode.Failure
	}
	fmt.Fprintln(os.Stderr, "ok: no errors")
	return exitcode.OK
}

// hostChecks runs, for validate, the checks a docker or podman deploy makes on
// this host before it starts anything, for each of those sections env.yaml
// has: dockerHostChecks and podmanHostChecks, and for a rootless podman unit on
// Linux the linger and subordinate-id probes, run through r. Each needs its
// platform's plan, so it runs only once the spec generates for that platform;
// until then gen.Validate's own errors are the ones to fix.
//
// envErrs are what env.yaml or the user running validate got wrong (the
// rootless rule, the quadlet directory), which is a usage error like any other
// validate error; errs are a host that is not ready, a failure.
func hostChecks(req gen.Request, e *spec.Env, res gen.Resolver, r gdurunner.Runner, h hostFacts) (envErrs, errs, warns []gen.Issue) {
	issue := func(msg string) gen.Issue { return gen.Issue{File: defaultEnvFile, Msg: msg} }
	if e.Docker != nil {
		if plan, perrs, _ := gen.GenerateDocker(req, res); len(perrs) == 0 {
			herrs, hwarns := dockerHostChecks(plan)
			for _, err := range herrs {
				errs = append(errs, issue(err.Error()))
			}
			for _, w := range hwarns {
				warns = append(warns, issue(w))
			}
		}
	}
	if e.Podman != nil {
		sc, serr := runner.ResolveQuadletScope(h.scope, e.Podman.Rootful)
		plan, perrs, _ := gen.GeneratePodman(req, res)
		switch {
		case serr != nil && exitcode.IsUsage(serr):
			envErrs = append(envErrs, issue(serr.Error()))
		case serr != nil:
			errs = append(errs, issue(serr.Error()))
		case len(perrs) == 0:
			for _, w := range podmanHostChecks(plan, sc) {
				warns = append(warns, issue(w))
			}
			if sc.UserMode && h.scope.Linux {
				for _, err := range rootlessHostErrors(r, e.Podman, plan.RunAs, sc, h) {
					errs = append(errs, issue(err.Error()))
				}
			}
			// validate takes no --allow-command, so a podman.command that needs an
			// approval is not probed here; podmanLiveChecks warns that it could not
			// check, as it does for any probe that cannot run.
			var noApprovals execguard.Approvals
			lerrs, lwarns := podmanLiveChecks(r, e.Podman, e.ExtraHosts, sc, noApprovals)
			for _, err := range lerrs {
				errs = append(errs, issue(err.Error()))
			}
			for _, w := range lwarns {
				warns = append(warns, issue(w))
			}
		}
	}
	return envErrs, errs, warns
}

// runExamples writes the embedded starter env.yaml + workflows to dir (default
// the current directory).
func runExamples(args []string) int {
	fs := verbFlagSet("examples")
	force := fs.Bool("f", false, "overwrite existing files")
	fs.BoolVar(force, "force", false, "overwrite existing files")
	pos, err := collectFlagsAndDirs(fs, args)
	if err != nil {
		return flagExit("examples", err)
	}
	dir := "."
	if len(pos) > 0 {
		dir = pos[0]
	}
	written, skipped, werr := examples.Write(dir, *force)
	if werr != nil {
		return errExit(werr)
	}
	for _, p := range written {
		fmt.Fprintln(os.Stderr, "wrote:", p)
	}
	for _, p := range skipped {
		fmt.Fprintln(os.Stderr, "exists (use -f to overwrite):", p)
	}
	fmt.Fprintf(os.Stderr, "\n%d written, %d skipped in %q\n", len(written), len(skipped), dir)
	fmt.Fprintf(os.Stderr, "next: solmq-conn-util generate config -e %s\n", filepath.Join(dir, defaultEnvFile))
	return exitcode.OK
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
func downloadDeployedImage(fs *flag.FlagSet, envPath string) (string, error) {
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
		fmt.Fprintf(os.Stderr, "note: %s could not be read (%v), so the omit list cannot be checked against the image you deploy\n", envPath, err)
		return "", nil
	}
	return e.Image.Ref(), nil
}

func runDownload(args []string, download func(libs.Input) (libs.Report, error)) int {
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
		return flagExit("download", err)
	}

	if len(pos) == 0 {
		fmt.Fprintf(os.Stderr, "download: missing target (%s)\n\n", pipeList(targetNames("download")))
		fmt.Fprint(os.Stderr, verbUsage("download"))
		return exitcode.Usage
	}
	target := pos[0]
	if !contains(targetNames("download"), target) {
		fmt.Fprintf(os.Stderr, "download: unknown target %q (want %s)\n", target, wantList(targetNames("download")))
		return exitcode.Usage
	}

	setWords := targetSetNames("download", target)
	if len(pos) < 2 {
		fmt.Fprintf(os.Stderr, "download: missing set (%s)\n\n", pipeList(setWords))
		fmt.Fprint(os.Stderr, verbUsage("download"))
		return exitcode.Usage
	}
	setArg := pos[1]
	set, ok := downloadSets[setArg]
	if !ok {
		fmt.Fprintf(os.Stderr, "download: unknown set %q (want %s)\n", setArg, wantList(setWords))
		return exitcode.Usage
	}

	dir := "./libs"
	if len(pos) > 2 {
		dir = pos[2]
	}
	if len(pos) > 3 {
		fmt.Fprintf(os.Stderr, "download: unexpected argument %q\n", pos[3])
		return exitcode.Usage
	}

	deployedImage, ierr := downloadDeployedImage(fs, *envPath)
	if ierr != nil {
		return usageExit(ierr)
	}

	rep, derr := download(libs.Input{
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
		return errExit(derr)
	}
	return reportDownload(rep, dir)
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
func reportDownload(rep libs.Report, dir string) int {
	for _, p := range rep.Written {
		fmt.Fprintln(os.Stderr, "wrote:", p)
	}
	for _, p := range rep.Skipped {
		fmt.Fprintln(os.Stderr, "exists (use -f to overwrite):", p)
	}
	for _, f := range rep.Failed {
		fmt.Fprintf(os.Stderr, "failed: %s: %v\n", f.Name, f.Err)
	}
	for _, note := range rep.Omitted {
		fmt.Fprintln(os.Stderr, "omitted:", note)
	}
	for _, note := range rep.Fallback {
		fmt.Fprintln(os.Stderr, "guessed version:", note)
	}
	for _, note := range rep.Unverified {
		fmt.Fprintln(os.Stderr, "unverified:", note)
	}
	if rep.SeedChoice != "" {
		fmt.Fprintln(os.Stderr, "seed:", rep.SeedChoice)
	}
	if rep.OmitListProvenance != "" {
		line := "omit list: " + rep.OmitListProvenance
		if rep.OmitListRange != "" {
			line += " (built in; describes " + rep.OmitListRange + ")"
		}
		fmt.Fprintln(os.Stderr, line)
	}
	for _, w := range rep.OmitListWarnings {
		fmt.Fprintln(os.Stderr, "omit list warning:", w)
	}
	if rep.OmitListImageMismatch != "" {
		fmt.Fprintln(os.Stderr, "omit list warning:", rep.OmitListImageMismatch)
	}
	fmt.Fprintf(os.Stderr, "\n%d written, %d skipped, %d omitted, %d unverified, %d failed in %q\n",
		len(rep.Written), len(rep.Skipped), len(rep.Omitted), len(rep.Unverified), len(rep.Failed), dir)

	everythingOmitted := len(rep.Omitted) > 0 && len(rep.Written) == 0 && len(rep.Skipped) == 0 && len(rep.Failed) == 0
	if everythingOmitted {
		fmt.Fprintln(os.Stderr, "next: every resolved jar is already on the connector image, so nothing was downloaded; --include-provided downloads the full closure anyway (-f only overwrites a file already on disk, it never revives an omitted jar)")
	} else {
		next := fmt.Sprintf("next: point the docker/podman libs.dir or kubernetes libs: config key at %q", dir)
		if len(rep.Omitted) > 0 {
			next += "; the omitted jars are already on the connector image and need no copy"
		}
		fmt.Fprintln(os.Stderr, next)
	}
	if len(rep.Failed) > 0 {
		return exitcode.Failure
	}
	return exitcode.OK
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
func runAutoComplete(args []string) int {
	fs := verbFlagSet("auto-complete")
	pos, err := collectFlagsAndDirs(fs, args)
	if err != nil {
		return flagExit("auto-complete", err)
	}
	if len(pos) == 0 {
		fmt.Fprintf(os.Stderr, "auto-complete: missing shell (%s)\n\n", pipeList(targetNames("auto-complete")))
		fmt.Fprint(os.Stderr, verbUsage("auto-complete"))
		return exitcode.Usage
	}
	h, ok := completionShellRenderers[pos[0]]
	if !ok {
		fmt.Fprintf(os.Stderr, "auto-complete: unknown shell %q (want %s)\n", pos[0], wantList(targetNames("auto-complete")))
		return exitcode.Usage
	}
	return emit("", h())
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

// allowCommandValue implements flag.Value for a repeatable --allow-command: it
// only collects the raw values. approvalsFrom checks them all once the flags are
// parsed, through execguard.Approve, so a path, an unsafe character or a
// privilege-escalation wrapper is refused with the shared message.
type allowCommandValue struct{ vals *[]string }

func (allowCommandValue) String() string { return "" } // flag.Value needs a zero-value String; nothing to show before parsing

func (v allowCommandValue) Set(s string) error {
	*v.vals = append(*v.vals, s)
	return nil
}

// allowCommandFlag registers the repeatable --allow-command flag (deploy/remove,
// the lifecycle verbs, status, logs and cli -- runGenerate/runValidate never call
// this) and returns the accumulated raw values. The caller passes them to
// approvalsFrom after flag parsing.
func allowCommandFlag(fs *flag.FlagSet) *[]string {
	vals := &[]string{}
	fs.Var(allowCommandValue{vals}, "allow-command", "approve an extra command binary for this invocation (repeatable)")
	return vals
}

// approvalsFrom turns the raw --allow-command values into this run's approvals,
// once per run. A bad value is a usage error (exit 2) carrying the shared guard's
// message; the zero Approvals comes back with it.
func approvalsFrom(vals []string) (execguard.Approvals, error) {
	a, err := execguard.Approve("solmq-conn-util", vals)
	return a, exitcode.AsUsage(err)
}

// noPromptFlag registers the --no-prompt skip of remove and deploy.
//
// On remove it answers the teardown questions. On deploy it approves restarting
// or recreating a docker or podman service that is running and whose artifact or
// secrets changed (confirmRedeploy). Kubernetes asks nothing, so runAction refuses
// the flag there (exit 2) rather than accept one that does nothing.
func noPromptFlag(fs *flag.FlagSet) *bool {
	return fs.Bool("no-prompt", false, "approve without asking (remove: the teardown; deploy: restarting a changed service)")
}

// confirmRedeploy asks before a deploy restarts or recreates a service that is
// running, through the same prompter p and non-TTY refusal confirmRemove uses.
// "y"/"yes" proceeds; anything else, a blank line included, declines.
//
// what is the service and the reason it would restart, so a run pointed at the
// wrong env.yaml is caught here. With noPrompt it approves without asking; a
// non-TTY with no flag is an error naming --no-prompt, exit 1.
func confirmRedeploy(p *confirm.Prompter, noPrompt bool, what string) (bool, error) {
	return p.Gate(noPrompt, confirm.Lenient,
		fmt.Sprintf("deploy: %s -- continue? [y/N] ", what), "the redeploy")
}

// redeployCancelled is what a declined redeploy says: the host is exactly as it
// was, so the next deploy asks again.
func redeployCancelled() int {
	fmt.Fprintln(os.Stderr, "deploy: cancelled; nothing changed")
	return exitcode.OK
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
	return p.Gate(false, confirm.Lenient,
		fmt.Sprintf("remove %s: this tears down %s -- continue? [y/N] ", platform, what), "the teardown")
}

// removeTarget describes what remove is about to destroy on the resolved
// platform, for the confirmation prompt. It names the identifier that tells one
// deployment from another -- the namespace on kubernetes, the container name on
// docker/podman -- rather than just the platform, which the operator already
// typed.
//
// The section is present because resolvePlatform demanded it (requireSection is
// true for deploy/remove), so the nil branches are guards, not expected paths.
func removeTarget(platform string, e *spec.Env) string {
	switch platform {
	case validate.PlatformKubernetes:
		if e == nil || e.Kubernetes == nil {
			return "the kubernetes deployment"
		}
		d := e.Kubernetes.Deployment
		if d.Namespace == "" {
			return fmt.Sprintf("deployment %s in the current namespace", d.Name)
		}
		return fmt.Sprintf("deployment %s in namespace %s", d.Name, d.Namespace)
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

// loadEnv reads+parses env.yaml, scans workflows.dir (resolved relative to the
// env file) for the matching workflow files, and returns the request plus the
// parsed Env (for deploy commands) and the env file's directory (for path
// resolution).
func loadEnv(envPath string) (gen.Request, *spec.Env, string, error) {
	data, err := os.ReadFile(envPath)
	if err != nil {
		return gen.Request{}, nil, "", fmt.Errorf("reading %s: %w", envPath, err)
	}
	e, err := spec.ParseEnv(data)
	if err != nil {
		return gen.Request{}, nil, "", err
	}
	// envDir is grounded absolutely, not left as the operator spelled -e. It is
	// what every host path in a generated artifact resolves against (Resolver.Abs
	// -> absPath), and those land in a podman quadlet Volume= (libs.dir, the one
	// host path a unit names) or a compose volumes: entry. `-e env.yaml` would
	// otherwise give envDir "." and emit `Volume=libs:...`, which systemd cannot
	// resolve -- it runs the unit with no useful cwd -- and which podman reads as a
	// NAMED VOLUME when the source has no ./ or / prefix, silently mounting an
	// empty volume over the libs directory instead of failing. It is also where
	// deploy reads the tls.stores files from (Resolver.ReadFile).
	//
	// Abs only fails when the process has no working directory, which is also when
	// the relative form would be meaningless; keep the raw dir in that case rather
	// than substituting a wrong one.
	envDir := filepath.Dir(envPath)
	absEnv, err := filepath.Abs(envPath)
	if err == nil {
		envDir = filepath.Dir(absEnv)
	}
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
	return gen.Resolver{Env: os.LookupEnv, ReadFile: fileReader(envDir), Abs: absResolver(envDir)}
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

func emit(out, content string) int {
	if out == "" {
		fmt.Print(content)
		return exitcode.OK
	}
	if err := os.WriteFile(out, []byte(content), 0o600); err != nil {
		return errExit(err)
	}
	return exitcode.OK
}

// report prints a deployer's combined output and a final ok/error line.
func report(action, platform, out string, err error) int {
	if s := strings.TrimSpace(out); s != "" {
		fmt.Fprintln(os.Stderr, s)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %s %s failed: %v\n", action, platform, err)
		return exitcode.Code(err)
	}
	fmt.Fprintf(os.Stderr, "ok: %s %s\n", action, platform)
	return exitcode.OK
}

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
func warnIfPVUnchanged(action, out string) {
	if action != runner.ActionDeploy {
		return
	}
	for _, ln := range strings.Split(out, "\n") {
		ln = strings.TrimSpace(ln)
		if strings.HasPrefix(ln, "persistentvolume/") && strings.HasSuffix(ln, " configured") {
			fmt.Fprintf(os.Stderr, "warning: %s already existed; a PersistentVolume's capacity and nfs server/path cannot be changed by re-applying it, so any change to libs.pvc.create is not in effect. Delete the volume and deploy again to change them\n", strings.TrimSuffix(ln, " configured"))
		}
	}
}

// errExit reports an error and returns its exit code: 1 for something that ran
// and failed, or that the live system refused, unless the error was marked with
// exitcode.Usagef or exitcode.AsUsage where it was made, which makes it 2. An
// error that is about what the tool was given -- argv, the env file, the files and
// variables it names, the platform it selects -- is marked, or goes through
// usageExit.
func errExit(err error) int {
	fmt.Fprintln(os.Stderr, "error:", err)
	return exitcode.Code(err)
}

// usageExit prints err exactly as errExit does and exits 2: the tool refused
// before acting because of what it was given.
func usageExit(err error) int {
	fmt.Fprintln(os.Stderr, "error:", err)
	return exitcode.Usage
}

// failFast reports the first issue gen found in what the env file and workflows
// describe, before anything ran, so it exits 2.
func failFast(errs []gen.Issue) int {
	fmt.Fprintln(os.Stderr, "error:", errs[0].String())
	return exitcode.Usage
}

// failAll reports every error, one per line, and exits non-zero.
func failAll(errs []error) int {
	for _, err := range errs {
		fmt.Fprintln(os.Stderr, "error:", err)
	}
	return exitcode.Failure
}

func printWarnings(warns []gen.Issue) {
	for _, w := range warns {
		fmt.Fprintln(os.Stderr, "warning:", w.String())
	}
}

// usage prints the top-level summary. The stream is the caller's statement of
// intent: stdout when help was asked for (help, -h, --help -- pipeable, exit
// 0), stderr when it is the side effect of a usage mistake (exit 2).
func usage(w *os.File) {
	fmt.Fprint(w, usageText())
}
