package validate

import (
	"strings"
	"testing"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// registryImage is imageOK plus the registry account the image-pull Secret is
// built from when the operator names none of their own.
func registryImage() *spec.Image {
	img := imageOK()
	img.User = "svc"
	img.PassEnv = "REGISTRY_PASSWORD"
	return img
}

// TestDerivedNamesMustFitALabel covers what deriving the names costs: every
// created object's name is kubernetes.name plus a suffix, so the longest one
// the config actually asks for has to fit a DNS-1123 label -- checked on every
// run, since the API server would otherwise refuse it part-way through an
// apply. The credentials Secret is derived when the config references a
// credential and no secrets.credentials.existing names the operator's own.
func TestDerivedNamesMustFitALabel(t *testing.T) {
	// 52 + len("-credentials") = 64, while 52 + len("-config") = 59 fits.
	name := strings.Repeat("a", 52)
	run := func(existing string) []Issue {
		k := kubeOK()
		k.Name = name
		k.Secrets.Credentials.Existing = existing
		errs, _ := Run(Context{Workflows: wfOK(), Defaults: defsWithStores(), Image: imageOK(), Kube: k, CheckKubernetes: true, Env: func(string) (string, bool) { return "v", true }})
		return errs
	}
	if errs := run(""); !hasErr(errs, `derives the name "`+name+spec.CredentialsSecretSuffix+`"`) {
		t.Errorf("an over-long derived Secret name must be refused, naming it, got %v", errs)
	}
	// Referencing a Secret derives nothing, so the same kubernetes name fits.
	if errs := run("their-creds"); hasErr(errs, "derives the name") {
		t.Errorf("a referenced Secret derives no name, got %v", errs)
	}
}

// TestDerivedNamesFollowWhatIsBuilt pins the list the length rule walks: the
// image-pull Secret is derived only from a registry account, and the
// credentials Secret only when the config references a credential -- so a name
// that fits without them is not refused for them.
func TestDerivedNamesFollowWhatIsBuilt(t *testing.T) {
	// 52 + len("-image-pull") = 63 fits; 53 does not.
	name := strings.Repeat("b", 53)
	anon := []spec.Workflow{wf("x.yaml",
		spec.Side{System: spec.SystemSolace, Host: "tcp://b:55555", MsgVPN: "prod", DestKind: spec.DestQueue, Dest: "Q"},
		spec.Side{System: spec.SystemMQ, ConnName: "h(1414)", QueueManager: "QM", Channel: "CH", DestKind: spec.DestQueue, Dest: "M"})}
	run := func(img *spec.Image, pullExisting string) []Issue {
		k := kubeOK()
		k.Name = name
		k.Secrets.ImagePull.Existing = pullExisting
		errs, _ := Run(Context{Workflows: anon, Defaults: &spec.Defaults{}, Image: img, Kube: k, CheckKubernetes: true})
		return errs
	}
	if errs := run(registryImage(), ""); !hasErr(errs, `derives the name "`+name+spec.ImagePullSecretSuffix+`"`) {
		t.Errorf("a registry account derives the image-pull Secret, got %v", errs)
	}
	if errs := run(imageOK(), ""); hasErr(errs, "derives the name") {
		t.Errorf("no account and no credentials derive neither Secret, got %v", errs)
	}
}

// ownSecretRun runs the rule that keeps an existing: key off the Secrets deploy
// writes itself, on a config that mut shapes.
func ownSecretRun(mut func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image)) []Issue {
	k := kubeOK()
	d := defsWithStores()
	img := imageOK()
	mut(k, d, &img)
	errs, _ := Run(Context{Workflows: wfOK(), Defaults: d, Image: img, Kube: k, CheckKubernetes: true, Env: func(string) (string, bool) { return "v", true }})
	return errs
}

// TestExistingKeyOnASecretTheToolWrites covers each existing: key against each
// name deploy writes for the same env file: the message names the key and the
// Secret and gives the remedy.
func TestExistingKeyOnASecretTheToolWrites(t *testing.T) {
	storeSecret := func(n string) *spec.StoreSecret { return &spec.StoreSecret{Name: n} }
	type mutFn = func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image)
	tests := []struct {
		name   string
		mut    mutFn
		key    string
		secret string
	}{
		{"credentials on config", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			k.Secrets.Credentials.Existing = "c-config"
		}, "kubernetes.secrets.credentials.existing", "c-config"},
		{"credentials on stores", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			k.Secrets.Credentials.Existing = "c-stores"
		}, "kubernetes.secrets.credentials.existing", "c-stores"},
		{"credentials on image-pull", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			k.Secrets.Credentials.Existing = "c-image-pull"
			*img = registryImage()
		}, "kubernetes.secrets.credentials.existing", "c-image-pull"},
		{"imagePull on config", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			k.Secrets.ImagePull.Existing = "c-config"
		}, "kubernetes.secrets.imagePull.existing", "c-config"},
		{"imagePull on credentials", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			k.Secrets.ImagePull.Existing = "c-credentials"
		}, "kubernetes.secrets.imagePull.existing", "c-credentials"},
		{"imagePull on stores", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			k.Secrets.ImagePull.Existing = "c-stores"
		}, "kubernetes.secrets.imagePull.existing", "c-stores"},
		{"store on config", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			d.TLS.Stores["ts"].Existing.Secret = storeSecret("c-config")
		}, "tls.stores.ts.existing.secret.name", "c-config"},
		{"store on credentials", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			d.TLS.Stores["ks"].Existing.Secret = storeSecret("c-credentials")
		}, "tls.stores.ks.existing.secret.name", "c-credentials"},
		{"store on stores beside a held store", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			d.TLS.Stores["ts"].Existing.Secret = storeSecret("c-stores")
		}, "tls.stores.ts.existing.secret.name", "c-stores"},
		{"store on image-pull", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			d.TLS.Stores["ts"].Existing.Secret = storeSecret("c-image-pull")
			*img = registryImage()
		}, "tls.stores.ts.existing.secret.name", "c-image-pull"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			errs := ownSecretRun(tc.mut)
			want := tc.key + ` names the Secret "` + tc.secret + `", but deploy writes a Secret of that name itself`
			if !hasErr(errs, want) {
				t.Fatalf("want %q, got %v", want, errs)
			}
			for _, rem := range []string{"copy your Secret under another name", "remove the old one from the namespace", "name the new one in this key", "then run again"} {
				if !hasErr(errs, rem) {
					t.Errorf("message lacks the remedy %q: %v", rem, errs)
				}
			}
		})
	}
}

// TestExistingKeyOnAnUnwrittenNameIsAllowed pins the names the tool writes
// nothing under: credentials.existing on <name>-credentials and imagePull.existing
// on <name>-image-pull, a store Secret on <name>-stores when every store is in an
// operator's Secret, a store with both create and existing.secret, and an
// unrelated name.
func TestExistingKeyOnAnUnwrittenNameIsAllowed(t *testing.T) {
	storeSecret := func(n string) *spec.StoreSecret { return &spec.StoreSecret{Name: n} }
	tests := []struct {
		name string
		mut  func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image)
	}{
		{"credentials on its own derived name", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			k.Secrets.Credentials.Existing = "c-credentials"
		}},
		{"imagePull on its own derived name", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			k.Secrets.ImagePull.Existing = "c-image-pull"
			*img = registryImage()
		}},
		{"imagePull on its derived name with no account", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			k.Secrets.ImagePull.Existing = "c-image-pull"
		}},
		{"unrelated names", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			k.Secrets.Credentials.Existing = "mine"
			k.Secrets.ImagePull.Existing = "pull"
			d.TLS.Stores["ts"].Existing.Secret = storeSecret("certs")
		}},
		{"stores name when every store is in a Secret", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			d.TLS.Stores["ts"].Existing = &spec.StoreExisting{Secret: storeSecret("c-stores")}
			d.TLS.Stores["ks"].Existing = &spec.StoreExisting{Secret: storeSecret("c-stores")}
		}},
		{"a created store with an existing Secret is read from the Secret", func(k *spec.Kubernetes, d *spec.Defaults, img **spec.Image) {
			d.TLS.Stores["ts"] = &spec.Store{Create: &spec.StoreSources{JKS: "t.jks"}, Existing: &spec.StoreExisting{Secret: storeSecret("c-stores")}, PasswordEnv: "P"}
			d.TLS.Stores["ks"] = &spec.Store{Existing: &spec.StoreExisting{Secret: storeSecret("c-stores")}, PasswordEnv: "P"}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if errs := ownSecretRun(tc.mut); hasErr(errs, "deploy writes a Secret of that name itself") {
				t.Errorf("allowed name refused: %v", errs)
			}
		})
	}
}

// TestExistingKeyCheckSkipsWhatIsRefusedOrOff covers the quiet cases: an empty
// kubernetes.name, a refused one, and a context with kubernetes checks off.
func TestExistingKeyCheckSkipsWhatIsRefusedOrOff(t *testing.T) {
	run := func(name string, check bool) []Issue {
		k := kubeOK()
		k.Name = name
		k.Secrets.ImagePull.Existing = name + "-config"
		errs, _ := Run(Context{Workflows: wfOK(), Defaults: defsWithStores(), Image: imageOK(), Kube: k, CheckKubernetes: check, CheckDocker: !check, Docker: &spec.Docker{}})
		return errs
	}
	for _, tc := range []struct {
		name  string
		check bool
	}{{"", true}, {"Bad_Name", true}, {"c", false}} {
		if errs := run(tc.name, tc.check); hasErr(errs, "deploy writes a Secret of that name itself") {
			t.Errorf("name %q check %v must skip the rule: %v", tc.name, tc.check, errs)
		}
	}
}
