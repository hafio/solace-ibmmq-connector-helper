package gen

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/deploy"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// decodeAuths unwraps the double-encoded payload: base64 of the JSON document
// kubernetes.io/dockerconfigjson Secrets carry.
func decodeAuths(t *testing.T, payload string) map[string]map[string]string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		t.Fatalf("payload is not base64: %v", err)
	}
	var doc struct {
		Auths map[string]map[string]string `json:"auths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("payload is not the expected JSON: %v (%s)", err, raw)
	}
	return doc.Auths
}

// pullPayload returns the base64 .dockerconfigjson value of the image-pull
// Secret in a rendered manifest, failing the test when there is none.
func pullPayload(t *testing.T, manifest string) string {
	t.Helper()
	const key = "\".dockerconfigjson\": \""
	i := strings.Index(manifest, key)
	if i < 0 {
		t.Fatalf("the manifest carries no .dockerconfigjson:\n%s", manifest)
	}
	payload, _, _ := strings.Cut(manifest[i+len(key):], "\"")
	return payload
}

// pullImage is a top-level image block on registry.internal with the given
// registry account: each part as a literal or a variable name.
func pullImage(user, userEnv, pass, passEnv string) *spec.Image {
	img := &spec.Image{}
	img.Registry, img.Name, img.Tag = "registry.internal", "c", "1"
	img.User, img.UserEnv, img.Pass, img.PassEnv = user, userEnv, pass, passEnv
	return img
}

// TestResolvePullSecret covers the ways the image-pull Secret resolves,
// including the reference-only case that must not touch the environment at
// all.
func TestResolvePullSecret(t *testing.T) {
	img := pullImage("svc", "", "", "REGISTRY_PASSWORD")

	t.Run("reference only: no payload, no environment read", func(t *testing.T) {
		read := false
		ps, err := resolvePullSecret("regcred", false, img,
			Resolver{Env: func(string) (string, bool) { read = true; return "", true }})
		if err != nil {
			t.Fatal(err)
		}
		if *ps != (deploy.PullSecret{Name: "regcred"}) {
			t.Errorf("ps = %+v, want the name alone", ps)
		}
		if read {
			t.Error("referencing a Secret must not read the registry password")
		}
	})

	// Both halves are literal/variable pairs, so all four combinations have to
	// reach the same account. The Env forms are the ones a committed env.yaml
	// should use, and the literal forms are what every other credential position
	// here also allows -- neither is a special case.
	t.Run("both credentials in their Env form", func(t *testing.T) {
		envImg := pullImage("", "REGISTRY_USER", "", "REGISTRY_PASSWORD")
		ps, err := resolvePullSecret("solmq-image-pull", true, envImg,
			Resolver{Env: func(k string) (string, bool) {
				switch k {
				case "REGISTRY_USER":
					return "svc", true
				case "REGISTRY_PASSWORD":
					return "hunter2", true
				}
				return "", false
			}})
		if err != nil {
			t.Fatal(err)
		}
		if want := (deploy.PullSecret{Name: "solmq-image-pull", Build: true, Registry: "registry.internal", Username: "svc", Password: "hunter2"}); *ps != want {
			t.Errorf("ps = %+v, want the account read from the environment", ps)
		}
	})

	t.Run("both credentials in their literal form", func(t *testing.T) {
		litImg := pullImage("svc", "", "hunter2", "")
		// No environment access at all: a literal pair must not need one.
		ps, err := resolvePullSecret("solmq-image-pull", true, litImg, Resolver{})
		if err != nil {
			t.Fatal(err)
		}
		if want := (deploy.PullSecret{Name: "solmq-image-pull", Build: true, Registry: "registry.internal", Username: "svc", Password: "hunter2"}); *ps != want {
			t.Errorf("ps = %+v, want the literal account", ps)
		}
	})

	// The registry is the auths key the kubelet looks the account up by: an
	// image with no registry is pulled from Docker Hub, under its own key.
	t.Run("no registry: the Docker Hub key", func(t *testing.T) {
		hub := pullImage("svc", "", "hunter2", "")
		hub.Registry = ""
		ps, err := resolvePullSecret("solmq-image-pull", true, hub, Resolver{})
		if err != nil {
			t.Fatal(err)
		}
		if ps.Registry != spec.DefaultRegistry {
			t.Errorf("registry = %q, want %q", ps.Registry, spec.DefaultRegistry)
		}
	})

	t.Run("an unset userEnv fails, naming that variable", func(t *testing.T) {
		envImg := pullImage("", "REGISTRY_USER", "", "REGISTRY_PASSWORD")
		_, err := resolvePullSecret("solmq-image-pull", true, envImg,
			Resolver{Env: func(k string) (string, bool) { return "pw", k == "REGISTRY_PASSWORD" }})
		if err == nil {
			t.Fatal("want an error when the user variable is unset")
		}
		if !strings.Contains(err.Error(), "REGISTRY_USER") {
			t.Errorf("error %q should name the user variable, not just the password one", err)
		}
	})

	t.Run("create resolves the account", func(t *testing.T) {
		ps, err := resolvePullSecret("solmq-image-pull", true, img,
			Resolver{Env: func(k string) (string, bool) { return "hunter2", k == "REGISTRY_PASSWORD" }})
		if err != nil {
			t.Fatal(err)
		}
		if !ps.Build || ps.Username != "svc" || ps.Password != "hunter2" {
			t.Errorf("ps = %+v, want a Secret to build from svc and the variable's value", ps)
		}
	})

	t.Run("create with the variable unset fails, naming it", func(t *testing.T) {
		_, err := resolvePullSecret("solmq-image-pull", true, img,
			Resolver{Env: func(string) (string, bool) { return "", false }})
		if err == nil {
			t.Fatal("want an error when the variable is unset")
		}
		if !strings.Contains(err.Error(), "REGISTRY_PASSWORD") {
			t.Errorf("error %q should name the variable", err)
		}
	})

	t.Run("create with no environment access fails loudly", func(t *testing.T) {
		if _, err := resolvePullSecret("solmq-image-pull", true, img, Resolver{}); err == nil {
			t.Fatal("want an error when the resolver has no environment access")
		}
	})

	// validate refuses a half account, so reaching here means a caller skipped
	// it. The guard exists so that is an error rather than a Secret built from an
	// empty account.
	t.Run("create with no image block at all", func(t *testing.T) {
		if _, err := resolvePullSecret("solmq-image-pull", true, nil,
			Resolver{Env: func(string) (string, bool) { return "pw", true }}); err == nil {
			t.Fatal("want an error when the image block is missing entirely")
		}
	})
	t.Run("create with a partial image block", func(t *testing.T) {
		for _, partial := range []*spec.Image{
			pullImage("", "", "", "REGISTRY_PASSWORD"), // no user
			pullImage("svc", "", "", ""),               // no pass in either form
		} {
			_, err := resolvePullSecret("solmq-image-pull", true, partial,
				Resolver{Env: func(string) (string, bool) { return "pw", true }})
			if err == nil || !strings.Contains(err.Error(), "image.userEnv and image.passEnv") {
				t.Errorf("want an error naming the account keys for %+v, got %v", partial, err)
			}
		}
	})
}

// kubeEnvWithPull builds an env.yaml carrying the image block plus a kubernetes
// section: account says how much of the registry account the image block states
// (none, both halves, or the user alone), and existing names the operator's
// pull Secret in kubernetes.secrets.imagePull.existing when not empty.
func kubeEnvWithPull(account, existing string) []byte {
	env := "image:\n  registry: registry.internal\n  name: c\n  tag: v1\n"
	switch account {
	case "both":
		env += "  user: svc\n  passEnv: REGISTRY_PASSWORD\n"
	case "user":
		env += "  user: svc\n"
	}
	env += "kubernetes:\n  cli: kubectl\n  name: solmq\n  namespace: ns\n"
	env += "  secrets:\n    credentials:\n      existing: their-creds\n"
	if existing != "" {
		env += "    imagePull:\n      existing: " + existing + "\n"
	}
	return []byte(env)
}

// TestGenerateKubernetesImagePull covers the wiring between the image-pull
// config and the rendered manifest -- the integration point TestResolvePullSecret
// skips by calling the helper directly. Every state is asserted on the manifest
// itself, because that is the only place the difference between a Secret the
// operator manages and one the tool builds from the image block's registry
// account is observable.
func TestGenerateKubernetesImagePull(t *testing.T) {
	run := func(account, existing string, env func(string) (string, bool)) (string, []Issue) {
		req := Request{Env: &File{Name: "env.yaml", Data: kubeEnvWithPull(account, existing)}, Workflows: synthWorkflowFiles(1)}
		out, errs, _ := GenerateKubernetes(req, Resolver{Env: env, Rand: fixedStatusRand}, KubeOpts{})
		return out, errs
	}
	withPass := func(k string) (string, bool) { return "hunter2", k == "REGISTRY_PASSWORD" }

	t.Run("no account and no Secret named: neither reference nor Secret", func(t *testing.T) {
		out, errs := run("", "", withPass)
		if len(errs) > 0 {
			t.Fatalf("unexpected errors: %v", errs)
		}
		if strings.Contains(out, "imagePullSecrets") || strings.Contains(out, "dockerconfigjson") {
			t.Errorf("nothing should be emitted:\n%s", out)
		}
	})

	t.Run("existing: the entry, and no Secret", func(t *testing.T) {
		out, errs := run("", "regcred", withPass)
		if len(errs) > 0 {
			t.Fatalf("unexpected errors: %v", errs)
		}
		if !strings.Contains(out, "imagePullSecrets:\n      - name: \"regcred\"\n") {
			t.Errorf("imagePullSecrets entry missing:\n%s", out)
		}
		if strings.Contains(out, "dockerconfigjson") {
			t.Errorf("a reference must not render a Secret -- it would overwrite the operator's:\n%s", out)
		}
	})

	t.Run("an account: the entry and the Secret, carrying the resolved password", func(t *testing.T) {
		out, errs := run("both", "", withPass)
		if len(errs) > 0 {
			t.Fatalf("unexpected errors: %v", errs)
		}
		// Named after kubernetes.name, so a second instance in the namespace
		// can neither overwrite it nor delete it on remove.
		if !strings.Contains(out, "imagePullSecrets:\n      - name: \"solmq-image-pull\"\n") {
			t.Errorf("imagePullSecrets entry missing:\n%s", out)
		}
		if !strings.Contains(out, "kind: Secret\nmetadata:\n  name: \"solmq-image-pull\"\n") {
			t.Errorf("the created Secret must carry the derived name:\n%s", out)
		}
		if !strings.Contains(out, "type: kubernetes.io/dockerconfigjson\n") {
			t.Fatalf("dockerconfigjson Secret missing:\n%s", out)
		}
		// Pull the payload back out and confirm it round-trips to the real
		// account -- and that the password is nowhere else in the manifest.
		payload := pullPayload(t, out)
		auths := decodeAuths(t, payload)
		if got := auths["registry.internal"]; got["username"] != "svc" || got["password"] != "hunter2" {
			t.Errorf("auths entry = %v", got)
		}
		if strings.Contains(strings.ReplaceAll(out, payload, ""), "hunter2") {
			t.Errorf("the registry password leaked outside the Secret payload:\n%s", out)
		}
	})

	// The module marshals the payload rather than concatenating it: a password
	// carrying a quote or a backslash ends up as data, not reshaping the JSON.
	t.Run("an awkward password round-trips as data", func(t *testing.T) {
		const pass = `he said "hi"\ and {"auths":{}}`
		out, errs := run("both", "", func(k string) (string, bool) { return pass, k == "REGISTRY_PASSWORD" })
		if len(errs) > 0 {
			t.Fatalf("unexpected errors: %v", errs)
		}
		auths := decodeAuths(t, pullPayload(t, out))
		if got := auths["registry.internal"]["password"]; got != pass || len(auths) != 1 {
			t.Errorf("auths = %v, want the one registry with the password as written", auths)
		}
	})

	t.Run("an account and an existing Secret: the module refuses the pair", func(t *testing.T) {
		out, errs := run("both", "regcred", withPass)
		if out != "" || !issuesContain(errs, "kubernetes.secrets.imagePull.existing") {
			t.Errorf("want the module's problem on kubernetes.secrets.imagePull.existing and no manifest, got errs=%v", errs)
		}
		for _, e := range errs {
			if strings.Contains(e.Msg, "hunter2") {
				t.Errorf("the registry password reached an issue: %v", e)
			}
		}
	})

	t.Run("half an account fails the generate", func(t *testing.T) {
		out, errs := run("user", "", withPass)
		if out != "" || !issuesContain(errs, "and only one of them is set") {
			t.Errorf("want the half-account error and no manifest, got errs=%v", errs)
		}
	})

	t.Run("an account with the variable unset fails the generate", func(t *testing.T) {
		_, errs := run("both", "", func(string) (string, bool) { return "", false })
		if len(errs) == 0 {
			t.Fatal("want an issue when the registry password is not exported")
		}
		if !strings.Contains(errs[0].Msg, "REGISTRY_PASSWORD") {
			t.Errorf("issue %q should name the variable", errs[0].Msg)
		}
	})
}
