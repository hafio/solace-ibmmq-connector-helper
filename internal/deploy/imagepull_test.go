package deploy

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/consolidate"
)

// renderWithPull renders the manifest set for a given pull-secret wiring.
func renderWithPull(t *testing.T, ps *PullSecret) string {
	t.Helper()
	in := plainInput(baseKube())
	in.ImagePull = ps
	return mustRender(t, in)
}

// builtPull is a pull secret the tool builds itself, from a registry account.
func builtPull() *PullSecret {
	return &PullSecret{Name: "regcred", Build: true, Registry: "registry.internal", Username: "svc", Password: "hunter2"}
}

// builtPullJSON is the .dockerconfigjson the module writes for builtPull, byte
// for byte: one auths entry under the registry, with the username, the
// password and their base64 user:password pair, in that order.
const builtPullJSON = `{"auths":{"registry.internal":{"username":"svc","password":"hunter2","auth":"c3ZjOmh1bnRlcjI="}}}`

// TestImagePullSecretStates covers all three shapes of the wiring, and the
// middle one is the one that matters most: naming a Secret must render the
// reference and nothing else. Creating one anyway would overwrite the Secret
// the operator built with `kubectl create secret docker-registry`, and the
// deploy would still look like it succeeded.
func TestImagePullSecretStates(t *testing.T) {
	const ref = "      imagePullSecrets:\n      - name: \"regcred\"\n"
	t.Run("no block: no reference and no Secret", func(t *testing.T) {
		out := renderWithPull(t, nil)
		if strings.Contains(out, "imagePullSecrets") {
			t.Errorf("imagePullSecrets should be absent:\n%s", out)
		}
		if strings.Contains(out, "dockerconfigjson") {
			t.Errorf("no dockerconfigjson Secret should be rendered:\n%s", out)
		}
	})

	t.Run("name alone: reference only", func(t *testing.T) {
		out := renderWithPull(t, &PullSecret{Name: "regcred"})
		if !strings.Contains(out, ref) {
			t.Errorf("imagePullSecrets entry missing:\n%s", out)
		}
		if strings.Contains(out, "dockerconfigjson") {
			t.Errorf("a reference-only block must render no Secret, or it would overwrite the operator's:\n%s", out)
		}
	})

	t.Run("built: reference and Secret", func(t *testing.T) {
		out := renderWithPull(t, builtPull())
		if !strings.Contains(out, ref) {
			t.Errorf("imagePullSecrets entry missing:\n%s", out)
		}
		payload := base64.StdEncoding.EncodeToString([]byte(builtPullJSON))
		for _, want := range []string{
			"kind: Secret\nmetadata:\n  name: \"regcred\"\n  namespace: \"ns\"\n",
			"type: kubernetes.io/dockerconfigjson\ndata:\n  \".dockerconfigjson\": \"" + payload + "\"\n",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("dockerconfigjson Secret missing or malformed, want %q:\n%s", want, out)
			}
		}
	})
}

// TestImagePullSecretPayloadHoldsTheAccount pins the payload the module builds
// from the resolved account deploy hands it: decoded, it is a
// .dockerconfigjson whose one auths entry, under the registry, holds the
// username, the password and their base64 user:password pair. The password
// may appear only inside the base64 payload, never in the clear -- not in the
// Deployment, not as an env var, not anywhere else.
func TestImagePullSecretPayloadHoldsTheAccount(t *testing.T) {
	out := renderWithPull(t, builtPull())
	const key = "  \".dockerconfigjson\": \""
	_, rest, ok := strings.Cut(out, key)
	if !ok {
		t.Fatalf("no .dockerconfigjson in:\n%s", out)
	}
	payload, _, _ := strings.Cut(rest, "\"\n")
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		t.Fatalf("the payload is not base64: %v", err)
	}
	var doc struct {
		Auths map[string]struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Auth     string `json:"auth"`
		} `json:"auths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("the payload is not JSON: %v", err)
	}
	a, ok := doc.Auths["registry.internal"]
	if len(doc.Auths) != 1 || !ok || a.Username != "svc" || a.Password != "hunter2" ||
		a.Auth != base64.StdEncoding.EncodeToString([]byte("svc:hunter2")) {
		t.Errorf("want one auths entry for registry.internal holding the account, got %s", raw)
	}
	if strings.Contains(strings.ReplaceAll(out, payload, ""), "hunter2") {
		t.Errorf("the registry password leaked outside the Secret payload:\n%s", out)
	}
}

// TestEnvBlockOmittedWhenEmpty covers the guard the timezone hoist required.
// TZ used to be unconditional because a per-platform timezone was always there
// to fill it; now that it is one optional top-level key, every entry under env:
// is optional -- and an "env:" with nothing beneath it is a null, not an empty
// list, which is not what the pod spec means.
func TestEnvBlockOmittedWhenEmpty(t *testing.T) {
	in := plainInput(baseKube())
	in.Timezone = ""
	out := mustRender(t, in)
	if strings.Contains(out, "env:") {
		t.Errorf("env: should be omitted when nothing goes under it:\n%s", out)
	}

	// Any one of the three entries brings the block back.
	in.Timezone = "UTC"
	withTZ := mustRender(t, in)
	if !strings.Contains(withTZ, "        env:\n        - name: \"TZ\"\n          value: \"UTC\"\n") {
		t.Errorf("TZ entry missing:\n%s", withTZ)
	}

	in.Timezone = ""
	in.Instance.Model = &consolidate.Model{MQTLS: true}
	withMQTLS := mustRender(t, in)
	if !strings.Contains(withMQTLS, "env:") || !strings.Contains(withMQTLS, "JAVA_TOOL_OPTIONS") {
		t.Errorf("MQTLS alone should still open the env block:\n%s", withMQTLS)
	}
	if strings.Contains(withMQTLS, `- name: "TZ"`) {
		t.Errorf("no timezone set, so no TZ entry:\n%s", withMQTLS)
	}
}
