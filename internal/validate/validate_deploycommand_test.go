package validate

import (
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/execguard"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// approved builds the --allow-command approvals a test hands to Context, failing
// the test on a value Approve refuses.
func approved(t *testing.T, names ...string) execguard.Approvals {
	t.Helper()
	a, err := execguard.Approve("solmq-conn-util", names)
	if err != nil {
		t.Fatalf("Approve(%v) = %v", names, err)
	}
	return a
}

// TestCommandRulesPerPlatform pins the one Rules value per command line: the
// cli key the messages name, the platform as scope, and AllowedCommands as the
// source of Allowed (copied, so a caller cannot widen the package's list). An
// unknown platform has no allowlist, which the guard reports rather than
// accepting anything.
func TestCommandRulesPerPlatform(t *testing.T) {
	for platform, allowed := range AllowedCommands {
		r := CommandRules(platform)
		if r.Field != platform+".cli" || r.Scope != platform || r.Subword != "" || strings.Join(r.Allowed, ",") != strings.Join(allowed, ",") {
			t.Errorf("CommandRules(%q) = %+v, want field %s.cli, scope %s, allowed %v and no subword", platform, r, platform, platform, allowed)
		}
	}
	r := CommandRules(PlatformKubernetes)
	r.Allowed[0] = "curl"
	if AllowedCommands[PlatformKubernetes][0] != "kubectl" {
		t.Error("CommandRules must copy AllowedCommands, not alias it")
	}
	if err := execguard.Check(CommandRules("nomad"), []string{"nomad"}, execguard.Approvals{}); err == nil ||
		!strings.Contains(err.Error(), "Rules.Allowed is empty for nomad.cli") {
		t.Errorf("an unknown platform must fail as a wiring error, got %v", err)
	}
}

// TestCommandGuardMessages pins what the shared guard says for each mistake a
// command line can hold, through GuardCommand: the words come from execguard,
// and the refused entry is named by the key it was written in -- the cli, the
// context file, the context, or the --command flag -- never by an argv index.
// A blank --command is named as the flag, never as a cli key. A message with no
// index, or an entry no key names, keeps the guard's words.
func TestCommandGuardMessages(t *testing.T) {
	override := func(line string) spec.Command { return spec.OverrideCommand("--command", line) }
	cases := []struct {
		name     string
		platform string
		cmd      spec.Command
		want     string
	}{
		{"path", PlatformKubernetes, spec.SectionCommand("kubernetes", "/tmp/evil", "", ""),
			`kubernetes.cli = "/tmp/evil" must be a bare binary name, not a path`},
		{"unlisted binary", PlatformKubernetes, spec.SectionCommand("kubernetes", "curl", "", ""),
			`kubernetes.cli = "curl" is not a binary this tool runs: allowed on kubernetes are kubectl, oc -- correct the env file, or approve this one for a single run with --allow-command curl`},
		{"end of flags", PlatformKubernetes, override("kubectl --"),
			`--command = "--" is not allowed: end-of-flags`},
		{"bare word", PlatformKubernetes, override("kubectl delete"),
			`--command = "delete" is not allowed in subcommand position`},
		{"empty", PlatformKubernetes, spec.SectionCommand("kubernetes", "", "", ""),
			`kubernetes.cli is empty: it must name the binary to run (one of: kubectl, oc)`},
		{"blank --command on podman, which has no cli key", PlatformPodman, override("  "),
			`--command is empty: it must name the binary to run`},
		{"blank --command on kubernetes", PlatformKubernetes, override(" "),
			`--command is empty: it must name the binary to run (one of: kubectl, oc)`},
		{"unsafe character in the context", PlatformDocker, spec.SectionCommand("docker", "docker", "", "$(evil)"),
			`docker.context = "$(evil)" contains "$", which is not allowed in a command token`},
		{"context file with a space", PlatformKubernetes, spec.SectionCommand("kubernetes", "kubectl", "/home/u/my kube/config", ""),
			`kubernetes.contextFile = "/home/u/my kube/config" contains whitespace inside one argument`},
		{"sudo is an escalator", PlatformPodman, override("sudo podman"),
			`--command = "sudo" is a privilege-escalation wrapper (sudo), which is never permitted in a command, not even with --allow-command`},
		{"sudo after argv0", PlatformDocker, spec.SectionCommand("docker", "docker sudo", "", ""),
			`docker.cli = "sudo" is a privilege-escalation wrapper (sudo)`},
		{"no key for the entry", PlatformKubernetes, spec.Command{Argv: []string{"curl"}},
			`kubernetes.cli[0] = "curl" is not a binary this tool runs`},
		{"no index in the message", "nomad", spec.Command{Argv: []string{"nomad"}, Keys: []string{"nomad.cli"}},
			`Rules.Allowed is empty for nomad.cli`},
	}
	for _, c := range cases {
		err := GuardCommand(c.platform, c.cmd, execguard.Approvals{})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: GuardCommand(%q) = %v, want it to contain %q", c.name, c.cmd.Argv, err, c.want)
		}
	}
	if err := GuardCommand(PlatformKubernetes, spec.SectionCommand("kubernetes", "kubectl", "/k/config", "prod"), execguard.Approvals{}); err != nil {
		t.Errorf("a valid line must pass, got %v", err)
	}
}

// TestCommandGuardAccepts pins what the guard now lets through that the old gate
// refused: an embedded tilde (a Windows 8.3 short name in a flag value) and a
// ".Exe" suffix in any case, next to the plain forms.
func TestCommandGuardAccepts(t *testing.T) {
	for _, c := range []struct{ platform, cmd string }{
		{PlatformKubernetes, "kubectl"},
		{PlatformKubernetes, "oc"},
		{PlatformKubernetes, "kubectl --context prod -n ns"},
		{PlatformDocker, "docker --context foo"},
		{PlatformPodman, "podman"},
		{PlatformKubernetes, "kubectl.exe"},
		{PlatformKubernetes, "kubectl.Exe"},
		{PlatformKubernetes, "kubectl --kubeconfig=C:/RUNNER~1/config"},
		{PlatformKubernetes, "kubectl --kubeconfig C:/PROGRA~1/kube/config"},
	} {
		if err := execguard.Check(CommandRules(c.platform), strings.Fields(c.cmd), execguard.Approvals{}); err != nil {
			t.Errorf("%s %q must be accepted, got %v", c.platform, c.cmd, err)
		}
	}
	if err := execguard.Check(CommandRules(PlatformKubernetes), []string{"kubectl", "--kubeconfig", "~/kc"}, execguard.Approvals{}); err == nil ||
		!strings.Contains(err.Error(), "starts with '~'") {
		t.Errorf("a leading tilde must still be refused, got %v", err)
	}
}

// TestCheckKubeCommandNowValidated pins the kubernetes command line on both
// sides of the module's check: kubernetes.cli, contextFile and context are the
// module's keys, so a value outside their grammar is its problem (Shared) and
// the tool's command guard stays quiet on it; a line the module passes is still
// held to the guard, the same one deploy applies.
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
		{"a cli that is not kubectl or oc", func(k *spec.Kubernetes) { k.CLI = "kubectl; rm -rf /" }, "env.yaml: kubernetes.cli: must be empty, kubectl or oc"},
		{"a context file holding '$'", func(k *spec.Kubernetes) { k.ContextFile = "./$(id)/kc" }, "env.yaml: kubernetes.contextFile contains a character from the unsafe set"},
		{"a context holding a space", func(k *spec.Kubernetes) { k.Context = "prod x" }, "env.yaml: kubernetes.context: is not a context name"},
	} {
		errs := run(c.edit)
		if len(errs) != 1 || !errs[0].Shared || !hasErr(errs, c.want) {
			t.Errorf("%s: want the module's one error %q, got %v", c.name, c.want, errs)
		}
		if hasErr(errs, "kubernetes.cli =") || hasErr(errs, "kubernetes.contextFile =") || hasErr(errs, "kubernetes.context =") {
			t.Errorf("%s: the command guard must stay quiet on a key the module refused, got %v", c.name, errs)
		}
	}
	// Every client key stated and valid: the line the runner runs passes.
	if errs := run(func(k *spec.Kubernetes) { k.CLI, k.ContextFile, k.Context = "oc", `C:\Users\RUNNER~1\kc`, "prod" }); len(errs) != 0 {
		t.Errorf("a valid command line should not be rejected, got %v", errs)
	}
}

// TestCheckKubeCommandDefaultKubectlUnvalidated pins that a kubernetes section
// with no client key at all validates clean: the cli ParseEnv fills (kubectl)
// is the one the module's check sees and the line the guard holds.
func TestCheckKubeCommandDefaultKubectlUnvalidated(t *testing.T) {
	if errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: kubeOK(), CheckKubernetes: true}); len(errs) != 0 {
		t.Errorf("the default kubernetes command line should validate clean, got %v", errs)
	}
	if got := kubeOK().CommandLine().String(); got != spec.DefaultKubeCommand {
		t.Errorf("CommandLine() = %q, want %q", got, spec.DefaultKubeCommand)
	}
}

// TestContextAllowCommandsHonored covers Context.AllowCommands now that the cli
// keys are the module's: docker.cli takes docker and kubernetes.cli kubectl or
// oc, so an operator's --allow-command approval cannot widen them -- a chained
// binary is refused by the module whatever the approvals say, and the guard
// stays quiet on it. A privilege-escalation wrapper cannot even be approved.
func TestContextAllowCommandsHonored(t *testing.T) {
	lima := approved(t, "lima")

	d := dockerOK()
	d.CLI = "lima"
	for _, allow := range []execguard.Approvals{{}, lima} {
		e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: d, CheckDocker: true, AllowCommands: allow})
		if len(e) != 1 || !e[0].Shared || !hasErr(e, "env.yaml: docker.cli: must be empty or docker") {
			t.Errorf("docker.cli lima must be the module's one error, approved or not, got %v", e)
		}
	}
	k := kubeOK()
	k.CLI = "lima"
	for _, allow := range []execguard.Approvals{{}, lima} {
		e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: k, CheckKubernetes: true, AllowCommands: allow})
		if len(e) != 1 || !e[0].Shared || !hasErr(e, "env.yaml: kubernetes.cli: must be empty, kubectl or oc") {
			t.Errorf("kubernetes.cli lima must be the module's one error, approved or not, got %v", e)
		}
	}
	// An approval is still threaded to the guard: a valid line passes with it.
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: dockerOK(), CheckDocker: true, AllowCommands: lima}); len(e) != 0 {
		t.Errorf("a valid docker line with an approval should pass, got %v", e)
	}
	if _, err := execguard.Approve("solmq-conn-util", []string{"sudo"}); err == nil || !strings.Contains(err.Error(), "sudo solmq-conn-util") {
		t.Errorf("approving sudo must be refused with the run-it-under-sudo advice, got %v", err)
	}
}

// TestCheckContainerCommandUnlistedBinaryRejected pins the docker command line
// past the module's check: docker.context takes any word without a control
// character or a leading '-', so the tool's guard holds the line the runner
// runs -- a context with a shell metacharacter is refused there, named by
// docker.context. Podman has no client key: its line is always podman.
func TestCheckContainerCommandUnlistedBinaryRejected(t *testing.T) {
	d := dockerOK()
	d.Context = "prod;id"
	e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: d, CheckDocker: true})
	if len(e) != 1 || e[0].Shared || !hasErr(e, `docker.context = "prod;id" contains ";", which is not allowed in a command token`) {
		t.Errorf("want the guard's one error on the docker line, got %v", e)
	}
	d.Context = "prod"
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: d, CheckDocker: true}); len(e) != 0 {
		t.Errorf("docker --context prod should pass, got %v", e)
	}
	if got := podmanOK().CommandLine().String(); got != spec.DefaultPodmanCommand {
		t.Errorf("podman CommandLine() = %q, want %q", got, spec.DefaultPodmanCommand)
	}
}
