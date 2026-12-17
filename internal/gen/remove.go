package gen

import (
	"fmt"
	"slices"

	"github.com/hafio/go-deploy-utility/kube/nsgate"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/consolidate"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/deploy"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/validate"
)

// This file derives what remove deletes from the env file alone. Only validate,
// generate and deploy need the whole file; remove reads it decoded strictly and
// nothing more: no workflow, no check, no credential resolved and no store
// opened. Each object is the one deploy builds from the keys the file states,
// named as deploy names it, and a part the file leaves out is left out of the
// set, never an error. A Secret an existing: key names -- secrets.credentials,
// secrets.imagePull or a store's existing.secret -- is the operator's and is
// never in a set. A file other than the one used to deploy removes what that
// file names.

// KubernetesRemoval is what remove deletes for the kubernetes instance an env
// file names: Objects, namespaced, in delete order, and the libs
// PersistentVolume, cluster-scoped, "" when there is none.
type KubernetesRemoval struct {
	Namespace string
	Objects   []nsgate.Object
	PV        string
}

// Manifest is the delete manifest: every object by kind and name alone
// (deploy.Refs, written by the module's kubernetes.Manifest.Refs). The error
// is a name the module refuses to write.
func (r KubernetesRemoval) Manifest() (string, error) {
	return deploy.Refs(r.Namespace, r.Objects, r.PV)
}

// KubernetesRemoveSet derives the kubernetes objects deploy builds from the keys
// e states. Always, from kubernetes.name: the Deployment and the config Secret. Each
// of the others only when the keys that make it are stated:
//
//   - the Service, when kubernetes.service.ports lists a port;
//   - the libs claim, when kubernetes.libs.pvc.create is stated, and its
//     PersistentVolume when that block names nfs;
//   - <name>-image-pull, when the image block states any part of a registry
//     account and kubernetes.secrets.imagePull.existing is unset;
//   - <name>-stores, when tls.stores lists a store the tool holds (create, or
//     existing.pkcs12);
//   - <name>-credentials, when env.yaml states a credential
//     (consolidate.EnvCredentialNames: a connection's username or password, an
//     inline leader-election session's, a management user's or a store's
//     password, literal or -env) and kubernetes.secrets.credentials.existing is
//     unset.
//
// A Secret any existing: key names (operatorSecrets) is never in the set, even
// under one of these names.
//
// The order is delete order: kubectl waits for each object to go, and
// kubernetes.io/pvc-protection holds a claim while a pod still mounts it, so the
// Service and the Deployment go first and the claim after.
//
// The namespace is the one thing past the name it needs: remove deletes in the
// namespace the instance was deployed to, which only the file can say -- the
// context's current namespace may be another -- so a file without it is an
// error naming the key. The caller holds kubernetes.name and namespace to a
// DNS-1123 label.
func KubernetesRemoveSet(e *spec.Env) (KubernetesRemoval, error) {
	k := e.Kubernetes
	if k == nil {
		return KubernetesRemoval{}, fmt.Errorf("env.yaml has no kubernetes: section to remove")
	}
	if k.Namespace == "" {
		return KubernetesRemoval{}, fmt.Errorf("kubernetes.namespace is not set: remove deletes the instance in the namespace it was deployed to, and only env.yaml can name it; set kubernetes.namespace to that namespace")
	}
	name := k.Name
	out := KubernetesRemoval{Namespace: k.Namespace}
	theirs := operatorSecrets(e)
	add := func(kind, n string) {
		if kind == "Secret" && slices.Contains(theirs, n) {
			return
		}
		out.Objects = append(out.Objects, nsgate.Object{Kind: kind, Name: n})
	}
	if k.HasService() {
		add("Service", name)
	}
	add("Deployment", name)
	if claim := k.LibsPVCName(); claim != "" {
		add("PersistentVolumeClaim", claim)
		if nfs := k.Libs.PVC.Create.NFS; nfs.Server != "" || nfs.Path != "" {
			out.PV = spec.LibsPVName(k.Namespace, claim)
		}
	}
	if k.Secrets.ImagePull.Existing == "" && e.Image.HasPullAccount() {
		add("Secret", name+spec.ImagePullSecretSuffix)
	}
	if len(heldStores(e.Defaults.TLS)) > 0 {
		add("Secret", name+spec.StoresSecretSuffix)
	}
	if k.Secrets.Credentials.Existing == "" && len(consolidate.EnvCredentialNames(&e.Defaults)) > 0 {
		add("Secret", name+spec.CredentialsSecretSuffix)
	}
	add("Secret", name+spec.ConfigSecretSuffix)
	return out, nil
}

// PodmanRemoveSecrets derives the podman secrets remove deletes: those env.yaml
// names, then those the deployed unit's Secret= lines name while the unit is
// still there (unit is its text, "" when it is gone), each once. From env.yaml,
// after podman.name: each credential's secret (consolidate.EnvCredentialNames),
// the application.yml and status-script document secrets deploy always loads,
// the logback one when logging.syslog is stated, and a store secret for each
// tls.stores entry the tool holds. podman has no image-pull secret: it pulls
// with the host's own login. From the unit, every Secret= name that starts with
// the container's prefix (PodmanUnitSecrets), which also catches a credential
// whose name the file alone cannot give. A name that is not one safe argv
// token is skipped: none of these went through validate.
func PodmanRemoveSecrets(e *spec.Env, unit string) []string {
	name := e.Podman.Name
	var out []string
	add := func(n string) {
		if validate.SafeToken(n) && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	for _, stable := range consolidate.EnvCredentialNames(&e.Defaults) {
		add(PodmanSecretStoreName(name, stable))
	}
	add(PodmanSecretStoreName(name, podmanAppYAMLSuffix))
	add(PodmanSecretStoreName(name, podmanStatusSuffix))
	if e.Defaults.Syslog != nil {
		add(PodmanSecretStoreName(name, podmanLogbackSuffix))
	}
	for _, st := range heldStores(e.Defaults.TLS) {
		add(PodmanStoreSecretName(name, st))
	}
	for _, n := range PodmanUnitSecrets(unit, name) {
		add(n)
	}
	return out
}

// operatorSecrets lists every Secret an existing: key of e names: the
// credentials and image-pull Secrets and each store's existing.secret. Each is
// the operator's, so none is ever in a remove set, even under a derived name.
func operatorSecrets(e *spec.Env) []string {
	var out []string
	if k := e.Kubernetes; k != nil {
		for _, n := range []string{k.Secrets.Credentials.Existing, k.Secrets.ImagePull.Existing} {
			if n != "" {
				out = append(out, n)
			}
		}
	}
	for _, n := range e.Defaults.TLS.StoreNames() {
		if ref := e.Defaults.TLS.Store(n).SecretRef(); ref != nil && ref.Name != "" {
			out = append(out, ref.Name)
		}
	}
	return out
}

// heldStores lists, in name order, the tls.stores entries the tool holds and so
// carries in a secret of its own: a created store and one read from a PKCS12
// file. A store in an operator's kubernetes Secret is not among them.
func heldStores(c spec.TLSConfig) []string {
	var out []string
	for _, n := range c.StoreNames() {
		if st := c.Store(n); st.Created() || st.Path() != "" {
			out = append(out, n)
		}
	}
	return out
}
