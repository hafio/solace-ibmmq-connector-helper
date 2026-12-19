package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"text/template"

	"github.com/hafio/go-deploy-utility/capturetest"
	"github.com/hafio/go-deploy-utility/filetest"
	"github.com/hafio/go-deploy-utility/runner/runnertest"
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
// lists it: kubeEnv states the names alone, so the Deployment and the config Secret
// (gen.KubernetesRemoveSet), in the instance's namespace, and no Namespace.
var kubeTeardownObjects = inNS(
	"Deployment/solmq-connector",
	"Secret/solmq-connector-config",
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

// occupiedFake is a kubectl whose namespace holds items (JSON objects, see occupant), for
// the remove tests that read what a namespace holds before they delete it (nsgate.Read:
// `api-resources`, then a `get` whose go-template prints the metadata of every listed
// object). It answers the template by executing the one the caller sent over the items, as
// kubectl does, a `auth can-i` with yes, and everything else with nothing, and records
// every call. It refuses Attach.
func occupiedFake(items ...string) *runnertest.Fake {
	rest := defaultScript(nil)
	return &runnertest.Fake{NoAttach: true, Script: func(n int, c runnertest.Call) runnertest.Reply {
		for _, a := range c.Argv {
			if tpl, ok := strings.CutPrefix(a, "go-template="); ok {
				out, err := listItems(items, tpl)
				return runnertest.Reply{Stdout: out, Err: err}
			}
		}
		if slices.Contains(c.Argv, "api-resources") {
			return runnertest.Reply{Stdout: "configmaps\ndeployments.apps\npersistentvolumeclaims\nsecrets\nservices\n"}
		}
		return rest(n, c)
	}}
}

// listItems executes tpl over the List document of the items, with missing keys left to the
// template, which is how kubectl runs --allow-missing-template-keys.
func listItems(items []string, tpl string) (string, error) {
	var doc map[string]interface{}
	if err := json.Unmarshal([]byte(`{"apiVersion":"v1","kind":"List","items":[`+strings.Join(items, ",")+`]}`), &doc); err != nil {
		return "", err
	}
	t, err := template.New("list").Option("missingkey=default").Parse(tpl)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	if err := t.Execute(&sb, doc); err != nil {
		return "", err
	}
	return sb.String(), nil
}

// occupant is one object of the namespace occupiedFake lists: a core (v1) object of
// kind with name, as `kubectl get -o json` would show it.
func occupant(kind, name string) string {
	return fmt.Sprintf(`{"apiVersion":"v1","kind":%q,"metadata":{"name":%q,"uid":"uid-%s"}}`, kind, name, name)
}

// runMinimalEnvVerbs runs every verb but validate, generate and deploy on
// platform against an env.yaml holding section alone: remove (with --no-prompt),
// start, stop and restart exit 0 through the fake runner, and status, logs and
// cli resolve their session (resolveInstanceSession, the load path the three
// share) without an error.
func runMinimalEnvVerbs(t *testing.T, a app, platform, section string) {
	t.Helper()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", section)
	env := filepath.Join(dir, "env.yaml")
	for _, args := range [][]string{{"remove", noPromptFlagName}, {"start"}, {"stop"}, {"restart"}} {
		t.Run(args[0], func(t *testing.T) {
			f := newRemoveFake()
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch(append(append([]string(nil), args...), "--platform", platform, "-e", env), a.withRunner(f))
			})
			if code != 0 {
				t.Fatalf("exit=%d, want 0\n%s", code, stderr)
			}
			if !strings.Contains(stderr, "[ ok ] "+args[0]+" "+platform) {
				t.Errorf("stderr lacks the ok line:\n%s", stderr)
			}
		})
	}
	for _, verb := range []string{verbStatus, verbLogs, verbShell} {
		t.Run(verb, func(t *testing.T) {
			s, err := resolveInstanceSession(instanceRequest{verb: verb, envPath: env, platform: platform}, a.withRunner(newFake()))
			if err != nil {
				t.Fatalf("%s cannot start from a minimal env.yaml: %v", verb, err)
			}
			if s.platform != platform || (s.kube == nil) == (s.cont == nil) || (platform == "kubernetes") != (s.kube != nil) {
				t.Errorf("session = platform %q with kube %v and engine %v, want %q and the one client it needs", s.platform, s.kube, s.cont, platform)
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
	f := newFake()
	if code, stderr := runKube(t, testApp(f), kubeFixture(t, env), "remove", noPromptFlagName); code != 0 {
		t.Fatalf("exit=%d, want 0\n%s", code, stderr)
	}
	probes := []string{
		"delete deployments -n solace-connectors",
		"delete persistentvolumeclaims -n solace-connectors",
		"delete secrets -n solace-connectors",
		"delete persistentvolumes --all-namespaces",
	}
	if got := canIAsked(f.Calls()); len(got) < len(probes) || !reflect.DeepEqual(got[:len(probes)], probes) {
		t.Errorf("remove asked %v, want %v first", got, probes)
	}
	if len(f.Calls()) <= len(probes) {
		t.Fatalf("no delete after the probes: %+v", f.Calls())
	}
	del := f.Calls()[len(probes)]
	if want := []string{"kubectl", "delete", "-f", "-", "--ignore-not-found", "--timeout=300s"}; !reflect.DeepEqual(del.Argv, want) {
		t.Fatalf("call %d = %v, want %v", len(probes), del.Argv, want)
	}
	want := slices.Concat(
		inNS("Deployment/solmq-connector", "PersistentVolumeClaim/solmq-connector-libs"),
		[]string{"PersistentVolume/" + spec.LibsPVName("solace-connectors", "solmq-connector-libs")},
		inNS("Secret/solmq-connector-config"),
	)
	if got := teardownObjects(string(del.Stdin)); !reflect.DeepEqual(got, want) {
		t.Errorf("the teardown deletes %v, want %v:\n%s", got, want, del.Stdin)
	}
}

// An operator Secret named as the tool would name its own -- secrets.credentials.existing
// or secrets.imagePull.existing set to the derived name, beside the material the
// tool would otherwise build it from -- is the operator's: remove leaves it out
// of what it deletes (the one delete of secrets it asks is for the config Secret,
// which remove always deletes) and, since it is not the release's, it keeps the
// namespace. Both flags are passed, so the gate reads the
// namespace (--no-prompt alone keeps it unread, TestRemoveNamespaceGate).
func TestRemoveKubernetesSparesAnOperatorSecretWithADerivedName(t *testing.T) {
	for _, c := range []struct {
		key, existing, material string
	}{
		{"credentials", "solmq-connector-credentials", "connections:\n  sol:\n    solace:\n      host: tcp://b:55555\n      client-password-env: SOL_PW\n"},
		{"imagePull", "solmq-connector-image-pull", "image:\n  name: img\n  tag: \"1\"\n  user: svc\n  passEnv: REG_PW\n"},
	} {
		t.Run(c.key, func(t *testing.T) {
			dir := t.TempDir()
			filetest.Write(t, dir, "env.yaml", c.material+kubeEnv+"  secrets:\n    "+c.key+":\n      existing: "+c.existing+"\n")
			q := occupiedFake(occupant("Secret", c.existing))
			code, stderr := runKube(t, testApp(q), filepath.Join(dir, "env.yaml"), "remove", noPromptFlagName, deleteNamespaceFlagName)
			if code != 0 {
				t.Fatalf("exit=%d, want 0\n%s", code, stderr)
			}
			// probes, delete, the two reads of the listing -- and nothing after them.
			if len(q.Calls()) != removeProbes+3 {
				t.Fatalf("want %d calls, got %d: %+v", removeProbes+3, len(q.Calls()), q.Calls())
			}
			if got, want := canIAsked(q.Calls()), []string{"delete deployments -n solace-connectors", "delete secrets -n solace-connectors"}; !reflect.DeepEqual(got, want) {
				t.Errorf("only the config Secret is a Secret to delete, so probes %v, want %v", got, want)
			}
			if got := teardownObjects(string(q.Calls()[removeProbes].Stdin)); !reflect.DeepEqual(got, kubeTeardownObjects) {
				t.Errorf("the teardown deletes %v, want %v:\n%s", got, kubeTeardownObjects, string(q.Calls()[removeProbes].Stdin))
			}
			for _, w := range []string{"secret/" + c.existing, "was left in place: it still holds"} {
				if !strings.Contains(stderr, w) {
					t.Errorf("stderr should carry %q, got:\n%s", w, stderr)
				}
			}
		})
	}
}

// An operator Secret on the config Secret's derived name -- credentials.existing
// set to <name>-config -- is the operator's too: remove deletes the Deployment
// alone, asks no delete of secrets, and keeps the namespace for it.
func TestRemoveKubernetesSparesAnOperatorSecretOnTheConfigName(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", kubeEnv+"  secrets:\n    credentials:\n      existing: solmq-connector-config\n")
	q := occupiedFake(occupant("Secret", "solmq-connector-config"))
	code, stderr := runKube(t, testApp(q), filepath.Join(dir, "env.yaml"), "remove", noPromptFlagName, deleteNamespaceFlagName)
	if code != 0 {
		t.Fatalf("exit=%d, want 0\n%s", code, stderr)
	}
	if got, want := canIAsked(q.Calls()), []string{"delete deployments -n solace-connectors"}; !reflect.DeepEqual(got, want) {
		t.Errorf("probes = %v, want %v", got, want)
	}
	if got, want := teardownObjects(string(q.Calls()[1].Stdin)), inNS("Deployment/solmq-connector"); !reflect.DeepEqual(got, want) {
		t.Errorf("the teardown deletes %v, want %v", got, want)
	}
	if !strings.Contains(stderr, "secret/solmq-connector-config") || !strings.Contains(stderr, "was left in place: it still holds") {
		t.Errorf("the operator's Secret should keep the namespace, got:\n%s", stderr)
	}
}

// A kubernetes remove deletes in the namespace the instance was deployed to,
// which only env.yaml can name: without kubernetes.namespace it exits 2 naming
// the key, before the confirmation is asked and with nothing run -- not a
// delete in whatever namespace the context points at, and not a question whose
// yes then fails. --no-prompt is refused the same way.
func TestRemoveKubernetesNeedsTheNamespace(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", "kubernetes:\n  name: solmq-connector\n")
	for _, args := range [][]string{{"remove"}, {"remove", noPromptFlagName}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := newFake()
			a := testApp(nil)
			asked := withPrompter(&a, true, "y\n")
			code, stderr := runKube(t, a.withRunner(f), filepath.Join(dir, "env.yaml"), args...)
			if code != 2 || !strings.Contains(stderr, "kubernetes.namespace is not set") || !strings.Contains(stderr, "set kubernetes.namespace") {
				t.Errorf("exit=%d, want 2 naming kubernetes.namespace:\n%s", code, stderr)
			}
			if asked.Len() != 0 {
				t.Errorf("the refusal comes before the question, but it was asked: %q", asked.String())
			}
			if len(f.Calls()) != 0 {
				t.Errorf("nothing may run, got %+v", f.Calls())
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
	filetest.Write(t, dir, "env.yaml", "kubernetes:\n  name: 9conn\n  namespace: solace-connectors\n  service:\n    ports:\n    - port: 8090\n")
	for _, args := range [][]string{{"remove", noPromptFlagName}, {"remove"}} {
		f := newFake()
		a := testApp(f)
		asked := withPrompter(&a, true, "y\ny\n")
		code, stderr := runKube(t, a, filepath.Join(dir, "env.yaml"), args...)
		if code != 2 || !strings.Contains(stderr, "[fail] remove kubernetes: kubernetes: Service: name: must be a DNS label that starts with a letter") {
			t.Errorf("%v: exit=%d, want 2 with the module's Service name rule:\n%s", args, code, stderr)
		}
		if len(f.Calls()) != 0 || asked.Len() != 0 {
			t.Errorf("%v: nothing may run or be asked, got calls %+v and question %q", args, f.Calls(), asked.String())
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
			filetest.Write(t, filepath.Dir(outside), "solmq-conn.container", "[Container]\n")
			dir := t.TempDir()
			filetest.Write(t, dir, "env.yaml", c.section)

			f := newFake()
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{"remove", "--platform", c.platform, noPromptFlagName, "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
			})
			if code != 2 || !strings.Contains(stderr, c.want+" is not a valid DNS-1123 label") {
				t.Errorf("exit=%d, want 2 naming %s:\n%s", code, c.want, stderr)
			}
			if len(f.Calls()) != 0 {
				t.Errorf("nothing may run, got %+v", f.Calls())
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
			filetest.Write(t, dir, "env.yaml", "docker:\n  name: solmq-conn\n  projectName: \""+project+"\"\n")
			f := newFake()
			a := testApp(nil)
			asked := withPrompter(&a, true, "y\n")
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{"remove", "--platform", "docker", "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
			})
			if want := "docker.projectName \"" + project + "\" is not a compose project name"; code != 2 || !strings.Contains(stderr, want) {
				t.Errorf("exit=%d, want 2 with %q:\n%s", code, want, stderr)
			}
			if asked.Len() != 0 || len(f.Calls()) != 0 {
				t.Errorf("nothing may be asked or run, asked %q, ran %+v", asked.String(), f.Calls())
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
		filetest.Write(t, dir, "env.yaml", c.section)
		// Each verb with what it needs past the names to reach them: status its
		// view, cli its one-shot command.
		for _, verb := range [][]string{{"status", "container"}, {"logs"}, {"cli", "--", "true"}} {
			t.Run(c.platform+"/"+verb[0], func(t *testing.T) {
				f := newFake()
				args := append([]string{verb[0], "--platform", c.platform, "-e", filepath.Join(dir, "env.yaml")}, verb[1:]...)
				var code int
				stderr := capturetest.Stderr(t, func() {
					code = dispatch(args, testApp(f))
				})
				if code != 2 || !strings.Contains(stderr, c.want+" is not a valid DNS-1123 label") {
					t.Errorf("exit=%d, want 2 naming %s:\n%s", code, c.want, stderr)
				}
				if len(f.Calls()) != 0 {
					t.Errorf("nothing may run, got %+v", f.Calls())
				}
			})
		}
	}
}

// The namespace gate after a kubernetes teardown, for a namespace that holds nothing
// else (nsgate.Decide, then the reads, the delete permission, the questions): --no-prompt
// alone keeps it and reads nothing; both flags delete it without asking; at a terminal a
// yes and then the namespace's own name delete it; a wrong name, a no and an unanswered
// question keep it, the last naming the flags that settle it. Whatever the outcome, the
// remove itself exits 0.
func TestRemoveNamespaceGate(t *testing.T) {
	const ns = "solace-connectors"
	deleteNS := []string{"kubectl", "delete", "namespace", ns, "--ignore-not-found", "--timeout=300s"}
	for _, c := range []struct {
		name      string
		args      []string
		terminal  bool
		input     string
		wantCalls int
		wantGone  bool
		want      []string
	}{
		{"--no-prompt alone keeps it and reads nothing", []string{noPromptFlagName}, false, "", removeProbes + 1, false,
			[]string{"[warn] namespace " + ns + " was left in place: --no-prompt alone never deletes a namespace; pass --no-prompt --delete-namespace to delete it"}},
		{"both flags delete it without asking", []string{noPromptFlagName, deleteNamespaceFlagName}, false, "", removeProbes + 1 + 2 + 1 + 1, true,
			[]string{"[ ok ] namespace " + ns + " removed"}},
		{"a yes and the typed name delete it", nil, true, "y\ny\n" + ns + "\n", removeProbes + 1 + 2 + 1 + 1, true,
			[]string{"[ ok ] namespace " + ns + " removed"}},
		{"a wrong name keeps it", nil, true, "y\ny\nprod\n", removeProbes + 1 + 2 + 1, false,
			[]string{"[warn] namespace " + ns + " was left in place: the name typed is not " + ns}},
		{"a no keeps it", nil, true, "y\nn\n", removeProbes + 1 + 2 + 1, false,
			[]string{"[warn] namespace " + ns + " was left in place, as answered"}},
		{"no answer keeps it and names the flags", nil, true, "y\n", removeProbes + 1 + 2 + 1, false,
			[]string{"[warn] namespace " + ns + " was left in place, since it could not be asked about", "pass --no-prompt --delete-namespace instead"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := occupiedFake()
			a := testApp(q)
			asked := withPrompter(&a, c.terminal, c.input)
			code, stderr := runKube(t, a, kubeFixture(t, kubeEnv), append([]string{"remove"}, c.args...)...)
			if code != 0 {
				t.Fatalf("exit=%d, want 0\n%s", code, stderr)
			}
			if len(q.Calls()) != c.wantCalls {
				t.Errorf("want %d calls, got %d: %+v", c.wantCalls, len(q.Calls()), q.Calls())
			}
			if got := slices.ContainsFunc(q.Calls(), func(c runnertest.Call) bool { return c.HasPrefix(deleteNS...) }); got != c.wantGone {
				t.Errorf("namespace delete ran = %v, want %v: %+v", got, c.wantGone, q.Calls())
			}
			for _, w := range c.want {
				if !strings.Contains(stderr, w) {
					t.Errorf("stderr should carry %q, got:\n%s", w, stderr)
				}
			}
			if strings.Count(c.input, "\n") >= 3 && !strings.Contains(asked.String(), "type the namespace name ("+ns+")") {
				t.Errorf("the typed-name question was never asked: %q", asked.String())
			}
		})
	}
}

// --delete-namespace belongs to a kubernetes remove: on docker or podman there is no
// namespace to delete, so it is a usage error naming the platform, with nothing run, as
// is any other flag that would do nothing.
func TestRemoveDeleteNamespaceOffKubernetesIsRefused(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", minimalDockerEnv)
	f := newFake()
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"remove", "--platform", "docker", noPromptFlagName, deleteNamespaceFlagName, "-e", filepath.Join(dir, "env.yaml")}, testApp(f))
	})
	if code != 2 || len(f.Calls()) != 0 || !strings.Contains(stderr, deleteNamespaceFlagName+" has no effect on a docker remove") {
		t.Errorf("exit=%d, calls=%+v, want 2 naming the flag with nothing run:\n%s", code, f.Calls(), stderr)
	}
	// And deploy has no such flag at all.
	if code := dispatch([]string{"deploy", "--platform", "docker", deleteNamespaceFlagName, "-e", filepath.Join(dir, "env.yaml")}, testApp(f)); code != 2 || len(f.Calls()) != 0 {
		t.Errorf("deploy %s: exit=%d, calls=%+v, want 2 with nothing run", deleteNamespaceFlagName, code, f.Calls())
	}
}

// A docker remove takes the compose project down with the module's teardown file, which
// names the project and the one service and nothing else, on stdin, with docker.projectName
// as -p and the env file's directory as the project directory.
func TestRemoveDockerComposeDownCarriesTheProject(t *testing.T) {
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", "docker:\n  name: solmq-conn\n  projectName: my-project\n")
	f := newRemoveFake()
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"remove", "--platform", "docker", noPromptFlagName, "-e", filepath.Join(dir, "env.yaml")}, testApp(f))
	})
	if code != 0 || len(f.Calls()) != 3 { // the engine check, down, and the check that the container is gone
		t.Fatalf("exit=%d, calls=%+v\n%s", code, f.Calls(), stderr)
	}
	if want := []string{"docker", "compose", "-f", "-", "-p", "my-project", "--project-directory", dir, "down"}; !reflect.DeepEqual(f.Calls()[1].Argv, want) {
		t.Errorf("down argv = %v, want %v", f.Calls()[1].Argv, want)
	}
	const file = "name: \"my-project\"\nservices:\n  \"solmq-conn\":\n    image: \"scratch\"\n    container_name: \"solmq-conn\"\n"
	if string(f.Calls()[1].Stdin) != file || len(f.Calls()[1].Env) != 0 {
		t.Errorf("down read %q with env %v, want %q and no environment", string(f.Calls()[1].Stdin), f.Calls()[1].Env, file)
	}
}

// timedOutDelete is what kubectl says and how it ends when --timeout runs out before the
// objects are gone: the module reads it as runner.ErrTimedOut.
var timedOutDelete = queuedResp{out: "error: timed out waiting for the condition on deployments/solmq-connector", err: errors.New("exit status 1")}

// A delete that reaches its bound has asked for the deletion and goes on in the cluster: the
// remove says so, exits 1, keeps the namespace without asking and deletes nothing after it.
func TestRemoveKubernetesDeleteTimeoutFailsAndKeepsTheNamespace(t *testing.T) {
	q := queueFake(append(yesProbes(removeProbes), timedOutDelete))
	a := testApp(q)
	asked := withPrompter(&a, true, "y\ny\n"+kubeNS+"\n")
	code, stderr := runKube(t, a, kubeFixture(t, kubeEnv), "remove", deleteNamespaceFlagName)
	if code != 1 {
		t.Fatalf("exit=%d, want 1\n%s", code, stderr)
	}
	for _, want := range []string{
		"[fail] the deletion was asked for and goes on in the cluster: kubectl stopped waiting after 300s\n     > run remove again to see whether it has finished\n",
		"[warn] namespace " + kubeNS + " kept: a delete was still in progress\n",
		"[fail] remove kubernetes\n",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	if strings.Contains(stderr, "[ ok ]") {
		t.Errorf("a remove that goes on in the cluster is not ok:\n%s", stderr)
	}
	if len(q.Calls()) != removeProbes+1 {
		t.Errorf("nothing is read or deleted after the delete that timed out, got %d calls: %+v", len(q.Calls()), q.Calls())
	}
	if strings.Contains(asked.String(), "namespace name") {
		t.Errorf("the namespace is kept without a question, but it was asked: %q", asked.String())
	}
}

// A namespace delete that reaches its bound says the same, and the remove exits 1 with no
// line that says the namespace was removed or left in place.
func TestRemoveNamespaceDeleteTimeoutFails(t *testing.T) {
	q := queueFake(removeResp(append(nsReads(), queuedResp{"yes\n", nil}, timedOutDelete)...))
	code, stderr := runKube(t, testApp(q), kubeFixture(t, kubeEnv), "remove", noPromptFlagName, deleteNamespaceFlagName)
	if code != 1 {
		t.Fatalf("exit=%d, want 1\n%s", code, stderr)
	}
	for _, want := range []string{
		"[fail] the deletion was asked for and goes on in the cluster: kubectl stopped waiting after 300s\n     > run remove again to see whether it has finished\n",
		"[fail] remove kubernetes\n",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	for _, not := range []string{"[ ok ]", "was left in place", "removed"} {
		if strings.Contains(stderr, not) {
			t.Errorf("stderr must not say %q:\n%s", not, stderr)
		}
	}
}

// podmanRemoveCase is one podman remove of the instance solmq-conn: unitFile says whether its
// unit file is on disk, state is the load state systemd answers (stateErr instead makes the read
// fail), inspect is what the engine answers for the container ("" is no such container) and
// inspectErr makes that read fail, and rest answers every other call.
type podmanRemoveCase struct {
	unitFile   bool
	state      string
	stateErr   bool
	inspect    string
	inspectErr bool
	rest       runnertest.Script
}

// run removes podman's solmq-conn with --no-prompt and returns the fake, the exit code and stderr.
func (c podmanRemoveCase) run(t *testing.T) (*runnertest.Fake, int, string) {
	t.Helper()
	a := testApp(nil)
	quadletDir := podmanQuadletHome(t, &a)
	if c.unitFile {
		if err := os.MkdirAll(quadletDir, 0o755); err != nil {
			t.Fatal(err)
		}
		filetest.Write(t, quadletDir, "solmq-conn.container", "[Container]\n")
	}
	rest := c.rest
	if rest == nil {
		rest = outScript
	}
	f := &runnertest.Fake{NoAttach: true, Script: func(n int, call runnertest.Call) runnertest.Reply {
		switch {
		case call.Name() == "systemctl" && call.HasTokens("-p", "LoadState"):
			if c.stateErr {
				return runnertest.Fail("Failed to connect to bus: No medium found", errors.New("exit status 1"))
			}
			return runnertest.Reply{Stdout: "LoadState=" + c.state + "\n"}
		case call.HasTokens("container", "inspect"):
			switch {
			case c.inspectErr:
				return runnertest.Fail("Cannot connect to the Docker daemon", errors.New("exit status 1"))
			case c.inspect != "":
				return runnertest.Reply{Stdout: c.inspect}
			}
			return runnertest.Reply{Stdout: "[]\n"}
		}
		return defaultScript(rest)(n, call)
	}}
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", minimalPodmanEnv)
	var code int
	stderr := capturetest.Stderr(t, func() {
		code = dispatch([]string{"remove", "--platform", "podman", noPromptFlagName, "-e", filepath.Join(dir, "env.yaml")}, a.withRunner(f))
	})
	return f, code, stderr
}

// removeVerbs is the program and first verb of each call after the engine check, as "systemctl
// stop" or "podman secret", for a test that pins which calls a remove made.
func removeVerbs(calls []runnertest.Call) []string {
	var out []string
	for _, c := range calls[1:] {
		args := slices.DeleteFunc(slices.Clone(c.Args()), func(a string) bool { return a == "--user" })
		out = append(out, c.Name()+" "+args[0])
	}
	return out
}

// A remove can be repeated: a unit that systemd does not know and that has no unit file is not
// stopped, the secrets env.yaml names are removed, and the run ends ok.
func TestRemovePodmanOfAnAbsentUnitIsRepeatable(t *testing.T) {
	f, code, stderr := podmanRemoveCase{state: "not-found"}.run(t)
	if code != 0 {
		t.Fatalf("exit=%d, want 0\n%s", code, stderr)
	}
	want := []string{"systemctl show", "podman container", "podman secret"}
	if got := removeVerbs(f.Calls()); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %v, want %v: nothing is stopped or reloaded\n%s", got, want, f.Dump())
	}
	if rm := f.Last().Argv; !reflect.DeepEqual(rm, []string{"podman", "secret", "rm", "--ignore", "solmq-conn-application.yml", "solmq-conn-status-script"}) {
		t.Errorf("the secrets are the ones env.yaml names, got %v", rm)
	}
	for _, want := range []string{
		"[info] solmq-conn.service is not installed; nothing to stop\n",
		"[info] no unit file; removing the secrets the env file names\n",
		"[ ok ] remove podman\n",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
}

// The unit's load state decides the stop: a unit that is loaded is stopped whether or not its
// file is still there, and a unit systemd does not know is never stopped -- its file, when one
// is on disk, is removed and systemd reloaded.
func TestRemovePodmanLoadStateAndUnitFileDecideTheStop(t *testing.T) {
	for _, c := range []struct {
		name     string
		in       podmanRemoveCase
		wantStop bool
		wantInfo []string
		notInfo  []string
	}{
		{"loaded, no unit file", podmanRemoveCase{state: "loaded"}, true,
			[]string{"[info] no unit file; removing the secrets the env file names"}, []string{"is not installed"}},
		{"not found, unit file on disk", podmanRemoveCase{unitFile: true, state: "not-found"}, false,
			[]string{"[info] solmq-conn.service is not loaded; nothing to stop"}, []string{"is not installed", "no unit file"}},
		{"loaded, unit file on disk", podmanRemoveCase{unitFile: true, state: "loaded"}, true,
			nil, []string{"is not installed", "no unit file"}},
		{"not found, no unit file", podmanRemoveCase{state: "not-found"}, false,
			[]string{"[info] solmq-conn.service is not installed; nothing to stop"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, code, stderr := c.in.run(t)
			if code != 0 {
				t.Fatalf("exit=%d, want 0\n%s", code, stderr)
			}
			if stopped := len(f.CallsWith("stop")) == 1; stopped != c.wantStop {
				t.Errorf("stopped = %v, want %v\n%s", stopped, c.wantStop, f.Dump())
			}
			// Every case but an unknown unit with no file reloads systemd: a unit file that is
			// removed, loaded or not, must be forgotten by it.
			if reloaded := len(f.CallsWith("daemon-reload")) == 1; reloaded != (c.in.unitFile || c.in.state == "loaded") {
				t.Errorf("reloaded = %v\n%s", reloaded, f.Dump())
			}
			for _, w := range c.wantInfo {
				if !strings.Contains(stderr, w) {
					t.Errorf("stderr lacks %q:\n%s", w, stderr)
				}
			}
			for _, w := range c.notInfo {
				if strings.Contains(stderr, w) {
					t.Errorf("stderr must not say %q:\n%s", w, stderr)
				}
			}
			if !strings.Contains(stderr, "[ ok ] remove podman\n") {
				t.Errorf("a remove that finished ends ok:\n%s", stderr)
			}
		})
	}
}

// A secret is removed only after the unit is gone and the engine says the container is: a
// stop that fails, a load state that cannot be read, a container that is still there and an
// engine that cannot be asked each fail the remove (exit 1) before any secret is touched.
func TestRemovePodmanKeepsTheSecretsUntilTheUnitAndContainerAreGone(t *testing.T) {
	failStop := func(_ int, call runnertest.Call) runnertest.Reply {
		if call.HasToken("stop") {
			return runnertest.Fail("Failed to stop solmq-conn.service: Access denied", errors.New("exit status 1"))
		}
		return runnertest.Reply{Stdout: "out"}
	}
	for _, c := range []struct {
		name string
		in   podmanRemoveCase
		want string
	}{
		{"the stop fails", podmanRemoveCase{unitFile: true, state: "loaded", rest: failStop}, "[fail] remove podman: systemctl stop solmq-conn.service"},
		{"the load state cannot be read", podmanRemoveCase{unitFile: true, stateErr: true}, "[fail] remove podman:"},
		{"the container is still there", podmanRemoveCase{unitFile: true, state: "loaded", inspect: `[{"Name":"solmq-conn","State":{"Status":"exited"}}]`},
			"container solmq-conn is still there after the remove; remove it with the engine (rm -f solmq-conn), then run remove again"},
		{"the engine cannot say", podmanRemoveCase{unitFile: true, state: "loaded", inspectErr: true}, "could not check that container solmq-conn is gone"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, code, stderr := c.in.run(t)
			if code != 1 || !strings.Contains(stderr, c.want) {
				t.Fatalf("exit=%d, want 1 with %q:\n%s", code, c.want, stderr)
			}
			if len(f.CallsWith("secret")) != 0 {
				t.Errorf("a secret was removed before the unit and the container were gone:\n%s", f.Dump())
			}
			if strings.Contains(stderr, "[ ok ]") {
				t.Errorf("a remove that failed is not ok:\n%s", stderr)
			}
		})
	}
}

// A docker remove asks the engine whether the container is gone after compose down, and fails
// when it is still there or the engine cannot say.
func TestRemoveDockerFailsWhileTheContainerIsStillThere(t *testing.T) {
	for _, c := range []struct {
		name  string
		reply runnertest.Reply
		want  string
	}{
		{"still there", runnertest.Reply{Stdout: `[{"Name":"/solmq-conn","State":{"Status":"exited"}}]`},
			"container solmq-conn is still there after the remove; remove it with the engine (rm -f solmq-conn), then run remove again"},
		{"engine cannot say", runnertest.Fail("Cannot connect to the Docker daemon", errors.New("exit status 1")),
			"could not check that container solmq-conn is gone"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &runnertest.Fake{NoAttach: true, Script: func(n int, call runnertest.Call) runnertest.Reply {
				if call.HasTokens("container", "inspect") {
					return c.reply
				}
				return defaultScript(outScript)(n, call)
			}}
			dir := t.TempDir()
			filetest.Write(t, dir, "env.yaml", minimalDockerEnv)
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{"remove", "--platform", "docker", noPromptFlagName, "-e", filepath.Join(dir, "env.yaml")}, testApp(f))
			})
			if code != 1 || !strings.Contains(stderr, "[fail] remove docker: "+c.want) {
				t.Fatalf("exit=%d, want 1 with %q:\n%s", code, c.want, stderr)
			}
			if strings.Contains(stderr, "[ ok ]") {
				t.Errorf("a remove that failed is not ok:\n%s", stderr)
			}
		})
	}
}
