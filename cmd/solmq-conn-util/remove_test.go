package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// remove reads the instance env.yaml decoded strictly and derives what to delete
// from the keys it states (remove.go), as start, stop, restart, status, logs and
// cli read only the keys they use: only validate, generate and deploy need the
// whole file. The seam tests of remove that came before this file stay in
// main_test.go, section g; what each set holds is pinned in internal/gen
// (TestKubernetesRemoveSet, TestPodmanRemoveSecrets).

// The bare env files every verb but validate, generate and deploy runs from: the
// platform's section with the instance's names, and nothing else -- no image, no
// timezone, no workflow beside it. A kubernetes remove needs
// kubernetes.namespace, the namespace the instance was deployed to
// (TestRemoveKubernetesNeedsTheNamespace); the other verbs take the context's.
const (
	minimalKubeEnv   = "kubernetes:\n  name: solmq-connector\n  namespace: solace-connectors\n"
	minimalDockerEnv = "docker:\n  name: solmq-conn\n"
	minimalPodmanEnv = "podman:\n  name: solmq-conn\n"
)

// kubeTeardownObjects is what a remove of kubeEnv deletes, as teardownObjects
// lists it: kubeEnv states the names alone, so the Deployment and the ConfigMap
// (gen.KubernetesRemoveSet), in the instance's namespace, and no Namespace.
var kubeTeardownObjects = inNS(
	"Deployment/solmq-connector",
	"ConfigMap/solmq-connector-config",
)

// teardownObjects lists the documents of a teardown manifest in order, each as
// kind/name, followed by " -n <namespace>" when the document carries one. The
// module writes the kind bare and the name and namespace quoted
// (kubernetes.Manifest.Refs); the quotes are dropped here.
func teardownObjects(manifest string) []string {
	var out []string
	for _, doc := range strings.Split(manifest, "---\n") {
		var kind, name, ns string
		for _, ln := range strings.Split(doc, "\n") {
			switch {
			case strings.HasPrefix(ln, "kind: "):
				kind = strings.TrimPrefix(ln, "kind: ")
			case strings.HasPrefix(ln, "  name: "):
				name = strings.Trim(strings.TrimPrefix(ln, "  name: "), `"`)
			case strings.HasPrefix(ln, "  namespace: "):
				ns = strings.Trim(strings.TrimPrefix(ln, "  namespace: "), `"`)
			}
		}
		obj := kind + "/" + name
		if ns != "" {
			obj += " -n " + ns
		}
		out = append(out, obj)
	}
	return out
}

// inNS writes each kind/name as teardownObjects lists an object of the
// solace-connectors namespace.
func inNS(objs ...string) []string {
	out := make([]string, len(objs))
	for i, o := range objs {
		out[i] = o + " -n solace-connectors"
	}
	return out
}

// runMinimalEnvVerbs runs every verb but validate, generate and deploy on
// platform against an env.yaml holding section alone: remove (with --no-prompt),
// start, stop and restart exit 0 through the fake runner, and status, logs and
// cli resolve their session (resolveInstanceSession, the load path the three
// share) without an error.
func runMinimalEnvVerbs(t *testing.T, a app, platform, section string) {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "env.yaml", section)
	env := filepath.Join(dir, "env.yaml")
	for _, args := range [][]string{{"remove", noPromptFlagName}, {"start"}, {"stop"}, {"restart"}} {
		t.Run(args[0], func(t *testing.T) {
			f := useFakeRunner(t)
			var code int
			stderr := captureStderr(t, func() {
				code = dispatch(append(append([]string(nil), args...), "--platform", platform, "-e", env), a.withRunner(f))
			})
			if code != 0 {
				t.Fatalf("exit=%d, want 0\n%s", code, stderr)
			}
			if !strings.Contains(stderr, "ok: "+args[0]+" "+platform) {
				t.Errorf("stderr lacks the ok line:\n%s", stderr)
			}
		})
	}
	for _, verb := range []string{verbStatus, verbLogs, verbShell} {
		t.Run(verb, func(t *testing.T) {
			s, err := resolveInstanceSession(instanceRequest{verb: verb, envPath: env, platform: platform}, a)
			if err != nil {
				t.Fatalf("%s cannot start from a minimal env.yaml: %v", verb, err)
			}
			if s.platform != platform || len(s.cmdArgv) == 0 {
				t.Errorf("session = platform %q with argv %v, want %q and a command", s.platform, s.cmdArgv, platform)
			}
		})
	}
}

func TestMinimalEnvKubernetesVerbs(t *testing.T) {
	runMinimalEnvVerbs(t, testApp(nil), "kubernetes", minimalKubeEnv)
}

func TestMinimalEnvDockerVerbs(t *testing.T) {
	runMinimalEnvVerbs(t, testApp(nil), "docker", minimalDockerEnv)
}

func TestMinimalEnvPodmanVerbs(t *testing.T) {
	a := testApp(nil)
	podmanQuadletHome(t, &a) // podman resolves to the invoking user's units
	runMinimalEnvVerbs(t, a, "podman", minimalPodmanEnv)
}

// With libs.pvc.create stated, the libs claim and its PersistentVolume are the
// instance's too: remove asks delete of persistentvolumeclaims in the namespace
// and of persistentvolumes, cluster-wide, after the namespaced kinds, and the
// volume -- named spec.LibsPVName, with no namespace -- comes right after its
// claim. Without the key neither appears (TestRemoveKubernetesSeamHappyPath).
func TestRemoveKubernetesDeletesTheLibsVolumeAfterItsClaim(t *testing.T) {
	env := kubeEnv + "  libs:\n    pvc:\n      create:\n        nfs:\n          server: nfs1\n          path: /libs\n"
	f := useFakeRunner(t)
	if code, stderr := runKube(t, testApp(f), kubeFixture(t, env), "remove", noPromptFlagName); code != 0 {
		t.Fatalf("exit=%d, want 0\n%s", code, stderr)
	}
	probes := []string{
		"delete deployments -n solace-connectors",
		"delete persistentvolumeclaims -n solace-connectors",
		"delete configmaps -n solace-connectors",
		"delete persistentvolumes --all-namespaces",
	}
	if got := canIAsked(f.calls); len(got) < len(probes) || !reflect.DeepEqual(got[:len(probes)], probes) {
		t.Errorf("remove asked %v, want %v first", got, probes)
	}
	if len(f.calls) <= len(probes) {
		t.Fatalf("no delete after the probes: %+v", f.calls)
	}
	del := f.calls[len(probes)]
	if want := []string{"kubectl", "delete", "-f", "-", "--ignore-not-found"}; !reflect.DeepEqual(del.argv, want) {
		t.Fatalf("call %d = %v, want %v", len(probes), del.argv, want)
	}
	want := slices.Concat(
		inNS("Deployment/solmq-connector", "PersistentVolumeClaim/solmq-connector-libs"),
		[]string{"PersistentVolume/" + spec.LibsPVName("solace-connectors", "solmq-connector-libs")},
		inNS("ConfigMap/solmq-connector-config"),
	)
	if got := teardownObjects(del.stdin); !reflect.DeepEqual(got, want) {
		t.Errorf("the teardown deletes %v, want %v:\n%s", got, want, del.stdin)
	}
}

// An operator Secret named as the tool would name its own -- secrets.credentials.existing
// or secrets.imagePull.existing set to the derived name, beside the material the
// tool would otherwise build it from -- is the operator's: remove leaves it out
// of what it deletes and asks no delete of secrets, and, since it is not the
// release's, it keeps the namespace.
func TestRemoveKubernetesSparesAnOperatorSecretWithADerivedName(t *testing.T) {
	for _, c := range []struct {
		key, existing, material string
	}{
		{"credentials", "solmq-connector-credentials", "connections:\n  sol:\n    solace:\n      host: tcp://b:55555\n      client-password-env: SOL_PW\n"},
		{"imagePull", "solmq-connector-image-pull", "image:\n  name: img\n  tag: \"1\"\n  user: svc\n  passEnv: REG_PW\n"},
	} {
		t.Run(c.key, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "env.yaml", c.material+kubeEnv+"  secrets:\n    "+c.key+":\n      existing: "+c.existing+"\n")
			q := &queueRunner{resp: removeResp(queuedResp{nsList(nsItemJSON("Secret", c.existing)), nil})}
			code, stderr := runKube(t, testApp(q), filepath.Join(dir, "env.yaml"), "remove", noPromptFlagName)
			if code != 0 {
				t.Fatalf("exit=%d, want 0\n%s", code, stderr)
			}
			// probes, delete, listing -- and nothing after it.
			if len(q.calls) != removeProbes+2 {
				t.Fatalf("want %d calls, got %d: %+v", removeProbes+2, len(q.calls), q.calls)
			}
			if got := canIAsked(q.calls); slices.Contains(got, "delete secrets -n solace-connectors") {
				t.Errorf("no Secret is deleted, so none is probed: %v", got)
			}
			if got := teardownObjects(q.calls[removeProbes].stdin); !reflect.DeepEqual(got, kubeTeardownObjects) {
				t.Errorf("the teardown deletes %v, want %v:\n%s", got, kubeTeardownObjects, q.calls[removeProbes].stdin)
			}
			for _, w := range []string{"secret/" + c.existing, "leaving namespace"} {
				if !strings.Contains(stderr, w) {
					t.Errorf("stderr should carry %q, got:\n%s", w, stderr)
				}
			}
		})
	}
}

// A kubernetes remove deletes in the namespace the instance was deployed to,
// which only env.yaml can name: without kubernetes.namespace it exits 2 naming
// the key, before the confirmation is asked and with nothing run -- not a
// delete in whatever namespace the context points at, and not a question whose
// yes then fails. --no-prompt is refused the same way.
func TestRemoveKubernetesNeedsTheNamespace(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "env.yaml", "kubernetes:\n  name: solmq-connector\n")
	for _, args := range [][]string{{"remove"}, {"remove", noPromptFlagName}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := useFakeRunner(t)
			a := testApp(nil)
			asked := withPrompter(&a, true, "y\n")
			code, stderr := runKube(t, a.withRunner(f), filepath.Join(dir, "env.yaml"), args...)
			if code != 2 || !strings.Contains(stderr, "kubernetes.namespace is not set") || !strings.Contains(stderr, "set kubernetes.namespace") {
				t.Errorf("exit=%d, want 2 naming kubernetes.namespace:\n%s", code, stderr)
			}
			if asked.Len() != 0 {
				t.Errorf("the refusal comes before the question, but it was asked: %q", asked.String())
			}
			if len(f.calls) != 0 {
				t.Errorf("nothing may run, got %+v", f.calls)
			}
		})
	}
}

// A name the module refuses to write into the delete manifest stops remove
// with exit 2 and the module's problem, before the question and before
// anything runs: a kubernetes.name that starts with a digit is a DNS-1123
// label, which checkInstanceName passes, but no Service name, which must start
// with a letter (kubernetes.Manifest.Refs, through
// gen.KubernetesRemoval.Manifest, held in checkRemoveNames).
func TestRemoveKubernetesRefusesANameTheManifestCannotHold(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "env.yaml", "kubernetes:\n  name: 9conn\n  namespace: solace-connectors\n  service:\n    ports:\n    - port: 8090\n")
	for _, args := range [][]string{{"remove", noPromptFlagName}, {"remove"}} {
		f := useFakeRunner(t)
		a := testApp(f)
		asked := withPrompter(&a, true, "y\ny\n")
		code, stderr := runKube(t, a, filepath.Join(dir, "env.yaml"), args...)
		if code != 2 || !strings.Contains(stderr, "error: kubernetes: Service: name: must be a DNS label that starts with a letter") {
			t.Errorf("%v: exit=%d, want 2 with the module's Service name rule:\n%s", args, code, stderr)
		}
		if len(f.calls) != 0 || asked.Len() != 0 {
			t.Errorf("%v: nothing may run or be asked, got calls %+v and question %q", args, f.calls, asked.String())
		}
	}
}

// remove holds every name it puts in an argv, a manifest or a file path to a
// DNS-1123 label before anything runs (checkInstanceName), as start, stop and
// restart do: validate never saw this env file. A name with upper case, an empty
// one, one that would read as a flag, and a podman name holding a '/' -- which
// would reach a unit outside the quadlet directory -- exit 2 naming the key.
func TestRemoveRefusesAnUnsafeInstanceName(t *testing.T) {
	for _, c := range []struct {
		name, platform, section, want string
	}{
		{"kubernetes.name with upper case", "kubernetes", "kubernetes:\n  name: Solmq_Connector\n  namespace: solace-connectors\n", `kubernetes.name "Solmq_Connector"`},
		{"kubernetes.name missing", "kubernetes", "kubernetes:\n  namespace: solace-connectors\n", `kubernetes.name ""`},
		{"kubernetes.namespace read as a flag", "kubernetes", "kubernetes:\n  name: solmq-connector\n  namespace: --all-namespaces\n", `kubernetes.namespace "--all-namespaces"`},
		{"docker.name read as a flag", "docker", "docker:\n  name: --all\n", `docker.name "--all"`},
		{"podman.name with a slash", "podman", "podman:\n  name: ../solmq-conn\n", `podman.name "../solmq-conn"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := testApp(nil)
			quadletDir := podmanQuadletHome(t, &a)
			// The unit ../solmq-conn would name: one directory above the quadlet
			// directory. It must still be there afterwards.
			outside := filepath.Join(filepath.Dir(quadletDir), "solmq-conn.container")
			if err := os.MkdirAll(filepath.Dir(outside), 0o755); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Dir(outside), "solmq-conn.container", "[Container]\n")
			dir := t.TempDir()
			write(t, dir, "env.yaml", c.section)

			f := useFakeRunner(t)
			var code int
			stderr := captureStderr(t, func() {
				code = dispatch([]string{"remove", "--platform", c.platform, noPromptFlagName, "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
			})
			if code != 2 || !strings.Contains(stderr, c.want+" is not a valid DNS-1123 label") {
				t.Errorf("exit=%d, want 2 naming %s:\n%s", code, c.want, stderr)
			}
			if len(f.calls) != 0 {
				t.Errorf("nothing may run, got %+v", f.calls)
			}
			if _, err := os.Stat(outside); err != nil {
				t.Errorf("a file outside the quadlet directory was touched: %v", err)
			}
		})
	}
}

// The compose project name is the other name a docker remove hands the engine:
// it is held to a compose project name before the question, with nothing run.
func TestRemoveDockerRefusesAnUnsafeProjectName(t *testing.T) {
	for _, project := range []string{"--all", "Solace_Connectors"} {
		t.Run(project, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "env.yaml", "docker:\n  name: solmq-conn\n  projectName: \""+project+"\"\n")
			f := useFakeRunner(t)
			a := testApp(nil)
			asked := withPrompter(&a, true, "y\n")
			var code int
			stderr := captureStderr(t, func() {
				code = dispatch([]string{"remove", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
			})
			if want := "docker.projectName \"" + project + "\" is not a compose project name"; code != 2 || !strings.Contains(stderr, want) {
				t.Errorf("exit=%d, want 2 with %q:\n%s", code, want, stderr)
			}
			if asked.Len() != 0 || len(f.calls) != 0 {
				t.Errorf("nothing may be asked or run, asked %q, ran %+v", asked.String(), f.calls)
			}
		})
	}
}

// status, logs and cli put the instance's name from env.yaml on a command line
// too, without validate: a name shaped like a flag is refused with exit 2 before
// anything runs (fileNames), as is a kubernetes.namespace no --namespace
// replaces.
func TestInstanceVerbsRefuseAFlagShapedName(t *testing.T) {
	for _, c := range []struct {
		platform, section, want string
	}{
		{"docker", "docker:\n  name: --format=x\n", `docker.name "--format=x"`},
		{"kubernetes", "kubernetes:\n  name: solmq-connector\n  namespace: --all-namespaces\n", `kubernetes.namespace "--all-namespaces"`},
	} {
		dir := t.TempDir()
		write(t, dir, "env.yaml", c.section)
		// Each verb with what it needs past the names to reach them: status its
		// view, cli its one-shot command.
		for _, verb := range [][]string{{"status", "container"}, {"logs"}, {"cli", "--", "true"}} {
			t.Run(c.platform+"/"+verb[0], func(t *testing.T) {
				f := useFakeRunner(t)
				args := append([]string{verb[0], "--platform", c.platform, "-e", filepath.Join(dir, "env.yaml")}, verb[1:]...)
				var code int
				stderr := captureStderr(t, func() {
					code = dispatch(args, testApp(f))
				})
				if code != 2 || !strings.Contains(stderr, c.want+" is not a valid DNS-1123 label") {
					t.Errorf("exit=%d, want 2 naming %s:\n%s", code, c.want, stderr)
				}
				if len(f.calls) != 0 {
					t.Errorf("nothing may run, got %+v", f.calls)
				}
			})
		}
	}
}
