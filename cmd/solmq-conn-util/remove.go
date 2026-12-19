package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/hafio/go-deploy-utility/containerart/compose"
	"github.com/hafio/go-deploy-utility/containercli"
	"github.com/hafio/go-deploy-utility/exitcode"
	"github.com/hafio/go-deploy-utility/kube"
	gdurunner "github.com/hafio/go-deploy-utility/runner"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/gen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/podmangen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/runner"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/validate"
)

// This file is remove: the instance an env.yaml names, torn down by name. Only
// validate, generate and deploy need the whole env file; remove reads the file
// runAction decoded strictly and derives what to delete from the keys it
// states (gen.KubernetesRemoveSet, compose.Teardown, gen.PodmanRemoveSecrets),
// renders nothing, resolves no credential and opens no store. Neither the shared
// module's check nor the tool's own rules run, so a file holding only the names
// is enough, a part it leaves out is left out of the teardown, and a value
// either check would refuse does not stop it. Every object is found by its
// derived name, never by label, and one that is not there is no error. A file
// other than the one used to deploy removes what that file names. The
// platform's section is present: resolvePlatform demands it for remove. Each
// name a remove puts on a command line was held by checkRemoveNames, which
// runAction calls before the confirmation.

// checkRemoveNames holds what remove reads from env.yaml for the platform before
// it asks or runs anything: each name it puts on a command line to a DNS-1123
// label (checkInstanceName), docker.projectName to a compose project name, and
// on kubernetes the namespace the set needs (gen.KubernetesRemoveSet). A file
// remove would refuse is so refused before the question, not after a yes.
func checkRemoveNames(platform string, e *spec.Env) error {
	switch platform {
	case validate.PlatformKubernetes:
		if err := checkInstanceName("kubernetes.name", e.Kubernetes.Name); err != nil {
			return err
		}
		set, err := gen.KubernetesRemoveSet(e)
		if err != nil {
			return err
		}
		if err := checkInstanceName("kubernetes.namespace", set.Namespace); err != nil {
			return err
		}
		// A name the module will not write in the delete manifest is refused
		// here too, before the question rather than after it.
		_, err = set.Manifest()
		return err
	case validate.PlatformDocker:
		if err := checkInstanceName("docker.name", e.Docker.Name); err != nil {
			return err
		}
		if p := e.Docker.ProjectName; !compose.ValidProject(p) {
			return fmt.Errorf("docker.projectName %q is not a compose project name (lower-case letters, digits, '_' and '-', starting with a letter or digit); run validate", p)
		}
		return nil
	case validate.PlatformPodman:
		return checkInstanceName("podman.name", e.Podman.Name)
	}
	return nil
}

// removeKubernetes deletes the objects the file names (gen.KubernetesRemoveSet)
// with one kube.Client.Delete (`delete -f - --ignore-not-found`), after asking delete of
// exactly the kinds in that set, then offers the namespace (removeNamespace),
// counting the same set as the instance's own. A file without
// kubernetes.namespace was refused by checkRemoveNames: remove deletes where the
// instance was deployed, and only the file can say where that is.
func removeKubernetes(o actionOpts, e *spec.Env, r gdurunner.Runner) int {
	k := e.Kubernetes
	set, serr := gen.KubernetesRemoveSet(e)
	if serr != nil {
		return o.a.failUsage(o.action+" "+tgtKubernetes, serr)
	}
	manifest, merr := set.Manifest()
	if merr != nil {
		return o.a.failUsage(o.action+" "+tgtKubernetes, merr)
	}
	out := o.a.capture()
	kc, cerr := o.a.kubeClient(k, out)
	if cerr != nil {
		return o.a.fail(o.action+" "+tgtKubernetes, cerr)
	}
	kprobes, kerr := runner.KubernetesProbes(o.action, set.Namespace, set.Objects, set.PV != "")
	if kerr != nil {
		return o.a.fail(o.action+" "+tgtKubernetes, kerr)
	}
	if code, ok := o.a.preflight(o.action, validate.PlatformKubernetes, kc, nil, kprobes); !ok {
		return code
	}
	// The set holds no Namespace and no CustomResourceDefinition, which Delete refuses.
	_, rerr := kc.Delete(bg(), []byte(manifest), kube.DeleteOptions{})
	if errors.Is(rerr, gdurunner.ErrTimedOut) {
		// The bound ran out: the deletion goes on in the cluster, so the namespace is kept
		// without a question and nothing more is deleted. Remove again finishes the job.
		o.a.deletionContinues()
		o.a.progress().Warn("namespace %s kept: a delete was still in progress", set.Namespace)
		return o.a.closeFailed(o.action + " " + tgtKubernetes)
	}
	if rerr != nil {
		// A failed teardown leaves the namespace alone: whatever did not come
		// down is still in there.
		return o.a.finish(o.action+" "+tgtKubernetes, rerr)
	}
	// The namespace offer follows the delete; its rows say what became of the namespace and
	// the closing line is the command's.
	if code := removeNamespace(kc, o, k, set.Objects); code != 0 {
		return o.a.closeFailed(o.action + " " + tgtKubernetes)
	}
	return o.a.finish(o.action+" "+tgtKubernetes, nil)
}

// deletionContinues says that a delete's bound ran out: kubectl stopped waiting
// (kube.DefaultDeleteTimeout), and the deletion it asked for goes on in the cluster.
func (a *app) deletionContinues() {
	a.progress().Fail("the deletion was asked for and goes on in the cluster: kubectl stopped waiting after %ds\n"+
		"run remove again to see whether it has finished", int(kube.DefaultDeleteTimeout.Seconds()))
}

// closeFailed is the closing line of a command whose cause is already on the screen as rows:
// "[fail] <what>", exit 1.
func (a *app) closeFailed(what string) int {
	a.progress().Fail("%s", what)
	return exitcode.Failure
}

// removeDocker takes the compose project down with a file naming only the
// project and its service (compose.Teardown): `docker compose down` removes
// the container and the project's network, and reads no credential. It reads
// docker.name, docker.projectName and the client keys.
func removeDocker(o actionOpts, e *spec.Env, r gdurunner.Runner) int {
	d := e.Docker
	file, terr := compose.Teardown(d.ProjectName, d.Name)
	if terr != nil {
		return o.a.failUsage(o.action+" "+tgtDocker, terr)
	}
	out := o.a.capture()
	dc, derr := newDocker(r, d, out)
	if derr != nil {
		return o.a.fail(o.action+" "+tgtDocker, derr)
	}
	if code, ok := o.a.preflight(o.action, validate.PlatformDocker, nil, dc, nil); !ok {
		return code
	}
	_, rerr := dc.ComposeDown(bg(), containercli.ComposeOptions{File: file, Project: d.ProjectName, Dir: envDirOf(o.envPath)})
	if rerr == nil {
		rerr = containerGone(dc, d.Name)
	}
	return o.a.finish(o.action+" "+tgtDocker, rerr)
}

// removePodman stops the service, removes its unit and reloads the generator,
// then deletes the instance's secrets from podman's store: those env.yaml names
// plus those the deployed unit names, read before the unit is deleted
// (gen.PodmanRemoveSecrets). It reads podman.name, podman.rootful (which manager
// and quadlet directory) and, when stated, the credentials, logging.syslog and
// tls.stores. A remove can be repeated: the unit's load state is read first, and a
// unit that is not found is never stopped: its file, if one is on disk, is removed and
// systemd reloaded. The secrets go
// last, only after the unit is gone and the engine confirms the container is gone;
// with no unit file they are the ones env.yaml derives, and podman ignores a name
// that is not in its store. Leaving credential or key material behind is worth
// reporting even when the teardown itself succeeded.
func removePodman(o actionOpts, e *spec.Env, r gdurunner.Runner) int {
	p := e.Podman
	// The refusals from the rootless rule and the quadlet directory exit 2, a
	// session that cannot be repaired exits 1: see runner.ResolveQuadletScope.
	sc, serr := runner.ResolveQuadletScope(o.host.scope, p.Rootful)
	if serr != nil {
		return o.a.fail(o.action+" "+tgtPodman, serr)
	}
	out := o.a.capture()
	ec, eerr := newPodmanEngine(r, p, sc, out)
	if eerr != nil {
		return o.a.fail(o.action+" "+tgtPodman, eerr)
	}
	pc, perr := newPodman(r, p, sc, out)
	if perr != nil {
		return o.a.fail(o.action+" "+tgtPodman, perr)
	}
	sd, derr := newSystemd(r, sc, out)
	if derr != nil {
		return o.a.fail(o.action+" "+tgtPodman, derr)
	}
	if code, ok := o.a.preflight(o.action, validate.PlatformPodman, nil, ec, nil); !ok {
		return code
	}
	s := o.a.progress()
	unitFile := podmangen.UnitFilename(p.Name)
	service := gen.PodmanServiceName(p.Name)
	unit, onDisk := "", true
	if b, err := os.ReadFile(filepath.Join(sc.Dir, unitFile)); err == nil {
		unit = string(b)
	} else if errors.Is(err, fs.ErrNotExist) {
		onDisk = false
	}
	state, _, lerr := sd.LoadState(bg(), service)
	if lerr != nil {
		return o.a.finish(o.action+" "+tgtPodman, lerr)
	}
	switch {
	case state == unitNotFound && onDisk:
		// systemd does not know the unit, so there is nothing to stop; the file is removed and
		// the generator reloaded so systemd forgets it too.
		s.Info("%s is not loaded; nothing to stop", service)
		if err := os.Remove(filepath.Join(sc.Dir, unitFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return o.a.finish(o.action+" "+tgtPodman, fmt.Errorf("removing unit %s: %w", unitFile, err))
		}
		if _, err := sd.DaemonReload(bg()); err != nil {
			return o.a.finish(o.action+" "+tgtPodman, fmt.Errorf("systemctl daemon-reload: %w", err))
		}
	case state == unitNotFound:
		s.Info("%s is not installed; nothing to stop", service)
	default:
		if rerr := runner.PodmanRemove(bg(), sd, sc.Dir, []string{service}, []string{unitFile}); rerr != nil {
			// The unit is not confirmed gone, so no secret it mounts is removed.
			return o.a.finish(o.action+" "+tgtPodman, rerr)
		}
	}
	if gerr := containerGone(ec, p.Name); gerr != nil {
		return o.a.finish(o.action+" "+tgtPodman, gerr)
	}
	if !onDisk {
		s.Info("no unit file; removing the secrets the env file names")
	}
	_, serr2 := pc.RemoveSecrets(bg(), gen.PodmanRemoveSecrets(e, unit)...)
	return o.a.finish(o.action+" "+tgtPodman, serr2)
}

// unitNotFound is the LoadState of a unit systemd has no file for.
const unitNotFound = "not-found"

// containerGone asks the engine whether the container name is gone after a remove: nil when
// it is, an error that says what to do when it is still there or the engine cannot say.
func containerGone(c *containercli.Client, name string) error {
	_, _, err := c.With(nil, nil).Inspect(bg(), name)
	switch {
	case err == nil:
		return fmt.Errorf("container %s is still there after the remove; remove it with the engine (rm -f %s), then run remove again", name, name)
	case errors.Is(err, gdurunner.ErrNotFound):
		return nil
	}
	return fmt.Errorf("could not check that container %s is gone: %w", name, err)
}
