package spec

import (
	"github.com/hafio/go-deploy-utility/envblock"
	"github.com/hafio/go-deploy-utility/kube/nsgate"
	"gopkg.in/yaml.v3"
)

// KubeResources is kubernetes.resources: the module's memory, and cpu, a
// Kubernetes CPU quantity, which the tool declares beside it and hands to the
// module's check as its optional key. Kubernetes emits requests and limits with
// the same value (guaranteed QoS), so only one pair is specified. There is no
// cpuset: a pod spec has no field that pins a container to cores.
type KubeResources struct {
	envblock.KubeResources `yaml:",inline"`
	CPU                    string `yaml:"cpu"`
}

// Placement is kubernetes.placement: where the scheduler may put the pods. The
// module's spread, and the tool's own nodeSelector, tolerations and affinity,
// each in Kubernetes' own words.
type Placement struct {
	envblock.Placement `yaml:",inline"`

	// NodeSelector is the pod's nodeSelector: the node labels, by key, a node
	// must carry for the pod to be scheduled onto it. Nil when unset.
	NodeSelector map[string]string `yaml:"nodeSelector"`

	// Tolerations are the pod's tolerations, in Kubernetes' own shape, letting
	// it onto nodes with the matching taints.
	Tolerations []Toleration `yaml:"tolerations"`

	// Affinity is the pod's affinity block, written into the Deployment as it
	// stands -- nodeAffinity, podAffinity, podAntiAffinity -- with only its
	// outline checked here; the API server checks the rest. A value, not a
	// pointer: yaml.v3 fills a yaml.Node field with the node itself, but
	// decodes into a *yaml.Node field as if it were any other struct. The
	// zero node (Kind 0) when unset.
	Affinity yaml.Node `yaml:"affinity"`
}

// Toleration is one of the pod's tolerations, field for field Kubernetes'
// own, so an example from its documentation reads the same here.
type Toleration struct {
	Key               string `yaml:"key"`
	Operator          string `yaml:"operator"` // Equal (the default) or Exists
	Value             string `yaml:"value"`
	Effect            string `yaml:"effect"`            // NoSchedule, PreferNoSchedule or NoExecute; empty matches all
	TolerationSeconds *int64 `yaml:"tolerationSeconds"` // NoExecute only
}

// Empty reports whether the toleration states nothing at all. Kubernetes reads
// such an entry as "tolerate every taint", which nothing else here can say by
// accident, so validate refuses it.
func (t Toleration) Empty() bool {
	return t.Key == "" && t.Operator == "" && t.Value == "" && t.Effect == "" && t.TolerationSeconds == nil
}

// The kubernetes.placement.spread values: how the replicas are kept off one
// node, by a pod anti-affinity on kubernetes.io/hostname against the
// Deployment's own app label.
const (
	SpreadNone      = "none"      // no rule: the scheduler may put every replica on one node
	SpreadPreferred = "preferred" // the scheduler avoids sharing a node, but may when it must
	SpreadRequired  = "required"  // never two replicas on one node; extra ones stay Pending
)

// ContainerSecurity is kubernetes.containerSecurity: the module's container
// identity pair, and readOnlyRootFilesystem, which the tool declares and hands
// to the module's check as its optional key.
type ContainerSecurity struct {
	envblock.ContainerSecurity `yaml:",inline"`
	ReadOnlyRootFilesystem     *bool `yaml:"readOnlyRootFilesystem"`
}

// NFS locates the export backing a created PersistentVolume.
type NFS struct {
	Server string `yaml:"server"`
	Path   string `yaml:"path"`
}

// PVCCreate emits an NFS PersistentVolume + PersistentVolumeClaim pair, named
// after kubernetes.name (Kubernetes.LibsPVCName, LibsPVName). Several instances
// may point at the same export: each gets its own PV and claim onto it.
type PVCCreate struct {
	Storage string `yaml:"storage"` // default 1Gi
	NFS     NFS    `yaml:"nfs"`
}

// LibsPVC mounts a PVC that already holds the jars. Create XOR Existing.
type LibsPVC struct {
	Create   *PVCCreate `yaml:"create"`
	Existing string     `yaml:"existing"`
}

// LibsDownload downloads the jars in an initContainer at pod start. Image is
// the module's image block (registry, name, tag); unset means the default
// download image.
type LibsDownload struct {
	URLs  []string          `yaml:"urls"`
	Image envblock.ImageRef `yaml:"image"`
	PVC   string            `yaml:"pvc"` // optional existing PVC; empty = emptyDir
}

// The libs download image when none is stated: it needs wget, which busybox
// has.
const (
	DefaultDownloadImageName = "busybox"
	DefaultDownloadImageTag  = "1.37"
)

// defaultDownloadImage is the default download image as the module's block.
func defaultDownloadImage() envblock.ImageRef {
	return envblock.ImageRef{Name: DefaultDownloadImageName, Tag: DefaultDownloadImageTag}
}

// ImageRef is the download image: Image, or the default download image when
// none of its three keys is stated.
func (d *LibsDownload) ImageRef() envblock.ImageRef {
	if d.Image == (envblock.ImageRef{}) {
		return defaultDownloadImage()
	}
	return d.Image
}

// ImageText is the download image as the initContainer's image: line writes it.
func (d *LibsDownload) ImageText() string { return refText(d.ImageRef()) }

// Libs provides the IBM MQ java libraries at /app/external/libs. Exactly one mode.
type Libs struct {
	PVC      *LibsPVC      `yaml:"pvc"`
	Download *LibsDownload `yaml:"download"`
}

// LibsPVName is the name of the PersistentVolume backing a created libs PVC.
//
// It carries the namespace because a PersistentVolume is cluster-scoped while
// the claim naming it is not: the claim name is only unique within a namespace,
// so deriving the PV name from it alone would let two releases in different
// namespaces fight over one PV object -- the second apply rebinding it, and the
// first release's pods then left unable to schedule on a claim that would
// never bind.
//
// The result is a single DNS-1123 label, so validate caps the combined length
// rather than letting the API server reject it mid-apply.
func LibsPVName(namespace, claim string) string { return namespace + "-" + claim + "-pv" }

// The suffixes of the objects the tool creates and names after kubernetes.name.
// A Deployment name is already unique within its namespace, so every derived
// name is too: two instances can never render, and then tear down, the same
// Secret or claim.
const (
	ConfigMapSuffix         = "-config"
	CredentialsSecretSuffix = "-credentials"
	StoresSecretSuffix      = "-stores"
	ImagePullSecretSuffix   = "-image-pull"
	LibsPVCSuffix           = "-libs"
)

// DefaultKubeCommand is kubernetes.cli when unset.
const DefaultKubeCommand = "kubectl"

// DefaultServiceType is kubernetes.service.type when unset. It is read by the
// module's renderer (step 2 of the adoption round); today the Service is
// written without a type, which Kubernetes reads as this one.
const DefaultServiceType = "ClusterIP"

// Kubernetes is the parsed kubernetes section of env.yaml: the module's keys
// (cli, contextFile, context, name, namespace, imagePullPolicy) and blocks
// (resources, placement, service, secrets, securityContext,
// containerSecurity), the optional replicas, and the tool's own libs.
//
// The credentials Secret and the image-pull Secret follow the material in the
// file: the tool builds each under its derived name, unless
// secrets.<kind>.existing names a Secret the operator manages.
type Kubernetes struct {
	envblock.Kubernetes `yaml:",inline"`

	// Replicas is kubernetes.replicas, 1 when unset.
	Replicas          *int                     `yaml:"replicas"`
	Resources         KubeResources            `yaml:"resources"`
	Placement         Placement                `yaml:"placement"`
	Service           envblock.Service         `yaml:"service"`
	Secrets           envblock.Secrets         `yaml:"secrets"`
	SecurityContext   envblock.SecurityContext `yaml:"securityContext"`
	ContainerSecurity ContainerSecurity        `yaml:"containerSecurity"`
	Libs              *Libs                    `yaml:"libs"`
}

// ReplicaCount is the number of pods the Deployment runs: replicas, or 1 when
// unset. Nil-safe.
func (k *Kubernetes) ReplicaCount() int {
	if k == nil || k.Replicas == nil {
		return 1
	}
	return *k.Replicas
}

// HasService reports whether the tool writes a Service: it does when
// service.ports lists a port, and not otherwise.
func (k *Kubernetes) HasService() bool { return k != nil && len(k.Service.Ports) > 0 }

// CommandLine is the kubernetes command line: kubernetes.cli (kubectl when
// unset), with --kubeconfig when contextFile is stated and --context when
// context is. Nil-safe.
func (k *Kubernetes) CommandLine() Command {
	if k == nil {
		return SectionCommand("kubernetes", DefaultKubeCommand, "", "")
	}
	return SectionCommand("kubernetes", orDefault(k.CLI, DefaultKubeCommand), k.ContextFile, k.Context)
}

// RunAsID is the one identity the Deployment's pod runs as until the module's
// renderer writes the pod and the container apart (step 2 of the adoption
// round): the container pair, containerSecurity.runAsUser and runAsGroup, whose
// gid is also the pod's fsGroup. A pair with both ids unset is the default ids,
// as ParseEnv fills them; one written with the word default and nothing else
// keeps the image's own user. securityContext.runAsUser and fsGroup are checked
// now and take effect with that renderer. The error is a pair the module's
// check refuses, which validate has reported first.
func (k *Kubernetes) RunAsID() (RunAsID, error) {
	u, g := k.ContainerSecurity.RunAsUser, k.ContainerSecurity.RunAsGroup
	switch {
	case u == "" && g == "":
		u, g = DefaultRunAsUID, DefaultRunAsGID
	case (u == "" || u == RunAsDefault) && (g == "" || g == RunAsDefault):
		return RunAsID{Image: true}, nil
	}
	return ParseRunAs(u + ":" + g)
}

// CredentialsSecretName is the credentials Secret the pod mounts, and whether
// the tool creates it: the existing: name when the operator manages it,
// otherwise the derived <name>-credentials, which the tool builds from the
// config's own credentials -- when the config references one (CreatedNames'
// creds; deploy renders, mounts and removes it only then).
func (k *Kubernetes) CredentialsSecretName() (name string, created bool) {
	if e := k.Secrets.Credentials.Existing; e != "" {
		return e, false
	}
	return k.Name + CredentialsSecretSuffix, true
}

// StoresSecretName is the Secret the tool carries the stores it holds in --
// every selected store read from a file or built, keyed by store name. The
// name belongs to the instance whether or not this spec renders it: deploy
// renders it only when a selected store is not held in an operator's Secret
// (deploy.Render decides from the model), and remove deletes it when tls.stores
// lists a store the tool holds.
func (k *Kubernetes) StoresSecretName() (name string, created bool) {
	return k.Name + StoresSecretSuffix, true
}

// ImagePullSecretName is the registry Secret the pod pulls with, and whether
// the tool creates it: the existing: name when the operator manages it, the
// derived <name>-image-pull when img states a registry account (the material
// the tool builds it from), "" when neither is set. Both set is refused by the
// module's check, on kubernetes.secrets.imagePull.existing, before anything is
// rendered, so neither is picked over the other here.
func (k *Kubernetes) ImagePullSecretName(img *Image) (name string, created bool) {
	switch {
	case k.Secrets.ImagePull.Existing != "":
		return k.Secrets.ImagePull.Existing, false
	case img.HasPullAccount():
		return k.Name + ImagePullSecretSuffix, true
	}
	return "", false
}

// LibsPVCName is the claim the tool creates for libs.pvc.create, or "" when it
// creates none. Its PersistentVolume is LibsPVName(namespace, LibsPVCName()).
func (k *Kubernetes) LibsPVCName() string {
	if lb := k.Libs; lb != nil && lb.PVC != nil && lb.PVC.Create != nil {
		return k.Name + LibsPVCSuffix
	}
	return ""
}

// CreatedNames lists every namespaced object the tool creates for this
// instance, by kind and name, in a fixed order: the Deployment and its Service
// (which shares the name), the ConfigMap, then each Secret and claim the config
// asks it to build -- the credentials Secret when creds says the config
// references a credential and the operator manages no Secret for them, and the
// stores Secret always, since its name is reserved for the instance. img is the
// top-level image block, whose registry account decides the image-pull Secret.
// validate holds each name to the DNS-1123 label limit, and deploy.Written
// narrows it to what one render writes, for a deploy's permission probes.
// remove derives its own set from the keys the file states
// (gen.KubernetesRemoveSet). The libs PersistentVolume is cluster-scoped and
// not listed.
func (k *Kubernetes) CreatedNames(img *Image, creds bool) []nsgate.Object {
	name := k.Name
	out := []nsgate.Object{
		{Kind: "Deployment", Name: name},
		{Kind: "Service", Name: name},
		{Kind: "ConfigMap", Name: name + ConfigMapSuffix},
	}
	if n, created := k.CredentialsSecretName(); created && creds {
		out = append(out, nsgate.Object{Kind: "Secret", Name: n})
	}
	if n, created := k.StoresSecretName(); created {
		out = append(out, nsgate.Object{Kind: "Secret", Name: n})
	}
	if n, created := k.ImagePullSecretName(img); created {
		out = append(out, nsgate.Object{Kind: "Secret", Name: n})
	}
	if n := k.LibsPVCName(); n != "" {
		out = append(out, nsgate.Object{Kind: "PersistentVolumeClaim", Name: n})
	}
	return out
}

// fillKubeShared fills the module's keys the check expects stated: cli, the
// replica count, each identity pair whose two ids are both unset (the default
// ids), readOnlyRootFilesystem and the Service type. A pair with one id stated
// is left for the module's check, which takes a pair whole or not at all. It
// changes k's own fields only, never what k points at, so it is safe on a
// copy.
func fillKubeShared(k *Kubernetes) {
	if k.CLI == "" {
		k.CLI = DefaultKubeCommand
	}
	if k.Replicas == nil {
		one := 1
		k.Replicas = &one
	}
	if sc := &k.SecurityContext; sc.RunAsUser == "" && sc.FSGroup == "" {
		sc.RunAsUser, sc.FSGroup = DefaultRunAsUID, DefaultRunAsGID
	}
	if cs := &k.ContainerSecurity; cs.RunAsUser == "" && cs.RunAsGroup == "" {
		cs.RunAsUser, cs.RunAsGroup = DefaultRunAsUID, DefaultRunAsGID
	}
	if k.ContainerSecurity.ReadOnlyRootFilesystem == nil {
		k.ContainerSecurity.ReadOnlyRootFilesystem = boolPtr(true)
	}
	if k.Service.Type == "" {
		k.Service.Type = DefaultServiceType
	}
}

// applyKubeDefaults fills the kubernetes defaults: the module's keys
// (fillKubeShared), then the tool's own -- 1Gi libs storage and the download
// image.
func applyKubeDefaults(k *Kubernetes) {
	fillKubeShared(k)
	if lb := k.Libs; lb != nil {
		if lb.PVC != nil && lb.PVC.Create != nil && lb.PVC.Create.Storage == "" {
			lb.PVC.Create.Storage = "1Gi"
		}
		if lb.Download != nil && lb.Download.Image == (envblock.ImageRef{}) {
			lb.Download.Image = defaultDownloadImage()
		}
	}
}
