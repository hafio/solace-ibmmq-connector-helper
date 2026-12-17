package gen

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/kube/nsgate"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// removeEnv decodes an env file the way remove reads it: strictly, with the
// defaults filled, and no check.
func removeEnv(t *testing.T, data string) *spec.Env {
	t.Helper()
	e, err := spec.ParseEnv([]byte(data))
	if err != nil {
		t.Fatalf("ParseEnv: %v", err)
	}
	return e
}

// The keys each optional object of a kubernetes remove comes from, one block
// each, so a case states exactly one of them.
const (
	rmKube         = "kubernetes:\n  name: c\n  namespace: ns\n"
	rmService      = "  service:\n    ports:\n    - port: 8090\n"
	rmLibsNFS      = "  libs:\n    pvc:\n      create:\n        nfs:\n          server: nfs1\n          path: /libs\n"
	rmLibsNoNFS    = "  libs:\n    pvc:\n      create:\n        storage: 2Gi\n"
	rmAccount      = "image:\n  name: img\n  tag: \"1\"\n  user: svc\n  passEnv: REG_PW\n"
	rmHeldStore    = "tls:\n  stores:\n    ts:\n      existing:\n        pkcs12: ./t.p12\n"
	rmTheirStore   = "tls:\n  stores:\n    ts:\n      existing:\n        secret:\n          name: broker-cert\n"
	rmStorePass    = "tls:\n  stores:\n    ts:\n      password-env: TS_PW\n      existing:\n        secret:\n          name: broker-cert\n"
	rmConnection   = "connections:\n  sol:\n    solace:\n      host: tcp://b:55555\n      client-username: u\n      client-password-env: SOL_PW\n"
	rmTheirCreds   = "  secrets:\n    credentials:\n      existing: their-creds\n"
	rmDerivedCreds = "  secrets:\n    credentials:\n      existing: c-credentials\n"
	rmDerivedCfg   = "  secrets:\n    credentials:\n      existing: c-config\n"
	rmTheirPull    = "  secrets:\n    imagePull:\n      existing: regcred\n"
)

// rmStoresOnDerived is a held store beside an operator's store Secret named as
// the tool names its own stores Secret.
const rmStoresOnDerived = "tls:\n  stores:\n    ts:\n      existing:\n        pkcs12: ./t.p12\n    ca:\n      existing:\n        secret:\n          name: c-stores\n"

// TestKubernetesRemoveSet pins what remove deletes from the keys the file
// states: the Deployment and the config Secret from kubernetes.name alone, each
// optional object only when the keys that make it are stated -- exactly that
// object -- in delete order, and never a Secret an existing: key names.
func TestKubernetesRemoveSet(t *testing.T) {
	obj := func(kind, name string) nsgate.Object { return nsgate.Object{Kind: kind, Name: name} }
	var (
		svc     = obj("Service", "c")
		dep     = obj("Deployment", "c")
		claim   = obj("PersistentVolumeClaim", "c-libs")
		pull    = obj("Secret", "c-image-pull")
		stores  = obj("Secret", "c-stores")
		creds   = obj("Secret", "c-credentials")
		cm      = obj("Secret", "c-config")
		libsPV  = spec.LibsPVName("ns", "c-libs")
		nameAll = []nsgate.Object{dep, cm}
	)
	for _, c := range []struct {
		name string
		env  string
		want []nsgate.Object
		pv   string
	}{
		{"name only", rmKube, nameAll, ""},
		{"service ports", rmKube + rmService, []nsgate.Object{svc, dep, cm}, ""},
		{"libs.pvc.create naming nfs", rmKube + rmLibsNFS, []nsgate.Object{dep, claim, cm}, libsPV},
		{"libs.pvc.create without nfs", rmKube + rmLibsNoNFS, []nsgate.Object{dep, claim, cm}, ""},
		{"an image account", rmAccount + rmKube, []nsgate.Object{dep, pull, cm}, ""},
		{"an image account beside imagePull.existing", rmAccount + rmKube + rmTheirPull, nameAll, ""},
		{"a store the tool holds", rmHeldStore + rmKube, []nsgate.Object{dep, stores, cm}, ""},
		{"a store in an operator Secret", rmTheirStore + rmKube, nameAll, ""},
		{"a store Secret of the operator's on the derived name", rmStoresOnDerived + rmKube, nameAll, ""},
		{"a store password", rmStorePass + rmKube, []nsgate.Object{dep, creds, cm}, ""},
		{"a connection credential", rmConnection + rmKube, []nsgate.Object{dep, creds, cm}, ""},
		{"a credential beside credentials.existing", rmConnection + rmKube + rmTheirCreds, nameAll, ""},
		{"credentials.existing on the derived name", rmConnection + rmKube + rmDerivedCreds, nameAll, ""},
		{"an operator Secret on the config Secret's derived name", rmKube + rmDerivedCfg, []nsgate.Object{dep}, ""},
		{"everything", rmAccount + rmHeldStore + rmConnection + rmKube + rmService + rmLibsNFS,
			[]nsgate.Object{svc, dep, claim, pull, stores, creds, cm}, libsPV},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := KubernetesRemoveSet(removeEnv(t, c.env))
			if err != nil {
				t.Fatalf("KubernetesRemoveSet: %v", err)
			}
			if got.Namespace != "ns" || !reflect.DeepEqual(got.Objects, c.want) || got.PV != c.pv {
				t.Errorf("set = %+v, want ns %v pv %q", got, c.want, c.pv)
			}
			for _, o := range got.Objects {
				if o.Name == "their-creds" || o.Name == "regcred" || o.Name == "broker-cert" {
					t.Errorf("an operator's Secret is never deleted, got %v", o)
				}
			}
		})
	}
}

// TestKubernetesRemoveSetNeedsTheNamespace: remove deletes where the instance
// was deployed, which only the file can say, so a file without
// kubernetes.namespace is an error naming the key -- never a delete in the
// context's namespace and never a PersistentVolume name with no namespace in it.
func TestKubernetesRemoveSetNeedsTheNamespace(t *testing.T) {
	_, err := KubernetesRemoveSet(removeEnv(t, "kubernetes:\n  name: c\n"+rmLibsNFS))
	if err == nil || !strings.Contains(err.Error(), "kubernetes.namespace is not set") || !strings.Contains(err.Error(), "set kubernetes.namespace") {
		t.Errorf("err = %v, want the actionable namespace error", err)
	}
	if _, err := KubernetesRemoveSet(removeEnv(t, "docker:\n  name: c\n")); err == nil {
		t.Error("no kubernetes section is an error")
	}
}

// TestKubernetesRemovalManifest: the delete manifest is the set by kind and name
// alone, in its order, with the volume after its claim and no Namespace.
func TestKubernetesRemovalManifest(t *testing.T) {
	set, err := KubernetesRemoveSet(removeEnv(t, rmKube+rmLibsNFS))
	if err != nil {
		t.Fatal(err)
	}
	want := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: \"c\"\n  namespace: \"ns\"\n---\n" +
		"apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata:\n  name: \"c-libs\"\n  namespace: \"ns\"\n---\n" +
		"apiVersion: v1\nkind: PersistentVolume\nmetadata:\n  name: \"" + spec.LibsPVName("ns", "c-libs") + "\"\n---\n" +
		"apiVersion: v1\nkind: Secret\nmetadata:\n  name: \"c-config\"\n  namespace: \"ns\"\n"
	got, err := set.Manifest()
	if err != nil || got != want {
		t.Errorf("Manifest =\n%s\nerr %v, want:\n%s", got, err, want)
	}
}

// TestKubernetesRemovalManifestRefusesAnUnknownKind: a set naming a kind deploy
// never writes has no document to delete, so the manifest is an error naming
// the kind, and nothing is written.
func TestKubernetesRemovalManifestRefusesAnUnknownKind(t *testing.T) {
	set := KubernetesRemoval{Namespace: "ns", Objects: []nsgate.Object{{Kind: "Pod", Name: "c"}}}
	got, err := set.Manifest()
	if got != "" || err == nil || !strings.Contains(err.Error(), "Pod is not a kind this tool deploys") {
		t.Errorf("Manifest = %q, err %v; want no manifest and the kind refused", got, err)
	}
}

// TestPodmanRemoveSecrets pins the podman secrets remove deletes: those env.yaml
// names -- each credential's, the two document secrets deploy always loads, the
// logback one with logging.syslog, a store secret per store the tool holds --
// then those the deployed unit names while it is there, each once, and never a
// name that is not one safe argv token.
func TestPodmanRemoveSecrets(t *testing.T) {
	const pm = "podman:\n  name: c\n"
	unit := "[Container]\n" +
		"Secret=c-application.yml,type=mount,target=/app/external/application.yml\n" +
		"Secret=c-SOL_PW,type=mount,target=/run/secrets/SOL_PW\n" +
		"Secret=c-_GEN_OLD_PASSWORD,type=mount,target=/run/secrets/_GEN_OLD_PASSWORD\n" +
		"Secret=c-tls-old,type=mount,target=/x\n" +
		"Secret=c-bad$name,type=mount,target=/y\n" +
		"Secret=other-SOL_PW,type=mount,target=/z\n"
	docs := []string{"c-application.yml", "c-status-script"}
	for _, c := range []struct {
		name, env, unit string
		want            []string
	}{
		{"env names only, no unit", pm, "", docs},
		{"env names: credentials, syslog, a held store", rmConnection + rmHeldStore + "logging:\n  syslog:\n    host: syslog.corp\n" + pm, "",
			[]string{"c-_GEN_SOL_CLIENT_USERNAME", "c-SOL_PW", "c-application.yml", "c-status-script", "c-logback-spring.xml", "c-tls-ts"}},
		{"unit only", pm, unit,
			[]string{"c-application.yml", "c-status-script", "c-SOL_PW", "c-_GEN_OLD_PASSWORD", "c-tls-old"}},
		{"both, a name in each removed once", rmConnection + pm, unit,
			[]string{"c-_GEN_SOL_CLIENT_USERNAME", "c-SOL_PW", "c-application.yml", "c-status-script", "c-_GEN_OLD_PASSWORD", "c-tls-old"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := PodmanRemoveSecrets(removeEnv(t, c.env), c.unit)
			if !slices.Equal(got, c.want) {
				t.Errorf("PodmanRemoveSecrets = %q, want %q", got, c.want)
			}
		})
	}
}
