// Package deploy renders the Kubernetes manifests for a consolidated connector:
// ConfigMap (embedding application.yml) + optional Secrets + Deployment +
// optional Service. It is pure: secret values and TLS store bytes are resolved
// by the caller (CLI from env/file) and passed in, so this package stays pure.
package deploy

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/hafio/go-deploy-utility/envblock"
	"github.com/hafio/go-deploy-utility/kube"
	"github.com/hafio/go-deploy-utility/kube/nsgate"
	"gopkg.in/yaml.v3"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/consolidate"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/logback"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/render"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusscript"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/tls"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/yamlwriter"
)

// SecretsMountPath is where the credentials Secret is mounted, one file per
// key. Named here because the manifest reads better for it; spec.SecretsMountPath
// is the definition, and it is shared with docker, podman and the configtree
// import so one application.yml resolves everywhere.
const SecretsMountPath = spec.SecretsMountPath

// KV is one resolved credential entry (plaintext; K8s base64-encodes stringData).
type KV struct{ Key, Val string }

// StoreFile is one resolved store entry for the stores Secret.
type StoreFile struct {
	Name   string // the store's tls.stores name, its key in the Secret
	Base64 string // base64 of the file bytes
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
// Name is set whenever the pod pulls with a Secret and always reaches the
// pod as an imagePullSecrets entry. DockerConfigJSON is the base64
// .dockerconfigjson payload and is non-empty only when the tool was asked to
// build the Secret itself -- referencing one the operator manages leaves it
// empty, so no Secret object is rendered and theirs is not overwritten.
type PullSecret struct {
	Name             string
	DockerConfigJSON string
}

// Instance is the connector: its ConfigMap + Deployment + Service.
type Instance struct {
	Name         string             // deployment name
	Image        string             // the reference to pull, from the top-level image: block
	Timezone     string             // container TZ, from the top-level timezone: key
	AppYAML      string             // the rendered application.yml (trailing newline)
	StatusScript string             // the rendered status script the operator execs inside the container
	Model        *consolidate.Model // the consolidated model (drives MQTLS etc.)

	// JavaOptions is the top-level javaOptions: block, nil when absent. It is
	// merged with Model.MQTLS by spec.JavaEnv, as on every platform.
	JavaOptions *spec.JavaOptions
	// ExtraHosts is the top-level extraHosts: list, nil when absent. It
	// becomes the pod's hostAliases.
	ExtraHosts []spec.ExtraHost
	// RunAs is the identity the pod runs as, from kubernetes.containerSecurity
	// (spec.Kubernetes.RunAsID). Its zero value is root, so the caller always
	// sets it.
	RunAs spec.RunAsID
}

// Input is everything needed to render the manifests.
type Input struct {
	Kube *spec.Kubernetes
	// Image is the top-level image: block, whose registry account decides
	// whether the tool builds the image-pull Secret (spec.Kubernetes.
	// ImagePullSecretName). Nil when absent.
	Image    *spec.Image
	Defaults *spec.Defaults
	// Syslog is the top-level logging.syslog block, nil when absent. It arrives
	// as its own field rather than being read off Kube because it is no longer a
	// kubernetes key: the same value drives the docker and podman renderers.
	Syslog *spec.Syslog
	// OmitNamespace drops the Namespace document, for a deploy that settles the
	// namespace on its own: created only when it is absent, and only when this
	// identity may, which a Namespace in the apply would ask of it every time.
	// `generate kubernetes` leaves it false, so a manifest applied by hand still
	// creates the namespace it needs.
	OmitNamespace bool
	CredKVs       []KV // resolved credential values (only when the tool builds the credentials Secret)
	// Stores are the bytes of the tool's stores Secret, base64: every selected
	// store not kept in an operator's Secret, an existing one's PKCS12 read, a
	// created one built. Empty renders no stores Secret.
	Stores    []StoreFile
	ImagePull *PullSecret // nil when the pod pulls with no Secret
	Instance  Instance
}

// yw is the indentation-aware line writer used by every renderer here.
type yw = yamlwriter.Writer

// renderTolerations writes the pod's tolerations, each field only when set;
// a key or value YAML would read as anything but a string is quoted.
func renderTolerations(w *yw, tols []spec.Toleration) {
	if len(tols) == 0 {
		return
	}
	w.Line(6, "tolerations:")
	for _, t := range tols {
		first := true
		field := func(k, v string) {
			if first {
				w.Line(8, "- "+k+": "+v)
				first = false
				return
			}
			w.Line(10, k+": "+v)
		}
		if t.Key != "" {
			field("key", consolidate.QuoteScalar(t.Key))
		}
		if t.Operator != "" {
			field("operator", t.Operator)
		}
		if t.Value != "" {
			field("value", consolidate.QuoteScalar(t.Value))
		}
		if t.Effect != "" {
			field("effect", t.Effect)
		}
		if t.TolerationSeconds != nil {
			field("tolerationSeconds", strconv.FormatInt(*t.TolerationSeconds, 10))
		}
		if first {
			w.Line(8, "- {}")
		}
	}
}

// renderAffinity writes the pod's affinity: the operator's verbatim
// kubernetes.placement.affinity block in its own order, then the
// anti-affinity spread asks for -- the replicas kept off one node by
// kubernetes.io/hostname, matched on the Deployment's own app label. Validate
// refuses a podAntiAffinity in both.
func renderAffinity(w *yw, spread string, aff *yaml.Node, app string) {
	hasSpread := spread == spec.SpreadPreferred || spread == spec.SpreadRequired
	hasAff := aff != nil && aff.Kind == yaml.MappingNode && len(aff.Content) > 0
	if !hasSpread && !hasAff {
		return
	}
	w.Line(6, "affinity:")
	if hasAff {
		render.Node(w, 8, aff)
	}
	switch spread {
	case spec.SpreadPreferred:
		w.Line(8, "podAntiAffinity:")
		w.Line(10, "preferredDuringSchedulingIgnoredDuringExecution:")
		w.Line(12, "- weight: 100")
		w.Line(14, "podAffinityTerm:")
		w.Line(16, "topologyKey: kubernetes.io/hostname")
		w.Line(16, "labelSelector:")
		w.Line(18, "matchLabels:")
		w.Line(20, "app: "+app)
	case spec.SpreadRequired:
		w.Line(8, "podAntiAffinity:")
		w.Line(10, "requiredDuringSchedulingIgnoredDuringExecution:")
		w.Line(12, "- topologyKey: kubernetes.io/hostname")
		w.Line(14, "labelSelector:")
		w.Line(16, "matchLabels:")
		w.Line(18, "app: "+app)
	}
}

// renderPodSecurity writes the pod's securityContext. Identity is stated,
// never inherited: the image declares no USER, so without runAsUser the
// connector runs as root. fsGroup is the runAs gid, which is what lets that
// uid read the credentials Secret (mounted 0400 and root-owned; given an
// fsGroup the kubelet hands each file to that group as 0440) and lets the
// libs-download init container write the libs PVC. runAsNonRoot makes the
// kubelet refuse to start the pod as root should the ids ever say otherwise.
// An id pair of default leaves every id to the image -- or, on OpenShift, to the SCC --
// and keeps only the seccomp profile, which applies to every container.
func renderPodSecurity(w *yw, ra spec.RunAsID) {
	w.Line(6, "securityContext:")
	if !ra.Image {
		w.Line(8, "runAsUser: "+strconv.Itoa(ra.UID))
		w.Line(8, "runAsGroup: "+strconv.Itoa(ra.GID))
		w.Line(8, "fsGroup: "+strconv.Itoa(ra.GID))
		if ra.UID != 0 {
			w.Line(8, "runAsNonRoot: true")
		}
	}
	w.Line(8, "seccompProfile:")
	w.Line(10, "type: RuntimeDefault")
}

// renderContainerSecurity writes one container's securityContext at indent:
// no privilege escalation, not privileged, every capability dropped. The
// connector binds an unprivileged port and the download init container only
// writes into its volume, so neither needs a capability.
func renderContainerSecurity(w *yw, indent int) {
	w.Line(indent, "securityContext:")
	w.Line(indent+2, "allowPrivilegeEscalation: false")
	w.Line(indent+2, "privileged: false")
	w.Line(indent+2, "capabilities:")
	w.Line(indent+4, "drop:")
	w.Line(indent+6, "- ALL")
}

var intOnly = regexp.MustCompile(`^[0-9]+$`)

// quoteRes quotes a resource quantity only when it is a bare integer (so cpu "1"
// stays a string while 250m / 512Mi / 1Gi remain unquoted).
func quoteRes(v string) string {
	if intOnly.MatchString(v) {
		return `"` + v + `"`
	}
	return v
}

// envValueQuote renders an operator-supplied container env value as a
// double-quoted YAML scalar. Backslashes and quotes are escaped for YAML, and
// every '$' is doubled because kubernetes expands $(VAR) references to the
// container's other variables inside env values and reads $$ back as a single
// '$'. validate rejects all three characters in the values routed here, so
// this is the render-side half of that pair, not the only defence.
func envValueQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", "$$").Replace(s) + `"`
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

// Render produces the full multi-doc manifest set, in the order Namespace,
// ConfigMap, Secrets, libs PV/PVC, Deployment, Service. The Namespace document is
// kube.NamespaceManifest's, the same text a deploy applies when it creates the
// namespace on its own. It refuses a namespace that is not a DNS-1123 label, the
// only error here, which validate has already reported for any input gen builds.
func Render(in Input) (string, error) {
	ns := in.Kube.Namespace

	// Secret references / emission flags. A created Secret is named after
	// kubernetes.name, never after a key in env.yaml, so two instances in one
	// namespace cannot render -- and later delete -- the same object.
	credRef, emitCred := credentialsSecret(in)
	storeRef, _ := in.Kube.StoresSecretName()
	emitStores := len(in.Stores) > 0
	hasStores := in.Instance.Model != nil && len(in.Instance.Model.Stores) > 0
	mgmtPort := ManagementPort(in)

	// Each document is rendered into its own buffer rather than appended to one
	// stream; the writer below is rebound per document.
	var docs []string
	var w *yw
	sep := func() {
		if w != nil {
			docs = append(docs, w.String())
		}
		w = &yw{}
	}
	flush := func() {
		if w != nil {
			docs = append(docs, w.String())
		}
	}

	// 0. Namespace: emitted first so the objects below land in a namespace that
	// exists in the same apply (applying it when it already exists is a no-op).
	// Omitted when the caller creates the namespace itself (Input.OmitNamespace).
	if !in.OmitNamespace {
		doc, err := kube.NamespaceManifest(ns)
		if err != nil {
			return "", err
		}
		sep()
		w.Raw(string(doc))
	}

	// 1. ConfigMap.
	sep()
	renderConfigMap(w, in.Instance.Name+"-config", ns, in.Instance.AppYAML, in.Instance.StatusScript, in.Syslog)

	// 2. credentials Secret (stringData).
	if emitCred {
		sep()
		w.Line(0, "apiVersion: v1")
		w.Line(0, "kind: Secret")
		w.Line(0, "metadata:")
		w.Line(2, "name: "+credRef)
		w.Line(2, "namespace: "+ns)
		w.Line(0, "type: Opaque")
		w.Line(0, "stringData:")
		for _, kv := range in.CredKVs {
			w.Line(2, kv.Key+": "+strconv.Quote(kv.Val))
		}
	}

	// 3. stores Secret (base64 data): the selected stores the tool holds.
	if emitStores {
		sep()
		w.Line(0, "apiVersion: v1")
		w.Line(0, "kind: Secret")
		w.Line(0, "metadata:")
		w.Line(2, "name: "+storeRef)
		w.Line(2, "namespace: "+ns)
		w.Line(0, "type: Opaque")
		w.Line(0, "data:")
		for _, sf := range in.Stores {
			w.Line(2, sf.Name+": "+sf.Base64)
		}
	}

	// 3c. image-pull Secret, only when the tool was asked to build one. A
	// reference-only block renders no Secret here, so a Secret the operator
	// created and manages is never overwritten by an apply.
	if ip := in.ImagePull; ip != nil && ip.DockerConfigJSON != "" {
		sep()
		w.Line(0, "apiVersion: v1")
		w.Line(0, "kind: Secret")
		w.Line(0, "metadata:")
		w.Line(2, "name: "+ip.Name)
		w.Line(2, "namespace: "+ns)
		w.Line(0, "type: kubernetes.io/dockerconfigjson")
		w.Line(0, "data:")
		w.Line(2, ".dockerconfigjson: "+ip.DockerConfigJSON)
	}

	// 3b. libs PV + PVC (only for libs.pvc.create; PV is cluster-scoped).
	// Each instance gets its own claim, named after kubernetes.name: a claim two
	// instances shared would hang remove of either one on
	// kubernetes.io/pvc-protection while the other's pod still mounted it.
	if claim := in.Kube.LibsPVCName(); claim != "" {
		c := in.Kube.Libs.PVC.Create
		sep()
		w.Line(0, "apiVersion: v1")
		w.Line(0, "kind: PersistentVolume")
		w.Line(0, "metadata:")
		w.Line(2, "name: "+spec.LibsPVName(ns, claim))
		w.Line(0, "spec:")
		// Stated rather than left to the default, which is the same value: a
		// Retain PV outlives its claim and comes back as Released, which never
		// rebinds, so the operator reading this manifest should not have to know
		// the default to see that.
		w.Line(2, "persistentVolumeReclaimPolicy: Retain")
		w.Line(2, "capacity:")
		w.Line(4, "storage: "+c.Storage)
		w.Line(2, "accessModes:")
		w.Line(4, "- ReadWriteMany")
		w.Line(2, "nfs:")
		w.Line(4, "server: "+c.NFS.Server)
		w.Line(4, "path: "+c.NFS.Path)
		w.Line(4, "readOnly: true")
		sep()
		w.Line(0, "apiVersion: v1")
		w.Line(0, "kind: PersistentVolumeClaim")
		w.Line(0, "metadata:")
		w.Line(2, "name: "+claim)
		w.Line(2, "namespace: "+ns)
		w.Line(0, "spec:")
		w.Line(2, `storageClassName: ""`)
		w.Line(2, "volumeName: "+spec.LibsPVName(ns, claim))
		w.Line(2, "accessModes:")
		w.Line(4, "- ReadWriteMany")
		w.Line(2, "resources:")
		w.Line(4, "requests:")
		w.Line(6, "storage: "+c.Storage)
	}

	// 4. Deployment.
	sep()
	renderDeployment(w, in, in.Instance, ns, credRef, hasStores, mgmtPort)

	// 5. Service, when kubernetes.service.ports lists a port: no ports, no
	// Service.
	if in.Kube.HasService() {
		sep()
		renderService(w, in.Instance.Name, ns, in.Kube.Service.Ports)
	}
	flush()
	return strings.Join(docs, "---\n"), nil
}

// Teardown is the manifest remove pipes to `kubectl delete -f -
// --ignore-not-found`: each of objects by kind and name alone, in namespace, in
// the order given (gen.KubernetesRemoveSet derives them from the keys the env
// file states, in delete order), with the libs PersistentVolume pv, which has no
// namespace, right after its claim when pv is not "". Nothing else of an object
// is written -- delete needs nothing else -- so remove resolves no credential
// and opens no store, and an object never built is simply not found. It carries
// no Namespace document: deleting one cascades to everything inside it,
// including workloads this tool never deployed, so remove settles the
// namespace on its own, separately confirmed.
func Teardown(namespace string, objects []nsgate.Object, pv string) string {
	var docs []string
	add := func(kind, name, ns string) {
		w := &yw{}
		nameOnly(w, kind, name, ns)
		docs = append(docs, w.String())
	}
	for _, o := range objects {
		add(o.Kind, o.Name, namespace)
		if o.Kind == "PersistentVolumeClaim" && pv != "" {
			add("PersistentVolume", pv, "")
		}
	}
	return strings.Join(docs, "---\n")
}

// credentialsSecret is the credentials Secret the pod mounts, and whether the
// tool renders it: one the operator manages (secrets.credentials.existing) is
// mounted whatever the config holds; the tool's own is built, and mounted, only
// when the config references a credential (usesCredentials). The name is "" when
// nothing is mounted.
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

// nameOnly emits an object by kind and name alone: what Teardown hands
// `kubectl delete`, which needs nothing else, so remove never resolves the
// values a Secret holds. ns is left out when empty: a PersistentVolume has
// none.
func nameOnly(w *yw, kind, name, ns string) {
	api := "v1"
	if kind == "Deployment" {
		api = "apps/v1"
	}
	w.Line(0, "apiVersion: "+api)
	w.Line(0, "kind: "+kind)
	w.Line(0, "metadata:")
	w.Line(2, "name: "+name)
	if ns != "" {
		w.Line(2, "namespace: "+ns)
	}
}

// renderConfigMap emits the ConfigMap embedding the application.yml, the
// status script (always present, so the operator can exec it inside the
// container regardless of leader-election mode) and, when syslog is
// configured, the shared logback-spring.xml.
func renderConfigMap(w *yw, cmName, ns, appYAML, statusScript string, sys *spec.Syslog) {
	w.Line(0, "apiVersion: v1")
	w.Line(0, "kind: ConfigMap")
	w.Line(0, "metadata:")
	w.Line(2, "name: "+cmName)
	w.Line(2, "namespace: "+ns)
	w.Line(0, "data:")
	w.Line(2, "application.yml: |")
	for _, ln := range yamlwriter.SplitLines(appYAML) {
		if ln == "" {
			w.Raw("\n")
		} else {
			w.Line(4, ln)
		}
	}
	if sys != nil {
		w.Line(2, logback.FileName+": |")
		for _, ln := range yamlwriter.SplitLines(logback.XML(sys.Protocol)) {
			if ln == "" {
				w.Raw("\n")
			} else {
				w.Line(4, ln)
			}
		}
	}
	w.Line(2, "status: |")
	for _, ln := range yamlwriter.SplitLines(statusScript) {
		if ln == "" {
			w.Raw("\n")
		} else {
			w.Line(4, ln)
		}
	}
}

func renderDeployment(w *yw, in Input, inst Instance, ns, credRef string, hasStores bool, mgmtPort int) {
	k := in.Kube
	name := inst.Name
	cmName := inst.Name + "-config"
	w.Line(0, "apiVersion: apps/v1")
	w.Line(0, "kind: Deployment")
	w.Line(0, "metadata:")
	w.Line(2, "name: "+name)
	w.Line(2, "namespace: "+ns)
	w.Line(0, "spec:")
	w.Line(2, "replicas: "+strconv.Itoa(k.ReplicaCount()))
	w.Line(2, "selector:")
	w.Line(4, "matchLabels:")
	// app only: a selector must be immutable for the life of the Deployment, and
	// the role label below changes with the actuator-reported leader, not with
	// anything the selector could pin.
	w.Line(6, "app: "+name)
	w.Line(2, "template:")
	w.Line(4, "metadata:")
	w.Line(6, "labels:")
	w.Line(8, "app: "+name)
	mode := leaderMode(in.Defaults)
	w.Line(8, spec.LabelModeKey+": "+mode)
	// active_standby gets no role label: which pod is currently active is only
	// knowable at runtime from the actuator, which is exactly what the status
	// script (rendered into the ConfigMap above) execs to answer. standalone
	// and active_active are both statically "active" -- there is no standby to
	// distinguish from.
	if mode == spec.LeaderStandalone || mode == spec.LeaderActiveActive {
		w.Line(8, spec.LabelRoleKey+": "+spec.LabelRoleActive)
	}
	w.Line(4, "spec:")
	// The connector never calls the Kubernetes API, and an automounted service
	// account token would land under a /run/secrets tree the configtree import
	// also reads -- turning the token into stray connector properties.
	w.Line(6, "automountServiceAccountToken: false")
	// The kubelet, not the connector, consumes this -- it is how the image is
	// pulled at all from a registry that needs credentials. Emitted for a
	// created and an existing Secret alike; only rendering the Secret differs.
	if ip := in.ImagePull; ip != nil && ip.Name != "" {
		w.Line(6, "imagePullSecrets:")
		w.Line(8, "- name: "+ip.Name)
	}
	// Static /etc/hosts entries, in the shape the pod spec takes them. Validated
	// before it gets here (an IP literal and DNS-1123 names), so the values need
	// only the quoting a YAML scalar wants. host-gateway is docker and podman
	// only (validate refuses it, every other command leaves it out without a
	// word), so it is skipped here, and a list holding nothing else writes no
	// block.
	var aliases []spec.ExtraHost
	for _, h := range inst.ExtraHosts {
		if h.IP != spec.HostGateway {
			aliases = append(aliases, h)
		}
	}
	if len(aliases) > 0 {
		w.Line(6, "hostAliases:")
		for _, h := range aliases {
			w.Line(8, `- ip: "`+h.IP+`"`)
			w.Line(10, "hostnames:")
			for _, name := range h.Hostnames {
				w.Line(12, `- "`+name+`"`)
			}
		}
	}
	// The labels a node must carry to run the pod. Keys are sorted so an
	// unchanged selector renders the same manifest on every run, and a key or
	// value YAML would read as a boolean or number ("true", "2") is quoted, so
	// the API gets the string a label is.
	if sel := k.Placement.NodeSelector; len(sel) > 0 {
		keys := make([]string, 0, len(sel))
		for k := range sel {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		w.Line(6, "nodeSelector:")
		for _, k := range keys {
			w.Line(8, consolidate.QuoteScalar(k)+": "+consolidate.QuoteScalar(sel[k]))
		}
	}
	renderTolerations(w, k.Placement.Tolerations)
	renderAffinity(w, k.Placement.Spread, &k.Placement.Affinity, name)
	renderPodSecurity(w, inst.RunAs)
	lb := in.Kube.Libs
	if lb != nil && lb.Download != nil {
		d := lb.Download
		cmds := make([]string, 0, len(d.URLs))
		for _, u := range d.URLs {
			cmds = append(cmds, "wget -O '/libs/"+spec.BaseName(u)+"' '"+u+"'")
		}
		w.Line(6, "initContainers:")
		w.Line(8, "- name: libs-download")
		w.Line(10, "image: "+d.ImageText())
		w.Line(10, `command: ["sh", "-c", `+strconv.Quote(strings.Join(cmds, " && "))+`]`)
		w.Line(10, "volumeMounts:")
		w.Line(12, "- name: libs")
		w.Line(14, "mountPath: /libs")
		renderContainerSecurity(w, 10)
	}
	w.Line(6, "containers:")
	w.Line(8, "- name: "+spec.ConnectorContainerName)
	w.Line(10, "image: "+inst.Image)
	renderContainerSecurity(w, 10)
	w.Line(10, "ports:")
	w.Line(12, "- name: management")
	w.Line(14, "containerPort: "+strconv.Itoa(mgmtPort))
	// env: guarded as a whole, because every entry under it is optional now that
	// the timezone is a top-level key rather than a required per-platform one --
	// an unguarded "env:" with nothing beneath it is a null, not an empty list.
	sys := in.Syslog
	tool, jdk := spec.JavaEnv(inst.Model.MQTLS, inst.JavaOptions)
	if inst.Timezone != "" || tool != "" || jdk != "" || sys != nil {
		w.Line(10, "env:")
	}
	if inst.Timezone != "" {
		w.Line(12, "- name: TZ")
		w.Line(14, "value: "+inst.Timezone)
	}
	if tool != "" {
		w.Line(12, "- name: JAVA_TOOL_OPTIONS")
		w.Line(14, "value: "+envValueQuote(tool))
	}
	if jdk != "" {
		w.Line(12, "- name: JDK_JAVA_OPTIONS")
		w.Line(14, "value: "+envValueQuote(jdk))
	}
	if sys != nil {
		w.Line(12, "- name: LOGGING_SYSLOG_APPNAME")
		w.Line(14, "value: "+name)
		w.Line(12, "- name: LOGGING_SYSLOG_HOST")
		w.Line(14, "value: "+sys.Host)
		w.Line(12, "- name: LOGGING_SYSLOG_PORT")
		w.Line(14, `value: "`+strconv.Itoa(sys.Port)+`"`)
	}
	// volumeMounts
	w.Line(10, "volumeMounts:")
	if credRef != "" {
		// Credentials are mounted as one file per key, which the connector reads
		// through its configtree import -- never injected as environment
		// variables, where any child process or crash dump would see them.
		w.Line(12, "- name: secrets")
		w.Line(14, "mountPath: "+SecretsMountPath)
		w.Line(14, "readOnly: true")
	}
	w.Line(12, "- name: config")
	w.Line(14, "mountPath: /app/external/spring/config/application.yml")
	w.Line(14, "subPath: application.yml")
	w.Line(14, "readOnly: true")
	if in.Syslog != nil {
		w.Line(12, "- name: config")
		w.Line(14, "mountPath: "+logback.ContainerPath)
		w.Line(14, "subPath: "+logback.FileName)
		w.Line(14, "readOnly: true")
	}
	if hasStores {
		w.Line(12, "- name: stores")
		w.Line(14, "mountPath: "+tls.MountDir)
		w.Line(14, "readOnly: true")
	}
	if lb != nil {
		w.Line(12, "- name: libs")
		w.Line(14, "mountPath: /app/external/libs")
		w.Line(14, "readOnly: true")
	}
	// The status script is a sibling of the libs/spring/classpath mounts rather
	// than nested inside one, so no ordering between them matters any more. The
	// subPath is the ConfigMap key, which is unrelated to the container path.
	w.Line(12, "- name: config")
	w.Line(14, "mountPath: "+statusscript.ContainerPath)
	w.Line(14, "subPath: status")
	w.Line(14, "readOnly: true")
	// Liveness stays a tcpSocket probe: it decides whether kubelet restarts the
	// container, and a connector whose downstream is slow or flapping must not
	// be restarted for it -- "the actuator port answers" is the right bar.
	w.Line(10, "livenessProbe:")
	w.Line(12, "tcpSocket:")
	w.Line(14, "port: "+strconv.Itoa(mgmtPort))
	w.Line(12, "initialDelaySeconds: 30")
	w.Line(12, "periodSeconds: 15")
	// Readiness runs the same --health check the compose and quadlet artifacts
	// run, so READY means the connector reports itself UP rather than merely
	// that its port is open, and the verdict means the same thing on all three
	// platforms. The script is mounted just above, and is never executable, so
	// it is passed to a shell rather than run directly.
	//
	// The cadence stays the probe's own rather than the engine healthcheck
	// constants: readiness gates every rollout, and the engines' slower
	// interval would drag one out. timeoutSeconds has to be spelled out
	// because kubernetes defaults it to 1s, which an HTTP round trip plus a
	// shell will lose.
	w.Line(10, "readinessProbe:")
	w.Line(12, "exec:")
	w.Line(14, "command:")
	w.Line(16, "- "+statusscript.HealthShell)
	w.Line(16, "- "+statusscript.ContainerPath)
	w.Line(16, "- "+statusscript.HealthArg)
	w.Line(12, "initialDelaySeconds: 15")
	w.Line(12, "periodSeconds: 10")
	w.Line(12, "timeoutSeconds: 5")
	w.Line(12, "failureThreshold: 3")
	// resources
	renderResources(w, k.Resources)
	// volumes
	w.Line(6, "volumes:")
	w.Line(8, "- name: config")
	w.Line(10, "configMap:")
	w.Line(12, "name: "+cmName)
	if credRef != "" {
		w.Line(8, "- name: secrets")
		w.Line(10, "secret:")
		w.Line(12, "secretName: "+credRef)
		w.Line(12, "defaultMode: 0400")
	}
	// The stores: one projected volume over the tool's stores Secret and every
	// operator Secret a store names, each item mounted under the store's name.
	// defaultMode 0400 as the credentials volume: fsGroup (the runAs gid)
	// makes each file 0440 and readable by the connector.
	if hasStores {
		w.Line(8, "- name: stores")
		w.Line(10, "projected:")
		w.Line(12, "defaultMode: 0400")
		w.Line(12, "sources:")
		for _, src := range storeSources(in) {
			w.Line(14, "- secret:")
			w.Line(18, "name: "+src.secret)
			w.Line(18, "items:")
			for _, it := range src.items {
				w.Line(20, "- key: "+strconv.Quote(it.key))
				w.Line(22, "path: "+it.path)
			}
		}
	}
	if lb != nil {
		w.Line(8, "- name: libs")
		switch {
		case lb.PVC != nil && lb.PVC.Existing != "":
			w.Line(10, "persistentVolumeClaim:")
			w.Line(12, "claimName: "+lb.PVC.Existing)
		case lb.PVC != nil && lb.PVC.Create != nil:
			w.Line(10, "persistentVolumeClaim:")
			w.Line(12, "claimName: "+in.Kube.LibsPVCName())
		case lb.Download != nil && lb.Download.PVC != "":
			w.Line(10, "persistentVolumeClaim:")
			w.Line(12, "claimName: "+lb.Download.PVC)
		default:
			w.Line(10, "emptyDir: {}")
		}
	}
}

func renderResources(w *yw, r spec.KubeResources) {
	if r.CPU == "" && r.Memory == "" {
		return
	}
	w.Line(10, "resources:")
	// requests and limits are set identically (guaranteed QoS).
	for _, kind := range []string{"requests", "limits"} {
		w.Line(12, kind+":")
		if r.CPU != "" {
			w.Line(14, "cpu: "+quoteRes(r.CPU))
		}
		if r.Memory != "" {
			w.Line(14, "memory: "+quoteRes(r.Memory))
		}
	}
}

// renderService writes the Service with one entry per kubernetes.service.ports
// entry: its name, or management for the one unnamed entry a single-port
// Service may have, as the Service was always written; its port; and its
// targetPort, or the port when unset. The type and the protocol are checked now
// and written by the module's renderer (step 2 of the adoption round); until
// then Kubernetes reads the absent keys as ClusterIP and TCP.
func renderService(w *yw, name, ns string, ports []envblock.ServicePort) {
	w.Line(0, "apiVersion: v1")
	w.Line(0, "kind: Service")
	w.Line(0, "metadata:")
	w.Line(2, "name: "+name)
	w.Line(2, "namespace: "+ns)
	w.Line(0, "spec:")
	w.Line(2, "selector:")
	w.Line(4, "app: "+name)
	w.Line(2, "ports:")
	for _, p := range ports {
		portName := p.Name
		if portName == "" {
			portName = "management"
		}
		target := p.TargetPort
		if target == 0 {
			target = p.Port
		}
		w.Line(4, "- name: "+portName)
		w.Line(6, "port: "+strconv.Itoa(p.Port))
		w.Line(6, "targetPort: "+strconv.Itoa(target))
	}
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
		case o.Name == pullName && (in.ImagePull == nil || in.ImagePull.DockerConfigJSON == ""):
			continue
		}
		out = append(out, o)
	}
	return out
}
