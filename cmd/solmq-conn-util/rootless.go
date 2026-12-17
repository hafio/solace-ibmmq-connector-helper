package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/hafio/go-deploy-utility/podman"
	"github.com/hafio/go-deploy-utility/rootless"
	"github.com/hafio/go-deploy-utility/systemd"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/runner"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// hostFacts is what the podman paths read from the process and the host: the
// effective uid, the environment, the home directory, the subordinate-id files
// and the user's name. A field of app rather than a lookup of its own, so a test
// supplies its own rather than depending on the euid or the files of the machine
// it runs on.
type hostFacts struct {
	scope    runner.ScopeEnv
	readFile func(string) ([]byte, error)
	userName func() string
	// resolveProgram turns podman.cli, and the program the deployed unit runs, into the
	// real files they name: liveHost sets podman.OSResolver, and a test gives its own.
	resolveProgram podman.Resolver
}

// liveHost reads the facts above from this process and machine; it is what
// liveApp puts in app.host.
func liveHost() hostFacts {
	return hostFacts{scope: runner.LiveScopeEnv(), readFile: os.ReadFile, userName: currentUserName, resolveProgram: podman.OSResolver()}
}

// ensureLinger makes the rootless user's manager outlive its login, enabling
// linger for the user's own account when it is off. Deploy runs it before it
// writes anything, because a unit that stops at logout and never starts at boot
// is a deploy that looks finished and is not.
func (a *app) ensureLinger(sd *systemd.Client, sc runner.QuadletScope, h hostFacts) error {
	name := h.userName()
	enabled, err := runner.EnsureLinger(bg(), sd, sc.Euid, name)
	if err != nil {
		return err
	}
	if enabled {
		a.progress().Info("enabled linger for %s, so the rootless unit keeps running after logout and starts at boot", name)
	}
	return nil
}

// checkLinger is ensureLinger for validate, which changes nothing: it refuses a
// user that does not linger, and a probe that cannot run.
func checkLinger(sd *systemd.Client, sc runner.QuadletScope) error {
	state, err := runner.ProbeLinger(bg(), sd, sc.Euid)
	if err != nil {
		return err
	}
	return rootless.CheckLinger(sc.Euid, state)
}

// checkSubIDs refuses a numeric run-as whose uid or gid the invoking user's
// subordinate ranges do not reach. Rootless podman maps container id 0 to the
// user itself and every other id into the ranges, so an id outside them cannot be
// mapped and the unit would not start. podman is asked for the mapping rather
// than the files read, since a range can also come from an NSS source such as
// SSSD. runAs: default and id 0 need no range. Deploy and validate share it.
func checkSubIDs(pc *podman.Client, p *spec.Podman, ra spec.RunAsID, h hostFacts) error {
	if !subIDsAsksPodman(ra) {
		return nil
	}
	asWritten := spec.NormalizeRunAs(p.RunAs)
	maps, _, err := pc.IDMap(bg())
	if err != nil {
		return fmt.Errorf("cannot check podman.runAs %s against this user's subuid and subgid ranges: %w; fix what "+
			"stopped podman, or set podman.runAs: default", asWritten, err)
	}
	if ierr := rootless.CheckIDMaps(maps, ra.UID, ra.GID); ierr != nil {
		return subIDRefusal(fmt.Errorf("podman.runAs %s: %w", asWritten, ierr), ra, h)
	}
	return nil
}

// subIDsAsksPodman is whether checkSubIDs has a question for podman: not for the image's
// own user, nor for id 0, which is the invoking user or group itself.
func subIDsAsksPodman(ra spec.RunAsID) bool {
	return !ra.Image && (ra.UID != 0 || ra.GID != 0)
}

// subIDRefusal is cause followed by the fix: the usermod line for a range no
// other user holds, computed from /etc/subuid and /etc/subgid, then this tool's own
// alternative. With either file unreadable the line says the range was not
// computed.
func subIDRefusal(cause error, ra spec.RunAsID, h hostFacts) error {
	var files strings.Builder
	computed := true
	for _, f := range []string{"/etc/subuid", "/etc/subgid"} {
		b, err := h.readFile(f)
		if err != nil {
			computed = false
			continue
		}
		files.Write(b)
		files.WriteByte('\n')
	}
	start, end := rootless.NextFreeRange(files.String(), max(ra.UID, ra.GID)+1)
	return fmt.Errorf("%w.\n%s\n  Or set podman.runAs to an id inside the range, or to default, which keeps the "+
		"image's own user", cause, rootless.SubIDFix(h.userName(), start, end, computed))
}

// rootlessHostErrors are validate's host errors for a rootless podman unit on
// Linux: linger off or unreadable, and a run-as outside the subordinate ranges.
// Both are reported, not just the first. A nil pc is a podman that did not answer
// (hostChecks says so once): only linger, which asks logind, is checked then.
func rootlessHostErrors(sd *systemd.Client, pc *podman.Client, p *spec.Podman, ra spec.RunAsID, sc runner.QuadletScope, h hostFacts) []error {
	var errs []error
	if err := checkLinger(sd, sc); err != nil {
		errs = append(errs, err)
	}
	if pc == nil {
		return errs
	}
	if err := checkSubIDs(pc, p, ra, h); err != nil {
		errs = append(errs, err)
	}
	return errs
}
