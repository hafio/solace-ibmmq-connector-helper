package validate

import (
	"testing"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// TestCheckKubeCommandNowValidated pins the kubernetes command line on both
// sides of the module's check: kubernetes.cli, contextFile and context are the
// module's keys, so a value outside their grammar is its problem (Shared) and
// the tool adds no rule of its own on top; a line the module passes is clean.
func TestCheckKubeCommandNowValidated(t *testing.T) {
	run := func(edit func(*spec.Kubernetes)) []Issue {
		k := kubeOK()
		edit(k)
		errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: k, CheckKubernetes: true})
		return errs
	}
	for _, c := range []struct {
		name string
		edit func(*spec.Kubernetes)
		want string
	}{
		{"a cli that is not kubectl or oc", func(k *spec.Kubernetes) { k.CLI = "kubectl; rm -rf /" }, "env.yaml: kubernetes.cli: is a relative path"},
		{"a context file holding '$'", func(k *spec.Kubernetes) { k.ContextFile = "./$(id)/kc" }, "env.yaml: kubernetes.contextFile contains a character from the unsafe set"},
		{"a context holding a space", func(k *spec.Kubernetes) { k.Context = "prod x" }, "env.yaml: kubernetes.context: is not a context name"},
	} {
		errs := run(c.edit)
		if len(errs) != 1 || !errs[0].Shared || !hasErr(errs, c.want) {
			t.Errorf("%s: want the module's one error %q, got %v", c.name, c.want, errs)
		}
	}
	// Every client key stated and valid: the line the runner runs passes.
	if errs := run(func(k *spec.Kubernetes) { k.CLI, k.ContextFile, k.Context = "oc", `C:\Users\RUNNER~1\kc`, "prod" }); len(errs) != 0 {
		t.Errorf("a valid command line should not be rejected, got %v", errs)
	}
}

// TestCheckKubeCommandDefaultKubectlUnvalidated pins that a kubernetes section
// with no client key at all validates clean: the cli ParseEnv fills (kubectl)
// is the one the module's check sees.
func TestCheckKubeCommandDefaultKubectlUnvalidated(t *testing.T) {
	if errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: kubeOK(), CheckKubernetes: true}); len(errs) != 0 {
		t.Errorf("the default kubernetes command line should validate clean, got %v", errs)
	}
}

// TestCheckContainerCommandUnlistedBinaryRejected pins docker.context past the
// module's check: a context with a shell metacharacter is the module's one
// error, named by docker.context, and a plain one passes.
func TestCheckContainerCommandUnlistedBinaryRejected(t *testing.T) {
	d := dockerOK()
	d.Context = "-prod"
	e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: d, CheckDocker: true})
	if len(e) != 1 || !e[0].Shared || !hasErr(e, "docker.context") {
		t.Errorf("want the module's one error on docker.context, got %v", e)
	}
	// A variable reference is the tool's own refusal: the module takes any context word.
	d.Context = "${X}"
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: d, CheckDocker: true}); len(e) != 1 || e[0].Shared || !hasErr(e, "docker.context: holds '$'") {
		t.Errorf("a variable reference in docker.context is the tool's one error, got %v", e)
	}
	d.Context = "prod"
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: d, CheckDocker: true}); len(e) != 0 {
		t.Errorf("docker context prod should pass, got %v", e)
	}
}

// TestCheckPodmanCLI pins podman.cli against the module's client rule, the one
// docker.cli and kubernetes.cli are held to: any single program passes, an
// escalation wrapper, a flag, a relative path or several words are the module's
// one error named podman.cli, and an empty key is podman.
func TestCheckPodmanCLI(t *testing.T) {
	run := func(cli string) []Issue {
		p := podmanOK()
		p.CLI = cli
		errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Podman: p, CheckPodman: true})
		return errs
	}
	for _, ok := range []string{"", "podman", "podman-remote", "/usr/local/bin/podman"} {
		if errs := run(ok); len(errs) != 0 {
			t.Errorf("podman.cli %q should pass, got %v", ok, errs)
		}
	}
	for _, c := range []struct{ name, cli, want string }{
		{"escalation wrapper", "sudo", "podman.cli: is a privilege-escalation wrapper"},
		{"a flag", "-x", "podman.cli: starts with '-'"},
		{"relative path", "bin/podman", "podman.cli: is a relative path"},
		{"two words", "lima podman", "podman.cli: is not one word"},
		{"shell character", "podman;id", "podman.cli: is not one word"},
		{"NEL", "po\u0085dman", "podman.cli: is not one word"},
	} {
		errs := run(c.cli)
		if len(errs) != 1 || !errs[0].Shared || !hasErr(errs, c.want) {
			t.Errorf("%s: want the module's one error %q, got %v", c.name, c.want, errs)
		}
		if hasErr(errs, c.cli) {
			t.Errorf("%s: the value must not be shown, got %v", c.name, errs)
		}
	}
}
