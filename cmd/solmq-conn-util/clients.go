package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/hafio/go-deploy-utility/containercli"
	"github.com/hafio/go-deploy-utility/exitcode"
	"github.com/hafio/go-deploy-utility/kube"
	"github.com/hafio/go-deploy-utility/podman"
	gdurunner "github.com/hafio/go-deploy-utility/runner"
	"github.com/hafio/go-deploy-utility/systemd"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/runner"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/validate"
)

// This file is where the module's clients are built from an env.yaml section and
// the run's Runner. Every command that reaches an engine, kubectl or systemctl goes
// through one of them; nothing in this package builds a command line.
//
// A client writes the child's streams to the writer it was built with. Where a
// command prints what the engine said as part of its own report (deploy, remove,
// the lifecycle verbs), the writer is a capture, and the text it holds goes to
// report afterwards, the way the old wrappers returned it. Where a command parses
// an answer, the client's methods return it decoded or as bytes, and the writer is
// nil (the streams are discarded) or a capture whose text is kept for an error.

// capture is a writer that keeps what a client's command wrote, both streams in the
// order they arrived. It is safe for concurrent use, since the status workers each
// build a client of their own but a test may share one.
type capture struct {
	mu sync.Mutex
	b  bytes.Buffer
	// live, when set, also receives everything written, as it arrives, so the child's output
	// shows while it runs and the buffer is only for code that reads it.
	live io.Writer
}

// Write keeps p.
func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live != nil {
		_, _ = c.live.Write(p)
	}
	return c.b.Write(p)
}

// String is what was written so far.
func (c *capture) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.b.String()
}

// Take is String, and forgets it.
func (c *capture) Take() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.b.String()
	c.b.Reset()
	return s
}

// setupOf is the module's Setup for run r with both streams on w. w may be nil,
// which discards them (a nil io.Writer, never a typed nil: pass the literal nil).
func setupOf(r gdurunner.Runner, w io.Writer) gdurunner.Setup {
	return gdurunner.Setup{Runner: r, Stdout: w, Stderr: w}
}

// clientErr marks a refusal of a client's configuration as a usage error, since what
// it refuses came from env.yaml: exit 2 wherever it surfaces.
func clientErr(err error) error {
	if err == nil {
		return nil
	}
	return exitcode.AsUsage(err)
}

// kubeConfig is the kube.Config the kubernetes section's client keys write. A nil
// section is the defaults. A backslash in the context file, as a Windows path
// writes it, becomes '/', which every kubectl reads the same.
func kubeConfig(k *spec.Kubernetes) kube.Config {
	if k == nil {
		return kube.Config{}
	}
	return kube.Config{CLI: k.CLI, ContextFile: strings.ReplaceAll(k.ContextFile, `\`, "/"), Context: k.Context}
}

// dockerConfig is the containercli.Config the docker section's client keys write
// (cli, compose, context). A nil section is the defaults.
func dockerConfig(d *spec.Docker) containercli.Config {
	c := containercli.Config{Engine: containercli.Docker}
	if d != nil {
		c.CLI, c.Compose, c.Context = d.CLI, d.Compose, d.Context
	}
	return c
}

// podmanEngineConfig is the containercli.Config of podman's own engine commands
// (info, ps, inspect, stats, pull): podman.cli, and whether the scope is rootless
// (which picks the hint a failed `podman info` carries) with its session.
func podmanEngineConfig(p *spec.Podman, sc runner.QuadletScope) containercli.Config {
	c := containercli.Config{Engine: containercli.Podman, Rootless: sc.UserMode, Env: sc.Env}
	if p != nil {
		c.CLI = p.CLI
	}
	return c
}

// podmanConfig is the podman.Config of the secret, version and id-map commands:
// podman.cli and the scope's session.
func podmanConfig(p *spec.Podman, sc runner.QuadletScope) podman.Config {
	c := podman.Config{Env: sc.Env}
	if p != nil {
		c.CLI = p.CLI
	}
	return c
}

// newKube builds the kubectl client of the section, writing to w, and carrying context (the
// run's pinned one, see pinKubernetes) as --context unless that is empty. The error is a
// usage error.
func newKube(r gdurunner.Runner, k *spec.Kubernetes, context string, w io.Writer) (*kube.Client, error) {
	cfg := kubeConfig(k)
	if context != "" {
		cfg.Context = context
	}
	c, err := kube.New(setupOf(r, w), cfg)
	return c, clientErr(err)
}

// noContextNote is what the platform line says when the kubeconfig has no current context.
const noContextNote = "no kubeconfig context; acting as the pod's service account"

// contextReadError marks the failure to read the kubeconfig context: a failure of the live
// system, exit 1 on every command, where the other errors of an instance session are usage
// errors (exit 2).
type contextReadError struct{ err error }

func (e *contextReadError) Error() string { return e.err.Error() }
func (e *contextReadError) Unwrap() error { return e.err }

// sessionFail is the closing failure of a read verb whose instance session could not be
// built: exit 1 for a context that cannot be read, exit 2 for anything else.
func (a *app) sessionFail(what string, err error) int {
	var ce *contextReadError
	if errors.As(err, &ce) {
		return a.finish(what, err)
	}
	return a.failUsage(what, err)
}

// pinKubernetes reads the one Kubernetes context of the run, once, before any client of the
// run is built: kubernetes.context when the section sets it, otherwise the session's current
// context (kube.Client.Pin), kept in a.kubeContext for newKube to carry on every call. No
// kubeconfig context at all, as inside a pod on its service account, is not an error: it
// returns the empty name, and the run goes on unpinned. Any other failure is the run's error.
func (a *app) pinKubernetes(k *spec.Kubernetes) (string, error) {
	c, err := newKube(a.r, k, "", nil)
	if err != nil {
		return "", err
	}
	pinned, _, perr := c.Pin(bg())
	switch {
	case errors.Is(perr, gdurunner.ErrNoContext):
		a.kubeContext = ""
	case perr != nil:
		return "", &contextReadError{fmt.Errorf("the kubeconfig context could not be read: %w\nset kubernetes.context in env.yaml, or fix the kubeconfig", perr)}
	default:
		a.kubeContext = pinned.Context()
	}
	return a.kubeContext, nil
}

// kubeClient is newKube for a client of this run: the run's pinned context on every call.
func (a *app) kubeClient(k *spec.Kubernetes, w io.Writer) (*kube.Client, error) {
	return newKube(a.r, k, a.kubeContext, w)
}

// newDocker builds the docker client of the section, writing to w. The error is a
// usage error.
func newDocker(r gdurunner.Runner, d *spec.Docker, w io.Writer) (*containercli.Client, error) {
	c, err := containercli.New(setupOf(r, w), dockerConfig(d))
	return c, clientErr(err)
}

// newPodmanEngine builds the engine client for podman (info, ps, inspect, stats,
// pull), writing to w. The error is a usage error.
func newPodmanEngine(r gdurunner.Runner, p *spec.Podman, sc runner.QuadletScope, w io.Writer) (*containercli.Client, error) {
	c, err := containercli.New(setupOf(r, w), podmanEngineConfig(p, sc))
	return c, clientErr(err)
}

// newPodman builds the podman client (secrets, version, id maps), writing to w. The
// error is a usage error.
func newPodman(r gdurunner.Runner, p *spec.Podman, sc runner.QuadletScope, w io.Writer) (*podman.Client, error) {
	c, err := podman.New(setupOf(r, w), podmanConfig(p, sc))
	return c, clientErr(err)
}

// newSystemd builds the systemctl and loginctl client of the scope, writing to w.
func newSystemd(r gdurunner.Runner, sc runner.QuadletScope, w io.Writer) (*systemd.Client, error) {
	return systemd.New(setupOf(r, w), systemd.Config{User: sc.UserMode, Env: sc.Env})
}

// clientNotices says, for each client key of the platform's section that names a
// program other than the standard one, which program runs in its place, worded by
// the module ("kubernetes.cli: running /opt/bin/kubectl in place of kubectl"). The
// section is e's, nil for none. It builds nothing and runs nothing.
func clientNotices(platform string, e *spec.Env) []string {
	var out []string
	if e == nil {
		return nil
	}
	add := func(key, notice string) {
		if notice != "" {
			out = append(out, key+": "+notice)
		}
	}
	switch platform {
	case validate.PlatformKubernetes:
		add("kubernetes.cli", kubeConfig(e.Kubernetes).Notice())
	case validate.PlatformDocker:
		add("docker.cli", dockerConfig(e.Docker).Notice())
	case validate.PlatformPodman:
		add("podman.cli", podmanEngineConfig(e.Podman, runner.QuadletScope{}).Notice())
	}
	return out
}

// noteClients prints each clientNotices line as an [info] row on stderr. A command
// calls it once per run, after the env file is read and the platform is settled and
// before the first client runs.
func (a *app) noteClients(platform string, e *spec.Env) {
	s := a.progress()
	for _, n := range clientNotices(platform, e) {
		s.Info("%s", n)
	}
}
