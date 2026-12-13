// Package validate runs every schema and semantic check shared by all commands.
// It only collects problems; the caller decides reporting (validate prints all;
// the other commands print every problem of the module's check, marked Shared,
// and otherwise stop at the first). Errors are fatal; warnings are advisory.
package validate

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/hafio/go-deploy-utility/envref"
	"github.com/hafio/go-deploy-utility/execguard"
	"github.com/hafio/go-deploy-utility/kube"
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

// AllowedCommands is the argv[0] allowlist for each deploy platform's command
// line (the section's CommandLine: the cli key, or podman), the source of
// CommandRules' Allowed. The module's check holds docker.cli and kubernetes.cli
// to the same words first, so an env.yaml cannot name another binary. The
// shared guard also honors the operator's --allow-command approvals
// (execguard.Approvals), which is how an operator approves a chained binary
// (e.g. `lima podman`) in a --command override. A privilege-escalation wrapper such as sudo is never approvable: run
// `sudo solmq-conn-util` instead.
var AllowedCommands = map[string][]string{
	PlatformKubernetes: {"kubectl", "oc"},
	PlatformDocker:     {"docker"},
	PlatformPodman:     {"podman"},
}

// CommandRules builds the shared guard's rules for one platform's command line,
// named after its cli key: the validator, runner.ParseCommand and the --command
// override all check against this one value (GuardCommand). There is no Subword,
// because the runner appends `compose` itself. An unknown platform has no
// allowlist, which the guard reports as a wiring error rather than accepting
// anything.
func CommandRules(platform string) execguard.Rules {
	return execguard.Rules{
		Field:   platform + ".cli",
		Scope:   platform,
		Allowed: slices.Clone(AllowedCommands[platform]),
	}
}

// GuardCommand holds a command line to the shared guard, with the platform's
// rules and the operator's --allow-command approvals. A refusal names the key
// the refused entry was written in (spec.Command.Keys: docker.context,
// kubernetes.contextFile, --command, ...) where the guard names an argv index of
// the rules' field, so the operator is pointed at what they wrote. An empty line
// that names where it was given (a blank --command) is refused under that name,
// not the platform's cli key, which podman does not have.
func GuardCommand(platform string, c spec.Command, approvals execguard.Approvals) error {
	r := CommandRules(platform)
	if len(c.Argv) == 0 && len(c.Keys) > 0 {
		r.Field = c.Keys[0]
	}
	err := execguard.Check(r, c.Argv, approvals)
	if err == nil {
		return nil
	}
	return keyedGuardError(r.Field, c.Keys, err)
}

// keyedGuardError rewrites the guard's leading "<field>[i]" into the key entry i
// came from. A message with no index (an empty command, a wiring error), or an
// index no key covers, is returned as the guard wrote it.
func keyedGuardError(field string, keys []string, err error) error {
	msg := err.Error()
	m := regexp.MustCompile(`^` + regexp.QuoteMeta(field) + `\[(\d+)\]`).FindStringSubmatch(msg)
	if m == nil {
		return err
	}
	if i, _ := strconv.Atoi(m[1]); i < len(keys) {
		return errors.New(keys[i] + msg[len(m[0]):])
	}
	return err
}

// fileEnv is the single config file label on every issue (everything now lives
// in env.yaml; the message body carries the section path).
const fileEnv = "env.yaml"

// Issue is one validation finding (File "" means a global/cross-file problem).
// Shared marks a problem of the module's check (envblock): a command other
// than validate prints every one of them before it stops, and the tool's own
// findings after them stop it at the first.
type Issue struct {
	File   string
	Msg    string
	Shared bool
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

	// JavaOptions is the top-level javaOptions: block, nil when absent. It is
	// the JVM options every platform sets, so like Image it is checked only
	// when a platform is in play.
	JavaOptions *spec.JavaOptions

	// ExtraHosts is the top-level extraHosts: list, nil when absent. Like
	// JavaOptions it applies on every platform, so it is checked only when one
	// is in play.
	ExtraHosts []spec.ExtraHost

	// Target gates: enable the deploy-grade checks for the selected target
	// (secret/store wiring, image required, command safe). `validate` sets all
	// three so it lints every section present in env.yaml.
	CheckKubernetes bool // kubernetes checks
	CheckDocker     bool // docker checks
	CheckPodman     bool // podman checks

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

	// AllowCommands extends the platform binary allowlist for the shared command
	// guard, threaded from the repeatable --allow-command flag. Plain `validate`
	// leaves this the zero value: an exotic command (a chained binary like `lima
	// nerdctl`) validates clean only at deploy/remove time with the flag, and the
	// error text says so.
	AllowCommands execguard.Approvals
}

var (
	connNameRE = regexp.MustCompile(`^[^()\s,]+\(\d+\)(,[^()\s,]+\(\d+\))*$`)
	hostRE     = regexp.MustCompile(`^[A-Za-z0-9._:-]+$`)
)

// Run executes all checks, returning fatal errors and non-fatal warnings.
func Run(ctx Context) (errs, warns []Issue) {
	add := func(file, format string, a ...any) {
		errs = append(errs, Issue{File: file, Msg: fmt.Sprintf(format, a...)})
	}
	warn := func(file, format string, a ...any) {
		warns = append(warns, Issue{File: file, Msg: fmt.Sprintf(format, a...)})
	}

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

	// The module's check of the shared blocks comes first, every problem of it:
	// the tool's own rules after it skip a key it refused (sharedRefused).
	shared := sharedProblems(ctx)
	for _, p := range shared {
		errs = append(errs, Issue{File: fileEnv, Msg: p.Error(), Shared: true})
	}
	refused := sharedRefused(shared)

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
	checkImageCreds(add, warn, ctx)
	checkJavaOptions(add, ctx)
	// Unconditional: syslog is a top-level key now, so a docker-only run or a
	// bare `generate config` has to validate it too. Under kubernetes only, it
	// would go unchecked everywhere else it now applies.
	checkSyslog(add, warn, d.Syslog)
	checkTargets(add, warn, ctx, resolved, refused)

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
	add(fileEnv, "%d workflows found, but connector %s runs at most %d (workflow ids 0..%d). Split them across separate folders, each with its own env.yaml and its own kubernetes.name/docker.name/podman.name, and deploy each as its own connector",
		n, img.Tag, limit, limit-1)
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

// checkCred validates one credential position through the shared envref rules:
// the literal and `-env` forms are mutually exclusive, an `-env` value must be an
// environment-variable name (not a `${...}` reference or a value, and a name that
// fails is never echoed back), and a `${` in the literal form is almost always
// someone reaching for the `-env` key. The tool's own reserved-prefix rule follows.
//
// env, when non-nil, also confirms the named variable is set and not empty, so a
// missing credential is caught while linting rather than mid-deploy.
func checkCred(add, warn func(string, string, ...any), env func(string) (string, bool), file, label string, c spec.Cred) {
	ref := envref.Ref{Field: label, EnvKey: label + "-env", Literal: c.Literal, Name: c.EnvVar}
	if err := ref.Check(); err != nil {
		add(file, "%s", err)
		return
	}
	if c.EnvVar != "" {
		if strings.HasPrefix(c.EnvVar, spec.GeneratedNamePrefix) {
			// An -env credential is mounted under the variable name it gives, and
			// so shares one namespace with the names the tool derives for literals.
			// Reserving this prefix is what keeps the two apart: without it a
			// variable spelled like a derived name would put two credentials on one
			// mounted file. A leading underscore is a legal identifier, so the
			// shared name rules accept it and it needs its own case.
			add(file, "%s-env %q starts with %s, which is reserved for the mount names this tool derives for itself; rename the variable so it falls outside that prefix", label, c.EnvVar, spec.GeneratedNamePrefix)
			return
		}
		if env != nil {
			// Advisory only. Authoring a spec, generating a config, or linting on
			// a laptop must not require every production credential to be
			// exported; the deploy path resolves values and fails hard there.
			var unset *envref.UnsetError
			if _, err := ref.Resolve(env); errors.As(err, &unset) {
				warn(file, "%s", unset)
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
		checkSideCredentials(add, warn, ctx.Env, fileEnv, "leaderElection session", *s)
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
// of its own or from mqDefaults. IBM's JMS client negotiates TLS only when a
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
		add(fileEnv, "leaderElection.mode %q is invalid (want standalone, active_active, or active_standby)", le.Mode)
		return
	}
	if le.Queue == "" {
		add(fileEnv, "leaderElection.mode %q requires a 'queue'", le.Mode)
	}
	// conn-ref wins in consolidate, so an inline block alongside one is dead
	// config -- and dead config that is still credential-checked, which produces
	// errors about a session nothing renders.
	if le.ConnRef != "" && le.Session != nil {
		add(fileEnv, "leaderElection sets both conn-ref %q and an inline session: block; keep one", le.ConnRef)
	}
	switch {
	case le.ConnRef != "":
		if conn, ok := d.Connections[le.ConnRef]; !ok {
			add(fileEnv, "leaderElection.conn-ref %q is not defined under connections", le.ConnRef)
		} else if conn.System != spec.SystemSolace {
			add(fileEnv, "leaderElection.conn-ref %q must be a solace connection (got %q)", le.ConnRef, conn.System)
		}
	case le.Session != nil:
		if le.Session.System != spec.SystemSolace {
			add(fileEnv, "leaderElection.session must be a solace connection")
		} else {
			checkTuple(add, fileEnv, "leaderElection session", *le.Session, stores)
		}
	default:
		add(fileEnv, "leaderElection.mode %q requires a solace session (conn-ref or inline session:)", le.Mode)
	}
	// A management session coordinates leadership; it has no binding, so a
	// destination or consumer/producer tuning written here renders nothing. The
	// management queue is leaderElection.queue, one level up -- which is the
	// mistake this catches.
	if le.Session != nil {
		if got := le.Session.BindingFields(); len(got) > 0 {
			add(fileEnv, "leaderElection.session may not set queue/topic/consumer/producer: a management session is a connection, not a binding (it sets %s here), and the management queue is leaderElection.queue, one level up", strings.Join(got, ", "))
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
				add(fileEnv, "the leaderElection session uses %s, but %s reaches the same broker tuple with a different password: they collapse onto one binder and one mounted credential, so give them a single password or make the tuples distinct", cred.Describe(), wf.File)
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

// containerMemoryRE is docker's and podman's memory size: a count with a b, k, m
// or g in either case, the grammar the module's check holds the key to (a count
// with no unit is the module's problem). It is read again here for the tool's own
// floor, which stays quiet on anything it does not match.
var containerMemoryRE = regexp.MustCompile(`^([0-9]{1,18})([bkmgBKMG])$`)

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
// SafeToken, which is built from the shared execguard charset.
func safeShellChars(s string) bool {
	for _, r := range s {
		if r <= 0x20 || r == 0x7f || r == '\'' || r == '"' || r == '\\' || r == '`' || r == '$' {
			return false
		}
	}
	return true
}

// unsafeRune reports the runes no token or host path may carry whatever the
// punctuation set: whitespace over the whole Unicode White_Space property,
// control characters (C0, DEL, C1) and invisible format characters. It is the
// rune half of the one charset definition; execguard.UnsafeChars is the other.
func unsafeRune(r rune) bool {
	return unicode.IsSpace(r) || execguard.IsControl(r) || execguard.IsInvisible(r)
}

// pathShellMeta is execguard.UnsafeChars minus '\', for host paths only. A
// Windows-authored path (C:\certs\truststore.jks) is legitimate and carries
// backslashes, so a host path admits them. A tilde was never in UnsafeChars, so a
// Windows 8.3 short name -- C:\Users\RUNNER~1\..., the form %TEMP% takes on a
// GitHub Windows runner, and PROGRA~1 for Program Files -- also passes, and SafeToken
// adds the tilde back for argv tokens.
//
// It is safe to allow both in these sinks specifically: no shell is ever invoked
// (the runner runs an argv slice), systemd does not expand a tilde in a unit
// directive, and inside a compose plain scalar neither is special. It is derived
// from execguard.UnsafeChars rather than spelled out so the two cannot drift apart
// if the shared charset gains a character.
var pathShellMeta = strings.ReplaceAll(execguard.UnsafeChars, "\\", "")

// safeHostPath gates a config-declared host path that a docker/podman renderer
// concatenates unquoted into a mount argument (`Volume=` in a quadlet unit, a
// compose `volumes:` entry). It rejects invalid UTF-8, whitespace, control and
// invisible characters, quotes, backtick and '$' plus the shell metacharacters: a
// newline would open a new unit directive or YAML key, and a space would split the
// mount argument in two.
//
// Unlike SafeToken it permits '\' and ':' so a Windows-authored path
// (C:\certs\truststore.jks) still validates, and '~' for the short-name reason
// pathShellMeta records. Only the value as written in env.yaml is checked, never
// the absolute path it resolves to, which is the developer's own working
// directory.
func safeHostPath(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, unsafeRune) && !strings.ContainsAny(s, pathShellMeta)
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

// labelNameRE is a Kubernetes label name -- a key's part after any prefix, and
// a non-empty value -- whose 63-character limit is checked beside it;
// dnsSubdomainRE is the DNS-1123 subdomain a key's prefix must be.
var (
	labelNameRE    = regexp.MustCompile(`^[A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?$`)
	dnsSubdomainRE = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
)

// checkNodeSelector holds kubernetes.placement.nodeSelector to the label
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
			add(fileEnv, "kubernetes.placement.nodeSelector: %q is not a Kubernetes label key: a name of at most 63 letters, digits, '-', '_' or '.', beginning and ending with a letter or digit, optionally after a DNS subdomain prefix and '/' (as in kubernetes.io/os)", k)
		}
		if v := sel[k]; v != "" && (len(v) > 63 || !labelNameRE.MatchString(v)) {
			add(fileEnv, "kubernetes.placement.nodeSelector.%s: %q is not a Kubernetes label value: at most 63 letters, digits, '-', '_' or '.', beginning and ending with a letter or digit", k, v)
		}
	}
}

// checkTolerations holds each toleration to the rules the API server applies,
// so a bad one is reported here rather than by kubectl apply. An entry that
// states nothing is refused outright: Kubernetes reads it as "tolerate every
// taint", which no one writes by accident on purpose.
func checkTolerations(add func(string, string, ...any), tols []spec.Toleration) {
	for i, t := range tols {
		at := fmt.Sprintf("kubernetes.placement.tolerations[%d]", i)
		if t.Empty() {
			add(fileEnv, "%s is empty: Kubernetes reads a toleration with no fields as one that tolerates every taint. State the key and effect it tolerates, write operator: Exists alone to tolerate every taint on purpose, or remove the entry", at)
			continue
		}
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

// checkSpreadAndAffinity checks the outline of the verbatim affinity: block --
// a mapping of the three affinity kinds, plain keys, no anchors -- and that it
// and spread do not both set podAntiAffinity. The spread word is the module's
// to check; what a term says is the API server's.
func checkSpreadAndAffinity(add func(string, string, ...any), spread string, aff *yaml.Node) {
	// Unset, or written with no value (affinity: alone): nothing to check.
	if aff == nil || aff.Kind == 0 || (aff.Kind == yaml.ScalarNode && aff.ShortTag() == "!!null") {
		return
	}
	if aff.Kind != yaml.MappingNode {
		add(fileEnv, "kubernetes.placement.affinity must be a mapping of nodeAffinity, podAffinity and podAntiAffinity, as in a pod spec")
		return
	}
	for i := 0; i+1 < len(aff.Content); i += 2 {
		k := aff.Content[i].Value
		if !slices.Contains(affinityKeys, k) {
			add(fileEnv, "kubernetes.placement.affinity.%s is not an affinity kind: the block holds nodeAffinity, podAffinity and podAntiAffinity", k)
			continue
		}
		if k == "podAntiAffinity" && spread != "" && spread != spec.SpreadNone {
			add(fileEnv, "kubernetes.placement.affinity.podAntiAffinity and placement.spread: %s both write the pod's anti-affinity; keep one -- set spread: none, or move the spread into your own podAntiAffinity", spread)
		}
	}
	if bad := badAffinityNode(aff); bad != "" {
		add(fileEnv, "kubernetes.placement.affinity %s", bad)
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

// checkJavaOptions gates the top-level javaOptions: block. It cannot take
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
		{"javaOptions.tool", "JAVA_TOOL_OPTIONS", j.Tool},
		{"javaOptions.jdk", "JDK_JAVA_OPTIONS", j.JDK},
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
			"Move the comment above the javaOptions: key"
	}
	if !utf8.ValidString(s) {
		return fmt.Sprintf("is not valid UTF-8 (%q): the value would reach the compose file and the unit as different characters. "+
			"Re-save the env file as UTF-8 and set the option again", s)
	}
	for _, r := range s {
		switch {
		case r == '$':
			return "contains '$': docker compose and kubernetes would each read it as a variable reference of their own, " +
				"and solmq-conn-util passes a ${VAR} on as written, never expanding it. Write the value itself in place of the reference"
		case r == '"' || r == '\\' || r == '\'' || r == '`':
			return fmt.Sprintf("contains %q: quoting and escaping mean different things in a compose file, a kubernetes manifest and a systemd unit. "+
				"Remove it -- options are split on spaces, so no quoting is needed, and an option value cannot contain a space", r)
		case execguard.IsControl(r):
			return fmt.Sprintf("contains the control character %q; remove it", r)
		case execguard.IsInvisible(r):
			return fmt.Sprintf("contains the invisible formatting character U+%04X, which cannot be seen in a review or a log line; remove it", r)
		}
	}
	return ""
}

// checkSecretName gates a Secret name that is emitted verbatim into the manifest
// (metadata.name, secretRef.name, volumes[].secret.secretName). An empty name is
// its own message: a block without one renders a nameless reference.
func checkSecretName(add func(string, string, ...any), field, name string) {
	if name == "" {
		add(fileEnv, "%s is required", field)
		return
	}
	if !kube.ValidLabel(name) {
		add(fileEnv, "%s %q is not a valid DNS-1123 label", field, name)
	}
}

// UnsafeTokenReason describes the safe-token charset, shared so the validator and
// the runner reject a token with the same words.
const UnsafeTokenReason = "no whitespace, quotes, backslash, '~', control or invisible characters, or shell metacharacters"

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

// SafeToken reports whether s is safe to pass as a single argv token: valid UTF-8
// with no whitespace, control or invisible characters, and none of
// execguard.UnsafeChars (quotes, backslash, backtick, '$' and the shell
// metacharacters) or '~'. No shell is ever invoked -- the runner runs an argv slice
// via os/exec, never sh -c -- so this is defense-in-depth against a token being
// reinterpreted by a shell downstream. Legitimate CLI tokens (paths, flags,
// contexts) use only letters, digits, and - . / : _ = @ , +, none of which are
// refused. The charset has one definition, shared with the command guard.
func SafeToken(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, unsafeRune) && !strings.ContainsAny(s, execguard.UnsafeChars+"~")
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
