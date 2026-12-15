package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/hafio/go-deploy-utility/confirm"
	"github.com/hafio/go-deploy-utility/exitcode"
	"github.com/hafio/go-deploy-utility/kube"
	"github.com/hafio/go-deploy-utility/kube/nsgate"
	"github.com/hafio/go-deploy-utility/kube/rbac"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/runner"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// This file is the namespace on each side of a kubernetes deploy: created before
// the apply, only when it is absent, and offered for deletion after a remove.
//
// Creating comes first (ensureNamespace). The deploy manifest carries no Namespace
// document (deploy.Input.OmitNamespace), because applying one asks the cluster for
// permission to create namespaces on every run, even when the namespace exists. The
// namespace is read first, and only an absent one is created, by its own apply and
// only when this identity may.
//
// Deleting is deliberately not part of the manifest delete. Deleting a Namespace
// cascades to everything inside it, so a manifest carrying one -- piped to
// `kubectl delete -f -` -- takes workloads this tool never deployed along with its
// own. remove therefore deletes without a Namespace document (deploy.Refs)
// and the namespace is settled here instead, in nsgate's order: refused outright for
// the namespaces no tool should ever delete, kept unless the flags or a terminal say
// otherwise (nsgate.Decide), and deleted only once nothing else is living in it.
//
// The invariant this half exists to hold: a namespace containing anything this
// release does not own is never removed. Not interactively, not under --no-prompt
// --delete-namespace, not on any path. The occupancy check runs first and an occupant
// of any kind ends it; --no-prompt alone never deletes a namespace, and
// --delete-namespace with it only removes the questions in the case where the
// namespace is already empty. And nothing in the gate fails the remove: every way
// out of it short of a confirmed delete keeps the namespace with a warning and
// exits 0.

// ensureNamespace makes sure ns exists before the apply, asking for no cluster-wide
// permission when it already does (docs/developer.md, the shared module's rules):
//
//   - exists: nothing more.
//   - absent: probe `create namespaces`, then apply the Namespace on its own. A
//     refused probe is kube.Client.MissingNamespace, a failure; an unanswered one (no
//     login, no cluster) is its own error.
//   - unknown (the read was refused or failed): the same probe. Allowed, apply it.
//     Refused, warn and carry on, since the apply's own write stops a deploy into a
//     namespace that is not there. Unanswered is an error.
//
// ok is false when the deploy must stop, with the exit code to return. out is the
// deploy's capture, which a failure's report prints.
func ensureNamespace(kc *kube.Client, ns string, out *capture) (code int, ok bool) {
	state, _, _ := kc.With(nil, nil).NamespaceState(bg(), ns)
	if state == kube.NamespaceExists {
		return exitcode.OK, true
	}
	_, perr := rbac.Run(bg(), kc, rbac.Probe{Verb: "create", Resource: "namespaces"})
	var refused *rbac.RefusedError
	switch {
	case perr == nil:
		manifest, merr := kube.NamespaceManifest(ns)
		if merr != nil {
			return report(runner.ActionDeploy, tgtKubernetes, out.Take(), merr), false
		}
		made := &capture{}
		if _, aerr := kc.With(made, made).Apply(bg(), manifest); aerr != nil {
			return report("create namespace "+ns+" for", tgtKubernetes, made.String(), aerr), false
		}
	case !errors.As(perr, &refused):
		return report(runner.ActionDeploy, tgtKubernetes, out.Take(), perr), false
	case state == kube.NamespaceAbsent:
		return report(runner.ActionDeploy, tgtKubernetes, out.Take(), kc.MissingNamespace(ns, perr)), false
	default:
		fmt.Fprintf(os.Stderr, "warning: namespace %s could not be read (that needs get namespaces) and this identity may "+
			"not create namespaces (%v); carrying on, and the deploy stops at its first write if the namespace is missing\n", ns, perr)
	}
	return exitcode.OK, true
}

// removeNamespace is the second half of a kubernetes teardown, run after the
// manifest delete succeeds, in nsgate's order: Decide (the flags and the terminal),
// Read and Occupants, the delete permission, then for an Ask a yes and the typed
// name, and last the delete itself.
//
// It never removes a namespace it cannot prove is empty: a failed listing, a
// protected name, or any occupant at all leaves it in place, and so does a refused
// delete permission (asked before the question, so nobody is asked and then
// refused), a declined question, a name typed wrong, a missing terminal, --no-prompt
// without --delete-namespace and a failed delete. The exit code stays 0 throughout --
// the teardown the operator asked for did succeed, and declining to delete a
// namespace is an outcome, not a failure.
//
// owned is what the instance owns: the set the delete went by
// (gen.KubernetesRemoveSet). An object an earlier deploy built that this file
// does not name was not deleted, so it is an occupant and keeps the namespace,
// and so is a Secret the file names as the operator's.
func removeNamespace(kc *kube.Client, o actionOpts, k *spec.Kubernetes, owned []nsgate.Object) int {
	ns := k.Namespace
	if ns == "" {
		fmt.Fprintf(os.Stderr, "remove: no namespace in env.yaml to remove\n")
		return exitcode.OK
	}
	if nsgate.Protected(ns) {
		fmt.Fprintf(os.Stderr, "remove: %s is a cluster namespace and is never removed\n", ns)
		return exitcode.OK
	}

	// The flags and the terminal first, so a keep spares the reads and the probe.
	action, reason := nsgate.Decide(nsgate.Facts{
		Terminal: o.prompter.Terminal(), NoPrompt: o.noPrompt, DeleteNamespace: o.deleteNamespace,
	})
	if action == nsgate.Keep {
		fmt.Fprintf(os.Stderr, "warning: namespace %s was left in place: %s\n", ns, reason)
		return exitcode.OK
	}

	listing, _, lerr := nsgate.Read(bg(), kc, ns)
	if lerr != nil {
		// A namespace is not worth deleting on a guess.
		fmt.Fprintf(os.Stderr, "remove: could not check what is in namespace %s, so it was left in place: %v\n", ns, lerr)
		return exitcode.OK
	}
	if occupants := listing.Occupants(owned); len(occupants) > 0 {
		fmt.Fprintf(os.Stderr, "\nnamespace %s still holds %d resource(s) this release does not own:\n", ns, len(occupants))
		for _, occ := range occupants {
			fmt.Fprintln(os.Stderr, "  "+occ.String())
		}
		fmt.Fprintf(os.Stderr, "leaving namespace %s in place.\n", ns)
		return exitcode.OK
	}

	// The permission is asked before the question, so nobody is asked and then
	// refused.
	if _, derr := rbac.Run(bg(), kc, nsgate.DeleteProbeFor(ns)); derr != nil {
		fmt.Fprintf(os.Stderr, "warning: namespace %s was left in place: %v\n", ns, derr)
		return exitcode.OK
	}
	if action == nsgate.Ask && !askNamespaceRemoval(o.prompter, ns) {
		return exitcode.OK
	}
	gone := &capture{}
	if _, derr := kc.With(gone, gone).DeleteNamespace(bg(), ns, kube.DefaultDeleteTimeout); derr != nil {
		if s := strings.TrimSpace(gone.String()); s != "" {
			fmt.Fprintln(os.Stderr, s)
		}
		fmt.Fprintf(os.Stderr, "warning: namespace %s was left in place, since deleting it failed: %v\n", ns, derr)
		return exitcode.OK
	}
	return report("remove namespace", tgtKubernetes, gone.Take(), nil)
}

// askNamespaceRemoval asks the two questions nsgate.Decide's Ask stands for, through the
// same prompter and non-TTY refusal every other prompt uses: a yes, then the namespace's
// name typed back. It reports whether to go on to the delete; every other outcome prints
// its warning and keeps the namespace.
//
// They are asked separately from the teardown confirmation because the delete destroys
// something the teardown does not, and something the operator may well not have
// created: saying yes to removing a deployment is not saying yes to removing the
// namespace around it, and the typed name shows which namespace is meant.
func askNamespaceRemoval(p *confirm.Prompter, ns string) bool {
	instead := "pass " + noPromptFlagName + " " + deleteNamespaceFlagName
	yes, cerr := p.Confirm(fmt.Sprintf("namespace %s holds nothing else -- remove the namespace too? [y/N] ", ns),
		confirm.Lenient, false, "the namespace removal", instead)
	if cerr != nil {
		fmt.Fprintf(os.Stderr, "warning: namespace %s was left in place, since it could not be asked about: %v\n", ns, cerr)
		return false
	}
	if !yes {
		fmt.Fprintf(os.Stderr, "remove: namespace %s left in place\n", ns)
		return false
	}
	matched, answered, nerr := p.AskName(fmt.Sprintf("type the namespace name (%s) to confirm its removal: ", ns), ns)
	switch {
	case nerr != nil:
		fmt.Fprintf(os.Stderr, "warning: namespace %s was left in place, since it could not be asked about: %v; %s instead\n", ns, nerr, instead)
	case !answered:
		fmt.Fprintf(os.Stderr, "warning: namespace %s was left in place, since no name was typed; %s instead\n", ns, instead)
	case !matched:
		fmt.Fprintf(os.Stderr, "remove: the name typed is not %s; namespace %s left in place\n", ns, ns)
	default:
		return true
	}
	return false
}
