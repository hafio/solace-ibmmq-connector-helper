// Package dockergen renders a docker-compose.yml for the Solace PubSub+
// Connector for IBM MQ. It is pure: no os/exec, no filesystem, no globals, no
// network -- the caller resolves credentials to their stable names and
// stores/libs to host bind mounts, then this package just builds the compose
// string.
package dockergen

import (
	"strconv"

	"strings"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/logback"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusscript"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/storescript"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/yamlwriter"
)

// Instance is the connector: its compose service name and rendered config.
type Instance struct {
	Name         string // service/container name
	Image        string // the reference to pull, from the top-level image: block
	Timezone     string // container TZ, from the top-level timezone: key
	AppYAML      string // the rendered application.yml (has a trailing newline)
	MQTLS        bool   // when true, add JAVA_TOOL_OPTIONS for IBM cipher mappings
	StatusScript string // the rendered status script, inlined as a second compose config
	LeaderMode   string // effective leader-election mode; empty means standalone (normalized in the renderer)

	// JavaOptions is the top-level java-options: block, nil when absent. It is
	// merged with the MQTLS flag by spec.JavaEnv, as on every platform.
	JavaOptions *spec.JavaOptions
	// ExtraHosts is the top-level extra-hosts: list, nil when absent.
	ExtraHosts []spec.ExtraHost
	// RunAs is the identity the container runs as, from docker.run-as. Its
	// zero value is root, so the caller always sets it.
	RunAs spec.RunAsID
}

// Mount is one read-only bind mount (host path -> container path).
type Mount struct {
	Source string // host path, used verbatim (caller has resolved it)
	Target string // absolute container path
}

// CreatedStore is a created store the service carries: its tls.stores name,
// and the compose secret -- read from the environment variable of the same
// name -- its base64-encoded bytes travel in.
type CreatedStore struct {
	Name   string
	Secret string
}

// StoresDigestVar is the environment variable compose fills the
// spec.LabelStoresDigestKey label from: deploy sets it to the sha256 of the
// created stores, so a changed store changes the service and compose recreates
// the container.
const StoresDigestVar = "_GEN_TLS_STORES_SHA256"

// Input is everything the compose renderer needs. The caller resolves stores/libs
// to host bind mounts and reduces credentials to their stable names before
// calling.
type Input struct {
	Docker   *spec.Docker
	Instance Instance
	// Syslog is the top-level logging.syslog block, nil when absent. Compose can
	// inline file content, so the logback config it implies is a third configs
	// entry rather than a file on disk.
	Syslog  *spec.Syslog
	Secrets []string // stable secret names; nil/empty when there are no credentials
	Stores  []Mount  // existing stores' bind mounts (read-only); nil/empty when none
	Libs    *Mount   // libs dir bind mount (read-only); nil when no libs
	// Created are the created stores the service carries, decoded at every
	// start by the storescript entrypoint; nil when none, and then nothing
	// about the service changes.
	Created []CreatedStore
	// Digest labels the service with the stores digest: some store, created
	// or existing, is selected.
	Digest bool
}

// yw is the indentation-aware line writer used by every renderer here.
type yw = yamlwriter.Writer

// Render returns the full docker-compose.yml. The application.yml and the
// status script are each inlined via their own compose top-level configs entry
// with content:, mounted into the service at /app/external/spring/config/application.yml
// and statusscript.ContainerPath respectively.
//
// The leading name: is the compose project. It needs no composeEscape: the
// validator holds project-name to a DNS-1123 label, which cannot contain the
// '$' that the doubling below exists for.
func Render(in Input) string {
	w := &yw{}

	// Omitted when empty, like every other optional line here, so a caller that
	// builds a spec.Docker without going through ParseEnv renders as before.
	if in.Docker.ProjectName != "" {
		w.Line(0, "name: "+in.Docker.ProjectName)
	}
	w.Line(0, "services:")
	renderService(w, in, in.Instance)

	w.Line(0, "configs:")
	renderContentConfig(w, in.Instance.Name+"-app", in.Instance.AppYAML)
	renderContentConfig(w, in.Instance.Name+"-status", in.Instance.StatusScript)
	if in.Syslog != nil {
		renderContentConfig(w, in.Instance.Name+"-logback", logback.XML(in.Syslog.Protocol))
	}
	if len(in.Created) > 0 {
		renderContentConfig(w, in.Instance.Name+"-stores-init", storescript.Render())
	}

	secrets := append([]string(nil), in.Secrets...)
	for _, c := range in.Created {
		secrets = append(secrets, c.Secret)
	}
	renderSecrets(w, secrets)

	return w.String()
}

// renderSecrets emits the top-level secrets map. Each entry uses compose's
// environment provider, so the value is read from the environment `docker
// compose` itself runs with -- it is never written to a file by this tool, and
// never appears in the compose document. Requires Docker Compose v2.23.1 or
// newer. Where each one lands in the container is the service's business; see
// renderService.
func renderSecrets(w *yw, names []string) {
	if len(names) == 0 {
		return
	}
	w.Line(0, "secrets:")
	for _, n := range names {
		w.Line(2, n+":")
		w.Line(4, "environment: "+n)
	}
}

// renderService emits the service block: image, container name, labels, and
// the conditional restart / ports / environment / secrets / configs / volumes
// sub-blocks. A sub-block whose contents would be empty is omitted entirely so
// no dangling key with a null value is produced.
func renderService(w *yw, in Input, inst Instance) {
	d := in.Docker
	w.Line(2, inst.Name+":")
	w.Line(4, "image: "+inst.Image)
	w.Line(4, "container_name: "+inst.Name)
	// A service carrying created stores starts through the storescript, which
	// decodes them and then execs the image's own command, handed over here --
	// setting entrypoint: drops the image's CMD too.
	if len(in.Created) > 0 {
		w.Line(4, "entrypoint: "+flowList([]string{storescript.Shell, storescript.ContainerPath}))
		w.Line(4, "command: "+flowList(storescript.Command()))
	}
	// labels: le-mode is always set; role: active only for standalone and
	// active_active -- an active_standby role is only knowable live from the
	// actuator, so it is never asserted statically here.
	mode := inst.LeaderMode
	if mode == "" {
		mode = spec.LeaderStandalone
	}
	w.Line(4, "labels:")
	w.Line(6, spec.LabelModeKey+": "+mode)
	if mode == spec.LeaderStandalone || mode == spec.LeaderActiveActive {
		w.Line(6, spec.LabelRoleKey+": "+spec.LabelRoleActive)
	}
	// Left for compose to interpolate from deploy's environment: the stores
	// are not in this file, so their digest cannot be either. The :- default
	// keeps a hand-run compose up silent, with an empty label.
	if in.Digest {
		w.Line(6, spec.LabelStoresDigestKey+": ${"+StoresDigestVar+":-}")
	}
	if d.Restart != "" {
		w.Line(4, "restart: "+d.Restart)
	}
	// Identity and privileges are stated, never inherited. The image declares
	// no USER, so without user: the connector would run as root -- host root,
	// since docker runs it without a user namespace. run-as: image leaves out
	// the user: line alone; the rest of the posture holds either way, and the
	// connector needs no capability (it binds an unprivileged port).
	if !inst.RunAs.Image {
		w.Line(4, `user: "`+inst.RunAs.String()+`"`)
	}
	w.Line(4, "privileged: false")
	w.Line(4, "cap_drop:")
	w.Line(6, "- ALL")
	w.Line(4, "security_opt:")
	w.Line(6, "- no-new-privileges=true")
	// Resource limits, each only when set. The values are held to a number
	// grammar before they get here (validate's checkContainerResources); cpus is
	// a bare number in compose, the others are strings.
	if d.Resources.Memory != "" {
		w.Line(4, "mem_limit: "+composeQuote(d.Resources.Memory))
	}
	if d.Resources.CPU != "" {
		w.Line(4, "cpus: "+d.Resources.CPU)
	}
	if d.Resources.CPUSet != "" {
		w.Line(4, "cpuset: "+composeQuote(d.Resources.CPUSet))
	}
	if len(d.Ports) > 0 {
		w.Line(4, "ports:")
		for _, p := range d.Ports {
			w.Line(6, `- "`+p.String()+`"`)
		}
	}
	// One host:ip item per hostname. The first colon is the separator, so a bare
	// IPv6 address (h:::1) survives, which the host=ip spelling would need a
	// newer Compose for.
	if len(inst.ExtraHosts) > 0 {
		w.Line(4, "extra_hosts:")
		for _, h := range inst.ExtraHosts {
			for _, name := range h.Hostnames {
				w.Line(6, "- "+composeQuote(name+":"+h.IP))
			}
		}
	}
	// environment: TZ only when set, each JVM options variable only when it has
	// something in it -- the MQ TLS flag, the operator's java-options, or both.
	// Omit the whole key when nothing applies.
	tool, jdk := spec.JavaEnv(inst.MQTLS, inst.JavaOptions)
	if inst.Timezone != "" || tool != "" || jdk != "" || in.Syslog != nil {
		w.Line(4, "environment:")
		if inst.Timezone != "" {
			w.Line(6, "TZ: "+inst.Timezone)
		}
		if tool != "" {
			w.Line(6, "JAVA_TOOL_OPTIONS: "+composeQuote(tool))
		}
		if jdk != "" {
			w.Line(6, "JDK_JAVA_OPTIONS: "+composeQuote(jdk))
		}
		// The logback config reads host/port/appname from these at runtime, the
		// same three the kubernetes Deployment sets.
		if s := in.Syslog; s != nil {
			w.Line(6, "LOGGING_SYSLOG_APPNAME: "+inst.Name)
			w.Line(6, "LOGGING_SYSLOG_HOST: "+s.Host)
			w.Line(6, `LOGGING_SYSLOG_PORT: "`+strconv.Itoa(s.Port)+`"`)
		}
	}
	// secrets: each is mounted at spec.SecretsMountPath/<name>, where the
	// connector's configtree import reads it as a property.
	//
	// Long syntax, not the one-line `- name` form, because the short form mounts
	// at compose's own /run/secrets/<name> with no way to say otherwise, and
	// /run/secrets is exactly the directory this tool had to move off (see
	// spec.SecretsMountPath). An absolute target is what compose takes instead.
	//
	// A created store lands encoded beside them, under its store name in
	// spec.EncodedStoresMountPath, for the storescript to decode.
	if len(in.Secrets) > 0 || len(in.Created) > 0 {
		w.Line(4, "secrets:")
		for _, n := range in.Secrets {
			w.Line(6, "- source: "+n)
			w.Line(8, "target: "+spec.SecretsMountPath+"/"+n)
		}
		for _, c := range in.Created {
			w.Line(6, "- source: "+c.Secret)
			w.Line(8, "target: "+spec.EncodedStoresMountPath+"/"+c.Name)
		}
	}
	// configs: the inlined application.yml and status script, plus the logback
	// config when syslog is configured.
	// Neither target is nested inside a volume mount below, so the engine's
	// mount order between configs and volumes cannot shadow either of them. That
	// was not true while the status script lived under /app/external/libs, where
	// a libs volume mounted over it (see statusscript.ContainerDir).
	w.Line(4, "configs:")
	w.Line(6, "- source: "+inst.Name+"-app")
	w.Line(8, "target: /app/external/spring/config/application.yml")
	w.Line(6, "- source: "+inst.Name+"-status")
	w.Line(8, "target: "+statusscript.ContainerPath)
	if in.Syslog != nil {
		w.Line(6, "- source: "+inst.Name+"-logback")
		w.Line(8, "target: "+logback.ContainerPath)
	}
	if len(in.Created) > 0 {
		w.Line(6, "- source: "+inst.Name+"-stores-init")
		w.Line(8, "target: "+storescript.ContainerPath)
		// The decoded stores live in memory, owned by the identity the
		// connector runs as and closed to everyone else; the existing stores
		// bind-mounted below land inside it, the engine mounting the
		// directory first.
		opts := "mode=0700"
		if !inst.RunAs.Image {
			opts += ",uid=" + strconv.Itoa(inst.RunAs.UID) + ",gid=" + strconv.Itoa(inst.RunAs.GID)
		}
		w.Line(4, "tmpfs:")
		w.Line(6, "- "+spec.DefaultStoresMountPath+":"+opts)
	}
	renderHealthcheck(w)
	// volumes: stores first, then libs; omit the key when there are neither.
	if len(in.Stores) > 0 || in.Libs != nil {
		w.Line(4, "volumes:")
		for _, s := range in.Stores {
			w.Line(6, "- "+s.Source+":"+s.Target+":ro")
		}
		if in.Libs != nil {
			w.Line(6, "- "+in.Libs.Source+":"+in.Libs.Target+":ro")
		}
	}
}

// renderHealthcheck emits the service's healthcheck block: the status script
// in its --health mode, which answers with an exit status instead of a report.
// Without it the engine has no healthcheck to run and `status container`
// reports n/a in the HEALTH column, since docker then populates no
// .State.Health at all.
//
// It is emitted unconditionally because the status script's configs entry is
// too (see renderService): compose always mounts the script, so the check can
// always reach it. The test is the exec form rather than CMD-SHELL -- there is
// no shell syntax here to need one, and the exec form cannot be reinterpreted
// by compose's own interpolation.
//
// Deliberately no autoheal or restart behaviour hangs off this: the check
// reports, and what to do about an unhealthy instance stays the operator's
// call.
func renderHealthcheck(w *yw) {
	w.Line(4, "healthcheck:")
	w.Line(6, `test: ["CMD", "`+statusscript.HealthShell+`", "`+statusscript.ContainerPath+`", "`+statusscript.HealthArg+`"]`)
	w.Line(6, "interval: "+seconds(statusscript.HealthIntervalSeconds))
	w.Line(6, "timeout: "+seconds(statusscript.HealthTimeoutSeconds))
	w.Line(6, "retries: "+strconv.Itoa(statusscript.HealthRetries))
	w.Line(6, "start_period: "+seconds(statusscript.HealthStartPeriodSeconds))
}

// seconds spells a duration the way compose wants it.
func seconds(n int) string { return strconv.Itoa(n) + "s" }

// flowList renders a list of fixed strings as a one-line YAML flow sequence of
// double-quoted scalars, as the healthcheck's test: is written. Every value is
// the tool's own constant, never an operator's, and holds no '$' or quote.
func flowList(items []string) string {
	q := make([]string, len(items))
	for i, it := range items {
		q[i] = `"` + it + `"`
	}
	return "[" + strings.Join(q, ", ") + "]"
}

// renderContentConfig emits one top-level configs entry inlining payload as a
// block scalar under content: -- the application.yml and the status script are
// both rendered through it. Blank lines are preserved as truly empty lines (no
// indent, no trailing spaces), and every line is composeEscape'd.
//
// The two entries share one renderer so neither can be escaped without the
// other: an unescaped content block is not a cosmetic difference but a broken
// deploy (the status script) or a leaked credential (application.yml).
func renderContentConfig(w *yw, name, payload string) {
	w.Line(2, name+":")
	w.Line(4, "content: |")
	for _, ln := range yamlwriter.SplitLines(payload) {
		if ln == "" {
			w.Raw("\n")
		} else {
			w.Line(6, composeEscape(ln))
		}
	}
}

// composeQuote renders an operator-supplied value as a double-quoted compose
// scalar: backslashes and quotes escaped for YAML, and every '$' doubled so
// compose's interpolation hands the container the value as written. validate
// rejects all three characters in the values routed here, so this is the
// render-side half of that pair, not the only defence.
func composeQuote(s string) string {
	return `"` + composeEscape(strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)) + `"`
}

// composeEscape doubles every '$'. Docker Compose interpolates the whole
// document -- configs content included -- and renders "$$" back to a single
// "$", so this is what makes the file the container receives identical to what
// was generated. It applies to the inlined content only; the rest of the
// document is built from charset-validated values that cannot carry a '$'.
//
// Without it, both content blocks are corrupted:
//
//   - The status script is shell. Its variables ($PORT, $CONFIGS, ...) are
//     replaced with blanks, and compose refuses the document outright on the
//     first $( -- command substitution is not valid interpolation syntax.
//   - application.yml's ${...} placeholders are Spring's, resolved from the
//     configtree import of the secrets directory. Compose resolves them first, from the
//     environment the CLI hands the compose child (runner.Cmd.Env), inlining
//     the credential values as plaintext into the document and bypassing the
//     secrets model entirely.
//
// Only the compose renderer needs this: the kubernetes ConfigMap and the podman
// quadlet (which writes both files to disk beside the unit) have no
// interpolation layer between this generator and the container.
func composeEscape(s string) string { return strings.ReplaceAll(s, "$", "$$") }
