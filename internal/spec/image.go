package spec

import (
	"strconv"
	"strings"

	"github.com/hafio/go-deploy-utility/envblock"
)

// DefaultRegistry is the auths key both docker and the kubelet use for Docker
// Hub when an image names no registry. It is the historical v1 URL rather than
// a hostname because that is the key `docker login` writes and the kubelet
// looks credentials up under.
const DefaultRegistry = "https://index.docker.io/v1/"

// Image is the top-level image: block -- one declaration every platform reads,
// replacing the per-platform image keys that used to drift apart (the shipped
// example had pinned two different versions). It is the module's block
// (envblock.Image), whose keys and checks both tools share.
//
// Registry is the registry host alone. Everything after it is the repository
// path and belongs in Name, so a Docker Hub image is
// name: solace/solace-pubsub-connector-ibmmq with no registry at all -- putting
// the "solace" namespace in Registry would render the same reference but look
// up credentials under a registry that does not exist.
//
// The registry account is consulted only on kubernetes, where it is the
// material the tool builds the image-pull Secret from; naming a Secret you
// made yourself (kubernetes.secrets.imagePull.existing) needs neither field,
// and the module's check refuses it beside them, which is why both are
// optional.
//
// Both are literal/variable pairs like every other credential here (user and
// userEnv, pass and passEnv), so they get the same treatment from validate and
// gen.ResolveCredentials: one form or the other but never both, the variable
// name checked, and a warning when it is not exported. A literal is never
// expanded.
type Image struct {
	envblock.Image `yaml:",inline"`
}

// UserCred and PassCred expose the registry account as the same Cred pair every
// other credential position uses, so one set of checks and one resolver serve
// all of them.
func (i *Image) UserCred() Cred {
	if i == nil {
		return Cred{}
	}
	return Cred{i.User, i.UserEnv}
}

func (i *Image) PassCred() Cred {
	if i == nil {
		return Cred{}
	}
	return Cred{i.Pass, i.PassEnv}
}

// HasPullAccount reports whether the block states any part of the registry
// account: on kubernetes that is the material the image-pull Secret is built
// from. Nil-safe.
func (i *Image) HasPullAccount() bool {
	return !i.UserCred().Empty() || !i.PassCred().Empty()
}

// Release reads the connector release from the leading <digits>.<digits> of the
// tag, so 3.2.0, 3.2.4-rc1 and 3.10 name releases and a digest, latest, v1 or an
// empty tag do not. The image name is not consulted: mirrors may rename it.
func (i *Image) Release() (major, minor int, ok bool) {
	if i == nil {
		return 0, 0, false
	}
	t := i.Tag
	j := 0
	for j < len(t) && t[j] >= '0' && t[j] <= '9' {
		j++
	}
	if j == 0 || j == len(t) || t[j] != '.' {
		return 0, 0, false
	}
	k := j + 1
	for k < len(t) && t[k] >= '0' && t[k] <= '9' {
		k++
	}
	if k == j+1 {
		return 0, 0, false
	}
	major, err1 := strconv.Atoi(t[:j])
	minor, err2 := strconv.Atoi(t[j+1 : k])
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return major, minor, true
}

// Ref assembles the reference the container engines pull -- registry/name:tag,
// with the registry dropped when unset. A tag naming a digest joins with '@'
// rather than ':', so pinning by digest renders as name@sha256:... instead of
// the name:sha256:... that no engine would accept.
func (i *Image) Ref() string {
	if i == nil {
		return ""
	}
	return refText(i.ImageRef)
}

// refText writes an image reference the way Image.Ref does, for any block of
// the module's ImageRef shape; "" when the name is unset.
func refText(r envblock.ImageRef) string {
	if r.Name == "" {
		return ""
	}
	ref := r.Name
	if r.Registry != "" {
		ref = strings.TrimRight(r.Registry, "/") + "/" + ref
	}
	switch {
	case r.Tag == "":
		return ref
	case strings.HasPrefix(r.Tag, "sha256:"):
		return ref + "@" + r.Tag
	default:
		return ref + ":" + r.Tag
	}
}

// AuthRegistry is the key this image's credentials are stored under in an
// auths map -- the registry host, which is exactly what Registry holds. A
// namespace such as Docker Hub's "solace/" is part of the repository path and
// belongs in Name, so it never reaches the credential lookup.
func (i *Image) AuthRegistry() string {
	if i == nil || i.Registry == "" {
		return DefaultRegistry
	}
	return strings.TrimRight(i.Registry, "/")
}

// block returns the module's block of i, or the zero block for a nil image, for
// the module's check.
func (i *Image) block() envblock.Image {
	if i == nil {
		return envblock.Image{}
	}
	return i.Image
}
