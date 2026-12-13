package spec

import (
	"testing"

	"github.com/hafio/go-deploy-utility/envblock"
)

// imageOf is a top-level image of registry, name and tag, without an account.
func imageOf(registry, name, tag string) *Image {
	return &Image{Image: envblock.Image{ImageRef: envblock.ImageRef{Registry: registry, Name: name, Tag: tag}}}
}

// TestParseEnvImageBlock pins the keys of the top-level image block, the
// module's own: registry, name and tag, and the registry account as two
// literal/variable pairs.
func TestParseEnvImageBlock(t *testing.T) {
	e, err := ParseEnv([]byte(`image:
  registry: registry.internal:5000
  name: team/connector
  tag: 3.2.0
  user: svc
  passEnv: REG_PASS
`))
	if err != nil {
		t.Fatal(err)
	}
	want := envblock.Image{User: "svc", PassEnv: "REG_PASS"}
	want.ImageRef = envblock.ImageRef{Registry: "registry.internal:5000", Name: "team/connector", Tag: "3.2.0"}
	if e.Image == nil || e.Image.Image != want {
		t.Errorf("image = %+v, want %+v", e.Image, want)
	}
	if e.Image.UserCred() != (Cred{Literal: "svc"}) || e.Image.PassCred() != (Cred{EnvVar: "REG_PASS"}) {
		t.Errorf("credentials = %+v / %+v", e.Image.UserCred(), e.Image.PassCred())
	}
}

// TestImageRef covers assembling the reference every platform pulls. The digest
// case is the one worth pinning: a sha256: tag has to join with '@', because
// name:sha256:... is not a reference any engine accepts -- and pinning by digest
// is the strongest form of the version pinning this tool asks for elsewhere.
func TestImageRef(t *testing.T) {
	tests := []struct {
		name string
		img  *Image
		want string
	}{
		{"hub image, namespace in the name", imageOf("", "solace/connector", "2.14.1"), "solace/connector:2.14.1"},
		{"private registry", imageOf("registry.internal:5000", "team/connector", "2.14.1"), "registry.internal:5000/team/connector:2.14.1"},
		{"digest joins with @", imageOf("", "connector", "sha256:abc123"), "connector@sha256:abc123"},
		{"trailing slash on the registry is not doubled", imageOf("registry.internal/", "connector", "1"), "registry.internal/connector:1"},
		{"no tag (validate rejects it; Ref still renders)", imageOf("", "connector", ""), "connector"},
		{"no name at all", imageOf("", "", "1"), ""},
		{"nil", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.img.Ref(); got != tt.want {
				t.Errorf("Ref() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestImageRelease pins which tags name a release: a leading <digits>.<digits>
// does, anything else (digest, latest, v1, empty, nil image) names none.
func TestImageRelease(t *testing.T) {
	tests := []struct {
		name         string
		img          *Image
		major, minor int
		ok           bool
	}{
		{"full version", imageOf("", "", "3.2.0"), 3, 2, true},
		{"older release", imageOf("", "", "2.14.1"), 2, 14, true},
		{"two parts", imageOf("", "", "3.10"), 3, 10, true},
		{"suffix after the minor", imageOf("", "", "3.2.4-rc1"), 3, 2, true},
		{"name is not checked", imageOf("", "mirror/other", "3.3.0"), 3, 3, true},
		{"digest", imageOf("", "", "sha256:abc123"), 0, 0, false},
		{"latest", imageOf("", "", "latest"), 0, 0, false},
		{"v prefix", imageOf("", "", "v1"), 0, 0, false},
		{"major only", imageOf("", "", "3"), 0, 0, false},
		{"missing minor", imageOf("", "", "3."), 0, 0, false},
		{"empty", &Image{}, 0, 0, false},
		{"nil", nil, 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			major, minor, ok := tt.img.Release()
			if major != tt.major || minor != tt.minor || ok != tt.ok {
				t.Errorf("Release() = %d, %d, %v; want %d, %d, %v", major, minor, ok, tt.major, tt.minor, tt.ok)
			}
		})
	}
}

// TestImageAuthRegistry pins the auths key credentials are stored under. The
// Docker Hub case matters because the key is the historical v1 URL, not a
// hostname -- get it wrong and the kubelet looks up credentials that are not
// there.
//
// A Hub namespace must never reach this: solace/connector puts "solace" in the
// name, so the registry stays empty and the lookup falls back to Hub.
func TestImageAuthRegistry(t *testing.T) {
	tests := []struct {
		name string
		img  *Image
		want string
	}{
		{"no registry means Docker Hub", imageOf("", "solace/connector", "1"), DefaultRegistry},
		{"nil", nil, DefaultRegistry},
		{"private registry with a port", imageOf("registry.internal:5000", "c", "1"), "registry.internal:5000"},
		{"trailing slash trimmed", imageOf("registry.internal/", "c", "1"), "registry.internal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.img.AuthRegistry(); got != tt.want {
				t.Errorf("AuthRegistry() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestImagePullAccount pins the registry account as the Cred pairs every other
// credential uses, and HasPullAccount, which is true when any half of either
// pair is stated -- the material the image-pull Secret is built from. All three
// are nil-safe.
func TestImagePullAccount(t *testing.T) {
	var none *Image
	if !none.UserCred().Empty() || !none.PassCred().Empty() || none.HasPullAccount() {
		t.Error("a nil image must have no account")
	}
	if imageOf("", "c", "1").HasPullAccount() {
		t.Error("an image without user or pass must have no account")
	}
	for _, img := range []envblock.Image{{User: "u"}, {UserEnv: "U"}, {Pass: "p"}, {PassEnv: "P"}} {
		i := &Image{Image: img}
		if !i.HasPullAccount() {
			t.Errorf("%+v: HasPullAccount() = false, want true", img)
		}
	}
	both := &Image{Image: envblock.Image{User: "u", UserEnv: "U", Pass: "p", PassEnv: "P"}}
	if both.UserCred() != (Cred{Literal: "u", EnvVar: "U"}) || both.PassCred() != (Cred{Literal: "p", EnvVar: "P"}) {
		t.Errorf("UserCred/PassCred = %+v / %+v", both.UserCred(), both.PassCred())
	}
}
