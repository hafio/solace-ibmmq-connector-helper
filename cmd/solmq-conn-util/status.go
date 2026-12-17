package main

// The status verb. It answers two different questions about the same
// instances, which is why it takes a target word rather than a pile of flags:
//
//   - container: what the engine knows -- state, restarts, age, image, and
//     under --details the node, resource use, digest, and referenced objects.
//     Collected from outside, through read-only kubectl/docker/podman queries.
//   - application: what the connector knows about itself -- leader election,
//     health, workflows, and under --details its version, JVM, config and heap.
//     Collected from inside, by running the generated script in the container.
//   - all: both, container first, since a container that is not running is why
//     the application half is missing.
//
// The engine queries are deliberately one call for many instances (`get pods`
// for a whole deployment, `inspect a b c`), so the cost of a status run barely
// grows with the number of instances. Only the sampling calls under --details
// (kubectl top, docker stats) and the in-container script exec are per-run or
// per-instance costs beyond that. The exec is one per instance, checking for
// the script and running it together, and several run at once (see
// app.statusWorkers), so its wall time is the slowest instance's rather than
// the sum of all of them.
//
// Every fact collected here lands in an internal/statusreport model and is
// rendered from it, so the table view and --output json can never disagree.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hafio/go-deploy-utility/confirm"
	"github.com/hafio/go-deploy-utility/containercli"
	"github.com/hafio/go-deploy-utility/exitcode"
	"github.com/hafio/go-deploy-utility/kube"
	"github.com/hafio/go-deploy-utility/output"
	gdurunner "github.com/hafio/go-deploy-utility/runner"
	"github.com/hafio/go-deploy-utility/systemd"
	gduwatch "github.com/hafio/go-deploy-utility/watch"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/gen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/runner"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusreport"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusscript"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/validate"
)

// The status target words. They are the modeled cliTarget names in commands.go;
// these constants are what the parsed word is compared against, so a rename
// there without one here fails TestStatusTargetsMatchModel rather than
// silently accepting a word no view implements.
const (
	statusTargetContainer   = "container"
	statusTargetApplication = "application"
	statusTargetAll         = "all"
)

// Output kinds for --output.
const (
	outputTable = "table"
	outputJSON  = "json"
)

// Watch interval bounds, in whole seconds, taken from the shared watch package so
// the flag and the loop agree on what is allowed. The default is the only
// documented value; see watchFlag for why an override exists but is not
// advertised.
const (
	watchDefaultSeconds = int(gduwatch.DefaultInterval / time.Second)
	watchMinSeconds     = int(gduwatch.MinInterval / time.Second)
	watchMaxSeconds     = int(gduwatch.MaxInterval / time.Second)
)

// repeatableName implements flag.Value for a repeatable, free-form name flag
// (--pod, --container): it only collects raw values here, since the platform
// (and therefore which flag applies) is not known until after parsing;
// actStatus validates each one against validate.SafeToken before it reaches
// an argv.
type repeatableName struct{ vals *[]string }

func (repeatableName) String() string { return "" } // flag.Value needs a zero-value String; nothing to show before parsing

func (v repeatableName) Set(s string) error {
	*v.vals = append(*v.vals, s)
	return nil
}

// watchFlag is --watch/-w: a flag that is boolean in every documented sense
// (bare -w re-renders every watchDefaultSeconds) but also accepts an interval
// as -w=<seconds>. IsBoolFlag is what makes the bare spelling legal, since Go's
// flag package otherwise demands a value for any flag.Value.
//
// The =<seconds> form is intentionally left out of the help text, the modeled
// flag meaning, docs/commands.md, the user guide, and the completion scripts:
// it exists for tightening the loop while working on the report, not as a knob
// operators are meant to tune, and one documented interval keeps the output's
// header line honest. This comment is the record of that being deliberate
// rather than an omission -- do not "fix" the docs by adding it.
type watchFlag struct {
	on       bool
	interval time.Duration
}

func (w *watchFlag) IsBoolFlag() bool { return true }

func (w *watchFlag) String() string { return "" }

func (w *watchFlag) Set(s string) error {
	switch s {
	case "true":
		w.on, w.interval = true, gduwatch.DefaultInterval
		return nil
	case "false":
		w.on = false
		return nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return fmt.Errorf("--watch takes no value (or a whole number of seconds), got %q", s)
	}
	if n < watchMinSeconds || n > watchMaxSeconds {
		return fmt.Errorf("--watch interval %d must be %d-%d seconds", n, watchMinSeconds, watchMaxSeconds)
	}
	w.on, w.interval = true, time.Duration(n)*time.Second
	return nil
}

// statusOpts is one parsed status invocation: the operator's whole intent,
// separated from how it was spelled, so actStatus and the collectors take a
// value rather than a dozen positional arguments.
type statusOpts struct {
	view    statusreport.View
	level   statusreport.Level
	json    bool
	watch   watchFlag
	verbose bool

	envPath  string
	install  bool
	platform string
	pods     []string
	conts    []string
	ns       string
	port     int
	user     string
	all      bool
	raw      bool

	// now is the clock ages are measured against, injected here rather than
	// read inside the collectors so a test can pin it.
	now time.Time
}

// runStatus parses status's target word and flags and hands them to actStatus.
func runStatus(args []string, a app) int {
	fs := verbFlagSet("status")
	env := envFlag(fs)
	install := fs.Bool("install", false, "install the status script on every target without prompting")
	raw := fs.Bool("raw", false, "print the health document of each instance in full")
	platform := platformFlag(fs)
	var pods, containers []string
	fs.Var(repeatableName{&pods}, "pod", "limit checks to this kubernetes pod name (repeatable)")
	fs.Var(repeatableName{&containers}, "container", "limit checks to this docker/podman container name (repeatable)")
	namespace := fs.String("namespace", "", "kubernetes namespace to query")
	port := fs.Int("management-port", 0, "actuator management port to reach inside each target")
	user := fs.String("user", "", "actuator account the status script authenticates as (default "+spec.StatusUserName+")")
	const detailsUsage = "add the enrichment lines: node, resource use, digest and components; app version, java, config and heap"
	details := fs.Bool("details", false, detailsUsage)
	fs.BoolVar(details, "d", false, detailsUsage)
	all := fs.Bool("all", false, "report every connector instance on the platform, found by the label this tool stamps, a name part or the image name, instead of the ones env.yaml describes")
	output := fs.String("output", outputTable, "output format: table or json")
	var watch watchFlag
	// Not a const: the default interval is a number, and the usage text names it
	// so the two can never disagree.
	watchUsage := fmt.Sprintf("re-render the report every %ds until interrupted", watchDefaultSeconds)
	fs.Var(&watch, "watch", watchUsage)
	fs.Var(&watch, "w", watchUsage)
	const verboseUsage = "print one line per collection step, with its elapsed time, instead of the spinner"
	verbose := fs.Bool("verbose", false, verboseUsage)
	fs.BoolVar(verbose, "v", false, verboseUsage)

	pos, err := collectFlagsAndDirs(fs, args)
	if err != nil {
		return a.flagExit("status", err)
	}

	view, code := statusView(pos, a)
	if code != 0 {
		return code
	}

	opts := statusOpts{
		view: view, json: *output == outputJSON, watch: watch, verbose: *verbose,
		envPath: *env, install: *install, platform: *platform,
		pods: pods, conts: containers, ns: *namespace, port: *port,
		user: *user, all: *all, raw: *raw,
		now: time.Now(),
	}
	if *details {
		opts.level = statusreport.LevelDetails
	}
	if code := checkStatusFlags(opts, *output, a); code != 0 {
		return code
	}
	return actStatus(opts, a)
}

// statusView resolves the target word into a view. The word is required: the
// two views answer different questions and neither is a safe guess, so a bare
// `status` prints the verb's own usage and exits 2 rather than picking one --
// the same shape `download` uses for its missing target word.
func statusView(pos []string, a app) (statusreport.View, int) {
	if len(pos) == 0 {
		code := statusUsage(a, "missing target (%s)", pipeList(targetNames("status")))
		fmt.Fprint(a.errw(), verbUsage("status"))
		return 0, code
	}
	if len(pos) > 1 {
		return 0, statusUsage(a, "unexpected argument %q", pos[1])
	}
	switch resolveTarget("status", pos[0]) {
	case statusTargetContainer:
		return statusreport.ViewContainer, exitcode.OK
	case statusTargetApplication:
		return statusreport.ViewApplication, exitcode.OK
	case statusTargetAll:
		return statusreport.ViewAll, exitcode.OK
	}
	return 0, statusUsage(a, "unknown target %q (want %s)", pos[0], wantList(targetNames("status")))
}

// statusUsage prints the closing line of a status that was refused for what it was given and
// returns exit 2. Nothing has run, so the line names the command alone.
func statusUsage(a app, format string, args ...any) int {
	return a.finish("status", exitcode.Usagef(format, args...))
}

// checkStatusFlags rejects the combinations that cannot mean anything, loudly
// and before any query runs. A flag that would simply be ignored is the kind of
// silent surprise this tool refuses elsewhere too: an operator who typed
// --install on the container view expects it to do something.
func checkStatusFlags(o statusOpts, output string, a app) int {
	switch output {
	case outputTable, outputJSON:
	default:
		return statusUsage(a, "unknown --output %q (want %s)", output, wantList([]string{outputTable, outputJSON}))
	}
	if o.json && o.watch.on {
		// A redraw loop emitting a document per tick is neither a stream a parser
		// can read nor a screen a human can, so the two are refused together
		// rather than one silently winning.
		return statusUsage(a, "--output json cannot be combined with --watch")
	}
	if o.all && (len(o.pods) > 0 || len(o.conts) > 0) {
		return statusUsage(a, "--all searches for every instance by label, name and image, so it cannot be combined with --pod/--container")
	}
	if o.view == statusreport.ViewContainer {
		// These three only steer the in-container script, which the container
		// view never runs.
		for _, f := range []struct {
			set  bool
			name string
		}{
			{o.install, "--install"},
			{o.raw, rawFlagName},
			{o.user != "", "--user"},
			{o.port != 0, "--management-port"},
		} {
			if f.set {
				return statusUsage(a, "%s applies to the %s and %s views, which run the in-container script; %s does not",
					f.name, statusTargetApplication, statusTargetAll, statusTargetContainer)
			}
		}
	}
	if o.verbose && o.watch.on {
		// A flag with no effect is a usage error, like the pairs above: the redraw
		// owns the screen, so step lines would scroll under a report that is cleared
		// and rewritten every tick, and --verbose would do nothing.
		return statusUsage(a, "%s prints no steps under %s -- the redraw owns the screen", verboseFlagName, watchFlagName)
	}
	return exitcode.OK
}

// actStatus resolves the platform and its targets and renders the report, once
// or on a watch loop. Everything that can fail the whole run -- an unreadable
// env.yaml, an unsafe name, a platform that cannot be resolved, a failed
// preflight -- fails here, before any instance is queried.
func actStatus(o statusOpts, a app) int {
	sess, serr := resolveInstanceSession(instanceRequest{
		verb:     verbStatus,
		envPath:  o.envPath,
		platform: o.platform,
		ns:       o.ns,
		pods:     o.pods,
		conts:    o.conts,
		all:      o.all,
	}, a)
	if serr != nil {
		return a.finish("status", exitcode.AsUsage(serr))
	}
	o.ns = sess.ns
	what := "status " + sess.platform

	if o.user == "" {
		o.user = spec.StatusUserName
	}
	// Stricter than the other flags: the account name is also spliced into a
	// sed address inside the generated script, where a '/' or a regex
	// metacharacter would break the password lookup rather than fail loudly.
	if !validate.SafeActuatorUser(o.user) {
		return a.finish(what, exitcode.Usagef("--user %q is not a usable account name (%s)", o.user, validate.SafeActuatorUserReason))
	}

	if o.port == 0 {
		o.port = sess.env.Defaults.EffectiveManagementPort()
	}
	if o.port < 1 || o.port > 65535 {
		return a.finish(what, exitcode.Usagef("--management-port %d must be 1-65535", o.port))
	}

	// Progress starts here rather than in the collector, because the first thing
	// an operator waits on is the preflight probe below -- up to a few seconds of
	// dead air before anything else has run. Deferred stop, so no error return
	// between here and the report can leave a spinner on screen.
	prog := newProgress(o, a.errw(), a)
	defer prog.stop()

	// Reuse the read-only engine probe before touching anything, same as
	// deploy/remove. Kubernetes asks nothing up front: status reads what it is
	// allowed to read and reports what it is refused, so a view-only operator is
	// never turned away by a question, and the step is announced only where a call
	// stands behind it.
	if sess.platform != validate.PlatformKubernetes {
		prog.step("preflight")
	}
	if code, ok := a.preflightRead(runner.ActionStatus, sess.platform, sess.kube, sess.cont); !ok {
		return code
	}

	// An index is resolved to a real name here, once, so every query below sees
	// only names. It costs one extra enumeration and only when an index was
	// actually typed -- resolveIndexes returns the names untouched otherwise,
	// which is why the step is announced on that same condition rather than on a
	// name having been given: a step naming a call that is never made is worse
	// than no step.
	if anyIndex(o.pods) || anyIndex(o.conts) {
		prog.step("resolve instance names")
	}
	pods, perr := resolveIndexes(sess, o.pods, o.all)
	if perr != nil {
		return a.finish(what, perr)
	}
	conts, cerr := resolveIndexes(sess, o.conts, o.all)
	if cerr != nil {
		return a.finish(what, cerr)
	}
	o.pods, o.conts = pods, conts

	c := &statusCollector{opts: o, platform: sess.platform, env: sess.env, kube: sess.kube, cont: sess.cont, r: a.r, prog: prog, host: a.host, prompter: a.prompter, workers: a.statusWorkers, now: a.now, what: what, stderr: a.errw}
	if o.watch.on {
		// Ctrl-C ends the watch with success; the context is how the loop hears it.
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		return watchStatus(ctx, o, c, watchIO{redraw: gduwatch.CanRedraw(os.Stdout), out: a.outw()})
	}
	return c.renderOnce(a.outw())
}

// ---- collection --------------------------------------------------------------

// statusCollector holds everything one status run needs, so a watch tick can
// re-collect without re-resolving the platform, re-validating names, or
// re-running the preflight probe -- none of which can change between ticks.
type statusCollector struct {
	opts     statusOpts
	platform string
	env      *spec.Env
	// kube and cont are the session's clients (writers discarded); r is the run's
	// Runner, which the podman restart count builds its systemd client on.
	kube *kube.Client
	cont *containercli.Client
	r    gdurunner.Runner
	// host, prompter and workers are the run's: the host facts the podman restart
	// count reads, the one prompter the install question goes through and how
	// many instances the status script runs on at once.
	host     hostFacts
	prompter *confirm.Prompter
	workers  int
	// now is the clock each status script call is timed with: app.now.
	now func() time.Time

	// what names the command in a closing line, "status <platform>"; stderr is the app's
	// writer, read at call time, which the watch loop's warnings and a failed run print through
	// (nil discards).
	what   string
	stderr func() io.Writer

	// prog names the step each slow call is on while the operator waits. Built
	// once in actStatus, since the first step is the preflight probe that runs
	// before this collector exists.
	prog *progress

	// promptedInstall records that the one install confirmation this run is
	// allowed has already been asked. A watch loop must not re-prompt on every
	// tick: the answer cannot change, and a prompt would block the redraw.
	promptedInstall bool
}

// wantsContainerFacts reports whether the operator asked for the engine's half
// of the report. The basic engine read happens either way -- the application
// view needs it to name each instance and to have something to say when the
// script cannot be run -- but the workload summary and the enrichment queries
// are collected only when something is going to render them.
func (c *statusCollector) wantsContainerFacts() bool {
	return c.opts.view != statusreport.ViewApplication
}

// session re-presents what actStatus already resolved in the shape the shared
// discovery helpers take, so status and logs ask them the same question.
func (c *statusCollector) session() instanceSession {
	return instanceSession{env: c.env, platform: c.platform, ns: c.opts.ns, host: c.host, kube: c.kube, cont: c.cont}
}

// collect gathers the whole report. What the exit code is about is in the report as rows
// tagged [fail] (statusreport.Build), never which instance is active and never whether an
// engine query degraded (that is a warn row).
func (c *statusCollector) collect() (statusreport.Report, error) {
	// The last step ends here rather than in renderOnce, so the live line is
	// erased before the report's first byte reaches the terminal -- on every path
	// out, including a collection error.
	defer c.prog.stop()

	rep := statusreport.Report{Platform: c.platform, Namespace: c.opts.ns}
	var err error
	switch c.platform {
	case validate.PlatformKubernetes:
		err = c.collectKubernetes(&rep)
	case validate.PlatformDocker, validate.PlatformPodman:
		err = c.collectEngine(&rep)
	default:
		err = fmt.Errorf("unknown platform %q", c.platform)
	}
	if err != nil {
		return rep, err
	}
	statusreport.SortInstances(rep.Instances)
	c.compareImage(&rep)
	c.compareProject(&rep)

	if c.opts.view != statusreport.ViewContainer {
		c.collectApplication(&rep)
		c.keepHealthDocuments(&rep)
	}
	return rep, nil
}

// keepHealthDocuments keeps each instance's raw health document only under
// --raw, where it is the point of the run, and says so against an instance
// that sent none: its script predates the document, or its health endpoint
// answered nothing. Without --raw the document is dropped, so the report and
// its JSON stay the size they always were.
func (c *statusCollector) keepHealthDocuments(rep *statusreport.Report) {
	for i := range rep.Instances {
		app := rep.Instances[i].Application
		if app == nil {
			continue
		}
		if !c.opts.raw {
			app.HealthDocument = nil
			continue
		}
		if app.HealthDocument == nil {
			app.Notes = append(app.Notes, fmt.Sprintf(
				"no health document from this instance: its status script predates %s, or its health endpoint answered nothing; redeploy and restart it with this release", rawFlagName))
		}
	}
}

// collectKubernetes reads every pod's facts, and the workload above them, in
// as few calls as the CLI allows: one `get pods` answers discovery and the
// whole container view together (after the one call that names the deployment's
// pods, which is by name and never by selector).
func (c *statusCollector) collectKubernetes(rep *statusreport.Report) error {
	o := c.opts
	c.prog.step("list pods")
	doc, group, notes, derr := kubePods(c.session(), o.pods, o.all)
	rep.Notes = append(rep.Notes, notes...)
	if derr != nil {
		return derr
	}
	rep.Group = group
	insts, perr := statusreport.ParsePods(doc, o.now)
	if perr != nil {
		return fmt.Errorf("reading the pod list: %w", perr)
	}
	if len(insts) == 0 {
		return noPodsFound(group, o.ns, o.all)
	}
	// Alphabetical, so the row an operator counts to is the one --pod <index>
	// selects. kubectl usually returns this order already; docker and podman do
	// not, and the two verbs have to agree.
	sortInstances(insts)
	rep.Instances = insts

	// The workload summary is the deployment and service this tool created; a
	// cluster-wide search has no single one, and an instance this tool never
	// deployed may have neither. Both reads are best-effort: a note, never a
	// failure, since the per-pod facts above are the report.
	if c.wantsContainerFacts() && !o.all && c.env != nil && c.env.Kubernetes != nil {
		name := c.env.Kubernetes.Name
		get := kube.GetOptions{Namespace: o.ns, Output: "json"}
		c.prog.step("read deployment %s", name)
		if doc, _, derr := c.kube.Get(bg(), get, "deployment", name); derr != nil {
			rep.Notes = append(rep.Notes, fmt.Sprintf("could not read deployment %s: %v", name, derr))
		} else if w, werr := statusreport.ParseDeployment(string(doc)); werr == nil {
			rep.Workload = w
		}
		if c.env.Kubernetes.HasService() {
			c.prog.step("read service %s", name)
			if doc, _, serr := c.kube.Get(bg(), get, "service", name); serr == nil {
				rep.Workload, _ = statusreport.MergeService(rep.Workload, string(doc))
			}
		}
	}

	if o.level != statusreport.LevelDetails || !c.wantsContainerFacts() {
		return nil
	}
	c.prog.step("sample resource use")
	c.sampleTop(rep)
	c.checkComponents(rep)
	return nil
}

// sampleTop reads the CPU and memory of the found pods, one kube.Client.Top call per
// namespace they are in (one for a single namespace, one per namespace under --all).
// The metrics API is an optional cluster add-on, so its absence is a note against the
// resource lines rather than a failed run, and a namespace whose read fails is a note
// of its own.
func (c *statusCollector) sampleTop(rep *statusreport.Report) {
	var order []string
	byNS := map[string][]string{}
	for _, inst := range rep.Instances {
		ns := inst.Namespace
		if ns == "" {
			ns = c.opts.ns
		}
		if _, ok := byNS[ns]; !ok {
			order = append(order, ns)
		}
		byNS[ns] = append(byNS[ns], inst.Name)
	}
	for _, ns := range order {
		rows, _, err := c.kube.Top(bg(), ns, byNS[ns]...)
		if err == nil {
			statusreport.ApplyTop(rep.Instances, ns, rows)
			continue
		}
		if errors.Is(err, gdurunner.ErrUnsupported) {
			rep.Notes = append(rep.Notes, "no resource usage: the cluster has no metrics API; install metrics-server, or drop --details")
			return
		}
		rep.Notes = append(rep.Notes, fmt.Sprintf("no resource usage in namespace %q: %v; install metrics-server, or drop --details", ns, err))
	}
}

// checkComponents fills in whether each object a pod references actually
// exists. Deduplicated across instances first: every pod of one deployment
// references the same configmap and secrets, and asking once per pod would
// multiply the calls by the replica count for the same answer.
func (c *statusCollector) checkComponents(rep *statusreport.Report) {
	type key struct{ ns, kind, name string }
	seen := map[key]statusreport.Component{}
	for i := range rep.Instances {
		inst := &rep.Instances[i]
		if inst.Container == nil {
			continue
		}
		for j := range inst.Container.Components {
			comp := &inst.Container.Components[j]
			k := key{inst.Namespace, comp.Kind, comp.Name}
			if cached, ok := seen[k]; ok {
				comp.Status = cached.Status
				continue
			}
			if !validate.SafeToken(comp.Name) {
				// The name came back from the cluster rather than from the
				// operator; one that could not go into an argv is skipped and
				// said so, never passed on.
				comp.Status = "unchecked"
				seen[k] = *comp
				continue
			}
			c.prog.step("check %s %s", comp.Kind, comp.Name)
			comp.Status = c.componentStatus(inst.Namespace, comp.Kind, comp.Name)
			seen[k] = *comp
		}
	}
}

// componentStatus is whether one object a pod references exists, and the one word
// worth showing about it. A Secret is read only as a name (Get with Output name and
// IgnoreNotFound: an empty answer is absent), never as JSON, so no value is ever
// asked for; every other kind is read as JSON for its phase. Anything that cannot be
// read counts as MISSING, as it always has.
func (c *statusCollector) componentStatus(ns, kind, name string) string {
	if kind == "secret" {
		out, _, err := c.kube.Get(bg(), kube.GetOptions{Namespace: ns, Output: "name", IgnoreNotFound: true}, kind, name)
		if err != nil || strings.TrimSpace(string(out)) == "" {
			return "MISSING"
		}
		return "present"
	}
	doc, _, err := c.kube.Get(bg(), kube.GetOptions{Namespace: ns, Output: "json"}, kind, name)
	if err != nil {
		return "MISSING"
	}
	if ok, status := statusreport.ObjectExists(string(doc)); ok {
		return status
	}
	return "MISSING"
}

// collectEngine reads every container's facts on docker or podman: one inspect
// for all targets, which also carries the compose project label, plus the
// digest and (on podman) the systemd restart count.
func (c *statusCollector) collectEngine(rep *statusreport.Report) error {
	o := c.opts
	if o.all {
		// Only --all enumerates: without it the names come from env.yaml and no
		// call is made, so announcing a step would name a wait that never happens.
		c.prog.step("list containers")
	}
	names, notes, nerr := engineNames(c.session(), o.conts, o.all)
	rep.Notes = append(rep.Notes, notes...)
	if nerr != nil {
		return nerr
	}

	c.prog.step("inspect containers")
	cs, _, err := c.cont.Inspect(bg(), names...)
	if err != nil {
		if !errors.Is(err, gdurunner.ErrPartial) {
			return fmt.Errorf("inspecting %s: %w", strings.Join(names, ", "), err)
		}
		// Some of several named containers are not there: the ones that are still
		// make a report, and the client's own words name the rest.
		rep.Notes = append(rep.Notes, err.Error())
	}
	insts := statusreport.InstancesFromInspect(cs, o.now)
	if len(insts) == 0 {
		return fmt.Errorf("the engine reported nothing for %s", strings.Join(names, ", "))
	}
	sortInstances(insts)
	rep.Instances = insts

	// The restart count is a basic column, so the truthful one has to be
	// collected at the basic level too -- one systemctl read per instance, on
	// podman only.
	c.applyPodmanRestarts(rep)

	if o.level != statusreport.LevelDetails || !c.wantsContainerFacts() {
		return nil
	}
	// The digest costs a second call here (docker and podman report it on the
	// image, not the container), so it belongs to the level that pays for
	// enrichment. On kubernetes it arrives free in the pod document either way.
	c.applyDigests(rep)
	c.prog.step("sample resource use")
	found := make([]string, 0, len(insts))
	for _, inst := range insts {
		found = append(found, inst.Name)
	}
	if rows, _, serr := c.cont.Stats(bg(), found...); serr != nil {
		rep.Notes = append(rep.Notes, fmt.Sprintf("no resource usage: %v", serr))
	} else {
		statusreport.ApplyStats(rep.Instances, rows)
	}
	return nil
}

// applyPodmanRestarts replaces the container's own restart counter with the one
// systemd keeps, which is the only truthful count under quadlet: a restart
// there recreates the container, so its own counter is always 0.
//
// When systemd gives no answer -- the quadlet scope cannot be resolved, the
// systemd client cannot be built or NRestarts fails -- the container's 0 would
// read as "never restarted", so the count of each of the deployment's own
// instances is left unknown. A container --all lists that env.yaml does not name
// is not the deployment's: it keeps the engine's count.
func (c *statusCollector) applyPodmanRestarts(rep *statusreport.Report) {
	if c.platform != validate.PlatformPodman {
		return
	}
	// podman.rootful is the one setting read from env.yaml, and status can run
	// with none (see loadStatusEnv), so an absent section is the rootless default.
	var sd *systemd.Client
	sc, err := runner.ResolveQuadletScope(c.host.scope, c.podmanRootful())
	if err == nil {
		var serr error
		if sd, serr = newSystemd(c.r, sc, nil); serr != nil {
			sd = nil
		}
	}
	for i := range rep.Instances {
		inst := &rep.Instances[i]
		if inst.Container == nil {
			continue
		}
		own := c.ownsInstance(inst.Name)
		if sd == nil {
			if own {
				inst.Container.Restarts = nil
			}
			continue
		}
		c.prog.step("read restart count %s %d/%d", inst.Name, i+1, len(rep.Instances))
		n, _, nerr := sd.NRestarts(bg(), gen.PodmanServiceName(inst.Name))
		if nerr != nil {
			if own {
				inst.Container.Restarts = nil
			}
			continue
		}
		inst.Container.Restarts = &n
		inst.Container.RestartSource = "systemd"
	}
}

// ownsInstance is whether a podman container belongs to the deployment: every
// container the operator addressed by default or by --container, and under --all
// only the one env.yaml names.
func (c *statusCollector) ownsInstance(name string) bool {
	if !c.opts.all {
		return true
	}
	return c.env != nil && c.env.Podman != nil && c.env.Podman.Name == name
}

// podmanRootful is env.yaml's podman.rootful, false (the rootless default) when
// there is no env.yaml or no podman section.
func (c *statusCollector) podmanRootful() bool {
	return c.env != nil && c.env.Podman != nil && c.env.Podman.Rootful
}

// applyDigests fills in the registry digest each instance is actually running,
// which docker and podman report on the image rather than on the container.
// One lookup per distinct image reference, not per instance.
func (c *statusCollector) applyDigests(rep *statusreport.Report) {
	digests := map[string]string{}
	for i := range rep.Instances {
		inst := &rep.Instances[i]
		if inst.Container == nil || inst.Container.Image == "" {
			continue
		}
		ref := inst.Container.Image
		d, ok := digests[ref]
		if !ok {
			if !validate.SafeToken(ref) {
				// Read back off the container, so it is re-checked here before it
				// could reach a command.
				digests[ref] = ""
				continue
			}
			c.prog.step("read image digest %s", ref)
			if img, _, err := c.cont.InspectImage(bg(), ref); err == nil {
				d = statusreport.ImageDigest(img)
			}
			digests[ref] = d
		}
		inst.Container.Digest = d
	}
}

// compareImage flags an instance whose running image is not the one env.yaml
// asks for -- the failed-rollout case, where a pod is still on the old tag and
// nothing else in the report would say so. Only ever set on a mismatch, so the
// line's presence is the finding.
func (c *statusCollector) compareImage(rep *statusreport.Report) {
	if c.env == nil || c.env.Image == nil {
		return
	}
	want := c.env.Image.Ref()
	if want == "" {
		return
	}
	mismatched := 0
	for i := range rep.Instances {
		inst := &rep.Instances[i]
		if inst.Container == nil {
			continue
		}
		if statusreport.ImageMismatch(inst.Container.Image, inst.Container.Digest, want) {
			inst.Container.ImageExpected = want
			mismatched++
		}
	}
	// The per-instance line above is only rendered by the details block, so at
	// the basic level the finding would otherwise be invisible -- and this is
	// the finding the comparison exists for. One note, only ever on a mismatch.
	if mismatched > 0 && c.opts.level != statusreport.LevelDetails {
		rep.Notes = append(rep.Notes, fmt.Sprintf(
			"%d of %d instance(s) are not running the image env.yaml configures (%s); run with %s for the per-instance detail",
			mismatched, len(rep.Instances), want, detailsFlagName))
	}
}

// compareProject flags containers labelled with a compose project other than the
// one env.yaml configures. That happens to every stack brought up before
// docker.projectName existed -- compose named those after the directory holding
// the compose file -- and to any stack whose projectName was edited since. It
// matters because `remove` runs `compose down` against the configured project, so
// it tears down nothing and reports success while the stack keeps running.
//
// Docker only: podman containers carry no compose label, and on kubernetes Group
// is the deployment rather than a project. An instance with no label at all is
// skipped -- that is a container compose never created, which is a different
// thing from one under the wrong project, and the likeliest false positive.
//
// Only ever appended on a mismatch, so the note's presence is the finding.
func (c *statusCollector) compareProject(rep *statusreport.Report) {
	if rep.Platform != validate.PlatformDocker || c.env == nil || c.env.Docker == nil {
		return
	}
	want := c.env.Docker.ProjectName
	if want == "" {
		return
	}
	// Instances are already sorted, so first-seen order is stable and no sort of
	// its own is needed here.
	seen := map[string]bool{}
	var others []string
	for _, inst := range rep.Instances {
		if inst.Group == "" || inst.Group == want || seen[inst.Group] {
			continue
		}
		seen[inst.Group] = true
		others = append(others, inst.Group)
	}
	if len(others) == 0 {
		return
	}
	rep.Notes = append(rep.Notes, fmt.Sprintf(
		"running under compose project %s, not the %q env.yaml configures; remove would not see this stack -- set docker.projectName to the running value, or tear it down by hand with %q",
		strings.Join(quoteAll(others), ", "), want,
		"docker compose -p "+others[0]+" down"))
}

// quoteAll quotes each project name for the compareProject note. The values are
// read back off a container's labels rather than authored here, so quoting keeps
// an odd one legible instead of letting it blend into the sentence around it.
func quoteAll(vals []string) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		out = append(out, strconv.Quote(v))
	}
	return out
}

// ---- the application half ----------------------------------------------------

// scriptResult is one instance's answer from runner.RunStatusScript: its
// report, or that the script is not there, or why the exec failed.
type scriptResult struct {
	out     string
	present bool
	err     error
}

// collectApplication runs the status script on each instance, filling in each
// instance's application block, or the reason it has none (Instance.Error, which
// the report prints as a fail row, or a skip row for a declined install).
//
// One exec per instance both checks for the script and runs it. Only the
// instances found without it cost more: the install confirmation is asked once
// for all of them, rather than once per instance, and each one installed is
// then run.
func (c *statusCollector) collectApplication(rep *statusreport.Report) {
	args := c.scriptArgs()
	every := make([]int, len(rep.Instances))
	for i := range every {
		every[i] = i
	}
	missing := c.applyScripts(rep, every, args)
	if len(missing) == 0 {
		return
	}
	installed := c.installScripts(rep, missing)
	stillMissing := c.applyScripts(rep, installed, args)
	// The install reported success but the run found nothing at the path: the
	// write landed somewhere else, or was undone. Said against the instance
	// rather than offered another install, which would only repeat itself.
	markMissing(rep, stillMissing, "the status script is still missing after the install")
}

// scriptArgs is what the script is run with: RawArg always, since every level
// judges each workflow's connections, and DetailsArg only at the details level,
// the one level that renders the lines it adds.
func (c *statusCollector) scriptArgs() []string {
	if c.opts.level == statusreport.LevelDetails {
		return []string{statusscript.DetailsArg, statusscript.RawArg}
	}
	return []string{statusscript.RawArg}
}

// applyScripts runs the script on the instances at idx and records each answer
// against its instance: the parsed report, or why the script could not run. It
// returns the instances the script was not found on, in report order.
//
// The script always exits 0 and puts its findings in the output, so an error
// here is the exec failing rather than a standby instance -- reported against
// that instance, so one unreachable instance does not hide the rest.
func (c *statusCollector) applyScripts(rep *statusreport.Report, idx []int, args []string) []int {
	var missing []int
	for n, res := range c.runScripts(rep, idx, args) {
		i := idx[n]
		inst := &rep.Instances[i]
		switch {
		case res.err != nil:
			inst.Error = fmt.Sprintf("could not run the status script: %v", res.err)
		case !res.present:
			missing = append(missing, i)
		default:
			// A workflow reads running once its bindings start, whatever its
			// connections are doing; the report judges it (statusreport.Build).
			inst.Application = statusreport.ParseApplication(res.out)
		}
	}
	return missing
}

// runScripts runs the status script on the instances at idx, up to
// c.workers at a time, and returns each answer at its position in
// idx. Positions rather than names: under --all two pods in different
// namespaces can share a name.
//
// Only this goroutine touches rep and the progress line. The workers are handed
// each name and namespace by value, take jobs in report order, and send back
// what they found with how long it took, which is also why one worker makes the
// calls in exactly report order.
func (c *statusCollector) runScripts(rep *statusreport.Report, idx []int, args []string) []scriptResult {
	results := make([]scriptResult, len(idx))
	if len(idx) == 0 {
		return results
	}
	type job struct {
		n   int
		ref instanceRef
	}
	type answer struct {
		n    int
		res  scriptResult
		took time.Duration
	}
	jobs := make(chan job, len(idx))
	for n, i := range idx {
		jobs <- job{n: n, ref: instanceRef{name: rep.Instances[i].Name, namespace: rep.Instances[i].Namespace}}
	}
	close(jobs)
	answers := make(chan answer, len(idx))

	c.prog.step("status script on %d instance(s)", len(idx))
	for w := 0; w < max(1, min(c.workers, len(idx))); w++ {
		go func() {
			for j := range jobs {
				start := c.now()
				// One capture per call: the workers run at once, and each needs the
				// text of its own exec.
				out := &capture{}
				text, present, err := runner.RunStatusScript(bg(), c.session().target(out, out, j.ref), out, statusscript.ContainerPath, args...)
				answers <- answer{n: j.n, res: scriptResult{out: text, present: present, err: err}, took: c.now().Sub(start)}
			}
		}()
	}
	// i/N counts answers as they arrive, which is what tells an operator under
	// --verbose that the batch is advancing rather than stuck on one exec.
	for done := 1; done <= len(idx); done++ {
		a := <-answers
		results[a.n] = a.res
		c.prog.done(a.took, "status script %s %d/%d", rep.Instances[idx[a.n]].Name, done, len(idx))
	}
	return results
}

// installScripts installs the status script on the missing instances, asking
// first unless --install was given, and returns the ones it installed. The
// question is asked at most once a run, so a watch loop does not block its
// redraw on the same question every tick. An instance left without it says why
// in Instance.Error: a fail row, or a skip row when the operator declined.
func (c *statusCollector) installScripts(rep *statusreport.Report, missing []int) []int {
	doInstall := c.opts.install
	if !doInstall && !c.promptedInstall {
		c.promptedInstall = true
		// Paused around the prompt: the question goes to stderr too (see
		// confirmInstall), so a spinner frame drawn under it would overwrite it.
		var answer bool
		var cerr error
		c.prog.pause(func() {
			answer, cerr = confirmInstall(c.prompter, instanceNames(rep, missing), c.opts.install)
		})
		if cerr != nil {
			// The prompt could not be asked at all (stdin is not a TTY). That
			// cannot be resolved for these instances, but the ones that already
			// carry the script are still worth reporting, so they are marked and
			// the run carries on rather than being abandoned.
			rep.Notes = append(rep.Notes, cerr.Error())
			markMissing(rep, missing, "the status script is not installed")
			return nil
		}
		doInstall = answer
	}
	script := statusscript.Render(c.opts.port, c.opts.user)
	var installed []int
	for n, i := range missing {
		inst := &rep.Instances[i]
		if !doInstall {
			inst.Error = "the status script is not installed, and the install prompt was declined"
			inst.Skipped = true
			continue
		}
		c.prog.step("install script %s %d/%d", inst.Name, n+1, len(missing))
		out := &capture{}
		ref := instanceRef{name: inst.Name, namespace: inst.Namespace}
		if err := runner.InstallScript(bg(), c.session().target(out, out, ref), statusscript.ContainerPath, script); err != nil {
			inst.Error = fmt.Sprintf("could not install the status script: %v", err)
			continue
		}
		installed = append(installed, i)
	}
	return installed
}

// markMissing records why each of the given instances has no application
// block, keeping the reason with the instance rather than on stderr where
// nothing explains it.
func markMissing(rep *statusreport.Report, idx []int, reason string) {
	for _, i := range idx {
		rep.Instances[i].Error = reason
	}
}

// instanceNames is the list of names the install prompt shows, in report order.
func instanceNames(rep *statusreport.Report, idx []int) []string {
	names := make([]string, 0, len(idx))
	for _, i := range idx {
		names = append(names, rep.Instances[i].Name)
	}
	return names
}

// confirmInstall asks once whether to install the status script on the listed
// missing instances (Prompter.Confirm: --install is what approves it without a
// question, and the way out when there is no terminal). "y"/"yes" (case-insensitive)
// installs; anything else, including a blank line, declines.
func confirmInstall(p *confirm.Prompter, missing []string, approved bool) (bool, error) {
	return p.Confirm(
		fmt.Sprintf("status script missing on %s -- install it now? [y/N] ", strings.Join(missing, ", ")),
		confirm.Lenient, approved, "the status script install", "pass --install")
}

// ---- rendering ---------------------------------------------------------------

// renderOnce collects and prints one report. A collection error that stopped
// the run (nothing to report on at all) is the closing line on stderr, with the exit
// code, the way every other verb reports a failure; anything the report itself can
// carry is already in it.
func (c *statusCollector) renderOnce(w io.Writer) int {
	rep, err := c.collect()
	if err != nil {
		return c.finish(err)
	}
	return c.emit(w, rep)
}

// errSink is the sink over stderr, built at each call from the writer the app handed in so a
// test that swaps os.Stderr is still heard. Nil when there is none, which discards.
func (c *statusCollector) errSink() *output.Sink {
	if c.stderr == nil {
		return nil
	}
	return output.New(c.stderr())
}

// finish prints the closing line of a run that could not report at all and returns the exit
// code of its error.
func (c *statusCollector) finish(err error) int {
	c.errSink().Result(c.what, err)
	return exitcode.Code(err)
}

// emit prints a collected report, as the rows or as the JSON document, and returns the exit
// code it stands for: 1 when a row failed (exitcode contract E3), else 0. The rows are
// counted in both forms; the JSON form prints none of them, since stdout stays one document
// whose bytes do not depend on the rows, and no summary.
func (c *statusCollector) emit(w io.Writer, rep statusreport.Report) int {
	var t output.Tally
	nodes := statusreport.Build(rep, c.opts.view, c.opts.level)
	if c.opts.json {
		doc, jerr := statusreport.JSON(rep)
		if jerr != nil {
			return c.finish(jerr)
		}
		quiet := output.New(nil).Counting(&t)
		printNodes(quiet, nodes)
		fmt.Fprint(w, doc)
		return exitcode.Code(quiet.Summary("status", &t))
	}
	sink := output.New(w).Counting(&t)
	printNodes(sink, nodes)
	return exitcode.Code(sink.Summary("status", &t))
}

// printNodes prints a built report on s: a section as a heading, a group as the heading of a
// sink two columns further in, the rows between two siblings on one key width, and a blank
// line between two sections. Every value goes through a sink method as an argument, never as
// a format, so what the engine or the script said cannot be read as one.
func printNodes(s *output.Sink, nodes []statusreport.Node) {
	width := 0
	for _, n := range nodes {
		if n.Kind == statusreport.NodeRow {
			width = max(width, utf8.RuneCountInString(n.Key))
		}
	}
	for i, n := range nodes {
		switch n.Kind {
		case statusreport.NodeSection:
			if i > 0 && nodes[i-1].Kind == statusreport.NodeSection {
				s.Line("")
			}
			s.Section(n.Title)
			printNodes(s, n.Nodes)
		case statusreport.NodeGroup:
			printNodes(s.Group(n.Title), n.Nodes)
		case statusreport.NodeRow:
			s.KVRowAt(n.Level, width, n.Key, n.Value)
		case statusreport.NodeTable:
			s.TaggedTable(n.Header, n.Rows)
		case statusreport.NodeLine:
			s.Line("%s", n.Text)
		case statusreport.NodeNote:
			printNote(s, n)
		}
	}
}

// printNote prints a sentence at its level through the matching method, which counts it.
func printNote(s *output.Sink, n statusreport.Node) {
	switch n.Level {
	case output.LevelOK:
		s.OK("%s", n.Text)
	case output.LevelWarn:
		s.Warn("%s", n.Text)
	case output.LevelFail:
		s.Fail("%s", n.Text)
	case output.LevelSkip:
		s.Skip("%s", n.Text)
	default:
		s.Info("%s", n.Text)
	}
}

// watchIO is where a watch loop writes and how it pauses, so a test can drive
// it without a terminal or a real clock.
type watchIO struct {
	// redraw clears the screen before each refresh; otherwise each refresh is
	// appended under a section line (a pipe or a file never sees an escape byte).
	redraw bool
	out    io.Writer

	// sleep pauses for d or until ctx is done; the shared watch.Sleep when nil.
	sleep func(ctx context.Context, d time.Duration) error
}

// watchTitle is what follows "Every <interval>: " in the redraw header: the verb,
// the view as the operator spelled it, and the flags that change what is shown.
func watchTitle(o statusOpts) string {
	title := "solmq-conn-util status"
	switch o.view {
	case statusreport.ViewContainer:
		title += " " + statusTargetContainer
	case statusreport.ViewApplication:
		title += " " + statusTargetApplication
	case statusreport.ViewAll:
		title += " " + statusTargetAll
	}
	if o.level == statusreport.LevelDetails {
		title += " " + detailsFlagName
	}
	if o.all {
		title += " " + allFlagName
	}
	return title
}

// watchStatus re-renders the report until ctx is done, on the shared refresh
// loop: a terminal is redrawn in place under a header naming the interval and
// the time, anything else gets a timestamped section line per refresh. The pause
// is taken after each refresh, so a slow collection never shortens it.
//
// Each refresh collects before it draws: gduwatch.LoopFrames hands the refresh
// a frame to render into and writes the clear-screen, the header and the frame
// in one go once the collection is complete, so the previous report stays on
// screen for the whole collection. A refresh that Ctrl-C cuts short draws
// nothing at all, leaving the last complete report in place.
//
// Ctrl-C (ctx done) exits 0: a watch that was ended on purpose did not fail. The
// exit code of an individual refresh is deliberately not carried out here --
// there is no single answer for a loop that ran for an hour -- though every frame
// ends with its own summary. A collection that fails is returned to the loop,
// which draws the header and then warns on stderr, naming the retry, so the
// clear cannot wipe the message.
func watchStatus(ctx context.Context, o statusOpts, c *statusCollector, wio watchIO) int {
	err := gduwatch.LoopFrames(ctx, gduwatch.Options{
		Every:  o.watch.interval,
		Title:  watchTitle(o),
		Redraw: wio.redraw,
		Out:    wio.out,
		Warn:   func(msg string) { c.errSink().Warn("%s", msg) },
		Sleep:  wio.sleep,
	}, func(t time.Time, frame io.Writer) error {
		c.opts.now = t
		rep, cerr := c.collect()
		if cerr != nil {
			return cerr
		}
		c.emit(frame, rep)
		return nil
	})
	if err != nil {
		return c.finish(err)
	}
	return exitcode.OK
}
