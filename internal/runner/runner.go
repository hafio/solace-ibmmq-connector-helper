// Package runner holds what solmq-conn-util still owns of acting on a target: the
// action names, the quadlet scope and how it is resolved, the order of a podman
// deploy and remove, the kubectl permissions an action asks for before its first
// write, the status script's in-container payload and the files it writes.
//
// Every command an engine, kubectl or systemctl runs goes through the module's
// clients (containercli, kube, podman, systemd), built from a runner.Setup by the
// caller; nothing here builds a command line. Rendering lives in
// gen/deploy/dockergen/podmangen, and the CLI owns path resolution and what to ask.
// Every helper that runs a command takes the caller's context first.
package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/hafio/go-deploy-utility/exitcode"
	"github.com/hafio/go-deploy-utility/kube/nsgate"
	"github.com/hafio/go-deploy-utility/kube/rbac"
	"github.com/hafio/go-deploy-utility/output"
	"github.com/hafio/go-deploy-utility/podman"
	"github.com/hafio/go-deploy-utility/rootless"
	gdurunner "github.com/hafio/go-deploy-utility/runner"
	"github.com/hafio/go-deploy-utility/systemd"
)

// Deploy actions shared by every target. These are the CLI verbs, and they reach
// the operator verbatim (the closing line "[ ok ] remove kubernetes", runAction's
// flag-error prefix), so they stay spelled as the verbs are. The platform subcommands they
// map to are separate literals -- kube.Delete is kubectl's own "delete", the
// probe's verb the can-i permission of the same name, Docker compose's "down".
const (
	ActionDeploy = "deploy"
	ActionRemove = "remove"

	// The lifecycle actions act on an instance deploy already created, in
	// place: nothing is rendered or applied, and nothing deploy made is removed.
	ActionStart   = "start"
	ActionStop    = "stop"
	ActionRestart = "restart"

	// The read-only verbs change nothing and ask kubernetes for no permission
	// ahead of time, so a view-only operator is never refused a write it never
	// makes; what they cannot read, the command itself reports.
	ActionStatus = "status"
	ActionLogs   = "logs"
	ActionCLI    = "cli"
)

// kindResources maps the kind of an object the tool writes to the plural resource
// `auth can-i` is asked about.
var kindResources = map[string]string{
	"deployment":            "deployments",
	"service":               "services",
	"secret":                "secrets",
	"persistentvolumeclaim": "persistentvolumeclaims",
}

// KubernetesProbes is the set of permissions an action asks for before its first
// write, and only what that write needs:
//
//   - deploy: create, and remove: delete, each resource of every object in written
//     (deploy.Written for a deploy, gen.KubernetesRemoveSet for a remove, so the
//     probes and the objects written or deleted cannot drift), once, plus
//     persistentvolumes when pv (the libs volume). The Namespace is not among
//     them: the namespace flow asks for it only when it is absent.
//   - start, stop: patch deployments/scale in namespace (kubectl scale writes
//     the scale subresource).
//   - restart: patch deployments in namespace (a rollout restart patches the
//     Deployment).
//   - status, logs, cli: nothing. They read what they are allowed to read and report
//     what they are refused, so no up-front question stands between an operator and
//     a view.
//
// can-i's verbs are its own -- create/delete, not apply/delete, the manifest verbs --
// because can-i asks about a permission, not a subcommand.
func KubernetesProbes(action, namespace string, written []nsgate.Object, pv bool) ([]rbac.Probe, error) {
	switch action {
	case ActionDeploy, ActionRemove:
		verb := "create"
		if action == ActionRemove {
			verb = "delete"
		}
		var probes []rbac.Probe
		seen := map[string]bool{}
		add := func(resource string) {
			if !seen[resource] {
				seen[resource] = true
				probes = append(probes, rbac.Probe{Verb: verb, Resource: resource, Namespace: namespace})
			}
		}
		for _, o := range written {
			res, ok := kindResources[strings.ToLower(o.Kind)]
			if !ok {
				return nil, fmt.Errorf("no permission to ask about for the %s %s: add its resource to kindResources", o.Kind, o.Name)
			}
			add(res)
		}
		if pv {
			add("persistentvolumes")
		}
		return probes, nil
	case ActionStart, ActionStop:
		return []rbac.Probe{{Verb: "patch", Resource: "deployments", Subresource: "scale", Namespace: namespace}}, nil
	case ActionRestart:
		return []rbac.Probe{{Verb: "patch", Resource: "deployments", Namespace: namespace}}, nil
	case ActionStatus, ActionLogs, ActionCLI:
		return nil, nil
	default:
		return nil, fmt.Errorf("unknown action %q", action)
	}
}

// PodmanHostInfo is the part of `podman info` a resource limit depends on.
type PodmanHostInfo struct {
	// CgroupControllers are the cgroup v2 controllers available to the user
	// podman runs as; empty on a cgroup v1 host.
	CgroupControllers []string `json:"cgroupControllers"`
	// CPUs is how many CPUs podman sees.
	CPUs int `json:"cpus"`
}

// PodmanHost reads the host section of `podman info`, as `podman info
// --format {{json .Host}}` prints it, from stdout alone, through the client's
// general Output. Every argument is fixed, so nothing from env.yaml reaches it.
func PodmanHost(ctx context.Context, pc *podman.Client) (PodmanHostInfo, error) {
	var h PodmanHostInfo
	out, _, err := pc.Output(ctx, []string{"info", "--format", "{{json .Host}}"}, podman.RunOptions{})
	if err != nil {
		return h, fmt.Errorf("podman info: %w", err)
	}
	if err := json.Unmarshal(out, &h); err != nil {
		return PodmanHostInfo{}, fmt.Errorf("podman info: its host section is not the JSON this tool reads: %w", err)
	}
	return h, nil
}

// ---- podman quadlet ----------------------------------------------------------

// QuadletScope is the resolved placement for podman quadlet units: the directory
// the .container files live in, whether systemctl runs in --user mode, and for
// a rootless scope the user session those commands need.
type QuadletScope struct {
	Dir      string
	UserMode bool

	// Euid is the effective uid the scope was resolved for, or -1 where there is
	// none (Windows). loginctl names it.
	Euid int

	// Env is the repaired user session as KEY=VALUE entries (empty when the
	// environment already carried it, and off Linux). It goes to the clients' Env
	// (systemd, podman, containercli), never into this process's environment.
	Env []string
}

// ScopeEnv is what ResolveQuadletScope reads from the process, as values and
// functions so a test supplies its own and nothing is read from, or set in, the
// real environment.
type ScopeEnv struct {
	Euid   int                        // effective uid, -1 where there is none
	Getenv func(string) string        // os.Getenv
	Home   func() (string, error)     // os.UserHomeDir
	IsDir  func(string) (bool, error) // whether a directory exists; an error is a probe that could not run
	Linux  bool                       // the host runs systemd, so a rootless scope has a session to repair
}

// LiveScopeEnv is ScopeEnv read from this process.
func LiveScopeEnv() ScopeEnv {
	return ScopeEnv{
		Euid:   os.Geteuid(),
		Getenv: os.Getenv,
		Home:   os.UserHomeDir,
		IsDir:  statIsDir,
		Linux:  runtime.GOOS == "linux",
	}
}

// statIsDir reports whether path is an existing directory: a missing path is
// false with no error, and any other failure to look is an error.
func statIsDir(path string) (bool, error) {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}

// ResolveQuadletScope derives the unit directory, the systemctl mode and the
// user session from env and the podman.rootful setting.
//
// Rootless is the default: rootless.Decide refuses a non-root user who asks for
// rootful and root who does not. The directory is podman.QuadletDir, so an
// absolute XDG_CONFIG_HOME is honoured and a relative one is refused. There is
// no key for the directory: these are the only placements an operator can both
// write to and start, and systemd loads units only from its own generator
// directories.
//
// A refusal from Decide or QuadletDir is marked as a usage error (exit 2), since
// it is the operator's setting or environment that is wrong. A rootless scope on
// Linux then repairs the session sudo, su and cron strip (rootless.UserSession); a
// session that cannot be repaired is a plain error (exit 1), because the host is
// what is not ready.
func ResolveQuadletScope(env ScopeEnv, rootful bool) (QuadletScope, error) {
	rootlessMode, err := rootless.Decide(env.Euid, rootful, "podman.rootful")
	if err != nil {
		return QuadletScope{}, exitcode.AsUsage(err)
	}
	dir, err := podman.QuadletDir(rootlessMode, env.Getenv, env.Home)
	if err != nil {
		return QuadletScope{}, exitcode.AsUsage(err)
	}
	sc := QuadletScope{Dir: dir, UserMode: rootlessMode, Euid: env.Euid}
	if rootlessMode && env.Linux {
		session, err := rootless.UserSession(env.Euid, env.Getenv, env.IsDir)
		if err != nil {
			return QuadletScope{}, err
		}
		sc.Env = session.Env()
	}
	return sc, nil
}

// EnsureLinger makes sure the rootless user's manager outlives its login, so the
// quadlet unit survives logout and starts at boot. It asks logind, and when the
// answer is not "yes" enables linger for the user's own account, which needs no
// privilege. name is the user's login name, for the administrator form of the fix.
//
// A probe that cannot run is an error, since quadlets need logind; so is a refused
// enable, which names the administrator's command (rootless.LingerFix). enabled
// reports that this call turned it on, for the caller to say so.
func EnsureLinger(ctx context.Context, sd *systemd.Client, euid int, name string) (enabled bool, err error) {
	state, err := ProbeLinger(ctx, sd, euid)
	if err != nil {
		return false, err
	}
	if state == "yes" {
		return false, nil
	}
	if _, eerr := sd.EnableLinger(ctx); eerr != nil {
		return false, fmt.Errorf("linger is not enabled for %s (Linger=%s), and enabling it failed: %w\n%s",
			name, state, eerr, rootless.LingerFix(name))
	}
	return true, nil
}

// ProbeLinger is the user's linger state as logind reports it ("yes", "no"). A
// probe that cannot run is an error naming what failed: a rootless quadlet unit
// needs logind, and a host without it cannot keep the unit up.
func ProbeLinger(ctx context.Context, sd *systemd.Client, euid int) (string, error) {
	state, _, err := sd.Linger(ctx, euid)
	if err != nil {
		return "", fmt.Errorf("cannot read the linger state: %w", err)
	}
	return state, nil
}

// ServiceRunning reports whether the unit is active or reloading (systemd.State, whose
// stdout alone is used: is-active exits non-zero for every state but an active one).
// Any other answer -- inactive, failed, unknown, or none because systemctl itself
// failed -- is not running, and start's own error then says what is wrong.
func ServiceRunning(ctx context.Context, sd *systemd.Client, service string) bool {
	st, _, err := sd.State(ctx, service)
	return err == nil && st.Active()
}

// PodmanDeploy brings up one service per unit after the caller has compared what
// this deploy would write with what is installed and running. changedFor says, given
// which services are running, that the unit, a secret or the running container differs
// (or is missing), and write puts the changed secrets and unit in place; it is not
// called when nothing changed. services are the systemd unit names, e.g.
// "solmq-connector.service". w receives this function's own notes; the clients'
// output goes to whatever writers sd was built with.
//
// The order is the point: nothing is written before the answer.
//
//  1. Every service's state is read (ServiceRunning).
//  2. When something changed and a service is running, approve is asked. An error
//     from it ends the deploy; a "no" ends it with cancelled set and the host
//     untouched, so the next deploy asks again.
//  3. ready, when there is one, runs; then write puts the unit in place, then daemon-reload, only when something changed.
//  4. verify runs when something changed or a service is about to be started, after the
//     reload and before any secret is created or anything is started: it holds the unit
//     the generator wrote to the program the tool's own podman commands run. An error
//     ends the deploy with the unit written and loaded, no secret created and nothing
//     started.
//  5. store creates and replaces the secrets, only when something changed.
//  6. A service that is not running is started. A running one is restarted when
//     something changed, because podman copies a mount secret into the container
//     when it creates it, so a running container would keep the old application.yml
//     and stores, and start on an active unit does nothing. A running service
//     with nothing changed is left alone, and w says so.
func PodmanDeploy(ctx context.Context, sd *systemd.Client, w *output.Sink, services []string, changedFor func(running map[string]bool) bool, approve func() (bool, error), write, verify, store func() error) (cancelled bool, err error) {
	return PodmanDeployAfter(ctx, sd, w, services, changedFor, approve, nil, write, verify, store)
}

// PodmanDeployAfter is PodmanDeploy with ready, run once after the answer (a yes, or no
// question to ask) and before write, verify or any start: the step a deploy settles
// first and fails on, such as the rootless user's linger. It is skipped when the deploy
// is cancelled, and when nothing changed and every service is running, since nothing is
// then written or started. An error from it ends the deploy as it is, before anything
// is written. A nil ready is skipped.
func PodmanDeployAfter(ctx context.Context, sd *systemd.Client, w *output.Sink, services []string, changedFor func(running map[string]bool) bool, approve func() (bool, error), ready func() error, write, verify, store func() error) (cancelled bool, err error) {
	running := make(map[string]bool, len(services))
	anyRunning := false
	for _, s := range services {
		running[s] = ServiceRunning(ctx, sd, s)
		anyRunning = anyRunning || running[s]
	}
	changed := changedFor(running)
	if changed && anyRunning {
		ok, aerr := approve()
		if aerr != nil {
			return false, aerr
		}
		if !ok {
			return true, nil
		}
	}
	if ready != nil && (changed || slices.ContainsFunc(services, func(s string) bool { return !running[s] })) {
		if rerr := ready(); rerr != nil {
			return false, rerr
		}
	}
	if changed {
		if werr := write(); werr != nil {
			return false, werr
		}
		if _, rerr := sd.DaemonReload(ctx); rerr != nil {
			return false, fmt.Errorf("systemctl daemon-reload: %w", rerr)
		}
	}
	if changed || slices.ContainsFunc(services, func(s string) bool { return !running[s] }) {
		if verr := verify(); verr != nil {
			return false, fmt.Errorf("the unit is in place but no secret was created and nothing was started: %w", verr)
		}
	}
	if changed {
		if serr := store(); serr != nil {
			return false, serr
		}
	}
	for _, s := range services {
		verb := "start"
		switch {
		case running[s] && !changed:
			w.Info("%s is unchanged and left running; `solmq-conn-util restart` restarts it", s)
			continue
		case running[s]:
			verb = "restart"
			w.Step("%s was running; restarting it to load the new configuration", s)
		}
		var serr error
		if verb == "restart" {
			_, serr = sd.Restart(ctx, s)
		} else {
			_, serr = sd.Start(ctx, s)
		}
		if serr != nil {
			return false, fmt.Errorf("systemctl %s %s: %w", verb, s, serr)
		}
	}
	return false, nil
}

// PodmanRemove stops each service, removes its unit file from dir, and reloads the
// generator. units are the .container filenames to remove; services are the matching
// systemd unit names to stop.
//
// units are generator-built, pre-validated basenames (a DNS-1123 label plus
// ".container": validate holds podman.name to it for deploy, and remove's own
// name check, which skips validate, does too), so no path-traversal containment
// guard is applied here -- see TestCheckContainerNameRejected in
// internal/validate/validate_extra_test.go.
func PodmanRemove(ctx context.Context, sd *systemd.Client, dir string, services, units []string) error {
	for _, s := range services {
		if _, err := sd.Stop(ctx, s); err != nil {
			return fmt.Errorf("systemctl stop %s: %w", s, err)
		}
	}
	for _, u := range units {
		if err := os.Remove(filepath.Join(dir, u)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("removing unit %s: %w", u, err)
		}
	}
	if _, err := sd.DaemonReload(ctx); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %w", err)
	}
	return nil
}

// ---- status verb: the in-container script -----------------------------------

// ContainerShell is the shell every in-container command is run through. The
// connector image is Alpine, so its userland is busybox: sh exists, bash does
// not -- the same assumption statusscript's package comment records for the
// script it renders. Spelled as a constant because it is the one token in these
// commands that is a property of the image rather than of the engine.
const ContainerShell = "sh"

// TailAll is the tail value meaning "the whole log", spelled as a constant
// because 0 is a legitimate request (the flags only, no history) and so cannot
// double as the unset marker.
const TailAll = -1

// ScriptAbsentMarker is the one line RunStatusScript's payload echoes when the
// script is not there. It is distinctive enough that engine chatter on the same
// combined-output stream cannot be mistaken for it, and a whole line rather than
// a substring, so a report line that happens to quote it does not count.
const ScriptAbsentMarker = "solmq-script-absent"

// statusScriptPayload is the sh -c program RunStatusScript sends. The script's
// path arrives as $0 and its arguments as $@, so neither is ever spliced into
// the shell text. exec hands the exit status and both streams straight to the
// script, which keeps the script's own always-exit-0 contract intact.
const statusScriptPayload = `if [ -f "$0" ]; then exec ` + ContainerShell + ` "$0" "$@"; else echo ` + ScriptAbsentMarker + `; fi`

// InstallScript pipes script onto the target's stdin and writes it to path,
// creating path's directory first (Target.Upload with mkdir). The script crosses
// only on stdin -- never cp, never a download, never the script text in argv.
//
// path and script are tool-authored constants, never operator input.
func InstallScript(ctx context.Context, t gdurunner.Target, path, script string) error {
	_, err := t.Upload(ctx, path, []byte(script), true)
	return err
}

// RunStatusScript runs the status script at path inside the target when it is
// there, in one exec that also answers whether it is: present is false only when
// the payload echoed ScriptAbsentMarker on a line of its own, which it does
// instead of running anything. That folds the install probe into the run, so a
// deployed instance costs one exec rather than two.
//
// The script always exits 0 and reports through its output -- the leader-election
// state on stdout, anything that went wrong on stderr -- so a non-zero exit
// here did not come from the script and means the exec itself failed (target
// gone, engine unreachable). Callers should treat it as a failed target rather
// than as a state. out is what the target wrote, stdout and stderr in the order
// they arrived, which is what the target's client was built to capture (give it
// a capture as both writers); it is returned alongside any error so whatever the
// engine printed is available for the message.
//
// path and args are tool-authored constants, never operator input, and travel
// as positional parameters rather than inside the sh -c text.
func RunStatusScript(ctx context.Context, t gdurunner.Target, out fmt.Stringer, path string, args ...string) (string, bool, error) {
	command := append([]string{ContainerShell, "-c", statusScriptPayload, path}, args...)
	_, runErr := t.Exec(ctx, command...)
	text := out.String()
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == ScriptAbsentMarker {
			return "", false, nil
		}
	}
	return text, true, runErr
}
