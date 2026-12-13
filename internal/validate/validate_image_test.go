package validate

import (
	"strings"
	"testing"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// TestImageBlockRequired covers the top-level block, now the module's to
// check: the reference is required and pinned (a tag or a digest, never
// defaulted to latest), each part held to its grammar, and each credential a
// literal or a variable name, never both. Every problem is marked Shared and
// shows no value. The run is docker's, which builds no image-pull Secret, so
// the tool's own rule on the account (TestImagePullSecretChecks) stays out.
func TestImageBlockRequired(t *testing.T) {
	with := func(edit func(*spec.Image)) *spec.Image {
		img := imageOf("c", "1")
		edit(img)
		return img
	}
	tests := []struct {
		name string
		img  *spec.Image
		want string
	}{
		{"absent entirely", nil, "image.name: the repository must be"},
		{"no name", imageOf("", "1"), "image.name: the repository must be"},
		{"no tag", imageOf("c", ""), "image.tag: needs a tag or a sha256 digest"},
		{"unsafe name", imageOf("c;rm -rf /", "1"), "image.name: the repository must be"},
		{"unsafe registry", with(func(i *spec.Image) { i.Registry = "reg $(evil)" }), "image.registry: the registry must be a host name"},
		{"unsafe tag", imageOf("c", "1 2"), "image.tag: the tag must be"},
		{"bad passEnv name", with(func(i *spec.Image) { i.PassEnv = "A B" }), "image.passEnv is not a valid environment variable name"},
		{"pass set both ways", with(func(i *spec.Image) { i.Pass, i.PassEnv = "pw", "V" }), "image.pass and image.passEnv are both set: use one or the other"},
		{"user set both ways", with(func(i *spec.Image) { i.User, i.UserEnv = "u", "V" }), "image.user and image.userEnv are both set: use one or the other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: tt.img, Docker: dockerOK(), CheckDocker: true})
			if len(errs) != 1 || !errs[0].Shared || !hasErr(errs, "env.yaml: "+tt.want) {
				t.Fatalf("want the module's one error containing %q, got %v", tt.want, errs)
			}
		})
	}
}

// TestImageNotRequiredWithoutAPlatform pins the gate: `generate config` renders
// application.yml alone and never pulls anything, so demanding an image there
// would reject a perfectly good config-only run.
func TestImageNotRequiredWithoutAPlatform(t *testing.T) {
	errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}})
	if hasErr(errs, "image") {
		t.Errorf("no platform checked, so no image is needed: %v", errs)
	}
}

// TestImagePullSecretChecks covers the image-pull Secret on kubernetes. Naming
// a Secret the operator manages needs no registry account, and naming one beside
// an account is the module's refusal; without one, the account in the image
// block is what the tool builds the Secret from, so it takes both halves (the
// tool's own rule), and a variable it names is checked for being exported.
func TestImagePullSecretChecks(t *testing.T) {
	run := func(existing string, img *spec.Image, env func(string) (string, bool)) ([]Issue, []Issue) {
		k := kubeOK()
		k.Secrets.ImagePull.Existing = existing
		return Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: img, Kube: k, CheckKubernetes: true, Env: env})
	}
	hasWarn := func(warns []Issue, sub string) bool {
		for _, w := range warns {
			if strings.Contains(w.Msg, sub) {
				return true
			}
		}
		return false
	}

	t.Run("existing alone needs no registry account", func(t *testing.T) {
		if errs, _ := run("regcred", imageOK(), nil); len(errs) != 0 {
			t.Fatalf("referencing a Secret should not require an account: %v", errs)
		}
	})
	t.Run("existing must be a Secret name", func(t *testing.T) {
		errs, _ := run("Bad_Name", imageOK(), nil)
		if len(errs) != 1 || !errs[0].Shared || !hasErr(errs, "kubernetes.secrets.imagePull.existing: must be at most 253 letters") {
			t.Fatalf("want the module's secret-name error, got %v", errs)
		}
	})
	t.Run("an account with one half", func(t *testing.T) {
		img := imageOK()
		img.User = "svc"
		errs, _ := run("", img, nil)
		if len(errs) != 1 || errs[0].Shared || !hasErr(errs, "the image-pull Secret is built from image.user and image.pass (or image.userEnv and image.passEnv), and only one of them is set") {
			t.Fatalf("want the tool's one-half error, got %v", errs)
		}
	})
	t.Run("existing beside an account is the module's refusal", func(t *testing.T) {
		errs, _ := run("regcred", registryImage(), func(string) (string, bool) { return "pw", true })
		if len(errs) == 0 || !errs[0].Shared || !hasErr(errs, "kubernetes.secrets.imagePull.existing") {
			t.Fatalf("want the module's problem on kubernetes.secrets.imagePull.existing, got %v", errs)
		}
		if hasErr(errs, "and only one of them is set") {
			t.Errorf("the tool's one-half rule stays quiet on a full account, got %v", errs)
		}
	})
	t.Run("an account, variable unset, warns", func(t *testing.T) {
		errs, warns := run("", registryImage(), func(string) (string, bool) { return "", false })
		if len(errs) != 0 {
			t.Fatalf("an unset variable is a warning, not an error: %v", errs)
		}
		if !hasWarn(warns, "image.passEnv names environment variable REGISTRY_PASSWORD, which is not set") {
			t.Fatalf("want a warning naming the variable, got %v", warns)
		}
	})
	t.Run("an account, variable set, no warning of its own", func(t *testing.T) {
		errs, warns := run("", registryImage(), func(string) (string, bool) { return "pw", true })
		if len(errs) != 0 {
			t.Fatalf("errs = %v", errs)
		}
		if hasWarn(warns, "REGISTRY_PASSWORD") {
			t.Fatalf("a set variable must not warn, got %v", warns)
		}
	})
}

// TestImageCredsOwnRules pins the tool's own rules on the registry account,
// which run after the module's check of the pair: the reserved _GEN_ prefix is
// refused on either variable key, a literal that looks like a reference warns
// naming the variable key to use, and a pair the module refused gets nothing
// more.
func TestImageCredsOwnRules(t *testing.T) {
	run := func(edit func(*spec.Image)) ([]Issue, []Issue) {
		img := imageOK()
		edit(img)
		return Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: img, Docker: dockerOK(), CheckDocker: true})
	}
	for _, key := range []string{"image.userEnv", "image.passEnv"} {
		errs, _ := run(func(i *spec.Image) {
			if key == "image.userEnv" {
				i.UserEnv = spec.GeneratedNamePrefix + "REG_USER"
			} else {
				i.PassEnv = spec.GeneratedNamePrefix + "REG_PASS"
			}
		})
		if len(errs) != 1 || errs[0].Shared || !hasErr(errs, key+` "`+spec.GeneratedNamePrefix) || !hasErr(errs, "is reserved for the mount names this tool derives for itself") {
			t.Errorf("%s: want the tool's reserved-prefix error, got %v", key, errs)
		}
	}
	errs, warns := run(func(i *spec.Image) { i.Pass = "${REG_PASS}" })
	if len(errs) != 0 || !hasErr(warns, "image.pass looks like a variable reference; it is used as a literal value. Use image.passEnv: VAR") {
		t.Errorf("a literal holding ${ warns only: errs %v, warns %v", errs, warns)
	}
	// Both forms set: the module's problem alone, no warning about the literal.
	errs, warns = run(func(i *spec.Image) { i.Pass, i.PassEnv = "${REG_PASS}", "REG_PASS" })
	if len(errs) != 1 || !errs[0].Shared || hasErr(warns, "image.pass looks like") {
		t.Errorf("want the module's one error and no warning of the tool's own: errs %v, warns %v", errs, warns)
	}
	// Unchecked without a platform: generate config pulls nothing.
	img := imageOK()
	img.UserEnv = spec.GeneratedNamePrefix + "REG_USER"
	if errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: img}); hasErr(errs, "image.") {
		t.Errorf("no platform, no image check: %v", errs)
	}
}

// TestTopLevelTimezoneUnsafe keeps the gate the per-platform key used to carry,
// now the module's IANA grammar: the value lands in a compose file, a quadlet
// unit and a manifest, so a metacharacter or a line break is refused. It is
// optional, so an empty value is not an error.
func TestTopLevelTimezoneUnsafe(t *testing.T) {
	for _, tz := range []string{"Asia/Singapore`id`", "UTC\nprivileged: true", "A B", "${TZ}"} {
		errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Timezone: tz,
			Kube: kubeOK(), CheckKubernetes: true})
		if len(errs) != 1 || !errs[0].Shared || !hasErr(errs, "env.yaml: timezone: must be an IANA time zone name") {
			t.Errorf("timezone %q should be the module's one error, got %v", tz, errs)
		}
	}
	for _, tz := range []string{"", "Asia/Singapore", "UTC"} {
		errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Timezone: tz,
			Kube: kubeOK(), CheckKubernetes: true})
		if len(errs) != 0 {
			t.Errorf("timezone %q should pass, got %v", tz, errs)
		}
	}
}
