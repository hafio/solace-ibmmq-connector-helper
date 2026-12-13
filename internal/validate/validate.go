// Package validate runs every schema and semantic check shared by all commands.
// It only collects problems; the caller decides reporting (validate prints all,
// config/deploy stop at the first). Errors are fatal; warnings are advisory.
package validate

import (
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/logback"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// The connector runtime binds workflow ids 0..N-1 per application.yml, and N
// depends on the release: 20 before 3.2 (MaxWorkflowsBefore320) and 100 from 3.2
// on (MaxWorkflows). A workflow numbered at or above N is silently ignored, not
// rejected. The release is read from image.tag; a tag naming none (a digest,
// latest, empty) skips the check.
//
// That silence is why exceeding the cap is a hard error here rather than a
// warning. One workflow past it would otherwise generate cleanly, deploy
// cleanly, and simply never run -- with nothing in the config or the connector's
// own output saying so. Splitting the folder is the user's call, since only they
// know which flows belong on which connector.
const (
	MaxWorkflowsBefore320 = 20
	MaxWorkflows          = 100
)

// WorkflowCap is the most workflows the image's release runs. ok is false when
// the tag names no release, and the count is then not checked.
func WorkflowCap(img *spec.Image) (n int, ok bool) {
	major, minor, ok := img.Release()
	if !ok {
		return 0, false
	}
	if major > 3 || (major == 3 && minor >= 2) {
		return MaxWorkflows, true
	}
	return MaxWorkflowsBefore320, true
}

// Platform keys shared by validate, the runner, and the CLI: the section name
// in env.yaml, the argv[0] allowlist key, and the --allow-command threading
// all use these same three strings.
const (
	PlatformKubernetes = "kubernetes"
	PlatformDocker     = "docker"
	PlatformPodman     = "podman"
)

// AllowedCommands is the argv[0] allowlist for each deploy platform's
// `command:` field. CheckDeployCommand also honors any names passed as
// extraAllowed (deploy/remove's repeatable --allow-command flag), which is
// how an operator approves a chained binary (e.g. `sudo podman`) that the
// yaml author cannot grant on their own.
var AllowedCommands = map[string][]string{
	PlatformKubernetes: {"kubectl", "oc"},
	PlatformDocker:     {"docker"},
	PlatformPodman:     {"podman"},
}

// fileEnv is the single config file label on every issue (everything now lives
// in env.yaml; the message body carries the section path).
const fileEnv = "env.yaml"

// Issue is one validation finding (File "" means a global/cross-file problem).
type Issue struct {
	File string
	Msg  string
}

func (i Issue) String() string {
	if i.File == "" {
		return i.Msg
	}
	return i.File + ": " + i.Msg
}

// Context is the input to a validation run.
type Context struct {
	Workflows []spec.Workflow
	Defaults  *spec.Defaults
	Image     *spec.Image      // the one image every platform deploys; nil when the block is absent
	Timezone  string           // the container TZ every platform sets; empty when unset
	Kube      *spec.Kubernetes // nil when the kubernetes section is absent/unused
	Docker    *spec.Docker     // nil when the docker section is absent/unused
	Podman    *spec.Podman     // nil when the podman section is absent/unused

	// JavaOptions is the top-level java-options: block, nil when absent. It is
	// the JVM options every platform sets, so like Image it is checked only
	// when a platform is in play.
	JavaOptions *spec.JavaOptions

	// ExtraHosts is the top-level extra-hosts: list, nil when absent. Like
	// JavaOptions it applies on every platform, so it is checked only when one
	// is in play.
	ExtraHosts []spec.ExtraHost

	// Target gates: enable the deploy-grade checks for the selected target
	// (secret/store wiring, image required, command safe). `validate` sets all
	// three so it lints every section present in env.yaml.
	CheckKubernetes bool // kubernetes checks
	CheckDocker     bool // docker checks
	CheckPodman     bool // podman checks

	// Teardown is set when the run renders the kubernetes set for remove. A
	// retired key whose new spelling the teardown does not depend on is then
	// reported as a warning, so an old env.yaml can still be torn down before
	// it is edited.
	Teardown bool

	// Env, when non-nil, looks up a host environment variable so a `-env`
	// credential reference can be checked for presence at validate time (the CLI
	// supplies os.LookupEnv; nil skips the check).
	Env func(string) (string, bool)

	// Lint is set by the validate verb alone. It adds the findings generate and
	// deploy deliberately stay quiet about: keys that no longer mean anything
	// but are harmless to ignore, and keys the connector still honours but has
	// deprecated, so an old env.yaml or workflow file keeps deploying while
	// validate still asks for it to be cleaned up -- and guesses about the
	// deploy host that deploy replaces with a look at the host itself (podman's
	// subordinate id ranges).
	Lint bool

	// AllowCommands extends the platform binary allowlist for CheckDeployCommand,
	// threaded from deploy/remove's repeatable --allow-command flag. Plain
	// `validate` leaves this nil: an exotic command (a chained binary like `sudo
	// podman`) validates clean only at deploy/remove time with the flag, and the
	// error text says so.
	AllowCommands []string
}

var (
	connNameRE = regexp.MustCompile(`^[^()\s,]+\(\d+\)(,[^()\s,]+\(\d+\))*$`)
	dns1123RE  = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	hostRE     = regexp.MustCompile(`^[A-Za-z0-9._:-]+$`)
	envNameRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// Run executes all checks, returning fatal errors and non-fatal warnings.
func Run(ctx Context) (errs, warns []Issue) {
	add := func(file, format string, a ...any) { errs = append(errs, Issue{file, fmt.Sprintf(format, a...)}) }
	warn := func(file, format string, a ...any) { warns = append(warns, Issue{file, fmt.Sprintf(format, a...)}) }

	if ctx.Defaults == nil {
		ctx.Defaults = &spec.Defaults{}
	}
	d := ctx.Defaults
	stores := d.TLS

	// Resolve conn-ref sides once for cross-workflow checks that key on the tuple.
	resolved := make([]spec.Workflow, len(ctx.Workflows))
	for i, wf := range ctx.Workflows {
		resolved[i] = wf
		resolved[i].Source = d.Resolve(wf.Source)
		resolved[i].Target = d.Resolve(wf.Target)
	}

	// Retired keys: still parsed (spec.Security.Enabled, spec.Management.Exposure,
	// spec.LeaderElection.SolaceKey), always rejected, so an old env.yaml fails
	// loudly instead of silently keeping a toggle that no longer has any effect, or
	// a block under a name nothing reads (mirrors docker/podman .secrets).
	checkRemovedDefaultsKeys(add, d)

	checkWorkflowCount(add, len(ctx.Workflows), ctx.Image)

	// Reusable connection definitions + per-workflow structural checks.
	checkConnections(add, warn, ctx.Env, d, stores)
	checkWorkflowSides(add, warn, ctx.Env, ctx.Workflows, stores, d.Connections)
	// Every run: a block's other keys are passed through verbatim, so another
	// spelling of a key the tool handles, or a typo, is not harmless to ignore.
	checkAllExtraKeys(add, warn, ctx.Workflows, d)
	checkMQCipher(warn, ctx.Workflows, d)
	checkStoreFiles(add, d)
	checkUnusedStores(warn, ctx.Workflows, d)
	checkDefaultsCredentials(add, warn, ctx, d)
	// Every run, not just validate's: a transform in the wrong place is not
	// harmless to ignore -- the connector would start without it. Only the
	// transform-headers deprecation notice waits for Lint.
	checkTransforms(add, warn, ctx.Workflows, d, ctx.Lint)

	// Cross-workflow (on resolved tuples): binder-level conflicts and duplicate sources.
	checkStoreSelectionConflicts(add, resolved)
	checkPasswordConflicts(add, resolved)
	// Every run: the tool writes no certificate-validation policy, so it
	// reports the posture each tcps:// Solace connection sets for itself.
	checkValidatePosture(add, warn, ctx.Workflows, resolved, d)
	checkDuplicateSources(warn, resolved)

	// Leader-election (standalone | active_active | active_standby).
	checkLeaderElection(add, d, stores)
	checkLeaderSessionPassword(add, d, resolved)

	// Reserved status-account name, and its password override charset.
	checkStatusUser(add, ctx.Env, d)
	checkSecurityUserRoles(add, d)

	// The image every platform deploys, and then the per-target deploy-grade checks.
	checkImage(add, warn, ctx)
	checkJavaOptions(add, ctx)
	checkExtraHosts(add, ctx)
	// Unconditional: syslog is a top-level key now, so a docker-only run or a
	// bare `generate config` has to validate it too. Under kubernetes only, it
	// would go unchecked everywhere else it now applies.
	checkSyslog(add, warn, d.Syslog)
	checkTargets(add, warn, ctx, resolved)

	return errs, warns
}

// checkWorkflowCount rejects a folder holding more workflows than one connector
// instance can run. The tool does not split them: which flows belong on which
// connector is a deployment decision (they share a leader election, a set of
// credentials, and a resource budget), so it names the remedy instead of guessing.
// An image tag naming no release leaves the count unchecked.
func checkWorkflowCount(add func(string, string, ...any), n int, img *spec.Image) {
	limit, ok := WorkflowCap(img)
	if !ok || n <= limit {
		return
	}
	add(fileEnv, "%d workflows found, but connector %s runs at most %d (workflow ids 0..%d). Split them across separate folders, each with its own env.yaml and its own deployment.name/docker.name/podman.name, and deploy each as its own connector",
		n, img.Tag, limit, limit-1)
}

// checkRemovedDefaultsKeys rejects the connector-defaults keys the tool retired:
// security.enabled (management security can no longer be turned off) and
// management.exposure (the actuator exposure list is no longer configurable),
// now that management is unconditionally locked down, plus the old
// leader-election.solace spelling of the management session. Every one of them
// still parses a value through from env.yaml purely so a stale key is caught
// here instead of silently doing nothing. This runs whatever the leader-election
// mode is, so the rename is reported even under standalone.
func checkRemovedDefaultsKeys(add func(string, string, ...any), d *spec.Defaults) {
	if d.Security.Enabled != nil {
		add(fileEnv, "security.enabled is no longer configurable: the tool always injects a read-only actuator account (%s) so a running instance can always be queried for its leader-election state, and disabling auth would also leave the write-capable /actuator/workflows endpoint open. Remove the key", spec.StatusUserName)
	}
	if d.Management.Exposure != nil {
		add(fileEnv, "management.exposure is no longer configurable: the tool always exposes exactly health,info,metrics,leaderelection,workflows. Remove the key")
	}
	if d.LeaderElection.SolaceKey {
		add(fileEnv, "leader-election.solace has been renamed to leader-election.session, which is what it renders to (solace.connector.management.session). Rename the key")
	}
}

// checkWorkflowSides runs the per-workflow structural + semantic checks on the
// raw sides (so conn-ref rules apply before resolution).
func checkWorkflowSides(add, warn func(string, string, ...any), env func(string) (string, bool), wfs []spec.Workflow, stores spec.TLSConfig, conns map[string]spec.Side) {
	for _, wf := range wfs {
		if !wf.SourceSet {
			add(wf.File, "missing 'source'")
		}
		if !wf.TargetSet {
			add(wf.File, "missing 'target'")
		}
		if wf.SourceSet {
			checkSide(add, warn, env, wf.File, "source", wf.Source, true, stores, conns)
		}
		if wf.TargetSet {
			checkSide(add, warn, env, wf.File, "target", wf.Target, false, stores, conns)
		}
	}
}

// checkTargets runs the checks for whichever deploy targets are enabled. Each
// gate is independent so `config` skips them all, a per-target command lints
// only its section, and `validate` enables every section present.
func checkTargets(add, warn func(string, string, ...any), ctx Context, resolved []spec.Workflow) {
	if ctx.CheckKubernetes && ctx.Kube != nil {
		checkKube(add, warn, ctx)
		checkKubeExtraHosts(warn, ctx.ExtraHosts)
		checkRunAs(add, warn, PlatformKubernetes, ctx.Kube.RunAs)
		// Credentials are referenced but the credentials Secret is not wired.
		// Without the block there is no volume and no mount, so every ${...}
		// the config carries stays unresolved -- and because the configtree
		// import is optional, the connector starts anyway and fails later
		// against whatever it could not authenticate to. So it is an error,
		// except on a teardown, which needs no credential and must not be
		// held up by one.
		if usesCredentials(resolved, ctx.Defaults) && !credentialsWired(ctx.Kube) {
			report := add
			if ctx.Teardown {
				report = warn
			}
			report(fileEnv, "credentials are referenced but kubernetes.secrets.credentials is omitted, so nothing would be mounted at %s and every ${...} in the generated config would stay unresolved at runtime: add kubernetes.secrets.credentials with create: true (the tool builds %s from the literals and -env variables the config names) or existing: <Secret> (a Secret you manage, keyed by those names)", secretsMountPath, ctx.Kube.Deployment.Name+spec.CredentialsSecretSuffix)
		}
	}
	// No platform carries a "stores not wired" check: every store a connection
	// selects is delivered with nothing to configure -- the tool's stores Secret
	// or an operator's Secret on kubernetes, a bind mount or a decoded compose
	// secret on docker, podman's secret store on podman. What docker and podman
	// cannot deliver is a store kept only in a kubernetes Secret.
	if ctx.CheckDocker && ctx.Docker != nil {
		checkDocker(add, ctx)
		checkRunAs(add, warn, PlatformDocker, ctx.Docker.RunAs)
		checkClusterOnlyStores(add, PlatformDocker, resolved, ctx.Defaults)
	}
	if ctx.CheckPodman && ctx.Podman != nil {
		checkPodman(add, warn, ctx)
		checkRunAs(add, warn, PlatformPodman, ctx.Podman.RunAs)
		checkClusterOnlyStores(add, PlatformPodman, resolved, ctx.Defaults)
		if ctx.Lint {
			checkRootlessRange(warn, ctx.Podman.RunAs)
		}
	}
}

// rootlessIDRange is how many subordinate ids /etc/subuid and /etc/subgid hand
// a user by default (useradd's SUB_UID_COUNT). Rootless podman maps container
// id 0 to the invoking user and ids 1..n to the user's n subordinate ids, so
// the largest container id a stock range maps is the range itself.
const rootlessIDRange = 65536

// checkRunAs checks one platform section's run-as. A value outside the grammar
// is an error: the ids are written into the compose file, the quadlet unit or
// the manifest as-is. uid 0 is allowed but warned about: it runs the connector
// as root.
func checkRunAs(add, warn func(string, string, ...any), section, raw string) {
	// Parsing env.yaml fills an unset run-as with the default before validate
	// sees it; a section built in code may leave it empty, which means the same.
	if raw == "" {
		raw = spec.DefaultRunAs
	}
	id, err := spec.ParseRunAs(raw)
	if err != nil {
		add(fileEnv, "%s.run-as %q is not a uid[:gid] or %q: %v. Write a decimal uid with an optional :gid, such as %q (the default), or %q to keep the image's own user", section, raw, spec.RunAsImage, err, spec.DefaultRunAs, spec.RunAsImage)
		return
	}
	if id.Image {
		return
	}
	if id.UID == 0 {
		host := map[string]string{
			PlatformDocker: "; docker runs the container without a user namespace, so that is root on the host",
			PlatformPodman: "; deployed as root, podman runs it without a user namespace, so that is root on the host",
		}[section]
		warn(fileEnv, "%s.run-as %q runs the connector as root%s. Leave run-as unset for the non-root default %q", section, raw, host, spec.DefaultRunAs)
	}
}

// checkRootlessRange warns, for validate alone, when podman.run-as names an id
// a stock subordinate range cannot map: deployed rootless, the unit would not
// start. It is a guess about a host validate may not be running on, so deploy
// skips it and, when it deploys rootless, checks the invoking user's actual
// ranges instead. A value outside the grammar is checkRunAs's to report.
func checkRootlessRange(warn func(string, string, ...any), raw string) {
	if raw == "" {
		raw = spec.DefaultRunAs
	}
	id, err := spec.ParseRunAs(raw)
	if err != nil || id.Image {
		return
	}
	if id.UID > rootlessIDRange || id.GID > rootlessIDRange {
		warn(fileEnv, "podman.run-as %q names an id above %d: deployed rootless, podman maps container ids 1 and up into the invoking user's subordinate uid and gid ranges, which useradd makes %d ids wide, so a larger id is unmapped and the unit will not start. Widen the ranges (usermod --add-subuids / --add-subgids, then podman system migrate), deploy as root, or pick a smaller id; deploy checks the actual ranges when it runs rootless", raw, rootlessIDRange, rootlessIDRange)
	}
}

// checkSide validates one workflow side. A conn-ref side is strict (only the
// destination); an inline side is checked as a full connection tuple. Both reject a
// Solace topic source and emit the EDA advisory for a Solace queue destination.
func checkSide(add, warn func(string, string, ...any), env func(string) (string, bool), file, which string, s spec.Side, isSource bool, stores spec.TLSConfig, conns map[string]spec.Side) {
	if !s.HasSystem() {
		add(file, "%s must specify exactly one of 'solace:' or 'mq:'", which)
		return
	}
	checkSideCredentials(add, warn, env, file, which, s)
	if s.DestKind == "" {
		add(file, "%s (%s) must specify exactly one of 'queue:' or 'topic:'", which, s.System)
		return
	}
	// A Solace topic cannot be a source: the connector's Solace consumer binds to an
	// endpoint, and neither a bare topic nor a topic endpoint is one. This is an error
	// rather than an advisory because the config generates, deploys and starts cleanly
	// and then simply never consumes -- nothing downstream says so. Checked before the
	// conn-ref branch below so it covers referenced and inline sides alike, and without
	// returning so the remaining side checks still report in the same pass.
	if isSource && s.System == spec.SystemSolace && s.DestKind == spec.DestTopic {
		add(file, "%s solace: topic %q cannot be consumed from -- a Solace source must be a queue; create a queue subscribed to %q on the broker and name that queue in 'queue:' instead", which, s.Dest, s.Dest)
	}
	if s.ConnRef != "" {
		if s.SetsConnFields() {
			add(file, "%s (%s) uses conn-ref %q, so it may set only queue/topic — move the connection details into connections.%s", which, s.System, s.ConnRef, s.ConnRef)
		}
		if conn, ok := conns[s.ConnRef]; !ok {
			add(file, "%s (%s) conn-ref %q is not defined under connections", which, s.System, s.ConnRef)
		} else if conn.System != s.System {
			add(file, "%s conn-ref %q is a %q connection but is referenced under %q", which, s.ConnRef, conn.System, s.System)
		}
		edaAdvisory(warn, file, s, isSource)
		return
	}
	checkTuple(add, file, which, s, stores)
	edaAdvisory(warn, file, s, isSource)
}

// checkCred validates one credential position: the literal and `-env` forms are
// mutually exclusive, an `-env` value must be an environment-variable name (not
// a `${...}` reference or a value), and a `${` in the literal form is almost
// always someone reaching for the `-env` key.
//
// env, when non-nil, also confirms the named variable is actually set, so a
// missing credential is caught while linting rather than mid-deploy.
func checkCred(add, warn func(string, string, ...any), env func(string) (string, bool), file, label string, c spec.Cred) {
	if c.Both() {
		add(file, "%s sets both a literal value and %s-env; use one or the other", label, label)
		return
	}
	if c.EnvVar != "" {
		switch {
		case strings.Contains(c.EnvVar, "${"):
			add(file, "%s-env %q must be a bare variable name, not a ${...} reference", label, c.EnvVar)
		case strings.HasPrefix(c.EnvVar, spec.GeneratedNamePrefix):
			// An -env credential is mounted under the variable name it gives, and
			// so shares one namespace with the names the tool derives for literals.
			// Reserving this prefix is what keeps the two apart: without it a
			// variable spelled like a derived name would put two credentials on one
			// mounted file. envNameRE would accept it (a leading underscore is a
			// legal identifier), so it needs its own case.
			add(file, "%s-env %q starts with %s, which is reserved for the mount names this tool derives for itself; rename the variable so it falls outside that prefix", label, c.EnvVar, spec.GeneratedNamePrefix)
		case !envNameRE.MatchString(c.EnvVar):
			add(file, "%s-env %q is not a valid environment variable name (letters, digits and underscore; not starting with a digit)", label, c.EnvVar)
		case env != nil:
			// Advisory only. Authoring a spec, generating a config, or linting on
			// a laptop must not require every production credential to be
			// exported; the deploy path resolves values and fails hard there.
			if _, ok := env(c.EnvVar); !ok {
				warn(file, "%s-env names %s, which is not set in this environment; deploying will fail until it is exported", label, c.EnvVar)
			}
		}
		return
	}
	if strings.Contains(c.Literal, "${") {
		warn(file, "%s looks like a variable reference; it is used as a literal value. Use %s-env: VAR to read it from the environment instead", label, label)
	}
}

// checkSideCredentials validates both credential positions of one side.
func checkSideCredentials(add, warn func(string, string, ...any), env func(string) (string, bool), file, label string, s spec.Side) {
	userKey, passKey := "client-username", "client-password"
	if s.System == spec.SystemMQ {
		userKey, passKey = "user", "password"
	}
	checkCred(add, warn, env, file, label+" "+userKey, s.Username())
	checkCred(add, warn, env, file, label+" "+passKey, s.Secret())
}

// storeNameRE is what a tls.stores name may look like. The name is the mounted
// file's name, the stores Secret's key and part of the podman secret's name, and
// its upper-cased form names a literal store password's mount; lowercase letters
// and digits joined by single hyphens are valid in every one of those and keep
// that password name unique to the store (consolidate.StorePasswordName).
var storeNameRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// checkStoreFiles checks each tls.stores entry: its name, and its definition
// (checkStoreDefinition). Every reader wires a store only when it is
// configured (spec.Store.Configured), so a store that is neither created nor
// names its PKCS12 would otherwise be silently skipped -- the connection
// trusting the JVM default store, or presenting no client certificate, while
// env.yaml says otherwise.
func checkStoreFiles(add func(string, string, ...any), d *spec.Defaults) {
	for _, name := range d.TLS.StoreNames() {
		if len(name) > 63 || !storeNameRE.MatchString(name) {
			add(fileEnv, "tls.stores %q: a store name must be lowercase letters and digits joined by single hyphens, at most 63 characters, because it names the mounted file, the Kubernetes Secret key and the podman secret; rename it", name)
		}
		checkStoreDefinition(add, name, d.TLS.Stores[name])
	}
}

// checkUnusedStores warns about a tls.stores entry no connection, workflow side
// or leader-election session selects: nothing references it, so no platform
// mounts it -- usually a typo in a selector, or a store left behind.
func checkUnusedStores(warn func(string, string, ...any), wfs []spec.Workflow, d *spec.Defaults) {
	if len(d.TLS.Stores) == 0 {
		return
	}
	used := map[string]bool{}
	mark := func(s spec.Side) {
		used[s.Truststore] = true
		used[s.Keystore] = true
	}
	for _, c := range d.Connections {
		mark(c)
	}
	for _, wf := range wfs {
		mark(wf.Source)
		mark(wf.Target)
	}
	if s := d.LeaderElection.Session; s != nil {
		mark(*s)
	}
	for _, name := range d.TLS.StoreNames() {
		if !used[name] {
			warn(fileEnv, "tls.stores %q is not selected by any connection, so it is not mounted; remove it, or select it with truststore: or keystore:", name)
		}
	}
}

// checkDefaultsCredentials covers the credential positions that live in env.yaml
// itself rather than on a workflow side: each store's password, the management
// users, and the leader-election session.
func checkDefaultsCredentials(add, warn func(string, string, ...any), ctx Context, d *spec.Defaults) {
	for _, name := range d.TLS.StoreNames() {
		checkCred(add, warn, ctx.Env, fileEnv, "tls.stores."+name+".password", d.TLS.Stores[name].Secret())
	}
	for i, u := range d.Security.Users {
		label := fmt.Sprintf("security.users[%d].password", i)
		checkCred(add, warn, ctx.Env, fileEnv, label, u.Secret())
	}
	if s := d.LeaderElection.Session; s != nil {
		checkSideCredentials(add, warn, ctx.Env, fileEnv, "leader-election session", *s)
	}
}

// checkTuple validates the connection fields of a side (no destination), shared
// by inline workflow sides, connection definitions, and the leader-election session.
func checkTuple(add func(string, string, ...any), file, label string, s spec.Side, stores spec.TLSConfig) {
	switch s.System {
	case spec.SystemSolace:
		if s.Host == "" {
			add(file, "%s solace: missing 'host'", label)
		} else if !strings.HasPrefix(s.Host, "tcp://") && !strings.HasPrefix(s.Host, "tcps://") {
			add(file, "%s solace: host %q must start with tcp:// or tcps://", label, s.Host)
		}
		if s.MsgVPN == "" {
			add(file, "%s solace: missing 'msg-vpn'", label)
		}
		// user and pass can be optional
		// if s.ClientUser == "" {
		// 	add(file, "%s solace: missing 'client-username'", label)
		// }
		// if s.ClientPass == "" {
		// 	add(file, "%s solace: missing 'client-password'", label)
		// }
		if !strings.HasPrefix(s.Host, "tcps://") {
			if s.KeyAlias != "" {
				add(file, "%s solace: key-alias (mTLS) requires a tcps:// host", label)
			}
			if s.Truststore != "" || s.Keystore != "" {
				add(file, "%s solace: truststore/keystore select TLS stores, which need a tcps:// host", label)
			}
		}
		checkStoreSelection(add, file, label+" solace", s, stores)
	case spec.SystemMQ:
		if s.ConnName == "" {
			add(file, "%s mq: missing 'conn-name'", label)
		} else if !connNameRE.MatchString(s.ConnName) {
			add(file, "%s mq: conn-name %q must be host(port)[,host(port)]", label, s.ConnName)
		}
		if s.QueueManager == "" {
			add(file, "%s mq: missing 'queue-manager'", label)
		}
		if s.Channel == "" {
			add(file, "%s mq: missing 'channel'", label)
		}
		// user and password can be optional for connection
		// if s.User == "" {
		// 	add(file, "%s mq: missing 'user'", label)
		// }
		// if s.Password == "" {
		// 	add(file, "%s mq: missing 'password'", label)
		// }
		if (s.Cipher != "" || s.KeyAlias != "") && !s.TLS {
			add(file, "%s mq: cipher/key-alias require 'tls: true'", label)
		}
		if (s.Truststore != "" || s.Keystore != "") && !s.TLS {
			add(file, "%s mq: truststore/keystore require 'tls: true'", label)
		}
		checkStoreSelection(add, file, label+" mq", s, stores)
	}
}

// checkMQCipher warns about each MQ connection that sets tls: true but names
// no cipher suite: no cipher:, and no ssl-cipher-suite or ssl-cipher-spec key
// of its own or from mq-defaults. IBM's JMS client negotiates TLS only when a
// cipher suite is set, so that connection would not use TLS at all, and a
// channel that requires it refuses the connection. A warning rather than an
// error: the connector still starts, and only the queue manager knows what its
// channel requires. A connection is checked where it is written -- each
// connections entry, each inline side; a conn-ref side is its connection's.
func checkMQCipher(warn func(string, string, ...any), wfs []spec.Workflow, d *spec.Defaults) {
	if hasCipherKey(d.MQDefaults) {
		return
	}
	check := func(file, label string, s spec.Side) {
		if s.System == spec.SystemMQ && s.TLS && s.Cipher == "" && !hasCipherKey(s.Extra) {
			warn(file, "%s mq: tls: true sets no cipher suite, and the IBM MQ client negotiates TLS only when one is set, so this connection would not use TLS; set cipher: to the JCE name of the channel's CipherSpec (for example TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384)", label)
		}
	}
	names := make([]string, 0, len(d.Connections))
	for name := range d.Connections {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		check(fileEnv, "connections."+name, d.Connections[name])
	}
	for _, wf := range wfs {
		if wf.SourceSet && wf.Source.ConnRef == "" {
			check(wf.File, "source", wf.Source)
		}
		if wf.TargetSet && wf.Target.ConnRef == "" {
			check(wf.File, "target", wf.Target)
		}
	}
}

// checkStoreSelection checks the stores a connection selects: each must be
// defined under tls.stores, a key-alias picks a key from the keystore it
// selects, so it needs one, and a created store must be what it is selected as
// (checkCreatedSelection).
func checkStoreSelection(add func(string, string, ...any), file, where string, s spec.Side, stores spec.TLSConfig) {
	for _, sel := range []struct{ key, name string }{{"truststore", s.Truststore}, {"keystore", s.Keystore}} {
		if sel.name == "" {
			continue
		}
		if _, ok := stores.Stores[sel.name]; !ok {
			defined := "none"
			if names := stores.StoreNames(); len(names) > 0 {
				defined = strings.Join(names, ", ")
			}
			add(file, "%s: %s %q is not defined under tls.stores (defined: %s); add it or fix the name", where, sel.key, sel.name, defined)
		}
	}
	if s.KeyAlias != "" && s.Keystore == "" {
		add(file, "%s: key-alias %q selects a key from a keystore, but no keystore is selected; add keystore: <store>", where, s.KeyAlias)
	}
	checkCreatedSelection(add, file, where, s, stores)
}

// edaAdvisory emits the event-driven-architecture warning (allowed, not an error):
// a Solace queue destination is point-to-point. The Solace topic source it used to
// warn about is now rejected outright in checkSide, so nothing is advisory there.
func edaAdvisory(warn func(string, string, ...any), file string, s spec.Side, isSource bool) {
	if s.System != spec.SystemSolace {
		return
	}
	if !isSource && s.DestKind == spec.DestQueue {
		warn(file, "target solace: producing to queue %q is point-to-point and couples this flow to one endpoint. EDA favors publishing to a topic and letting the broker fan out to subscribed queues, so producers stay unaware of consumers (loose coupling)", s.Dest)
	}
}

// checkConnections validates each reusable connection definition (no destination,
// no nested conn-ref, complete tuple), in sorted order for stable messages.
func checkConnections(add, warn func(string, string, ...any), env func(string) (string, bool), d *spec.Defaults, stores spec.TLSConfig) {
	names := make([]string, 0, len(d.Connections))
	for name := range d.Connections {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		c := d.Connections[name]
		label := "connections." + name
		if !c.HasSystem() {
			add(fileEnv, "%s must specify exactly one of 'solace:' or 'mq:'", label)
			continue
		}
		if c.ConnRef != "" {
			add(fileEnv, "%s must not use conn-ref (a connection is the referent, not a referrer)", label)
		}
		if c.DestKind != "" {
			add(fileEnv, "%s must not define queue/topic (a connection carries only connection details)", label)
		}
		checkTuple(add, fileEnv, label, c, stores)
		checkSideCredentials(add, warn, env, fileEnv, label, c)
	}
}

// checkLeaderElection validates leader-election mode + (for active_*) queue and
// a Solace management session (conn-ref to a solace connection, or inline session).
func checkLeaderElection(add func(string, string, ...any), d *spec.Defaults, stores spec.TLSConfig) {
	le := d.LeaderElection
	if !le.Present || le.Mode == "" || le.Mode == spec.LeaderStandalone {
		return
	}
	if le.Mode != spec.LeaderActiveActive && le.Mode != spec.LeaderActiveStby {
		add(fileEnv, "leader-election mode %q is invalid (want standalone, active_active, or active_standby)", le.Mode)
		return
	}
	if le.Queue == "" {
		add(fileEnv, "leader-election mode %q requires a 'queue'", le.Mode)
	}
	// conn-ref wins in consolidate, so an inline block alongside one is dead
	// config -- and dead config that is still credential-checked, which produces
	// errors about a session nothing renders.
	if le.ConnRef != "" && le.Session != nil {
		add(fileEnv, "leader-election sets both conn-ref %q and an inline session: block; keep one", le.ConnRef)
	}
	switch {
	case le.ConnRef != "":
		if conn, ok := d.Connections[le.ConnRef]; !ok {
			add(fileEnv, "leader-election conn-ref %q is not defined under connections", le.ConnRef)
		} else if conn.System != spec.SystemSolace {
			add(fileEnv, "leader-election conn-ref %q must be a solace connection (got %q)", le.ConnRef, conn.System)
		}
	case le.Session != nil:
		if le.Session.System != spec.SystemSolace {
			add(fileEnv, "leader-election session must be a solace connection")
		} else {
			checkTuple(add, fileEnv, "leader-election session", *le.Session, stores)
		}
	default:
		add(fileEnv, "leader-election mode %q requires a solace session (conn-ref or inline session:)", le.Mode)
	}
	// A management session coordinates leadership; it has no binding, so a
	// destination or consumer/producer tuning written here renders nothing. The
	// management queue is leader-election.queue, one level up -- which is the
	// mistake this catches.
	if le.Session != nil {
		if got := le.Session.BindingFields(); len(got) > 0 {
			add(fileEnv, "leader-election.session may not set queue/topic/consumer/producer: a management session is a connection, not a binding (it sets %s here), and the management queue is leader-election.queue, one level up", strings.Join(got, ", "))
		}
	}
}

// checkLeaderSessionPassword flags a management session whose broker tuple is
// one the workflows already bind but whose password disagrees with it. The dedup
// tuple omits the password, so the two are one binder and one mounted credential
// -- consolidate shares the stable secret name on purpose, so the credential is
// mounted once -- and the binder's password, recorded first, is the one the
// session would silently authenticate with. Fatal for the same reason
// checkPasswordConflicts is.
func checkLeaderSessionPassword(add func(string, string, ...any), d *spec.Defaults, wfs []spec.Workflow) {
	le := d.LeaderElection
	if !le.Present || le.Mode == "" || le.Mode == spec.LeaderStandalone {
		return
	}
	sess := le.Session
	if le.ConnRef != "" {
		c, ok := d.Connections[le.ConnRef]
		if !ok {
			return // the dangling ref is already reported by checkLeaderElection
		}
		sess = &c
	}
	if sess == nil || sess.System != spec.SystemSolace {
		return
	}
	cred := sess.Secret()
	if cred.Empty() {
		return
	}
	key := sess.DedupKey()
	for _, wf := range wfs {
		for _, s := range []spec.Side{wf.Source, wf.Target} {
			if s.System != spec.SystemSolace || s.DedupKey() != key {
				continue
			}
			if b := s.Secret(); !b.Empty() && b.Key() != cred.Key() {
				add(fileEnv, "the leader-election session uses %s, but %s reaches the same broker tuple with a different password: they collapse onto one binder and one mounted credential, so give them a single password or make the tuples distinct", cred.Describe(), wf.File)
				return
			}
		}
	}
}

// checkStatusUser guards the reserved read-only actuator account the tool
// injects into every rendered application.yml (named spec.StatusUserName).
// Management security is always on, so this always runs. No author-configured
// user may claim that name -- it would collide with the account the tool adds
// itself. If the account's generated password is overridden via
// spec.StatusUserPasswordEnvVar, the override must survive being rendered as
// a literal into application.yml and parsed back out of that file by the
// generated status script.
func checkStatusUser(add func(string, string, ...any), env func(string) (string, bool), d *spec.Defaults) {
	for i, u := range d.Security.Users {
		if u.Name == spec.StatusUserName {
			add(fileEnv, "security.users[%d].name %q is reserved for the tool's own read-only status account used by the generated status script; choose a different name", i, u.Name)
		}
	}
	if env == nil {
		return
	}
	v, ok := env(spec.StatusUserPasswordEnvVar)
	if !ok || v == "" {
		return
	}
	if !safeStatusPassword(v) {
		add(fileEnv, "%s is set but its value contains a character the generated status script cannot round-trip: the password is rendered as a literal into application.yml and parsed back out by a shell script, so whitespace, quotes, backslash, and ${...} would corrupt the YAML or break the parse. Use only printable ASCII, excluding those characters", spec.StatusUserPasswordEnvVar)
	}
}

// checkSecurityUserRoles gates the roles an operator grants their own actuator
// accounts. Roles are passed through to the connector verbatim, so this is not
// an allowlist of known names -- the connector owns that vocabulary and a
// hardcoded list here would reject a role it adds later. What is checked is that
// each entry is usable at all: an empty role would render as a bare "- " item
// the connector cannot map to an authority, and an unsafe-charset role is far
// more likely a typo than a real authority name.
//
// The reserved status account is not covered here: the tool appends it with no
// roles at all (consolidate.applyStatusAccess), which is what keeps it
// read-only, and checkStatusUser already rejects an operator claiming its name.
func checkSecurityUserRoles(add func(string, string, ...any), d *spec.Defaults) {
	for i, u := range d.Security.Users {
		for j, r := range u.Roles {
			if strings.TrimSpace(r) == "" {
				add(fileEnv, "security.users[%d].roles[%d] is empty: give the role a name (for example %q, which grants the read/write access needed to POST to /actuator/workflows) or drop the entry", i, j, "admin")
				continue
			}
			if !SafeToken(r) {
				add(fileEnv, "security.users[%d].roles[%d] %q contains an unsafe character (%s); a role is an authority name passed to the connector verbatim", i, j, r, UnsafeTokenReason)
			}
		}
	}
}

// checkStoreSelectionConflicts flags binders (same dedup tuple) whose sides
// select different stores or key-aliases: one connection trusts one store and
// presents one certificate. It is strict -- a side that selects nothing
// conflicts with one that selects a store -- because the merged binder would
// otherwise trust, or present, something a side never asked for.
func checkStoreSelectionConflicts(add func(string, string, ...any), wfs []spec.Workflow) {
	type seen struct {
		sel  [3]string
		file string
	}
	keys := [3]string{"truststore", "keystore", "key-alias"}
	show := func(v string) string {
		if v == "" {
			return "none"
		}
		return fmt.Sprintf("%q", v)
	}
	byKey := map[string]seen{}
	for _, wf := range wfs {
		for _, s := range []spec.Side{wf.Source, wf.Target} {
			if !s.HasSystem() {
				continue
			}
			sel := [3]string{s.Truststore, s.Keystore, s.KeyAlias}
			key := s.DedupKey()
			prev, ok := byKey[key]
			if !ok {
				byKey[key] = seen{sel, wf.File}
				continue
			}
			for i := range keys {
				if prev.sel[i] != sel[i] {
					add(wf.File, "conflicting %s %s vs %s for the same binder (also in %s): one connection trusts one store and presents one certificate -- give every side the same value, or define the connection once under connections: and use conn-ref", keys[i], show(sel[i]), show(prev.sel[i]), prev.file)
				}
			}
		}
	}
}

// checkPasswordConflicts flags binders (same dedup tuple) whose sides declare
// different passwords. The dedup tuple deliberately omits the password, so two
// sides that disagree still collapse into one binder and consolidate keeps only
// the first (by filename) -- silently authenticating every workflow on that
// binder with a credential the later file never asked for. An auth mismatch on
// one connection is a real misconfiguration, so unlike the cipher conflict
// (last-wins warning) this is fatal.
func checkPasswordConflicts(add func(string, string, ...any), wfs []spec.Workflow) {
	type seen struct{ pass, file string }
	byKey := map[string]seen{}
	visit := func(file string, s spec.Side) {
		if !s.HasSystem() {
			return
		}
		c := s.Secret()
		if c.Empty() {
			return
		}
		key := s.DedupKey()
		if prev, ok := byKey[key]; ok {
			if prev.pass != c.Key() {
				add(file, "conflicting password for the same binder: this side uses %s, %s uses a different one — one connection cannot authenticate two ways, so give it a single password or make the tuples distinct", c.Describe(), prev.file)
			}
			return
		}
		byKey[key] = seen{c.Key(), file}
	}
	for _, wf := range wfs {
		visit(wf.File, wf.Source)
		visit(wf.File, wf.Target)
	}
}

func checkDuplicateSources(warn func(string, string, ...any), wfs []spec.Workflow) {
	type seen struct{ file string }
	byKey := map[string]seen{}
	for _, wf := range wfs {
		s := wf.Source
		if !s.HasSystem() {
			continue
		}
		key := s.DedupKey() + "|" + s.Dest
		if prev, ok := byKey[key]; ok {
			warn(wf.File, "source %q is also consumed in %s (duplicate source on the same binder)", s.Dest, prev.file)
			continue
		}
		byKey[key] = seen{wf.File}
	}
}

func checkKube(add, warn func(string, string, ...any), ctx Context) {
	if err := CheckDeployCommand(PlatformKubernetes, ctx.Kube.Command, ctx.AllowCommands); err != nil {
		add(fileEnv, "kubernetes.command %s", err)
	}

	dep := ctx.Kube.Deployment
	if dep.Name == "" {
		add(fileEnv, "deployment.name is required")
	} else if !isDNS1123(dep.Name) {
		add(fileEnv, "deployment.name %q is not a valid DNS-1123 label", dep.Name)
	} else {
		// Every object the tool creates is named after deployment.name, and each
		// of those names must still be a valid DNS-1123 label -- caught here
		// rather than by the API server mid-apply. Which ones exist depends on
		// what the config asks the tool to build, so the list is the instance's
		// own rather than a fixed longest suffix.
		for _, n := range ctx.Kube.CreatedNames() {
			if len(n) > 63 {
				add(fileEnv, "deployment.name %q is too long: it derives the name %q, which exceeds the 63-char DNS-1123 limit", dep.Name, n)
				break
			}
		}
	}
	if dep.Namespace == "" {
		add(fileEnv, "deployment.namespace is required")
	} else if !isDNS1123(dep.Namespace) {
		add(fileEnv, "deployment.namespace %q is not a valid DNS-1123 label", dep.Namespace)
	}
	if dep.Image != "" {
		add(fileEnv, "kubernetes.deployment.image is no longer configured here: the image moved to the top-level image: block (repo/name/tag) so one declaration serves every platform. Remove kubernetes.deployment.image")
	}
	if dep.Timezone != "" {
		add(fileEnv, "kubernetes.deployment.timezone is no longer configured here: the container timezone moved to the top-level timezone: key so one declaration serves every platform. Remove kubernetes.deployment.timezone")
	}
	// Both land unquoted in the Deployment piped to kubectl, so a newline would
	// add keys the spec never declared.
	checkQuantity(add, "kubernetes.deployment.resources.cpu", dep.Resources.CPU)
	checkQuantity(add, "kubernetes.deployment.resources.memory", dep.Resources.Memory)
	// The one key Resources shares with docker and podman that a pod spec has no
	// field for: refused rather than ignored, so the pinning the operator asked
	// for cannot silently go missing.
	if dep.Resources.CPUSet != "" {
		add(fileEnv, "kubernetes.deployment.resources.cpuset %q is not supported: Kubernetes has no field that pins a pod to specific cores. Remove kubernetes.deployment.resources.cpuset (docker.resources.cpuset and podman.resources.cpuset do pin)", dep.Resources.CPUSet)
	}
	checkNodeSelector(add, dep.NodeSelector)
	checkTolerations(add, dep.Tolerations)
	checkSpreadAndAffinity(add, dep.Spread, &dep.Affinity)

	// service.port is the same scalar / "host:container" shape as docker/podman
	// ports (Port.UnmarshalYAML enforces the shape itself at parse); range-check
	// both sides regardless of service.enabled, since an unset port is already
	// defaulted to management.port by the time validate sees it.
	checkPortRange(add, "kubernetes.service.port", ctx.Kube.Service.Port)

	// standalone requires a single replica.
	mode := ctx.Defaults.LeaderElection.Mode
	if (mode == "" || mode == spec.LeaderStandalone) && dep.Replicas > 1 {
		add(fileEnv, "leader-election standalone requires replicas: 1 (got %d)", dep.Replicas)
	}

	// Secret wiring checks. Every existing: name here is emitted verbatim as a
	// secretRef, so it is held to the same DNS-1123 rule the cluster would apply
	// anyway -- caught at the gate with a readable message instead of by kubectl
	// mid-apply. A created Secret's name is derived from deployment.name and
	// checked with it above.
	if c := ctx.Kube.Secrets.Credentials; c != nil {
		// create and existing are mutually exclusive: Render takes the create
		// branch when both are set, which would emit a Secret doc over the very
		// object 'existing' names. An omitted block is checkTargets' concern
		// (an error once anything references a credential); a present but
		// undecided block is rejected here.
		if (c.Create != nil) == (c.Existing != "") {
			add(fileEnv, "kubernetes.secrets.credentials must set exactly one of 'create' or 'existing'")
		}
		if c.Create != nil {
			if removed := c.Create.RemovedKeys(); len(removed) > 0 {
				add(fileEnv, "kubernetes.secrets.credentials.create no longer takes %s: the Secret's keys are every credential the config references, and their values come from the literals and -env variables those fields name. Remove %s", strings.Join(removed, "/"), strings.Join(removed, ", "))
			}
		}
		if c.Existing != "" {
			checkSecretName(add, "kubernetes.secrets.credentials.existing", c.Existing)
		}
	}
	if s := ctx.Kube.Secrets.Stores; s != nil && s.Existing != "" {
		// The hard tier of the retired stores block: existing: NAME meant "the
		// stores are already in Secret NAME", which is now said on each store.
		// A teardown does not depend on it, so remove only warns.
		report := add
		if ctx.Teardown {
			report = warn
		}
		report(fileEnv, "%s", retiredStoresExisting(s.Existing, resolveWorkflows(ctx.Workflows, ctx.Defaults), ctx.Defaults, ctx.Kube))
	}
	checkImagePull(add, warn, ctx)
	if ctx.Lint {
		checkRetiredCreateNames(add, ctx.Kube)
	}

	if ctx.Kube.Logging != nil {
		add(fileEnv, "kubernetes.logging is no longer configured here: syslog moved to the top-level logging: block (beside logging.level) so one declaration serves every platform. Remove kubernetes.logging")
	}
	checkLibs(add, ctx.Kube)
}

// checkSyslog validates the optional top-level logging.syslog block.
//
// It takes the block rather than a section because it is no longer a kubernetes
// key: the same settings drive the docker and podman renderers, so the checks
// have to run whichever platform is being generated.
func checkSyslog(add, warn func(string, string, ...any), s *spec.Syslog) {
	if s == nil {
		return
	}
	if s.Host == "" {
		add(fileEnv, "logging.syslog.host is required")
	} else if !hostRE.MatchString(s.Host) {
		add(fileEnv, "logging.syslog.host %q may only contain letters, digits, '.', ':', '_' and '-'", s.Host)
	}
	if s.Port < 1 || s.Port > 65535 {
		add(fileEnv, "logging.syslog.port must be 1-65535 (got %d)", s.Port)
	}
	switch s.Protocol {
	case spec.SyslogUDP:
	case spec.SyslogTCP:
		warn(fileEnv, "logging.syslog protocol tcp requires the logstash-logback-encoder jar on the connector classpath (provide it via libs)")
	default:
		add(fileEnv, "logging.syslog.protocol must be %q or %q (got %q)", spec.SyslogUDP, spec.SyslogTCP, s.Protocol)
	}
}

// checkLibs validates the optional libs block (exactly one provisioning mode).
func checkLibs(add func(string, string, ...any), k *spec.Kubernetes) {
	lb := k.Libs
	if lb == nil {
		return
	}
	modes := 0
	for _, set := range []bool{lb.PVC != nil, lb.Download != nil} {
		if set {
			modes++
		}
	}
	if modes != 1 {
		add(fileEnv, "libs must set exactly one of 'pvc' or 'download' (got %d)", modes)
		return
	}
	switch {
	case lb.PVC != nil:
		p := lb.PVC
		if (p.Create != nil) == (p.Existing != "") {
			add(fileEnv, "libs.pvc must set exactly one of 'create' or 'existing'")
			return
		}
		if p.Existing != "" && !isDNS1123(p.Existing) {
			add(fileEnv, "libs.pvc.existing %q is not a valid DNS-1123 label", p.Existing)
		}
		if c := p.Create; c != nil {
			// The PersistentVolume is cluster-scoped, so its name carries the
			// namespace to stop two releases fighting over one object -- and the
			// result is still a single DNS-1123 label. Caught here rather than by
			// the API server mid-apply, the same way the claim itself is checked
			// with deployment.name.
			if pv := spec.LibsPVName(k.Deployment.Namespace, k.LibsPVCName()); len(pv) > 63 {
				add(fileEnv, "libs.pvc.create derives the PersistentVolume name %q, which exceeds the 63-char DNS-1123 limit: shorten deployment.name or deployment.namespace", pv)
			}
			checkQuantity(add, "libs.pvc.create.storage", c.Storage)
			if c.NFS.Server == "" || c.NFS.Path == "" {
				add(fileEnv, "libs.pvc.create requires nfs.server and nfs.path")
			} else {
				// Both land unquoted in the PersistentVolume manifest piped to
				// kubectl, so a newline would inject a sibling key.
				if !hostRE.MatchString(c.NFS.Server) {
					add(fileEnv, "libs.pvc.create nfs.server %q may only contain letters, digits, '.', ':', '_' and '-'", c.NFS.Server)
				}
				if !safeHostPath(c.NFS.Path) {
					add(fileEnv, "libs.pvc.create nfs.path %q contains an unsafe character (no whitespace, quotes, control chars, or shell metacharacters)", c.NFS.Path)
				}
			}
		}
	case lb.Download != nil:
		d := lb.Download
		if len(d.URLs) == 0 {
			add(fileEnv, "libs.download requires a non-empty 'urls' list")
		}
		for _, u := range d.URLs {
			if !safeLibsURL(u) {
				add(fileEnv, "libs.download url %q must be http(s) and contain no spaces, quotes, or control characters", u)
			}
		}
		if d.PVC != "" && !isDNS1123(d.PVC) {
			add(fileEnv, "libs.download.pvc %q is not a valid DNS-1123 label", d.PVC)
		}
		// The initContainer's image: line is written unquoted.
		if d.Image != "" && !SafeToken(d.Image) {
			add(fileEnv, "libs.download.image %q contains an unsafe character (no spaces, quotes, backslash, control chars, or shell metacharacters)", d.Image)
		}
	}
}

// quantityRE is a Kubernetes resource quantity as the API server parses one:
// a number (1, 0.5, .5, 1.) with an optional binary (Ki..Ei) or decimal
// (n, u, m, k..E) suffix, or a decimal exponent (1e3). A sign is not accepted:
// no request, limit or claim size is negative.
var quantityRE = regexp.MustCompile(`^([0-9]+(\.[0-9]*)?|\.[0-9]+)([KMGTPE]i|[numkMGTPE]|[eE][-+]?[0-9]+)?$`)

// checkQuantity holds a value written unquoted into the manifest as a resource
// quantity to the quantity grammar, so it can neither inject a key nor fail
// the apply. Empty means unset.
func checkQuantity(add func(string, string, ...any), field, v string) {
	if v != "" && !quantityRE.MatchString(v) {
		add(fileEnv, "%s %q is not a Kubernetes quantity: a number with an optional unit, such as 500m, 1, 0.5, 512Mi or 1Gi", field, v)
	}
}

var (
	// containerCPURE is a docker/podman cpu quota: a plain number of CPUs. Both
	// engines take a decimal, so the Kubernetes millicpu spelling (500m) is out.
	containerCPURE = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,6})?$`)
	// containerMemoryRE is docker's and podman's memory size: a count of bytes
	// with an optional b, k, m or g in either case. A Kubernetes quantity (1Gi)
	// is not one: the engines read the 'i' as a malformed unit.
	containerMemoryRE = regexp.MustCompile(`^([0-9]{1,18})([bkmgBKMG]?)$`)
	// cpusetItemRE is one cpuset element, a core number or a low-high range.
	cpusetItemRE = regexp.MustCompile(`^([0-9]{1,6})(-([0-9]{1,6}))?$`)
)

// minContainerMemory is the least memory docker and podman accept for a
// container, 6 MiB; below it the engine refuses to create the container.
const minContainerMemory = 6 << 20

// checkContainerResources holds a docker or podman section's resources to the
// grammar the engine reads. Each value lands as-is in a compose line or a
// PodmanArgs= directive, so a newline would add content the spec never
// declared, and one the engine rejects would fail the deploy at the very end.
// Empty means unset. Kubernetes has its own quantity grammar (checkQuantity).
func checkContainerResources(add func(string, string, ...any), section string, r spec.Resources) {
	if r.CPU != "" && noLeftoverVar(add, section+".resources.cpu", r.CPU) {
		if !containerCPURE.MatchString(r.CPU) {
			add(fileEnv, "%s.resources.cpu %q is not a number of CPUs: write a plain number such as 1 or 1.5 (docker and podman take a quota, not a Kubernetes quantity such as 500m)", section, r.CPU)
		} else if f, _ := strconv.ParseFloat(r.CPU, 64); f == 0 {
			add(fileEnv, "%s.resources.cpu %q is zero: write a number above 0, or remove the key", section, r.CPU)
		}
	}
	if r.CPUSet != "" && noLeftoverVar(add, section+".resources.cpuset", r.CPUSet) && !validCPUSet(r.CPUSet) {
		add(fileEnv, "%s.resources.cpuset %q is not a CPU list: write core numbers and ranges separated by commas, such as 0-3,5, with each range running low to high", section, r.CPUSet)
	}
	if r.Memory != "" && noLeftoverVar(add, section+".resources.memory", r.Memory) {
		m := containerMemoryRE.FindStringSubmatch(r.Memory)
		if m == nil {
			add(fileEnv, "%s.resources.memory %q is not a container memory size: write a number with an optional unit b, k, m or g, such as 512m or 1g (docker and podman take no Kubernetes quantity such as 1Gi)", section, r.Memory)
			return
		}
		n, _ := strconv.ParseInt(m[1], 10, 64)
		mult := int64(1)
		switch strings.ToLower(m[2]) {
		case "k":
			mult = 1 << 10
		case "m":
			mult = 1 << 20
		case "g":
			mult = 1 << 30
		}
		// A count too large to multiply is far above the floor, so it passes.
		if n <= math.MaxInt64/mult && n*mult < minContainerMemory {
			add(fileEnv, "%s.resources.memory %q is below 6m, the least docker and podman accept for a container: write at least 6m, or remove the key", section, r.Memory)
		}
	}
}

// noLeftoverVar reports whether v is free of a "${" reference, adding the
// error when it is not. ${VAR} and ${VAR:default} are expanded before
// validation, so one still here is an unset variable with no default.
func noLeftoverVar(add func(string, string, ...any), field, v string) bool {
	if strings.Contains(v, "${") {
		add(fileEnv, "%s %q still holds a ${...} reference: it is an unset variable with no default. Set the variable, give it a :default, or write the value", field, v)
		return false
	}
	return true
}

// validCPUSet reports whether s is a cpuset list: comma-separated core numbers
// and low-high ranges, at most six digits each. The same rule go-deploy-utility
// applies, restated here because this module does not import it.
func validCPUSet(s string) bool {
	for _, item := range strings.Split(s, ",") {
		m := cpusetItemRE.FindStringSubmatch(item)
		if m == nil {
			return false
		}
		if m[3] != "" {
			lo, _ := strconv.Atoi(m[1])
			hi, _ := strconv.Atoi(m[3])
			if lo > hi {
				return false
			}
		}
	}
	return true
}

// checkExtraHosts gates the top-level extra-hosts: list. It applies on every
// platform, so like java-options it runs only when one is in play. Each address
// and name is written into a compose item, a PodmanArgs= line or a pod spec, so
// both are held to their grammar: an address must parse, with no zone because a
// container cannot resolve the host's interface, and a name must be a DNS-1123
// subdomain. A name listed twice is refused, since it resolves to one address.
func checkExtraHosts(add func(string, string, ...any), ctx Context) {
	if !ctx.CheckKubernetes && !ctx.CheckDocker && !ctx.CheckPodman {
		return
	}
	seen := map[string]string{}
	for i, h := range ctx.ExtraHosts {
		at := fmt.Sprintf("extra-hosts[%d]", i)
		switch {
		case h.IP == "":
			add(fileEnv, "%s.ip is required: write an IPv4 or IPv6 address such as 10.0.0.5, or host-gateway on docker and podman", at)
		case h.IP == spec.HostGateway:
		default:
			if a, err := netip.ParseAddr(h.IP); err != nil {
				add(fileEnv, "%s.ip %q is not an IP address: write an IPv4 or IPv6 address such as 10.0.0.5, or host-gateway on docker and podman", at, h.IP)
			} else if a.Zone() != "" {
				add(fileEnv, "%s.ip %q carries a zone: remove the %%%s suffix, since a container cannot resolve the host's interface names", at, h.IP, a.Zone())
			}
		}
		if len(h.Hostnames) == 0 {
			add(fileEnv, "%s.hostnames is required: list at least one name for %q", at, h.IP)
		}
		for j, name := range h.Hostnames {
			field := fmt.Sprintf("%s.hostnames[%d]", at, j)
			if !isDNSSubdomain(name) {
				add(fileEnv, "%s %q is not a valid DNS-1123 hostname: use lowercase letters, digits and '-' in dot-separated labels of at most 63 characters, 253 in all", field, name)
				continue
			}
			if prev, ok := seen[name]; ok {
				add(fileEnv, "%s %q is already listed in %s: a name resolves to one address, so list it under one entry", field, name, prev)
				continue
			}
			seen[name] = field
		}
	}
}

// checkKubeExtraHosts warns that kubernetes leaves host-gateway out. docker and
// podman resolve it to the host, but a pod spec's hostAliases takes an address
// only, so the Deployment renderer skips the entry rather than the file failing.
func checkKubeExtraHosts(warn func(string, string, ...any), hosts []spec.ExtraHost) {
	for i, h := range hosts {
		if h.IP == spec.HostGateway {
			warn(fileEnv, "extra-hosts[%d].ip %q is left out of the kubernetes Deployment: Kubernetes has no host-gateway, so pods do not get this entry. Give the node's IP instead if pods need it", i, h.IP)
		}
	}
}

// isDNSSubdomain reports whether s is a DNS-1123 subdomain: lowercase
// dot-separated labels of at most 63 characters, 253 in all.
func isDNSSubdomain(s string) bool {
	if len(s) > 253 || !dnsSubdomainRE.MatchString(s) {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if len(label) > 63 {
			return false
		}
	}
	return true
}

// safeLibsURL accepts only http(s) URLs that cannot escape the single-quoted
// wget argument in the generated initContainer command (defense-in-depth, §3).
func safeLibsURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	return safeShellChars(raw)
}

// safeShellChars rejects whitespace, control chars, 0x7f, quotes, backslash,
// backtick, and '$' -- the characters that could break out of the single-quoted
// wget argument safeLibsURL guards. It deliberately does NOT reject other shell
// metacharacters (';', '&', '?', '#', ...): those are harmless inside single
// quotes and legitimately appear in download URLs (query strings, fragments), so
// widening this set would reject valid URLs. Argv tokens use the stricter
// SafeToken, which layers shellMeta on top.
func safeShellChars(s string) bool {
	for _, r := range s {
		if r <= 0x20 || r == 0x7f || r == '\'' || r == '"' || r == '\\' || r == '`' || r == '$' {
			return false
		}
	}
	return true
}

// pathShellMeta is shellMeta minus '~', for host paths only. A Windows 8.3 short
// name is a legitimate path and carries one -- C:\Users\RUNNER~1\..., the form
// %TEMP% takes on a GitHub Windows runner, and PROGRA~1 for Program Files -- so
// rejecting the tilde rejects real directories an operator cannot rename.
//
// It is safe to allow in these sinks specifically: no shell is ever invoked (the
// runner runs an argv slice), systemd does not expand a tilde in a unit
// directive, and inside a compose plain scalar it is an ordinary character. It is
// derived from shellMeta rather than spelled out so the two cannot drift apart if
// shellMeta gains a character.
var pathShellMeta = strings.ReplaceAll(shellMeta, "~", "")

// safeHostPath gates a config-declared host path that a docker/podman renderer
// concatenates unquoted into a mount argument (`Volume=` in a quadlet unit, a
// compose `volumes:` entry). It rejects whitespace, control characters, quotes,
// backtick and '$' plus the shell metacharacters: a newline would open a new unit
// directive or YAML key, and a space would split the mount argument in two.
//
// Unlike safeShellChars it permits '\' and ':' so a Windows-authored path
// (C:\certs\truststore.jks) still validates, and '~' for the short-name reason
// pathShellMeta records -- none of the three can escape either sink. Only the
// value as written in env.yaml is checked, never the absolute path it resolves
// to, which is the developer's own working directory.
func safeHostPath(s string) bool {
	for _, r := range s {
		if r <= 0x20 || r == 0x7f || r == '\'' || r == '"' || r == '`' || r == '$' {
			return false
		}
	}
	return !strings.ContainsAny(s, pathShellMeta)
}

// resolveWorkflows materialises every conn-ref side, as Run does once for the
// cross-workflow checks.
func resolveWorkflows(wfs []spec.Workflow, d *spec.Defaults) []spec.Workflow {
	out := make([]spec.Workflow, len(wfs))
	for i, wf := range wfs {
		out[i] = wf
		out[i].Source = d.Resolve(wf.Source)
		out[i].Target = d.Resolve(wf.Target)
	}
	return out
}

// selectedStoreNames lists, without repeats and in order of first use, the
// tls.stores entries anything consolidate renders selects: a TLS side (tcps://
// Solace, tls: true MQ) of a resolved workflow, or the rendered
// leader-election session, naming a truststore or keystore. These are exactly
// the stores every platform delivers (consolidate.Model.Stores); a store only
// an unreferenced connection or a plaintext side names is not among them.
func selectedStoreNames(resolved []spec.Workflow, d *spec.Defaults) []string {
	var out []string
	seen := map[string]bool{}
	take := func(s spec.Side) {
		tls := (s.System == spec.SystemSolace && strings.HasPrefix(s.Host, "tcps://")) || (s.System == spec.SystemMQ && s.TLS)
		if !tls {
			return
		}
		for _, n := range []string{s.Truststore, s.Keystore} {
			if n != "" && !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	for _, wf := range resolved {
		take(wf.Source)
		take(wf.Target)
	}
	if sess := inlineSession(d); sess != nil {
		take(*sess)
	}
	if name := leaderConnRef(d); name != "" {
		if c, ok := d.Connections[name]; ok {
			take(c)
		}
	}
	return out
}

// checkClusterOnlyStores refuses, for a docker or podman section, a selected
// store kept only in a kubernetes Secret: neither engine can reach it, and the
// store has no file or sources for them to deliver instead.
func checkClusterOnlyStores(add func(string, string, ...any), section string, resolved []spec.Workflow, d *spec.Defaults) {
	for _, name := range selectedStoreNames(resolved, d) {
		st := d.TLS.Store(name)
		if st.SecretRef() == nil || st.Created() || st.Path() != "" {
			continue
		}
		add(fileEnv, "tls.stores.%s is held only in a kubernetes Secret (existing.secret), which the %s section cannot mount: add existing.pkcs12 or create: beside it for %s, or remove the %s section", name, section, section, section)
	}
}

// retiredStoresExisting is the message for the retired
// kubernetes.secrets.stores.existing: NAME, with the replacement for every
// store a connection selects: name NAME on the store itself. A store with
// create: was not built on kubernetes while NAME was set, so its message
// offers both ways on.
func retiredStoresExisting(secret string, resolved []spec.Workflow, d *spec.Defaults, k *spec.Kubernetes) string {
	own, _ := k.StoresSecretName()
	msg := "kubernetes.secrets.stores.existing is no longer read: a Secret you manage is named on each store it holds, with existing: {secret: {name: " + secret + "}} -- the key defaults to the store's name, the key " + secret + " already holds it under."
	for _, name := range selectedStoreNames(resolved, d) {
		st := d.TLS.Store(name)
		switch {
		case st == nil || st.SecretRef() != nil:
			continue
		case st.Created():
			msg += " tls.stores." + name + " has create:, which was not built on kubernetes while existing: " + secret + " was set: add existing: {secret: {name: " + secret + "}} beside it to keep reading " + secret + " on kubernetes while docker and podman build it, or leave it as it is to have kubernetes build it into " + own + "."
		default:
			msg += " tls.stores." + name + ": add secret: {name: " + secret + "} under existing: (keep pkcs12 beside it when a docker: or podman: section reads the file)."
		}
	}
	return msg + " Then remove kubernetes.secrets.stores."
}

// credentialsWired reports whether the kubernetes section actually asks for a
// credentials Secret. An omitted block is legal -- a config with no credentials
// at all needs none -- so this is only half the question; usesCredentials
// answers the other half.
func credentialsWired(k *spec.Kubernetes) bool {
	if k == nil || k.Secrets.Credentials == nil {
		return false
	}
	return k.Secrets.Credentials.Create != nil || k.Secrets.Credentials.Existing != ""
}

// usesCredentials reports whether anything in the config resolves to a mounted
// credential, which is what makes an omitted credentials block a problem rather
// than a choice.
//
// It walks the same positions consolidate collects from -- both sides of every
// workflow, the leader-election session consolidate renders (inline or
// conn-ref), the management accounts, and the passwords of the stores a
// connection selects (an unselected store's never reaches the config) --
// because a name that reaches the config as ${...} has to be readable from the
// mount, wherever in the spec it was written. A session that is not rendered
// (standalone) is not counted: the error must not fire on what never deploys.
func usesCredentials(wfs []spec.Workflow, d *spec.Defaults) bool {
	sides := make([]spec.Side, 0, 2*len(wfs)+1)
	for _, wf := range wfs {
		sides = append(sides, wf.Source, wf.Target)
	}
	if d != nil {
		if sess := inlineSession(d); sess != nil {
			sides = append(sides, *sess)
		}
		if name := leaderConnRef(d); name != "" {
			if c, ok := d.Connections[name]; ok {
				sides = append(sides, c)
			}
		}
	}
	for _, s := range sides {
		if !s.Username().Empty() || !s.Secret().Empty() {
			return true
		}
	}
	if d == nil {
		return false
	}
	for _, u := range d.Security.Users {
		if !u.Secret().Empty() {
			return true
		}
	}
	for _, name := range selectedStoreNames(wfs, d) {
		if !d.TLS.Store(name).Secret().Empty() {
			return true
		}
	}
	return false
}

func isDNS1123(s string) bool { return len(s) <= 63 && dns1123RE.MatchString(s) }

// labelNameRE is a Kubernetes label name -- a key's part after any prefix, and
// a non-empty value -- whose 63-character limit is checked beside it;
// dnsSubdomainRE is the DNS-1123 subdomain a key's prefix must be.
var (
	labelNameRE    = regexp.MustCompile(`^[A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?$`)
	dnsSubdomainRE = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
)

// checkNodeSelector holds kubernetes.deployment.node-selector to the label
// syntax the API server enforces, so a bad key or value is reported here
// rather than by kubectl apply partway through a deploy.
func checkNodeSelector(add func(string, string, ...any), sel map[string]string) {
	keys := make([]string, 0, len(sel))
	for k := range sel {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !isLabelKey(k) {
			add(fileEnv, "kubernetes.deployment.node-selector: %q is not a Kubernetes label key: a name of at most 63 letters, digits, '-', '_' or '.', beginning and ending with a letter or digit, optionally after a DNS subdomain prefix and '/' (as in kubernetes.io/os)", k)
		}
		if v := sel[k]; v != "" && (len(v) > 63 || !labelNameRE.MatchString(v)) {
			add(fileEnv, "kubernetes.deployment.node-selector.%s: %q is not a Kubernetes label value: at most 63 letters, digits, '-', '_' or '.', beginning and ending with a letter or digit", k, v)
		}
	}
}

// checkTolerations holds each toleration to the rules the API server applies,
// so a bad one is reported here rather than by kubectl apply.
func checkTolerations(add func(string, string, ...any), tols []spec.Toleration) {
	for i, t := range tols {
		at := fmt.Sprintf("kubernetes.deployment.tolerations[%d]", i)
		switch t.Operator {
		case "", "Equal":
			if t.Key == "" {
				add(fileEnv, "%s: a toleration without a key matches every taint, which only operator: Exists can express; add the key, or set operator: Exists", at)
			}
			if t.Value != "" && (len(t.Value) > 63 || !labelNameRE.MatchString(t.Value)) {
				add(fileEnv, "%s.value: %q is not a Kubernetes label value: at most 63 letters, digits, '-', '_' or '.', beginning and ending with a letter or digit", at, t.Value)
			}
		case "Exists":
			if t.Value != "" {
				add(fileEnv, "%s: operator: Exists matches the key alone, so it takes no value; remove value: %q, or set operator: Equal", at, t.Value)
			}
		default:
			add(fileEnv, "%s.operator: %q is not one Kubernetes accepts: Equal (the default) or Exists", at, t.Operator)
		}
		if t.Key != "" && !isLabelKey(t.Key) {
			add(fileEnv, "%s.key: %q is not a Kubernetes label key: a name of at most 63 letters, digits, '-', '_' or '.', beginning and ending with a letter or digit, optionally after a DNS subdomain prefix and '/'", at, t.Key)
		}
		switch t.Effect {
		case "", "NoSchedule", "PreferNoSchedule", "NoExecute":
		default:
			add(fileEnv, "%s.effect: %q is not one Kubernetes accepts: NoSchedule, PreferNoSchedule or NoExecute (or none, matching every effect)", at, t.Effect)
		}
		if t.TolerationSeconds != nil && t.Effect != "NoExecute" {
			add(fileEnv, "%s: tolerationSeconds bounds how long the pod stays on a node after a NoExecute taint appears, so it needs effect: NoExecute", at)
		}
	}
}

// affinityKeys are the blocks a pod's affinity holds.
var affinityKeys = []string{"nodeAffinity", "podAffinity", "podAntiAffinity"}

// affinityKeyRE is a key the affinity block may carry anywhere inside it: a
// Kubernetes field name or a label key. Each is written into the Deployment as
// it stands, so one that YAML could read as anything else is refused.
var affinityKeyRE = regexp.MustCompile(`^[A-Za-z0-9]([-A-Za-z0-9_./]*[A-Za-z0-9])?$`)

// checkSpreadAndAffinity checks spread: and the outline of the verbatim
// affinity: block -- a mapping of the three affinity kinds, plain keys, no
// anchors -- and that the two do not both set podAntiAffinity. What a term
// says is the API server's to check.
func checkSpreadAndAffinity(add func(string, string, ...any), spread string, aff *yaml.Node) {
	switch spread {
	case "", spec.SpreadNone, spec.SpreadPreferred, spec.SpreadRequired:
	default:
		add(fileEnv, "kubernetes.deployment.spread: %q is not one of none, preferred or required", spread)
	}
	// Unset, or written with no value (affinity: alone): nothing to check.
	if aff == nil || aff.Kind == 0 || (aff.Kind == yaml.ScalarNode && aff.ShortTag() == "!!null") {
		return
	}
	if aff.Kind != yaml.MappingNode {
		add(fileEnv, "kubernetes.deployment.affinity must be a mapping of nodeAffinity, podAffinity and podAntiAffinity, as in a pod spec")
		return
	}
	for i := 0; i+1 < len(aff.Content); i += 2 {
		k := aff.Content[i].Value
		if !slices.Contains(affinityKeys, k) {
			add(fileEnv, "kubernetes.deployment.affinity.%s is not an affinity kind: the block holds nodeAffinity, podAffinity and podAntiAffinity", k)
			continue
		}
		if k == "podAntiAffinity" && spread != "" && spread != spec.SpreadNone {
			add(fileEnv, "kubernetes.deployment.affinity.podAntiAffinity and spread: %s both write the pod's anti-affinity; keep one -- set spread: none, or move the spread into your own podAntiAffinity", spread)
		}
	}
	if bad := badAffinityNode(aff); bad != "" {
		add(fileEnv, "kubernetes.deployment.affinity %s", bad)
	}
}

// badAffinityNode walks the affinity block for what cannot be written back as
// it stands: an anchor or alias, a key that is not a plain scalar, or a key
// outside affinityKeyRE. It returns the first one found, phrased for a
// message, or "".
func badAffinityNode(n *yaml.Node) string {
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return "uses a YAML anchor or alias; write the block out in full"
	}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode || !affinityKeyRE.MatchString(k.Value) {
				return fmt.Sprintf("has the key %q, which is not a Kubernetes field name or label key", k.Value)
			}
		}
	}
	for _, c := range n.Content {
		if bad := badAffinityNode(c); bad != "" {
			return bad
		}
	}
	return ""
}

// isLabelKey reports whether k is a Kubernetes label key: a name, optionally
// after a DNS subdomain prefix of at most 253 characters and a '/'.
func isLabelKey(k string) bool {
	name := k
	if prefix, rest, found := strings.Cut(k, "/"); found {
		if len(prefix) > 253 || !dnsSubdomainRE.MatchString(prefix) {
			return false
		}
		name = rest
	}
	return len(name) <= 63 && labelNameRE.MatchString(name)
}

// checkSecretName gates a Secret name that is emitted verbatim into the manifest
// (metadata.name, secretRef.name, volumes[].secret.secretName). An empty name is
// its own message: a create block without one renders a nameless object.
// checkJavaOptions gates the top-level java-options: block. It cannot take
// SafeToken like the other shared values: each variable is several options by
// design, so spaces separate them, and shell metacharacters such as the '*' in
// -Xlog:gc* or the ',' in -agentlib:jdwp=... are ordinary JVM syntax -- none of
// these values is ever handed to a shell. What it rejects is what the three
// renderers cannot all carry with one meaning (see javaOptionsProblem).
//
// The check runs on the normalized value, the one the renderers emit, so the
// newlines a literal block keeps are not mistaken for control characters.
func checkJavaOptions(add func(string, string, ...any), ctx Context) {
	if !ctx.CheckKubernetes && !ctx.CheckDocker && !ctx.CheckPodman {
		return
	}
	j := ctx.JavaOptions
	if j == nil {
		return
	}
	for _, o := range []struct{ key, envVar, value string }{
		{"java-options.tool", "JAVA_TOOL_OPTIONS", j.Tool},
		{"java-options.jdk", "JDK_JAVA_OPTIONS", j.JDK},
	} {
		if p := javaOptionsProblem(spec.NormalizeJavaOptions(o.value)); p != "" {
			add(fileEnv, "%s (%s) %s", o.key, o.envVar, p)
		}
	}
}

// javaOptionsProblem returns why s cannot be set as a JVM options variable on
// every platform, or "" when it can. The value lands double-quoted in a compose
// file and a kubernetes manifest and in a systemd Environment= line, and each
// of those has its own escape and quoting rules, so any character whose meaning
// differs between them is refused rather than escaped three ways: an option
// that means one thing under docker and another under podman is worse than an
// error. '%' is not among them -- it is common in JVM options (the %p in
// -XX:ErrorFile=hs_err_%p.log) and the podman renderer doubles it for systemd.
func javaOptionsProblem(s string) string {
	// A trailing comment on a line inside a >- or | block is not a comment:
	// YAML keeps it as part of the value, and the JVM would refuse "#" as an
	// unrecognized option. A plain scalar cannot carry " #" at all, so this is
	// only ever that mistake -- while a '#' inside one option (-Dx=a#b) is left
	// alone.
	if strings.HasPrefix(s, "#") || strings.Contains(s, " #") {
		return "contains ' #', which reads as a comment but is not one: inside a >- or | block a '#' is part of the value. " +
			"Move the comment above the java-options: key"
	}
	for _, r := range s {
		switch {
		case r == '$':
			return "contains '$': docker compose and kubernetes would each read it as a variable reference of their own. " +
				"A ${VAR} or ${VAR:default} reference is expanded by solmq-conn-util before this check, so a '$' still here means " +
				"an unset variable with no default -- set it, give it a :default, or remove the '$'"
		case r == '"' || r == '\\' || r == '\'' || r == '`':
			return fmt.Sprintf("contains %q: quoting and escaping mean different things in a compose file, a kubernetes manifest and a systemd unit. "+
				"Remove it -- options are split on spaces, so no quoting is needed, and an option value cannot contain a space", r)
		case r < 0x20 || r == 0x7f:
			return fmt.Sprintf("contains the control character %q; remove it", r)
		}
	}
	return ""
}

// checkImage validates the top-level image: block -- the one declaration every
// platform deploys from. It runs only when a platform is in play: `generate
// config` renders application.yml alone and never needs an image.
func checkImage(add, warn func(string, string, ...any), ctx Context) {
	if !ctx.CheckKubernetes && !ctx.CheckDocker && !ctx.CheckPodman {
		return
	}
	// The timezone rides along here: it is the other value every platform now
	// shares, it lands in a manifest, a compose file and a podman argv exactly as
	// the image fields do, and it is optional -- so only the charset is checked.
	if ctx.Timezone != "" && !SafeToken(ctx.Timezone) {
		add(fileEnv, "timezone %q contains an unsafe character (%s)", ctx.Timezone, UnsafeTokenReason)
	}
	i := ctx.Image
	if i == nil {
		add(fileEnv, "image: is required: set image.name and image.tag, plus image.repo for a registry other than Docker Hub")
		return
	}
	if i.Name == "" {
		add(fileEnv, "image.name is required")
	}
	// An untagged reference resolves to :latest, which pins nothing -- the same
	// reason every other dependency here carries an explicit version.
	if i.Tag == "" {
		add(fileEnv, "image.tag is required: an untagged image resolves to :latest, which pins nothing. Use a version tag, or a sha256: digest to pin exactly")
	}
	// Every field lands in a manifest, a compose file or a podman argv, so all of
	// them are held to the safe charset rather than only the ones that reach a
	// command line.
	for _, f := range []struct{ key, val string }{
		{"repo", i.Repo},
		{"name", i.Name},
		{"tag", i.Tag},
	} {
		if f.val != "" && !SafeToken(f.val) {
			add(fileEnv, "image.%s %q contains an unsafe character (%s)", f.key, f.val, UnsafeTokenReason)
		}
	}
	// The registry account is a credential pair like every other one, so it gets
	// the shared check: literal xor -env, a valid variable name, and a warning
	// when the variable is not exported.
	checkCred(add, warn, ctx.Env, fileEnv, "image.user", i.UserCred())
	checkCred(add, warn, ctx.Env, fileEnv, "image.pass", i.PassCred())
}

// checkImagePull validates kubernetes.secrets.image-pull. The name alone
// references a Secret the operator manages; create additionally builds one from
// the registry account in the image: block, which is the only case that needs
// those credentials -- so they are required there and optional everywhere else.
func checkImagePull(add, warn func(string, string, ...any), ctx Context) {
	ip := ctx.Kube.Secrets.ImagePull
	if ip == nil {
		return
	}
	if !ip.Create {
		checkSecretName(add, "kubernetes.secrets.image-pull.name", ip.Name)
		return
	}
	if ctx.Image.UserCred().Empty() || ctx.Image.PassCred().Empty() {
		add(fileEnv, "kubernetes.secrets.image-pull.create requires image.user and image.pass (or their -env forms): the Secret is built from them. Omit create to reference a Secret you manage yourself instead")
	}
}

// checkRetiredCreateNames reports the name keys an env.yaml written before the
// tool derived its object names may still carry. Only validate runs it:
// generate and deploy ignore these keys quietly and use the derived name, so an
// old file keeps deploying while the lint asks for it to be cleaned up. The
// message names the object the key no longer controls, because a redeploy of an
// existing instance creates that one and leaves the old object behind.
func checkRetiredCreateNames(add func(string, string, ...any), k *spec.Kubernetes) {
	why := "the tool names it %q after kubernetes.deployment.name, so two instances in one namespace can never share it -- " +
		"and tear it down under each other. generate and deploy ignore %q"
	if c := k.Secrets.Credentials; c != nil && c.Create != nil && c.Create.Name != "" {
		n, _ := k.CredentialsSecretName()
		add(fileEnv, "kubernetes.secrets.credentials.create.name is no longer accepted: "+why+". Replace the create: block with create: true", n, c.Create.Name)
	}
	if s := k.Secrets.Stores; s != nil && s.Existing == "" {
		// The gentle tier of the retired stores block: create: (any spelling,
		// its retired name: included), create: false and an empty block all
		// mean what the tool now does unasked, so generate and deploy ignore
		// them and only validate asks for the block to go. existing: NAME is
		// the hard tier, in checkKube.
		n, _ := k.StoresSecretName()
		add(fileEnv, "kubernetes.secrets.stores is no longer read: %s is rendered whenever a connection selects a store the tool holds (existing.pkcs12 or create:), as docker and podman already deliver every selected store without a switch, and a store kept in a Secret you manage names it on the store (existing.secret). Remove the block; nothing else changes", n)
	}
	if ip := k.Secrets.ImagePull; ip != nil && ip.Create && ip.Name != "" {
		n, _ := k.ImagePullSecretName()
		add(fileEnv, "kubernetes.secrets.image-pull.name is no longer accepted with create: true: "+why+". Remove name -- or remove create instead, to reference a Secret you manage", n, ip.Name)
	}
	if lb := k.Libs; lb != nil && lb.PVC != nil && lb.PVC.Create != nil && lb.PVC.Create.Name != "" {
		add(fileEnv, "libs.pvc.create.name is no longer accepted: "+why+". Remove the name key", k.LibsPVCName(), lb.PVC.Create.Name)
	}
}

func checkSecretName(add func(string, string, ...any), field, name string) {
	if name == "" {
		add(fileEnv, "%s is required", field)
		return
	}
	if !isDNS1123(name) {
		add(fileEnv, "%s %q is not a valid DNS-1123 label", field, name)
	}
}

// checkPortRange flags a spec.Port whose host or container side falls outside
// the valid 1-65535 range (the "host:container" shape itself is enforced at
// parse in spec.Port). label is the field path prefixed onto "host port"/
// "container port" in the message, e.g. "docker.ports" or
// "kubernetes.service.port".
func checkPortRange(add func(string, string, ...any), label string, p spec.Port) {
	if p.Host < 1 || p.Host > 65535 {
		add(fileEnv, "%s host port %d must be 1-65535", label, p.Host)
	}
	if p.Container < 1 || p.Container > 65535 {
		add(fileEnv, "%s container port %d must be 1-65535", label, p.Container)
	}
}

// checkPorts runs checkPortRange over a docker/podman ports list.
func checkPorts(add func(string, string, ...any), section string, ports []spec.Port) {
	for _, p := range ports {
		checkPortRange(add, section+".ports", p)
	}
}

// CheckDeployCommand is the single shared gate for a deploy/remove `command:`
// field, used by both the validator (nil extraAllowed) and the runner (the
// operator's --allow-command values). It layers three checks on top of
// Tokenize's charset gate, in order, and returns nil or one error naming the
// first offending token:
//
//  1. Empty command -> "must not be empty".
//  2. argv[0] (a ".exe"/".EXE" suffix is stripped before comparing, so a
//     Windows-authored config stays portable): a path separator is rejected
//     outright (a bare PATH-resolved name only); otherwise the token must be
//     in AllowedCommands[platform] or extraAllowed.
//  3. Every later token must be flag-shaped: it starts with "-"; or it is
//     itself allowlisted/extraAllowed after the same .exe-strip (this is what
//     lets a chained binary like `sudo podman` validate once "sudo" is
//     extraAllowed); or the previous token starts with "-" and contains no
//     "=" (so this token is that flag's value). A literal "--" is rejected
//     outright: as an end-of-flags marker it would let a positional argument
//     smuggle past this rule right after it.
//
// Honest limitation: a flag's value is not further inspectable (arity is
// unknowable from the token stream alone), so the hard guarantee here covers
// argv[0] and every bare token -- not what a flag's value itself contains.
func CheckDeployCommand(platform, cmd string, extraAllowed []string) error {
	tokens, bad := Tokenize(cmd)
	if bad != nil {
		if len(bad) == 0 {
			return fmt.Errorf("must not be empty")
		}
		return fmt.Errorf("token %q contains an unsafe character (%s)", bad[0], UnsafeTokenReason)
	}

	stripExe := func(tok string) string {
		if s, ok := strings.CutSuffix(tok, ".exe"); ok {
			return s
		}
		if s, ok := strings.CutSuffix(tok, ".EXE"); ok {
			return s
		}
		return tok
	}
	allowed := AllowedCommands[platform]
	isAllowed := func(name string) bool {
		for _, a := range allowed {
			if a == name {
				return true
			}
		}
		for _, a := range extraAllowed {
			if a == name {
				return true
			}
		}
		return false
	}

	bin := tokens[0]
	if binName := stripExe(bin); strings.Contains(binName, "/") {
		return fmt.Errorf("%q: a path is not accepted here; use a bare binary name, resolved from PATH", bin)
	} else if !isAllowed(binName) {
		return fmt.Errorf("%q: binary must be one of %s; deploy/remove can approve another with --allow-command <name>", bin, strings.Join(allowed, ", "))
	}

	for i := 1; i < len(tokens); i++ {
		tok := tokens[i]
		switch {
		case tok == "--":
			return fmt.Errorf(`token "--": end-of-flags marker is not accepted`)
		case strings.HasPrefix(tok, "-"):
		case isAllowed(stripExe(tok)):
		case strings.HasPrefix(tokens[i-1], "-") && !strings.Contains(tokens[i-1], "="):
			// This token is the previous flag's value.
		default:
			return fmt.Errorf("token %q: arguments must be flag-shaped (-x, --flag, --flag=value, or a flag's value); solmq-conn-util appends its own subcommand", tok)
		}
	}
	return nil
}

// UnsafeTokenReason describes the safe-token charset, shared so the validator and
// the runner reject a token with the same words.
const UnsafeTokenReason = "no spaces, quotes, backslash, control chars, or shell metacharacters"

// Tokenize splits a command string into argv on whitespace and reports which
// tokens fail the safe charset. It is the single definition of "how a command:
// becomes argv", used by the validator (which reports every bad token) and by
// the runner (which refuses to start a process on the first one) -- so what
// validation accepts and what actually executes can never drift apart.
//
// bad is nil when every token is safe; a non-nil, empty bad means the command
// was empty.
func Tokenize(cmd string) (tokens, bad []string) {
	tokens = strings.Fields(cmd)
	if len(tokens) == 0 {
		return nil, []string{}
	}
	for _, t := range tokens {
		if !SafeToken(t) {
			bad = append(bad, t)
		}
	}
	return tokens, bad
}

// containerTarget is one docker/podman section flattened to the fields the shared
// checks need. Grouping them keeps checkContainerTarget's call sites named rather
// than positional, so a new shared attribute is one struct field instead of a
// wider signature at three places.
type containerTarget struct {
	Section  string
	Platform string
	Name     string
	Command  string
	Image    string
	Restart  string
	Timezone string
	Ports    []spec.Port
	Secrets  *spec.Secrets     // removed from the schema; non-nil is rejected
	Stores   *spec.StoresMount // removed from the schema; non-nil is rejected
	Libs     *spec.LibsMount
	// Resources is the section's cpu, cpuset and memory limits.
	Resources spec.Resources
}

// secretsMountPath is where credentials are mounted on every platform, named
// here for error messages; spec.SecretsMountPath is the definition.
const secretsMountPath = spec.SecretsMountPath

// composeRestartRE is a compose restart policy; systemdRestart lists the words
// systemd's Restart= takes, which is where podman's restart lands.
var (
	composeRestartRE = regexp.MustCompile(`^(no|always|unless-stopped|on-failure(:[1-9][0-9]*)?)$`)
	systemdRestart   = []string{"no", "always", "on-success", "on-failure", "on-abnormal", "on-abort", "on-watchdog"}
)

// checkRestart holds a section's restart to its engine's own words. Each is
// written unquoted -- a compose YAML line, a quadlet directive -- and neither
// engine shares the other's vocabulary: compose fails at up on a word it does
// not know, and systemd ignores the line, leaving a connector it never restarts.
func checkRestart(add func(string, string, ...any), section, platform, v string) {
	if v == "" {
		return
	}
	if platform != PlatformPodman {
		if !composeRestartRE.MatchString(v) {
			add(fileEnv, "%s.restart %q is not a compose restart policy: use no, always, on-failure, on-failure:<retries> or unless-stopped", section, v)
		}
		return
	}
	if slices.Contains(systemdRestart, v) {
		return
	}
	switch {
	case v == "unless-stopped":
		add(fileEnv, "%s.restart %q is docker's word, which systemd does not know: it ignores the line and never restarts the connector. Write always -- systemd never restarts a unit you stopped, so always is what unless-stopped means here", section, v)
	case composeRestartRE.MatchString(v):
		add(fileEnv, "%s.restart %q is docker's spelling: systemd's Restart= takes no retry count. Write on-failure", section, v)
	default:
		add(fileEnv, "%s.restart %q is not a systemd restart policy: use %s", section, v, strings.Join(systemdRestart, ", "))
	}
}

// checkContainerTarget runs the checks common to the docker and podman sections:
// a DNS-1123 name (it flows into filesystem paths and a systemctl unit token), a
// deploy command gated by CheckDeployCommand (bare, allowlisted binary plus
// flag-shaped arguments), a required image, valid ports, credentials wiring, and
// host-provided stores/libs paths.
//
// image/restart/timezone and the host paths are gated here because both renderers
// concatenate them unquoted into artifacts that are later executed or parsed --
// a quadlet directive, a compose YAML line -- so an embedded newline or
// metacharacter would add content the spec never declared.
func checkContainerTarget(add func(string, string, ...any), ctx Context, t containerTarget) {
	section := t.Section
	// The section is gone: credentials are derived from the config's own
	// credential fields and delivered as platform secrets. yaml ignores unknown
	// keys, so without this an old env.yaml would parse and silently drop them.
	if t.Secrets != nil {
		add(fileEnv, "%s.secrets is no longer configured: credentials come from the connection fields themselves (client-password / client-password-env, password / password-env, ...) and are mounted at %s. Remove the %s.secrets section", section, secretsMountPath, section)
	}
	// Gone for the same reason: its one field could only ever hold the fixed
	// in-container path, and the host side always came from the store files, so
	// the block decided nothing. The mount is now derived from those files: a bind
	// mount on docker, a secret-store mount on podman.
	if t.Stores != nil {
		how := "bind-mounted"
		if t.Platform == PlatformPodman {
			how = "loaded into podman's secret store and mounted"
		}
		add(fileEnv, "%s.stores is no longer configured: the files of the tls.stores a connection selects are %s under %s. Remove the %s.stores section", section, how, spec.DefaultStoresMountPath, section)
	}
	if !isDNS1123(t.Name) {
		add(fileEnv, "%s.name %q is not a valid DNS-1123 label", section, t.Name)
	}
	if err := CheckDeployCommand(t.Platform, t.Command, ctx.AllowCommands); err != nil {
		add(fileEnv, "%s.command %s", section, err)
	}
	if t.Image != "" {
		add(fileEnv, "%s.image is no longer configured here: the image moved to the top-level image: block (repo/name/tag) so one declaration serves every platform. Remove %s.image", section, section)
	}
	checkRestart(add, section, t.Platform, t.Restart)
	if t.Timezone != "" {
		add(fileEnv, "%s.timezone is no longer configured here: the container timezone moved to the top-level timezone: key so one declaration serves every platform. Remove %s.timezone", section, section)
	}
	checkPorts(add, section, t.Ports)
	checkContainerResources(add, section, t.Resources)
	checkContainerStores(add, section, t.Platform, ctx.Defaults.TLS)
	if t.Libs != nil {
		// dir is the only key libs takes. The container side is fixed at
		// DefaultLibsMountPath by the image, which launches with that directory
		// literally on its classpath, so a custom mount-path put the jars where the
		// JVM never looks -- and nothing caught it, unlike stores.mount-path, which
		// at least failed loud.
		if t.Libs.MountPath != "" {
			add(fileEnv, "%s.libs.mount-path is no longer configured: the in-container libs path is fixed at %s, which is on the connector image's classpath. Remove %s.libs.mount-path", section, spec.DefaultLibsMountPath, section)
		}
		if t.Libs.Dir == "" {
			add(fileEnv, "%s.libs.dir is required when libs is set", section)
		} else if !safeHostPath(t.Libs.Dir) {
			add(fileEnv, "%s.libs.dir %q contains an unsafe character (no whitespace, quotes, control chars, or shell metacharacters)", section, t.Libs.Dir)
		}
	}
}

// checkContainerStores gates the PKCS12 paths docker bind-mounts: the path
// itself lands on a compose YAML line, so an unsafe character would add content
// the spec never declared. Podman never names the path -- deploy reads the file
// into podman's secret store -- and every platform mounts a store under its
// tls.stores name (tls.MountPath), so on podman neither the path nor the file
// name reaches the unit, and two stores may share a file name or be one file.
// A created store has no path to mount. Kubernetes does not reach
// checkContainerTarget: the stores travel in a Secret keyed by store name.
func checkContainerStores(add func(string, string, ...any), section, platform string, stores spec.TLSConfig) {
	if platform == PlatformPodman {
		return
	}
	for _, name := range stores.StoreNames() {
		path := stores.Stores[name].Path()
		if path == "" {
			continue
		}
		if !safeHostPath(path) {
			add(fileEnv, "%s bind-mounts tls.stores.%s.existing.pkcs12 %q, which contains an unsafe character (no whitespace, quotes, control chars, or shell metacharacters)", section, name, path)
		}
	}
}

// checkDocker validates the docker (compose) section, including the compose
// project name.
//
// project-name is checked here rather than in checkContainerTarget because
// containerTarget is shared with podman, which has no project concept to hold
// one -- the mirror of how checkPodman keeps mode/scope out of the shared
// struct. It is held to the same DNS-1123 rule as name: docker compose's own
// grammar additionally allows an underscore and a trailing hyphen, so this is
// stricter than compose requires but can never accept a project name compose
// would then reject (an explicit one it dislikes is a hard error, not a
// sanitised value). Checked unconditionally, as name is: ParseEnv always
// defaults it, so an empty value means the section was built without defaults.
func checkDocker(add func(string, string, ...any), ctx Context) {
	d := ctx.Docker
	checkContainerTarget(add, ctx, containerTarget{
		Section:   "docker",
		Platform:  PlatformDocker,
		Name:      d.Name,
		Command:   d.Command,
		Image:     d.Image,
		Restart:   d.Restart,
		Timezone:  d.Timezone,
		Ports:     d.Ports,
		Secrets:   d.Secrets,
		Stores:    d.Stores,
		Libs:      d.Libs,
		Resources: d.Resources,
	})
	if !isDNS1123(d.ProjectName) {
		add(fileEnv, "docker.project-name %q is not a valid DNS-1123 label", d.ProjectName)
	}
}

// checkPodman validates the podman section, including the quadlet scope.
func checkPodman(add, warn func(string, string, ...any), ctx Context) {
	p := ctx.Podman
	checkContainerTarget(add, ctx, containerTarget{
		Section:   "podman",
		Platform:  PlatformPodman,
		Name:      p.Name,
		Command:   p.Command,
		Image:     p.Image,
		Restart:   p.Restart,
		Timezone:  p.Timezone,
		Ports:     p.Ports,
		Secrets:   p.Secrets,
		Stores:    p.Stores,
		Libs:      p.Libs,
		Resources: p.Resources,
	})
	// The mode used to choose between a `podman run` script and a quadlet unit,
	// but only for generate -- deploy and remove always installed the unit. The
	// script was an artifact the tool could emit and then never manage, so it is
	// gone and the unit is the only output. Rejected rather than ignored: a
	// section asking for a script should be told it will get a unit.
	if p.Mode != "" {
		add(fileEnv, "podman.mode is no longer configured: generate emits the .container quadlet unit that deploy and remove install. Remove podman.mode")
	}
	// base-dir held the documents deploy wrote to the host; they now go into
	// podman's secret store, so the key decides nothing. Ignored rather than
	// rejected -- an older env.yaml keeps working -- and noted only by validate,
	// which names what earlier deploys left there: one of those files holds the
	// status account's password in clear.
	if ctx.Lint && p.BaseDir != "" {
		warn(fileEnv, "podman.base-dir %q is no longer used: deploy loads application.yml, the status script, the logback config and the tls stores into podman's secret store and writes nothing there. Remove podman.base-dir and delete what earlier deploys left in it: %s, %s and %s (the first holds the %s password)",
			p.BaseDir, p.Name+"-application.yml", p.Name+"-status", p.Name+"-"+logback.FileName, spec.StatusUserName)
	}
	// The whole block is gone, both keys. scope followed the invoking uid in every
	// case that actually worked, and dir could only move the unit somewhere
	// systemd does not scan -- each was a way to ask for a directory the operator
	// could not write or systemd would not read. Rejected rather than ignored: an
	// operator who wrote either was relying on something that only worked when it
	// happened to agree with their uid.
	if p.Quadlet != nil {
		add(fileEnv, "podman.quadlet is no longer configured: the unit directory follows the user running solmq-conn-util -- root deploys system-wide to /etc/containers/systemd, anyone else to their own ~/.config/containers/systemd, which are the only directories systemd loads units from. Remove the podman.quadlet section")
	}
}

// shellMeta lists the shell metacharacters SafeToken rejects on top of the
// safeShellChars set (which already covers spaces, quotes, backslash, backtick,
// and '$'). No shell is ever invoked -- the runner runs an argv slice via os/exec,
// never sh -c -- so this is defense-in-depth against a token being reinterpreted by
// a shell downstream. Legitimate CLI tokens (paths, flags, contexts) use only
// letters, digits, and - . / : _ = @ , +, none of which appear here.
const shellMeta = ";|&<>()*?[]{}~#!"

// SafeToken reports whether s is safe to pass as a single argv token: on top of
// safeShellChars (spaces, quotes, backslash, backtick, '$', control chars) it also
// rejects the shell metacharacters in shellMeta. The runner reuses this gate before
// executing any config-derived command token.
func SafeToken(s string) bool {
	return safeShellChars(s) && !strings.ContainsAny(s, shellMeta)
}

// SafeActuatorUser reports whether s is safe to use as the management account
// name the generated status script authenticates as. On top of SafeToken's
// argv rules the charset is an allowlist of letters, digits, '.', '-' and '_',
// because the name is also spliced into a sed address inside the script: '/'
// would end the address early and leave the script silently unauthenticated,
// and a regex metacharacter could match an unintended account. The script
// escapes the name as well (statusscript.breEscape) -- this is the boundary
// half of that pair.
func SafeActuatorUser(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '-' || r == '_':
		default:
			return false
		}
	}
	return true
}

// SafeActuatorUserReason explains the SafeActuatorUser charset in errors.
const SafeActuatorUserReason = "only letters, digits, '.', '-' and '_' are allowed"

// safeStatusPassword gates a status-account password override
// (spec.StatusUserPasswordEnvVar): the value is rendered as a literal into
// application.yml and later parsed back out of that file by the generated
// status script's sed invocation, so it must be non-empty and consist only
// of printable ASCII, excluding whitespace, single/double quotes, backslash,
// and the '$', '{', '}' characters that make up a ${...} placeholder -- any
// of those would corrupt the YAML literal or break the sed match. Unlike
// SafeToken this value is never passed to a shell as a token, so the shell
// metacharacters SafeToken also rejects (!, #, ;, ...) are fine here.
func safeStatusPassword(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < 0x21 || r > 0x7e || r == '\'' || r == '"' || r == '\\' || r == '$' || r == '{' || r == '}' {
			return false
		}
	}
	return true
}
