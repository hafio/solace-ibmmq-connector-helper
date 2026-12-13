package spec

import (
	"reflect"
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/envblock"
	"github.com/hafio/go-deploy-utility/kube/nsgate"
	"gopkg.in/yaml.v3"
)

// parseKube decodes a kubernetes: section through ParseEnv, the path every
// command takes, with a fixed name and namespace so derived names are
// predictable. rest is the section's other keys, indented two spaces.
func parseKube(t *testing.T, rest string) *Kubernetes {
	t.Helper()
	e, err := ParseEnv([]byte("kubernetes:\n  name: solmq\n  namespace: ns\n" + rest))
	if err != nil {
		t.Fatalf("ParseEnv: %v", err)
	}
	return e.Kubernetes
}

// pullAccount is a top-level image stating a registry account, the material
// the image-pull Secret is built from.
func pullAccount() *Image {
	return &Image{Image: envblock.Image{ImageRef: envblock.ImageRef{Name: "team/connector", Tag: "1"}, User: "svc", PassEnv: "REG_PASS"}}
}

// TestApplyKubeDefaultsFillsMissing pins every kubernetes default ParseEnv
// fills: cli kubectl, one replica, the default ids in both identity pairs,
// readOnlyRootFilesystem true and the ClusterIP Service type -- the module's
// keys its check expects stated -- then the tool's own 1Gi libs storage and
// the busybox download image. Nothing else is filled.
func TestApplyKubeDefaultsFillsMissing(t *testing.T) {
	k := parseKube(t, `  libs:
    pvc:
      create:
        nfs:
          server: nfs1
          path: /libs
`)
	for _, c := range []struct{ key, got, want string }{
		{"cli", k.CLI, DefaultKubeCommand},
		{"securityContext.runAsUser", k.SecurityContext.RunAsUser, DefaultRunAsUID},
		{"securityContext.fsGroup", k.SecurityContext.FSGroup, DefaultRunAsGID},
		{"containerSecurity.runAsUser", k.ContainerSecurity.RunAsUser, DefaultRunAsUID},
		{"containerSecurity.runAsGroup", k.ContainerSecurity.RunAsGroup, DefaultRunAsGID},
		{"service.type", k.Service.Type, DefaultServiceType},
		{"libs.pvc.create.storage", k.Libs.PVC.Create.Storage, "1Gi"},
		{"imagePullPolicy", k.ImagePullPolicy, ""},
		{"contextFile", k.ContextFile, ""},
		{"context", k.Context, ""},
		{"placement.spread", k.Placement.Spread, ""},
	} {
		if c.got != c.want {
			t.Errorf("kubernetes.%s = %q, want %q", c.key, c.got, c.want)
		}
	}
	if k.Replicas == nil || *k.Replicas != 1 {
		t.Errorf("kubernetes.replicas = %v, want 1", k.Replicas)
	}
	if r := k.ContainerSecurity.ReadOnlyRootFilesystem; r == nil || !*r {
		t.Errorf("kubernetes.containerSecurity.readOnlyRootFilesystem = %v, want true", r)
	}

	d := parseKube(t, "  libs:\n    download:\n      urls:\n      - https://x/a.jar\n")
	if got := d.Libs.Download.Image; got != (envblock.ImageRef{Name: DefaultDownloadImageName, Tag: DefaultDownloadImageTag}) {
		t.Errorf("download image default = %+v, want busybox:1.37", got)
	}
	if bare := parseKube(t, ""); bare.Libs != nil {
		t.Errorf("an absent libs block must stay nil, got %+v", bare.Libs)
	}
}

// TestApplyKubeDefaultsLeavesStatedKeys pins that a stated key wins and that
// an identity pair is filled only when both of its ids are unset: a pair with
// one id stated is left for the module's check, which takes a pair whole or
// not at all.
func TestApplyKubeDefaultsLeavesStatedKeys(t *testing.T) {
	k := parseKube(t, `  cli: oc
  replicas: 3
  securityContext:
    runAsUser: "2000"
  containerSecurity:
    runAsUser: default
    runAsGroup: default
    readOnlyRootFilesystem: false
  service:
    type: NodePort
`)
	if k.CLI != "oc" || k.Replicas == nil || *k.Replicas != 3 || k.Service.Type != "NodePort" {
		t.Errorf("cli/replicas/service.type = %q/%v/%q, want the written oc/3/NodePort", k.CLI, k.Replicas, k.Service.Type)
	}
	if k.SecurityContext != (envblock.SecurityContext{RunAsUser: "2000"}) {
		t.Errorf("securityContext = %+v, want the half-stated pair left as written", k.SecurityContext)
	}
	if k.ContainerSecurity.ContainerSecurity != (envblock.ContainerSecurity{RunAsUser: RunAsDefault, RunAsGroup: RunAsDefault}) {
		t.Errorf("containerSecurity = %+v, want the written default pair", k.ContainerSecurity)
	}
	if r := k.ContainerSecurity.ReadOnlyRootFilesystem; r == nil || *r {
		t.Errorf("readOnlyRootFilesystem = %v, want the written false", r)
	}
}

// TestParseEnvKubernetesFull reads every key of the section into its field:
// the client keys, the names, replicas, resources, the Service with its ports,
// the Secrets the operator manages and both identity pairs.
func TestParseEnvKubernetesFull(t *testing.T) {
	k := parseKube(t, `  cli: kubectl
  contextFile: /k/config
  context: prod
  imagePullPolicy: IfNotPresent
  replicas: 2
  resources:
    cpu: 500m
    memory: 1Gi
  service:
    type: ClusterIP
    ports:
    - name: management
      port: 8090
      targetPort: 8091
      protocol: TCP
  secrets:
    credentials:
      existing: their-creds
    imagePull:
      existing: regcred
  securityContext:
    runAsUser: "1000"
    fsGroup: "2000"
  containerSecurity:
    runAsUser: "1000"
    runAsGroup: "3000"
`)
	if k.Name != "solmq" || k.Namespace != "ns" || k.ContextFile != "/k/config" || k.Context != "prod" || k.ImagePullPolicy != "IfNotPresent" {
		t.Errorf("kubernetes keys = %+v", k.Kubernetes)
	}
	if k.ReplicaCount() != 2 || k.Resources.CPU != "500m" || k.Resources.Memory != "1Gi" {
		t.Errorf("replicas/resources = %d/%+v", k.ReplicaCount(), k.Resources)
	}
	wantPorts := []envblock.ServicePort{{Name: "management", Port: 8090, TargetPort: 8091, Protocol: "TCP"}}
	if !reflect.DeepEqual(k.Service.Ports, wantPorts) || !k.HasService() {
		t.Errorf("service = %+v, want %+v", k.Service, wantPorts)
	}
	if k.Secrets.Credentials.Existing != "their-creds" || k.Secrets.ImagePull.Existing != "regcred" {
		t.Errorf("secrets = %+v", k.Secrets)
	}
	if k.SecurityContext != (envblock.SecurityContext{RunAsUser: "1000", FSGroup: "2000"}) {
		t.Errorf("securityContext = %+v", k.SecurityContext)
	}
	if id, err := k.RunAsID(); err != nil || id != (RunAsID{UID: 1000, GID: 3000}) {
		t.Errorf("RunAsID() = %+v, %v; want the container pair 1000:3000", id, err)
	}
}

func TestParseEnvKubernetesError(t *testing.T) {
	if _, err := ParseEnv([]byte("kubernetes: [not a map\n")); err == nil {
		t.Fatal("expected error")
	}
}

// kubernetes.placement.nodeSelector decodes to the label map the pod's
// nodeSelector carries; a value YAML would read as a boolean or number arrives
// as the text written, and an empty one as "".
func TestParseEnvPlacementNodeSelector(t *testing.T) {
	k := parseKube(t, "  placement:\n    nodeSelector:\n      kubernetes.io/os: linux\n      gpu: true\n      rack: 2\n      spare:\n")
	want := map[string]string{"kubernetes.io/os": "linux", "gpu": "true", "rack": "2", "spare": ""}
	if !reflect.DeepEqual(k.Placement.NodeSelector, want) {
		t.Errorf("nodeSelector = %#v, want %#v", k.Placement.NodeSelector, want)
	}
	if bare := parseKube(t, ""); bare.Placement.NodeSelector != nil {
		t.Errorf("an unset nodeSelector must stay nil, got %#v", bare.Placement.NodeSelector)
	}
}

// tolerations decode field for field in Kubernetes' own shape, spread is kept
// as written, and affinity is captured as the node it is, to be written back
// as it stands.
func TestParseEnvPlacementScheduling(t *testing.T) {
	k := parseKube(t, `  placement:
    tolerations:
    - key: dedicated
      operator: Equal
      value: solace
      effect: NoSchedule
    - operator: Exists
      effect: NoExecute
      tolerationSeconds: 300
    spread: preferred
    affinity:
      nodeAffinity:
        requiredDuringSchedulingIgnoredDuringExecution: {}
`)
	p := k.Placement
	if len(p.Tolerations) != 2 || p.Tolerations[0] != (Toleration{Key: "dedicated", Operator: "Equal", Value: "solace", Effect: "NoSchedule"}) {
		t.Errorf("tolerations = %+v", p.Tolerations)
	}
	if ts := p.Tolerations[1].TolerationSeconds; ts == nil || *ts != 300 || p.Tolerations[1].Operator != "Exists" {
		t.Errorf("second toleration = %+v", p.Tolerations[1])
	}
	if p.Spread != SpreadPreferred {
		t.Errorf("spread = %q", p.Spread)
	}
	if p.Affinity.Kind != yaml.MappingNode || p.Affinity.Content[0].Value != "nodeAffinity" {
		t.Errorf("affinity = %+v", p.Affinity)
	}
}

// TestTolerationEmpty pins what counts as an empty toleration, the one
// Kubernetes reads as "tolerate every taint" and validate refuses: every field
// unset. Any one field stated makes it a real toleration.
func TestTolerationEmpty(t *testing.T) {
	secs := int64(0)
	if !(Toleration{}).Empty() {
		t.Error("a toleration with nothing in it must be empty")
	}
	for _, tol := range []Toleration{
		{Key: "k"}, {Operator: "Exists"}, {Value: "v"}, {Effect: "NoSchedule"}, {TolerationSeconds: &secs},
	} {
		if tol.Empty() {
			t.Errorf("%+v reported empty", tol)
		}
	}
}

// TestKubernetesRunAsID pins the one identity the Deployment runs as until the
// module's renderer writes the pod and the container apart: the container
// pair, the default ids when both are unset, the image's own user when the pair
// says default (or leaves one id unset beside it), and an error for a pair that
// does not parse -- which validate has reported first.
func TestKubernetesRunAsID(t *testing.T) {
	for _, c := range []struct {
		name, user, group string
		want              RunAsID
		err               string
	}{
		{"both unset", "", "", RunAsID{UID: 1000, GID: 0}, ""},
		{"both default", RunAsDefault, RunAsDefault, RunAsID{Image: true}, ""},
		{"default beside unset", RunAsDefault, "", RunAsID{Image: true}, ""},
		{"stated pair", "2000", "3000", RunAsID{UID: 2000, GID: 3000}, ""},
		{"a uid that does not parse", "abc", "0", RunAsID{}, `the uid "abc" is not a decimal number`},
		{"a half-stated pair", "2000", "", RunAsID{}, "the gid is empty"},
	} {
		t.Run(c.name, func(t *testing.T) {
			k := &Kubernetes{ContainerSecurity: ContainerSecurity{ContainerSecurity: envblock.ContainerSecurity{RunAsUser: c.user, RunAsGroup: c.group}}}
			got, err := k.RunAsID()
			switch {
			case c.err == "" && (err != nil || got != c.want):
				t.Errorf("RunAsID() = %+v, %v; want %+v", got, err, c.want)
			case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
				t.Errorf("RunAsID() error = %v, want it to contain %q", err, c.err)
			}
		})
	}
}

// TestReplicaCountAndHasService pins the two readings of the section the
// renderer and the status verb use: replicas, 1 when unset, and a Service only
// when service.ports lists a port. Both are nil-safe.
func TestReplicaCountAndHasService(t *testing.T) {
	var nk *Kubernetes
	if nk.ReplicaCount() != 1 || nk.HasService() {
		t.Errorf("nil section: ReplicaCount() = %d, HasService() = %v; want 1 and false", nk.ReplicaCount(), nk.HasService())
	}
	three := 3
	k := &Kubernetes{Replicas: &three}
	if k.ReplicaCount() != 3 || k.HasService() {
		t.Errorf("ReplicaCount() = %d, HasService() = %v; want 3 and no Service without ports", k.ReplicaCount(), k.HasService())
	}
	k.Service.Ports = []envblock.ServicePort{{Port: 8090}}
	if !k.HasService() {
		t.Error("a listed port must give a Service")
	}
	if (&Kubernetes{}).ReplicaCount() != 1 {
		t.Error("an unset replicas must count as one pod")
	}
}

// TestSecretsExisting pins a Secret the operator manages: its name is used as
// written and the tool creates nothing under it.
func TestSecretsExisting(t *testing.T) {
	k := parseKube(t, "  secrets:\n    credentials:\n      existing: their-creds\n    imagePull:\n      existing: regcred\n")
	if n, created := k.CredentialsSecretName(); n != "their-creds" || created {
		t.Errorf("credentials = %q (created %v), want the operator's their-creds, not created", n, created)
	}
	if n, created := k.ImagePullSecretName(pullAccount()); n != "regcred" || created {
		t.Errorf("image pull = %q (created %v), want the operator's regcred, not created", n, created)
	}
}

// TestImagePullSecretName pins which registry Secret the pod pulls with: the
// operator's when secrets.imagePull.existing names one, the derived
// <name>-image-pull when the image states any part of a registry account, and
// none otherwise. Both together is the module's refusal, never a choice here.
func TestImagePullSecretName(t *testing.T) {
	userOnly := &Image{Image: envblock.Image{User: "svc"}}
	passEnvOnly := &Image{Image: envblock.Image{PassEnv: "REG_PASS"}}
	for _, c := range []struct {
		name     string
		existing string
		img      *Image
		want     string
		created  bool
	}{
		{"existing only", "regcred", nil, "regcred", false},
		{"an account", "", pullAccount(), "solmq-image-pull", true},
		{"only a user", "", userOnly, "solmq-image-pull", true},
		{"only a password variable", "", passEnvOnly, "solmq-image-pull", true},
		{"an image without an account", "", &Image{Image: envblock.Image{ImageRef: envblock.ImageRef{Name: "c", Tag: "1"}}}, "", false},
		{"no image at all", "", nil, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			k := &Kubernetes{Kubernetes: envblock.Kubernetes{Name: "solmq"}}
			k.Secrets.ImagePull.Existing = c.existing
			if n, created := k.ImagePullSecretName(c.img); n != c.want || created != c.created {
				t.Errorf("ImagePullSecretName() = %q (created %v), want %q (created %v)", n, created, c.want, c.created)
			}
		})
	}
}

// TestDerivedObjectNames pins the fix for two instances in one namespace: every
// object the tool creates is named after kubernetes.name, so no two instances
// can render -- and later tear down -- the same Secret or claim. A referenced
// object keeps the operator's own name, and the stores Secret's name is the
// instance's whatever else is set.
func TestDerivedObjectNames(t *testing.T) {
	created := parseKube(t, `  libs:
    pvc:
      create:
        nfs:
          server: nfs1
          path: /libs
`)
	for _, c := range []struct {
		what      string
		got       string
		gotCreate bool
		want      string
	}{
		{"credentials", first(created.CredentialsSecretName()), second(created.CredentialsSecretName()), "solmq-credentials"},
		{"stores", first(created.StoresSecretName()), second(created.StoresSecretName()), "solmq-stores"},
		{"image pull", first(created.ImagePullSecretName(pullAccount())), second(created.ImagePullSecretName(pullAccount())), "solmq-image-pull"},
	} {
		if c.got != c.want || !c.gotCreate {
			t.Errorf("%s = %q (created %v), want %q created", c.what, c.got, c.gotCreate, c.want)
		}
	}
	if got := created.LibsPVCName(); got != "solmq-libs" {
		t.Errorf("libs claim = %q, want solmq-libs", got)
	}

	referenced := parseKube(t, `  secrets:
    credentials:
      existing: their-creds
  libs:
    pvc:
      existing: their-libs
`)
	if n, c := referenced.CredentialsSecretName(); n != "their-creds" || c {
		t.Errorf("credentials = %q (created %v), want the operator's their-creds, not created", n, c)
	}
	if got := referenced.LibsPVCName(); got != "" {
		t.Errorf("an existing claim is not created, got %q", got)
	}
	if n, c := referenced.StoresSecretName(); n != "solmq-stores" || !c {
		t.Errorf("stores = %q/%v, want solmq-stores: the name is reserved for the instance", n, c)
	}
}

// TestCreatedNames pins the list the namespace gate uses to recognise its own
// objects and validate uses to hold each name to a DNS-1123 label: the
// Deployment, its Service and its ConfigMap always, then exactly the Secrets
// and claim the config asks for -- the credentials Secret only when the config
// references a credential and the operator manages none, the stores Secret
// always, the image-pull Secret when the image states an account -- each with
// its kind.
func TestCreatedNames(t *testing.T) {
	always := []nsgate.Object{
		{Kind: "Deployment", Name: "solmq"}, {Kind: "Service", Name: "solmq"}, {Kind: "ConfigMap", Name: "solmq-config"},
	}
	all := parseKube(t, `  libs:
    pvc:
      create:
        nfs:
          server: nfs1
          path: /libs
`)
	want := append(append([]nsgate.Object{}, always...),
		nsgate.Object{Kind: "Secret", Name: "solmq-credentials"}, nsgate.Object{Kind: "Secret", Name: "solmq-stores"},
		nsgate.Object{Kind: "Secret", Name: "solmq-image-pull"}, nsgate.Object{Kind: "PersistentVolumeClaim", Name: "solmq-libs"})
	if got := all.CreatedNames(pullAccount(), true); !reflect.DeepEqual(got, want) {
		t.Errorf("CreatedNames(account, creds) = %v, want %v", got, want)
	}

	bare := parseKube(t, "")
	if got, want := bare.CreatedNames(nil, false), append(append([]nsgate.Object{}, always...),
		nsgate.Object{Kind: "Secret", Name: "solmq-stores"}); !reflect.DeepEqual(got, want) {
		t.Errorf("CreatedNames(nil, no creds) = %v, want %v -- no credential referenced, no account, no claim", got, want)
	}

	referenced := parseKube(t, "  secrets:\n    credentials:\n      existing: their-creds\n    imagePull:\n      existing: regcred\n")
	if got, want := referenced.CreatedNames(pullAccount(), true), append(append([]nsgate.Object{}, always...),
		nsgate.Object{Kind: "Secret", Name: "solmq-stores"}); !reflect.DeepEqual(got, want) {
		t.Errorf("CreatedNames = %v, want %v -- a referenced object is not the tool's, the stores Secret always is", got, want)
	}
}

// TestLibsDownloadImage pins the download image: the module's image block as
// written, or busybox:1.37 when none of its keys is stated, written the way the
// initContainer's image: line takes it.
func TestLibsDownloadImage(t *testing.T) {
	for _, c := range []struct {
		name string
		img  envblock.ImageRef
		want string
	}{
		{"unset", envblock.ImageRef{}, "busybox:1.37"},
		{"a mirror", envblock.ImageRef{Registry: "registry.internal:5000", Name: "tools/busybox", Tag: "1.36"}, "registry.internal:5000/tools/busybox:1.36"},
		{"a digest", envblock.ImageRef{Name: "busybox", Tag: "sha256:abc123"}, "busybox@sha256:abc123"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := &LibsDownload{Image: c.img}
			if got := d.ImageText(); got != c.want {
				t.Errorf("ImageText() = %q, want %q", got, c.want)
			}
			if c.img != (envblock.ImageRef{}) && d.ImageRef() != c.img {
				t.Errorf("ImageRef() = %+v, want the written %+v", d.ImageRef(), c.img)
			}
		})
	}
	k := parseKube(t, `  libs:
    download:
      urls:
      - https://x/a.jar
      image:
        registry: registry.internal
        name: tools/busybox
        tag: "1.36"
`)
	if got := k.Libs.Download.ImageText(); got != "registry.internal/tools/busybox:1.36" {
		t.Errorf("parsed download image = %q", got)
	}
}

func first(s string, _ bool) string { return s }
func second(_ string, b bool) bool  { return b }
