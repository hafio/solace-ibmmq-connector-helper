package dockergen

import (
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/containerart/compose"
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

// statusScript1 exercises a blank line too, so the status config's content
// block is checked against the same blank-line-preservation behavior as
// application.yml's.
const statusScript1 = `#!/bin/sh
STATUS_URL="http://localhost:8080/actuator/health"

curl -fsS "$STATUS_URL"
`

// TestRenderFull_WithEverything is the primary full-string golden: a single
// instance with creds (rendered as a per-service secrets list plus a
// top-level environment-provider secrets block -- never an env_file), a store
// mount, a libs mount, MQTLS, ports, a timezone, and the default non-root
// runAs with the posture every service carries.
func TestRenderFull_WithEverything(t *testing.T) {
	in := Input{
		Docker: &spec.Docker{
			Docker: envblock.Docker{
				Name:        "solmq-connector",
				ProjectName: "solace-ibmmq-connectors",
				Restart:     "unless-stopped",
			},
			Network: envblock.Network{Ports: []string{"8090", "8080:8091"}},
		},
		Instance: Instance{
			Name:         "solmq-connector",
			Image:        "solace/solace-pubsub-connector-ibmmq:2.13.0",
			Timezone:     "Asia/Singapore",
			AppYAML:      appYAML1,
			MQTLS:        true,
			StatusScript: statusScript1,
			LeaderMode:   spec.LeaderActiveActive,
			RunAs:        spec.RunAsID{UID: 1000, GID: 0},
		},
		Secrets: []string{"SOLACE_CLIENT_USERNAME", "SOLACE_CLIENT_PASSWORD", "TRUSTSTORE_PASSWORD"},
		Stores: []Mount{
			{Source: "/abs/certs/truststore.jks", Target: "/app/external/classpath/truststores/truststore"},
		},
		Libs: &Mount{Source: "/abs/libs", Target: "/app/external/libs"},
	}

	want := `name: "solace-ibmmq-connectors"
services:
  "solmq-connector":
    image: solace/solace-pubsub-connector-ibmmq:2.13.0
    container_name: "solmq-connector"
    labels:
      solace-connector/le-mode: active_active
      solace-connector/role: active
      solace-connector/deploy-sha256: ${_GEN_DEPLOY_SHA256:-}
    restart: unless-stopped
    user: "1000:0"
    privileged: false
    cap_drop:
    - ALL
    security_opt:
    - no-new-privileges=true
    ports:
      - "8090:8090"
      - "8080:8091"
    environment:
      TZ: "Asia/Singapore"
      JAVA_TOOL_OPTIONS: "-Dcom.ibm.mq.cfg.useIBMCipherMappings=false"
    secrets:
      - source: "SOLACE_CLIENT_USERNAME"
        target: /app/external/var/secrets/SOLACE_CLIENT_USERNAME
      - source: "SOLACE_CLIENT_PASSWORD"
        target: /app/external/var/secrets/SOLACE_CLIENT_PASSWORD
      - source: "TRUSTSTORE_PASSWORD"
        target: /app/external/var/secrets/TRUSTSTORE_PASSWORD
    configs:
      - source: "solmq-connector-app"
        target: /app/external/spring/config/application.yml
      - source: "solmq-connector-status"
        target: /app/external/.status-script
    healthcheck:
      test: ["CMD", "sh", "/app/external/.status-script", "--health"]
      interval: 30s
      timeout: 10s
      retries: 3
      start_period: 60s
    volumes:
      - "/abs/certs/truststore.jks:/app/external/classpath/truststores/truststore:ro"
      - "/abs/libs:/app/external/libs:ro"
configs:
  "solmq-connector-app":
    content: |
      spring:
        application:
          name: solmq

      logging:
        level: INFO
  "solmq-connector-status":
    content: |
      #!/bin/sh
      STATUS_URL="http://localhost:8080/actuator/health"

      curl -fsS "$$STATUS_URL"
secrets:
  "SOLACE_CLIENT_USERNAME":
    environment: SOLACE_CLIENT_USERNAME
  "SOLACE_CLIENT_PASSWORD":
    environment: SOLACE_CLIENT_PASSWORD
  "TRUSTSTORE_PASSWORD":
    environment: TRUSTSTORE_PASSWORD
`

	if got := Render(in); got != want {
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

// TestRenderFull_Minimal is the second full-string golden: no creds, no stores,
// no libs, MQTLS false, empty timezone, no restart and no ports -- so the
// restart, ports, environment, secrets and volumes blocks are all omitted --
// and runAs: default, which leaves out the user: line and nothing else of the
// posture.
//
// It also carries no projectName, which is the other half of the pair with
// TestRenderFull_WithEverything: one full document pins the leading name: line,
// this one pins its absence, so both branches are covered byte-for-byte.
func TestRenderFull_Minimal(t *testing.T) {
	in := Input{
		Docker: &spec.Docker{
			Docker: envblock.Docker{Name: "solmq"},
		},
		Instance: Instance{Name: "solmq", Image: "img:1", AppYAML: "key: value\n", MQTLS: false, StatusScript: "echo ok\n", RunAs: spec.RunAsID{Image: true}},
	}

	want := `services:
  "solmq":
    image: img:1
    container_name: "solmq"
    labels:
      solace-connector/le-mode: standalone
      solace-connector/role: active
      solace-connector/deploy-sha256: ${_GEN_DEPLOY_SHA256:-}
    privileged: false
    cap_drop:
    - ALL
    security_opt:
    - no-new-privileges=true
    configs:
      - source: "solmq-app"
        target: /app/external/spring/config/application.yml
      - source: "solmq-status"
        target: /app/external/.status-script
    healthcheck:
      test: ["CMD", "sh", "/app/external/.status-script", "--health"]
      interval: 30s
      timeout: 10s
      retries: 3
      start_period: 60s
configs:
  "solmq-app":
    content: |
      key: value
  "solmq-status":
    content: |
      echo ok
`

	if got := Render(in); got != want {
		t.Errorf("Render mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// TestSecretsBranches covers the two secrets shapes directly: at least one
// secret (both the per-service secrets list and the top-level
// environment-provider block are emitted) and no secrets (neither block, nor
// any env_file line, is ever emitted).
func TestSecretsBranches(t *testing.T) {
	withSecret := Render(Input{
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: "s"}},
		Instance: Instance{Name: "s", Image: "img", AppYAML: "k: v\n", StatusScript: "echo ok\n", LeaderMode: spec.LeaderStandalone},
		Secrets:  []string{"MQ_USER"},
	})
	// Long syntax with an absolute target: the short `- MQ_USER` form would put
	// the file in compose's own /run/secrets, which is the directory
	// spec.SecretsMountPath exists to stay off.
	if !strings.Contains(withSecret, "    secrets:\n      - source: \"MQ_USER\"\n        target: "+spec.SecretsMountPath+"/MQ_USER\n") {
		t.Errorf("per-service secrets list missing or not absolute-targeted:\n%s", withSecret)
	}
	if !strings.Contains(withSecret, "secrets:\n  \"MQ_USER\":\n    environment: MQ_USER\n") {
		t.Errorf("top-level environment-provider secrets block missing:\n%s", withSecret)
	}

	noSecrets := Render(Input{
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: "s"}},
		Instance: Instance{Name: "s", Image: "img", AppYAML: "k: v\n", StatusScript: "echo ok\n", LeaderMode: spec.LeaderStandalone},
	})
	if strings.Contains(noSecrets, "secrets:") {
		t.Errorf("secrets block should be absent when Secrets is empty:\n%s", noSecrets)
	}
	if strings.Contains(noSecrets, "env_file") {
		t.Error("env_file should never be emitted")
	}
}

// TestEnvironmentBranches covers the two single-key environment shapes.
func TestEnvironmentBranches(t *testing.T) {
	// TZ only (no MQTLS).
	tzOnly := Render(Input{
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: "s"}},
		Instance: Instance{Name: "s", Image: "img", Timezone: "UTC", AppYAML: "k: v\n", MQTLS: false, StatusScript: "echo ok\n", LeaderMode: spec.LeaderStandalone},
	})
	if !strings.Contains(tzOnly, "    environment:\n      TZ: \"UTC\"\n") {
		t.Errorf("TZ-only environment block missing:\n%s", tzOnly)
	}
	if strings.Contains(tzOnly, "JAVA_TOOL_OPTIONS") {
		t.Error("JAVA_TOOL_OPTIONS should be absent when MQTLS is false")
	}

	// MQTLS only (no timezone).
	mqOnly := Render(Input{
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: "s"}},
		Instance: Instance{Name: "s", Image: "img", AppYAML: "k: v\n", MQTLS: true, StatusScript: "echo ok\n", LeaderMode: spec.LeaderStandalone},
	})
	if !strings.Contains(mqOnly, `    environment:
      JAVA_TOOL_OPTIONS: "-Dcom.ibm.mq.cfg.useIBMCipherMappings=false"
`) {
		t.Errorf("MQTLS-only environment block missing:\n%s", mqOnly)
	}
	if strings.Contains(mqOnly, "TZ:") {
		t.Error("TZ should be absent when timezone is empty")
	}
}

// TestContentIndentationAndBlankLines checks that inlined application.yml lines
// are indented 6 spaces under content: and that blank lines stay truly empty.
func TestContentIndentationAndBlankLines(t *testing.T) {
	out := Render(Input{
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: "s"}},
		Instance: Instance{Name: "s", Image: "img", AppYAML: "root:\n  child: v\n\ntail: end\n", StatusScript: "echo ok\n", LeaderMode: spec.LeaderStandalone},
	})
	// A nested line keeps its own indentation on top of the 6-space block indent.
	if !strings.Contains(out, "      root:\n        child: v\n") {
		t.Errorf("nested content not indented as expected:\n%s", out)
	}
	// The blank line is preserved with no spaces.
	if !strings.Contains(out, "        child: v\n\n      tail: end\n") {
		t.Errorf("blank line not preserved as empty:\n%s", out)
	}
	// No content line carries trailing spaces.
	for _, ln := range strings.Split(out, "\n") {
		if ln != strings.TrimRight(ln, " ") {
			t.Errorf("line has trailing spaces: %q", ln)
		}
	}
}

// TestStoresOnlyAndLibsOnly covers the two partial-volumes shapes.
func TestStoresOnlyAndLibsOnly(t *testing.T) {
	storesOnly := Render(Input{
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: "s"}},
		Instance: Instance{Name: "s", Image: "img", AppYAML: "k: v\n", StatusScript: "echo ok\n", LeaderMode: spec.LeaderStandalone},
		Stores:   []Mount{{Source: "/h/a.jks", Target: "/c/a.jks"}},
	})
	if !strings.Contains(storesOnly, "    volumes:\n      - \"/h/a.jks:/c/a.jks:ro\"\n") {
		t.Errorf("stores-only volumes missing:\n%s", storesOnly)
	}

	libsOnly := Render(Input{
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: "s"}},
		Instance: Instance{Name: "s", Image: "img", AppYAML: "k: v\n", StatusScript: "echo ok\n", LeaderMode: spec.LeaderStandalone},
		Libs:     &Mount{Source: "/h/libs", Target: "/c/libs"},
	})
	if !strings.Contains(libsOnly, "    volumes:\n      - \"/h/libs:/c/libs:ro\"\n") {
		t.Errorf("libs-only volumes missing:\n%s", libsOnly)
	}
}

// TestSplitLinesNoTrailingNewline covers the branch where the app.yml does not
// end in a newline, so no trailing empty element is dropped. The status
// config now renders after the app config, so this checks the app content is
// present rather than that it is the final block.
func TestSplitLinesNoTrailingNewline(t *testing.T) {
	out := Render(Input{
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: "s"}},
		Instance: Instance{Name: "s", Image: "img", AppYAML: "only: line", StatusScript: "echo ok\n", LeaderMode: spec.LeaderStandalone},
	})
	if !strings.Contains(out, "    content: |\n      only: line\n") {
		t.Errorf("no-trailing-newline content not rendered as expected:\n%s", out)
	}
}

// TestLabelsPerMode covers the labels block for every leader-election mode:
// le-mode is always emitted, and role: active is added for standalone and
// active_active but withheld for active_standby, whose role is only knowable
// live from the actuator. An empty mode defaults to standalone.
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
			out := Render(Input{
				Docker:   &spec.Docker{Docker: envblock.Docker{Name: "s"}},
				Instance: Instance{Name: "s", Image: "img", AppYAML: "k: v\n", StatusScript: "echo ok\n", LeaderMode: tt.mode},
			})
			wantModeLine := "    labels:\n      " + spec.LabelModeKey + ": " + tt.wantMode + "\n"
			if !strings.Contains(out, wantModeLine) {
				t.Errorf("le-mode label missing or wrong:\n%s", out)
			}
			roleLine := "      " + spec.LabelRoleKey + ": " + spec.LabelRoleActive + "\n"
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
	render := func(mqTLS bool, j *spec.JavaOptions) string {
		return Render(Input{
			Docker:   &spec.Docker{Docker: envblock.Docker{Name: "s"}},
			Instance: Instance{Name: "s", Image: "img", AppYAML: "k: v\n", MQTLS: mqTLS, StatusScript: "echo ok\n", LeaderMode: spec.LeaderStandalone, JavaOptions: j},
		})
	}

	both := render(true, &spec.JavaOptions{Tool: "-Xms512m\n-Xmx1g", JDK: "--add-opens=java.base/java.lang=ALL-UNNAMED"})
	want := "    environment:\n" +
		`      JAVA_TOOL_OPTIONS: "-Dcom.ibm.mq.cfg.useIBMCipherMappings=false -Xms512m -Xmx1g"` + "\n" +
		`      JDK_JAVA_OPTIONS: "--add-opens=java.base/java.lang=ALL-UNNAMED"` + "\n"
	if !strings.Contains(both, want) {
		t.Errorf("environment block missing or wrong, want:\n%s\ngot:\n%s", want, both)
	}

	// No TLS and no timezone: the operator's options alone are enough to open
	// the environment block, and the TLS flag does not appear.
	jdkOnly := render(false, &spec.JavaOptions{JDK: "-Duser.language=en"})
	if !strings.Contains(jdkOnly, "    environment:\n      JDK_JAVA_OPTIONS: \"-Duser.language=en\"\n") {
		t.Errorf("jdk-only environment block missing:\n%s", jdkOnly)
	}
	if strings.Contains(jdkOnly, "JAVA_TOOL_OPTIONS") {
		t.Errorf("JAVA_TOOL_OPTIONS must be absent with no TLS and no tool options:\n%s", jdkOnly)
	}

	if empty := render(false, &spec.JavaOptions{Tool: " ", JDK: "\n"}); strings.Contains(empty, "environment:") {
		t.Errorf("a javaOptions block with nothing in it must not open an environment block:\n%s", empty)
	}
}

// TestStatusScriptConfigSourceAndTarget covers the second configs entry: the
// service references <name>-status and mounts it at
// /app/external/.status-script.
func TestStatusScriptConfigSourceAndTarget(t *testing.T) {
	out := Render(Input{
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: "s"}},
		Instance: Instance{Name: "solmq", Image: "img", AppYAML: "k: v\n", StatusScript: "echo ok\n", LeaderMode: spec.LeaderStandalone},
	})
	if !strings.Contains(out, "      - source: \"solmq-status\"\n        target: /app/external/.status-script\n") {
		t.Errorf("status config source/target pair missing:\n%s", out)
	}
	if !strings.Contains(out, "  \"solmq-status\":\n    content: |\n") {
		t.Errorf("top-level solmq-status config entry missing:\n%s", out)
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
	out := Render(Input{
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: "s"}},
		Instance: Instance{Name: "solmq", Image: "img", AppYAML: "k: v\n", StatusScript: "echo ok\n", LeaderMode: spec.LeaderStandalone},
	})

	wantTest := "      test: " + compose.FlowList([]string{"CMD", statusscript.HealthShell, statusscript.ContainerPath, statusscript.HealthArg}) + "\n"
	if !strings.Contains(out, wantTest) {
		t.Errorf("healthcheck test line missing:\nwant %q\ngot:\n%s", wantTest, out)
	}
	for _, want := range []string{
		"    healthcheck:\n",
		"      interval: 30s\n",
		"      timeout: 10s\n",
		"      retries: 3\n",
		"      start_period: 60s\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("healthcheck line %q missing:\n%s", want, out)
		}
	}
	// The exec form, so compose's own interpolation has no shell string to
	// reinterpret, and no restart behaviour: the check reports, the operator
	// decides.
	if strings.Contains(out, "CMD-SHELL") {
		t.Errorf("healthcheck should use the exec form, not CMD-SHELL:\n%s", out)
	}
	// The check execs a path the configs block is what mounts, so the two can
	// never be emitted apart.
	if !strings.Contains(out, "target: "+statusscript.ContainerPath+"\n") {
		t.Errorf("healthcheck references %s but nothing mounts it:\n%s", statusscript.ContainerPath, out)
	}
}

// TestStatusScriptContentIsEscaped checks the status script body is inlined
// under the status config's content: block, indented 6 spaces, with its blank
// line preserved as truly empty and its shell '$' doubled -- the same rules
// renderContentConfig applies to application.yml.
func TestStatusScriptContentIsEscaped(t *testing.T) {
	out := Render(Input{
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: "s"}},
		Instance: Instance{Name: "s", Image: "img", AppYAML: "k: v\n", StatusScript: statusScript1, LeaderMode: spec.LeaderStandalone},
	})
	want := "  \"s-status\":\n    content: |\n      #!/bin/sh\n      STATUS_URL=\"http://localhost:8080/actuator/health\"\n\n      curl -fsS \"$$STATUS_URL\"\n"
	if !strings.Contains(out, want) {
		t.Errorf("status script content not inlined as expected:\n%s", out)
	}
}

// TestContentEscapesDollarsForCompose covers every '$' shape the two payloads
// actually carry. Docker Compose interpolates the whole document including
// configs content, so each must reach the file doubled: a bare $VAR and a
// ${VAR} would otherwise be substituted away, a ${VAR:-default} likewise, and a
// $( makes compose reject the document ("invalid interpolation format") because
// command substitution is not interpolation syntax at all. A '$' that is
// already doubled in the payload is data like any other and becomes four.
func TestContentEscapesDollarsForCompose(t *testing.T) {
	script := "P=$PORT\nQ=${VAR}\nR=${SPRING_CONFIG_LOCATION:-}\nS=$(printf %s x)\nT=$$\n"
	out := Render(Input{
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: "s"}},
		Instance: Instance{Name: "s", Image: "img", AppYAML: "k: $LITERAL\n", StatusScript: script, LeaderMode: spec.LeaderStandalone},
	})
	for _, want := range []string{
		"      k: $$LITERAL\n",
		"      P=$$PORT\n",
		"      Q=$${VAR}\n",
		"      R=$${SPRING_CONFIG_LOCATION:-}\n",
		"      S=$$(printf %s x)\n",
		"      T=$$$$\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing escaped line %q in:\n%s", want, out)
		}
	}
	// No lone '$' may survive anywhere in the document: compose reads one as the
	// start of an interpolation, so a single survivor is the whole bug back
	// again. Dropping every "$$" pair leaves exactly the unescaped ones behind.
	// The deploy-digest label is the one deliberate interpolation, once per
	// service, so it is dropped once.
	bare := strings.ReplaceAll(out, "$$", "")
	bare = strings.Replace(bare, "${"+DeployDigestVar+":-}", "", 1)
	if strings.Contains(bare, "$") {
		t.Errorf("unescaped '$' survives in:\n%s", out)
	}
}

// TestAppYAMLSecretPlaceholdersAreNotInterpolated pins the security half of the
// escape. The ${...} placeholders in application.yml are Spring's, resolved
// from the configtree import of the secrets mount. The CLI hands the compose child
// those same names as environment entries so the secrets: environment provider
// can mount them, which means an unescaped placeholder is not merely blanked --
// compose substitutes the real credential and the plaintext lands in the
// document. The placeholder must survive to the container intact.
func TestAppYAMLSecretPlaceholdersAreNotInterpolated(t *testing.T) {
	out := Render(Input{
		Docker: &spec.Docker{Docker: envblock.Docker{Name: "s"}},
		Instance: Instance{
			Name:         "s",
			AppYAML:      "client-username: ${LOCAL_SOLACE_CLIENT_USERNAME}\nclient-password: ${LOCAL_SOLACE_CLIENT_PASSWORD}\n",
			StatusScript: "echo ok\n",
			LeaderMode:   spec.LeaderStandalone,
		},
		Secrets: []string{"LOCAL_SOLACE_CLIENT_USERNAME", "LOCAL_SOLACE_CLIENT_PASSWORD"},
	})
	if !strings.Contains(out, "      client-username: $${LOCAL_SOLACE_CLIENT_USERNAME}\n") {
		t.Errorf("username placeholder not escaped:\n%s", out)
	}
	if !strings.Contains(out, "      client-password: $${LOCAL_SOLACE_CLIENT_PASSWORD}\n") {
		t.Errorf("password placeholder not escaped:\n%s", out)
	}
	// The secrets blocks reference the same names and must stay unescaped:
	// those are compose's own, not Spring's.
	if !strings.Contains(out, "  \"LOCAL_SOLACE_CLIENT_USERNAME\":\n    environment: LOCAL_SOLACE_CLIENT_USERNAME\n") {
		t.Errorf("secrets provider entry should not be escaped:\n%s", out)
	}
}

// TestRenderSyslogAddsConfigAndEnv covers what the syslog hoist bought docker:
// before it, logging.syslog was a kubernetes-only key and a compose deployment
// got nothing at all.
//
// Compose can inline file content, so the logback config is a third configs
// entry rather than a file on disk -- the same mechanism application.yml and the
// status script already use.
func TestRenderSyslogAddsConfigAndEnv(t *testing.T) {
	in := minimalDockerInput()
	in.Syslog = &spec.Syslog{Host: "syslog.corp", Port: 514, Protocol: spec.SyslogUDP}
	out := Render(in)

	for _, want := range []string{
		`"solmq-connector-logback":`,
		`- source: "solmq-connector-logback"`,
		"target: " + logback.ContainerPath,
		"ch.qos.logback.classic.net.SyslogAppender",
		`LOGGING_SYSLOG_APPNAME: "solmq-connector"`,
		`LOGGING_SYSLOG_HOST: "syslog.corp"`,
		`LOGGING_SYSLOG_PORT: "514"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("compose is missing %q, got:\n%s", want, out)
		}
	}
}

// TestRenderSyslogTCPUsesTheLogstashAppender pins that the protocol reaches the
// inlined config: the two appenders have different classpath requirements, so
// rendering the wrong one fails at runtime rather than at generate time.
func TestRenderSyslogTCPUsesTheLogstashAppender(t *testing.T) {
	in := minimalDockerInput()
	in.Syslog = &spec.Syslog{Host: "syslog.corp", Port: 6514, Protocol: spec.SyslogTCP}
	out := Render(in)

	if !strings.Contains(out, "LogstashTcpSocketAppender") {
		t.Errorf("tcp should inline the logstash appender, got:\n%s", out)
	}
	if !strings.Contains(out, `LOGGING_SYSLOG_PORT: "6514"`) {
		t.Errorf("the port must reach the environment, got:\n%s", out)
	}
}

// TestRenderWithoutSyslogEmitsNeither is the negative: no block, no config
// entry, no env vars, and no empty environment: key left behind.
func TestRenderWithoutSyslogEmitsNeither(t *testing.T) {
	out := Render(minimalDockerInput())
	for _, no := range []string{"logback", "LOGGING_SYSLOG"} {
		if strings.Contains(out, no) {
			t.Errorf("compose should not mention %q without a syslog block, got:\n%s", no, out)
		}
	}
}

// minimalDockerInput is the smallest valid compose input: no creds, stores,
// libs, timezone or MQ TLS, so anything these syslog cases assert is something
// the syslog block itself added.
func minimalDockerInput() Input {
	return Input{
		Docker: &spec.Docker{
			Docker:  envblock.Docker{CLI: "docker", Name: "solmq-connector"},
			Network: envblock.Network{Ports: []string{"8090"}},
		},
		Instance: Instance{
			Name:         "solmq-connector",
			Image:        "solace/connector:9.9",
			AppYAML:      "x: 1\n",
			StatusScript: "#!/bin/sh\n",
		},
	}
}

// A service carrying created stores starts through the storescript -- handed
// the image's own command, since entrypoint: drops its CMD -- with the encoded
// stores mounted beside the credentials, the script as a configs entry, the
// in-memory store directory owned by the runAs identity, and a stores label
// compose fills from deploy's environment so a changed store recreates the
// container. Every created store is a top-level secret read from the
// environment, after the credentials.
func TestRenderCreatedStores(t *testing.T) {
	out := Render(Input{
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: "solmq"}},
		Instance: Instance{Name: "solmq", Image: "img", AppYAML: "k: v\n", StatusScript: "echo ok\n", RunAs: spec.RunAsID{UID: 1000, GID: 0}},
		Secrets:  []string{"SOL_PASSWORD"},
		Stores:   []Mount{{Source: "/h/mq-ca.p12", Target: "/app/external/classpath/truststores/mq-ca"}},
		Created:  []CreatedStore{{Name: "solace-ca", Secret: "_GEN_TLS_SOLACE_CA_STORE"}},
		Digest:   true,
	})
	for _, want := range []string{
		"    container_name: \"solmq\"\n    entrypoint: [\"/bin/sh\", \"/app/external/.stores-init\"]\n" +
			"    command: [\"java\", \"-cp\", \"@/app/jib-classpath-file\", \"com.solace.connector.jms.JmsConnector\", \"--spring.config.additional-location=optional:file:/app/external/spring/config/,optional:file:/app/external/spring/config/*/\"]\n",
		"      solace-connector/stores-sha256: ${_GEN_TLS_STORES_SHA256:-}\n      solace-connector/deploy-sha256: ${_GEN_DEPLOY_SHA256:-}\n",
		"    secrets:\n      - source: \"SOL_PASSWORD\"\n        target: /app/external/var/secrets/SOL_PASSWORD\n" +
			"      - source: \"_GEN_TLS_SOLACE_CA_STORE\"\n        target: /app/external/var/stores/solace-ca\n",
		"      - source: \"solmq-stores-init\"\n        target: /app/external/.stores-init\n",
		"    tmpfs:\n      - /app/external/classpath/truststores:mode=0700,uid=1000,gid=0\n",
		"    volumes:\n      - \"/h/mq-ca.p12:/app/external/classpath/truststores/mq-ca:ro\"\n",
		"  \"solmq-stores-init\":\n    content: |\n      #!/bin/sh\n",
		"      base64 -d \"$$f\" > \"/app/external/classpath/truststores/$$name.tmp\"\n",
		"secrets:\n  \"SOL_PASSWORD\":\n    environment: SOL_PASSWORD\n  \"_GEN_TLS_SOLACE_CA_STORE\":\n    environment: _GEN_TLS_SOLACE_CA_STORE\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("compose lacks %q:\n%s", want, out)
		}
	}
}

// With runAs: default the identity is the image's own, so the in-memory store
// directory names no uid or gid; without created stores nothing about the
// service changes.
func TestRenderCreatedStoresRunAsImageAndNone(t *testing.T) {
	in := Input{
		Docker:   &spec.Docker{Docker: envblock.Docker{Name: "s"}},
		Instance: Instance{Name: "s", Image: "img", AppYAML: "k: v\n", StatusScript: "echo ok\n", RunAs: spec.RunAsID{Image: true}},
		Created:  []CreatedStore{{Name: "ca", Secret: "_GEN_TLS_CA_STORE"}},
	}
	if out := Render(in); !strings.Contains(out, "    tmpfs:\n      - /app/external/classpath/truststores:mode=0700\n") {
		t.Errorf("runAs default tmpfs wrong:\n%s", out)
	}
	in.Created = nil
	out := Render(in)
	for _, absent := range []string{"entrypoint:", "command:", "tmpfs:", "stores-init", "stores-sha256", "/app/external/var/stores"} {
		if strings.Contains(out, absent) {
			t.Errorf("no store selected, but the compose holds %q:\n%s", absent, out)
		}
	}
	// The deploy digest label does not depend on a store: it is what makes
	// compose notice a rotated credential.
	if !strings.Contains(out, "      solace-connector/deploy-sha256: ${_GEN_DEPLOY_SHA256:-}\n") {
		t.Errorf("every service carries the deploy digest label:\n%s", out)
	}
	// Existing stores alone: the digest label, with a default so a hand-run
	// compose up is silent, and nothing of the created-store machinery.
	in.Stores, in.Digest = []Mount{{Source: "/h/ca.p12", Target: "/app/external/classpath/truststores/ca"}}, true
	out = Render(in)
	if !strings.Contains(out, "      solace-connector/stores-sha256: ${_GEN_TLS_STORES_SHA256:-}\n") {
		t.Errorf("existing stores carry the digest label:\n%s", out)
	}
	for _, absent := range []string{"entrypoint:", "command:", "tmpfs:", "stores-init", "/app/external/var/stores"} {
		if strings.Contains(out, absent) {
			t.Errorf("no created store, but the compose holds %q:\n%s", absent, out)
		}
	}
}

// TestRenderResources pins the limits' lines and place: right after the
// posture block, before ports, each only when set, and cpus a bare number
// where memory and cpuset are quoted strings.
func TestRenderResources(t *testing.T) {
	in := minimalDockerInput()
	in.Docker.Resources = spec.ContainerResources{Resources: envblock.Resources{CPUSet: "0-1", Memory: "1g"}, CPU: "1.5"}
	out := Render(in)
	want := "    - no-new-privileges=true\n" +
		"    mem_limit: \"1g\"\n" +
		"    cpus: 1.5\n" +
		"    cpuset: \"0-1\"\n" +
		"    ports:\n"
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
		out := Render(in)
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
	plain := Render(minimalDockerInput())
	for _, g := range []string{"mem_limit:", "cpus:", "cpuset:", "extra_hosts:"} {
		if strings.Contains(plain, g) {
			t.Errorf("%q must be absent when unset:\n%s", g, plain)
		}
	}
}

// TestRenderNetworkPorts pins how each network.ports entry is published: as
// host:container, a bare port N as N:N, with a bind address (IPv6 in brackets)
// and a protocol kept when written, in the order listed.
func TestRenderNetworkPorts(t *testing.T) {
	in := minimalDockerInput()
	in.Docker.Network.Ports = []string{"8095", "127.0.0.1:8081:8090", "[::1]:9000:9000/udp", "8100-8101:9100-9101/tcp"}
	want := "    ports:\n" +
		"      - \"8095:8095\"\n" +
		"      - \"127.0.0.1:8081:8090\"\n" +
		"      - \"[::1]:9000:9000/udp\"\n" +
		"      - \"8100-8101:9100-9101/tcp\"\n"
	if out := Render(in); !strings.Contains(out, want) {
		t.Errorf("ports missing or wrong, want:\n%s\ngot:\n%s", want, out)
	}
	in.Docker.Network.Ports = nil
	if out := Render(in); strings.Contains(out, "ports:") {
		t.Errorf("no network.ports, so nothing is published:\n%s", out)
	}
}

// TestRenderExtraHosts pins one host:ip item per hostname, after ports, with
// IPv4, IPv6 and host-gateway written as the first-colon split reads them.
func TestRenderExtraHosts(t *testing.T) {
	in := minimalDockerInput()
	in.Instance.ExtraHosts = []spec.ExtraHost{
		{IP: "10.0.0.5", Hostnames: []string{"mq1.internal", "mq1"}},
		{IP: "::1", Hostnames: []string{"loop6"}},
		{IP: spec.HostGateway, Hostnames: []string{"host.docker.internal"}},
	}
	out := Render(in)
	want := "    extra_hosts:\n" +
		"      - \"mq1.internal:10.0.0.5\"\n" +
		"      - \"mq1:10.0.0.5\"\n" +
		"      - \"loop6:::1\"\n" +
		"      - \"host.docker.internal:host-gateway\"\n"
	if !strings.Contains(out, want) {
		t.Errorf("extra_hosts missing or wrong, want:\n%s\ngot:\n%s", want, out)
	}
	if strings.Index(out, "    ports:\n") > strings.Index(out, "    extra_hosts:\n") {
		t.Errorf("extra_hosts must follow ports:\n%s", out)
	}
	in.Instance.ExtraHosts = nil
	if out := Render(in); strings.Contains(out, "extra_hosts") {
		t.Errorf("no extra hosts set, so no key may be written:\n%s", out)
	}
}

// TestTeardownNamesTheProjectAndServiceOnly pins the file remove hands `docker
// compose down`: the project and its one service by name, as Render writes them,
// and nothing else -- no config, no secret, no environment -- so down reads no
// credential and needs nothing of the env file past docker.name and
// docker.projectName.
func TestTeardownNamesTheProjectAndServiceOnly(t *testing.T) {
	d := &spec.Docker{}
	d.Name, d.ProjectName = "solmq", "connectors"
	want := "name: \"connectors\"\n" +
		"services:\n" +
		"  \"solmq\":\n" +
		"    image: scratch\n" +
		"    container_name: \"solmq\"\n"
	if got := Teardown(d); got != want {
		t.Errorf("Teardown =\n%s\nwant:\n%s", got, want)
	}
	d.ProjectName = ""
	if got := Teardown(d); strings.HasPrefix(got, "name:") || !strings.HasPrefix(got, "services:\n  \"solmq\":\n") {
		t.Errorf("no projectName, no name: line, as Render omits it:\n%s", got)
	}
}
