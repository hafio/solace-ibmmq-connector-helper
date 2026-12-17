package dockergen

import (
	"strconv"
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/envblock"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/logback"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusscript"
)

// appYAML1 exercises nested keys, a blank line, and a trailing newline so the
// block-scalar indentation and blank-line preservation are both covered.
const appYAML1 = `spring:
  application:
    name: solmq

logging:
  level: INFO
`

// statusScript1 exercises a blank line and a '$' in its text, which the status
// script's text keeps as written.
const statusScript1 = `#!/bin/sh
STATUS_URL="http://localhost:8080/actuator/health"

curl -fsS "$STATUS_URL"
`

// deployDigestLine is the label every service closes with: the deploy digest,
// filled by compose from deploy's environment.
const deployDigestLine = `      "solace-connector/deploy-sha256": "${_GEN_DEPLOY_SHA256:-}"` + "\n"

// storesDigestLine is the stores digest label, written only when a store is
// selected.
const storesDigestLine = `      "solace-connector/stores-sha256": "${_GEN_TLS_STORES_SHA256:-}"` + "\n"

// imageOf is the top-level image block with a name and a tag.
func imageOf(name, tag string) *spec.Image {
	return &spec.Image{Image: envblock.Image{ImageRef: envblock.ImageRef{Name: name, Tag: tag}}}
}

// boolPtr returns a pointer to a copy of b, for docker.readOnlyRoot.
func boolPtr(b bool) *bool { return &b }

// dockerInput is the shared small fixture: a docker section named name with
// every other key left to the defaults spec.DockerSet fills, the image img:1,
// and the two documents every service carries. A test sets what it exercises
// on the copy it gets.
func dockerInput(name string) Input {
	return Input{
		Image:    imageOf("img", "1"),
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: name}},
		Instance: Instance{AppYAML: "k: v\n", StatusScript: "echo ok\n", LeaderMode: spec.LeaderStandalone},
	}
}

// minimalDockerInput is the smallest valid compose input with a published
// port: no creds, stores, libs, timezone or MQ TLS, so anything the syslog and
// resources cases assert is something their own block added.
func minimalDockerInput() Input {
	return Input{
		Image: imageOf("solace/connector", "9.9"),
		Docker: &spec.Docker{
			Docker:  envblock.Docker{CLI: "docker", Name: "solmq-connector"},
			Network: envblock.Network{Ports: []string{"8090"}},
		},
		Instance: Instance{AppYAML: "x: 1\n", StatusScript: "#!/bin/sh\n"},
	}
}

// render is Render for a fixture that must render: an error fails the test.
func render(t *testing.T, in Input) string {
	t.Helper()
	out, err := Render(in)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	return out
}

// TestRenderFull_WithEverything is the primary full-string golden, the module's
// exact bytes: a single instance with creds (a per-service secrets list plus a
// top-level environment-provider secrets block -- never an env_file), a store
// mount, a libs mount, MQTLS, ports, a timezone, an explicit restart and project,
// and the default non-root runAs, with the posture, the read-only root and its
// /tmp tmpfs, and the ownership labels every service carries.
func TestRenderFull_WithEverything(t *testing.T) {
	in := Input{
		Image:    imageOf("solace/solace-pubsub-connector-ibmmq", "2.13.0"),
		Timezone: "Asia/Singapore",
		Docker: &spec.Docker{
			Docker: envblock.Docker{
				Name:        "solmq-connector",
				ProjectName: "connectors-prod",
				Restart:     "unless-stopped",
			},
			Network: envblock.Network{Ports: []string{"8090", "8080:8091"}},
		},
		Instance: Instance{
			AppYAML:      appYAML1,
			MQTLS:        true,
			StatusScript: statusScript1,
			LeaderMode:   spec.LeaderActiveActive,
		},
		Secrets: []string{"SOLACE_CLIENT_USERNAME", "SOLACE_CLIENT_PASSWORD", "TRUSTSTORE_PASSWORD"},
		Stores: []Mount{
			{Source: "/abs/certs/truststore.jks", Target: "/app/external/classpath/truststores/truststore"},
		},
		Libs: &Mount{Source: "/abs/libs", Target: "/app/external/libs"},
	}

	want := `name: "connectors-prod"
services:
  "solmq-connector":
    image: "solace/solace-pubsub-connector-ibmmq:2.13.0"
    pull_policy: "missing"
    container_name: "solmq-connector"
    user: "1000:0"
    restart: "unless-stopped"
    privileged: false
    cap_drop:
    - ALL
    security_opt:
    - no-new-privileges=true
    read_only: true
    tmpfs:
    - "/tmp"
    networks:
    - default
    ports:
    - "8090:8090"
    - "8080:8091"
    environment:
      "TZ": "Asia/Singapore"
      "JAVA_TOOL_OPTIONS": "-Dcom.ibm.mq.cfg.useIBMCipherMappings=false"
    secrets:
    - source: "SOLACE_CLIENT_USERNAME"
      target: "/app/external/var/secrets/SOLACE_CLIENT_USERNAME"
    - source: "SOLACE_CLIENT_PASSWORD"
      target: "/app/external/var/secrets/SOLACE_CLIENT_PASSWORD"
    - source: "TRUSTSTORE_PASSWORD"
      target: "/app/external/var/secrets/TRUSTSTORE_PASSWORD"
    - source: "solmq-connector-app"
      target: "/app/external/spring/config/application.yml"
    - source: "solmq-connector-status"
      target: "/app/external/.status-script"
    volumes:
    - "/abs/certs/truststore.jks:/app/external/classpath/truststores/truststore:ro"
    - "/abs/libs:/app/external/libs:ro"
    healthcheck:
      test:
      - "CMD"
      - "sh"
      - "/app/external/.status-script"
      - "--health"
      interval: "30s"
      timeout: "10s"
      retries: 3
      start_period: "60s"
    labels:
      "app.kubernetes.io/managed-by": "solmq-conn-util"
      "services.solace.com/product": "solmq-conn-util"
      "services.solace.com/solution": "accelerator"
      "services.solace.com/developed-by": "apac-psg"
      "deploy.solace.com/instance": "solmq-connector"
      "solace-connector/le-mode": "active_active"
      "solace-connector/role": "active"
      "solace-connector/deploy-sha256": "${_GEN_DEPLOY_SHA256:-}"
networks:
  default:
    driver: bridge
secrets:
  "SOLACE_CLIENT_USERNAME":
    environment: "SOLACE_CLIENT_USERNAME"
  "SOLACE_CLIENT_PASSWORD":
    environment: "SOLACE_CLIENT_PASSWORD"
  "TRUSTSTORE_PASSWORD":
    environment: "TRUSTSTORE_PASSWORD"
  "solmq-connector-app":
    environment: "_GEN_APPLICATION_YML"
  "solmq-connector-status":
    environment: "_GEN_STATUS_SCRIPT"
`

	if got := render(t, in); got != want {
		t.Errorf("Render mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	if strings.Contains(want, "env_file") {
		t.Fatal("test fixture itself contains env_file -- fixture is stale")
	}
	// One instance means one service, so exactly one ports: block even though it
	// lists two ports -- pins the single-instance shape now that sharding (which
	// used to emit one ports: block per shard, each publishing the same host
	// port) is gone.
	if c := strings.Count(want, "ports:"); c != 1 {
		t.Errorf("ports: block count = %d, want 1", c)
	}
}

// TestRenderFull_Minimal is the second full-string golden, the module's exact
// bytes: no creds, no stores, no libs, MQTLS false, empty timezone, no ports and
// no restart, projectName, imagePullPolicy or readOnlyRoot, so every default
// shows -- the default compose project, pull_policy missing, restart always
// (the module's word for an unset one), the read-only root with its /tmp tmpfs
// and the project's default network -- and the ports, environment, secrets and
// volumes blocks are all omitted. runAs: default leaves out the user: line and
// nothing else of the posture.
func TestRenderFull_Minimal(t *testing.T) {
	in := Input{
		Image:    imageOf("img", "1"),
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: "solmq", RunAs: spec.RunAsDefault}},
		Instance: Instance{AppYAML: "key: value\n", MQTLS: false, StatusScript: "echo ok\n"},
	}

	want := `name: "solace-ibmmq-connectors"
services:
  "solmq":
    image: "img:1"
    pull_policy: "missing"
    container_name: "solmq"
    restart: "always"
    privileged: false
    cap_drop:
    - ALL
    security_opt:
    - no-new-privileges=true
    read_only: true
    tmpfs:
    - "/tmp"
    networks:
    - default
    secrets:
    - source: "solmq-app"
      target: "/app/external/spring/config/application.yml"
    - source: "solmq-status"
      target: "/app/external/.status-script"
    healthcheck:
      test:
      - "CMD"
      - "sh"
      - "/app/external/.status-script"
      - "--health"
      interval: "30s"
      timeout: "10s"
      retries: 3
      start_period: "60s"
    labels:
      "app.kubernetes.io/managed-by": "solmq-conn-util"
      "services.solace.com/product": "solmq-conn-util"
      "services.solace.com/solution": "accelerator"
      "services.solace.com/developed-by": "apac-psg"
      "deploy.solace.com/instance": "solmq"
      "solace-connector/le-mode": "standalone"
      "solace-connector/role": "active"
      "solace-connector/deploy-sha256": "${_GEN_DEPLOY_SHA256:-}"
networks:
  default:
    driver: bridge
secrets:
  "solmq-app":
    environment: "_GEN_APPLICATION_YML"
  "solmq-status":
    environment: "_GEN_STATUS_SCRIPT"
`

	if got := render(t, in); got != want {
		t.Errorf("Render mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// TestSecretsBranches covers the two secrets shapes directly: at least one
// credential (both the per-service secrets list and the top-level
// environment-provider block carry it, before the generated files) and none (the
// blocks hold the generated files alone, and no env_file line is ever emitted).
func TestSecretsBranches(t *testing.T) {
	in := dockerInput("s")
	in.Secrets = []string{"MQ_USER"}
	withSecret := render(t, in)
	// Long syntax with an absolute target: the short `- MQ_USER` form would put
	// the file in compose's own /run/secrets, which is the directory
	// spec.SecretsMountPath exists to stay off.
	if !strings.Contains(withSecret, "    secrets:\n    - source: \"MQ_USER\"\n      target: \""+spec.SecretsMountPath+"/MQ_USER\"\n    - source: \"s-app\"\n") {
		t.Errorf("per-service secrets list missing, not absolute-targeted or not before the files:\n%s", withSecret)
	}
	if !strings.Contains(withSecret, "secrets:\n  \"MQ_USER\":\n    environment: \"MQ_USER\"\n  \"s-app\":\n") {
		t.Errorf("top-level environment-provider secrets block missing:\n%s", withSecret)
	}

	noSecrets := render(t, dockerInput("s"))
	if strings.Contains(noSecrets, "MQ_USER") {
		t.Errorf("no credential should be named when Secrets is empty:\n%s", noSecrets)
	}
	if !strings.Contains(noSecrets, "secrets:\n  \"s-app\":\n    environment: \""+AppYAMLVar+"\"\n  \"s-status\":\n    environment: \""+StatusVar+"\"\n") {
		t.Errorf("the generated files alone fill the top-level secrets block:\n%s", noSecrets)
	}
	if strings.Contains(noSecrets, "env_file") {
		t.Error("env_file should never be emitted")
	}
}

// TestEnvironmentBranches covers the two single-key environment shapes.
func TestEnvironmentBranches(t *testing.T) {
	// TZ only (no MQTLS).
	in := dockerInput("s")
	in.Timezone = "UTC"
	tzOnly := render(t, in)
	if !strings.Contains(tzOnly, "    environment:\n      \"TZ\": \"UTC\"\n") {
		t.Errorf("TZ-only environment block missing:\n%s", tzOnly)
	}
	if strings.Contains(tzOnly, "JAVA_TOOL_OPTIONS") {
		t.Error("JAVA_TOOL_OPTIONS should be absent when MQTLS is false")
	}

	// MQTLS only (no timezone).
	in = dockerInput("s")
	in.Instance.MQTLS = true
	mqOnly := render(t, in)
	if !strings.Contains(mqOnly, `    environment:
      "JAVA_TOOL_OPTIONS": "-Dcom.ibm.mq.cfg.useIBMCipherMappings=false"
`) {
		t.Errorf("MQTLS-only environment block missing:\n%s", mqOnly)
	}
	if strings.Contains(mqOnly, `"TZ"`) {
		t.Error("TZ should be absent when timezone is empty")
	}
}

// TestComposeHoldsNoFileText checks that no line of a generated file reaches the
// compose document -- application.yml carries the status account's password --
// and that neither a content: key nor a configs: block is written.
func TestComposeHoldsNoFileText(t *testing.T) {
	const password = "hunter2-status-password"
	in := dockerInput("s")
	in.Instance.AppYAML = "root:\n  password: " + password + "\n\ntail: end\n"
	in.Instance.StatusScript = "#!/bin/sh\necho " + password + "\n"
	in.Syslog = &spec.Syslog{Host: "syslog.corp", Port: 514, Protocol: spec.SyslogUDP}
	in.Created = []CreatedStore{{Name: "ca", Secret: "_GEN_TLS_CA_STORE"}}
	out := render(t, in)
	for _, no := range []string{password, "tail: end", "root:", "echo ", "SyslogAppender", "base64 -d", "content:", "configs:"} {
		if strings.Contains(out, no) {
			t.Errorf("the compose document holds %q:\n%s", no, out)
		}
	}
}

// TestStoresOnlyAndLibsOnly covers the two partial-volumes shapes.
func TestStoresOnlyAndLibsOnly(t *testing.T) {
	in := dockerInput("s")
	in.Stores = []Mount{{Source: "/h/a.jks", Target: "/c/a.jks"}}
	if out := render(t, in); !strings.Contains(out, "    volumes:\n    - \"/h/a.jks:/c/a.jks:ro\"\n    healthcheck:\n") {
		t.Errorf("stores-only volumes missing:\n%s", out)
	}

	in = dockerInput("s")
	in.Libs = &Mount{Source: "/h/libs", Target: "/c/libs"}
	if out := render(t, in); !strings.Contains(out, "    volumes:\n    - \"/h/libs:/c/libs:ro\"\n    healthcheck:\n") {
		t.Errorf("libs-only volumes missing:\n%s", out)
	}
}

// TestLabelsPerMode covers the tool's labels for every leader-election mode:
// le-mode is always emitted, and role: active is added for standalone and
// active_active but withheld for active_standby, whose role is only knowable
// live from the actuator. An empty mode defaults to standalone. Both follow
// the module's five ownership labels.
func TestLabelsPerMode(t *testing.T) {
	tests := []struct {
		name     string
		mode     string
		wantMode string
		wantRole bool
	}{
		{"empty defaults to standalone", "", spec.LeaderStandalone, true},
		{"standalone", spec.LeaderStandalone, spec.LeaderStandalone, true},
		{"active_active", spec.LeaderActiveActive, spec.LeaderActiveActive, true},
		{"active_standby", spec.LeaderActiveStby, spec.LeaderActiveStby, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := dockerInput("s")
			in.Instance.LeaderMode = tt.mode
			out := render(t, in)
			wantModeLine := "      \"deploy.solace.com/instance\": \"s\"\n      " + strconv.Quote(spec.LabelModeKey) + ": " +
				strconv.Quote(tt.wantMode) + "\n"
			if !strings.Contains(out, wantModeLine) {
				t.Errorf("le-mode label missing or wrong:\n%s", out)
			}
			roleLine := "      " + strconv.Quote(spec.LabelRoleKey) + ": " + strconv.Quote(spec.LabelRoleActive) + "\n"
			if got := strings.Contains(out, roleLine); got != tt.wantRole {
				t.Errorf("role label present = %v, want %v:\n%s", got, tt.wantRole, out)
			}
		})
	}
}

// TestJavaOptionsEnvironment covers the javaOptions: block on compose: both
// variables land in the service environment, the MQ TLS flag stays first in
// JAVA_TOOL_OPTIONS with the operator's options after it, JDK_JAVA_OPTIONS
// never carries the TLS flag, and a block with nothing in it adds nothing.
func TestJavaOptionsEnvironment(t *testing.T) {
	renderJava := func(mqTLS bool, j *spec.JavaOptions) string {
		in := dockerInput("s")
		in.Instance.MQTLS, in.Instance.JavaOptions = mqTLS, j
		return render(t, in)
	}

	both := renderJava(true, &spec.JavaOptions{Tool: "-Xms512m\n-Xmx1g", JDK: "--add-opens=java.base/java.lang=ALL-UNNAMED"})
	want := "    environment:\n" +
		`      "JAVA_TOOL_OPTIONS": "-Dcom.ibm.mq.cfg.useIBMCipherMappings=false -Xms512m -Xmx1g"` + "\n" +
		`      "JDK_JAVA_OPTIONS": "--add-opens=java.base/java.lang=ALL-UNNAMED"` + "\n"
	if !strings.Contains(both, want) {
		t.Errorf("environment block missing or wrong, want:\n%s\ngot:\n%s", want, both)
	}

	// No TLS and no timezone: the operator's options alone are enough to open
	// the environment block, and the TLS flag does not appear.
	jdkOnly := renderJava(false, &spec.JavaOptions{JDK: "-Duser.language=en"})
	if !strings.Contains(jdkOnly, "    environment:\n      \"JDK_JAVA_OPTIONS\": \"-Duser.language=en\"\n") {
		t.Errorf("jdk-only environment block missing:\n%s", jdkOnly)
	}
	if strings.Contains(jdkOnly, "JAVA_TOOL_OPTIONS") {
		t.Errorf("JAVA_TOOL_OPTIONS must be absent with no TLS and no tool options:\n%s", jdkOnly)
	}

	if empty := renderJava(false, &spec.JavaOptions{Tool: " ", JDK: "\n"}); strings.Contains(empty, "environment:\n") {
		t.Errorf("a javaOptions block with nothing in it must not open an environment block:\n%s", empty)
	}
}

// TestStatusScriptSecretSourceAndTarget covers the status script's secret: the
// service references <name>-status and mounts it at
// /app/external/.status-script, and the top-level entry reads it from its variable.
func TestStatusScriptSecretSourceAndTarget(t *testing.T) {
	out := render(t, dockerInput("solmq"))
	if !strings.Contains(out, "    - source: \"solmq-status\"\n      target: \"/app/external/.status-script\"\n") {
		t.Errorf("status secret source/target pair missing:\n%s", out)
	}
	if !strings.Contains(out, "  \"solmq-status\":\n    environment: \"_GEN_STATUS_SCRIPT\"\n") {
		t.Errorf("top-level solmq-status secret entry missing:\n%s", out)
	}
}

// TestHealthcheckRunsTheStatusScript covers the healthcheck block. Without it
// docker populates no .State.Health, and `status container` can only report
// n/a in the HEALTH column -- which is the defect this block exists to fix.
//
// Every field is built from the statusscript constants rather than a literal,
// so the compose check, the quadlet Health* keys and the kubernetes readiness
// probe cannot drift apart.
func TestHealthcheckRunsTheStatusScript(t *testing.T) {
	out := render(t, dockerInput("solmq"))

	want := "    healthcheck:\n      test:\n      - \"CMD\"\n"
	for _, tok := range []string{statusscript.HealthShell, statusscript.ContainerPath, statusscript.HealthArg} {
		want += "      - " + strconv.Quote(tok) + "\n"
	}
	want += "      interval: \"" + strconv.Itoa(statusscript.HealthIntervalSeconds) + "s\"\n" +
		"      timeout: \"" + strconv.Itoa(statusscript.HealthTimeoutSeconds) + "s\"\n" +
		"      retries: " + strconv.Itoa(statusscript.HealthRetries) + "\n" +
		"      start_period: \"" + strconv.Itoa(statusscript.HealthStartPeriodSeconds) + "s\"\n"
	if !strings.Contains(out, want) {
		t.Errorf("healthcheck block missing:\nwant:\n%s\ngot:\n%s", want, out)
	}
	// The exec form, so compose's own interpolation has no shell string to
	// reinterpret, and no restart behaviour: the check reports, the operator
	// decides.
	if strings.Contains(out, "CMD-SHELL") {
		t.Errorf("healthcheck should use the exec form, not CMD-SHELL:\n%s", out)
	}
	// The check execs a path the secrets list is what mounts, so the two can
	// never be emitted apart.
	if !strings.Contains(out, "target: \""+statusscript.ContainerPath+"\"\n") {
		t.Errorf("healthcheck references %s but nothing mounts it:\n%s", statusscript.ContainerPath, out)
	}
}

// TestFilesCarryTheTextVerbatim checks Files hands deploy each file's text as it
// is: nothing is escaped for compose, which reads a secret's text from the
// environment and interpolates none of it. The status script's '$' and
// application.yml's placeholders arrive as written.
func TestFilesCarryTheTextVerbatim(t *testing.T) {
	in := dockerInput("s")
	in.Instance.AppYAML = "k: $LITERAL\nu: ${LOCAL_USER}\n"
	in.Instance.StatusScript = statusScript1
	files := Files(in)
	if len(files) != 2 || files[0].Text != in.Instance.AppYAML || files[1].Text != statusScript1 {
		t.Errorf("Files = %+v, want the two texts verbatim", files)
	}
}

// TestFilesAreHeldUnderTheReservedVariables covers the variable of each file:
// the application.yml and the status script always, the logback config with
// syslog, the stores script with a created store, in that order, each named
// from the reserved prefix, distinct from every credential's and created
// store's variable, and the one the compose document's top-level secret reads
// the text from.
func TestFilesAreHeldUnderTheReservedVariables(t *testing.T) {
	in := dockerInput("s")
	in.Syslog = &spec.Syslog{Host: "h", Port: 514, Protocol: spec.SyslogTCP}
	in.Created = []CreatedStore{{Name: "ca", Secret: "_GEN_TLS_CA_STORE"}}
	files := Files(in)
	wantVars := []string{"_GEN_APPLICATION_YML", "_GEN_STATUS_SCRIPT", "_GEN_LOGBACK", "_GEN_STORES_INIT"}
	wantWhat := []string{"application.yml", "status script", "logback config", "stores script"}
	if len(files) != len(wantVars) {
		t.Fatalf("Files = %+v, want four", files)
	}
	out := render(t, in)
	for i, f := range files {
		if f.Var != wantVars[i] || f.What != wantWhat[i] || !strings.HasPrefix(f.Var, spec.GeneratedNamePrefix) {
			t.Errorf("file %d = %s %q, want %s %q", i, f.Var, f.What, wantVars[i], wantWhat[i])
		}
		if f.Text == "" || !strings.Contains(out, "    environment: \""+f.Var+"\"\n") {
			t.Errorf("file %s: text empty or its secret does not read the variable:\n%s", f.Var, out)
		}
		if f.Var == "_GEN_TLS_CA_STORE" || f.Var == StoresDigestVar || f.Var == DeployDigestVar {
			t.Errorf("file %s takes the variable of a created store or a digest", f.What)
		}
	}
	if got := Files(dockerInput("s")); len(got) != 2 {
		t.Errorf("without syslog or a created store Files = %+v, want the two always present", got)
	}
	// Nothing of a file reaches the document, so no '$' of the scripts is escaped
	// there and the only interpolation left is the deploy digest label's.
	bare := strings.ReplaceAll(out, "${"+DeployDigestVar+":-}", "")
	bare = strings.ReplaceAll(bare, "${"+StoresDigestVar+":-}", "")
	if strings.Contains(bare, "$") {
		t.Errorf("a '$' survives in:\n%s", out)
	}
}

// TestAppYAMLSecretPlaceholdersAreNotInterpolated pins the security half of
// holding application.yml in a secret. The ${...} placeholders in it are
// Spring's, resolved from the configtree import of the secrets mount. The CLI
// hands the compose child those same names as environment entries so the
// secrets: environment provider can mount them, which would make an interpolated
// placeholder a plaintext credential in the document. The document holds none of
// application.yml, so none can be, and the text in Files keeps them intact.
func TestAppYAMLSecretPlaceholdersAreNotInterpolated(t *testing.T) {
	in := dockerInput("s")
	in.Instance.AppYAML = "client-username: ${LOCAL_SOLACE_CLIENT_USERNAME}\nclient-password: ${LOCAL_SOLACE_CLIENT_PASSWORD}\n"
	in.Secrets = []string{"LOCAL_SOLACE_CLIENT_USERNAME", "LOCAL_SOLACE_CLIENT_PASSWORD"}
	out := render(t, in)
	if strings.Contains(out, "client-username") || strings.Contains(out, "client-password") || strings.Contains(out, "${LOCAL_") {
		t.Errorf("no line of application.yml may reach the document:\n%s", out)
	}
	if got := Files(in)[0].Text; got != in.Instance.AppYAML {
		t.Errorf("the placeholders must survive to the container intact, got %q", got)
	}
	// The secrets blocks reference the same names and stay as they are:
	// those are compose's own, not Spring's.
	if !strings.Contains(out, "  \"LOCAL_SOLACE_CLIENT_USERNAME\":\n    environment: \"LOCAL_SOLACE_CLIENT_USERNAME\"\n") {
		t.Errorf("secrets provider entry should not be escaped:\n%s", out)
	}
}

// TestRenderSyslogAddsConfigAndEnv covers what the syslog hoist bought docker:
// before it, logging.syslog was a kubernetes-only key and a compose deployment
// got nothing at all.
//
// The logback config is a third file held in a compose secret, read from its
// variable -- the same mechanism application.yml and the status script use.
func TestRenderSyslogAddsConfigAndEnv(t *testing.T) {
	in := minimalDockerInput()
	in.Syslog = &spec.Syslog{Host: "syslog.corp", Port: 514, Protocol: spec.SyslogUDP}
	out := render(t, in)

	for _, want := range []string{
		"  \"solmq-connector-logback\":\n    environment: \"_GEN_LOGBACK\"\n",
		"- source: \"solmq-connector-logback\"\n      target: \"" + logback.ContainerPath + "\"\n",
		`"LOGGING_SYSLOG_APPNAME": "solmq-connector"`,
		`"LOGGING_SYSLOG_HOST": "syslog.corp"`,
		`"LOGGING_SYSLOG_PORT": "514"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("compose is missing %q, got:\n%s", want, out)
		}
	}
}

// TestRenderSyslogTCPUsesTheLogstashAppender pins that the protocol reaches the
// logback config: the two appenders have different classpath requirements, so
// rendering the wrong one fails at runtime rather than at generate time.
func TestRenderSyslogTCPUsesTheLogstashAppender(t *testing.T) {
	in := minimalDockerInput()
	in.Syslog = &spec.Syslog{Host: "syslog.corp", Port: 6514, Protocol: spec.SyslogTCP}
	out := render(t, in)

	if got := Files(in)[2].Text; !strings.Contains(got, "LogstashTcpSocketAppender") {
		t.Errorf("tcp should carry the logstash appender in the logback config, got:\n%s", got)
	}
	if !strings.Contains(out, `"LOGGING_SYSLOG_PORT": "6514"`) {
		t.Errorf("the port must reach the environment, got:\n%s", out)
	}
}

// TestRenderWithoutSyslogEmitsNeither is the negative: no block, no config
// entry, no env vars, and no empty environment: key left behind.
func TestRenderWithoutSyslogEmitsNeither(t *testing.T) {
	out := render(t, minimalDockerInput())
	for _, no := range []string{"logback", "LOGGING_SYSLOG", "environment:\n"} {
		if strings.Contains(out, no) {
			t.Errorf("compose should not mention %q without a syslog block, got:\n%s", no, out)
		}
	}
}

// A service carrying created stores starts through the storescript -- handed
// the image's own command, since entrypoint: drops its CMD -- with the encoded
// stores mounted beside the credentials, the script as a secret, the
// in-memory store directory owned by the runAs identity as a second tmpfs
// after /tmp, and a stores label compose fills from deploy's environment so a
// changed store recreates the container. Every created store is a top-level
// secret read from the environment, after the credentials.
func TestRenderCreatedStores(t *testing.T) {
	in := dockerInput("solmq")
	in.Secrets = []string{"SOL_PASSWORD"}
	in.Stores = []Mount{{Source: "/h/mq-ca.p12", Target: "/app/external/classpath/truststores/mq-ca"}}
	in.Created = []CreatedStore{{Name: "solace-ca", Secret: "_GEN_TLS_SOLACE_CA_STORE"}}
	in.Digest = true
	out := render(t, in)
	for _, want := range []string{
		"    read_only: true\n" +
			"    entrypoint:\n" +
			"    - \"/bin/sh\"\n" +
			"    - \"/app/external/.stores-init\"\n" +
			"    command:\n" +
			"    - \"java\"\n" +
			"    - \"-cp\"\n" +
			"    - \"@/app/jib-classpath-file\"\n" +
			"    - \"com.solace.connector.jms.JmsConnector\"\n" +
			"    - \"--spring.config.additional-location=optional:file:/app/external/spring/config/,optional:file:/app/external/spring/config/*/\"\n" +
			"    tmpfs:\n" +
			"    - \"/tmp\"\n" +
			"    - \"/app/external/classpath/truststores:mode=0700,uid=1000,gid=0\"\n" +
			"    networks:\n",
		storesDigestLine + deployDigestLine,
		"    secrets:\n    - source: \"SOL_PASSWORD\"\n      target: \"/app/external/var/secrets/SOL_PASSWORD\"\n" +
			"    - source: \"_GEN_TLS_SOLACE_CA_STORE\"\n      target: \"/app/external/var/stores/solace-ca\"\n",
		"    - source: \"solmq-stores-init\"\n      target: \"/app/external/.stores-init\"\n",
		"    volumes:\n    - \"/h/mq-ca.p12:/app/external/classpath/truststores/mq-ca:ro\"\n",
		"  \"solmq-stores-init\":\n    environment: \"_GEN_STORES_INIT\"\n",
		"secrets:\n  \"SOL_PASSWORD\":\n    environment: \"SOL_PASSWORD\"\n" +
			"  \"_GEN_TLS_SOLACE_CA_STORE\":\n    environment: \"_GEN_TLS_SOLACE_CA_STORE\"\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("compose lacks %q:\n%s", want, out)
		}
	}
}

// With runAs: default the identity is the image's own, so the in-memory store
// directory names no uid or gid; without created stores nothing about the
// service changes but the /tmp tmpfs every read-only root keeps.
func TestRenderCreatedStoresRunAsImageAndNone(t *testing.T) {
	in := dockerInput("s")
	in.Docker.RunAs = spec.RunAsDefault
	in.Created = []CreatedStore{{Name: "ca", Secret: "_GEN_TLS_CA_STORE"}}
	if out := render(t, in); !strings.Contains(out, "    tmpfs:\n    - \"/tmp\"\n    - \"/app/external/classpath/truststores:mode=0700\"\n    networks:\n") {
		t.Errorf("runAs default tmpfs wrong:\n%s", out)
	}
	in.Created = nil
	out := render(t, in)
	for _, absent := range []string{"entrypoint:", "command:", "truststores:mode", "stores-init", "stores-sha256", "/app/external/var/stores"} {
		if strings.Contains(out, absent) {
			t.Errorf("no store selected, but the compose holds %q:\n%s", absent, out)
		}
	}
	// The deploy digest label does not depend on a store: it is what makes
	// compose notice a rotated credential.
	if !strings.Contains(out, deployDigestLine) {
		t.Errorf("every service carries the deploy digest label:\n%s", out)
	}
	// Existing stores alone: the digest label, with a default so a hand-run
	// compose up is silent, and nothing of the created-store machinery.
	in.Stores, in.Digest = []Mount{{Source: "/h/ca.p12", Target: "/app/external/classpath/truststores/ca"}}, true
	out = render(t, in)
	if !strings.Contains(out, storesDigestLine) {
		t.Errorf("existing stores carry the digest label:\n%s", out)
	}
	for _, absent := range []string{"entrypoint:", "command:", "truststores:mode", "stores-init", "/app/external/var/stores"} {
		if strings.Contains(out, absent) {
			t.Errorf("no created store, but the compose holds %q:\n%s", absent, out)
		}
	}
}

// TestRenderTmpfs pins the one tmpfs key a service carries: /tmp first
// whenever the root is read-only, then the created stores' directory owned by
// the runAs identity when stores are created, and no key at all for a writable
// root without created stores.
func TestRenderTmpfs(t *testing.T) {
	stores := []CreatedStore{{Name: "ca", Secret: "_GEN_TLS_CA_STORE"}}
	for _, c := range []struct {
		name    string
		root    *bool
		runAs   string
		created []CreatedStore
		want    string // the tmpfs key through the line after it; "" for none
	}{
		{"read-only root", nil, "", nil,
			"    read_only: true\n    tmpfs:\n    - \"/tmp\"\n    networks:\n"},
		{"read-only root with created stores", nil, "", stores,
			"    tmpfs:\n    - \"/tmp\"\n    - \"/app/external/classpath/truststores:mode=0700,uid=1000,gid=0\"\n    networks:\n"},
		{"a stated runAs owns the stores", nil, "2000:3000", stores,
			"    tmpfs:\n    - \"/tmp\"\n    - \"/app/external/classpath/truststores:mode=0700,uid=2000,gid=3000\"\n    networks:\n"},
		{"writable root", boolPtr(false), "", nil, ""},
		{"writable root with created stores", boolPtr(false), "", stores,
			"    tmpfs:\n    - \"/app/external/classpath/truststores:mode=0700,uid=1000,gid=0\"\n    networks:\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := dockerInput("s")
			in.Docker.ReadOnlyRoot, in.Docker.RunAs, in.Created = c.root, c.runAs, c.created
			out := render(t, in)
			if c.want == "" {
				if strings.Contains(out, "tmpfs:") || strings.Contains(out, "read_only:") {
					t.Errorf("a writable root without created stores writes no tmpfs and no read_only:\n%s", out)
				}
				return
			}
			if !strings.Contains(out, c.want) {
				t.Errorf("tmpfs wrong, want:\n%s\ngot:\n%s", c.want, out)
			}
			if c.root != nil && strings.Contains(out, "\"/tmp\"") {
				t.Errorf("a writable root needs no /tmp tmpfs:\n%s", out)
			}
		})
	}
}

// TestRenderRestartDefaultsToAlways pins the docker restart default: the tool
// fills none, and the module writes always for an unset restart; a stated one
// is written as given.
func TestRenderRestartDefaultsToAlways(t *testing.T) {
	in := dockerInput("s")
	if out := render(t, in); !strings.Contains(out, "    restart: \"always\"\n") {
		t.Errorf("an unset restart must be written as always:\n%s", out)
	}
	in.Docker.Restart = "unless-stopped"
	if out := render(t, in); !strings.Contains(out, "    restart: \"unless-stopped\"\n") {
		t.Errorf("a stated restart must be written as given:\n%s", out)
	}
}

// TestRenderDigestLabels pins the two digest labels: the stores digest only
// when a store is selected (Digest), and the deploy digest always, as the last
// label, which closes the service.
func TestRenderDigestLabels(t *testing.T) {
	in := dockerInput("s")
	out := render(t, in)
	if strings.Contains(out, spec.LabelStoresDigestKey) {
		t.Errorf("no store selected, so no stores digest label:\n%s", out)
	}
	if !strings.Contains(out, deployDigestLine+"networks:\n") {
		t.Errorf("the deploy digest label must close the service:\n%s", out)
	}
	in.Digest = true
	if out := render(t, in); !strings.Contains(out, "      \"solace-connector/role\": \"active\"\n"+storesDigestLine+deployDigestLine+"networks:\n") {
		t.Errorf("a selected store adds the stores digest label before the deploy digest:\n%s", out)
	}
}

// TestRenderRefusesWhatTheModuleRefuses pins the error path: a docker key the
// module's check refuses (no image, ports beside network mode host) and a value
// its compose renderer refuses (a secret name with a space) each return an
// error naming where, and no text at all.
func TestRenderRefusesWhatTheModuleRefuses(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*Input)
		want string
	}{
		{"no image", func(in *Input) { in.Image = nil }, "image.name"},
		{"ports beside network mode host", func(in *Input) {
			in.Docker.Network = envblock.Network{Mode: "host", Ports: []string{"8090"}}
		}, "docker.network.ports: is set while docker.network.mode is host"},
		{"a secret name compose refuses", func(in *Input) { in.Secrets = []string{"bad name"} },
			`compose: service "s": secrets[0].name`},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := dockerInput("s")
			c.edit(&in)
			out, err := Render(in)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("Render error = %v, want one naming %q", err, c.want)
			}
			if out != "" {
				t.Errorf("a refused render returns no text, got:\n%s", out)
			}
		})
	}
}

// TestRenderResources pins the limits' lines and place: right after the
// posture block and read_only, before the extras and the network, each only
// when set, and cpus a bare number where memory and cpuset are quoted strings.
func TestRenderResources(t *testing.T) {
	in := minimalDockerInput()
	in.Docker.Resources = spec.ContainerResources{Resources: envblock.Resources{CPUSet: "0-1", Memory: "1g"}, CPU: "1.5"}
	out := render(t, in)
	want := "    - no-new-privileges=true\n" +
		"    read_only: true\n" +
		"    mem_limit: \"1g\"\n" +
		"    cpus: 1.5\n" +
		"    cpuset: \"0-1\"\n" +
		"    tmpfs:\n"
	if !strings.Contains(out, want) {
		t.Errorf("limits missing or misplaced, want:\n%s\ngot:\n%s", want, out)
	}

	// Each key alone: the others write nothing.
	for _, c := range []struct {
		r    spec.ContainerResources
		want string
		gone []string
	}{
		{spec.ContainerResources{Resources: envblock.Resources{Memory: "512m"}}, "    mem_limit: \"512m\"\n", []string{"cpus:", "cpuset:"}},
		{spec.ContainerResources{CPU: "2"}, "    cpus: 2\n", []string{"mem_limit:", "cpuset:"}},
		{spec.ContainerResources{Resources: envblock.Resources{CPUSet: "0,2-3"}}, "    cpuset: \"0,2-3\"\n", []string{"mem_limit:", "cpus:"}},
	} {
		in := minimalDockerInput()
		in.Docker.Resources = c.r
		out := render(t, in)
		if !strings.Contains(out, c.want) {
			t.Errorf("%+v: missing %q:\n%s", c.r, c.want, out)
		}
		for _, g := range c.gone {
			if strings.Contains(out, g) {
				t.Errorf("%+v: %q must be absent:\n%s", c.r, g, out)
			}
		}
	}

	// Unset: no key at all.
	plain := render(t, minimalDockerInput())
	for _, g := range []string{"mem_limit:", "cpus:", "cpuset:", "extra_hosts:"} {
		if strings.Contains(plain, g) {
			t.Errorf("%q must be absent when unset:\n%s", g, plain)
		}
	}
}

// TestRenderNetworkPorts pins how each network.ports entry is published: as
// host:container, a bare port N as N:N, with a bind address (IPv6 in brackets)
// and a protocol kept when written, in the order listed, after the network.
func TestRenderNetworkPorts(t *testing.T) {
	in := minimalDockerInput()
	in.Docker.Network.Ports = []string{"8095", "127.0.0.1:8081:8090", "[::1]:9000:9000/udp", "8100-8101:9100-9101/tcp"}
	want := "    networks:\n" +
		"    - default\n" +
		"    ports:\n" +
		"    - \"8095:8095\"\n" +
		"    - \"127.0.0.1:8081:8090\"\n" +
		"    - \"[::1]:9000:9000/udp\"\n" +
		"    - \"8100-8101:9100-9101/tcp\"\n"
	if out := render(t, in); !strings.Contains(out, want) {
		t.Errorf("ports missing or wrong, want:\n%s\ngot:\n%s", want, out)
	}
	in.Docker.Network.Ports = nil
	if out := render(t, in); strings.Contains(out, "ports:") {
		t.Errorf("no network.ports, so nothing is published:\n%s", out)
	}
}

// TestRenderExtraHosts pins one host:ip item per hostname, after ports, with
// IPv4, IPv6 and host-gateway written as the first-colon split reads them.
func TestRenderExtraHosts(t *testing.T) {
	in := minimalDockerInput()
	in.ExtraHosts = []spec.ExtraHost{
		{IP: "10.0.0.5", Hostnames: []string{"mq1.internal", "mq1"}},
		{IP: "::1", Hostnames: []string{"loop6"}},
		{IP: spec.HostGateway, Hostnames: []string{"host.docker.internal"}},
	}
	out := render(t, in)
	want := "    extra_hosts:\n" +
		"    - \"mq1.internal:10.0.0.5\"\n" +
		"    - \"mq1:10.0.0.5\"\n" +
		"    - \"loop6:::1\"\n" +
		"    - \"host.docker.internal:host-gateway\"\n"
	if !strings.Contains(out, want) {
		t.Errorf("extra_hosts missing or wrong, want:\n%s\ngot:\n%s", want, out)
	}
	if strings.Index(out, "    ports:\n") > strings.Index(out, "    extra_hosts:\n") {
		t.Errorf("extra_hosts must follow ports:\n%s", out)
	}
	in.ExtraHosts = nil
	if out := render(t, in); strings.Contains(out, "extra_hosts") {
		t.Errorf("no extra hosts set, so no key may be written:\n%s", out)
	}
}
