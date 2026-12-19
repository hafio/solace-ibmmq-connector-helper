package main

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/hafio/go-deploy-utility/containercli"
	"github.com/hafio/go-deploy-utility/exitcode"
	"github.com/hafio/go-deploy-utility/kube"
	"github.com/hafio/go-deploy-utility/rootless"
	gdurunner "github.com/hafio/go-deploy-utility/runner"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/runner"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusreport"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/validate"
)

// This file holds what every verb that reaches into running instances needs
// before it can query one: which platform, through which binary, in which
// namespace, and which pods or containers are meant. status and logs both ask
// exactly those questions, and they have to arrive at the same answers -- a
// debugging pair that disagreed about which pods it meant would be worse than
// either verb alone -- so the resolution lives here once instead of in each.

// The verbs that reach into running instances, as instanceRequest.verb spells
// them. They gate the wording of messages that name a flag, since the three
// verbs do not offer the same set.
const (
	verbStatus = "status"
	verbLogs   = "logs"
	verbShell  = "cli"
)

// instanceRequest is what the operator asked for on the command line, before
// any of it has been resolved or validated.
type instanceRequest struct {
	// verb is the command being run ("status", "logs"). It decides which flags
	// a "nothing to discover from" message is allowed to name -- logs has no
	// --all, and pointing an operator at a flag their verb does not have is the
	// same mistake podOrContainerFlag exists to avoid.
	verb     string
	envPath  string
	platform string
	ns       string
	pods     []string
	conts    []string
	all      bool
}

// explicitTargets reports whether the operator named the instances themselves
// rather than leaving them to be discovered from env.yaml.
func (t instanceRequest) explicitTargets() bool {
	return len(t.pods) > 0 || len(t.conts) > 0 || t.all
}

// instanceSession is the resolved, validated result: everything a run needs to
// address instances, settled once so a watch tick or a second target does not
// re-resolve it.
type instanceSession struct {
	verb     string
	env      *spec.Env
	platform string
	ns       string
	// host is the run's host facts, which rootless reads the effective uid from.
	host hostFacts
	// kube is the kubectl client (kubernetes only); cont is the engine client
	// (docker, or podman's own engine commands). Both are built with no writers, so
	// the streams are discarded: .With(w, w) gives a copy that writes somewhere.
	kube *kube.Client
	cont *containercli.Client
}

// target is the Target of one instance, its streams on stdout and stderr: the pod
// (the connector container of it) on kubernetes, the container on docker and podman.
func (s instanceSession) target(stdout, stderr io.Writer, ref instanceRef) gdurunner.Target {
	if s.platform == validate.PlatformKubernetes {
		return s.kube.With(stdout, stderr).Pod(kube.Pod{Namespace: ref.namespace, Name: ref.name, Container: spec.ConnectorContainerName})
	}
	return s.cont.With(stdout, stderr).Container(ref.name)
}

// rootless is whether this session's podman engine is a rootless one, which only
// picks the hint a failed preflight carries. It is the rule deploy applies
// (rootless.Decide over podman.rootful, absent meaning rootless), without
// repairing the user session; a refusal from that rule is reported by the verbs
// that resolve the full scope, so here it only reads as not rootless. False off
// podman.
func (s instanceSession) rootless() bool {
	if s.platform != validate.PlatformPodman {
		return false
	}
	rootful := s.env != nil && s.env.Podman != nil && s.env.Podman.Rootful
	mode, err := rootless.Decide(s.host.scope.Euid, rootful, "podman.rootful")
	return err == nil && mode
}

// resolveInstanceSession loads env.yaml, settles the platform and the namespace,
// rejects every operator-supplied name that could not safely reach an argv,
// holds the names env.yaml supplies to a DNS-1123 label (fileNames), and builds
// the platform's clients from the env.yaml section (printing each client's notice
// once, noteClients).
//
// Everything here can fail the whole run, and does so before a single process
// is started. What it deliberately does not do is run the preflight probe: that
// reports through an exit code rather than an error, so it stays with the
// caller.
func resolveInstanceSession(t instanceRequest, a app) (instanceSession, error) {
	var s instanceSession

	e, err := loadInstanceEnv(t.envPath, t.explicitTargets() && t.platform != "")
	if err != nil {
		return s, err
	}

	platform, err := a.resolvePlatform(t.platform, presentPlatforms(e), !t.explicitTargets(), false)
	if err != nil {
		return s, err
	}

	if err := fileNames(platform, e, t.ns == "", !t.explicitTargets()); err != nil {
		return s, err
	}
	ns := instanceNamespace(platform, t.ns, e)
	if ns != "" && !validate.SafeToken(ns) {
		return s, fmt.Errorf("--namespace %q contains an unsafe character (%s)", ns, validate.UnsafeTokenReason)
	}
	for _, p := range t.pods {
		if !validate.SafeToken(p) {
			return s, fmt.Errorf("--pod %q contains an unsafe character (%s)", p, validate.UnsafeTokenReason)
		}
	}
	for _, c := range t.conts {
		if !validate.SafeToken(c) {
			return s, fmt.Errorf("--container %q contains an unsafe character (%s)", c, validate.UnsafeTokenReason)
		}
	}

	s = instanceSession{verb: t.verb, env: e, platform: platform, ns: ns, host: a.host}
	// Once per run: a watch tick or a second target reuses this session.
	a.noteClients(platform, e)
	switch platform {
	case validate.PlatformKubernetes:
		// The run's context is read once here, and every client of the run carries it.
		if _, err = a.pinKubernetes(e.Kubernetes); err == nil {
			s.kube, err = a.kubeClient(e.Kubernetes, nil)
		}
	case validate.PlatformDocker:
		s.cont, err = newDocker(a.r, e.Docker, nil)
	case validate.PlatformPodman:
		s.cont, err = newPodmanEngine(a.r, e.Podman, runner.QuadletScope{UserMode: s.rootless()}, nil)
	default:
		err = fmt.Errorf("unknown platform %q", platform)
	}
	return s, err
}

// fileNames holds each name status, logs and cli may put on a command line from
// the platform's section of env.yaml to a DNS-1123 label (checkInstanceName),
// since none of them runs validate: the instance's name -- the selector, the
// container, the Deployment and Service status reads -- and, when no
// --namespace replaces it, kubernetes.namespace. A name that starts with '-'
// would otherwise reach the argv as a flag. A name the file leaves empty is
// refused only when it is what the run addresses (no --pod, --container or
// --all); a section that is absent is the caller's to report.
func fileNames(platform string, e *spec.Env, nsFromFile, addressed bool) error {
	if e == nil {
		return nil
	}
	check := func(field, v string, required bool) error {
		if v == "" && !required {
			return nil
		}
		return checkInstanceName(field, v)
	}
	switch platform {
	case validate.PlatformKubernetes:
		if k := e.Kubernetes; k != nil {
			if err := check("kubernetes.name", k.Name, addressed); err != nil {
				return err
			}
			if nsFromFile {
				return check("kubernetes.namespace", k.Namespace, false)
			}
		}
	case validate.PlatformDocker:
		if d := e.Docker; d != nil {
			return check("docker.name", d.Name, addressed)
		}
	case validate.PlatformPodman:
		if p := e.Podman; p != nil {
			return check("podman.name", p.Name, addressed)
		}
	}
	return nil
}

// loadInstanceEnv reads env.yaml the same way loadEnvFile does, except when the
// operator has named explicit targets (--pod/--container, or --all) and an
// explicit --platform: the verb then needs nothing from the file at all (the
// exception platformResolutionDetail spells out), so a missing file is not an
// error and it proceeds against a zero Env (built-in cli/port/user
// defaults). A file that does exist but fails to parse is still reported --
// its presence means the operator expects it to be read.
func loadInstanceEnv(envPath string, skipIfMissing bool) (*spec.Env, error) {
	data, err := os.ReadFile(envPath)
	if err != nil {
		if skipIfMissing {
			return &spec.Env{}, nil
		}
		return nil, fmt.Errorf("reading %s: %w", envPath, err)
	}
	return spec.LoadEnv(data, os.UserHomeDir)
}

// instanceNamespace resolves the kubernetes namespace to query: the --namespace
// override if given, else the kubernetes section's namespace when
// present, else "" (the CLI's current-context default). No effect on
// docker/podman.
func instanceNamespace(platform, override string, e *spec.Env) string {
	if override != "" {
		return override
	}
	if platform == validate.PlatformKubernetes && e != nil && e.Kubernetes != nil {
		return e.Kubernetes.Namespace
	}
	return ""
}

// ---- discovery ---------------------------------------------------------------

// allNameStem is the part of a default instance name that --all's name key looks
// for: spec.DefaultConnectorName ("connector"), the default of docker.name,
// podman.name and the kubernetes name, so an instance deployed with the defaults is
// found by it whatever its other keys say.
const allNameStem = spec.DefaultConnectorName

// allLabel is the ownership label this tool stamps on everything it deploys
// (app.kubernetes.io/managed-by, written by the module with spec.ToolName).
const allLabel = "app.kubernetes.io/managed-by=" + spec.ToolName

// findPods is --all on kubernetes: one read of the pods of every namespace (kube.Find),
// kept when the pod carries the ownership label, has a name holding allNameStem, or
// runs an image named statusreport.ImageMatch, as a List document. A cluster that
// refuses the every-namespace read gets a note and a read of the namespace the run
// resolved (--namespace or kubernetes.namespace), when there is one.
func findPods(s instanceSession) (doc string, notes []string, err error) {
	f := kube.Find{Label: allLabel, NameContains: allNameStem, ImageNames: []string{statusreport.ImageMatch}}
	out, _, err := s.kube.Find(bg(), "pod", f)
	if err != nil && kube.IsForbidden(err) && s.ns != "" {
		notes = append(notes, fmt.Sprintf("listing pods in every namespace is refused; looking in namespace %q only", s.ns))
		f.Namespace = s.ns
		out, _, err = s.kube.Find(bg(), "pod", f)
	}
	if err != nil {
		return "", notes, fmt.Errorf("listing pods: %w", err)
	}
	return string(out), notes, nil
}

// kubePods reads the pods the run is about as a `get pods -o json` document, which is
// three different questions depending on what the operator said: --all finds them in
// every namespace (findPods), named pods are read as given, and otherwise the
// deployment in env.yaml supplies their names (kube.Client.Pods: by name, no selector).
//
// group is the deployment name when there is one -- the report's heading, and empty
// for the other two branches, where no single workload owns the results. notes carries
// what --all had to work around.
func kubePods(s instanceSession, pods []string, all bool) (doc, group string, notes []string, err error) {
	switch {
	case all:
		doc, notes, err = findPods(s)
		return doc, "", notes, err
	case len(pods) > 0:
		doc, err = getPods(s, pods)
		return doc, "", nil, err
	}
	if s.env == nil || s.env.Kubernetes == nil {
		return "", "", nil, exitcode.Usagef("no kubernetes: section in env.yaml to discover pods from; %s", namingHint(s))
	}
	name := s.env.Kubernetes.Name
	if s.ns == "" {
		return "", name, nil, exitcode.Usagef("no namespace to look for the pods of deployment/%s in; set kubernetes.namespace in env.yaml or pass %s", name, namespaceFlagName)
	}
	names, _, perr := s.kube.Pods(bg(), "deployment", name, s.ns)
	if perr != nil {
		return "", name, nil, fmt.Errorf("listing pods: %w", perr)
	}
	if len(names) == 0 {
		return "", name, nil, noPodsFound(name, s.ns, false)
	}
	doc, err = getPods(s, names)
	return doc, name, nil, err
}

// getPods reads the named pods in the session's namespace as one JSON document.
func getPods(s instanceSession, names []string) (string, error) {
	out, _, err := s.kube.Get(bg(), kube.GetOptions{Namespace: s.ns, Output: "json"}, append([]string{"pods"}, names...)...)
	if err != nil {
		return "", fmt.Errorf("listing pods: %w", err)
	}
	return string(out), nil
}

// noPodsFound explains an empty pod list in the terms of whichever branch
// produced it, so the message names the fix rather than the symptom. It cannot say
// whether the deployment has no pods or does not exist (the module cannot tell them
// apart by name), so it claims neither.
func noPodsFound(workload, ns string, all bool) error {
	switch {
	case all:
		return fmt.Errorf("no pod anywhere in the cluster matched the %s label, a name holding %q or the image %q", allLabel, allNameStem, statusreport.ImageMatch)
	case workload != "":
		return fmt.Errorf("no pods found for deployment/%s in namespace %q; pass --pod explicitly", workload, ns)
	default:
		return fmt.Errorf("none of the named pods exist in namespace %q", ns)
	}
}

// engineNames decides which docker/podman containers are meant: every one found by
// --all, the named ones, or the single container the section in env.yaml describes.
//
// --all is containercli.Client.Find with the three keys together: the ownership
// label, a name holding allNameStem and the image name statusreport.ImageMatch,
// stopped containers included on purpose (an instance that died is what a search
// like this is for).
//
// notes carries the containers --all found but had to skip. Names come back from the
// engine there rather than from the operator, so they are re-checked before they can
// reach a command (containercli.SafeNames), and a skip is said out loud rather than
// silently narrowing the result.
func engineNames(s instanceSession, conts []string, all bool) (names, notes []string, err error) {
	switch {
	case all:
		rows, _, lerr := s.cont.Find(bg(), containercli.Find{Label: allLabel, NameContains: allNameStem, ImageNames: []string{statusreport.ImageMatch}})
		if lerr != nil {
			return nil, nil, fmt.Errorf("listing containers: %w", lerr)
		}
		var unsafe []containercli.Row
		names, unsafe = containercli.SafeNames(rows)
		for _, row := range unsafe {
			// %q escapes whatever control character the engine put in the name.
			notes = append(notes, fmt.Sprintf("skipping container %q: its name contains an unsafe character (docker and podman names are [A-Za-z0-9][A-Za-z0-9_.-]*)", row.Name))
		}
		if len(names) == 0 {
			return nil, notes, fmt.Errorf("no container on this host matched the %s label, a name holding %q or the image %q", allLabel, allNameStem, statusreport.ImageMatch)
		}
		return names, notes, nil
	case len(conts) > 0:
		return conts, nil, nil
	default:
		name, cerr := configuredInstanceName(s)
		if cerr != nil {
			return nil, nil, cerr
		}
		return []string{name}, nil, nil
	}
}

// configuredInstanceName is the single container name the docker/podman section
// of env.yaml describes -- what a verb addresses when the operator names no
// target.
func configuredInstanceName(s instanceSession) (string, error) {
	if s.platform == validate.PlatformDocker {
		if s.env == nil || s.env.Docker == nil {
			return "", exitcode.Usagef("no docker: section in env.yaml to discover the container name from; %s", namingHint(s))
		}
		return s.env.Docker.Name, nil
	}
	if s.env == nil || s.env.Podman == nil {
		return "", exitcode.Usagef("no podman: section in env.yaml to discover the container name from; %s", namingHint(s))
	}
	return s.env.Podman.Name, nil
}

// ---- naming, sorting, and indexes ----------------------------------------------

// podOrContainerFlag names the flag that addresses one instance on this
// platform, so a message points at the flag that exists rather than at both.
func podOrContainerFlag(platform string) string {
	if platform == validate.PlatformKubernetes {
		return podFlagName
	}
	return containerFlagName
}

// instanceNoun is what to call the things being counted, for a message that has
// to say how many matched.
func instanceNoun(platform string, n int) string {
	word := "container"
	if platform == validate.PlatformKubernetes {
		word = "pod"
	}
	if n != 1 {
		word += "s"
	}
	return word
}

// namingHint lists the ways forward a verb actually offers when discovery has
// nothing to work from.
//
// It is verb-aware because neither logs nor cli has --all: naming it there
// would send an operator to a flag their verb does not have, the same mistake
// podOrContainerFlag exists to avoid for --pod/--container.
func namingHint(s instanceSession) string {
	flag := podOrContainerFlag(s.platform)
	if s.verb == verbLogs || s.verb == verbShell {
		return "pass " + flag + " explicitly"
	}
	return "pass " + flag + " explicitly, or " + allFlagName + " to search by label, name and image"
}

// instanceRef is one instance a verb could address.
//
// There is no container field: every kubernetes exec and log read names
// spec.ConnectorContainerName outright (see instanceSession.target), so which
// container to reach is a constant rather than something discovery has to carry
// back.
type instanceRef struct {
	name      string
	namespace string
}

// sortRefs orders candidates by name, tie-breaking on namespace for a
// cross-namespace --all search.
//
// The order is load-bearing rather than cosmetic: it is what an index selects
// into, so it has to be the order the operator saw. kubectl already returns
// pods name-sorted, but docker ps and podman ps return creation order, so
// without this an index would disagree with the table status prints.
func sortRefs(refs []instanceRef) {
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].name != refs[j].name {
			return refs[i].name < refs[j].name
		}
		return refs[i].namespace < refs[j].namespace
	})
}

// sortInstances puts a report's instances in the same order sortRefs produces,
// so an index and the table it indexes into cannot drift apart.
func sortInstances(insts []statusreport.Instance) {
	sort.Slice(insts, func(i, j int) bool {
		if insts[i].Name != insts[j].Name {
			return insts[i].Name < insts[j].Name
		}
		return insts[i].Namespace < insts[j].Namespace
	})
}

// instanceCandidates enumerates every instance the session can see with no name
// filter -- the pods of the deployment in env.yaml, or (status only) --all's find --
// sorted by name.
//
// It is what both the logs picker and index resolution index into, so the two
// cannot disagree about which instance is number 0.
func instanceCandidates(s instanceSession, all bool) ([]instanceRef, error) {
	if s.platform == validate.PlatformKubernetes {
		doc, group, _, err := kubePods(s, nil, all)
		if err != nil {
			return nil, err
		}
		// ParsePods is asked only for names here, so the clock it measures ages
		// against is never read; a zero time keeps the call honest about that.
		insts, perr := statusreport.ParsePods(doc, time.Time{})
		if perr != nil {
			return nil, fmt.Errorf("reading the pod list: %w", perr)
		}
		if len(insts) == 0 {
			return nil, noPodsFound(group, s.ns, all)
		}
		refs := make([]instanceRef, 0, len(insts))
		for _, inst := range insts {
			ns := inst.Namespace
			if ns == "" {
				ns = s.ns
			}
			refs = append(refs, instanceRef{name: inst.Name, namespace: ns})
		}
		sortRefs(refs)
		return refs, nil
	}

	// Notes from --all's unsafe-name skip are dropped here on purpose: this
	// enumeration answers "which instances exist", and the collect run that
	// follows reports them where they belong, against the report itself.
	names, _, err := engineNames(s, nil, all)
	if err != nil {
		return nil, err
	}
	refs := make([]instanceRef, 0, len(names))
	for _, n := range names {
		refs = append(refs, instanceRef{name: n})
	}
	sortRefs(refs)
	return refs, nil
}

// isIndex reports whether s is a bare non-negative integer, the only spelling an
// index takes.
func isIndex(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// anyIndex reports whether any entry might be an index, which is what decides
// whether the candidate list has to be fetched at all.
func anyIndex(names []string) bool {
	for _, n := range names {
		if isIndex(n) {
			return true
		}
	}
	return false
}

// resolveIndexes replaces an all-digit entry with the instance it selects from
// the sorted candidate list, leaving every other entry alone.
//
// An exact instance name always wins: a value of "0" is an index only when no
// candidate is actually named "0". That is why an all-digit value forces the
// enumeration -- the name check needs the list to check against. When no entry
// looks like an index, nothing is fetched and the names pass straight through.
func resolveIndexes(s instanceSession, names []string, all bool) ([]string, error) {
	if !anyIndex(names) {
		return names, nil
	}
	flag := podOrContainerFlag(s.platform)
	refs, err := instanceCandidates(s, all)
	if err != nil {
		return nil, fmt.Errorf("%s was given an index, which needs the list of instances to index into: %w", flag, err)
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		resolved, rerr := resolveOneIndex(n, refs, flag, s.platform)
		if rerr != nil {
			return nil, rerr
		}
		out = append(out, resolved)
	}
	return out, nil
}

// resolveOneIndex applies the name-wins-over-index rule to a single entry.
func resolveOneIndex(n string, refs []instanceRef, flag, platform string) (string, error) {
	for _, ref := range refs {
		if ref.name == n {
			return n, nil
		}
	}
	if !isIndex(n) {
		return n, nil
	}
	i, err := strconv.Atoi(n)
	if err != nil || i >= len(refs) {
		return "", fmt.Errorf("%s %s is out of range: %d %s match, so the index must be 0-%d",
			flag, n, len(refs), instanceNoun(platform, len(refs)), len(refs)-1)
	}
	return refs[i].name, nil
}

// ---- settling on exactly one instance ------------------------------------------

// namedInstance is the single --pod/--container value for this platform, or ""
// when the operator named none. The one-instance verbs refuse a second one
// before they get here, so at most one entry can be in either slice.
//
// Only the flag that applies to the resolved platform is read: --pod has no
// effect on docker/podman and --container none on kubernetes, exactly as status
// treats them. Reading whichever happened to be set would turn a flag documented
// as inert into one that silently picks the instance.
func namedInstance(platform string, pods, conts []string) string {
	vals := conts
	if platform == validate.PlatformKubernetes {
		vals = pods
	}
	if len(vals) > 0 {
		return vals[0]
	}
	return ""
}

// pickerLine is how the picker rebuilds a paste-able command around the
// instance flag it suggests: everything the operator typed that belongs before
// the instance, and everything that has to follow it.
//
// suffix exists for cli, whose in-container command comes after a "--" and so
// cannot precede the --pod it is being told to add. logs leaves it empty.
type pickerLine struct {
	prefix string
	suffix string
}

// resolveOneInstance settles on the one instance a single-instance verb (logs,
// cli) will act on.
//
// found is false when the picker was printed instead: discovery turned up more
// than one instance and the operator named none, so there is nothing to act on
// until they say which, and the caller exits 2. An error is a run that could not get that far at all.
//
// named is the operator's --pod/--container value, "" when they gave none, and
// line is what the picker rebuilds its paste-back commands from. Each verb
// renders its own, since each carries a different set of flags.
//
// A plain name is taken at its word with no query at all. That is what having
// the container be a constant buys: the only reason this used to cost a
// `get pods <name>` call on kubernetes was to learn which container to name,
// and the namespace it also read back was the one the query was already scoped
// by.
func resolveOneInstance(a app, sess instanceSession, named string, line pickerLine) (instanceRef, bool, error) {
	var ref instanceRef
	flag := podOrContainerFlag(sess.platform)

	// An all-digit value still forces the enumeration, because a candidate might
	// really be called that and an exact name has to win over the index reading.
	if named != "" && !isIndex(named) {
		return instanceRef{name: named, namespace: sess.ns}, true, nil
	}

	refs, cerr := instanceCandidates(sess, false)
	if cerr != nil {
		if named != "" {
			return ref, false, fmt.Errorf("%s was given an index, which needs the list of instances to index into: %w", flag, cerr)
		}
		return ref, false, cerr
	}

	if named != "" {
		name, rerr := resolveOneIndex(named, refs, flag, sess.platform)
		if rerr != nil {
			return ref, false, rerr
		}
		for _, c := range refs {
			if c.name == name {
				return c, true, nil
			}
		}
		return ref, false, fmt.Errorf("%s %s did not match any instance", flag, named)
	}

	if len(refs) == 1 {
		return refs[0], true, nil
	}
	a.printInstancePicker(sess, line, refs)
	return ref, false, nil
}

// printInstancePicker lists the matching instances as commands that can be
// pasted back verbatim, which is the point of it: an operator who ran the verb
// and got three pods should not have to retype the flags they already gave.
//
// The commands go to stdout because they are the answer to the run, not a diagnostic about
// it; the [fail] row that says the run needs one of them goes to stderr first, since an
// ambiguous request is a usage error (exit 2).
func (a *app) printInstancePicker(sess instanceSession, line pickerLine, refs []instanceRef) {
	flag := podOrContainerFlag(sess.platform)
	n, noun := len(refs), instanceNoun(sess.platform, len(refs))
	a.progress().Fail("%s %s: %d %s match and none was named", sess.verb, sess.platform, n, noun)
	w := a.results()
	w.Line("%d %s match; %s takes one. Run one of:", n, noun, sess.verb)
	w.Line("")
	for _, ref := range refs {
		w.Line("  %s", pickerCommand(line, flag, ref.name))
	}
	w.Line("")
	w.Line("or by index, 0-%d in the order listed:", n-1)
	w.Line("")
	w.Line("  %s", pickerCommand(line, flag, "0"))
}

// pickerCommand assembles one paste-able line: what came before the instance,
// the flag that names it, and whatever has to trail it.
func pickerCommand(line pickerLine, flag, name string) string {
	cmd := line.prefix + " " + flag + " " + name
	if line.suffix != "" {
		cmd += " " + line.suffix
	}
	return cmd
}
