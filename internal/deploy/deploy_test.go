package deploy

import (
	"strconv"
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/envblock"
	"github.com/hafio/go-deploy-utility/kube"
	"github.com/hafio/go-deploy-utility/kube/nsgate"
	"gopkg.in/yaml.v3"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/consolidate"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusscript"
)

func baseKube() *spec.Kubernetes {
	replicas := 1
	return &spec.Kubernetes{
		Kubernetes: envblock.Kubernetes{Name: "solmq", Namespace: "ns"},
		Replicas:   &replicas,
		Resources:  spec.KubeResources{KubeResources: envblock.KubeResources{Memory: "1Gi"}, CPU: "1"},
		Service:    envblock.Service{Ports: []envblock.ServicePort{{Name: "management", Port: 8090, TargetPort: 8090}}},
	}
}

// credentialRef is one credential the config references, as the consolidated
// model lists it: what makes the tool build, mount and remove its own
// credentials Secret.
var credentialRef = consolidate.SecretRef{Stable: "SOL_PASSWORD", EnvVar: "SOL_PASSWORD"}

// pullAccount is a top-level image block stating a registry account, the
// material the tool builds the image-pull Secret from.
func pullAccount() *spec.Image {
	img := &spec.Image{}
	img.Name, img.Tag = "solace/solace-pubsub-connector-ibmmq", "2.13.0"
	img.User, img.PassEnv = "svc-puller", "REGISTRY_PASSWORD"
	return img
}

// one builds a connector instance (the common test-fixture case), running as
// the default non-root identity.
func one(name, appYAML string, m *consolidate.Model) Instance {
	return Instance{Name: name, Image: "img:1", Timezone: "UTC", AppYAML: appYAML, StatusScript: "#!/bin/sh\necho status\n", Model: m, RunAs: spec.RunAsID{UID: 1000, GID: 0}}
}

// fullFixtureInput builds the everything-on fixture shared by TestRenderFull
// and TestRenderFull_ExactDocument so the two cannot drift. The resolved
// credential is what makes the tool build its credentials Secret: no existing
// one is named.
func fullFixtureInput() Input {
	k := baseKube()
	return Input{
		Kube: k, Defaults: &spec.Defaults{},
		CredKVs:  []KV{{Key: "A", Val: `sec"ret`}},
		Stores:   []StoreFile{{Name: "mq-ca", Base64: "QUJD"}},
		Instance: one(k.Name, "spring:\n  x: 1\n\n  y: 2\n", &consolidate.Model{MQTLS: true, Stores: []consolidate.StoreUse{{Name: "mq-ca", File: "./mq-ca.p12", Trusted: true}}}),
	}
}

// mustRender is Render for an input whose namespace is a valid label, as every
// fixture here holds; a refusal fails the test.
func mustRender(t *testing.T, in Input) string {
	t.Helper()
	out, err := Render(in)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	return out
}

func TestRenderFull(t *testing.T) {
	out := mustRender(t, fullFixtureInput())
	for _, w := range []string{
		"kind: ConfigMap", "name: solmq-config", "application.yml: |", "    spring:",
		"status: |", "    #!/bin/sh", "    echo status",
		"kind: Secret", "name: solmq-credentials", "stringData:", `A: "sec\"ret"`,
		"name: solmq-stores", "mq-ca: QUJD",
		"kind: Deployment", "automountServiceAccountToken: false", "name: JAVA_TOOL_OPTIONS", "useIBMCipherMappings=false",
		"solace-connector/le-mode: standalone", "solace-connector/role: active",
		"- name: secrets", "mountPath: " + SecretsMountPath, "defaultMode: 0400",
		"mountPath: /app/external/classpath/truststores", "livenessProbe:", "tcpSocket:", "readinessProbe:", "exec:",
		"mountPath: /app/external/.status-script", "subPath: status",
		"requests:", "limits:", `cpu: "1"`, "memory: 1Gi",
		"kind: Service", "targetPort: 8090",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q\n---\n%s", w, out)
		}
	}
	if !strings.Contains(out, "\n\n") {
		t.Error("blank line in app yaml not preserved in block scalar")
	}
}

// TestRenderFull_ExactDocument is a full-document exact comparison for the
// TestRenderFull fixture. Unlike the strings.Contains checks above -- which
// pass even if a doc were duplicated, mis-indented, or a field landed in the
// wrong block -- this pins the entire byte-for-byte output.
func TestRenderFull_ExactDocument(t *testing.T) {
	got := mustRender(t, fullFixtureInput())
	if got != wantRenderFull {
		t.Errorf("Render mismatch\n%s", lineDiff(wantRenderFull, got))
	}
}

// wantRenderFull is the byte-for-byte expected output for the
// TestRenderFull_ExactDocument fixture (traced by hand over Render).
const wantRenderFull = `apiVersion: v1
kind: Namespace
metadata:
  name: ns
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: solmq-config
  namespace: ns
data:
  application.yml: |
    spring:
      x: 1

      y: 2
  status: |
    #!/bin/sh
    echo status
---
apiVersion: v1
kind: Secret
metadata:
  name: solmq-credentials
  namespace: ns
type: Opaque
stringData:
  A: "sec\"ret"
---
apiVersion: v1
kind: Secret
metadata:
  name: solmq-stores
  namespace: ns
type: Opaque
data:
  mq-ca: QUJD
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: solmq
  namespace: ns
spec:
  replicas: 1
  selector:
    matchLabels:
      app: solmq
  template:
    metadata:
      labels:
        app: solmq
        solace-connector/le-mode: standalone
        solace-connector/role: active
    spec:
      automountServiceAccountToken: false
      securityContext:
        runAsUser: 1000
        runAsGroup: 0
        fsGroup: 0
        runAsNonRoot: true
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: connector
          image: img:1
          securityContext:
            allowPrivilegeEscalation: false
            privileged: false
            capabilities:
              drop:
                - ALL
          ports:
            - name: management
              containerPort: 8090
          env:
            - name: TZ
              value: UTC
            - name: JAVA_TOOL_OPTIONS
              value: "-Dcom.ibm.mq.cfg.useIBMCipherMappings=false"
          volumeMounts:
            - name: secrets
              mountPath: /app/external/var/secrets
              readOnly: true
            - name: config
              mountPath: /app/external/spring/config/application.yml
              subPath: application.yml
              readOnly: true
            - name: stores
              mountPath: /app/external/classpath/truststores
              readOnly: true
            - name: config
              mountPath: /app/external/.status-script
              subPath: status
              readOnly: true
          livenessProbe:
            tcpSocket:
              port: 8090
            initialDelaySeconds: 30
            periodSeconds: 15
          readinessProbe:
            exec:
              command:
                - sh
                - /app/external/.status-script
                - --health
            initialDelaySeconds: 15
            periodSeconds: 10
            timeoutSeconds: 5
            failureThreshold: 3
          resources:
            requests:
              cpu: "1"
              memory: 1Gi
            limits:
              cpu: "1"
              memory: 1Gi
      volumes:
        - name: config
          configMap:
            name: solmq-config
        - name: secrets
          secret:
            secretName: solmq-credentials
            defaultMode: 0400
        - name: stores
          projected:
            defaultMode: 0400
            sources:
              - secret:
                  name: solmq-stores
                  items:
                    - key: "mq-ca"
                      path: mq-ca
---
apiVersion: v1
kind: Service
metadata:
  name: solmq
  namespace: ns
spec:
  selector:
    app: solmq
  ports:
    - name: management
      port: 8090
      targetPort: 8090
`

// The pod carries the node selector the operator set: keys sorted, so an
// unchanged selector renders the same manifest every run, and a key or value
// YAML would read as anything but a string quoted. None set writes none.
func TestRenderDeploymentNodeSelector(t *testing.T) {
	k := baseKube()
	k.Placement.NodeSelector = map[string]string{"zone": "a", "kubernetes.io/os": "linux", "gpu": "true", "spare": "", "2": "x"}
	out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	want := "      automountServiceAccountToken: false\n" +
		"      nodeSelector:\n" +
		"        \"2\": x\n" +
		"        gpu: \"true\"\n" +
		"        kubernetes.io/os: linux\n" +
		"        spare: \"\"\n" +
		"        zone: a\n" +
		"      securityContext:\n"
	if !strings.Contains(out, want) {
		t.Errorf("want the sorted, quoted nodeSelector in the pod spec\n%s\n---\n%s", want, out)
	}
	k.Placement.NodeSelector = nil
	if out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})}); strings.Contains(out, "nodeSelector") {
		t.Errorf("no node selector set, so none may be written\n%s", out)
	}
}

// Tolerations are written in Kubernetes' shape, each field only when set,
// after the node selector and before the pod's securityContext.
func TestRenderDeploymentTolerations(t *testing.T) {
	k := baseKube()
	secs := int64(300)
	k.Placement.Tolerations = []spec.Toleration{
		{Key: "dedicated", Operator: "Equal", Value: "true", Effect: "NoSchedule"},
		{Operator: "Exists", Effect: "NoExecute", TolerationSeconds: &secs},
	}
	out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	want := "      tolerations:\n" +
		"        - key: dedicated\n" +
		"          operator: Equal\n" +
		"          value: \"true\"\n" +
		"          effect: NoSchedule\n" +
		"        - operator: Exists\n" +
		"          effect: NoExecute\n" +
		"          tolerationSeconds: 300\n" +
		"      securityContext:\n"
	if !strings.Contains(out, want) {
		t.Errorf("want the tolerations in the pod spec\n%s\n---\n%s", want, out)
	}
}

// The affinity block is written as it stands, then spread's anti-affinity on
// kubernetes.io/hostname against the Deployment's own app label: preferred
// with weight 100, or required. spread: none and no affinity write nothing.
func TestRenderDeploymentAffinityAndSpread(t *testing.T) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("nodeAffinity:\n  requiredDuringSchedulingIgnoredDuringExecution:\n    nodeSelectorTerms:\n      - matchExpressions:\n          - key: kubernetes.io/arch\n            operator: In\n            values:\n              - amd64\n"), &doc); err != nil {
		t.Fatal(err)
	}
	render := func(spread string, aff *yaml.Node) string {
		k := baseKube()
		k.Placement.Spread = spread
		if aff != nil {
			k.Placement.Affinity = *aff
		}
		return mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	}
	verbatim := "      affinity:\n" +
		"        nodeAffinity:\n" +
		"          requiredDuringSchedulingIgnoredDuringExecution:\n" +
		"            nodeSelectorTerms:\n" +
		"              -\n" +
		"                matchExpressions:\n" +
		"                  -\n" +
		"                    key: kubernetes.io/arch\n" +
		"                    operator: In\n" +
		"                    values:\n" +
		"                      - amd64\n"
	preferred := "        podAntiAffinity:\n" +
		"          preferredDuringSchedulingIgnoredDuringExecution:\n" +
		"            - weight: 100\n" +
		"              podAffinityTerm:\n" +
		"                topologyKey: kubernetes.io/hostname\n" +
		"                labelSelector:\n" +
		"                  matchLabels:\n" +
		"                    app: solmq\n"
	if out := render(spec.SpreadPreferred, doc.Content[0]); !strings.Contains(out, verbatim+preferred+"      securityContext:\n") {
		t.Errorf("want the verbatim affinity, then the preferred spread\n---\n%s", out)
	}
	required := "      affinity:\n" +
		"        podAntiAffinity:\n" +
		"          requiredDuringSchedulingIgnoredDuringExecution:\n" +
		"            - topologyKey: kubernetes.io/hostname\n" +
		"              labelSelector:\n" +
		"                matchLabels:\n" +
		"                  app: solmq\n"
	if out := render(spec.SpreadRequired, nil); !strings.Contains(out, required) {
		t.Errorf("want the required spread alone\n---\n%s", out)
	}
	for _, spread := range []string{"", spec.SpreadNone} {
		if out := render(spread, nil); strings.Contains(out, "affinity:") {
			t.Errorf("spread %q and no affinity must write none\n%s", spread, out)
		}
	}
}

// TestRenderConfigMapStatusScript checks the ConfigMap always carries the
// status script under its own key, alongside application.yml.
func TestRenderConfigMapStatusScript(t *testing.T) {
	k := baseKube()
	out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	for _, want := range []string{"status: |", "    #!/bin/sh", "    echo status"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n---\n%s", want, out)
		}
	}
}

// lineDiff returns a compact first-divergence report for two multi-line
// strings (pattern: internal/gen/golden_test.go's lineDiff).
func lineDiff(want, got string) string {
	wl := strings.Split(want, "\n")
	gl := strings.Split(got, "\n")
	n := len(wl)
	if len(gl) > n {
		n = len(gl)
	}
	for i := 0; i < n; i++ {
		var wv, gv string
		if i < len(wl) {
			wv = wl[i]
		}
		if i < len(gl) {
			gv = gl[i]
		}
		if wv != gv {
			return "first diff at line " + strconv.Itoa(i+1) + ":\n  want: " + strconv.Quote(wv) + "\n  got:  " + strconv.Quote(gv)
		}
	}
	return "(strings differ only in length/trailing content)"
}

func TestRenderNoSecretsNoServiceNoTLS(t *testing.T) {
	k := baseKube()
	k.Service.Ports = nil
	out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{MQTLS: false})})
	for _, no := range []string{
		"JAVA_TOOL_OPTIONS", "- name: secrets", "mountPath: " + SecretsMountPath, "kind: Secret", "kind: Service", "- name: stores",
		"logback-spring.xml", "LOGGING_SYSLOG_HOST", "- name: libs", "initContainers:",
	} {
		if strings.Contains(out, no) {
			t.Errorf("unexpected %q:\n%s", no, out)
		}
	}
}

// TestRenderJavaOptionsEnv covers the javaOptions: block on kubernetes: both
// variables become container env entries, the MQ TLS flag stays first in
// JAVA_TOOL_OPTIONS, and the operator's options alone are enough to open the
// env: list when there is no timezone, TLS or syslog to put in it.
func TestRenderJavaOptionsEnv(t *testing.T) {
	k := baseKube()
	inst := one(k.Name, "x: 1\n", &consolidate.Model{MQTLS: true})
	inst.JavaOptions = &spec.JavaOptions{Tool: "-Xms512m\n-Xmx1g", JDK: "-Duser.language=en"}
	out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: inst})
	want := "            - name: JAVA_TOOL_OPTIONS\n" +
		`              value: "-Dcom.ibm.mq.cfg.useIBMCipherMappings=false -Xms512m -Xmx1g"` + "\n" +
		"            - name: JDK_JAVA_OPTIONS\n" +
		`              value: "-Duser.language=en"` + "\n"
	if !strings.Contains(out, want) {
		t.Errorf("env entries missing or wrong, want:\n%s\ngot:\n%s", want, out)
	}

	bare := one(k.Name, "x: 1\n", &consolidate.Model{})
	bare.Timezone = ""
	bare.JavaOptions = &spec.JavaOptions{JDK: "-Duser.language=en"}
	out = mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: bare})
	if !strings.Contains(out, "          env:\n            - name: JDK_JAVA_OPTIONS\n") {
		t.Errorf("javaOptions alone must open the env: list:\n%s", out)
	}
	if strings.Contains(out, "JAVA_TOOL_OPTIONS") {
		t.Errorf("JAVA_TOOL_OPTIONS must be absent with no TLS and no tool options:\n%s", out)
	}
}

// TestEnvValueQuoteEscapes pins the render-side half of the javaOptions gate:
// validate refuses these characters, but a value that reached the renderer
// anyway must still reach the container as written -- '$' doubled, since
// kubernetes expands $(VAR) inside env values and reads $$ as one '$', and
// quotes and backslashes escaped for YAML.
func TestEnvValueQuoteEscapes(t *testing.T) {
	for in, want := range map[string]string{
		"-Xmx1g":        `"-Xmx1g"`,
		"-Dx=$(HOME)":   `"-Dx=$$(HOME)"`,
		`-Dx="a"`:       `"-Dx=\"a\""`,
		`-Dpath=C:\tmp`: `"-Dpath=C:\\tmp"`,
	} {
		if got := envValueQuote(in); got != want {
			t.Errorf("envValueQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestRenderSyslogUDP(t *testing.T) {
	k := baseKube()
	sys := &spec.Syslog{Host: "sys.host", Port: 514, Protocol: spec.SyslogUDP}
	out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Syslog: sys, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	for _, want := range []string{
		"logback-spring.xml: |", "ch.qos.logback.classic.net.SyslogAppender",
		"- name: LOGGING_SYSLOG_APPNAME", "value: solmq",
		"- name: LOGGING_SYSLOG_HOST", "value: sys.host",
		"- name: LOGGING_SYSLOG_PORT", `value: "514"`,
		"mountPath: /app/external/classpath/logback-spring.xml", "subPath: logback-spring.xml",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n---\n%s", want, out)
		}
	}
	if strings.Contains(out, "LogstashTcpSocketAppender") {
		t.Error("udp must not use the TCP appender")
	}
}

func TestRenderSyslogTCP(t *testing.T) {
	k := baseKube()
	sys := &spec.Syslog{Host: "sys.host", Port: 6514, Protocol: spec.SyslogTCP}
	out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Syslog: sys, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	for _, want := range []string{"LogstashTcpSocketAppender", "<destination>${SYSLOG_HOST}:${SYSLOG_PORT}</destination>"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, no := range []string{"ch.qos.logback.classic.net.SyslogAppender", "AsyncAppender"} {
		if strings.Contains(out, no) {
			t.Errorf("unexpected %q in tcp variant", no)
		}
	}
}

func TestRenderLibsPVCExisting(t *testing.T) {
	k := baseKube()
	k.Libs = &spec.Libs{PVC: &spec.LibsPVC{Existing: "my-pvc"}}
	out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	for _, want := range []string{"claimName: my-pvc", "mountPath: /app/external/libs"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
	for _, no := range []string{"initContainers:", "kind: PersistentVolume"} {
		if strings.Contains(out, no) {
			t.Errorf("unexpected %q", no)
		}
	}
}

// TestCreatedSecretsTakeDerivedNames pins the fix for two instances sharing
// one namespace: every Secret the tool builds is named after kubernetes.name,
// so neither instance's deploy can overwrite the other's credentials and
// neither one's remove can delete them. There is no key to name them otherwise:
// the retired create.name keys are unknown keys, refused at load.
func TestCreatedSecretsTakeDerivedNames(t *testing.T) {
	k := baseKube()
	out := mustRender(t, Input{
		Kube: k, Defaults: &spec.Defaults{},
		CredKVs:  []KV{{Key: "A", Val: "x"}},
		Stores:   []StoreFile{{Name: "mq-ca", Base64: "QUJD"}},
		Instance: one(k.Name, "x: 1\n", &consolidate.Model{Stores: []consolidate.StoreUse{{Name: "mq-ca", File: "./t.p12"}}}),
	})
	for _, want := range []string{
		"  name: solmq" + spec.CredentialsSecretSuffix + "\n",
		"  name: solmq" + spec.StoresSecretSuffix + "\n",
		"secretName: solmq" + spec.CredentialsSecretSuffix + "\n",
		"- secret:\n                  name: solmq" + spec.StoresSecretSuffix + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

func TestRenderLibsPVCCreate(t *testing.T) {
	k := baseKube()
	k.Libs = &spec.Libs{PVC: &spec.LibsPVC{Create: &spec.PVCCreate{
		Storage: "2Gi", NFS: spec.NFS{Server: "nfs1", Path: "/libs"},
	}}}
	out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	claim := k.Name + spec.LibsPVCSuffix
	for _, want := range []string{
		// The claim is named after the deployment, so no other instance in the
		// namespace can share it; the PV name carries the namespace on top,
		// because the PV is cluster-scoped. Both must agree on volumeName.
		"kind: PersistentVolume", "name: " + spec.LibsPVName(k.Namespace, claim),
		"persistentVolumeReclaimPolicy: Retain",
		"server: nfs1", "path: /libs", "readOnly: true",
		"kind: PersistentVolumeClaim", "name: " + claim + "\n", `storageClassName: ""`,
		"volumeName: " + spec.LibsPVName(k.Namespace, claim),
		"storage: 2Gi", "claimName: " + claim,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
	if strings.Index(out, "kind: PersistentVolume") > strings.Index(out, "kind: Deployment") {
		t.Error("PV/PVC must precede the Deployment")
	}
}

func TestRenderLibsDownload(t *testing.T) {
	k := baseKube()
	k.Libs = &spec.Libs{Download: &spec.LibsDownload{
		URLs: []string{"https://repo/a.jar", "https://repo/b.jar"}, Image: envblock.ImageRef{Name: "busybox", Tag: "1.37"},
	}}
	out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	for _, want := range []string{
		"initContainers:", "- name: libs-download", "image: busybox:1.37",
		`wget -O '/libs/a.jar' 'https://repo/a.jar' && wget -O '/libs/b.jar' 'https://repo/b.jar'`,
		"emptyDir: {}", "mountPath: /app/external/libs",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
	// download into an existing PVC instead of emptyDir
	k.Libs.Download.PVC = "dl-pvc"
	out = mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	if !strings.Contains(out, "claimName: dl-pvc") || strings.Contains(out, "emptyDir: {}") {
		t.Errorf("download pvc volume wrong:\n%s", out)
	}
	// The image block's three keys make one reference: the registry joins the
	// name, and none stated is the default download image.
	k.Libs.Download.Image = envblock.ImageRef{Registry: "registry.internal:5000", Name: "tools/busybox", Tag: "1.36"}
	out = mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	if !strings.Contains(out, "          image: registry.internal:5000/tools/busybox:1.36\n") {
		t.Errorf("want the download image with its registry:\n%s", out)
	}
	k.Libs.Download.Image = envblock.ImageRef{}
	out = mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	if !strings.Contains(out, "          image: busybox:1.37\n") {
		t.Errorf("no download image stated, want the default busybox:1.37:\n%s", out)
	}
}

// TestRenderStatusScriptMountAfterLibs pins the ordering that keeps the
// single-file status mount from being shadowed by the libs directory mount:
// the status mount must be declared after it.
func TestRenderStatusScriptMountAfterLibs(t *testing.T) {
	k := baseKube()
	k.Libs = &spec.Libs{PVC: &spec.LibsPVC{Existing: "my-pvc"}}
	out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	libsIdx := strings.Index(out, "mountPath: /app/external/libs\n")
	statusIdx := strings.Index(out, "mountPath: /app/external/.status-script")
	if libsIdx == -1 || statusIdx == -1 || statusIdx < libsIdx {
		t.Errorf("status mount must come after the libs directory mount:\n%s", out)
	}
	if !strings.Contains(out, "subPath: status") {
		t.Errorf("missing subPath: status\n%s", out)
	}
}

func TestRenderNamespaceAlwaysFirst(t *testing.T) {
	k := baseKube()
	out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	// The Namespace doc is always emitted first, before the ConfigMap, and names
	// the deployment namespace.
	nsDoc := "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: ns\n"
	if !strings.HasPrefix(out, nsDoc) {
		t.Errorf("expected Namespace as the first doc, got:\n%s", out)
	}
	if strings.Index(out, "kind: Namespace") > strings.Index(out, "kind: ConfigMap") {
		t.Error("Namespace must precede the ConfigMap")
	}
}

func TestRenderExistingSecrets(t *testing.T) {
	k := baseKube()
	k.Secrets = envblock.Secrets{Credentials: envblock.Existing{Existing: "my-creds"}}
	m := &consolidate.Model{
		Secrets: []consolidate.SecretRef{credentialRef},
		Stores:  []consolidate.StoreUse{{Name: "mq-ca", Secret: &spec.StoreSecret{Name: "my-tls"}}},
	}
	out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", m)})
	if strings.Contains(out, "kind: Secret") {
		t.Error("existing secrets must not emit Secret docs")
	}
	if !strings.Contains(out, "secretName: my-creds") || !strings.Contains(out, "- secret:\n                  name: my-tls\n") {
		t.Errorf("existing refs missing:\n%s", out)
	}
}

// The stores volume is one projected volume mounting each store a connection
// selects (Model.Stores) under its tls.stores name, whatever the file is
// called: the tool's stores Secret, keyed by store name, for every store read
// from a file or built; each operator Secret a store names, once, with the key
// the store names (its own name by default). The tool's Secret comes first;
// with no store selected there is no volume at all.
func TestStoresVolumeProjectsEverySource(t *testing.T) {
	item := func(key, path string) string {
		return "                    - key: \"" + key + "\"\n                      path: " + path + "\n"
	}
	src := func(secret string, items ...string) string {
		return "              - secret:\n                  name: " + secret + "\n                  items:\n" + strings.Join(items, "")
	}
	cert := &spec.StoreSecret{Name: "broker-cert", Key: "keystore.p12"}
	for _, c := range []struct {
		name    string
		uses    []consolidate.StoreUse
		sources string // the sources: block of the stores volume; "" for no volume
	}{
		{"two host-held stores", []consolidate.StoreUse{{Name: "mq-ca", File: "./certs/store.p12"}, {Name: "solace-client", Created: true, Private: true}},
			src("solmq-stores", item("mq-ca", "mq-ca"), item("solace-client", "solace-client"))},
		{"one file under two names", []consolidate.StoreUse{{Name: "a", File: "./c.p12"}, {Name: "b", File: "./c.p12"}},
			src("solmq-stores", item("a", "a"), item("b", "b"))},
		{"two stores from one operator Secret", []consolidate.StoreUse{{Name: "cm-id", Secret: cert}, {Name: "cm-ca", Secret: &spec.StoreSecret{Name: "broker-cert", Key: "truststore.p12"}}},
			src("broker-cert", item("keystore.p12", "cm-id"), item("truststore.p12", "cm-ca"))},
		{"a Secret first selected after an operator one", []consolidate.StoreUse{{Name: "cm-id", Secret: cert}, {Name: "mq-ca", File: "./m.p12"}, {Name: "x", Secret: &spec.StoreSecret{Name: "other"}}},
			src("solmq-stores", item("mq-ca", "mq-ca")) + src("broker-cert", item("keystore.p12", "cm-id")) + src("other", item("x", "x"))},
		{"a file beside a Secret is read from the Secret", []consolidate.StoreUse{{Name: "shared-ca", File: "./s.p12", Secret: &spec.StoreSecret{Name: "shared"}}},
			src("shared", item("shared-ca", "shared-ca"))},
		{"no store selected", nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			k := baseKube()
			out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{Stores: c.uses})})
			if c.sources == "" {
				if strings.Contains(out, "- name: stores") {
					t.Errorf("no store selected, no stores volume:\n%s", out)
				}
				return
			}
			head := "        - name: stores\n          projected:\n            defaultMode: 0400\n            sources:\n"
			if want := head + c.sources; !strings.Contains(out, want) {
				t.Errorf("stores volume missing\n%s\nin:\n%s", want, out)
			}
			if !strings.Contains(out, "              mountPath: /app/external/classpath/truststores\n") {
				t.Errorf("stores not mounted at the store dir:\n%s", out)
			}
		})
	}
	if got := storeSources(Input{Kube: baseKube()}); got != nil {
		t.Errorf("storeSources with no model = %v, want nil", got)
	}
}

// TestProbesSplitLivenessFromReadiness pins the deliberate asymmetry between
// the two probes, which is the whole reason they are not the same check.
//
// Readiness execs the same --health check the compose and quadlet artifacts
// run, so READY means the connector reports itself UP rather than merely that
// its port is open, and the verdict means the same thing on all three
// platforms.
//
// Liveness stays a tcpSocket probe, because it decides whether kubelet
// restarts the container. Running the health check there would turn a slow or
// flapping downstream into a restart loop.
func TestProbesSplitLivenessFromReadiness(t *testing.T) {
	out := mustRender(t, fullFixtureInput())

	live := strings.Index(out, "livenessProbe:")
	ready := strings.Index(out, "readinessProbe:")
	if live == -1 || ready == -1 || ready < live {
		t.Fatalf("expected livenessProbe then readinessProbe:\n%s", out)
	}
	if !strings.Contains(out[live:ready], "tcpSocket:") {
		t.Errorf("livenessProbe must stay a tcpSocket probe, or a slow downstream becomes a restart loop:\n%s", out[live:ready])
	}
	if strings.Contains(out[live:ready], "exec:") {
		t.Errorf("livenessProbe must not exec the health check:\n%s", out[live:ready])
	}

	readyBlock := out[ready:]
	if end := strings.Index(readyBlock, "resources:"); end != -1 {
		readyBlock = readyBlock[:end]
	}
	// Built from the shared constants, and passed to a shell: the ConfigMap
	// mounts the script through a subPath, which never carries the execute
	// bit, so exec'ing the path directly would fail with a permission error
	// that reads as an unhealthy connector.
	for _, want := range []string{
		"exec:",
		"command:",
		"- " + statusscript.HealthShell,
		"- " + statusscript.ContainerPath,
		"- " + statusscript.HealthArg,
	} {
		if !strings.Contains(readyBlock, want) {
			t.Errorf("readinessProbe missing %q:\n%s", want, readyBlock)
		}
	}
	// kubernetes defaults timeoutSeconds to 1s, which an HTTP round trip plus
	// a shell will lose -- an unset timeout reports a healthy connector as not
	// ready. The cadence stays the probe's own rather than the slower engine
	// interval, so a rollout is not dragged out.
	for _, want := range []string{
		"initialDelaySeconds: 15",
		"periodSeconds: 10",
		"timeoutSeconds: 5",
		"failureThreshold: 3",
	} {
		if !strings.Contains(readyBlock, want) {
			t.Errorf("readinessProbe missing %q:\n%s", want, readyBlock)
		}
	}
	// The probe execs a path the pod's own volumeMounts are what provide.
	if !strings.Contains(out, "mountPath: "+statusscript.ContainerPath) {
		t.Errorf("readinessProbe execs %s but the pod does not mount it:\n%s", statusscript.ContainerPath, out)
	}
}

// TestManagementPort pins that ManagementPort is exactly
// Defaults.EffectiveManagementPort: kubernetes.service.ports plays no part, as
// an entry's targetPort is not necessarily the management port.
func TestManagementPort(t *testing.T) {
	if got := ManagementPort(Input{Kube: baseKube(), Defaults: &spec.Defaults{Management: spec.Management{Port: 9999}}}); got != 9999 {
		t.Errorf("mgmt = %d want 9999", got)
	}
	if got := ManagementPort(Input{Kube: baseKube(), Defaults: &spec.Defaults{}}); got != 8090 {
		t.Errorf("mgmt = %d want 8090 (default)", got)
	}
	if got := ManagementPort(Input{Kube: baseKube(), Defaults: nil}); got != 8090 {
		t.Errorf("mgmt = %d want 8090 (nil Defaults)", got)
	}
}

// TestRenderLeaderModeLabels covers the pod-template label per mode: standalone
// and active_active are statically "active", active_standby is not (only the
// actuator knows the live role there), and a nil Defaults behaves as standalone.
func TestRenderLeaderModeLabels(t *testing.T) {
	cases := []struct {
		name     string
		defs     *spec.Defaults
		mode     string
		wantRole bool
	}{
		{"nil Defaults behaves as standalone", nil, spec.LeaderStandalone, true},
		{"standalone", &spec.Defaults{}, spec.LeaderStandalone, true},
		{"active_active", &spec.Defaults{LeaderElection: spec.LeaderElection{Present: true, Mode: spec.LeaderActiveActive}}, spec.LeaderActiveActive, true},
		{"active_standby", &spec.Defaults{LeaderElection: spec.LeaderElection{Present: true, Mode: spec.LeaderActiveStby}}, spec.LeaderActiveStby, false},
	}
	for _, c := range cases {
		out := mustRender(t, Input{Kube: baseKube(), Defaults: c.defs, Instance: one("solmq", "x: 1\n", &consolidate.Model{})})
		wantMode := "        " + spec.LabelModeKey + ": " + c.mode
		if !strings.Contains(out, wantMode) {
			t.Errorf("%s: missing %q\n%s", c.name, wantMode, out)
		}
		roleLine := "        " + spec.LabelRoleKey + ": " + spec.LabelRoleActive
		if has := strings.Contains(out, roleLine); has != c.wantRole {
			t.Errorf("%s: role label present=%v want %v\n%s", c.name, has, c.wantRole, out)
		}
	}
}

// TestRenderSelectorMatchLabelsAppOnly pins that spec.selector.matchLabels
// never grows the mode/role labels even when the pod template carries them:
// a selector must stay immutable for the life of the Deployment, and both
// labels above can change with configuration or the actuator-reported leader.
func TestRenderSelectorMatchLabelsAppOnly(t *testing.T) {
	k := baseKube()
	defs := &spec.Defaults{LeaderElection: spec.LeaderElection{Present: true, Mode: spec.LeaderActiveActive}}
	out := mustRender(t, Input{Kube: k, Defaults: defs, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	want := "  selector:\n    matchLabels:\n      app: solmq\n  template:"
	if !strings.Contains(out, want) {
		t.Errorf("selector must be app-only:\n%s", out)
	}
}

func TestQuoteRes(t *testing.T) {
	if quoteRes("1") != `"1"` || quoteRes("250m") != "250m" || quoteRes("512Mi") != "512Mi" {
		t.Errorf(`quoteRes: 1=>%q 250m=>%q`, quoteRes("1"), quoteRes("250m"))
	}
}

func TestRenderNoResources(t *testing.T) {
	k := baseKube()
	k.Resources = spec.KubeResources{}
	if strings.Contains(mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x\n", &consolidate.Model{})}), "resources:") {
		t.Error("no resources block expected when all empty")
	}
}

// TestRenderServicePort pins the Service's ports: one entry per
// kubernetes.service.ports entry, in order, each with its port and its
// targetPort as written, with no fallback to the management port. An entry with
// no name is called management, as the one port of the Service always was, and
// one with no targetPort targets its port. The type and the protocol are
// checked now and written from step 2 of the adoption round, so neither
// reaches the Service yet. No ports, no Service: TestRenderNoSecretsNoServiceNoTLS.
func TestRenderServicePort(t *testing.T) {
	entry := func(name string, port, target int) string {
		return "    - name: " + name + "\n      port: " + strconv.Itoa(port) + "\n      targetPort: " + strconv.Itoa(target) + "\n"
	}
	cases := []struct {
		name  string
		svc   envblock.Service
		ports string // the Service's ports: block, which ends the manifest
	}{
		{"distinct port and targetPort",
			envblock.Service{Ports: []envblock.ServicePort{{Name: "management", Port: 8081, TargetPort: 9000}}},
			entry("management", 8081, 9000)},
		{"an unnamed single port is called management",
			envblock.Service{Ports: []envblock.ServicePort{{Port: 8090, TargetPort: 8090}}},
			entry("management", 8090, 8090)},
		{"no targetPort targets the port",
			envblock.Service{Ports: []envblock.ServicePort{{Name: "mgmt", Port: 9500}}},
			entry("mgmt", 9500, 9500)},
		{"two named ports in order",
			envblock.Service{Ports: []envblock.ServicePort{
				{Name: "management", Port: 8090, TargetPort: 8090},
				{Name: "metrics", Port: 9100, TargetPort: 9404, Protocol: "TCP"},
			}},
			entry("management", 8090, 8090) + entry("metrics", 9100, 9404)},
		{"a stated type is checked only",
			envblock.Service{Type: "NodePort", Ports: []envblock.ServicePort{{Name: "management", Port: 8090, TargetPort: 8090}}},
			entry("management", 8090, 8090)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			k := baseKube()
			k.Service = c.svc
			out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one("solmq", "spring: {}\n", &consolidate.Model{})})
			_, svc, ok := strings.Cut(out, "kind: Service\n")
			if !ok {
				t.Fatalf("no Service rendered:\n%s", out)
			}
			if want := "  ports:\n" + c.ports; !strings.HasSuffix(svc, want) {
				t.Errorf("want the Service ports\n%s\ngot\n%s", want, svc)
			}
			for _, no := range []string{"type:", "protocol:", "NodePort"} {
				if strings.Contains(svc, no) {
					t.Errorf("%q is not written until step 2:\n%s", no, svc)
				}
			}
		})
	}
}

// TestTeardownDropsTheNamespaceDocument pins what remove hands `kubectl delete
// -f -`: each object it is given, by kind and name alone, in the namespace and
// the order given -- and no Namespace. A manifest carrying one, piped to delete,
// deletes the namespace and cascades to every object inside it, including
// workloads this tool never deployed. apply needs the document; delete must not
// have it.
func TestTeardownDropsTheNamespaceDocument(t *testing.T) {
	k := baseKube()
	applyManifest := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	if !strings.Contains(applyManifest, "kind: Namespace") {
		t.Errorf("apply still needs the Namespace document, got:\n%s", applyManifest)
	}

	doc := func(api, kind, name string) string {
		return "apiVersion: " + api + "\nkind: " + kind + "\nmetadata:\n  name: " + name + "\n  namespace: ns\n"
	}
	objects := []nsgate.Object{
		{Kind: "Service", Name: "solmq"}, {Kind: "Deployment", Name: "solmq"},
		{Kind: "Secret", Name: "solmq-credentials"}, {Kind: "ConfigMap", Name: "solmq-config"},
	}
	want := strings.Join([]string{
		doc("v1", "Service", "solmq"),
		doc("apps/v1", "Deployment", "solmq"),
		doc("v1", "Secret", "solmq-credentials"),
		doc("v1", "ConfigMap", "solmq-config"),
	}, "---\n")
	if got := Teardown("ns", objects, ""); got != want {
		t.Errorf("Teardown =\n%s\nwant:\n%s", got, want)
	}
	if got := Teardown("ns", nil, ""); got != "" {
		t.Errorf("nothing to delete renders nothing, got:\n%s", got)
	}
}

// TestNamespaceManifestMatchesWhatRenderEmits: the manifest `generate kubernetes`
// writes starts with exactly the shared kube.NamespaceManifest text a deploy applies
// on its own, then a separator, so the two cannot drift.
func TestNamespaceManifestMatchesWhatRenderEmits(t *testing.T) {
	k := baseKube()
	full := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	shared, err := kube.NamespaceManifest(k.Namespace)
	if err != nil {
		t.Fatalf("kube.NamespaceManifest(%q): %v", k.Namespace, err)
	}
	if want := string(shared) + "---\n"; !strings.HasPrefix(full, want) {
		t.Errorf("Render should start with exactly kube.NamespaceManifest, got:\n%s\nwant prefix:\n%s", full, want)
	}
}

// TestRenderRefusesANamespaceThatIsNotALabel: validate refuses such a namespace
// first, and Render, writing the Namespace document through kube.NamespaceManifest,
// refuses it too: no manifest, and an error naming the namespace.
func TestRenderRefusesANamespaceThatIsNotALabel(t *testing.T) {
	k := baseKube()
	k.Namespace = "Bad_NS"
	out, err := Render(Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})})
	if err == nil || out != "" || !strings.Contains(err.Error(), `"Bad_NS"`) {
		t.Fatalf("Render = %q, %v, want no manifest and an error naming the namespace", out, err)
	}
}

// TestOmitNamespaceDropsOnlyTheNamespace: a deploy settles the namespace on its own
// (create it only when absent), so its manifest starts at the ConfigMap with no
// leading separator and carries everything else; `generate` leaves the flag off and
// keeps the Namespace first.
func TestOmitNamespaceDropsOnlyTheNamespace(t *testing.T) {
	k := baseKube()
	in := Input{Kube: k, Defaults: &spec.Defaults{}, Instance: one(k.Name, "x: 1\n", &consolidate.Model{})}
	withNS := mustRender(t, in)
	in.OmitNamespace = true
	out := mustRender(t, in)
	if strings.Contains(out, "kind: Namespace") || strings.HasPrefix(out, "---") {
		t.Fatalf("an omitted Namespace leaves no document and no leading separator, got:\n%s", out)
	}
	if !strings.HasPrefix(out, "apiVersion: v1\nkind: ConfigMap\n") {
		t.Errorf("the ConfigMap should come first, got:\n%s", out)
	}
	if _, want, _ := strings.Cut(withNS, "---\n"); out != want {
		t.Errorf("only the Namespace document may differ:\n%s\nwant:\n%s", out, want)
	}
}

// TestWrittenIsWhatTheRenderEmits: a deploy's permission probes are asked about
// the kinds one render writes, which is CreatedNames narrowed by the same
// conditions Render uses -- the Service only when service.ports lists a port, the
// credentials Secret only when the config references a credential, the stores
// Secret only when a store is carried in it, the image-pull Secret only when its
// pull secret is built.
func TestWrittenIsWhatTheRenderEmits(t *testing.T) {
	kinds := func(os []nsgate.Object) string {
		var parts []string
		for _, o := range os {
			parts = append(parts, o.Kind+"/"+o.Name)
		}
		return strings.Join(parts, " ")
	}
	k := baseKube()
	k.Libs = &spec.Libs{PVC: &spec.LibsPVC{Create: &spec.PVCCreate{Storage: "1Gi", NFS: spec.NFS{Server: "nfs1", Path: "/libs"}}}}
	in := Input{Kube: k, Image: pullAccount(), Defaults: &spec.Defaults{},
		Instance: one(k.Name, "x: 1\n", &consolidate.Model{Secrets: []consolidate.SecretRef{credentialRef}})}

	if got, want := kinds(Written(in)), "Deployment/solmq Service/solmq ConfigMap/solmq-config Secret/solmq-credentials PersistentVolumeClaim/solmq-libs"; got != want {
		t.Errorf("a deploy with no store and no pull secret written = %s, want %s", got, want)
	}
	in.Stores = []StoreFile{{Name: "mq-ca", Base64: "QUJD"}}
	in.ImagePull = &PullSecret{Name: "solmq-image-pull", DockerConfigJSON: "e30="}
	if got, want := kinds(Written(in)), "Deployment/solmq Service/solmq ConfigMap/solmq-config Secret/solmq-credentials Secret/solmq-stores Secret/solmq-image-pull PersistentVolumeClaim/solmq-libs"; got != want {
		t.Errorf("a deploy carrying a store and a pull secret written = %s, want %s", got, want)
	}
	in.Kube.Service.Ports = nil
	if got := kinds(Written(in)); strings.Contains(got, "Service") {
		t.Errorf("no service.ports, so no Service is written, got %s", got)
	}
	// A config referencing no credential has no credentials Secret to write, and
	// an image block with no account no pull Secret; the store still carried
	// keeps the stores Secret.
	in.Instance.Model, in.Image, in.ImagePull = &consolidate.Model{}, nil, nil
	if got, want := kinds(Written(in)), "Deployment/solmq ConfigMap/solmq-config Secret/solmq-stores PersistentVolumeClaim/solmq-libs"; got != want {
		t.Errorf("a deploy with no credential and no registry account written = %s, want %s", got, want)
	}
}

// TestTeardownPutsTheVolumeAfterItsClaim: the libs PersistentVolume,
// cluster-scoped, is written right after its claim and with no namespace, and
// only when one is given -- an instance that made none is never asked the
// cluster-wide permission deleting it needs.
func TestTeardownPutsTheVolumeAfterItsClaim(t *testing.T) {
	objects := []nsgate.Object{
		{Kind: "Deployment", Name: "solmq"}, {Kind: "PersistentVolumeClaim", Name: "solmq-libs"}, {Kind: "ConfigMap", Name: "solmq-config"},
	}
	pv := spec.LibsPVName("ns", "solmq-libs")
	del := Teardown("ns", objects, pv)
	want := "  name: solmq-libs\n  namespace: ns\n---\napiVersion: v1\nkind: PersistentVolume\nmetadata:\n  name: " + pv + "\n---\napiVersion: v1\nkind: ConfigMap\n"
	if !strings.Contains(del, want) {
		t.Errorf("the PersistentVolume follows its claim, with no namespace:\n%s", del)
	}
	if !before(del, "kind: Deployment", "kind: PersistentVolumeClaim") || strings.Count(del, "---\n") != 3 {
		t.Errorf("the order given is kept, one separator between documents:\n%s", del)
	}
	if del = Teardown("ns", objects, ""); strings.Contains(del, "kind: PersistentVolume\n") {
		t.Errorf("no volume given, so none is written:\n%s", del)
	}
}

// TestTeardownNamesSecretsOnly pins that a teardown carries names and nothing
// else: every line is an apiVersion, a kind, the metadata key, a name, a
// namespace or a separator -- no type, no data, no spec -- so remove resolves no
// credential and opens no store to write one.
func TestTeardownNamesSecretsOnly(t *testing.T) {
	objects := []nsgate.Object{
		{Kind: "Deployment", Name: "solmq"}, {Kind: "PersistentVolumeClaim", Name: "solmq-libs"},
		{Kind: "Secret", Name: "solmq-image-pull"}, {Kind: "Secret", Name: "solmq-stores"}, {Kind: "Secret", Name: "solmq-credentials"},
		{Kind: "ConfigMap", Name: "solmq-config"},
	}
	del := Teardown("ns", objects, spec.LibsPVName("ns", "solmq-libs"))
	for _, ln := range strings.Split(strings.TrimSuffix(del, "\n"), "\n") {
		switch {
		case ln == "---", ln == "metadata:",
			strings.HasPrefix(ln, "apiVersion: "), strings.HasPrefix(ln, "kind: "),
			strings.HasPrefix(ln, "  name: "), strings.HasPrefix(ln, "  namespace: "):
		default:
			t.Errorf("a teardown carries names only, found %q in:\n%s", ln, del)
		}
	}
	for _, own := range []string{"solmq-image-pull", "solmq-stores", "solmq-credentials"} {
		if !strings.Contains(del, "kind: Secret\nmetadata:\n  name: "+own+"\n  namespace: ns\n") {
			t.Errorf("teardown missing the name-only Secret %s:\n%s", own, del)
		}
	}
}

// TestCredentialsSecretFollowsTheConfig pins when the tool's credentials
// Secret exists: it is built and mounted only when the config references a
// credential, and a Secret the operator names is mounted whatever the config
// holds, and never rendered.
func TestCredentialsSecretFollowsTheConfig(t *testing.T) {
	render := func(k *spec.Kubernetes, kvs []KV, m *consolidate.Model) string {
		return mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, CredKVs: kvs, Instance: one(k.Name, "x: 1\n", m)})
	}
	refs := &consolidate.Model{Secrets: []consolidate.SecretRef{credentialRef}}
	const secretDoc = "kind: Secret\nmetadata:\n  name: solmq-credentials\n"
	const volume = "secretName: solmq-credentials\n"

	out := render(baseKube(), []KV{{Key: "SOL_PASSWORD", Val: "x"}}, refs)
	for _, want := range []string{secretDoc + "  namespace: ns\ntype: Opaque\nstringData:\n  SOL_PASSWORD: \"x\"\n", volume, "mountPath: " + SecretsMountPath} {
		if !strings.Contains(out, want) {
			t.Errorf("a referenced credential builds and mounts the Secret, missing %q:\n%s", want, out)
		}
	}
	out = render(baseKube(), nil, &consolidate.Model{})
	for _, no := range []string{"solmq-credentials", "- name: secrets", "mountPath: " + SecretsMountPath} {
		if strings.Contains(out, no) {
			t.Errorf("no credential referenced, so no credentials Secret and no mount, found %q:\n%s", no, out)
		}
	}
	k := baseKube()
	k.Secrets.Credentials.Existing = "my-creds"
	out = render(k, nil, &consolidate.Model{})
	if !strings.Contains(out, "secretName: my-creds\n") || strings.Contains(out, "kind: Secret") {
		t.Errorf("an operator's Secret is mounted and never rendered:\n%s", out)
	}
}

// before reports whether a appears ahead of b in s. Both must be present.
func before(s, a, b string) bool {
	i, j := strings.Index(s, a), strings.Index(s, b)
	return i >= 0 && j >= 0 && i < j
}

// TestLibsPVNameIsNamespaced is the root-cause test: a PersistentVolume is
// cluster-scoped, so two releases that pick the same libs.pvc.create.name in
// different namespaces must not derive the same PV name. They did, and the
// second apply rebound the volume out from under the first.
func TestLibsPVNameIsNamespaced(t *testing.T) {
	a := spec.LibsPVName("team-a", "jar-libs-pvc")
	b := spec.LibsPVName("team-b", "jar-libs-pvc")
	if a == b {
		t.Fatalf("two namespaces must not share a PV name, both got %q", a)
	}
	for _, n := range []string{a, b} {
		if !strings.HasSuffix(n, "-pv") {
			t.Errorf("%q should be suffixed -pv", n)
		}
	}
	if !strings.Contains(a, "team-a") {
		t.Errorf("%q should carry the namespace", a)
	}
}

// TestRenderDeploymentHostAliases pins the pod spec's hostAliases: one item
// per entry with its names listed, IPv6 quoted, written after the image pull
// secrets and before the node selector, and absent when unset.
func TestRenderDeploymentHostAliases(t *testing.T) {
	k := baseKube()
	k.Placement.NodeSelector = map[string]string{"zone": "a"}
	inst := one(k.Name, "x: 1\n", &consolidate.Model{})
	inst.ExtraHosts = []spec.ExtraHost{
		{IP: "10.0.0.5", Hostnames: []string{"mq1.internal", "mq1"}},
		{IP: "2001:db8::5", Hostnames: []string{"mq2"}},
	}
	out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: inst})
	want := "      automountServiceAccountToken: false\n" +
		"      hostAliases:\n" +
		"        - ip: \"10.0.0.5\"\n" +
		"          hostnames:\n" +
		"            - \"mq1.internal\"\n" +
		"            - \"mq1\"\n" +
		"        - ip: \"2001:db8::5\"\n" +
		"          hostnames:\n" +
		"            - \"mq2\"\n" +
		"      nodeSelector:\n"
	if !strings.Contains(out, want) {
		t.Errorf("hostAliases missing or misplaced, want:\n%s\ngot:\n%s", want, out)
	}
	inst.ExtraHosts = nil
	if out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: inst}); strings.Contains(out, "hostAliases") {
		t.Errorf("no extra hosts set, so no hostAliases may be written:\n%s", out)
	}
}

// TestRenderDeploymentHostAliasesSkipsHostGateway pins that kubernetes has no
// host-gateway: that entry is left out while the address entries still render.
func TestRenderDeploymentHostAliasesSkipsHostGateway(t *testing.T) {
	k := baseKube()
	inst := one(k.Name, "x: 1\n", &consolidate.Model{})
	inst.ExtraHosts = []spec.ExtraHost{
		{IP: spec.HostGateway, Hostnames: []string{"host.docker.internal"}},
		{IP: "10.0.0.5", Hostnames: []string{"mq1"}},
	}
	out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: inst})
	if want := "      hostAliases:\n        - ip: \"10.0.0.5\"\n          hostnames:\n            - \"mq1\"\n"; !strings.Contains(out, want) {
		t.Errorf("the address entry must render, want:\n%s\ngot:\n%s", want, out)
	}
	if strings.Contains(out, "host-gateway") || strings.Contains(out, "host.docker.internal") {
		t.Errorf("the host-gateway entry must be left out:\n%s", out)
	}
}

// TestRenderDeploymentHostAliasesOnlyHostGateway pins that a list holding only
// host-gateway entries writes no hostAliases block at all.
func TestRenderDeploymentHostAliasesOnlyHostGateway(t *testing.T) {
	k := baseKube()
	inst := one(k.Name, "x: 1\n", &consolidate.Model{})
	inst.ExtraHosts = []spec.ExtraHost{{IP: spec.HostGateway, Hostnames: []string{"host.docker.internal"}}}
	if out := mustRender(t, Input{Kube: k, Defaults: &spec.Defaults{}, Instance: inst}); strings.Contains(out, "hostAliases") {
		t.Errorf("only host-gateway entries, so no hostAliases may be written:\n%s", out)
	}
}
