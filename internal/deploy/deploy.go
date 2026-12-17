// Package deploy builds the Kubernetes manifests for a consolidated connector
// through the shared module's renderer (kubernetes.Manifest): the Namespace,
// the config Secret (application.yml and the files that travel with it), the
// optional Secrets and libs PersistentVolume and claim, the Deployment and the optional Service, from one
// workload.Spec of the module's kubernetes keys (spec.KubernetesSet) and the
// tool's own parts. It is pure: secret values and TLS store bytes are resolved
// by the caller (CLI from env/file) and passed in, so this package stays pure,
// and the module holds every value to Kubernetes' grammar before it writes a
// byte.
package deploy

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hafio/go-deploy-utility/containerart/kubernetes"
	"github.com/hafio/go-deploy-utility/containerart/workload"
	"github.com/hafio/go-deploy-utility/containerart/writer"
	"github.com/hafio/go-deploy-utility/kube/nsgate"
	"gopkg.in/yaml.v3"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/consolidate"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/logback"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusscript"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/tls"
)

// SecretsMountPath is where the credentials Secret is mounted, one file per
// key. Named here because the manifest reads better for it; spec.SecretsMountPath
// is the definition, and it is shared with docker, podman and the configtree
// import so one application.yml resolves everywhere.
const SecretsMountPath = spec.SecretsMountPath

// TmpDir is the writable directory a read-only root keeps, as an emptyDir: the
// connector, a Spring Boot application, creates its web server's work
// directory there at start, and the documented heap-dump path points there.
const TmpDir = "/tmp"

// The pod's volume names, and the init container that downloads the libs.
const (
	volumeConfig     = "config"
	volumeSecrets    = "secrets"
	volumeStores     = "stores"
	volumeLibs       = "libs"
	volumeTmp        = "tmp"
	libsDownloadName = "libs-download"

	// keyDownloadImage is the tool's key that holds the download image.
	keyDownloadImage = "kubernetes.libs.download.image"
)

// The probe timings. Liveness stays a tcpSocket probe on the management port:
// it decides whether kubelet restarts the container, and a connector whose
// downstream is slow or flapping must not be restarted for it -- "the actuator
// port answers" is the right bar. Readiness runs the same --health check the
// compose and quadlet artifacts run, at its own cadence rather than the
// engines' slower one, since readiness gates every rollout; the timeout is
// spelled out because kubernetes defaults it to 1s, which an HTTP round trip
// plus a shell will lose.
const (
	livenessInitialDelaySeconds  = 30
	livenessPeriodSeconds        = 15
	readinessInitialDelaySeconds = 15
	readinessPeriod              = 10 * time.Second
	readinessTimeout             = 5 * time.Second
	readinessFailureThreshold    = 3
)

// KV is one resolved credential entry (plaintext; the module base64-encodes it
// under the Secret's data).
type KV struct{ Key, Val string }

// StoreFile is one resolved store entry for the stores Secret.
type StoreFile struct {
	Name string // the store's tls.stores name, its key in the Secret
	Data []byte // the store's bytes, as the pod reads them
}

// storeItem maps one key of a Secret to the file name the pod mounts it under.
type storeItem struct{ key, path string }

// storeSource is one Secret the stores volume projects, with the items it
// takes from it.
type storeSource struct {
	secret string
	items  []storeItem
}

// storeSources is what the stores volume projects, in the order the stores are
// first selected (Model.Stores): the tool's own stores Secret, holding every
// selected store that is not kept in an operator's Secret, keyed by its
// tls.stores name; then each operator Secret a store names
// (existing.secret), once per distinct Secret, with the data key the store
// names. Every item is mounted under the store's name (tls.MountPath), which is
// where application.yml points, whatever Secret it comes from. Listing the
// keys makes a key a Secret lacks fail the pod at start rather than the
// connector at its first TLS handshake. Nil when no store is selected.
func storeSources(in Input) []storeSource {
	if in.Instance.Model == nil {
		return nil
	}
	own, _ := in.Kube.StoresSecretName()
	var out []storeSource
	at := map[string]int{}
	add := func(secret string, it storeItem) {
		i, ok := at[secret]
		if !ok {
			i = len(out)
			at[secret] = i
			out = append(out, storeSource{secret: secret})
		}
		out[i].items = append(out[i].items, it)
	}
	// The tool's own Secret comes first whenever it is projected, so its
	// position does not move as operator Secrets are added or dropped.
	for _, st := range in.Instance.Model.Stores {
		if !st.ClusterHeld() {
			add(own, storeItem{key: st.Name, path: st.Name})
		}
	}
	for _, st := range in.Instance.Model.Stores {
		if st.ClusterHeld() {
			add(st.Secret.Name, storeItem{key: st.Secret.EffectiveKey(st.Name), path: st.Name})
		}
	}
	return out
}

// PullSecret is the resolved registry-credential wiring for the pod template.
//
// Name is set whenever the pod pulls with a Secret and always reaches the pod
// as an imagePullSecrets entry. Build is true only when the tool was asked to
// build the Secret itself, from Registry (the auths key), Username and
// Password -- referencing one the operator manages leaves it false, so no
// Secret object is rendered and theirs is not overwritten.
type PullSecret struct {
	Name     string
	Build    bool
	Registry string
	Username string
	Password string
}

// Instance is the connector's rendered config: what the pod carries beside the
// module's kubernetes keys.
type Instance struct {
	AppYAML      string             // the rendered application.yml (trailing newline)
	StatusScript string             // the rendered status script the operator execs inside the container
	Model        *consolidate.Model // the consolidated model (drives MQTLS, the credentials and the stores)

	// JavaOptions is the top-level javaOptions: block, nil when absent. It is
	// merged with Model.MQTLS by spec.JavaEnv, as on every platform.
	JavaOptions *spec.JavaOptions
}

// Input is everything needed to render the manifests.
type Input struct {
	// Kube is the kubernetes section; Image, Timezone and ExtraHosts are the
	// top-level image, timezone and extraHosts keys every platform shares.
	// Together they are the module's kubernetes set (spec.KubernetesSet), with
	// the tool's defaults filled. Image's registry account also decides
	// whether the tool builds the image-pull Secret.
	Kube       *spec.Kubernetes
	Image      *spec.Image
	Timezone   string
	ExtraHosts []spec.ExtraHost
	Defaults   *spec.Defaults
	// Syslog is the top-level logging.syslog block, nil when absent. It arrives
	// as its own field rather than being read off Kube because it is no longer a
	// kubernetes key: the same value drives the docker and podman renderers.
	Syslog *spec.Syslog
	// Version is the tool's own version, which every document carries as the
	// deploy.solace.com/version annotation; empty leaves the annotation out.
	Version string
	// OmitNamespace drops the Namespace document, for a deploy that settles the
	// namespace on its own: created only when it is absent, and only when this
	// identity may, which a Namespace in the apply would ask of it every time.
	// `generate kubernetes` leaves it false, so a manifest applied by hand still
	// creates the namespace it needs.
	OmitNamespace bool
	CredKVs       []KV // resolved credential values (only when the tool builds the credentials Secret)
	// Stores are the bytes of the tool's stores Secret: every selected store
	// not kept in an operator's Secret, an existing one's PKCS12 read, a
	// created one built. Empty renders no stores Secret.
	Stores    []StoreFile
	ImagePull *PullSecret // nil when the pod pulls with no Secret
	Instance  Instance
}

// leaderMode returns the pod's leader-election mode label value, defaulting
// to standalone when Defaults is absent (mirrors the ManagementPort nil-guard
// style: a *Defaults that was never parsed still renders).
func leaderMode(d *spec.Defaults) string {
	if d == nil {
		return spec.LeaderStandalone
	}
	return d.LeaderElection.EffectiveMode()
}

// Render produces the full multi-doc manifest set, written by the module
// (kubernetes.Manifest.Render), in the order Namespace, config Secret, Secrets,
// libs PV/PVC, Deployment, Service. Every document carries the module's
// ownership labels and its lib annotation, and the tool's version when
// Input.Version is set. The error is the first problem of the kubernetes set,
// or every problem the module found, joined; nothing partial is returned.
func Render(in Input) (string, error) {
	m, err := manifest(in)
	if err != nil {
		return "", err
	}
	out, err := m.Render()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// manifest builds the documents Render writes. A created Secret is named after
// kubernetes.name, never after a key in env.yaml, so two instances in one
// namespace cannot render -- and later delete -- the same object.
func manifest(in Input) (kubernetes.Manifest, error) {
	k := in.Kube
	set := spec.KubernetesSet(in.Image, in.Timezone, in.ExtraHosts, k)
	s, err := set.Spec()
	if err != nil {
		return kubernetes.Manifest{}, err
	}
	pod, err := set.PodRunAs()
	if err != nil {
		return kubernetes.Manifest{}, err
	}
	ports, err := set.ServicePorts()
	if err != nil {
		return kubernetes.Manifest{}, err
	}
	ns, name := k.Namespace, k.Name
	owner := spec.Owner(name, in.Version)
	at := func(n string) kubernetes.Meta { return kubernetes.Meta{Name: n, Namespace: ns} }

	var docs []kubernetes.Doc
	// The Namespace comes first so the objects below land in a namespace that
	// exists in the same apply (applying it when it already exists is a no-op).
	if !in.OmitNamespace {
		docs = append(docs, kubernetes.Namespace{Meta: kubernetes.Meta{Name: ns}})
	}
	configs := configList(in)
	cfgName := name + spec.ConfigSecretSuffix
	docs = append(docs, kubernetes.ConfigSecret{Meta: at(cfgName), Configs: configs})
	credRef, emitCred := credentialsSecret(in)
	if emitCred {
		data := make(map[string][]byte, len(in.CredKVs))
		for _, kv := range in.CredKVs {
			data[kv.Key] = []byte(kv.Val)
		}
		docs = append(docs, kubernetes.Secret{Meta: at(credRef), Data: data})
	}
	if len(in.Stores) > 0 {
		storeRef, _ := k.StoresSecretName()
		data := make(map[string][]byte, len(in.Stores))
		for _, sf := range in.Stores {
			data[sf.Name] = sf.Data
		}
		docs = append(docs, kubernetes.Secret{Meta: at(storeRef), Data: data})
	}
	// Only when the tool was asked to build one: a reference-only block renders
	// no Secret here, so a Secret the operator created and manages is never
	// overwritten by an apply.
	if ip := in.ImagePull; ip != nil && ip.Build {
		docs = append(docs, kubernetes.RegistrySecret{Meta: at(ip.Name), Registry: ip.Registry, Username: ip.Username,
			Password: ip.Password})
	}
	// The libs PV and claim, only for libs.pvc.create; the PV is cluster-scoped.
	// Each instance gets its own claim, named after kubernetes.name: a claim two
	// instances shared would hang remove of either one on
	// kubernetes.io/pvc-protection while the other's pod still mounted it. The
	// module states the Retain reclaim policy: a Retain PV outlives its claim and
	// comes back as Released, which never rebinds.
	if claim := k.LibsPVCName(); claim != "" {
		c := k.Libs.PVC.Create
		pv := spec.LibsPVName(ns, claim)
		docs = append(docs,
			kubernetes.PersistentVolume{Meta: kubernetes.Meta{Name: pv}, Storage: c.Storage, NFSServer: c.NFS.Server,
				NFSPath: c.NFS.Path},
			kubernetes.PersistentVolumeClaim{Meta: at(claim), Storage: c.Storage, VolumeName: pv})
	}
	t, err := podTemplate(in, s, pod, owner, credRef, cfgName, configs)
	if err != nil {
		return kubernetes.Manifest{}, err
	}
	// app only: a selector must be immutable for the life of the Deployment, and
	// the role label changes with the actuator-reported leader, not with
	// anything the selector could pin.
	selector := map[string]string{"app": name}
	docs = append(docs, kubernetes.Deployment{Meta: at(name), Replicas: k.ReplicaCount(), Selector: selector, Template: t})
	// The Service, when kubernetes.service.ports lists a port: no ports, no
	// Service. The one unnamed entry a single-port Service may have is named
	// management, as the Service was always written.
	if k.HasService() {
		if len(ports) == 1 && ports[0].Name == "" {
			ports[0].Name = "management"
		}
		docs = append(docs, kubernetes.Service{Meta: at(name), Type: set.Service.Type, Selector: selector, Ports: ports})
	}
	return kubernetes.Manifest{Owner: owner, Docs: docs}, nil
}

// podTemplate is the Deployment's pod: the connector container (the set's
// Spec, renamed spec.ConnectorContainerName, with the tool's labels,
// environment, management port, secrets, configs and readiness probe), the
// libs-download init container, the placement, the volumes and mounts, and the
// liveness probe. Identity is stated, never inherited: the pod carries
// securityContext.runAsUser and fsGroup (pod), the container
// containerSecurity.runAsUser and runAsGroup, and the image declares no USER.
// fsGroup is what lets the container's uid read the config files, credentials
// and stores (mounted 0400 and root-owned; given an fsGroup the kubelet hands
// each file to that group as 0440) and lets the init container write the libs
// volume.
func podTemplate(in Input, s workload.Spec, pod workload.RunAs, owner workload.Identity, credRef, cfgName string,
	configs []workload.Config) (kubernetes.Template, error) {
	k := in.Kube
	mgmt := ManagementPort(in)
	port := strconv.Itoa(mgmt)
	mqTLS := in.Instance.Model != nil && in.Instance.Model.MQTLS
	s.Name = spec.ConnectorContainerName
	s.Identity = owner
	// active_standby gets no role label: which pod is currently active is only
	// knowable at runtime from the actuator, which is exactly what the status
	// script (in the config Secret) execs to answer.
	s.Labels = spec.LeaderLabels(leaderMode(in.Defaults))
	s.Env = spec.ContainerEnv(k.Name, mqTLS, in.Instance.JavaOptions, in.Syslog)
	s.Ports = []workload.Port{{Host: port, Container: port, Name: "management"}}
	s.Secrets = secretList(in, credRef)
	s.Configs = configs
	// The script is mounted from the config Secret and never executable, so it is
	// passed to a shell rather than run directly.
	s.Health = &workload.Health{
		Test:     []string{statusscript.HealthShell, statusscript.ContainerPath, statusscript.HealthArg},
		Interval: readinessPeriod,
		Timeout:  readinessTimeout,
		Retries:  readinessFailureThreshold,
	}

	place := kubernetes.Placement{
		NodeSelector: k.Placement.NodeSelector,
		Tolerations:  tolerations(k.Placement.Tolerations),
		RunAs:        pod,
	}
	// The kubelet, not the connector, consumes this -- it is how the image is
	// pulled at all from a registry that needs credentials. Written for a
	// created and an existing Secret alike; only rendering the Secret differs.
	if ip := in.ImagePull; ip != nil && ip.Name != "" {
		place.ImagePullSecrets = []string{ip.Name}
	}
	aff, err := affinity(k.Placement.Spread, &k.Placement.Affinity, k.Name)
	if err != nil {
		return kubernetes.Template{}, err
	}
	place.Affinity = aff

	var inits []kubernetes.Init
	var mounts []kubernetes.VolumeMount
	if lb := k.Libs; lb != nil {
		place.Volumes = append(place.Volumes, kubernetes.Volume{Name: volumeLibs, Claim: libsClaim(k)})
		mounts = append(mounts, kubernetes.VolumeMount{Volume: volumeLibs, Path: spec.DefaultLibsMountPath})
		if d := lb.Download; d != nil {
			dl, err := libsDownload(d, s.RunAs)
			if err != nil {
				return kubernetes.Template{}, err
			}
			inits = append(inits, dl)
		}
	}
	if s.Root == workload.RootReadOnly {
		place.Volumes = append(place.Volumes, kubernetes.Volume{Name: volumeTmp})
		mounts = append(mounts, kubernetes.VolumeMount{Volume: volumeTmp, Path: TmpDir, Writable: true})
	}
	live := &kubernetes.TCPProbe{Port: mgmt, InitialDelaySeconds: livenessInitialDelaySeconds, PeriodSeconds: livenessPeriodSeconds}
	return kubernetes.Template{
		Spec:                         s,
		Init:                         inits,
		ConfigSecret:                 cfgName,
		ConfigVolume:                 volumeConfig,
		Placement:                    place,
		Liveness:                     live,
		ReadinessInitialDelaySeconds: readinessInitialDelaySeconds,
		Mounts:                       mounts,
	}, nil
}

// configList is the config Secret's configs, each mounted by subPath: the
// application.yml, the shared logback-spring.xml when syslog is configured,
// and the status script under the key status (always present, so the operator
// can exec it inside the container regardless of leader-election mode).
func configList(in Input) []workload.Config {
	out := []workload.Config{{Name: "application.yml", Target: statusscript.ConfigPath, Content: in.Instance.AppYAML}}
	if in.Syslog != nil {
		out = append(out, workload.Config{Name: logback.FileName, Target: logback.ContainerPath,
			Content: logback.XML(in.Syslog.Protocol)})
	}
	return append(out, workload.Config{Name: "status", Target: statusscript.ContainerPath, Key: "status",
		Content: in.Instance.StatusScript})
}

// secretList is the files the pod mounts from Secrets, one projected item per
// key: every credential of the config from the credentials Secret, mounted at
// SecretsMountPath/<stable name> where the connector's configtree import reads
// it as a property -- never injected as environment variables, where any child
// process or crash dump would see them -- then every selected store
// (storeSources), each at tls.MountPath(<store>). Listing each key makes a key
// a Secret lacks stop the pod at mount rather than the connector later.
func secretList(in Input, credRef string) []workload.Secret {
	var out []workload.Secret
	if m := in.Instance.Model; credRef != "" && m != nil {
		for _, r := range m.Secrets {
			out = append(out, workload.Secret{Name: credRef, Target: SecretsMountPath + "/" + r.Stable, Key: r.Stable,
				Volume: volumeSecrets})
		}
	}
	for _, src := range storeSources(in) {
		for _, it := range src.items {
			out = append(out, workload.Secret{Name: src.secret, Target: tls.MountPath(it.path), Key: it.key,
				Volume: volumeStores})
		}
	}
	return out
}

// tolerations converts the pod's tolerations field for field; nil when there
// are none.
func tolerations(in []spec.Toleration) []kubernetes.Toleration {
	var out []kubernetes.Toleration
	for _, t := range in {
		out = append(out, kubernetes.Toleration{Key: t.Key, Value: t.Value, Operator: t.Operator, Effect: t.Effect,
			Seconds: t.TolerationSeconds})
	}
	return out
}

// libsClaim is the claim the libs volume mounts: an existing one, the one the
// tool creates, or the download's own; "" is an emptyDir.
func libsClaim(k *spec.Kubernetes) string {
	lb := k.Libs
	switch {
	case lb.PVC != nil && lb.PVC.Existing != "":
		return lb.PVC.Existing
	case lb.PVC != nil && lb.PVC.Create != nil:
		return k.LibsPVCName()
	case lb.Download != nil:
		return lb.Download.PVC
	}
	return ""
}

// libsDownload is the init container that downloads the libs jars into the
// libs volume before the connector starts: the download image, one wget per
// URL, a read-only root and the connector's own container identity, writing
// only to the volume. It needs no capability.
func libsDownload(d *spec.LibsDownload, runAs workload.RunAs) (kubernetes.Init, error) {
	img, err := d.ImageRef().Workload(keyDownloadImage)
	if err != nil {
		return kubernetes.Init{}, err
	}
	cmds := make([]string, 0, len(d.URLs))
	for _, u := range d.URLs {
		cmds = append(cmds, "wget -O '/libs/"+spec.BaseName(u)+"' '"+u+"'")
	}
	return kubernetes.Init{
		Spec:    workload.Spec{Name: libsDownloadName, Image: img, Root: workload.RootReadOnly, RunAs: runAs},
		Command: []string{"sh", "-c", strings.Join(cmds, " && ")},
		Mounts:  []kubernetes.VolumeMount{{Volume: volumeLibs, Path: "/libs", Writable: true}},
	}, nil
}

// affinity is the pod's affinity: the operator's verbatim
// kubernetes.placement.affinity block in its own order, then the anti-affinity
// spread asks for -- the replicas kept off one node by kubernetes.io/hostname,
// matched on the Deployment's own app label. Validate refuses a
// podAntiAffinity in both. Nil when there is neither.
func affinity(spread string, aff *yaml.Node, app string) (writer.Node, error) {
	var es []writer.Entry
	if aff != nil && aff.Kind == yaml.MappingNode && len(aff.Content) > 0 {
		user, err := yamlEntries(aff, false)
		if err != nil {
			return nil, fmt.Errorf("kubernetes.placement.affinity: %w", err)
		}
		es = user
	}
	term := []writer.Entry{
		writer.KV("topologyKey", writer.Str("kubernetes.io/hostname")),
		writer.KV("labelSelector", writer.Map(writer.KV("matchLabels", writer.Map(writer.DataKV("app", writer.Str(app)))))),
	}
	switch spread {
	case spec.SpreadPreferred:
		es = append(es, writer.KV("podAntiAffinity", writer.Map(writer.KV("preferredDuringSchedulingIgnoredDuringExecution",
			writer.Seq(writer.Map(writer.KV("weight", writer.Int(100)), writer.KV("podAffinityTerm", writer.Map(term...))))))))
	case spec.SpreadRequired:
		es = append(es, writer.KV("podAntiAffinity", writer.Map(writer.KV("requiredDuringSchedulingIgnoredDuringExecution",
			writer.Seq(writer.Map(term...))))))
	}
	if len(es) == 0 {
		return nil, nil
	}
	return writer.Map(es...), nil
}

// yamlEntries converts the entries of a YAML mapping to the module's writer
// tree. A key is written bare when it is a plain word (plainKey) and quoted as
// data otherwise; the keys of a matchLabels map are label keys, data always
// (data). No message holds a key or a value.
func yamlEntries(n *yaml.Node, data bool) ([]writer.Entry, error) {
	var es []writer.Entry
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Kind != yaml.ScalarNode {
			return nil, errors.New("a key is not plain text: write every key as text")
		}
		val, err := yamlValue(v, k.Value == "matchLabels")
		if err != nil {
			return nil, err
		}
		if data || !plainKey(k.Value) {
			es = append(es, writer.DataKV(k.Value, val))
		} else {
			es = append(es, writer.KV(k.Value, val))
		}
	}
	return es, nil
}

// yamlValue converts one YAML node: a mapping, a list, or a scalar written as
// an integer, a boolean or a string by its tag. An empty value is refused, as
// it would be null.
func yamlValue(n *yaml.Node, data bool) (writer.Node, error) {
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	switch n.Kind {
	case yaml.MappingNode:
		if len(n.Content) == 0 {
			return writer.EmptyMap(), nil
		}
		es, err := yamlEntries(n, data)
		if err != nil {
			return nil, err
		}
		return writer.Map(es...), nil
	case yaml.SequenceNode:
		items := make([]writer.Node, len(n.Content))
		for i, c := range n.Content {
			v, err := yamlValue(c, false)
			if err != nil {
				return nil, err
			}
			items[i] = v
		}
		return writer.Seq(items...), nil
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!int":
			if i, err := strconv.ParseInt(n.Value, 10, 64); err == nil {
				return writer.Int(i), nil
			}
		case "!!bool":
			if b, err := strconv.ParseBool(n.Value); err == nil {
				return writer.Bool(b), nil
			}
		case "!!null":
			return nil, errors.New("a value is empty: write every value of the block")
		}
		return writer.Str(n.Value), nil
	}
	return nil, errors.New("holds a node that is not a mapping, a list or a scalar: write the block out in full")
}

// plainKey reports whether key is written bare in a Kubernetes document: a
// letter, then letters and digits, and not a word a YAML reader takes for a
// boolean or null. Any other key is data, written quoted.
func plainKey(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !letter && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	switch strings.ToLower(key) {
	case "true", "false", "yes", "no", "on", "off", "y", "n", "null":
		return false
	}
	return true
}

// Refs is the manifest remove pipes to `kubectl delete -f -
// --ignore-not-found`, written by the module (kubernetes.Manifest.Refs): each
// of objects by kind and name alone, in namespace, in the order given
// (gen.KubernetesRemoveSet derives them from the keys the env file states, in
// delete order), with the libs PersistentVolume pv, which has no namespace,
// right after its claim when pv is not "". Nothing else of an object is
// written -- delete needs nothing else -- so remove resolves no credential and
// opens no store, and an object never built is simply not found. It carries no
// Namespace document: deleting one cascades to everything inside it, including
// workloads this tool never deployed, so remove settles the namespace on its
// own, separately confirmed. A kind the set never holds is an error.
func Refs(namespace string, objects []nsgate.Object, pv string) (string, error) {
	var docs []kubernetes.Doc
	for _, o := range objects {
		d, err := nameOnly(o.Kind, kubernetes.Meta{Name: o.Name, Namespace: namespace})
		if err != nil {
			return "", err
		}
		docs = append(docs, d)
		if o.Kind == "PersistentVolumeClaim" && pv != "" {
			docs = append(docs, kubernetes.PersistentVolume{Meta: kubernetes.Meta{Name: pv}})
		}
	}
	// The module writes a remove in the reverse of the order a deploy applies,
	// and these are in delete order already, so they go in reversed.
	slices.Reverse(docs)
	out, err := kubernetes.Manifest{Docs: docs}.Refs()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// nameOnly is the document of one kind a remove names: its metadata alone.
func nameOnly(kind string, m kubernetes.Meta) (kubernetes.Doc, error) {
	switch kind {
	case "Deployment":
		return kubernetes.Deployment{Meta: m}, nil
	case "Service":
		return kubernetes.Service{Meta: m}, nil
	case "Secret":
		return kubernetes.Secret{Meta: m}, nil
	case "PersistentVolumeClaim":
		return kubernetes.PersistentVolumeClaim{Meta: m}, nil
	}
	return nil, fmt.Errorf("remove: %s is not a kind this tool deploys, so it has no document to delete", kind)
}

// credentialsSecret is the credentials Secret the pod mounts, and whether the
// tool renders it: one the operator manages (secrets.credentials.existing) is
// never rendered and is mounted per key the config references; the tool's own
// is built, and mounted, only when the config references a credential
// (usesCredentials). The name is "" when the tool's own is not built.
func credentialsSecret(in Input) (name string, created bool) {
	name, own := in.Kube.CredentialsSecretName()
	if !own {
		return name, false
	}
	if usesCredentials(in) {
		return name, true
	}
	return "", false
}

// usesCredentials reports whether the config references a credential: the
// resolved values, or the model's credentials when none were resolved.
func usesCredentials(in Input) bool {
	return len(in.CredKVs) > 0 || (in.Instance.Model != nil && len(in.Instance.Model.Secrets) > 0)
}

// ManagementPort returns the effective management port from Defaults.
// kubernetes.service.ports plays no part: an entry's targetPort is not
// necessarily the management port.
func ManagementPort(in Input) int {
	return in.Defaults.EffectiveManagementPort()
}

// Written lists the namespaced objects Render writes for in, by kind and name: what
// the permission probes of a deploy (create) are asked about. It is spec's
// CreatedNames narrowed to what this render emits -- the Service only when
// service.ports lists a port, the stores Secret only when a store is carried in it
// and the image-pull Secret only when its pull secret is built -- so the probes and
// the objects written cannot drift. The libs PersistentVolume is cluster-scoped and
// not listed.
func Written(in Input) []nsgate.Object {
	storesName, _ := in.Kube.StoresSecretName()
	pullName, _ := in.Kube.ImagePullSecretName(in.Image)
	var out []nsgate.Object
	for _, o := range in.Kube.CreatedNames(in.Image, usesCredentials(in)) {
		switch {
		case o.Kind == "Service" && !in.Kube.HasService():
			continue
		case o.Kind != "Secret":
		case o.Name == storesName && len(in.Stores) == 0:
			continue
		case o.Name == pullName && (in.ImagePull == nil || !in.ImagePull.Build):
			continue
		}
		out = append(out, o)
	}
	return out
}
