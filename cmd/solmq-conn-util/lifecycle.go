package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"

	"github.com/hafio/go-deploy-utility/exitcode"
	"github.com/hafio/go-deploy-utility/kube"
	gdurunner "github.com/hafio/go-deploy-utility/runner"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/gen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/runner"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/validate"
)

// lifecycleNameRE is the DNS-1123 label every name a lifecycle verb or remove
// puts in an argv, a manifest or a file path must be: validate holds
// kubernetes.name, kubernetes.namespace and the docker/podman names to it, and
// these verbs read env.yaml without validating the rest of it, so the names are
// held to it here -- above all, none may start with '-' and be read as a flag,
// and none may hold a '/' and reach outside the quadlet directory.
var lifecycleNameRE = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// checkInstanceName holds one name a verb that skips validate reads from
// env.yaml to lifecycleNameRE and 63 characters, naming the key.
func checkInstanceName(field, v string) error {
	if !lifecycleNameRE.MatchString(v) || len(v) > 63 {
		return fmt.Errorf("%s %q is not a valid DNS-1123 label; run validate", field, v)
	}
	return nil
}

// runLifecycle implements start, stop and restart: the instance env.yaml names
// on the resolved platform, acted on in place. It reads env.yaml for the
// section's names and client keys only -- nothing is rendered, no credential is
// resolved and no store opened, so it runs with no -env variable exported --
// and, like deploy, runs the platform's read-only preflight probe first.
//
//   - kubernetes: stop scales the Deployment to 0, start back to
//     kubernetes.replicas, restart is `rollout restart`.
//   - docker: `<docker> stop|start|restart <docker.name>`; a created store is
//     decoded again on every start.
//   - podman: `systemctl [--user] stop|start|restart <name>.service`.
func runLifecycle(action string, args []string, a app) int {
	r := a.r
	fs := verbFlagSet(action)
	env := envFlag(fs)
	platform := platformFlag(fs)
	pos, err := collectFlagsAndDirs(fs, args)
	if err != nil {
		return flagExit(action, err)
	}
	if len(pos) > 0 {
		fmt.Fprintf(os.Stderr, "%s: unexpected argument %q (the platform is selected with --platform)\n", action, pos[0])
		fmt.Fprint(os.Stderr, verbUsage(action))
		return exitcode.Usage
	}
	e, lerr := loadEnvFile(*env)
	if lerr != nil {
		return usageExit(lerr)
	}
	name, perr := resolvePlatform(*platform, presentPlatforms(e), true, a.prompter)
	if perr != nil {
		return usageExit(perr)
	}
	noteClients(name, e)
	out := &capture{}
	switch name {
	case validate.PlatformKubernetes:
		k := e.Kubernetes
		if err := checkInstanceName("kubernetes.name", k.Name); err != nil {
			return usageExit(err)
		}
		if ns := k.Namespace; ns != "" {
			if err := checkInstanceName("kubernetes.namespace", ns); err != nil {
				return usageExit(err)
			}
		}
		kc, cerr := newKube(r, k, out)
		if cerr != nil {
			return errExit(cerr)
		}
		kprobes, kerr := runner.KubernetesProbes(action, k.Namespace, nil, false)
		if kerr != nil {
			return errExit(kerr)
		}
		if code, ok := preflight(action, name, kc, nil, kprobes, out); !ok {
			return code
		}
		switch action {
		case runner.ActionStop:
			_, err = kc.Scale(bg(), "deployment", k.Name, k.Namespace, 0)
		case runner.ActionStart:
			_, err = kc.Scale(bg(), "deployment", k.Name, k.Namespace, k.ReplicaCount())
		default:
			_, err = kc.RolloutRestart(bg(), "deployment", k.Name, k.Namespace)
		}
		// start and restart wait for the pods to roll; stop has nothing to wait for.
		if err == nil && action != runner.ActionStop {
			err = waitForRollout(kc, k, out)
		}
	case validate.PlatformDocker:
		d := e.Docker
		if err := checkInstanceName("docker.name", d.Name); err != nil {
			return usageExit(err)
		}
		dc, cerr := newDocker(r, d, out)
		if cerr != nil {
			return errExit(cerr)
		}
		if code, ok := preflight(action, name, nil, dc, nil, out); !ok {
			return code
		}
		switch action {
		case runner.ActionStop:
			_, err = dc.Stop(bg(), d.Name)
		case runner.ActionStart:
			_, err = dc.Start(bg(), d.Name)
		default:
			_, err = dc.Restart(bg(), d.Name)
		}
	default:
		p := e.Podman
		if err := checkInstanceName("podman.name", p.Name); err != nil {
			return usageExit(err)
		}
		sc, serr := runner.ResolveQuadletScope(a.host.scope, p.Rootful)
		if serr != nil {
			return errExit(serr)
		}
		ec, eerr := newPodmanEngine(r, p, sc, out)
		if eerr != nil {
			return errExit(eerr)
		}
		sd, derr := newSystemd(r, sc, out)
		if derr != nil {
			return errExit(derr)
		}
		if code, ok := preflight(action, name, nil, ec, nil, out); !ok {
			return code
		}
		service := gen.PodmanServiceName(p.Name)
		switch action {
		case runner.ActionStop:
			_, err = sd.Stop(bg(), service)
		case runner.ActionStart:
			_, err = sd.Start(bg(), service)
		default:
			_, err = sd.Restart(bg(), service)
		}
	}
	return report(action, name, out.Take(), err)
}

// waitForRollout waits until the Deployment has rolled out (kube.Client.RolloutStatus, up
// to kube.DefaultRolloutTimeout), after a deploy's apply and after start and restart. What
// the wait printed lands in out, the capture the client writes to, so the one ok:/error:
// line at the end still reports everything.
//
// The wait is a convenience, and the change is already applied: when kubectl refuses
// it (runner.ErrRefused) the result is a warning written to out and a success, since a
// rollout this identity may not watch is no failed deploy. A timeout or a rollout that
// fails is an error, exit 1.
func waitForRollout(kc *kube.Client, k *spec.Kubernetes, out *capture) error {
	name, ns := k.Name, k.Namespace
	_, werr := kc.RolloutStatus(bg(), "deployment", name, ns, kube.DefaultRolloutTimeout)
	switch {
	case werr == nil:
		return nil
	case errors.Is(werr, gdurunner.ErrRefused):
		fmt.Fprintf(out, "\nwarning: the wait for deployment/%s to roll out was refused, so it was not watched; "+
			"the change was applied\n", name)
		return nil
	}
	return fmt.Errorf("deployment/%s did not finish rolling out: %w", name, werr)
}
