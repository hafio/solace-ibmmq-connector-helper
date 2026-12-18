package examples

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/certfixture"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/gen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/scan"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// mustWrite wraps Write with the fatal-on-error boilerplate shared by the
// create/skip/force phases below.
func mustWrite(t *testing.T, dir string, force bool) (written, skipped []string) {
	t.Helper()
	w, s, err := Write(dir, force)
	if err != nil {
		t.Fatal(err)
	}
	return w, s
}

func TestWriteCreatesSkipsForces(t *testing.T) {
	dir := t.TempDir()
	w, s := mustWrite(t, dir, false)
	if len(w) != 5 || len(s) != 0 {
		t.Fatalf("first write: %d written, %d skipped", len(w), len(s))
	}
	for _, want := range []string{"workflow-0.yaml", "workflow-1.yaml", "workflow-2.yaml", "workflow-3.yaml", "env.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
			t.Errorf("missing %s", want)
		}
	}
	// second run, no force: everything already there -> all skipped
	w2, s2 := mustWrite(t, dir, false)
	if len(w2) != 0 || len(s2) != len(w) {
		t.Fatalf("skip run: %d written, %d skipped", len(w2), len(s2))
	}
	// overwrite one output file with junk, then force-rewrite: force must
	// restore the embedded original content, not just leave the path in place.
	if err := os.WriteFile(filepath.Join(dir, "workflow-0.yaml"), []byte("junk, not the real content"), 0o644); err != nil {
		t.Fatal(err)
	}
	want, err := files.ReadFile("files/workflow-0.yaml")
	if err != nil {
		t.Fatal(err)
	}

	// force: all rewritten
	w3, s3 := mustWrite(t, dir, true)
	if len(w3) != len(w) || len(s3) != 0 {
		t.Fatalf("force run: %d written, %d skipped", len(w3), len(s3))
	}
	got, err := os.ReadFile(filepath.Join(dir, "workflow-0.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("force did not restore workflow-0.yaml content: got %q, want %q", got, want)
	}
}

// TestWriteRefusesASymbolicLink pins that a link where an example would go is an error with or
// without force, and that the link's target is left as it was.
func TestWriteRefusesASymbolicLink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "elsewhere.yaml")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "env.yaml")); err != nil {
		t.Skipf("symbolic links are not available here: %v", err)
	}
	for _, force := range []bool{false, true} {
		if _, _, err := Write(dir, force); err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("force=%v: want an error naming the symbolic link, got %v", force, err)
		}
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Errorf("the link's target must stay as it was, got %q", b)
	}
}

func TestWriteMkdirError(t *testing.T) {
	f := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Write(filepath.Join(f, "sub"), false); err == nil {
		t.Error("expected error creating a dir under a regular file")
	}
}

// TestShippedExamplesGenerateConfig writes the embedded example set to disk and
// drives it through gen.Config, the same entry point cmd/solmq-conn-util's
// `generate config` calls (see main.go's genConfig). This enforces the package
// doc comment's promise (examples.go) -- a freshly written example set generates
// with no errors -- and catches schema drift in the embedded env.yaml
// independently of internal/gen's golden testdata copy, which has already
// diverged from this one in comments/sections.
func TestShippedExamplesGenerateConfig(t *testing.T) {
	dir := t.TempDir()
	out, errs, _ := gen.Config(shippedExamplesRequest(t, dir), testResolver(dir))
	if len(errs) != 0 {
		t.Fatalf("shipped examples must generate config with no errors, got: %v", errs)
	}
	if strings.TrimSpace(out) == "" {
		t.Fatal("rendered application.yml is empty")
	}
}

// TestShippedExamplesValidate holds the example env.yaml to the full lint the
// `validate` verb runs: written as shipped, with real stores where it names
// them, it loads through spec.LoadEnv -- every key one this tool reads -- and
// validates its kubernetes, docker and podman sections with no error.
func TestShippedExamplesValidate(t *testing.T) {
	dir := t.TempDir()
	req := shippedExamplesRequest(t, dir)
	writeExampleStores(t, dir)
	if _, err := spec.LoadEnv(req.Env.Data, testResolver(dir).Home); err != nil {
		t.Fatalf("the shipped env.yaml must load: %v", err)
	}
	if errs, _ := gen.Validate(req, testResolver(dir)); len(errs) != 0 {
		t.Fatalf("the shipped examples must validate with no errors, got: %v", errs)
	}
}

// TestEnvPodmanCLIExampleValidWhenUncommented keeps the commented podman.cli
// example shipped in env.yaml honest: uncommented, the line loads as the section's
// cli and the file still validates with no error.
func TestEnvPodmanCLIExampleValidWhenUncommented(t *testing.T) {
	dir := t.TempDir()
	req := shippedExamplesRequest(t, dir)
	writeExampleStores(t, dir)
	const commented, live = "  # cli: podman  ", "  cli: podman    "
	text := string(req.Env.Data)
	if strings.Count(text, commented) != 1 {
		t.Fatalf("env.yaml no longer carries the one commented podman cli line, found %d", strings.Count(text, commented))
	}
	req.Env.Data = []byte(strings.Replace(text, commented, live, 1))
	env, err := spec.LoadEnv(req.Env.Data, testResolver(dir).Home)
	if err != nil {
		t.Fatalf("the example with podman.cli uncommented must load: %v", err)
	}
	if env.Podman == nil || env.Podman.CLI != "podman" {
		t.Errorf("podman.cli = %+v, want podman", env.Podman)
	}
	if errs, _ := gen.Validate(req, testResolver(dir)); len(errs) != 0 {
		t.Fatalf("the example with podman.cli uncommented must validate, got: %v", errs)
	}
}

// TestWorkflow0TransformExampleValidWhenUncommented keeps the transform
// example shipped in workflow-0.yaml honest: uncommented -- every line from
// "# transform:" to the end of the file loses its "# " -- the set still
// generates, with no finding about a transform and the block rendered under
// workflow 0. The marker line and the block's place at the end of the file
// are what this relies on.
func TestWorkflow0TransformExampleValidWhenUncommented(t *testing.T) {
	dir := t.TempDir()
	req := shippedExamplesRequest(t, dir)
	uncommented := false
	for i, f := range req.Workflows {
		text := string(f.Data)
		at := strings.Index(text, "\n# transform:\n")
		if f.Name != "workflow-0.yaml" || at < 0 {
			continue
		}
		lines := strings.Split(strings.TrimRight(text[at+1:], "\n"), "\n")
		for j, l := range lines {
			lines[j] = strings.TrimPrefix(l, "# ")
		}
		req.Workflows[i].Data = []byte(text[:at+1] + strings.Join(lines, "\n") + "\n")
		uncommented = true
	}
	if !uncommented {
		t.Fatal("workflow-0.yaml no longer carries a commented-out # transform: example")
	}
	out, errs, warns := gen.Config(req, testResolver(dir))
	if len(errs) != 0 {
		t.Fatalf("the uncommented example must generate, got: %v", errs)
	}
	for _, w := range warns {
		if strings.Contains(w.Msg, "transform") {
			t.Errorf("the uncommented example raised a transform finding: %v", w)
		}
	}
	if !strings.Contains(out, "      0:\n        enabled: true\n        transform:\n          enabled: true\n          expressions:\n") {
		t.Errorf("the example's transform is not rendered under workflow 0:\n%s", out)
	}
}

// TestEnvExtraKeysExampleValidWhenUncommented keeps the other-key examples
// shipped in env.yaml honest: uncommented -- the connection lines and the
// mqDefaults block -- the set still generates, with no finding about them,
// and each key lands under its binder.
func TestEnvExtraKeysExampleValidWhenUncommented(t *testing.T) {
	dir := t.TempDir()
	req := shippedExamplesRequest(t, dir)
	marker := regexp.MustCompile(`^(\s*)# ((?:  )?(?:connect-retries-per-host|use-authentication-mqcsp|mqDefaults)\b)`)
	lines := strings.Split(string(req.Env.Data), "\n")
	uncommented := 0
	for i, l := range lines {
		if marker.MatchString(l) {
			lines[i] = marker.ReplaceAllString(l, "${1}${2}")
			uncommented++
		}
	}
	if uncommented != 4 {
		t.Fatalf("env.yaml no longer carries the four commented other-key example lines, found %d", uncommented)
	}
	req.Env.Data = []byte(strings.Join(lines, "\n"))
	out, errs, warns := gen.Config(req, testResolver(dir))
	if len(errs) != 0 {
		t.Fatalf("the uncommented examples must generate, got: %v", errs)
	}
	for _, w := range warns {
		if strings.Contains(w.Msg, "mqcsp") || strings.Contains(w.Msg, "connect-retries-per-host") {
			t.Errorf("the uncommented examples raised a finding: %v", w)
		}
	}
	for _, want := range []string{"                use-authentication-mqcsp: false\n", "                connect-retries-per-host: 3\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q under its binder:\n%s", want, out)
		}
	}
}

// TestEnvExtraHostsAndResourcesExamplesValidWhenUncommented keeps the
// extraHosts and docker/podman resources examples shipped in env.yaml honest:
// uncommented, the file has one error and only that one, the one the comments
// promise -- validate refuses host-gateway while the file's kubernetes: section
// is present, since a pod's hostAliases takes an address only.
func TestEnvExtraHostsAndResourcesExamplesValidWhenUncommented(t *testing.T) {
	dir := t.TempDir()
	req := shippedExamplesRequest(t, dir)
	writeExampleStores(t, dir)
	marker := regexp.MustCompile(`^(\s*)# ((?:  )*(?:extraHosts:|- ip: |hostnames:|- (?:mq1(?:\.internal)?|host\.docker\.internal)\b|resources:|cpu: "1\.5"|cpuset: |memory: 1g))`)
	lines := strings.Split(string(req.Env.Data), "\n")
	uncommented := 0
	for i, l := range lines {
		if marker.MatchString(l) {
			lines[i] = marker.ReplaceAllString(l, "${1}${2}")
			uncommented++
		}
	}
	// extraHosts: 1 + 2 entries and their hostnames: 2 + 3 names, plus the
	// four resources lines of each of docker and podman.
	if uncommented != 16 {
		t.Fatalf("env.yaml no longer carries the commented extraHosts and resources examples, found %d lines", uncommented)
	}
	req.Env.Data = []byte(strings.Join(lines, "\n"))
	errs, _ := gen.Validate(req, testResolver(dir))
	if len(errs) != 1 || !strings.Contains(errs[0].Msg, `extraHosts[1].ip "host-gateway": has no form on Kubernetes`) {
		t.Fatalf("want the kubernetes host-gateway error alone, got: %v", errs)
	}
}

// TestEnvCreatedStoreExamplesValidWhenUncommented keeps the created-store
// examples shipped in env.yaml honest: uncommented -- every line from
// "# broker-ca:" to the end of the tls.stores block loses its "# " -- the set
// still validates with no error, and every example store is read: the one
// finding about each is that no connection selects it. validate reads each
// store a platform loads, as deploy does, and opens it with its password, and
// the examples ship none, so real stores sit where env.yaml names the selected
// ones, opened by the passwords their -env variables are set to here.
func TestEnvCreatedStoreExamplesValidWhenUncommented(t *testing.T) {
	dir := t.TempDir()
	req := shippedExamplesRequest(t, dir)
	writeExampleStores(t, dir)
	lines := strings.Split(string(req.Env.Data), "\n")
	start := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "    # broker-ca:") {
			start = i
		}
	}
	if start < 0 {
		t.Fatal("env.yaml no longer carries the commented # broker-ca: created-store example")
	}
	for i := start; i < len(lines) && strings.HasPrefix(lines[i], "    # "); i++ {
		lines[i] = "    " + strings.TrimPrefix(lines[i], "    # ")
	}
	req.Env.Data = []byte(strings.Join(lines, "\n"))
	errs, warns := gen.Validate(req, testResolver(dir))
	if len(errs) != 0 {
		t.Fatalf("the uncommented examples must validate, got: %v", errs)
	}
	for _, name := range []string{"broker-ca", "partner-ca", "client-id", "legacy-ca", "broker-id"} {
		found := false
		for _, w := range warns {
			found = found || strings.Contains(w.Msg, `tls.stores "`+name+`" is not selected by any connection`)
		}
		if !found {
			t.Errorf("no not-selected finding for %s, so the example was not read: %v", name, warns)
		}
	}
}

// shippedExamplesRequest writes the embedded example set into dir and loads it
// the way `generate config` does -- env.yaml, then the workflows its
// workflows.dir and file_pattern select -- into a gen.Request.
// writeExampleStores puts a real store where env.yaml's example tls.stores
// name each one, and sets the -env passwords that open them. validate reads
// every store a platform loads, as deploy does, and the examples ship none.
func writeExampleStores(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "certs"), 0o755); err != nil {
		t.Fatal(err)
	}
	ca := certfixture.CA(t, "Example Root")
	client := certfixture.Issue(t, ca, "example-client")
	for name, store := range map[string][]byte{
		"solace-ca":     certfixture.TrustStorePKCS12(t, "example-pw", ca),
		"solace-client": certfixture.KeyStorePKCS12(t, "example-pw", client, ca),
		"mq-ca":         certfixture.TrustStorePKCS12(t, "example-pw", ca),
		"mq-client":     certfixture.KeyStorePKCS12(t, "example-pw", client, ca),
	} {
		if err := os.WriteFile(filepath.Join(dir, "certs", name+".p12"), store, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range []string{"SOLACE_TRUSTSTORE_PASSWORD", "SOLACE_KEYSTORE_PASSWORD", "MQ_TRUSTSTORE_PASSWORD", "MQ_KEYSTORE_PASSWORD"} {
		t.Setenv(v, "example-pw")
	}
}

func shippedExamplesRequest(t *testing.T, dir string) gen.Request {
	t.Helper()
	if _, _, err := Write(dir, false); err != nil {
		t.Fatal(err)
	}

	envPath := filepath.Join(dir, "env.yaml")
	envData, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatal(err)
	}
	e, err := spec.LoadEnv(envData, testResolver(dir).Home)
	if err != nil {
		t.Fatal(err)
	}
	wfDir := e.Workflows.Dir
	if !filepath.IsAbs(wfDir) {
		wfDir = filepath.Join(dir, wfDir)
	}
	absEnv, err := filepath.Abs(envPath)
	if err != nil {
		t.Fatal(err)
	}
	sr, err := scan.Scan(wfDir, e.Workflows.FilePattern, absEnv)
	if err != nil {
		t.Fatal(err)
	}

	req := gen.Request{Env: &gen.File{Name: filepath.Base(envPath), Data: envData}}
	for _, p := range sr.WorkflowFiles {
		wd, rerr := os.ReadFile(p)
		if rerr != nil {
			t.Fatal(rerr)
		}
		req.Workflows = append(req.Workflows, gen.File{Name: filepath.Base(p), Data: wd})
	}
	return req
}

// goldenSpecsDir is internal/gen's golden fixture set, relative to this package.
const goldenSpecsDir = "../../testdata/golden/specs"

// TestWorkflowExamplesMatchGoldenSpecs pins the one piece of duplication between
// the embedded example set and internal/gen's golden fixtures: the four
// workflow-*.yaml files are byte-identical copies. They cannot be a single file
// because //go:embed (examples.go) cannot reach outside this package directory,
// so the copies are deliberate -- but nothing else stops them drifting apart,
// which would leave `examples` shipping workflows the golden suite never renders.
//
// env.yaml is deliberately NOT compared: the two diverge on purpose (the example
// teaches and carries docker:/podman:, the golden exercises syslog + libs PVC for
// branch coverage). TestShippedExamplesGenerateConfig above is what guards the
// example env.yaml instead.
func TestWorkflowExamplesMatchGoldenSpecs(t *testing.T) {
	for _, name := range []string{"workflow-0.yaml", "workflow-1.yaml", "workflow-2.yaml", "workflow-3.yaml"} {
		embedded, err := files.ReadFile("files/" + name) // embed.FS always uses '/'
		if err != nil {
			t.Fatalf("reading embedded files/%s: %v", name, err)
		}
		golden, err := os.ReadFile(filepath.Join(goldenSpecsDir, name))
		if err != nil {
			t.Fatalf("reading golden %s: %v", name, err)
		}
		if !bytes.Equal(embedded, golden) {
			t.Errorf("internal/examples/files/%s and %s/%s have drifted apart; copy the intended version over the other, "+
				"or if the divergence is deliberate, drop %s from this test and say why", name, goldenSpecsDir, name, name)
		}
	}
}

// testResolver builds a gen.Resolver the same way cmd/solmq-conn-util/main.go's
// resolver()/fileReader()/absResolver() do: real env lookups, and file/path
// resolution relative to dir, with dir standing in for the home directory a
// leading ~ expands to.
func testResolver(dir string) gen.Resolver {
	abs := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(dir, p)
	}
	return gen.Resolver{
		Env:      os.LookupEnv,
		ReadFile: func(p string) ([]byte, error) { return os.ReadFile(abs(p)) },
		Abs:      abs,
		Home:     func() (string, error) { return dir, nil },
	}
}
