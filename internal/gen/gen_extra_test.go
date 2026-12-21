package gen

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/containerart/artifacttest"
	"github.com/hafio/go-deploy-utility/kube"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/certfixture"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/consolidate"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/logback"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/podmangen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusscript"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/tls"
)

// TestParsePassesVariableReferencesOn pins that parse() expands nothing: every
// ${...} in a workflow reaches the model as written -- set, unset, with a
// default or in a credential field alike -- and none is warned about. A field
// with a grammar refuses one in validate; a free-text field passes it on, for
// Spring to resolve in application.yml.
func TestParsePassesVariableReferencesOn(t *testing.T) {
	env := File{Name: "env.yaml", Data: nil}
	wf := File{Name: "workflow-0.yaml", Data: []byte(`
source:
  solace:
    host: tcps://${HOST}:55443
    msg-vpn: ${VPN:fallback-vpn}
    client-username: literal-user
    client-password-env: ${TYPO_CRED}
    queue: Q.IN
target:
  mq:
    conn-name: ${TYPO}(1414)
    queue-manager: QM1
    channel: CH
    queue: Q.OUT
`)}
	lookup := func(name string) (string, bool) {
		if name == "HOST" {
			return "broker.internal", true
		}
		return "", false
	}
	wfs, _, issues, warns := parse(Request{Env: &env, Workflows: []File{wf}}, Resolver{Env: lookup})
	if len(issues) != 0 {
		t.Fatalf("unexpected parse issues: %v", issues)
	}
	src := wfs[0].Source
	for _, c := range []struct{ field, got, want string }{
		{"a set variable", src.Host, "tcps://${HOST}:55443"},
		{"a variable with a default", src.MsgVPN, "${VPN:fallback-vpn}"},
		{"a credential field", src.ClientPassEnv, "${TYPO_CRED}"},
		{"an unset variable", wfs[0].Target.ConnName, "${TYPO}(1414)"},
	} {
		if c.got != c.want {
			t.Errorf("%s must pass on as written: got %q, want %q", c.field, c.got, c.want)
		}
	}
	if len(warns) != 0 {
		t.Errorf("nothing is expanded, so nothing is warned about, got %v", warns)
	}
}

// TestConfigWritesVariableReferencesAsWritten pins the free-text half end to
// end through gen.Config: a ${...} in a field with no grammar of its own -- a
// connection's other key, a solaceDefaults value -- reaches application.yml as
// written, never expanded from the tool's environment, which holds a value for
// it here.
func TestConfigWritesVariableReferencesAsWritten(t *testing.T) {
	env := `connections:
  prod-solace:
    solace:
      host: tcp://b:55555
      msg-vpn: prod
      client-username: u
      client-password-env: SOL_PASSWORD
      client-name: ${HOSTNAME}
solaceDefaults:
  reconnect-retries: ${RECONNECT_RETRIES}
`
	wf := File{Name: "wf-00.yaml", Data: []byte("source:\n  solace:\n    conn-ref: prod-solace\n    queue: IN\n" +
		"target:\n  mq:\n    conn-name: h(1414)\n    queue-manager: QM\n    channel: C\n    user: u\n    password: p\n    queue: OUT\n")}
	res := Resolver{Rand: fixedStatusRand, Env: func(name string) (string, bool) { return "expanded-" + name, true }}
	out, errs, _ := Config(Request{Env: &File{Name: "env.yaml", Data: []byte(env)}, Workflows: []File{wf}}, res)
	if len(errs) != 0 {
		t.Fatalf("Config: %v", errs)
	}
	for _, want := range []string{"client-name: ${HOSTNAME}\n", "reconnect-retries: ${RECONNECT_RETRIES}\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q, written as in env.yaml:\n%s", want, out)
		}
	}
	if strings.Contains(out, "expanded-HOSTNAME") || strings.Contains(out, "expanded-RECONNECT_RETRIES") {
		t.Errorf("a ${...} is never expanded from the tool's environment:\n%s", out)
	}
}

func TestResolveStores(t *testing.T) {
	stores := []consolidate.StoreUse{{Name: "mq-ca", File: "certs/t.jks"}, {Name: "mq-client", File: "certs/k.jks", Private: true}}
	sf, _, err := resolveStores(stores, spec.TLSConfig{}, Resolver{ReadFile: func(string) ([]byte, error) { return pfxShell(t, 64), nil }})
	if err != nil || len(sf) != 2 || sf[0].Name != "mq-ca" || sf[1].Name != "mq-client" {
		t.Fatalf("sf=%+v err=%v", sf, err)
	}
	// Each entry is the store's own bytes: the module base64-encodes the data.
	if want := pfxShell(t, 64); !slices.Equal(sf[0].Data, want) || !slices.Equal(sf[1].Data, want) {
		t.Errorf("store data = %d and %d bytes, want the %d bytes read", len(sf[0].Data), len(sf[1].Data), len(want))
	}
	if _, _, err := resolveStores(stores, spec.TLSConfig{}, Resolver{}); err == nil {
		t.Error("no ReadFile should error")
	}
	_, _, err = resolveStores(stores, spec.TLSConfig{}, Resolver{ReadFile: func(string) ([]byte, error) { return nil, errors.New("x") }})
	if err == nil || !strings.Contains(err.Error(), `reading tls.stores.mq-ca.existing.pkcs12 "certs/t.jks"`) {
		t.Errorf("read error should propagate naming the store, got %v", err)
	}
	if sf2, _, err := resolveStores(nil, spec.TLSConfig{}, Resolver{ReadFile: func(string) ([]byte, error) { return nil, nil }}); err != nil || len(sf2) != 0 {
		t.Fatalf("no stores: %v %v", sf2, err)
	}
	// A set kubectl apply would refuse for size stops here, naming the stores:
	// its last-applied annotation caps the object at 256 KiB, far below the
	// 1 MiB a Secret may hold.
	sized := func(n int) func(string) ([]byte, error) {
		b := pfxShell(t, n)
		return func(string) ([]byte, error) { return b, nil }
	}
	_, _, err = resolveStores(stores, spec.TLSConfig{}, Resolver{ReadFile: sized(100_000)})
	if err == nil || !strings.Contains(err.Error(), "over the 262144 bytes kubectl apply carries") || !strings.Contains(err.Error(), "mq-ca 133336 bytes") || !strings.Contains(err.Error(), "existing: {secret: {name: <name>}}") {
		t.Errorf("want the apply size error naming the stores and the way out, got %v", err)
	}
	if _, _, err := resolveStores(stores, spec.TLSConfig{}, Resolver{ReadFile: sized(90_000)}); err != nil {
		t.Errorf("two 90000-byte stores fit, got %v", err)
	}
	// A store kept in an operator's Secret is not the tool's to carry.
	held := []consolidate.StoreUse{{Name: "mq-ca", File: "certs/t.jks", Secret: &spec.StoreSecret{Name: "theirs"}}}
	if sf, _, err := resolveStores(held, spec.TLSConfig{}, Resolver{}); err != nil || sf != nil {
		t.Errorf("a cluster-held store is never read: %v %v", sf, err)
	}
}

func TestToIssues(t *testing.T) {
	// The path-basename cases moved to spec.TestBaseName with the helper itself.
	if iss := toIssues([]string{"a", "b"}); len(iss) != 2 || iss[0].Msg != "a" {
		t.Errorf("toIssues=%v", iss)
	}
}

// ---- names, paths, mounts (docker/podman plumbing) --------------------------

// TestPodmanFileSecretNames pins the three document secrets a podman instance
// can own, the store secret's name, and that none of them can take a
// credential's name: a credential is stored as <name>-<stable>, and a stable
// name matches [A-Za-z_][A-Za-z0-9_]*, which no file suffix does.
func TestPodmanFileSecretNames(t *testing.T) {
	got := PodmanFileSecretNames("c")
	want := []string{"c-application.yml", "c-status-script", "c-logback-spring.xml"}
	if !slices.Equal(got, want) {
		t.Errorf("PodmanFileSecretNames = %q, want %q", got, want)
	}
	if n := PodmanStoreSecretName("c", "mq-ca"); n != "c-tls-mq-ca" {
		t.Errorf("PodmanStoreSecretName = %q, want c-tls-mq-ca", n)
	}
	stable := regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	for _, n := range append(got, PodmanStoreSecretName("c", "a")) {
		if suffix := strings.TrimPrefix(n, "c-"); stable.MatchString(suffix) {
			t.Errorf("file secret suffix %q could also be a credential's stable name", suffix)
		}
	}
}

// TestPodmanUnitSecrets pins what remove reads from the instance's own unit
// before deleting it: every Secret= line named after the container -- a
// credential, a document, a store -- in the unit's order, and never another
// instance's secret or the bare prefix.
func TestPodmanUnitSecrets(t *testing.T) {
	unit := "[Container]\n" +
		"Secret=c-application.yml,type=mount,target=/app/external/application.yml\n" +
		"Secret=c-SOL_PASSWORD,type=mount,target=/run/secrets/SOL_PASSWORD\n" +
		"  Secret=c-tls-mq-ca,type=mount,target=" + spec.DefaultStoresMountPath + "/mq-ca\n" +
		"Secret=c-,type=mount,target=/x\n" +
		"Secret=other-SOL_PASSWORD,type=mount,target=/y\n" +
		"Volume=/srv/c-libs:/app/libs:ro\n"
	got := PodmanUnitSecrets(unit, "c")
	if want := []string{"c-application.yml", "c-SOL_PASSWORD", "c-tls-mq-ca"}; !slices.Equal(got, want) {
		t.Errorf("PodmanUnitSecrets = %q, want %q", got, want)
	}
	if got := PodmanUnitSecrets("", "c"); got != nil {
		t.Errorf("no unit, no secrets: %q", got)
	}
}

// TestResolvePodmanFiles covers what deploy loads into podman's secret store
// for the files a unit mounts: a document as rendered, a store read byte for
// byte (binary content included), and every way a file can fail podman's
// limits -- each stopping before anything is created, naming the file and
// never its content.
func TestResolvePodmanFiles(t *testing.T) {
	const binary = "\x00\xfe\xedJKS\xff\r\n"
	files := map[string][]byte{
		"./certs/t.jks":     []byte(binary),
		"./certs/max.jks":   []byte(strings.Repeat("k", 511999)),
		"./certs/big.jks":   []byte(strings.Repeat("S", 512000)),
		"./certs/empty.jks": {},
	}
	res := Resolver{ReadFile: func(p string) ([]byte, error) {
		if b, ok := files[p]; ok {
			return b, nil
		}
		return nil, fs.ErrNotExist
	}}
	doc := PodmanFile{StoreName: "c-application.yml", Data: "a: 1\n"}
	store := func(src string) PodmanFile {
		return PodmanFile{StoreName: "c-tls-mq-ca", Source: src, Field: "tls.stores.mq-ca.existing.pkcs12"}
	}

	kvs, _, err := ResolvePodmanFiles([]PodmanFile{doc, store("./certs/t.jks"), store("./certs/max.jks")}, res)
	if err != nil {
		t.Fatalf("ResolvePodmanFiles: %v", err)
	}
	if len(kvs) != 3 || kvs[0] != (KV{Key: "c-application.yml", Val: "a: 1\n"}) || kvs[1] != (KV{Key: "c-tls-mq-ca", Val: binary}) || len(kvs[2].Val) != 511999 {
		t.Errorf("resolved = %q", kvs)
	}

	for _, c := range []struct {
		name  string
		file  PodmanFile
		res   Resolver
		want  string
		cause error
	}{
		{"missing store", store("./certs/gone.jks"), res, `reading tls.stores.mq-ca.existing.pkcs12 "./certs/gone.jks" for podman's secret store`, fs.ErrNotExist},
		{"no file access", store("./certs/t.jks"), Resolver{}, `cannot read tls.stores.mq-ca.existing.pkcs12 "./certs/t.jks" for podman's secret store (no file access)`, nil},
		{"empty store", store("./certs/empty.jks"), res, `tls.stores.mq-ca.existing.pkcs12 "./certs/empty.jks" is empty, and podman's secret store cannot hold an empty secret`, nil},
		{"over the limit", store("./certs/big.jks"), res, `tls.stores.mq-ca.existing.pkcs12 "./certs/big.jks" is 512000 bytes, over the 511999 bytes podman's secret store holds per secret`, nil},
		{"empty document", PodmanFile{StoreName: "c-application.yml"}, res, "c-application.yml is empty", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			kvs, _, err := ResolvePodmanFiles([]PodmanFile{doc, c.file}, c.res)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to contain %q", err, c.want)
			}
			if kvs != nil {
				t.Errorf("a failure must return nothing to load, got %d entries", len(kvs))
			}
			if c.cause != nil && !errors.Is(err, c.cause) {
				t.Errorf("err = %v, want it to wrap %v", err, c.cause)
			}
			if strings.Contains(err.Error(), "SSSS") || strings.Contains(err.Error(), "a: 1") {
				t.Errorf("error carries file content: %v", err)
			}
		})
	}
}

func TestTargetMounts(t *testing.T) {
	stores := []consolidate.StoreUse{{Name: "mq-ca", File: "certs/t.jks"}, {Name: "made", Trusted: true, Created: true}, {Name: "mq-client", File: "certs/k.jks", Private: true}}
	res := Resolver{Abs: func(p string) string { return "/abs/" + p }}
	// The store bind-mount target is the in-container store dir plus the store's
	// name; only the host Source comes from res.Abs. Stores are not opt-in --
	// every selected existing store is mounted because application.yml already
	// points at the mounted path. A created store has no host file to mount.
	sm, lm := targetMounts(stores, &spec.LibsMount{Dir: "libs"}, res)
	if len(sm) != 2 {
		t.Fatalf("store mounts=%d want 2", len(sm))
	}
	if sm[0].Source != "/abs/certs/t.jks" || sm[0].Target != spec.DefaultStoresMountPath+"/mq-ca" || sm[0].Field != StoreField("mq-ca") || sm[0].Private {
		t.Errorf("store mount 0 = %+v", sm[0])
	}
	if sm[1].Target != spec.DefaultStoresMountPath+"/mq-client" || sm[1].Field != "tls.stores.mq-client.existing.pkcs12" || !sm[1].Private {
		t.Errorf("store mount 1 = %+v", sm[1])
	}
	if hm := hostMounts(sm, nil); len(hm) != 2 || hm[0].Private || !hm[1].Private {
		t.Errorf("hostMounts must carry Private: %+v", hm)
	}
	// The libs target is the fixed image path too; only Dir is the operator's.
	if lm == nil || lm.Source != "/abs/libs" || lm.Target != spec.DefaultLibsMountPath || lm.Field != MountLibs {
		t.Errorf("libs mount = %+v", lm)
	}
	// No selected store is the only way to get no store mounts, and libs stays
	// opt-in: it has a host dir to name.
	if sm2, lm2 := targetMounts(nil, nil, res); sm2 != nil || lm2 != nil {
		t.Errorf("no stores and no libs should yield no mounts: %v %v", sm2, lm2)
	}
}

// TestConfigRejectsSecretNameConflict pins gen.build's refusal. With
// spec.GeneratedNamePrefix reserved, an operator's -env name can no longer reach
// a derived one, so the reachable collision is two derived names folding
// together: stableToken maps runs of punctuation to a single '_', and nothing
// upstream rejects two management users differing only in punctuation. Config
// must fail naming the shared key and both positions, rather than render a
// config where one credential silently takes the other's password.
func TestConfigRejectsSecretNameConflict(t *testing.T) {
	env := File{Name: "env.yaml", Data: []byte(`
security:
  users:
    - name: ops.1
      password: first-pass
    - name: ops-1
      password: second-pass
`)}
	wf := File{Name: "workflow-0.yaml", Data: []byte(`
source:
  solace:
    host: tcp://broker.internal:55555
    msg-vpn: prod
    queue: Q.IN
target:
  mq:
    conn-name: host(1414)
    queue-manager: QM1
    channel: CH
    queue: Q.OUT
`)}
	res := Resolver{Env: func(string) (string, bool) { return "v", true }, Rand: fixedStatusRand}
	req := Request{Env: &env, Workflows: []File{wf}}

	// The message must name both claiming positions, not just the contested key:
	// a derived name appears nowhere in the spec, so the key alone does not tell
	// the operator which field to edit.
	wants := []string{
		"_GEN_SECURITY_USER_OPS_1_PASSWORD",
		"security.users[ops.1].password",
		"security.users[ops-1].password",
	}
	check := func(t *testing.T, what string, errs []Issue) {
		t.Helper()
		joined := ""
		for _, e := range errs {
			joined += e.String() + "\n"
		}
		for _, w := range wants {
			if !strings.Contains(joined, w) {
				t.Errorf("%s: error must mention %q, got:\n%s", what, w, joined)
			}
		}
	}

	out, errs, _ := Config(req, res)
	check(t, "Config", errs)
	if out != "" {
		t.Errorf("a rejected config must render nothing, got %d bytes", len(out))
	}

	// Validate must catch it too. A collision is only visible once consolidate
	// assigns names, so without the build call on the validate path this spec
	// would lint clean and fail only at generate/deploy.
	verrs, _ := Validate(req, res)
	check(t, "Validate", verrs)
}

// TestValidateCleanSpecStillPasses guards the build call Validate now makes: a
// spec with no collision must not pick up errors from it, and consolidate's own
// warnings must not start leaking into validate output.
func TestValidateCleanSpecStillPasses(t *testing.T) {
	env := File{Name: "env.yaml", Data: nil}
	wf := File{Name: "workflow-0.yaml", Data: []byte(`
source:
  solace:
    host: tcps://broker.internal:55443
    msg-vpn: prod
    client-username: connector
    client-password-env: SOL_PASSWORD
    queue: Q.IN
target:
  mq:
    conn-name: host(1414)
    queue-manager: QM1
    channel: CH
    password-env: MQ_CORE_PASSWORD
    queue: Q.OUT
`)}
	errs, _ := Validate(Request{Env: &env, Workflows: []File{wf}},
		Resolver{Env: func(string) (string, bool) { return "v", true }, Rand: fixedStatusRand})
	if len(errs) != 0 {
		t.Errorf("a clean spec must validate without errors, got %v", errs)
	}
}

// TestResolveCredentials covers the behaviors ResolveCredentials must get
// right: a literal reference passes its value straight through, an -env
// reference is read from the resolver's environment, and an unset or set but
// empty variable fails loud with a message that names the stable secret and
// the variable -- never a value (S3).
func TestResolveCredentials(t *testing.T) {
	if kvs, err := ResolveCredentials(nil, Resolver{}); err != nil || len(kvs) != 0 {
		t.Errorf("nil refs -> no kvs, no error: %v %v", kvs, err)
	}

	refs := []consolidate.SecretRef{
		{Stable: "PROD_SOLACE_CLIENT_USERNAME", Literal: "connector"},
		{Stable: "PROD_SOLACE_CLIENT_PASSWORD", EnvVar: "SOL_PASSWORD"},
	}
	env := map[string]string{"SOL_PASSWORD": "s3cr3t"}
	kvs, err := ResolveCredentials(refs, Resolver{Env: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []KV{
		{Key: "PROD_SOLACE_CLIENT_USERNAME", Val: "connector"},
		{Key: "PROD_SOLACE_CLIENT_PASSWORD", Val: "s3cr3t"},
	}
	if len(kvs) != len(want) || kvs[0] != want[0] || kvs[1] != want[1] {
		t.Fatalf("kvs = %+v, want %+v", kvs, want)
	}

	// Unset -env variable: fail loud, naming the stable secret and the variable.
	_, err = ResolveCredentials(
		[]consolidate.SecretRef{{Stable: "MQ_CONN_1_PASSWORD", EnvVar: "MQ_PW"}},
		Resolver{Env: func(string) (string, bool) { return "", false }},
	)
	if err == nil {
		t.Fatal("expected an error for an unset environment variable")
	}
	if !strings.Contains(err.Error(), "MQ_CONN_1_PASSWORD") || !strings.Contains(err.Error(), "MQ_PW") {
		t.Errorf("error %q should name the stable secret and the variable", err.Error())
	}

	// Set but empty is refused too: deploying with a blank password is worse than
	// refusing to deploy.
	_, err = ResolveCredentials(
		[]consolidate.SecretRef{{Stable: "MQ_CONN_1_PASSWORD", EnvVar: "MQ_PW"}},
		Resolver{Env: func(string) (string, bool) { return "", true }},
	)
	if err == nil {
		t.Fatal("expected an error for a set but empty environment variable")
	}
	if !strings.Contains(err.Error(), "MQ_CONN_1_PASSWORD") || !strings.Contains(err.Error(), "MQ_PW, which is set but empty") {
		t.Errorf("error %q should name the stable secret and say the variable is set but empty", err.Error())
	}

	// No environment access at all: also fails loud, not silently.
	_, err = ResolveCredentials(
		[]consolidate.SecretRef{{Stable: "MQ_CONN_1_PASSWORD", EnvVar: "MQ_PW"}},
		Resolver{},
	)
	if err == nil {
		t.Fatal("expected an error when the resolver has no environment access")
	}
}

// ---- sharding (>20 workflows) ----------------------------------------------

// synthWorkflows builds n minimal, valid workflows (distinct queues per index).
func synthWorkflows(n int) []spec.Workflow {
	var wfs []spec.Workflow
	for i := 0; i < n; i++ {
		wfs = append(wfs, spec.Workflow{
			File: fmt.Sprintf("wf-%02d.yaml", i), Enabled: true, SourceSet: true, TargetSet: true,
			Source: spec.Side{System: spec.SystemSolace, Host: "tcp://b", MsgVPN: "v", ClientUser: "u", ClientPass: "p", DestKind: spec.DestQueue, Dest: fmt.Sprintf("IN-%d", i)},
			Target: spec.Side{System: spec.SystemMQ, ConnName: "h(1414)", QueueManager: "QM", Channel: "C", User: "u", Password: "p", DestKind: spec.DestQueue, Dest: fmt.Sprintf("OUT-%d", i)},
		})
	}
	return wfs
}

// synthWorkflowFiles renders synthWorkflows as gen.File YAML for end-to-end tests.
func synthWorkflowFiles(n int) []File {
	var fs []File
	for i := 0; i < n; i++ {
		data := fmt.Sprintf(`source:
  solace:
    host: tcp://b
    msg-vpn: v
    client-username: u
    client-password: p
    queue: IN-%d
target:
  mq:
    conn-name: h(1414)
    queue-manager: QM
    channel: C
    user: u
    password: p
    queue: OUT-%d
`, i, i)
		fs = append(fs, File{Name: fmt.Sprintf("wf-%02d.yaml", i), Data: []byte(data)})
	}
	return fs
}

// synthTLSWorkflowFiles is synthWorkflowFiles with a TLS MQ target selecting
// the truststore ts and, when ks is not empty, the keystore ks -- so the
// selected stores are mounted.
func synthTLSWorkflowFiles(n int, ts, ks string) []File {
	sel := "    tls: true\n    cipher: TLS_X\n    truststore: " + ts + "\n"
	if ks != "" {
		sel += "    keystore: " + ks + "\n"
	}
	fs := synthWorkflowFiles(n)
	for i := range fs {
		fs[i].Data = []byte(strings.Replace(string(fs[i].Data), "    queue: OUT-", sel+"    queue: OUT-", 1))
	}
	return fs
}

// TestConfigNumbersWorkflowsInLsOrder pins the second place workflow ids are
// assigned -- gen.parse over an explicit file list -- to the same order the
// folder scan uses: the one LC_ALL=C ls lists, so 10.yaml becomes workflow 0
// ahead of 2.yaml, whatever order the caller handed the files over in.
func TestConfigNumbersWorkflowsInLsOrder(t *testing.T) {
	files := synthWorkflowFiles(2)
	files[0].Name, files[1].Name = "2.yaml", "10.yaml"
	out, errs, _ := Config(Request{Workflows: files}, Resolver{Rand: fixedStatusRand})
	if len(errs) != 0 {
		t.Fatalf("Config: %v", errs)
	}
	for _, want := range []string{
		"        input-0:\n          destination: IN-1\n",
		"        input-1:\n          destination: IN-0\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q -- 10.yaml (IN-1) must be workflow 0:\n%s", want, out)
		}
	}
}

// extraKeysEnv is env.yaml for the extra-key end-to-end tests: a reusable
// Solace connection carrying another key, the management session built from
// it, and an mqDefaults block.
const extraKeysEnv = `connections:
  prod-solace:
    solace:
      host: tcp://b:55555
      msg-vpn: prod
      client-username: u
      client-password-env: SOL_PASSWORD
      client-name: ${HOSTNAME}
leaderElection:
  mode: active_standby
  queue: mgmt-q
  conn-ref: prod-solace
mqDefaults:
  application-name: fleet
`

// extraKeysWorkflow is a workflow with an inline MQ source carrying other
// keys (one in IBM's camelCase spelling, one nested) and a conn-ref target.
const extraKeysWorkflow = `source:
  mq:
    conn-name: h(1414)
    queue-manager: QM
    channel: C
    user: u
    password: p
    queue: IN
    userAuthenticationMQCSP: false
    pool:
      max-connections: 5
target:
  solace:
    conn-ref: prod-solace
    queue: OUT
`

// extraKeysResolver resolves every -env credential, so the only findings are
// the ones under test.
var extraKeysResolver = Resolver{Env: func(string) (string, bool) { return "v", true }, Rand: fixedStatusRand}

// TestConfigCarriesExtraKeysEndToEnd pins the whole path through gen.Config:
// an inline side's other keys land under its own binder beside the tool's
// keys, after the mqDefaults entry; a connection's other key reaches both
// the binder a conn-ref side builds from it and the management session; and a
// ${...} inside one reaches application.yml as typed.
func TestConfigCarriesExtraKeysEndToEnd(t *testing.T) {
	req := Request{Env: &File{Name: "env.yaml", Data: []byte(extraKeysEnv)}, Workflows: []File{{Name: "wf-00.yaml", Data: []byte(extraKeysWorkflow)}}}
	out, errs, warns := Config(req, extraKeysResolver)
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if issuesContain(warns, "HOSTNAME") || issuesContain(warns, "userAuthenticationMQCSP") {
		t.Errorf("no finding is due on these keys, got %v", warns)
	}
	extras := "                application-name: fleet\n                userAuthenticationMQCSP: false\n                pool:\n                  max-connections: 5\n"
	for _, want := range []string{
		extras,
		"                client-password: ${SOL_PASSWORD}\n                client-name: ${HOSTNAME}\n",
		"        client-password: ${SOL_PASSWORD}\n        client-name: ${HOSTNAME}\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing:\n%s\nin:\n%s", want, out)
		}
	}
	// Siblings of the tool's own keys, after them, not inside an
	// additional-properties block.
	if strings.Index(out, "                conn-name: h(1414)\n") > strings.Index(out, extras) || strings.Contains(out, "additional-properties") {
		t.Errorf("the extra keys must follow the tool's keys as siblings:\n%s", out)
	}
}

// TestConfigRejectsExtraKeysBesideConnRef pins that another key beside
// conn-ref fails the render like any connection field there would.
func TestConfigRejectsExtraKeysBesideConnRef(t *testing.T) {
	wf := strings.Replace(extraKeysWorkflow, "    conn-ref: prod-solace\n", "    conn-ref: prod-solace\n    client-name: mine\n", 1)
	req := Request{Env: &File{Name: "env.yaml", Data: []byte(extraKeysEnv)}, Workflows: []File{{Name: "wf-00.yaml", Data: []byte(wf)}}}
	if out, errs, _ := Config(req, extraKeysResolver); out != "" || !issuesContain(errs, "may set only queue/topic") {
		t.Errorf("an extra key beside conn-ref must fail the render, got out=%q errs=%v", out, errs)
	}
}

// TestConfigWarnsOnANearMissKeyButStillRenders pins that a probable typo is a
// warning, not a block: the key passes through and the config still renders.
func TestConfigWarnsOnANearMissKeyButStillRenders(t *testing.T) {
	wf := strings.Replace(extraKeysWorkflow, "    userAuthenticationMQCSP: false\n", "    queue-managr: QM\n", 1)
	req := Request{Env: &File{Name: "env.yaml", Data: []byte(extraKeysEnv)}, Workflows: []File{{Name: "wf-00.yaml", Data: []byte(wf)}}}
	out, errs, warns := Config(req, extraKeysResolver)
	if len(errs) != 0 || !strings.Contains(out, "                queue-managr: QM\n") {
		t.Errorf("the typo must pass through and render, got errs=%v out:\n%s", errs, out)
	}
	if !issuesContain(warns, `did you mean "queue-manager"?`) {
		t.Errorf("want the near-miss warning, got %v", warns)
	}
}

// TestConfigWorkflowCap pins the hard cap: a folder holding more workflows than
// the image's release runs is a fatal error through the real gen.Config path
// (no sharding, no output). The release comes from image.tag in env.yaml, and a
// request with no image leaves the count unchecked.
func TestConfigWorkflowCap(t *testing.T) {
	envFor := func(tag string) *File {
		return &File{Name: "env.yaml", Data: []byte("image:\n  name: img\n  tag: " + tag + "\n")}
	}
	out, errs, _ := Config(Request{Env: envFor("3.1.0"), Workflows: synthWorkflowFiles(21)}, Resolver{})
	if out != "" {
		t.Errorf("expected no output over the cap, got:\n%s", out)
	}
	want := "21 workflows found, but connector 3.1.0 runs at most 20 (workflow ids 0..19). Split them across separate folders, each with its own env.yaml and its own kubernetes.name/docker.name/podman.name, and deploy each as its own connector"
	if !issuesContain(errs, want) {
		t.Fatalf("errs = %v, want one containing %q", errs, want)
	}
	// At the cap is still fine.
	if _, errs, _ := Config(Request{Env: envFor("3.1.0"), Workflows: synthWorkflowFiles(20)}, Resolver{}); issuesContain(errs, "workflows found") {
		t.Errorf("20 workflows should not hit the cap: %v", errs)
	}
	// 3.2 and later run 100.
	if _, errs, _ := Config(Request{Env: envFor("3.2.0"), Workflows: synthWorkflowFiles(100)}, Resolver{}); issuesContain(errs, "workflows found") {
		t.Errorf("100 workflows on 3.2.0 should not hit the cap: %v", errs)
	}
	// No image, no release, no check.
	if _, errs, _ := Config(Request{Workflows: synthWorkflowFiles(101)}, Resolver{}); issuesContain(errs, "workflows found") {
		t.Errorf("no image should leave the count unchecked: %v", errs)
	}
}

// TestGenerateKubernetesWorkflowCap covers the same cap through the
// kubernetes target: over the limit is fatal and produces no manifest.
func TestGenerateKubernetesWorkflowCap(t *testing.T) {
	envData := "image:\n  name: img\n  tag: 3.2.0\nkubernetes:\n  name: solmq\n  namespace: ns\n  service:\n    ports:\n    - port: 8090\n"
	req := Request{
		Env:       &File{Name: "env.yaml", Data: []byte(envData)},
		Workflows: synthWorkflowFiles(101),
	}
	out, errs, _ := GenerateKubernetes(req, Resolver{}, KubeOpts{})
	if out != "" {
		t.Errorf("expected no manifest over the cap, got:\n%s", out)
	}
	if !issuesContain(errs, "101 workflows found, but connector 3.2.0 runs at most 100") {
		t.Fatalf("errs = %v, want the workflow-cap message", errs)
	}
}

// TestGenerateKubernetesOmitNamespaceAndWritten: a deploy renders without the Namespace
// document (it creates the namespace itself, only when absent) and reports the kinds
// the manifest writes for its permission probes; the default render, which
// `generate kubernetes` prints, keeps the Namespace first.
func TestGenerateKubernetesOmitNamespaceAndWritten(t *testing.T) {
	envFile := &File{Name: "env.yaml", Data: []byte("image:\n  name: img\n  tag: v1\nkubernetes:\n  cli: kubectl\n" +
		"  name: solmq\n  namespace: ns\n  secrets:\n    credentials:\n      existing: their-creds\n")}
	req := Request{Env: envFile, Workflows: synthWorkflowFiles(1)}
	res := Resolver{Rand: fixedStatusRand}

	full, errs, _ := GenerateKubernetes(req, res, KubeOpts{})
	if len(errs) > 0 || !strings.HasPrefix(full, "apiVersion: v1\nkind: Namespace\n") {
		t.Fatalf("generate keeps the Namespace first, errs %v, got:\n%s", errs, full)
	}
	var written []kube.Object
	out, errs, _ := GenerateKubernetes(req, res, KubeOpts{OmitNamespace: true, Written: &written})
	if len(errs) > 0 || strings.Contains(out, "kind: Namespace") {
		t.Fatalf("a deploy render carries no Namespace, errs %v, got:\n%s", errs, out)
	}
	if want := []kube.Object{{Kind: "Deployment", Name: "solmq"}, {Kind: "Secret", Name: "solmq-config"}}; !slices.Equal(written, want) {
		t.Errorf("written = %v, want %v (no Service: no service.ports; no stores Secret: no store is carried)", written, want)
	}
}

// secretKey is the text held under key in a rendered manifest's Secret: the base64
// value of that key, decoded.
func secretKey(t *testing.T, manifest, key string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^  "` + regexp.QuoteMeta(key) + `": "([A-Za-z0-9+/=]*)"$`).FindStringSubmatch(manifest)
	if m == nil {
		t.Fatalf("no key %q in a Secret of:\n%s", key, manifest)
	}
	raw, err := base64.StdEncoding.DecodeString(m[1])
	if err != nil {
		t.Fatalf("key %q is not base64: %v", key, err)
	}
	return string(raw)
}

// fixedStatusRand fills b with a repeating 0xab pattern, giving
// resolveStatusPassword a deterministic, obviously-synthetic result
// ("ab" x16 hex-encoded) instead of a fresh crypto/rand draw every run.
func fixedStatusRand(b []byte) error {
	for i := range b {
		b[i] = 0xab
	}
	return nil
}

// Every generated application.yml must import the mounted secret files and
// must never carry a credential value or a host variable name -- only the
// ${STABLE} placeholder, with exactly one carve-out: management security is
// always on (no operator toggle left, no security: block needed here), so
// consolidate.applyStatusAccess unconditionally appends the reserved
// spec.StatusUserName account carrying its password as a literal -- the
// generated status script reads that literal back out of application.yml at
// run time, so it has nothing else to read. This guards both invariants
// end-to-end through Config: every ordinary password is a placeholder, and
// the one literal that exists is exactly the expected status-account value.
// TestConfigCarriesSecurityUserRoles is the end-to-end proof that an operator's
// roles survive the whole chain -- validate accepts them, consolidate carries
// them, render emits them -- and that the reserved status account still renders
// without any, which is what keeps it read-only. Guards the gap this test was
// written for: roles used to be documented but silently dropped, since nothing
// in the model carried the key.
func TestConfigCarriesSecurityUserRoles(t *testing.T) {
	env := &File{Name: "env.yaml", Data: []byte(`
security:
  users:
    - name: ops
      password-env: OPS_PASS
      roles:
        - admin
`)}
	res := Resolver{
		Rand: fixedStatusRand,
		Env: func(k string) (string, bool) {
			if k == "OPS_PASS" {
				return "ops-pw", true
			}
			return "", false
		},
	}
	out, errs, _ := Config(Request{Env: env, Workflows: synthWorkflowFiles(1)}, res)
	if len(errs) > 0 {
		t.Fatalf("a roles-bearing env.yaml must generate cleanly, got: %v", errs)
	}
	want := "          roles:\n            - admin\n"
	if !strings.Contains(out, want) {
		t.Errorf("missing the ops user's rendered roles block:\n%s", out)
	}
	if n := strings.Count(out, "roles:"); n != 1 {
		t.Errorf("roles: appears %d times, want 1 -- the reserved account must not emit it\n%s", n, out)
	}
}

func TestConfigNoSecretsLeak(t *testing.T) {
	wantStatusPW := strings.Repeat("ab", 16)
	pin := func(k string) (string, bool) { return wantStatusPW, k == spec.StatusUserPasswordEnvVar }
	out, errs, _ := Config(Request{Workflows: synthWorkflowFiles(1)}, Resolver{Env: pin, Rand: fixedStatusRand})
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if !strings.HasPrefix(out, "spring:\n  config:\n    import: "+ConfigImport+"\n") {
		t.Errorf("application.yml must start with the config-tree import:\n%s", out)
	}
	if strings.Contains(out, "client-username: u") || strings.Contains(out, "user: u") {
		t.Errorf("rendered config leaks a literal credential value:\n%s", out)
	}
	if !strings.Contains(out, "${_GEN_SOL_CONN_1_CLIENT_USERNAME}") || !strings.Contains(out, "${_GEN_MQ_CONN_1_USER}") {
		t.Errorf("rendered config missing expected ${STABLE} placeholders:\n%s", out)
	}

	if !strings.Contains(out, "password: "+wantStatusPW) {
		t.Errorf("expected the reserved status account's literal test password %q:\n%s", wantStatusPW, out)
	}
	for _, ln := range strings.Split(out, "\n") {
		i := strings.Index(ln, "password:")
		if i < 0 {
			continue
		}
		val := strings.TrimSpace(ln[i+len("password:"):])
		if val == wantStatusPW {
			continue // the one permitted literal: the reserved status account
		}
		if !strings.HasPrefix(val, "${") || !strings.HasSuffix(val, "}") {
			t.Errorf("password line %q carries neither a ${STABLE} placeholder nor the reserved status account's literal:\n%s", ln, out)
		}
	}
}

// ---- docker / podman generation ---------------------------------------------

func TestGenerateDockerBasics(t *testing.T) {
	envData := `timezone: UTC
image:
  name: solace/connector
  tag: "9.9"
tls:
  stores:
    ts:
      existing:
        pkcs12: ./certs/truststore.jks
      password: ts
docker:
  cli: docker
  name: solmq-connector
  restart: unless-stopped
  network:
    ports:
    - 8090
`
	req := Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: synthWorkflowFiles(1)}
	plan, errs, _ := GenerateDocker(req, Resolver{Abs: envAbs})
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if plan.Compose == "" {
		t.Fatal("empty compose")
	}
	if !strings.Contains(plan.Compose, "solace/connector:9.9") {
		t.Errorf("compose missing image:\n%s", plan.Compose)
	}

	// The compose project comes from the spec, so it is the document's first
	// line -- and it is the defaulted value here, since the docker: section
	// above sets no projectName.
	wantName := "name: \"" + spec.DefaultComposeProject + "\"\n"
	if !strings.HasPrefix(plan.Compose, wantName) {
		t.Errorf("compose must open with %q:\n%s", wantName, plan.Compose)
	}

	// One workflow, inline solace source (auto sol-conn-1) + inline mq target
	// (auto mq-conn-1): four credential positions, all literal -- so all four
	// take derived names, which carry spec.GeneratedNamePrefix.
	want := []consolidate.SecretRef{
		{Stable: "_GEN_SOL_CONN_1_CLIENT_USERNAME", Literal: "u"},
		{Stable: "_GEN_SOL_CONN_1_CLIENT_PASSWORD", Literal: "p"},
		{Stable: "_GEN_MQ_CONN_1_USER", Literal: "u"},
		{Stable: "_GEN_MQ_CONN_1_PASSWORD", Literal: "p"},
	}
	if len(plan.Secrets) != len(want) {
		t.Fatalf("secrets = %+v, want %+v", plan.Secrets, want)
	}
	for i, w := range want {
		if plan.Secrets[i] != w {
			t.Errorf("secrets[%d] = %+v, want %+v", i, plan.Secrets[i], w)
		}
	}

	// Every declared secret is a compose top-level secret (environment provider)
	// and is listed under the service's own secrets:, never written as a value.
	for _, s := range want {
		if !strings.Contains(plan.Compose, `"`+s.Stable+"\":\n") {
			t.Errorf("compose missing top-level secret %q:\n%s", s.Stable, plan.Compose)
		}
		if strings.Contains(plan.Compose, `"`+s.Stable+"\": "+s.Literal) {
			t.Errorf("compose must never carry a secret value inline (%q):\n%s", s.Stable, plan.Compose)
		}
		// The ${STABLE} placeholder application.yml carries is Spring's, resolved
		// from the configtree import of the secrets mount. application.yml is not
		// in the compose document at all -- it travels in the child environment --
		// so compose has no placeholder to substitute with the credential; the
		// text the plan hands deploy keeps it intact.
		if strings.Contains(plan.Compose, "${"+s.Stable+"}") || strings.Contains(plan.Compose, "$${"+s.Stable+"}") {
			t.Errorf("compose holds the placeholder for %q:\n%s", s.Stable, plan.Compose)
		}
		if !strings.Contains(plan.Files[0].Text, "${"+s.Stable+"}") {
			t.Errorf("application.yml for deploy lacks the placeholder for %q:\n%s", s.Stable, plan.Files[0].Text)
		}
	}
}

// TestPlansCarryTheExpandedHostPathsTheyMount pins what deploy's mount checks
// read: each plan lists the host paths its artifact bind-mounts, named by their
// env.yaml key, after the leading ~ is expanded with the home directory
// Resolver.Home returns and the rest resolved against env.yaml -- the path the
// container will read, not the spelling in the file. Docker mounts the stores
// and libs.dir; podman, whose stores come from its secret store, mounts
// libs.dir alone; neither lists anything it does not mount. With no way to find
// the home directory, a ~ path fails the render, naming its key.
func TestPlansCarryTheExpandedHostPathsTheyMount(t *testing.T) {
	const tlsBlock = `tls:
  stores:
    ts:
      existing:
        pkcs12: ~/certs/truststore.jks
      password: ts
    ks:
      existing:
        pkcs12: certs/keystore.jks
      password: ks
`
	const image = `image:
  name: solace/connector
  tag: "9.9"
`
	res := Resolver{
		Env:  func(string) (string, bool) { return "v", true },
		Home: func() (string, error) { return "/home/op", nil },
		Abs:  envAbs,
	}
	req := func(env string) Request {
		return Request{Env: &File{Name: "env.yaml", Data: []byte(env)}, Workflows: synthTLSWorkflowFiles(1, "ts", "ks")}
	}

	dp, errs, _ := GenerateDocker(req(image+tlsBlock+`docker:
  cli: docker
  name: solmq-connector
  libs:
    dir: ~/jars
`), res)
	if len(errs) > 0 {
		t.Fatalf("docker: unexpected errors: %v", errs)
	}
	want := []HostMount{
		{Field: "tls.stores.ts.existing.pkcs12", Path: "/home/op/certs/truststore.jks"},
		{Field: "tls.stores.ks.existing.pkcs12", Path: "/env/certs/keystore.jks", Private: true},
		{Field: MountLibs, Path: "/home/op/jars"},
	}
	if !slices.Equal(dp.Mounts, want) {
		t.Errorf("docker mounts = %+v, want %+v", dp.Mounts, want)
	}

	podman := image + tlsBlock + `podman:
  name: solmq-connector
  libs:
    dir: ~/jars
`
	pp, errs, _ := GeneratePodman(req(podman), res)
	if len(errs) > 0 {
		t.Fatalf("podman: unexpected errors: %v", errs)
	}
	if want := []HostMount{{Field: MountLibs, Path: "/home/op/jars"}}; !slices.Equal(pp.Mounts, want) {
		t.Errorf("podman mounts = %+v, want %+v", pp.Mounts, want)
	}

	dn, errs, _ := GenerateDocker(Request{Env: &File{Name: "env.yaml", Data: []byte(image + `docker:
  cli: docker
  name: solmq-connector
`)}, Workflows: synthWorkflowFiles(1)}, res)
	if len(errs) > 0 || dn.Mounts != nil {
		t.Errorf("docker with no stores and no libs should mount nothing: %+v %v", dn.Mounts, errs)
	}

	noHome := res
	noHome.Home = nil
	if pp, errs, _ := GeneratePodman(req(podman), noHome); pp.Mounts != nil || !issuesContain(errs, "podman.libs.dir starts with '~'") {
		t.Errorf("a ~ path with no home lookup must fail the render naming its key, got %v", errs)
	}
}

func TestGeneratePodmanQuadlet(t *testing.T) {
	envData := `timezone: UTC
image:
  name: solace/connector
  tag: "9.9"
podman:
  name: solmq-connector
  restart: always
  network:
    ports:
    - 8090
`
	req := Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: synthWorkflowFiles(1)}
	res := Resolver{Env: func(string) (string, bool) { return "v", true }}

	plan, errs, _ := GeneratePodman(req, res)
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if plan.Unit == (podmangen.Unit{}) {
		t.Error("no quadlet unit rendered")
	}
	if plan.Unit.Filename != "solmq-connector.container" {
		t.Errorf("unit filename = %q", plan.Unit.Filename)
	}
	var files []string
	for _, f := range plan.Files {
		files = append(files, f.StoreName)
	}
	if want := []string{"solmq-connector-application.yml", "solmq-connector-status-script"}; !slices.Equal(files, want) {
		t.Errorf("file secrets = %q, want %q", files, want)
	}
	if plan.Service != "solmq-connector.service" {
		t.Errorf("service = %q", plan.Service)
	}
	if len(plan.Secrets) != 4 {
		t.Fatalf("secrets = %+v, want 4 entries", plan.Secrets)
	}
	// Each secret is mounted from podman's store by its namespaced store name, at
	// an absolute target under the secrets mount rather than podman's default
	// /run/secrets. The value itself never reaches the unit.
	for _, s := range plan.Secrets {
		store := PodmanSecretStoreName("solmq-connector", s.Stable)
		want := "Secret=" + store + ",type=mount,target=" + spec.SecretsMountPath + "/" + s.Stable
		if !strings.Contains(plan.Unit.Content, want) {
			t.Errorf("unit missing secret directive %q:\n%s", want, plan.Unit.Content)
		}
	}
}

// TestConfigRendersTransformHeadersUnderItsWorkflow is the end-to-end pin for
// header transforms. The block is written in the workflow file because only the
// file knows which workflow number it becomes: here the second file by sorted
// name, so its block must land under solace.connector.workflows.1 -- verbatim,
// quoting and key order intact -- and nowhere under workflow 0.
func TestConfigRendersTransformHeadersUnderItsWorkflow(t *testing.T) {
	files := synthWorkflowFiles(2)
	files[1].Data = append(files[1].Data, []byte(`transform-headers:
  expressions:
    solace_scst_targetDestination: "'orders/' + headers.region"
    JMS_IBM_Format: 'MQSTR'
`)...)
	out, errs, _ := Config(Request{Workflows: files}, Resolver{Rand: fixedStatusRand})
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	want := `    workflows:
      0:
        enabled: true
      1:
        enabled: true
        transform-headers:
          expressions:
            solace_scst_targetDestination: "'orders/' + headers.region"
            JMS_IBM_Format: 'MQSTR'
`
	if !strings.Contains(out, want) {
		t.Errorf("application.yml missing the transform under workflow 1, want:\n%s\ngot:\n%s", want, out)
	}

	// A misspelt transform stops the render rather than dropping it.
	files[1].Data = append(synthWorkflowFiles(2)[1].Data, []byte("transform-header:\n  expressions:\n    h: x\n")...)
	if out, errs, _ := Config(Request{Workflows: files}, Resolver{Rand: fixedStatusRand}); out != "" || !issuesContain(errs, "transform-header is not a key") {
		t.Errorf("a misspelt transform must fail the render, got out=%q errs=%v", out, errs)
	}
}

// TestConfigRendersTransformUnderItsWorkflow is the end-to-end pin for the
// connector's current transform section: the second workflow file's
// transform: renders verbatim under solace.connector.workflows.1 and nowhere
// under 0, with a ${...} inside an expression left exactly as written --
// passthrough blocks are never expanded -- and no warning about it. The ways
// a transform goes wrong each fail the render instead of being dropped: the
// transform-headers shape carried over, a transform under a side, and both
// sections in one file.
func TestConfigRendersTransformUnderItsWorkflow(t *testing.T) {
	base := synthWorkflowFiles(2)[1].Data
	withExtra := func(extra string) []File {
		files := synthWorkflowFiles(2)
		files[1].Data = append(append([]byte(nil), base...), extra...)
		return files
	}

	out, errs, warns := Config(Request{Workflows: withExtra(`transform:
  enabled: true
  target-payload:
    content-type: application/json
  expressions:
    - transform: "target['headers']['scst_targetDestination'] = #joinString('/', 'orders', '${DEPLOY_ENV}')"
`)}, Resolver{Env: func(string) (string, bool) { return "", false }, Rand: fixedStatusRand})
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	want := `    workflows:
      0:
        enabled: true
      1:
        enabled: true
        transform:
          enabled: true
          target-payload:
            content-type: application/json
          expressions:
            -
              transform: "target['headers']['scst_targetDestination'] = #joinString('/', 'orders', '${DEPLOY_ENV}')"
`
	if !strings.Contains(out, want) {
		t.Errorf("application.yml missing the transform under workflow 1, want:\n%s\ngot:\n%s", want, out)
	}
	if issuesContain(warns, "DEPLOY_ENV") {
		t.Errorf("a ${...} inside a transform is the connector's, not expanded or warned about, got %v", warns)
	}

	sideTransform := strings.Replace(string(base), "    queue: IN-1\n", "    queue: IN-1\n    transform:\n      expressions:\n        - transform: x\n", 1)
	for _, c := range []struct {
		name  string
		files []File
		want  string
	}{
		{"the transform-headers shape", withExtra("transform:\n  expressions:\n    h: x\n"), "transform.expressions must be a list of - transform: <SpEL expression> items, got a mapping"},
		{"a transform under a side", []File{synthWorkflowFiles(2)[0], {Name: "wf-01.yaml", Data: []byte(sideTransform)}}, "source.solace.transform is in the wrong place"},
		{"both sections", withExtra("transform:\n  expressions:\n    - transform: x\ntransform-headers:\n  expressions:\n    h: x\n"), "cannot use the two together"},
	} {
		if out, errs, _ := Config(Request{Workflows: c.files}, Resolver{Rand: fixedStatusRand}); out != "" || !issuesContain(errs, c.want) {
			t.Errorf("%s must fail the render with %q, got out=%q errs=%v", c.name, c.want, out, errs)
		}
	}
}

// TestTransformHeadersDeprecationIsLintOnly pins where Solace's deprecation of
// transform-headers is reported end to end: validate asks for the migration,
// while generate -- and so deploy -- renders the same file without a word,
// since the connector still reads it.
func TestTransformHeadersDeprecationIsLintOnly(t *testing.T) {
	const deprecated = "transform-headers is deprecated by Solace"
	files := synthWorkflowFiles(2)
	files[1].Data = append(files[1].Data, []byte("transform-headers:\n  expressions:\n    h: \"'x'\"\n")...)

	if _, warns := Validate(Request{Workflows: files}, Resolver{Rand: fixedStatusRand}); !issuesContain(warns, deprecated) {
		t.Errorf("validate must warn that transform-headers is deprecated, got %v", warns)
	}
	out, errs, warns := Config(Request{Workflows: files}, Resolver{Rand: fixedStatusRand})
	if out == "" || len(errs) > 0 {
		t.Fatalf("a transform-headers file must still generate, got errs=%v", errs)
	}
	if issuesContain(warns, deprecated) {
		t.Errorf("generate must stay quiet about the deprecation, got %v", warns)
	}
}

// TestRetiredKeysAreRefusedAtLoad is the end-to-end pin for the upgrade
// contract of the keys the tool no longer reads: the strict decode refuses
// each one at load, so generate renders nothing and validate reports them all
// at once -- each by its key and line, with the remedy naming docs/configuration.md
// -- rather than an old file deploying with the key ignored in silence. Here
// the retired name keys of the Secrets and the libs claim the tool names after
// kubernetes.name.
func TestRetiredKeysAreRefusedAtLoad(t *testing.T) {
	envData := `image:
  name: img
  tag: v1
kubernetes:
  name: solmq
  namespace: ns
  secrets:
    credentials:
      create:
        name: shared-creds
    stores:
      create:
        name: shared-tls
  libs:
    pvc:
      create:
        name: shared-libs
        nfs:
          server: nfs1
          path: /libs
`
	req := Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: synthWorkflowFiles(1)}
	res := Resolver{Rand: fixedStatusRand}
	refused := []string{
		"line 9: the key create is not one this tool reads here",
		"line 11: the key stores is not one this tool reads here",
		"line 17: the key name is not one this tool reads here",
		"docs/configuration.md",
	}

	out, errs, _ := GenerateKubernetes(req, res, KubeOpts{})
	if out != "" {
		t.Errorf("a retired key must stop the render, got:\n%s", out)
	}
	verrs, _ := Validate(req, res)
	for _, want := range refused {
		if !issuesContain(errs, want) {
			t.Errorf("generate must refuse with %q, got %v", want, errs)
		}
		if !issuesContain(verrs, want) {
			t.Errorf("validate must report %q, got %v", want, verrs)
		}
	}
}

// TestParseRefusesAnUnknownKey pins the strict decode on the path every
// generator takes: a top-level key renamed in this release and a key a
// platform section does not read each fail the load, naming the key, so a
// misspelled or moved key is never dropped without a word.
func TestParseRefusesAnUnknownKey(t *testing.T) {
	const tail = " is not one this tool reads here"
	for _, c := range []struct {
		name, env, key string
		gen            func(Request) (string, []Issue)
	}{
		{"a renamed top-level key", "leader-election:\n  mode: standalone\n", "leader-election", func(r Request) (string, []Issue) {
			out, errs, _ := Config(r, Resolver{Rand: fixedStatusRand})
			return out, errs
		}},
		{"a retired docker key", "image:\n  name: img\n  tag: v1\ndocker:\n  command: docker\n  name: c\n", "command", func(r Request) (string, []Issue) {
			plan, errs, _ := GenerateDocker(r, Resolver{Rand: fixedStatusRand})
			return plan.Compose, errs
		}},
		{"a key moved under network", "image:\n  name: img\n  tag: v1\npodman:\n  name: c\n  ports:\n  - 8090\n", "ports", func(r Request) (string, []Issue) {
			plan, errs, _ := GeneratePodman(r, Resolver{Rand: fixedStatusRand})
			return plan.Unit.Content, errs
		}},
		{"a retired podman key", "image:\n  name: img\n  tag: v1\npodman:\n  name: c\n  base-dir: /srv/podman\n", "base-dir", func(r Request) (string, []Issue) {
			plan, errs, _ := GeneratePodman(r, Resolver{Rand: fixedStatusRand})
			return plan.Unit.Content, errs
		}},
		{"a key moved out of deployment", "image:\n  name: img\n  tag: v1\nkubernetes:\n  deployment:\n    name: c\n    namespace: ns\n", "deployment", func(r Request) (string, []Issue) {
			out, errs, _ := GenerateKubernetes(r, Resolver{Rand: fixedStatusRand}, KubeOpts{})
			return out, errs
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, errs := c.gen(Request{Env: &File{Name: "env.yaml", Data: []byte(c.env)}, Workflows: synthWorkflowFiles(1)})
			if out != "" {
				t.Errorf("an unknown key must stop the render, got:\n%s", out)
			}
			if !issuesContain(errs, "the key "+c.key+tail) {
				t.Errorf("want the key %s refused by name, got %v", c.key, errs)
			}
		})
	}
}

// TestGenerateJavaOptionsReachEveryPlatform is the end-to-end pin for the
// top-level javaOptions: block. Written once, as a >- folded block, it reaches
// the kubernetes manifest, the compose file and the quadlet unit as the same
// single line; and an unsafe value -- a quote, or a ${VAR}, which the tool
// passes on as written and each platform would read as its own -- stops every
// platform's generation before anything renders.
func TestGenerateJavaOptionsReachEveryPlatform(t *testing.T) {
	const (
		base   = "image:\n  name: img\n  tag: v1\n"
		block  = "javaOptions:\n  tool: >-\n    -Xms512m\n    -Xmx768m\n  jdk: -Dregion=apac\n"
		kube   = "kubernetes:\n  cli: kubectl\n  name: solmq\n  namespace: ns\n  secrets:\n    credentials:\n      existing: their-creds\n"
		docker = "docker:\n  cli: docker\n  name: solmq\n"
		podman = "podman:\n  name: solmq\n"
	)
	res := Resolver{Rand: fixedStatusRand, Env: func(string) (string, bool) { return "apac", true }}
	req := func(env string) Request {
		return Request{Env: &File{Name: "env.yaml", Data: []byte(env)}, Workflows: synthWorkflowFiles(1)}
	}
	// valueOf returns the rest of the line that follows marker, so a check does
	// not depend on whether the MQ TLS flag leads JAVA_TOOL_OPTIONS.
	valueOf := func(out, marker string) string {
		i := strings.Index(out, marker)
		if i < 0 {
			return ""
		}
		rest := out[i+len(marker):]
		if j := strings.Index(rest, "\n"); j >= 0 {
			rest = rest[:j]
		}
		return rest
	}

	k8s, errs, _ := GenerateKubernetes(req(base+block+kube), res, KubeOpts{})
	if len(errs) > 0 {
		t.Fatalf("kubernetes: unexpected errors: %v", errs)
	}
	if v := valueOf(k8s, "- name: \"JAVA_TOOL_OPTIONS\"\n          value: "); !strings.HasSuffix(v, `-Xms512m -Xmx768m"`) {
		t.Errorf("kubernetes JAVA_TOOL_OPTIONS = %s, want it to end with the folded options:\n%s", v, k8s)
	}
	if v := valueOf(k8s, "- name: \"JDK_JAVA_OPTIONS\"\n          value: "); v != `"-Dregion=apac"` {
		t.Errorf("kubernetes JDK_JAVA_OPTIONS = %s, want \"-Dregion=apac\"", v)
	}

	compose, errs, _ := GenerateDocker(req(base+block+docker), res)
	if len(errs) > 0 {
		t.Fatalf("docker: unexpected errors: %v", errs)
	}
	if v := valueOf(compose.Compose, "\"JAVA_TOOL_OPTIONS\": "); !strings.HasSuffix(v, `-Xms512m -Xmx768m"`) {
		t.Errorf("compose JAVA_TOOL_OPTIONS = %s, want it to end with the folded options:\n%s", v, compose.Compose)
	}
	if v := valueOf(compose.Compose, "\"JDK_JAVA_OPTIONS\": "); v != `"-Dregion=apac"` {
		t.Errorf("compose JDK_JAVA_OPTIONS = %s, want \"-Dregion=apac\"", v)
	}

	quadlet, errs, _ := GeneratePodman(req(base+block+podman), res)
	if len(errs) > 0 {
		t.Fatalf("podman: unexpected errors: %v", errs)
	}
	if v := valueOf(quadlet.Unit.Content, "JAVA_TOOL_OPTIONS="); !strings.HasSuffix(v, `-Xms512m -Xmx768m"`) {
		t.Errorf("quadlet JAVA_TOOL_OPTIONS = %s, want the quoted, folded options:\n%s", v, quadlet.Unit.Content)
	}
	if v := valueOf(quadlet.Unit.Content, `Environment="JDK_JAVA_OPTIONS=`); v != `-Dregion=apac"` {
		t.Errorf("quadlet JDK_JAVA_OPTIONS = %s, want -Dregion=apac\"", v)
	}

	// The gate runs before any renderer, on every platform. why is what the
	// error opens with after the key; more is a phrase it carries further on.
	for bad, want := range map[string]struct{ why, more string }{
		"javaOptions:\n  tool: '-Dx=\"y\"'\n":      {why: "contains '\"'"},
		"javaOptions:\n  tool: -Xmx${HEAP:768m}\n": {why: "contains '$'", more: "passes a ${VAR} on as written"},
	} {
		why := want.why
		gated := func(platform string, errs []Issue) {
			t.Helper()
			if !issuesContain(errs, "javaOptions.tool (JAVA_TOOL_OPTIONS) "+why) {
				t.Errorf("%s: an unsafe javaOptions.tool must be an error naming %q, got %v", platform, why, errs)
			}
			if want.more != "" && !issuesContain(errs, want.more) {
				t.Errorf("%s: the javaOptions.tool error must say %q, got %v", platform, want.more, errs)
			}
		}
		if out, errs, _ := GenerateKubernetes(req(base+bad+kube), res, KubeOpts{}); out != "" || len(errs) == 0 {
			t.Errorf("kubernetes rendered despite an unsafe javaOptions.tool (%s)", why)
		} else {
			gated("kubernetes", errs)
		}
		_, errs, _ = GenerateDocker(req(base+bad+docker), res)
		gated("docker", errs)
		_, errs, _ = GeneratePodman(req(base+bad+podman), res)
		gated("podman", errs)
	}
}

// TestGeneratePodmanRejectsModeKey pins the removed podman.mode key. Both former
// values error: generate emits the quadlet unit either way, so a section asking
// for the old run script is told rather than silently given something else. It
// is an unknown key now, refused at load like any other.
func TestGeneratePodmanRejectsModeKey(t *testing.T) {
	for _, mode := range []string{"run", "quadlet"} {
		t.Run(mode, func(t *testing.T) {
			envData := `image:
  name: solace/connector
  tag: "9.9"
podman:
  mode: ` + mode + `
  name: solmq-connector
`
			req := Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: synthWorkflowFiles(1)}
			res := Resolver{Env: func(string) (string, bool) { return "v", true }}
			_, errs, _ := GeneratePodman(req, res)
			if !issuesContain(errs, "the key mode is not one this tool reads here") {
				t.Errorf("mode %q should be rejected, got %v", mode, errs)
			}
		})
	}
}

// TestGeneratePodmanNoModeKeyIsClean is the other half: an omitted mode: must not
// trip the rejection. It guards the removed default in applyPodmanDefaults -- were
// that still setting the field, every section would fail the check above for a
// value the operator never wrote.
func TestGeneratePodmanNoModeKeyIsClean(t *testing.T) {
	envData := `image:
  name: solace/connector
  tag: "9.9"
podman:
  name: solmq-connector
`
	req := Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: synthWorkflowFiles(1)}
	res := Resolver{Env: func(string) (string, bool) { return "v", true }}
	_, errs, _ := GeneratePodman(req, res)
	if len(errs) > 0 {
		t.Errorf("an omitted mode: must be clean, got %v", errs)
	}
}

// ---- status password resolution + per-platform status script wiring -------

// TestResolveStatusPasswordFixedRand pins the generated branch: a fixed Rand
// hook yields the exact expected hex literal (16 bytes -> 32 lowercase hex
// chars), never a randomized value that would make the test flaky.
func TestResolveStatusPasswordFixedRand(t *testing.T) {
	res := Resolver{Rand: func(b []byte) error {
		for i := range b {
			b[i] = byte(i)
		}
		return nil
	}}
	got, err := resolveStatusPassword(res, "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := "000102030405060708090a0b0c0d0e0f"
	if got != want {
		t.Errorf("resolveStatusPassword = %q, want %q", got, want)
	}
}

// TestResolveStatusPasswordEnvOverride pins the override branch: a set,
// non-empty spec.StatusUserPasswordEnvVar is used verbatim and Rand is never
// consulted (validate.Run has already charset-checked the value).
func TestResolveStatusPasswordEnvOverride(t *testing.T) {
	randCalled := false
	res := Resolver{
		Env: func(k string) (string, bool) {
			if k == spec.StatusUserPasswordEnvVar {
				return "operator-chosen-pw", true
			}
			return "", false
		},
		Rand: func(b []byte) error { randCalled = true; return nil },
	}
	got, err := resolveStatusPassword(res, "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "operator-chosen-pw" {
		t.Errorf("resolveStatusPassword = %q, want the env override verbatim", got)
	}
	if randCalled {
		t.Error("env override is set: Rand must not be consulted")
	}
}

// TestResolveStatusPasswordEmptyEnvFallsBackToRand covers the "set but empty"
// case: an empty override is treated the same as unset, so generation falls
// back to Rand rather than returning "".
func TestResolveStatusPasswordEmptyEnvFallsBackToRand(t *testing.T) {
	res := Resolver{
		Env:  func(string) (string, bool) { return "", true },
		Rand: fixedStatusRand,
	}
	got, err := resolveStatusPassword(res, "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != strings.Repeat("ab", 16) {
		t.Errorf("resolveStatusPassword = %q, want the generated fallback", got)
	}
}

// TestResolveStatusPasswordRandError pins the hard-failure branch: Rand
// failing must surface as an actionable error naming the underlying cause,
// never a predictable fallback password.
func TestResolveStatusPasswordRandError(t *testing.T) {
	_, err := resolveStatusPassword(Resolver{Rand: func([]byte) error { return errors.New("entropy unavailable") }}, "", nil)
	if err == nil || !strings.Contains(err.Error(), "entropy unavailable") {
		t.Fatalf("err = %v, want an actionable error naming the underlying cause", err)
	}
}

// ---- the derived status password ----

// kvRefs are literal credential references, as the model would hand them over.
func kvRefs(kv ...string) []consolidate.SecretRef {
	var refs []consolidate.SecretRef
	for i := 0; i+1 < len(kv); i += 2 {
		refs = append(refs, consolidate.SecretRef{Stable: kv[i], Literal: kv[i+1]})
	}
	return refs
}

func derivedPW(t *testing.T, res Resolver, name string, refs []consolidate.SecretRef) string {
	t.Helper()
	got, err := resolveStatusPassword(res, name, refs)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// With credentials the password is derived: the same inputs give the same 32
// lowercase hex characters, a changed value or a different deployment name gives a
// different one, and the order the credentials are listed in does not matter.
// Rand is never consulted.
func TestResolveStatusPasswordIsDerivedFromTheCredentialsAndName(t *testing.T) {
	res := Resolver{Rand: func([]byte) error { t.Error("a deployment with credentials must not draw random bytes"); return nil }}
	base := derivedPW(t, res, "solmq", kvRefs("A", "1", "B", "2"))
	if len(base) != 32 || strings.Trim(base, "0123456789abcdef") != "" {
		t.Fatalf("password = %q, want 32 lowercase hex characters", base)
	}
	if again := derivedPW(t, res, "solmq", kvRefs("A", "1", "B", "2")); again != base {
		t.Errorf("same inputs gave %q then %q", base, again)
	}
	if swapped := derivedPW(t, res, "solmq", kvRefs("B", "2", "A", "1")); swapped != base {
		t.Errorf("credential order changed the password: %q vs %q", swapped, base)
	}
	for _, c := range []struct{ name, got string }{
		{"a changed value", derivedPW(t, res, "solmq", kvRefs("A", "1", "B", "3"))},
		{"a different name", derivedPW(t, res, "other", kvRefs("A", "1", "B", "2"))},
		{"a different key", derivedPW(t, res, "solmq", kvRefs("A", "1", "C", "2"))},
		{"a field boundary moved", derivedPW(t, res, "solmq", kvRefs("A", "12", "B", ""))},
		{"a credential added", derivedPW(t, res, "solmq", kvRefs("A", "1", "B", "2", "C", "3"))},
		{"the config render's empty name", derivedPW(t, res, "", kvRefs("A", "1", "B", "2"))},
	} {
		if c.got == base {
			t.Errorf("%s gave the same password %q", c.name, c.got)
		}
	}
}

// An -env credential is resolved and its value keys the password, so rotating the
// variable rotates it; one that cannot be resolved here (generate and validate
// tolerate an unset variable) falls back to the random path rather than keying on
// part of the material.
func TestResolveStatusPasswordUsesEnvCredentialsAndFallsBackWhenUnresolvable(t *testing.T) {
	refs := []consolidate.SecretRef{{Stable: "SOL_PASSWORD", EnvVar: "SOL_PASSWORD"}}
	withValue := func(v string) Resolver {
		return Resolver{Env: func(k string) (string, bool) { return v, k == "SOL_PASSWORD" }, Rand: fixedStatusRand}
	}
	a, b := derivedPW(t, withValue("one"), "solmq", refs), derivedPW(t, withValue("two"), "solmq", refs)
	if a == b || a == strings.Repeat("ab", 16) {
		t.Errorf("an -env value must key the derivation: %q, %q", a, b)
	}
	unset := Resolver{Env: func(string) (string, bool) { return "", false }, Rand: fixedStatusRand}
	if got := derivedPW(t, unset, "solmq", refs); got != strings.Repeat("ab", 16) {
		t.Errorf("an unresolvable -env credential: %q, want the random fallback", got)
	}
	noEnv := Resolver{Rand: fixedStatusRand} // no environment access at all
	if got := derivedPW(t, noEnv, "solmq", refs); got != strings.Repeat("ab", 16) {
		t.Errorf("no environment access: %q, want the random fallback", got)
	}
}

// No credentials at all is the one case with nothing to key on: random, and a Rand
// failure still errors. The override beats the derivation.
func TestResolveStatusPasswordNoMaterialIsRandomAndOverrideWins(t *testing.T) {
	if got := derivedPW(t, Resolver{Rand: fixedStatusRand}, "solmq", nil); got != strings.Repeat("ab", 16) {
		t.Errorf("no credentials: %q, want the random fallback", got)
	}
	failing := Resolver{Rand: func([]byte) error { return errors.New("entropy unavailable") }}
	if _, err := resolveStatusPassword(failing, "solmq", nil); err == nil || !strings.Contains(err.Error(), "entropy unavailable") {
		t.Errorf("err = %v, want the Rand failure", err)
	}
	override := Resolver{Env: func(k string) (string, bool) { return "operator-pw", k == spec.StatusUserPasswordEnvVar }}
	if got := derivedPW(t, override, "solmq", kvRefs("A", "1")); got != "operator-pw" {
		t.Errorf("override: %q, want it verbatim over the derivation", got)
	}
}

// Through the real docker render: the same spec renders the same compose file and
// application.yml, with no random draw, and a changed credential changes the
// application.yml (the status password in it).
func TestStatusPasswordIsStableAcrossRenders(t *testing.T) {
	env := &File{Name: "env.yaml", Data: []byte("image:\n  name: img\n  tag: v1\ndocker:\n  cli: docker\n  name: solmq\n  network:\n    ports:\n    - 8090\n")}
	render := func(wfs []File) string {
		plan, errs, _ := GenerateDocker(Request{Env: env, Workflows: wfs}, Resolver{Rand: func([]byte) error { t.Error("Rand drawn"); return errors.New("no") }})
		if len(errs) > 0 {
			t.Fatalf("errs = %v", errs)
		}
		return plan.Compose + "\n" + plan.Files[0].Text
	}
	files := synthWorkflowFiles(1)
	if a, b := render(files), render(files); a != b {
		t.Error("the same spec rendered two different compose files or application.yml")
	}
	changed := synthWorkflowFiles(1)
	changed[0].Data = []byte(strings.Replace(string(changed[0].Data), "client-password: p", "client-password: q", 1))
	if render(files) == render(changed) {
		t.Error("a changed credential must change the derived password")
	}
}

// TestStatusPasswordStaysRandomOffDockerAndPodman: generate config and kubernetes
// never derive the password, since on kubernetes it sits in the config Secret that may be
// readable where the credentials are not; both draw Resolver.Rand even when there
// are credentials to derive from.
func TestStatusPasswordStaysRandomOffDockerAndPodman(t *testing.T) {
	drawn := 0
	res := Resolver{Rand: func([]byte) error { drawn++; return nil }}
	if _, errs, _ := Config(Request{Workflows: synthWorkflowFiles(1)}, res); len(errs) > 0 {
		t.Fatalf("config errs = %v", errs)
	}
	if drawn != 1 {
		t.Errorf("generate config drew Rand %d times, want 1", drawn)
	}
	drawn = 0
	kube := &File{Name: "env.yaml", Data: []byte("image:\n  name: img\n  tag: v1\nkubernetes:\n  cli: kubectl\n" +
		"  name: solmq\n  namespace: ns\n  secrets:\n    credentials:\n      existing: their-creds\n")}
	if _, errs, _ := GenerateKubernetes(Request{Env: kube, Workflows: synthWorkflowFiles(1)}, res, KubeOpts{}); len(errs) > 0 {
		t.Fatalf("kubernetes errs = %v", errs)
	}
	if drawn != 1 {
		t.Errorf("kubernetes drew Rand %d times, want 1", drawn)
	}
}

// TestConfigStatusPasswordRandErrorNoOutput covers the same failure through
// the real Config path: a Rand error is a hard error and produces no output.
func TestConfigStatusPasswordRandErrorNoOutput(t *testing.T) {
	// The credentials are -env references to an unset variable, so there is nothing
	// to derive from and the random path -- which fails -- is the one taken.
	files := synthWorkflowFiles(1)
	for i := range files {
		files[i].Data = []byte(strings.ReplaceAll(string(files[i].Data), "password: p\n", "password-env: UNSET_PW\n"))
	}
	res := Resolver{Env: func(string) (string, bool) { return "", false }, Rand: func([]byte) error { return errors.New("entropy unavailable") }}
	out, errs, _ := Config(Request{Workflows: files}, res)
	if out != "" {
		t.Errorf("expected no output on a Rand failure, got:\n%s", out)
	}
	if !issuesContain(errs, "entropy unavailable") {
		t.Fatalf("errs = %v, want one naming the Rand failure", errs)
	}
}

// TestGenerateKubernetesRefusesAnInjectedQuantity is CR-0001 end to end: a
// memory value carrying newlines is a legal YAML double-quoted scalar, and
// before the quantity check it reached the Deployment as keys of its own.
func TestGenerateKubernetesRefusesAnInjectedQuantity(t *testing.T) {
	envData := "image:\n  name: img\n  tag: v1\nkubernetes:\n  cli: kubectl\n  name: solmq\n  namespace: ns\n" +
		"  resources:\n    memory: \"1Gi\\n          injected: true\"\n" +
		"  secrets:\n    credentials:\n      existing: their-creds\n"
	req := Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: synthWorkflowFiles(1)}
	out, errs, _ := GenerateKubernetes(req, Resolver{Rand: fixedStatusRand}, KubeOpts{})
	if !hasIssue(errs, "kubernetes.resources.memory: must be a number with an optional fraction") {
		t.Fatalf("an injected memory value must be refused, got %v", errs)
	}
	if strings.Contains(out, "injected: true") {
		t.Errorf("the injected key reached the manifest:\n%s", out)
	}
}

// TestGenerateKubernetesCarriesStatusScript pins the k8s wiring: the
// config Secret gets a "status" key carrying the rendered script, addressed to
// the reserved account and the port GenerateKubernetes itself resolved (the
// same fallback chain deploy.ManagementPort implements).
func TestGenerateKubernetesCarriesStatusScript(t *testing.T) {
	envData := "image:\n  name: img\n  tag: v1\nkubernetes:\n  cli: kubectl\n  name: solmq\n  namespace: ns\n  secrets:\n    credentials:\n      existing: their-creds\n"
	req := Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: synthWorkflowFiles(1)}
	out, errs, _ := GenerateKubernetes(req, Resolver{Rand: fixedStatusRand}, KubeOpts{})
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	script := secretKey(t, out, "status")
	if !strings.Contains(script, "USER_NAME="+spec.StatusUserName) {
		t.Errorf("rendered status script missing USER_NAME=%s:\n%s", spec.StatusUserName, script)
	}
	if !strings.Contains(script, "PORT=8090") { // no management.port set: falls back to 8090
		t.Errorf("rendered status script missing the fallback management port:\n%s", script)
	}
}

// TestGenerateDockerCarriesStatusScript pins the compose wiring: a second
// top-level secret (<name>-status) is read from _GEN_STATUS_SCRIPT, the plan
// carries the rendered script under that variable and never the compose file,
// and the service mounts it at statusscript.ContainerPath.
func TestGenerateDockerCarriesStatusScript(t *testing.T) {
	envData := "image:\n  name: img\n  tag: v1\ndocker:\n  cli: docker\n  name: solmq-connector\n"
	req := Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: synthWorkflowFiles(1)}
	plan, errs, _ := GenerateDocker(req, Resolver{Rand: fixedStatusRand})
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if !strings.Contains(plan.Compose, "\"solmq-connector-status\":\n    environment: \"_GEN_STATUS_SCRIPT\"\n") {
		t.Errorf("compose missing the second (status) secret entry:\n%s", plan.Compose)
	}
	if strings.Contains(plan.Compose, "USER_NAME=") {
		t.Errorf("compose holds the rendered status script body:\n%s", plan.Compose)
	}
	var script string
	for _, f := range plan.Files {
		if f.Var == "_GEN_STATUS_SCRIPT" {
			script = f.Text
		}
	}
	if !strings.Contains(script, "USER_NAME="+spec.StatusUserName) {
		t.Errorf("the plan lacks the rendered status script body under _GEN_STATUS_SCRIPT: %q", script)
	}
	if !strings.Contains(plan.Compose, "target: \""+statusscript.ContainerPath+"\"\n") {
		t.Errorf("compose missing the status mount target %q:\n%s", statusscript.ContainerPath, plan.Compose)
	}
}

// TestGenerateDockerKeepsFileTextOutOfTheCompose pins the other half of the
// secret wiring: the plan carries the text of every file for deploy's
// environment, under the variables the compose file reads, and the compose
// document carries none of it -- the status account's password above all, taken
// here from application.yml as the plan hands it over.
func TestGenerateDockerKeepsFileTextOutOfTheCompose(t *testing.T) {
	envData := "image:\n  name: img\n  tag: v1\ndocker:\n  cli: docker\n  name: solmq-connector\nlogging:\n  syslog:\n    host: syslog.corp\n    port: 514\n"
	req := Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: synthWorkflowFiles(1)}
	plan, errs, _ := GenerateDocker(req, Resolver{Rand: fixedStatusRand})
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	var vars []string
	for _, f := range plan.Files {
		vars = append(vars, f.Var)
		if f.Text == "" || !strings.Contains(plan.Compose, "environment: \""+f.Var+"\"\n") {
			t.Errorf("file %s: empty text, or the compose does not read it from its variable", f.Var)
		}
	}
	if want := []string{"_GEN_APPLICATION_YML", "_GEN_STATUS_SCRIPT", "_GEN_LOGBACK"}; !slices.Equal(vars, want) {
		t.Errorf("file variables = %v, want %v", vars, want)
	}
	m := regexp.MustCompile(`name: ` + spec.StatusUserName + `\n\s+password: (\S+)\n`).FindStringSubmatch(plan.Files[0].Text)
	if m == nil {
		t.Fatalf("application.yml holds no password for %s", spec.StatusUserName)
	}
	for _, f := range plan.Files {
		first, _, _ := strings.Cut(f.Text, "\n")
		if first != "" && strings.Contains(plan.Compose, first) {
			t.Errorf("the compose holds the first line of %s: %q", f.Var, first)
		}
	}
	if strings.Contains(plan.Compose, m[1]) || strings.Contains(plan.Compose, "client-password") {
		t.Errorf("the compose holds application.yml or its status password:\n%s", plan.Compose)
	}
}

// TestDockerFileSizeAgreesAcrossValidateAndGenerate: one generated file that
// does not fit one environment variable (131072 bytes) is refused by validate
// and by generate -- which deploy runs -- with the file named, and a file one
// byte smaller is accepted by both, at the very limit, so the status password's
// real length (validate builds with it too) cannot make them differ.
func TestDockerFileSizeAgreesAcrossValidateAndGenerate(t *testing.T) {
	const limit = EnvVarMax
	envData := "image:\n  name: img\n  tag: v1\ndocker:\n  cli: docker\n  name: solmq-connector\n"
	build := func(n, coarse, fine int) Request {
		files := synthWorkflowFiles(n)
		for i := range files {
			pad := coarse
			if i == 0 {
				pad += fine
			}
			files[i].Data = []byte(strings.Replace(string(files[i].Data), "queue: IN-", "queue: "+strings.Repeat("X", pad)+"IN-", 1))
		}
		return Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: files}
	}
	res := Resolver{Rand: fixedStatusRand}
	size := func(req Request) int {
		plan, errs, _ := GenerateDocker(req, res)
		if len(errs) > 0 {
			t.Fatalf("a spec for the size: %v", errs)
		}
		return envEntrySize(plan.Files[0].Var, plan.Files[0].Text)
	}
	fits := func(req Request) bool {
		_, errs, _ := GenerateDocker(req, res)
		return len(errs) == 0
	}
	// last is the largest x in [0, hi) for which ok holds, ok being true up to
	// some point and false from there on.
	last := func(hi int, ok func(x int) bool) int {
		lo := 0
		for lo+1 < hi {
			if mid := (lo + hi) / 2; ok(mid) {
				lo = mid
			} else {
				hi = mid
			}
		}
		return lo
	}
	n := last(1024, func(x int) bool { return fits(build(x, 0, 0)) })
	coarse := last(1024, func(x int) bool { return fits(build(n, x, 0)) })
	fine := last(4096, func(x int) bool { return fits(build(n, coarse, x)) })
	atLimit, over := build(n, coarse, fine), build(n, coarse, fine+1)
	if got := size(atLimit); got > limit || fits(over) {
		t.Fatalf("search failed: at the limit %d (limit %d), over it fits %v", got, limit, fits(over))
	}
	for _, c := range []struct {
		name string
		req  Request
		ok   bool
	}{
		{"at the limit", atLimit, true},
		{"over the limit", over, false},
	} {
		verrs, _ := Validate(c.req, res)
		_, gerrs, _ := GenerateDocker(c.req, res)
		for what, errs := range map[string][]Issue{"validate": verrs, "generate": gerrs} {
			if c.ok && len(errs) > 0 {
				t.Errorf("%s, %s: unexpected errors %v", c.name, what, errs)
			}
			if !c.ok && (len(errs) != 1 || !strings.Contains(errs[0].Msg, "the application.yml would be") || !strings.Contains(errs[0].Msg, "_GEN_APPLICATION_YML")) {
				t.Errorf("%s, %s: want the one error naming the application.yml, got %v", c.name, what, errs)
			}
		}
	}
}

// TestKubeConfigSecretSizeAgreesAcrossValidateAndGenerate: files that together
// pass what kubectl apply carries in base64 are refused by validate and by
// generate (which deploy runs) with the same Secret named, and a spec of one
// workflow passes both. A failing random source does not stop validate: it
// sizes with a placeholder password then.
func TestKubeConfigSecretSizeAgreesAcrossValidateAndGenerate(t *testing.T) {
	envData := "image:\n  name: img\n  tag: v1\nkubernetes:\n  cli: kubectl\n  name: solmq\n  namespace: ns\n  secrets:\n    credentials:\n      existing: their-creds\n"
	req := func(n int) Request {
		return Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: synthWorkflowFiles(n)}
	}
	res := Resolver{Rand: fixedStatusRand}
	if errs, _ := Validate(req(1), res); len(errs) != 0 {
		t.Errorf("one workflow: validate errors %v", errs)
	}
	verrs, _ := Validate(req(5000), res)
	_, gerrs, _ := GenerateKubernetes(req(5000), res, KubeOpts{})
	for what, errs := range map[string][]Issue{"validate": verrs, "generate": gerrs} {
		if len(errs) != 1 || !strings.Contains(errs[0].Msg, "the Secret solmq-config would hold") || !strings.Contains(errs[0].Msg, "once base64-encoded") {
			t.Errorf("%s: want the one config Secret size error, got %v", what, errs)
		}
	}
	// A credential that cannot be resolved leaves nothing to derive the password
	// from, so it is drawn at random, and the draw fails.
	unresolved := req(1)
	unresolved.Workflows[0].Data = []byte(strings.Replace(string(unresolved.Workflows[0].Data), "client-password: p", "client-password-env: UNSET_PW", 1))
	failing := Resolver{Env: func(string) (string, bool) { return "", false }, Rand: func([]byte) error { return errors.New("entropy unavailable") }}
	if errs, _ := Validate(unresolved, failing); len(errs) != 0 {
		t.Errorf("a failing random source must not fail validate, got %v", errs)
	}
}

// TestGeneratePodmanCarriesStatusScript pins the podman wiring for the
// rendered documents: application.yml and the status script ride on the plan
// as <name>-application.yml and <name>-status-script with their content, and
// the unit mounts each from podman's secret store at its fixed path rather
// than from a host file.
func TestGeneratePodmanCarriesStatusScript(t *testing.T) {
	envData := "image:\n  name: img\n  tag: v1\npodman:\n  name: solmq-connector\n"
	req := Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: synthWorkflowFiles(1)}
	res := Resolver{Env: func(string) (string, bool) { return "v", true }, Rand: fixedStatusRand}

	plan, errs, _ := GeneratePodman(req, res)
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	byName := map[string]PodmanFile{}
	for _, f := range plan.Files {
		byName[f.StoreName] = f
	}
	if st := byName["solmq-connector-status-script"]; !strings.Contains(st.Data, "USER_NAME="+spec.StatusUserName) || st.Source != "" {
		t.Errorf("status script file = %+v, want the rendered script", st)
	}
	if app := byName["solmq-connector-application.yml"]; !strings.Contains(app.Data, "solace:") || app.Source != "" {
		t.Errorf("application.yml file = %+v, want the rendered document", app)
	}
	for _, want := range []string{
		"Secret=solmq-connector-application.yml,type=mount,target=/app/external/spring/config/application.yml\n",
		"Secret=solmq-connector-status-script,type=mount,target=" + statusscript.ContainerPath + "\n",
	} {
		if !strings.Contains(plan.Unit.Content, want) {
			t.Errorf("unit missing %q:\n%s", want, plan.Unit.Content)
		}
	}
	if strings.Contains(plan.Unit.Content, "Volume=") {
		t.Errorf("no host file may be mounted without libs:\n%s", plan.Unit.Content)
	}
}

// TestGeneratePodmanCarriesLogbackOnlyWithSyslog pins the podman half of the
// syslog block: with logging.syslog set the plan carries the rendered
// logback-spring.xml as <name>-logback-spring.xml and the unit mounts it from
// the secret store where the image reads it; without it there is neither.
func TestGeneratePodmanCarriesLogbackOnlyWithSyslog(t *testing.T) {
	const env = "image:\n  name: img\n  tag: v1\npodman:\n  name: c\n"
	res := Resolver{Env: func(string) (string, bool) { return "v", true }, Rand: fixedStatusRand}
	for _, c := range []struct {
		name   string
		syslog bool
	}{{"no syslog", false}, {"syslog", true}} {
		t.Run(c.name, func(t *testing.T) {
			envData := env
			if c.syslog {
				envData += "logging:\n  syslog:\n    host: syslog.corp\n    port: 514\n"
			}
			req := Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: synthWorkflowFiles(1)}
			plan, errs, _ := GeneratePodman(req, res)
			if len(errs) > 0 {
				t.Fatalf("unexpected errors: %v", errs)
			}
			var lb *PodmanFile
			for i := range plan.Files {
				if plan.Files[i].StoreName == "c-logback-spring.xml" {
					lb = &plan.Files[i]
				}
			}
			line := "Secret=c-logback-spring.xml,type=mount,target=" + logback.ContainerPath + "\n"
			if !c.syslog {
				if lb != nil || strings.Contains(plan.Unit.Content, "logback") {
					t.Errorf("no syslog must mean no logback file or mount: %+v\n%s", lb, plan.Unit.Content)
				}
				return
			}
			if lb == nil || !strings.Contains(lb.Data, "<configuration") || lb.Source != "" {
				t.Errorf("logback file = %+v, want the rendered logback-spring.xml", lb)
			}
			if !strings.Contains(plan.Unit.Content, line) {
				t.Errorf("unit missing %q:\n%s", line, plan.Unit.Content)
			}
		})
	}
}

// TestGeneratePodmanNeverReadsTheStores pins that the TLS stores ride on the
// plan by name only: generate (and remove, which renders the same plan) must
// work on a host where the store files are not present, so only deploy reads
// them. The unit mounts each from the secret store at the path application.yml
// reads it from.
func TestGeneratePodmanNeverReadsTheStores(t *testing.T) {
	envData := `image:
  name: img
  tag: v1
tls:
  stores:
    ts:
      existing:
        pkcs12: ./certs/trust.p12
      password: ts
    ks:
      existing:
        pkcs12: ./certs/key.p12
      password: ks
podman:
  name: c
`
	req := Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: synthTLSWorkflowFiles(1, "ts", "ks")}
	res := Resolver{Env: func(string) (string, bool) { return "v", true }, Rand: fixedStatusRand, ReadFile: func(p string) ([]byte, error) {
		t.Errorf("generate read %s; only deploy may read a store", p)
		return nil, fs.ErrNotExist
	}}
	plan, errs, _ := GeneratePodman(req, res)
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	want := []PodmanFile{
		{StoreName: "c-tls-ts", Source: "./certs/trust.p12", Field: "tls.stores.ts.existing.pkcs12"},
		{StoreName: "c-tls-ks", Source: "./certs/key.p12", Field: "tls.stores.ks.existing.pkcs12"},
	}
	// Only where each store comes from: Use and Password ride along for deploy's
	// check of the PKCS12 and are pinned by TestResolvePodmanFilesOpensExistingStores.
	var got []PodmanFile
	for _, f := range plan.Files {
		got = append(got, PodmanFile{StoreName: f.StoreName, Source: f.Source, Field: f.Field})
	}
	if len(got) < 3 || !slices.Equal(got[1:3], want) {
		t.Errorf("store files = %+v, want %+v after application.yml", plan.Files, want)
	}
	if u := plan.Files[1].Use; u.Name != "ts" || u.File != "./certs/trust.p12" {
		t.Errorf("the existing store carries its use for deploy's check, got %+v", u)
	}
	for _, line := range []string{
		"Secret=c-tls-ts,type=mount,target=" + spec.DefaultStoresMountPath + "/ts\n",
		"Secret=c-tls-ks,type=mount,target=" + spec.DefaultStoresMountPath + "/ks\n",
	} {
		if !strings.Contains(plan.Unit.Content, line) {
			t.Errorf("unit missing %q:\n%s", line, plan.Unit.Content)
		}
	}
	if strings.Contains(plan.Unit.Content, "Volume=") {
		t.Errorf("a store must not be bind-mounted:\n%s", plan.Unit.Content)
	}
}

// TestStoresSharingAFileNameMountApart pins in-container names per store end
// to end: two stores whose files share a name, and one file defined under two
// names, generate on docker, podman and kubernetes with each store at its own
// path or key -- where naming them after their files collided on all three.
func TestStoresSharingAFileNameMountApart(t *testing.T) {
	for _, c := range []struct{ name, trust, key string }{
		{"shared file name", "./trust/store.p12", "./key/store.p12"},
		{"one file as both", "./certs/combined.p12", "./certs/combined.p12"},
	} {
		t.Run(c.name, func(t *testing.T) {
			stores := "tls:\n  stores:\n    ts:\n      password: ts\n      existing:\n        pkcs12: " + c.trust + "\n" +
				"    ks:\n      password: ks\n      existing:\n        pkcs12: " + c.key + "\n"
			req := func(section string) Request {
				return Request{Env: &File{Name: "env.yaml", Data: []byte("image:\n  name: img\n  tag: v1\n" + stores + section)}, Workflows: synthTLSWorkflowFiles(1, "ts", "ks")}
			}
			res := Resolver{Rand: fixedStatusRand, Env: func(string) (string, bool) { return "v", true }, Abs: envAbs, ReadFile: func(p string) ([]byte, error) { return pfxShellOf(t, []byte("STORE "+p)), nil }}

			dp, errs, _ := GenerateDocker(req("docker:\n  cli: docker\n  name: c\n"), res)
			if len(errs) > 0 {
				t.Fatalf("docker: unexpected errors: %v", errs)
			}
			for _, want := range []string{":" + tls.MountPath("ts") + ":ro\"\n", ":" + tls.MountPath("ks") + ":ro\"\n"} {
				if !strings.Contains(dp.Compose, want) {
					t.Errorf("docker compose missing %q:\n%s", want, dp.Compose)
				}
			}

			pp, errs, _ := GeneratePodman(req("podman:\n  name: c\n"), res)
			if len(errs) > 0 {
				t.Fatalf("podman: unexpected errors: %v", errs)
			}
			for _, want := range []string{
				"Secret=c-tls-ts,type=mount,target=" + tls.MountPath("ts") + "\n",
				"Secret=c-tls-ks,type=mount,target=" + tls.MountPath("ks") + "\n",
			} {
				if !strings.Contains(pp.Unit.Content, want) {
					t.Errorf("podman unit missing %q:\n%s", want, pp.Unit.Content)
				}
			}

			k8s, errs, _ := GenerateKubernetes(req("kubernetes:\n  cli: kubectl\n  name: c\n  namespace: ns\n"), res, KubeOpts{})
			if len(errs) > 0 {
				t.Fatalf("kubernetes: unexpected errors: %v", errs)
			}
			for _, want := range []string{
				"  \"ts\": \"" + b64(pfxShellOf(t, []byte("STORE "+c.trust))) + "\"\n",
				"  \"ks\": \"" + b64(pfxShellOf(t, []byte("STORE "+c.key))) + "\"\n",
				"- key: \"ts\"\n                path: \"ts\"\n",
				"- key: \"ks\"\n                path: \"ks\"\n",
			} {
				if !strings.Contains(k8s, want) {
					t.Errorf("kubernetes manifest missing %q:\n%s", want, k8s)
				}
			}
		})
	}
}

// envAbs resolves a path the way the CLI resolves one against env.yaml's
// folder, here a fixed /env, and leaves an absolute one as it is: the module
// bind-mounts only an absolute host path.
func envAbs(p string) string {
	if strings.HasPrefix(p, "/") {
		return p
	}
	return path.Join("/env", p)
}

func issuesContain(errs []Issue, sub string) bool {
	for _, e := range errs {
		if strings.Contains(e.Msg, sub) {
			return true
		}
	}
	return false
}

// TestGenerateMissingTargetSection covers the nil-section guards: an env.yaml
// that parses (it has a tls: section) but omits the requested target section
// must fail loud with an actionable message rather than emit an empty artifact.
func TestGenerateMissingTargetSection(t *testing.T) {
	envData := `tls:
  stores:
    ts:
      existing:
        pkcs12: ./certs/truststore.jks
      password: ts
`
	cases := []struct {
		name string
		want string
		gen  func(Request, Resolver) []Issue
	}{
		{"kubernetes", "kubernetes target requires a 'kubernetes:' section in env.yaml",
			func(r Request, res Resolver) []Issue { _, e, _ := GenerateKubernetes(r, res, KubeOpts{}); return e }},
		{"docker", "docker target requires a 'docker:' section in env.yaml",
			func(r Request, res Resolver) []Issue { _, e, _ := GenerateDocker(r, res); return e }},
		{"podman", "podman target requires a 'podman:' section in env.yaml",
			func(r Request, res Resolver) []Issue { _, e, _ := GeneratePodman(r, res); return e }},
	}
	for _, c := range cases {
		req := Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: synthWorkflowFiles(1)}
		errs := c.gen(req, Resolver{})
		if !issuesContain(errs, c.want) {
			t.Errorf("%s: want %q, got %v", c.name, c.want, errs)
		}
	}
}

// TestSelectedStoreIsTheRequestOnKubernetes pins that a TLS connection
// selecting a store needs nothing more on kubernetes, as on docker and podman:
// with no secrets.stores block, validate reads the store and warns about
// nothing, and generate renders the stores Secret and its volume.
func TestSelectedStoreIsTheRequestOnKubernetes(t *testing.T) {
	wfData := `
source:
  solace:
    host: tcps://b
    msg-vpn: v
    client-username: u
    client-password: p
    truststore: ts
    queue: IN
target:
  mq:
    conn-name: h(1414)
    queue-manager: QM
    channel: C
    user: u
    password: p
    queue: OUT
`
	envData := `image:
  name: img
  tag: v1
tls:
  stores:
    ts:
      existing:
        pkcs12: ./certs/truststore.jks
      password: ts
kubernetes:
  name: c
  namespace: ns
`
	req := Request{
		Env:       &File{Name: "env.yaml", Data: []byte(envData)},
		Workflows: []File{{Name: "10.yaml", Data: []byte(wfData)}},
	}
	store := certfixture.TrustStorePKCS12(t, "ts", certfixture.CA(t, "Root"))
	read := func(string) ([]byte, error) { return store, nil }
	errs, warns := Validate(req, Resolver{ReadFile: read})
	if len(errs) > 0 || len(warns) > 0 {
		t.Fatalf("a selected store needs no stores block: errs %v, warns %v", errs, warns)
	}
	if errs, _ := Validate(req, Resolver{}); !hasIssue(errs, `cannot read tls.stores.ts.existing.pkcs12 "./certs/truststore.jks" (no file access)`) {
		t.Errorf("validate must read the store kubernetes carries, got %v", errs)
	}
	out, errs, _ := GenerateKubernetes(req, Resolver{Rand: fixedStatusRand, ReadFile: read}, KubeOpts{})
	if len(errs) > 0 {
		t.Fatalf("generate: %v", errs)
	}
	for _, want := range []string{"  name: \"c-stores\"\n", "  \"ts\": \"" + b64(store) + "\"\n", "- secret:\n              name: \"c-stores\"\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("manifest missing %q:\n%s", want, out)
		}
	}
}

// TestValidateReportsValidationOffOnEveryCommand pins that the posture finding
// lives in validate.Run: the validate verb (gen.Validate) and generate
// (gen.Config) both report a Solace connection that turns validation off, and
// generate renders the operator's false -- beside an MQ binder validating with
// its own store -- and writes no true of its own.
func TestValidateReportsValidationOffOnEveryCommand(t *testing.T) {
	envData := `tls:
  stores:
    mq-ca:
      existing:
        pkcs12: ./certs/truststore.jks
      password-env: TRUSTSTORE_PASSWORD
connections:
  edge:
    solace:
      host: tcps://b:55443
      msg-vpn: v
      client-username: u
      client-password-env: SOL_PASSWORD
      api-properties:
        SSL_VALIDATE_CERTIFICATE: false
`
	wfData := `source:
  mq:
    conn-name: h(1414)
    queue-manager: QM
    channel: C
    user: u
    password-env: MQ_PASSWORD
    tls: true
    cipher: TLS_RSA_WITH_AES_256_CBC_SHA256
    truststore: mq-ca
    queue: IN
target:
  solace:
    conn-ref: edge
    topic: out/t
`
	req := Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: []File{{Name: "10.yaml", Data: []byte(wfData)}}}
	const want = "connections.edge solace: api-properties SSL_VALIDATE_CERTIFICATE: false turns server-certificate validation off for tcps://b:55443"
	verrs, vwarns := Validate(req, extraKeysResolver)
	if len(verrs) != 0 {
		t.Fatalf("validate errors: %v", verrs)
	}
	if !issuesContain(vwarns, want) {
		t.Errorf("validate warns = %v, want %q", vwarns, want)
	}
	out, errs, warns := Config(req, extraKeysResolver)
	if len(errs) != 0 {
		t.Fatalf("config errors: %v", errs)
	}
	if !issuesContain(warns, want) {
		t.Errorf("config warns = %v, want %q", warns, want)
	}
	if issuesContain(warns, "tool-managed") {
		t.Errorf("the operator's entry must not collide with a tool key: %v", warns)
	}
	if !strings.Contains(out, "                  SSL_VALIDATE_CERTIFICATE: false\n") || strings.Contains(out, "SSL_VALIDATE_CERTIFICATE: true") {
		t.Errorf("application.yml must carry the connection's false and no tool-written true\n---\n%s", out)
	}
	if !strings.Contains(out, "ssl-bundle: mq-conn-1-bundle") {
		t.Errorf("the MQ binder must keep its bundle on its own store\n---\n%s", out)
	}
}

// TestGenerateExtraHostsAndResourcesReachEachPlatform is the end-to-end pin for
// the top-level extraHosts: list and the docker and podman resources: blocks.
// Written once, extraHosts reaches the compose file, the quadlet unit and the
// kubernetes manifest; host-gateway has no form on kubernetes, so generate
// leaves it out of the manifest without a word while validate refuses it.
func TestGenerateExtraHostsAndResourcesReachEachPlatform(t *testing.T) {
	const (
		base   = "image:\n  name: img\n  tag: v1\nextraHosts:\n- ip: 10.0.0.5\n  hostnames:\n  - mq1.internal\n  - mq1\n"
		gate   = "- ip: host-gateway\n  hostnames:\n  - host.docker.internal\n"
		kube   = "kubernetes:\n  cli: kubectl\n  name: solmq\n  namespace: ns\n  secrets:\n    credentials:\n      existing: their-creds\n"
		docker = "docker:\n  cli: docker\n  name: solmq\n  resources:\n    cpu: \"1.5\"\n    cpuset: \"0-1\"\n    memory: 1g\n"
		podman = "podman:\n  name: solmq\n  resources:\n    cpu: \"1.5\"\n    cpuset: \"0-1\"\n    memory: 1g\n"
	)
	res := Resolver{Rand: fixedStatusRand, Env: func(string) (string, bool) { return "v", true }}
	req := func(env string) Request {
		return Request{Env: &File{Name: "env.yaml", Data: []byte(env)}, Workflows: synthWorkflowFiles(1)}
	}

	k8s, errs, _ := GenerateKubernetes(req(base+kube), res, KubeOpts{})
	if len(errs) > 0 {
		t.Fatalf("kubernetes: unexpected errors: %v", errs)
	}
	if want := "      hostAliases:\n      - ip: \"10.0.0.5\"\n        hostnames:\n        - \"mq1.internal\"\n        - \"mq1\"\n"; !strings.Contains(k8s, want) {
		t.Errorf("kubernetes hostAliases missing, want:\n%s\ngot:\n%s", want, k8s)
	}

	compose, errs, _ := GenerateDocker(req(base+gate+docker), res)
	if len(errs) > 0 {
		t.Fatalf("docker: unexpected errors: %v", errs)
	}
	for _, want := range []string{"    mem_limit: \"1g\"\n    cpus: 1.5\n    cpuset: \"0-1\"\n", "    extra_hosts:\n    - \"mq1.internal:10.0.0.5\"\n    - \"mq1:10.0.0.5\"\n    - \"host.docker.internal:host-gateway\"\n"} {
		if !strings.Contains(compose.Compose, want) {
			t.Errorf("compose missing %q:\n%s", want, compose.Compose)
		}
	}

	quadlet, errs, _ := GeneratePodman(req(base+gate+podman), res)
	if len(errs) > 0 {
		t.Fatalf("podman: unexpected errors: %v", errs)
	}
	for _, want := range []string{"PodmanArgs=--memory=1g\nPodmanArgs=--cpus=1.5\nPodmanArgs=--cpuset-cpus=0-1\n", "AddHost=mq1.internal:10.0.0.5\nAddHost=mq1:10.0.0.5\nAddHost=host.docker.internal:host-gateway\n"} {
		if !strings.Contains(quadlet.Unit.Content, want) {
			t.Errorf("quadlet missing %q:\n%s", want, quadlet.Unit.Content)
		}
	}

	// host-gateway is docker and podman only: generate leaves it out of the
	// manifest without a word, and validate refuses it at the entry's ip.
	manifest, errs, warns := GenerateKubernetes(req(base+gate+kube), res, KubeOpts{})
	if len(errs) != 0 || strings.Contains(manifest, "host.docker.internal") || !strings.Contains(manifest, "\"mq1.internal\"") {
		t.Errorf("kubernetes must render without the host-gateway entry, got errs=%v manifest=%q", errs, manifest)
	}
	if issuesContain(warns, "host-gateway") || issuesContain(warns, "extraHosts") {
		t.Errorf("generate leaves the host-gateway entry out without a word, got %v", warns)
	}
	verrs, _ := Validate(req(base+gate+kube), res)
	if !issuesContain(verrs, `extraHosts[1].ip "host-gateway": has no form on Kubernetes`) {
		t.Errorf("validate must refuse host-gateway on kubernetes, got %v", verrs)
	}
}

// TestGenerateDockerRestartsAlwaysByDefault pins the docker restart default:
// with no docker.restart the module writes always, the policy the podman unit
// has too, and a stated word is written as given.
func TestGenerateDockerRestartsAlwaysByDefault(t *testing.T) {
	for _, c := range []struct{ name, restart, want string }{
		{"not written", "", "    restart: \"always\"\n"},
		{"stated", "  restart: unless-stopped\n", "    restart: \"unless-stopped\"\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := "image:\n  name: img\n  tag: v1\ndocker:\n  cli: docker\n  name: solmq\n" + c.restart
			req := Request{Env: &File{Name: "env.yaml", Data: []byte(env)}, Workflows: synthWorkflowFiles(1)}
			plan, errs, _ := GenerateDocker(req, Resolver{Rand: fixedStatusRand})
			if len(errs) > 0 {
				t.Fatalf("unexpected errors: %v", errs)
			}
			if !strings.Contains(plan.Compose, c.want) {
				t.Errorf("compose missing %q:\n%s", c.want, plan.Compose)
			}
		})
	}
}

// TestNetworkPortsBesideHostOrNoneAreRefused pins the module's rule on docker
// and podman: network.ports under a network.mode of host or none, which
// publish no port, is refused -- by generate before anything renders, and by
// validate -- with the module's message, marked Shared.
func TestNetworkPortsBesideHostOrNoneAreRefused(t *testing.T) {
	res := Resolver{Rand: fixedStatusRand, Env: func(string) (string, bool) { return "v", true }}
	for _, mode := range []string{"host", "none"} {
		for _, c := range []struct {
			platform, section string
			generate          func(Request) []Issue
		}{
			{"docker", "docker:\n  cli: docker\n  name: solmq\n", func(r Request) []Issue { _, e, _ := GenerateDocker(r, res); return e }},
			{"podman", "podman:\n  name: solmq\n", func(r Request) []Issue { _, e, _ := GeneratePodman(r, res); return e }},
		} {
			t.Run(c.platform+" "+mode, func(t *testing.T) {
				env := "image:\n  name: img\n  tag: v1\n" + c.section + "  network:\n    mode: " + mode + "\n    ports:\n    - 8090\n"
				req := Request{Env: &File{Name: "env.yaml", Data: []byte(env)}, Workflows: synthWorkflowFiles(1)}
				want := Issue{File: fileEnv, Shared: true, Msg: c.platform + ".network.ports: is set while " + c.platform +
					".network.mode is " + mode + ", a network that publishes no port: remove network.ports or choose another network.mode"}
				verrs, _ := Validate(req, res)
				for what, errs := range map[string][]Issue{"generate": c.generate(req), "validate": verrs} {
					if !slices.Contains(errs, want) {
						t.Errorf("%s: want the Shared issue %q, got %v", what, want.Msg, errs)
					}
				}
			})
		}
	}
}

// TestRenderIssuesSplitsAJoinedError pins renderIssues: the module joins every
// problem it finds, and each becomes an issue of its own, on env.yaml and
// marked Shared, so one run prints the whole list; a lone error is one issue.
func TestRenderIssuesSplitsAJoinedError(t *testing.T) {
	got := renderIssues(errors.Join(errors.New("first problem"), errors.New("second problem")))
	want := []Issue{{File: fileEnv, Msg: "first problem", Shared: true}, {File: fileEnv, Msg: "second problem", Shared: true}}
	if !slices.Equal(got, want) {
		t.Errorf("renderIssues(joined) = %v, want %v", got, want)
	}
	if got, want := renderIssues(errors.New("one problem")), []Issue{{File: fileEnv, Msg: "one problem", Shared: true}}; !slices.Equal(got, want) {
		t.Errorf("renderIssues(one) = %v, want %v", got, want)
	}
}

// TestValidateReportsWhatTheRenderersRefuse pins renderChecks: on a spec that
// is otherwise clean, validate renders each platform env.yaml has a section
// for, as generate would, and reports what the module's renderers refuse,
// marked Shared -- here a libs.dir no Resolver.Abs made absolute, which the
// module will not bind-mount -- so a clean validate means generate renders
// too. Resolved, the same spec validates clean.
func TestValidateReportsWhatTheRenderersRefuse(t *testing.T) {
	const base = "image:\n  name: img\n  tag: v1\n"
	const rule = "mounts[0].source: must be an absolute path"
	for _, c := range []struct{ platform, section, want string }{
		{"docker", "docker:\n  cli: docker\n  name: solmq\n  libs:\n    dir: ./jars\n", `compose: service "solmq": ` + rule},
		{"podman", "podman:\n  name: solmq\n  libs:\n    dir: ./jars\n", `quadlet: unit "solmq": ` + rule},
	} {
		t.Run(c.platform, func(t *testing.T) {
			req := Request{Env: &File{Name: "env.yaml", Data: []byte(base + c.section)}, Workflows: synthWorkflowFiles(1)}
			res := Resolver{Rand: fixedStatusRand, Env: func(string) (string, bool) { return "v", true }}
			errs, _ := Validate(req, res)
			if len(errs) != 1 || !errs[0].Shared || !strings.HasPrefix(errs[0].Msg, c.want) {
				t.Errorf("errs = %v, want one Shared issue starting %q", errs, c.want)
			}
			res.Abs = envAbs
			if errs, _ := Validate(req, res); len(errs) != 0 {
				t.Errorf("with the path resolved, errs = %v, want none", errs)
			}
		})
	}
}

// TestGenerateKubernetesCarriesTheVersion pins KubeOpts.Version: every
// document of the manifest carries it as the deploy.solace.com/version
// annotation, after the lib annotation, and with no version no document
// carries the annotation at all.
func TestGenerateKubernetesCarriesTheVersion(t *testing.T) {
	envData := "image:\n  name: img\n  tag: v1\nkubernetes:\n  cli: kubectl\n  name: solmq\n  namespace: ns\n" +
		"  secrets:\n    credentials:\n      existing: their-creds\n"
	req := Request{Env: &File{Name: "env.yaml", Data: []byte(envData)}, Workflows: synthWorkflowFiles(1)}
	out, errs, _ := GenerateKubernetes(req, Resolver{Rand: fixedStatusRand}, KubeOpts{Version: "1.2.3"})
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	artifacttest.AssertKubernetesOwnership(t, "kubernetes with a version", out, spec.Owner("solmq", "1.2.3"))
	out, errs, _ = GenerateKubernetes(req, Resolver{Rand: fixedStatusRand}, KubeOpts{})
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if strings.Contains(out, "deploy.solace.com/version") {
		t.Errorf("no version must write no version annotation:\n%s", out)
	}
	artifacttest.AssertKubernetesOwnership(t, "kubernetes without a version", out, spec.Owner("solmq", ""))
}
