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
