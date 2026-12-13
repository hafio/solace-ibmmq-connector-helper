package spec

import (
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/envblock"
	"github.com/hafio/go-deploy-utility/envblock/envblocktest"
)

// ParseEnv's doc comment promises: "An empty/absent file yields a zero Env
// with default discovery (dir ".", "*")." Pin that contract exactly.
func TestParseEnvEmpty(t *testing.T) {
	e, err := ParseEnv([]byte(""))
	if err != nil {
		t.Fatal(err)
	}
	if e.Workflows == nil || e.Workflows.Dir != "." || e.Workflows.FilePattern != "*" {
		t.Errorf("workflows = %+v", e.Workflows)
	}
	if e.Kubernetes != nil || e.Docker != nil || e.Podman != nil {
		t.Errorf("sections should stay nil when absent: k=%+v d=%+v p=%+v", e.Kubernetes, e.Docker, e.Podman)
	}
	if e.Image != nil || e.JavaOptions != nil || e.ExtraHosts != nil || e.Timezone != "" {
		t.Errorf("top-level keys should stay unset when absent: image=%+v javaOptions=%+v extraHosts=%+v timezone=%q",
			e.Image, e.JavaOptions, e.ExtraHosts, e.Timezone)
	}
	if e.Management != (Management{}) || len(e.Security.Users) != 0 || e.LeaderElection.Present || e.TLS.Stores != nil {
		t.Errorf("defaults should be zero-valued: %+v", e.Defaults)
	}
}

func TestWorkflowsFromRawDefaultWhenAbsent(t *testing.T) {
	e, err := ParseEnv([]byte("docker:\n  name: x\n"))
	if err != nil {
		t.Fatal(err)
	}
	if e.Workflows.Dir != "." || e.Workflows.FilePattern != "*" {
		t.Errorf("workflows = %+v", e.Workflows)
	}
}

func TestWorkflowsFromRawDirOverride(t *testing.T) {
	e, err := ParseEnv([]byte("workflows:\n  dir: /custom/dir\n"))
	if err != nil {
		t.Fatal(err)
	}
	if e.Workflows.Dir != "/custom/dir" {
		t.Errorf("dir = %q want /custom/dir", e.Workflows.Dir)
	}
	if e.Workflows.FilePattern != "*" {
		t.Errorf("file pattern should stay default, got %q", e.Workflows.FilePattern)
	}
}

func TestWorkflowsFromRawFilePatternOverride(t *testing.T) {
	e, err := ParseEnv([]byte("workflows:\n  file_pattern: \"*.yaml\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if e.Workflows.FilePattern != "*.yaml" {
		t.Errorf("file pattern = %q want *.yaml", e.Workflows.FilePattern)
	}
	if e.Workflows.Dir != "." {
		t.Errorf("dir should stay default, got %q", e.Workflows.Dir)
	}
}

// TestParseEnvUnknownKeyRefused pins the strict decode: a key no struct names
// fails the load instead of being dropped in silence, and the message names it
// as a key -- never the Go type it was decoded into -- with the pages that list
// the keys and the renamed ones.
func TestParseEnvUnknownKeyRefused(t *testing.T) {
	_, err := ParseEnv([]byte("bogus-key: 1\ndocker:\n  name: x\n"))
	if err == nil {
		t.Fatal("an unknown top-level key must fail the load")
	}
	for _, want := range []string{
		"env.yaml: ", "the key bogus-key is not one this tool reads here",
		"docs/configuration.md", "docs/migration.md",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "not found in type") || strings.Contains(err.Error(), "spec.") {
		t.Errorf("error %q names a Go type", err)
	}
}

func TestParseEnvWrongScalarTypeErrors(t *testing.T) {
	_, err := ParseEnv([]byte("management:\n  port: not-a-number\n"))
	if err == nil {
		t.Fatal("expected error for non-integer management.port")
	}
	if !strings.Contains(err.Error(), "line 2: management.port takes a number") || !strings.HasPrefix(err.Error(), "env.yaml: ") {
		t.Errorf("error should name the key and the kind it takes: %v", err)
	}
	if strings.Contains(err.Error(), "docs/migration.md") {
		t.Errorf("a type error is not an unknown key: %v", err)
	}
}

// TestParseEnvWordsATypeError pins how a value of the wrong kind is told: the
// line, the key path it is written under -- a list entry by its index, an alias
// where it is used -- and the kind the key takes, never the value as written,
// never a Go type and never the decoder's words.
func TestParseEnvWordsATypeError(t *testing.T) {
	for _, c := range []struct{ name, doc, want string }{
		{"a string port", "kubernetes:\n  service:\n    ports:\n    - port: \"80x90\"\n", "line 4: kubernetes.service.ports[0].port takes a number"},
		{"a list where text is expected", "timezone:\n- Europe/Zurich\n", "line 2: timezone takes text"},
		{"a block where text is expected", "timezone:\n  zone: Europe/Zurich\n", "line 2: timezone takes text"},
		{"text where true or false is expected", "podman:\n  name: c\n  rootful: maybe\n", "line 3: podman.rootful takes true or false"},
		{"text where a block is expected", "image: Europe/Zurich\n", "line 1: image takes a block"},
		{"text where a list is expected", "extraHosts: Europe/Zurich\n", "line 1: extraHosts takes a list"},
		{"through an alias", "timezone: &z Europe/Zurich\nmanagement:\n  port: *z\n", "line 1: management.port takes a number"},
	} {
		_, err := ParseEnv([]byte(c.doc))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: ParseEnv error = %v, want it to contain %q", c.name, err, c.want)
			continue
		}
		for _, leak := range []string{"80x90", "Europe", "Zurich", "maybe", "cannot unmarshal", "!!", " int", "string", "bool", "spec.", "envblock", "[]"} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("%s: the error must not carry %q, got %v", c.name, leak, err)
			}
		}
	}
}

// TestRawEnvFollowsTheSharedKeys holds rawEnv to the module's tree of shared
// env keys: every common key at its path with its Go type, the sample document
// decoding into the right fields, an unknown key refused at every node the
// module defines, and no key of A's spelled like a key of an inlined block.
func TestRawEnvFollowsTheSharedKeys(t *testing.T) {
	envblocktest.Assert(t, envblocktest.Tool{
		New:    func() any { return &rawEnv{} },
		Decode: decodeEnv,
	})
}

// unknownKeyAt writes a block-style env.yaml holding envblocktest.UnknownKey at
// the dotted path, "" for the top level. A segment ending in [] is a list
// holding one entry, its dash at the column of its key.
func unknownKeyAt(path string) string {
	var b strings.Builder
	col, dash := 0, false
	line := func(text string) {
		if dash {
			b.WriteString(strings.Repeat(" ", col-2) + "- " + text)
			return
		}
		b.WriteString(strings.Repeat(" ", col) + text)
	}
	if path != "" {
		for _, seg := range strings.Split(path, ".") {
			name, entry := strings.CutSuffix(seg, "[]")
			line(name + ":\n")
			col, dash = col+2, entry
		}
	}
	line(envblocktest.UnknownKey + ": 1\n")
	return b.String()
}

// TestParseEnvRefusesAnUnknownKeyInEverySection pins strictness section by
// section: the strict decoder refuses the key with its own sentence, and a
// block read by a custom unmarshaler (tls, javaOptions) refuses it with the
// block's sentence, naming the key's path.
func TestParseEnvRefusesAnUnknownKeyInEverySection(t *testing.T) {
	strict := "the key " + envblocktest.UnknownKey + " is not one this tool reads here"
	for _, c := range []struct{ path, want string }{
		{"", strict},
		{"image", strict},
		{"extraHosts[]", strict},
		{"workflows", strict},
		{"logging", strict},
		{"logging.syslog", strict},
		{"management", strict},
		{"security", strict},
		{"security.users[]", strict},
		{"leaderElection", strict},
		{"connections.c", strict},
		{"docker", strict},
		{"docker.network", strict},
		{"docker.resources", strict},
		{"docker.libs", strict},
		{"podman", strict},
		{"podman.network", strict},
		{"podman.resources", strict},
		{"podman.libs", strict},
		{"kubernetes", strict},
		{"kubernetes.resources", strict},
		{"kubernetes.placement", strict},
		{"kubernetes.placement.tolerations[]", strict},
		{"kubernetes.service", strict},
		{"kubernetes.service.ports[]", strict},
		{"kubernetes.secrets", strict},
		{"kubernetes.secrets.credentials", strict},
		{"kubernetes.secrets.imagePull", strict},
		{"kubernetes.securityContext", strict},
		{"kubernetes.containerSecurity", strict},
		{"kubernetes.libs", strict},
		{"kubernetes.libs.pvc", strict},
		{"kubernetes.libs.pvc.create", strict},
		{"kubernetes.libs.pvc.create.nfs", strict},
		{"kubernetes.libs.download", strict},
		{"kubernetes.libs.download.image", strict},
		{"tls", "tls.zzNotAKey is not a key"},
		{"tls.stores.s", "tls.stores.s.zzNotAKey is not a store key"},
		{"tls.stores.s.create", "tls.stores.s.create.zzNotAKey is not a create key"},
		{"tls.stores.s.create.keys[]", "tls.stores.s.create.keys[0].zzNotAKey is not a key-entry key"},
		{"tls.stores.s.existing", "tls.stores.s.existing.zzNotAKey is not an existing key"},
		{"tls.stores.s.existing.secret", "tls.stores.s.existing.secret.zzNotAKey is not a secret key"},
		{"javaOptions", "javaOptions.zzNotAKey is not a key"},
	} {
		name := c.path
		if name == "" {
			name = "top level"
		}
		t.Run(name, func(t *testing.T) {
			doc := unknownKeyAt(c.path)
			_, err := ParseEnv([]byte(doc))
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.HasPrefix(err.Error(), "env.yaml: ") {
				t.Errorf("ParseEnv(%q) error = %v, want it to contain %q", doc, err, c.want)
			}
		})
	}
}

// TestParseEnvKeepsConnectorProperties pins the exception to strictness: a
// solace: or mq: block, and the inline leaderElection session, keep a key the
// tool does not read as a connector property (Side.Extra), and the blocks
// passed on as written (solaceDefaults, mqDefaults, logging.level,
// leaderElection.fail-over, kubernetes.placement.affinity) take any key.
func TestParseEnvKeepsConnectorProperties(t *testing.T) {
	e, err := ParseEnv([]byte(`connections:
  sol:
    solace:
      host: tcp://b
      zzNotAKey: 1
  qm:
    mq:
      conn-name: h(1414)
      zzNotAKey: 2
leaderElection:
  mode: active_standby
  queue: mgmt-q
  session:
    host: tcp://b
    zzNotAKey: 3
  fail-over:
    zzNotAKey: 4
solaceDefaults:
  zzNotAKey: 5
mqDefaults:
  zzNotAKey: 6
logging:
  level:
    zzNotAKey: INFO
kubernetes:
  placement:
    affinity:
      zzNotAKey: 7
`))
	if err != nil {
		t.Fatalf("ParseEnv: %v", err)
	}
	for _, c := range []struct {
		where string
		extra []string
	}{
		{"connections.sol.solace", extraKeyNames(e.Connections["sol"].Extra)},
		{"connections.qm.mq", extraKeyNames(e.Connections["qm"].Extra)},
		{"leaderElection.session", extraKeyNames(e.LeaderElection.Session.Extra)},
		{"leaderElection.fail-over", extraKeyNames(e.LeaderElection.FailOver)},
		{"solaceDefaults", extraKeyNames(e.SolaceDefaults)},
		{"mqDefaults", extraKeyNames(e.MQDefaults)},
		{"logging.level", extraKeyNames(e.LoggingLevel)},
		{"kubernetes.placement.affinity", extraKeyNames(&e.Kubernetes.Placement.Affinity)},
	} {
		if len(c.extra) != 1 || c.extra[0] != envblocktest.UnknownKey {
			t.Errorf("%s keys = %v, want [%s] kept as written", c.where, c.extra, envblocktest.UnknownKey)
		}
	}
}

// TestParseEnvRefusesRetiredKeys pins E2: a key this release renamed or
// removed is refused like any other unknown key, with the strict decoder's
// sentence (or the tls block's own), never read under its old name and never
// kept only to be refused by name.
func TestParseEnvRefusesRetiredKeys(t *testing.T) {
	strict := func(key string) string { return "the key " + key + " is not one this tool reads here" }
	for _, c := range []struct{ name, doc, want string }{
		{"java-options", "java-options:\n  tool: -Xmx1g\n", strict("java-options")},
		{"extra-hosts", "extra-hosts:\n- ip: 10.0.0.5\n", strict("extra-hosts")},
		{"leader-election", "leader-election:\n  mode: standalone\n", strict("leader-election")},
		{"solace-defaults", "solace-defaults:\n  connect-retries: -1\n", strict("solace-defaults")},
		{"mq-defaults", "mq-defaults:\n  application-name: fleet\n", strict("mq-defaults")},
		{"image.repo", "image:\n  repo: registry.internal\n", strict("repo")},
		{"image.user-env", "image:\n  user-env: REG_USER\n", strict("user-env")},
		{"image.pass-env", "image:\n  pass-env: REG_PASS\n", strict("pass-env")},
		{"docker.command", "docker:\n  command: docker --context foo\n", strict("command")},
		{"docker.ports", "docker:\n  ports:\n  - 8090\n", strict("ports")},
		{"docker.run-as", "docker:\n  run-as: image\n", strict("run-as")},
		{"docker.project-name", "docker:\n  project-name: p\n", strict("project-name")},
		{"docker.image", "docker:\n  image: old\n", strict("image")},
		{"docker.timezone", "docker:\n  timezone: UTC\n", strict("timezone")},
		{"docker.secrets", "docker:\n  secrets: {}\n", strict("secrets")},
		{"docker.stores", "docker:\n  stores: {}\n", strict("stores")},
		{"docker.libs.mount-path", "docker:\n  libs:\n    dir: /host/libs\n    mount-path: /custom/libs\n", strict("mount-path")},
		{"podman.command", "podman:\n  command: podman\n", strict("command")},
		{"podman.base-dir", "podman:\n  base-dir: /srv\n", strict("base-dir")},
		{"podman.mode", "podman:\n  mode: rootless\n", strict("mode")},
		{"podman.quadlet", "podman:\n  quadlet:\n    scope: system\n", strict("quadlet")},
		{"podman.ports", "podman:\n  ports:\n  - 8090\n", strict("ports")},
		{"podman.run-as", "podman:\n  run-as: \"2000:2000\"\n", strict("run-as")},
		{"kubernetes.command", "kubernetes:\n  command: kubectl\n", strict("command")},
		{"kubernetes.deployment", "kubernetes:\n  deployment:\n    name: c\n", strict("deployment")},
		{"kubernetes.run-as", "kubernetes:\n  run-as: \"1000:0\"\n", strict("run-as")},
		{"kubernetes.logging", "kubernetes:\n  logging:\n    syslog:\n      host: h\n", strict("logging")},
		{"kubernetes.resources.cpuset", "kubernetes:\n  resources:\n    cpuset: \"0\"\n", strict("cpuset")},
		{"kubernetes.service.enabled", "kubernetes:\n  service:\n    enabled: true\n", strict("enabled")},
		{"kubernetes.service.port", "kubernetes:\n  service:\n    port: 8090\n", strict("port")},
		{"kubernetes.secrets.stores", "kubernetes:\n  secrets:\n    stores:\n      create: true\n", strict("stores")},
		{"kubernetes.secrets.image-pull", "kubernetes:\n  secrets:\n    image-pull:\n      name: regcred\n", strict("image-pull")},
		{"kubernetes.secrets.credentials.create", "kubernetes:\n  secrets:\n    credentials:\n      create: true\n", strict("create")},
		{"kubernetes.libs.pvc.create.name", "kubernetes:\n  libs:\n    pvc:\n      create:\n        name: shared-libs\n", strict("name")},
		{"security.enabled", "security:\n  enabled: true\n", strict("enabled")},
		{"management.exposure", "management:\n  exposure: health\n", strict("exposure")},
		{"leaderElection.solace", "leaderElection:\n  mode: active_standby\n  solace:\n    host: tcp://b\n", strict("solace")},
		{"tls.truststore", "tls:\n  truststore:\n    file: t.jks\n", "tls.truststore is not a key"},
		{"tls.keystore", "tls:\n  keystore:\n    file: k.jks\n", "tls.keystore is not a key"},
		{"tls.stores.<n>.file", "tls:\n  stores:\n    mq-ca:\n      file: t.jks\n", "tls.stores.mq-ca.file is not a store key"},
		{"tls.stores.<n>.type", "tls:\n  stores:\n    mq-ca:\n      type: JKS\n", "tls.stores.mq-ca.type is not a store key"},
		// The download image is a registry/name/tag block now: the old one-string
		// form fails loud, told it is a block (TestParseEnvWordsAStringNowABlock).
		{"kubernetes.libs.download.image as one string", "kubernetes:\n  libs:\n    download:\n      image: busybox:1.37\n", "line 4: kubernetes.libs.download.image is a block in this release"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseEnv([]byte(c.doc))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("ParseEnv(%q) error = %v, want it to contain %q", c.doc, err, c.want)
			}
		})
	}
}

// TestParseEnvWordsAStringNowABlock pins the error for a key this release
// turned from one string into a block, written the old way: the key's path, the
// block's keys and the pointer to docs/migration.md, never the Go type the
// decoder names nor the value as written -- through an alias too, and beside an
// unknown key, which keeps its own words and the remedy. A type error on any
// other key is worded by its key and kind (TestParseEnvWordsATypeError).
func TestParseEnvWordsAStringNowABlock(t *testing.T) {
	const want = "line 4: kubernetes.libs.download.image is a block in this release, with the keys registry, name and tag, " +
		"each on a line of its own under it: docs/migration.md shows the old one-string form and the new"
	for _, c := range []struct{ name, doc, want string }{
		{"one string", "kubernetes:\n  libs:\n    download:\n      image: registry.internal/tools/busybox:1.37\n", want},
		{"short string", "kubernetes:\n  libs:\n    download:\n      image: bb\n", want},
		{"through an alias", "timezone: &img busybox:1.37\nkubernetes:\n  libs:\n    download:\n      image: *img\n", "line 1: kubernetes.libs.download.image is a block in this release"},
	} {
		_, err := ParseEnv([]byte(c.doc))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: ParseEnv error = %v, want it to contain %q", c.name, err, c.want)
			continue
		}
		for _, leak := range []string{"busybox", "registry.internal", "bb`", "ImageRef", "envblock", "cannot unmarshal", "A key this tool does not read"} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("%s: the error must not carry %q, got %v", c.name, leak, err)
			}
		}
	}
	_, err := ParseEnv([]byte("kubernetes:\n  libs:\n    download:\n      image: busybox:1.37\n  bogus: 1\n"))
	if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "line 5: the key bogus is not one this tool reads here") ||
		!strings.Contains(err.Error(), "A key this tool does not read is refused") {
		t.Errorf("beside an unknown key both are worded, with the remedy, got %v", err)
	}
	_, err = ParseEnv([]byte("timezone:\n  zone: UTC\n"))
	if err == nil || !strings.Contains(err.Error(), "line 2: timezone takes text") {
		t.Errorf("a type error on another key is worded by its key, got %v", err)
	}
}

// TestParseEnvExtraHostsAndResources reads the top-level extraHosts list in
// hostAliases' shape, and the resources block of each platform: the module's
// memory and cpuset with the tool's cpu beside them on docker and podman, and
// memory with cpu on kubernetes.
func TestParseEnvExtraHostsAndResources(t *testing.T) {
	e, err := ParseEnv([]byte(`extraHosts:
- ip: 10.0.0.5
  hostnames:
  - mq1.internal
  - mq1
- ip: host-gateway
  hostnames:
  - host.docker.internal
docker:
  resources:
    cpu: "1.5"
    cpuset: 0-1
    memory: 1g
podman:
  resources:
    cpu: "2"
    cpuset: 2,3
    memory: 512m
kubernetes:
  resources:
    cpu: "1"
    memory: 1Gi
`))
	if err != nil {
		t.Fatal(err)
	}
	want := []ExtraHost{
		{IP: "10.0.0.5", Hostnames: []string{"mq1.internal", "mq1"}},
		{IP: HostGateway, Hostnames: []string{"host.docker.internal"}},
	}
	if len(e.ExtraHosts) != 2 || e.ExtraHosts[0].IP != want[0].IP || strings.Join(e.ExtraHosts[0].Hostnames, ",") != "mq1.internal,mq1" ||
		e.ExtraHosts[1].IP != want[1].IP || strings.Join(e.ExtraHosts[1].Hostnames, ",") != "host.docker.internal" {
		t.Errorf("extraHosts = %+v, want %+v", e.ExtraHosts, want)
	}
	if got, want := e.Docker.Resources, (ContainerResources{Resources: envblock.Resources{Memory: "1g", CPUSet: "0-1"}, CPU: "1.5"}); got != want {
		t.Errorf("docker resources = %+v, want %+v", got, want)
	}
	if got, want := e.Podman.Resources, (ContainerResources{Resources: envblock.Resources{Memory: "512m", CPUSet: "2,3"}, CPU: "2"}); got != want {
		t.Errorf("podman resources = %+v, want %+v", got, want)
	}
	if got, want := e.Kubernetes.Resources, (KubeResources{KubeResources: envblock.KubeResources{Memory: "1Gi"}, CPU: "1"}); got != want {
		t.Errorf("kubernetes resources = %+v, want %+v", got, want)
	}
}

// TestParseEnvExtraHostsAndResourcesUnsetAreZero pins that leaving the keys
// out leaves them zero, which is what every renderer reads as "omit".
func TestParseEnvExtraHostsAndResourcesUnsetAreZero(t *testing.T) {
	e, err := ParseEnv([]byte("docker:\n  name: x\npodman:\n  name: y\n"))
	if err != nil {
		t.Fatal(err)
	}
	if e.ExtraHosts != nil {
		t.Errorf("extraHosts = %+v, want nil", e.ExtraHosts)
	}
	if e.Docker.Resources != (ContainerResources{}) || e.Podman.Resources != (ContainerResources{}) {
		t.Errorf("resources should be zero: docker=%+v podman=%+v", e.Docker.Resources, e.Podman.Resources)
	}
}

// TestParseEnvDefaultsPassTheModulesCheck pins the order of the load: ParseEnv
// fills every key the module's check expects stated, so a section that states
// nothing of its own -- beside the top-level image and the two Kubernetes names,
// which have no default -- passes the module's check on every platform.
func TestParseEnvDefaultsPassTheModulesCheck(t *testing.T) {
	e, err := ParseEnv([]byte(`image:
  name: solace/solace-pubsub-connector-ibmmq
  tag: 3.2.0
docker: {}
podman: {}
kubernetes:
  name: solmq
  namespace: ns
`))
	if err != nil {
		t.Fatal(err)
	}
	if ps := DockerSet(e.Image, e.Timezone, e.ExtraHosts, e.Docker).Check(); len(ps) != 0 {
		t.Errorf("docker problems = %v, want none once the defaults are filled", ps)
	}
	if ps := PodmanSet(e.Image, e.Timezone, e.ExtraHosts, e.Podman).Check(); len(ps) != 0 {
		t.Errorf("podman problems = %v, want none once the defaults are filled", ps)
	}
	if ps := KubernetesSet(e.Image, e.Timezone, e.ExtraHosts, e.Kubernetes).Check(); len(ps) != 0 {
		t.Errorf("kubernetes problems = %v, want none once the defaults are filled", ps)
	}
}
