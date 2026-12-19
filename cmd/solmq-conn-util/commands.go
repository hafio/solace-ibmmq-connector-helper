package main

//go:generate go test . -run "TestCommandsDocInSync|TestAbbreviationDocInSync|TestCompletionGoldenInSync" -update

import (
	"strings"

	"github.com/hafio/go-deploy-utility/abbrev"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/libs"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusreport"
)

// This file is the single source of truth for the solmq-conn-util command tree. The
// in-binary help (usageText, printed by usage), the generated reference
// docs/commands.md (renderCommandsDoc), the generated abbreviation lookup
// docs/abbreviation.md (renderAbbreviationDoc, abbreviation.go) and the shell
// completion scripts (completion.go) are all produced from cliVerbs/cliFlags, and
// TestCommandsDocInSync / TestCommandsModelMatchesUsage / TestAbbreviationDocInSync /
// TestCompletionGoldenInSync gate the four against it.

const bt = "`" // backtick, for building markdown code spans without raw-string clashes

// clientKeysText names the env.yaml keys a platform section names its client by
// (the program and its context keys); it is reused across the
// deploy/remove/status/logs Detail text.
const clientKeysText = "client keys (" + bt + "cli" + bt + " and its context keys)"

// clientProgramText is what the cli keys take, said once for the Detail text of every verb
// that reaches an engine: any program, said aloud by the client, never a wrapper.
const clientProgramText = "The " + bt + "cli" + bt + " keys (" + bt + "kubernetes.cli" + bt + ", " + bt + "docker.cli" + bt + ", " + bt + "podman.cli" + bt + ") take any single program: a bare name looked up on the PATH, or an absolute path, run directly and never through a shell. When it is not the standard one (" + bt + "kubectl" + bt + ", " + bt + "docker" + bt + ", " + bt + "podman" + bt + ") the client prints an info line saying which program runs in its place. A privilege wrapper such as " + bt + "sudo" + bt + " is refused: run " + bt + "sudo solmq-conn-util" + bt + " instead. On podman the key reaches only this tool's own calls (secrets, inspect, logs, ps, the version floor): systemd starts the unit with the podman its generator belongs to. On kubernetes the context is read once per run (" + bt + "kubernetes.context" + bt + ", else the current context of the session) and every kubectl call of the run carries it; the platform line of " + bt + "deploy" + bt + ", " + bt + "remove" + bt + ", " + bt + "start" + bt + ", " + bt + "stop" + bt + " and " + bt + "restart" + bt + " names it, or says there is none, as inside a pod acting as its service account. With " + bt + "kubernetes.context" + bt + " set nothing is read. A context that cannot be read stops every command that reaches the cluster before anything is done, exit 1, naming the cause and pointing to " + bt + "kubernetes.context" + bt + " and the kubeconfig."

// platformFlagName is generate/deploy/remove/status/logs's platform selector (no
// short alias): the cliFlag key, and the literal usageText() must contain.
const platformFlagName = "--platform"

// platformArgBracket is the "[--platform kubernetes|docker|podman]" fragment,
// shared verbatim by every verb's Args/TreeSuffix that takes the flag so the
// enumerated platform list is spelled exactly once.
const platformArgBracket = "[" + platformFlagName + " kubernetes|docker|podman]"

// platformSpan is the markdown code span for --platform, reused across the
// generate/deploy/remove/status/logs Detail text.
const platformSpan = bt + platformFlagName + bt

// installFlagName is status's --install flag (no short alias).
const installFlagName = "--install"

// rawFlagName is status's --raw flag (no short alias): print each instance's
// health document in full.
const rawFlagName = "--raw"

// noPromptFlagName is the prompt skip of generate, remove and deploy (no short alias). It
// names what it does -- ask nothing -- which covers the teardown confirmation,
// the one a redeploy asks before it restarts a running service and the one generate asks
// before -o replaces a file. It does not
// delete a namespace: that takes deleteNamespaceFlagName as well.
//
// Deliberately not -f/--force: cliFlags is keyed by Short across every verb, and
// -f already means "overwrite existing files" for examples/download. One key
// carrying two unrelated meanings would make that entry's own prose untrue.
const noPromptFlagName = "--no-prompt"

// noPromptSpan is the markdown code span for --no-prompt, for the generate, remove and deploy Detail.
const noPromptSpan = bt + noPromptFlagName + bt

// deleteNamespaceFlagName is remove's namespace deletion (no short alias). With
// --no-prompt it deletes an empty namespace without asking; without it a terminal is
// asked for a yes and the typed name.
const deleteNamespaceFlagName = "--delete-namespace"

// deleteNamespaceSpan is the markdown code span for --delete-namespace.
const deleteNamespaceSpan = bt + deleteNamespaceFlagName + bt

// urlFlagName is download's repeatable explicit-URL override (no short
// alias): when given, no Maven resolution happens at all.
const urlFlagName = "--url"

// versionFlagName pins the seed release (the IBM MQ client jar, or the
// syslog encoder jar) instead of resolving latest stable. An empty value
// means latest stable, exactly as omitting the flag does -- for the syslog
// encoder, the newest release on the line the connector's Jackson needs.
const versionFlagName = "--version"

// omitLibFileFlagName points at a jar list captured from a different
// connector image, replacing the built-in list the omission rule compares
// against. It REPLACES the built-in list completely rather than merging with
// it, so a named file containing nothing omits nothing.
const omitLibFileFlagName = "--omit-lib-file"

// includeProvidedFlagName downloads the whole closure even where the
// connector image already provides a jar, disabling omission entirely.
const includeProvidedFlagName = "--include-provided"

// urlSpan, versionSpan, omitLibFileSpan and includeProvidedSpan are the
// markdown code spans for the four flags above, reused across the download
// Detail text.
const urlSpan = bt + urlFlagName + bt
const versionSpan = bt + versionFlagName + bt
const omitLibFileSpan = bt + omitLibFileFlagName + bt
const includeProvidedSpan = bt + includeProvidedFlagName + bt

// status's remaining flags (no short alias).
const (
	detailsFlagShort       = "-d"
	detailsFlagName        = "--details"
	watchFlagShort         = "-w"
	watchFlagName          = "--watch"
	verboseFlagShort       = "-v"
	verboseFlagName        = "--verbose"
	allFlagName            = "--all"
	outputFlagName         = "--output"
	podFlagName            = "--pod"
	containerFlagName      = "--container"
	namespaceFlagName      = "--namespace"
	managementPortFlagName = "--management-port"
	userFlagName           = "--user"
)

// logs's own flags. followFlagName is -f, the short form of --follow; its model key is
// the long spelling (cliFlag.Key), since -f is also the key of --force.
const (
	followFlagName     = "--follow"
	previousFlagName   = "--previous"
	timestampsFlagName = "--timestamps"
	tailFlagName       = "--tail"
	sinceFlagName      = "--since"
)

// Flag spans for the logs Detail text, mirroring noPromptSpan's shape.
var (
	followSpan     = bt + "-f" + bt + "/" + bt + followFlagName + bt
	previousSpan   = bt + previousFlagName + bt
	timestampsSpan = bt + timestampsFlagName + bt
	tailSpan       = bt + tailFlagName + bt
	sinceSpan      = bt + sinceFlagName + bt
)

// statusTargetArgBracket is how status's required target word is written in
// every usage line and doc: the words themselves, since one of them must be
// typed. Short spellings are documented in the verb Detail rather than here, so
// the bracket stays readable at a glance.
//
// Built from the target-word constants rather than from the model with
// targetNames("status"): cliVerbs' own initialiser uses this value, so reading
// the model here would be an initialisation cycle. TestStatusTargetsMatchModel
// is what keeps the two in step instead.
const statusTargetArgBracket = "<" + statusTargetContainer + "|" + statusTargetApplication + "|" + statusTargetAll + ">"

// statusFlagArgs is status's own flags, spelled once. Args (the no-target
// usage line) prepends statusTargetArgBracket to this; TargetArgs (a resolved
// target's own invocation line) is just this, so the target word is not
// followed by the placeholder it already answered.
const statusFlagArgs = "[" + detailsFlagName + "] [" + watchFlagName + "] [" + verboseFlagName + "] [" + allFlagName + "] [" + outputFlagName + " table|json] [" + installFlagName + "] [" + rawFlagName + "] " + platformArgBracket + " [-e env.yaml] [" + podFlagName + " name] [" + containerFlagName + " name] [" + namespaceFlagName + " ns] [" + managementPortFlagName + " port] [" + userFlagName + " name]"

// Flag spans for the status Detail text, mirroring noPromptSpan's shape so
// each flag is spelled once in code.
var (
	detailsSpan = bt + detailsFlagShort + bt + "/" + bt + detailsFlagName + bt
	watchSpan   = bt + watchFlagShort + bt + "/" + bt + watchFlagName + bt
	verboseSpan = bt + verboseFlagShort + bt + "/" + bt + verboseFlagName + bt
	allSpan     = bt + allFlagName + bt
	outputSpan  = bt + outputFlagName + bt
)

// platformResolutionDetail explains how generate/deploy/remove/status/logs/cli
// pick a platform when --platform is not given. Rendered once as the doc's
// "Platform resolution" section; the six verbs' Detail text carries
// platformResolutionPointer instead of restating it, so the resolution order is
// described in exactly one place.
const platformResolutionDetail = "The platform is resolved in order: " + platformSpan + " (which accepts the short spellings " + bt + "kube" + bt + ", " + bt + "dk" + bt + " and " + bt + "pm" + bt + "), if given; otherwise the single " +
	bt + "kubernetes:" + bt + "/" + bt + "docker:" + bt + "/" + bt + "podman:" + bt +
	" section in env.yaml, when exactly one is present; otherwise an interactive menu, when more than one is present. A " +
	platformSpan + " value with no matching section in env.yaml is a loud error, and so are zero sections.\n\n" +
	bt + "status" + bt + ", " + bt + "logs" + bt + " and " + bt + "cli" + bt + " are the exception, and only when the operator has already named the instances themselves (" + bt + podFlagName + bt + "/" + bt + containerFlagName + bt + ", or " + bt + allFlagName + bt + " under " + bt + "status" + bt + ") alongside an explicit " + platformSpan +
	": there is then nothing left to read from env.yaml, so a missing file and a section-less platform are both fine -- which is how an instance this tool never deployed is reached.\n\n" +
	"Every question -- the menu, " + bt + "status" + bt + "'s install confirmation, " + bt + "deploy" + bt + "'s question about restarting a running service, " + bt + "remove" + bt + "'s teardown confirmation and " + bt + "generate -o" + bt + "'s question about replacing a file -- fails with guidance naming the flag that skips it (exit 1) when stdin is not a TTY, instead of hanging."

// outputDetail is the "Output" section of the command reference: the one look every line has.
const outputDetail = "Every line has one look: a tag (" + bt + "[ ok ]" + bt + ", " + bt + "[warn]" + bt + ", " + bt + "[fail]" + bt + ", " + bt + "[info]" + bt + ", " + bt + "[skip]" + bt + "), " + bt + "::" + bt + " for a step the tool is taking, and " + bt + ">" + bt + " for a further line of a message. Progress, warnings and the closing line go to stderr; stdout holds only what a command returns. What the programs a command runs print appears as it happens. A command that changes something ends with one closing line, " + bt + "[ ok ] deploy podman" + bt + " or " + bt + "[fail] deploy podman: <cause>" + bt + ". " + bt + "validate" + bt + " and every " + bt + "status" + bt + " report in table form end with " + bt + "--- summary" + bt + " and one closing line holding every tally; " + bt + "status --output json" + bt + " prints the document only and still exits 1 on a " + bt + "[fail]" + bt + " row. A question answered no prints " + bt + "[info] cancelled; nothing was changed" + bt + " and exits 0."

// platformResolutionPointer is the one-line cross-reference each platform verb's
// Detail ends with instead of restating platformResolutionDetail six times.
const platformResolutionPointer = "For how the platform is picked, see [Platform resolution](#platform-resolution)."

// envReadsDetail says which commands read the whole env file and which only the
// keys they use. Rendered once as the doc's "What each command reads from
// env.yaml" section; remove's Detail links to it.
const envReadsDetail = bt + "validate" + bt + ", " + bt + "generate" + bt + " and " + bt + "deploy" + bt + " need the whole file: it is decoded strictly, then checked -- the shared module's checks and this tool's own rules -- and every error is reported before anything is rendered or applied.\n\n" +
	bt + "remove" + bt + ", " + bt + "start" + bt + ", " + bt + "stop" + bt + ", " + bt + "restart" + bt + ", " + bt + "status" + bt + ", " + bt + "logs" + bt + " and " + bt + "cli" + bt + " need only the keys they use, so a file holding just those is enough: the platform section's names (" + bt + "kubernetes.name" + bt + " and " + bt + "kubernetes.namespace" + bt + ", " + bt + "docker.name" + bt + " and " + bt + "docker.projectName" + bt + ", " + bt + "podman.name" + bt + " and " + bt + "podman.rootful" + bt + ") and its client keys (" + bt + "cli" + bt + " and its context keys). The file is still decoded strictly -- an unknown key, or a value of the wrong type, is refused -- and each name they put on a command line is held to a DNS-1123 label, but neither check runs, so a value " + bt + "validate" + bt + " would refuse elsewhere in the file does not stop them. " + bt + "remove" + bt + " deletes what the keys the file states make, and nothing a key left out would have made (see [remove](#remove)); on kubernetes it needs " + bt + "kubernetes.namespace" + bt + ". " + bt + "start" + bt + " reads " + bt + "kubernetes.replicas" + bt + "; " + bt + "status" + bt + " reads the management port, " + bt + "kubernetes.service.ports" + bt + " and the " + bt + "image" + bt + " block, to compare what is running."

// Flag value kinds (cliFlag.Arg): what a flag's value completes to in the shell
// completion scripts. TestCompletionModelMetadataComplete rejects any other value,
// so a new flag cannot ship with a kind the renderers do not handle.
const (
	argNone = ""     // boolean flag; takes no value
	argFile = "file" // a filesystem path
	argName = "name" // a free-form name; no suggestions are offered
)

// Positional argument kinds (cliVerb.PosArg): what a verb's own positional
// argument completes to, beyond any target. Same gate as the flag kinds.
const (
	posNone = ""    // the verb takes no positional beyond its target, if any
	posDir  = "dir" // a directory
)

// cliFlag documents one global flag.
//
// Meaning, like every other description in this file (cliTarget.Summary,
// cliVerb.Blurb/Summary), must not contain an apostrophe: the fish, zsh and
// powershell emitters each escape one differently (quote-doubling idioms and
// backslashes), while TestCompletionCoversModel looks for the description
// verbatim in the rendered script, so an apostrophe fails that test and reads
// badly in the shell besides. Write "the namespace of the deployment" rather
// than "the deployment's namespace".
type cliFlag struct {
	// Key, when set, is what a verb's Flags list names the flag by instead of Short: two flags
	// may share a short spelling (-f is --force on examples and download and --follow on logs),
	// but a Flags entry must name one.
	Key                             string
	Short, Long, AppliesTo, Meaning string
	Arg                             string // value kind for completion: argNone/argFile/argName
	// Usage is the terse one-liner terminal help shows (`help <verb>` and
	// `<verb> -h`). Meaning above stays the full prose for docs/commands.md;
	// two texts on purpose, because a paragraph that reads well in a reference
	// table drowns a help page. Plain ASCII, no backticks, no trailing period.
	Usage string
}

// key is what cliVerb.Flags names f by: Key, else Short.
func (f cliFlag) key() string {
	if f.Key != "" {
		return f.Key
	}
	return f.Short
}

// cliTarget documents a second-argument target/platform under a verb.
type cliTarget struct {
	Name, Summary, Example string
	// Aliases are alternate spellings for Name, recognised wherever the
	// canonical word is (dispatch, and a verb's own completion) but never
	// offered as a completion candidate, so the TAB menu keeps showing one
	// spelling per target. Same rule as cliVerb.Aliases, and the same charset
	// restriction: entries are spliced unquoted into shell case patterns and
	// fish conditions, so assertShellSafeName gates them too.
	Aliases []string
	// Sets is a third command level: the words a target itself fans out into
	// (download jar mq / download jar syslog). Only download/jar uses it today;
	// every other target leaves it nil.
	Sets []cliTarget
}

// cliVerb documents a top-level command. A verb either fans out into Targets
// (auto-complete's shells; generate's optional "config") or has none (deploy,
// remove, status, version, validate, examples, help).
type cliVerb struct {
	Name, Args, Detail string
	Summary, Example   string // the verb's own invocation: every verb without Targets, plus generate's general (non-"config") form alongside its Targets
	Blurb              string // completion-script description for a verb with targets (leaf verbs use Summary; read both through verbBlurb)
	TreeSuffix         string // command-tree bullet suffix; takes priority over an auto-rendered Targets arrow (generate needs both a suffix and Targets)
	PosArg             string // positional-argument kind for completion: posNone/posDir
	Flags              []string
	// TargetArgs, when set, stands in for Args once a real target word is
	// already given (a resolved target's own invocation line): status's
	// target word is itself one of the choices Args spells out
	// (statusTargetArgBracket), so appending Args after the word would
	// re-append the placeholder the word already answered. Empty (every verb
	// but status) means Args is reused unchanged, which is correct wherever
	// the target word is not one of several choices Args itself enumerates
	// (generate's "config", download's "jar"/"mq"/"syslog").
	TargetArgs string
	// Synopsis is the short invocation the terminal help prints ("status
	// <container|application|all> [flags]") -- Args above stays the full
	// spelled-out form for docs/commands.md. No aliases: those are md-only.
	Synopsis string
	Targets  []cliTarget
	// Aliases are alternate spellings for Name: recognized wherever the
	// canonical name is (dispatch, shell completion of a verb's own
	// flags/targets), but deliberately never offered as a position-1
	// completion candidate -- the TAB menu keeps showing only canonical verbs.
	// The rule is the shared module's (abbrev.New enforces it when the set is
	// built): lower-case letters and digits only, shorter than the word, unique,
	// and never a canonical name. Names are spliced unquoted into shell case
	// patterns and fish conditions, and assertShellSafeName gates them too.
	Aliases []string
}

var cliFlags = []cliFlag{
	{Short: "-e", Long: "--env", AppliesTo: "all except " + bt + "examples" + bt + "/" + bt + "version" + bt + "/" + bt + "auto-complete" + bt + "/" + bt + "help" + bt, Meaning: "config file, relative or absolute path (default: " + bt + "env.yaml" + bt + ")", Arg: argFile, Usage: "config file (default: env.yaml)"},
	{Short: "-o", Long: "--out", AppliesTo: bt + "generate" + bt, Meaning: "write output to a file (default: stdout); an existing file is replaced only after a yes, or with " + noPromptSpan, Arg: argFile, Usage: "write output to a file (default: stdout)"},
	{Short: "-f", Long: "--force", AppliesTo: bt + "examples" + bt + "/" + bt + "download" + bt, Meaning: "overwrite existing files", Arg: argNone, Usage: "overwrite existing files"},
	// argName: the model has no enumerated-value kind (only argNone/argFile/
	// argName), so this value offers no shell suggestions even though it is one
	// of three fixed words. Adding a kind means teaching all four renderers.
	{Short: platformFlagName, Long: platformFlagName, AppliesTo: bt + "generate" + bt + "/" + bt + "deploy" + bt + "/" + bt + "remove" + bt + "/" + bt + "start" + bt + "/" + bt + "stop" + bt + "/" + bt + "restart" + bt + "/" + bt + "status" + bt + "/" + bt + "logs" + bt + "/" + bt + "cli" + bt, Meaning: "the platform: " + bt + "kubernetes" + bt + ", " + bt + "docker" + bt + ", or " + bt + "podman" + bt + " (short: " + bt + "kube" + bt + ", " + bt + "dk" + bt + ", " + bt + "pm" + bt + "; default: resolved from env.yaml, or an interactive menu -- see [Platform resolution](commands.md#platform-resolution))", Arg: argName, Usage: "kubernetes, docker, or podman (short: kube, dk, pm; default: from env.yaml, or a menu)"},
	// argName, not argFile: a URL is not a filesystem path, so offering file
	// suggestions would suggest exactly the wrong kind of value.
	{Short: urlFlagName, Long: urlFlagName, AppliesTo: bt + "download" + bt, Meaning: "exact URL to download instead of Maven resolution; repeatable; when given, no resolution happens at all", Arg: argName, Usage: "exact URL to download instead of Maven resolution (repeatable)"},
	{Short: versionFlagName, Long: versionFlagName, AppliesTo: bt + "download" + bt, Meaning: "pin the seed release (the IBM MQ client jar, or the syslog encoder jar) instead of resolving it; empty means latest stable -- for the syslog encoder, the newest release that fits the Jackson generation the connector ships", Arg: argName, Usage: "pin the seed release (default: latest stable; syslog fits the connector)"},
	{Short: omitLibFileFlagName, Long: omitLibFileFlagName, AppliesTo: bt + "download" + bt, Meaning: "a jar list that replaces (never merges with) the built-in list the omission rule compares against; an empty file omits nothing", Arg: argFile, Usage: "replace the built-in jar list the omission rule compares against"},
	{Short: includeProvidedFlagName, Long: includeProvidedFlagName, AppliesTo: bt + "download" + bt, Meaning: "download the whole closure even where the connector image already provides a jar, instead of omitting it", Arg: argNone, Usage: "download the whole closure even where the image already ships a jar"},
	{Short: installFlagName, Long: installFlagName, AppliesTo: bt + "status" + bt, Meaning: "install the status script on every instance without prompting", Arg: argNone, Usage: "install the status script on every instance without prompting"},
	{Short: rawFlagName, Long: rawFlagName, AppliesTo: bt + "status" + bt, Meaning: "print the health document of each instance in full, as the instance answered it, under its application block; with " + bt + "--output json" + bt + " it is the " + bt + "healthDocument" + bt + " object", Arg: argNone, Usage: "print the health document of each instance in full"},
	{Short: deleteNamespaceFlagName, Long: deleteNamespaceFlagName, AppliesTo: bt + "remove" + bt, Meaning: "with " + noPromptSpan + ", remove the namespace after the teardown without asking, once it holds nothing this deployment does not own; without " + noPromptSpan + " a terminal is asked for a yes and then the name of the namespace typed back, and a run with no terminal keeps the namespace. On its own with " + noPromptSpan + " left off it adds nothing a terminal does not ask anyway. Kubernetes only: it is refused on docker and podman (exit 2). A cluster namespace, or one holding anything else, is never removed", Arg: argNone, Usage: "with --no-prompt, remove the namespace too, when it holds nothing this deployment does not own"},
	{Short: noPromptFlagName, Long: noPromptFlagName, AppliesTo: bt + "generate" + bt + "/" + bt + "deploy" + bt + "/" + bt + "remove" + bt, Meaning: "approve without asking anything -- what a script or CI job passes, since the prompts refuse to read a non-TTY rather than hang. On " + bt + "generate" + bt + " it approves replacing a file " + bt + "-o" + bt + " names that already exists. On " + bt + "remove" + bt + " it answers the teardown confirmation only; it does not remove a namespace, which takes " + deleteNamespaceSpan + " as well (without that the namespace is kept with a warning and the remove still succeeds). On " + bt + "deploy" + bt + " it approves restarting or recreating a docker or podman service that is running and whose artifact or secrets changed; kubernetes deploy asks nothing, so the flag is accepted there and ignored. It cannot authorise more than that: a namespace holding anything this deployment does not own is never removed, with or without it", Arg: argNone, Usage: "approve without asking (generate: replacing an existing -o file; remove: the teardown; deploy: restarting a changed service; ignored where nothing is asked)"},
	{Short: detailsFlagShort, Long: detailsFlagName, AppliesTo: bt + "status" + bt, Meaning: "add the enrichment lines each view can report: worker node, CPU/memory use against allocation, image digest and referenced components; app version, java version, config path and heap", Arg: argNone, Usage: "add node, cpu/memory, digest, components; application version, java, config, heap"},
	{Short: watchFlagShort, Long: watchFlagName, AppliesTo: bt + "status" + bt, Meaning: "re-render the report every 5s until interrupted (Ctrl-C)", Arg: argNone, Usage: "re-render the report every 5s until interrupted"},
	{Short: verboseFlagShort, Long: verboseFlagName, AppliesTo: bt + "status" + bt, Meaning: "print one line per collection step, naming the call and how long it took, instead of the spinner a terminal gets by default. Both go to stderr, never to stdout, so the report stays byte-identical either way; the step lines are printed whether or not stderr is a terminal, which is what makes " + bt + "2>steps.log" + bt + " useful for finding which call is slow. Nothing is printed under " + bt + watchFlagName + bt, Arg: argNone, Usage: "print one line per collection step with its elapsed time, instead of the spinner"},
	{Short: allFlagName, Long: allFlagName, AppliesTo: bt + "status" + bt, Meaning: "reach every connector instance found by the label this tool stamped at deploy, a part of the name (" + bt + allNameStem + bt + ") or the name of the image itself (" + bt + statusreport.ImageMatch + bt + ") instead of the ones " + bt + "env.yaml" + bt + " describes -- every namespace on kubernetes, every container on docker/podman; cannot be combined with " + bt + podFlagName + bt + "/" + bt + containerFlagName + bt, Arg: argNone, Usage: "reach every instance found by the label this tool stamps, a name part or the image name instead of the ones env.yaml describes"},
	{Short: outputFlagName, Long: outputFlagName, AppliesTo: bt + "status" + bt, Meaning: "output format: " + bt + "table" + bt + " (default) or " + bt + "json" + bt + ", one machine-readable document per run; " + bt + "json" + bt + " cannot be combined with " + bt + watchFlagName + bt, Arg: argName, Usage: "table (default) or json"},
	{Short: podFlagName, Long: podFlagName, AppliesTo: bt + "status" + bt + "/" + bt + "logs" + bt + "/" + bt + "cli" + bt, Meaning: "the kubernetes pod to reach, by name or by index into the listed order (alphabetical, the order " + bt + "status" + bt + " prints); a name always wins over the index reading. Repeatable on " + bt + "status" + bt + "; on " + bt + "logs" + bt + " and " + bt + "cli" + bt + ", which reach one instance, it may be given once. Default: every running pod on " + bt + "status" + bt + ", and on " + bt + "logs" + bt + "/" + bt + "cli" + bt + " the matching instances are listed instead. No effect on docker/podman", Arg: argName, Usage: "the kubernetes pod, by name or index (repeatable on status, once on logs)"},
	{Short: containerFlagName, Long: containerFlagName, AppliesTo: bt + "status" + bt + "/" + bt + "logs" + bt + "/" + bt + "cli" + bt, Meaning: "the docker/podman container to reach, by name or by index into the listed order (alphabetical, the order " + bt + "status" + bt + " prints); a name always wins over the index reading. Repeatable on " + bt + "status" + bt + "; on " + bt + "logs" + bt + " and " + bt + "cli" + bt + ", which reach one instance, it may be given once. Default: every running container on " + bt + "status" + bt + ", and on " + bt + "logs" + bt + "/" + bt + "cli" + bt + " the one the section in env.yaml names. No effect on kubernetes", Arg: argName, Usage: "the docker/podman container, by name or index (repeatable on status, once on logs)"},
	{Short: namespaceFlagName, Long: namespaceFlagName, AppliesTo: bt + "status" + bt + "/" + bt + "logs" + bt + "/" + bt + "cli" + bt, Meaning: "kubernetes namespace to query (default: the namespace of the deployment in env.yaml); no effect on docker/podman", Arg: argName, Usage: "kubernetes namespace to query"},
	{Short: managementPortFlagName, Long: managementPortFlagName, AppliesTo: bt + "status" + bt, Meaning: "actuator management port to reach inside each instance (default: the configured management port)", Arg: argName, Usage: "actuator management port inside each instance"},
	{Short: userFlagName, Long: userFlagName, AppliesTo: bt + "status" + bt, Meaning: "actuator account the status script authenticates as (default " + bt + spec.StatusUserName + bt + ")", Arg: argName, Usage: "actuator account the status script authenticates as (default solmq-status)"},
	{Key: followFlagName, Short: "-f", Long: followFlagName, AppliesTo: bt + "logs" + bt, Meaning: "keep the log open and print new lines as they arrive, until interrupted (Ctrl-C); reads one instance, so it cannot be combined with " + bt + allFlagName + bt + " or " + bt + previousFlagName + bt, Arg: argNone, Usage: "keep the log open and print new lines until interrupted"},
	{Short: previousFlagName, Long: previousFlagName, AppliesTo: bt + "logs" + bt, Meaning: "read the log of the previous container instead of the running one -- what a pod that is restarting printed before it died; kubernetes only, since neither docker nor podman keeps a prior run under the same name", Arg: argNone, Usage: "read the log of the previous container instead of the running one (kubernetes only)"},
	{Short: tailFlagName, Long: tailFlagName, AppliesTo: bt + "logs" + bt, Meaning: "read only the last N lines, a whole number from 0 to 100000 (default: the whole log)", Arg: argName, Usage: "read only the last N lines (default: the whole log)"},
	{Short: sinceFlagName, Long: sinceFlagName, AppliesTo: bt + "logs" + bt, Meaning: "read only lines newer than this duration, spelled as a Go duration (" + bt + "30s" + bt + ", " + bt + "10m" + bt + ", " + bt + "2h" + bt + ")", Arg: argName, Usage: "read only lines newer than this duration, e.g. 10m"},
	{Short: timestampsFlagName, Long: timestampsFlagName, AppliesTo: bt + "logs" + bt, Meaning: "prefix every line with the time the platform recorded for it", Arg: argNone, Usage: "prefix every line with the time the platform recorded for it"},
}

var cliVerbs = []cliVerb{
	{
		Name: "generate", Args: platformArgBracket + " [" + noPromptFlagName + "] [-e env.yaml] [-o out]",
		Flags: []string{noPromptFlagName, platformFlagName, "-e", "-o"}, PosArg: posNone, Aliases: []string{"gen"},
		Synopsis:   "generate [config] [flags]",
		Blurb:      "Render application.yml, or the deploy artifacts for the resolved platform",
		Summary:    "Render the artifacts for the resolved platform to stdout or a file",
		Example:    "solmq-conn-util generate --platform kubernetes -e env.yaml -o k8s.yaml",
		TreeSuffix: bt + "[config]" + bt + " " + bt + platformArgBracket + bt + " " + bt + "[" + noPromptFlagName + "]" + bt,
		Detail: "Renders artifacts and prints them to stdout (or " + bt + "-o" + bt + "). Fails fast: stops at the first error and writes nothing; output is buffered, so a failed run never leaves a half-written " + bt + "-o" + bt + " file.\n\n" +
			"The " + bt + "-o" + bt + " file is written beside its target and renamed over it, so a write that fails leaves the old file whole, and it takes the mode the umask gives a new file, like a shell redirect -- " + bt + "generate config" + bt + " and " + bt + "generate --platform kubernetes" + bt + " put secrets in it, so set " + bt + "umask 077" + bt + " first on a shared host. A symbolic link, a directory or any other file that is not a regular one (" + bt + "/dev/stdout" + bt + ") is refused, and so is a target directory that does not exist; nothing is created. A replaced file is a new file: it takes the umask's mode, not the old file's owner or mode. When the file already exists, " + bt + "generate" + bt + " asks once, after the rendering, whether to replace it, and answering anything but " + bt + "y" + bt + "/" + bt + "yes" + bt + " cancels and exits 0 having changed nothing; " + noPromptSpan + " approves, which is what a script passes, since without it a non-TTY run fails fast with that hint.\n\n" +
			"The " + bt + "config" + bt + " positional renders the " + bt + "application.yml" + bt + " deploy ships on every platform -- each TLS store at its mount path, each credential a placeholder resolved from the mounted secrets -- and never involves a platform (" + platformSpan + " is ignored); leaving it off renders the resolved platform's artifacts instead. " + platformResolutionPointer,
		Targets: []cliTarget{
			{Name: "config", Aliases: []string{"cfg"}, Summary: "Emit application.yml", Example: "solmq-conn-util generate config -e env.yaml -o application.yml"},
		},
	},
	{
		Name: "deploy", Args: platformArgBracket + " [" + noPromptFlagName + "] [-e env.yaml]",
		Flags: []string{noPromptFlagName, platformFlagName, "-e"}, PosArg: posNone, Aliases: []string{"dp"},
		Synopsis:   "deploy [flags]",
		Summary:    "Generate for a platform, then apply it",
		Example:    "solmq-conn-util deploy --platform kubernetes -e env.yaml",
		TreeSuffix: bt + platformArgBracket + bt + " " + bt + "[" + noPromptFlagName + "]" + bt,
		Detail: "Generates for the platform, then applies it by shelling out to the program the section names with its " + clientKeysText + " (" + bt + "kubectl" + bt + "/" + bt + "oc" + bt + ", " + bt + "docker" + bt + ", or " + bt + "podman" + bt + " + " + bt + "systemctl" + bt + ") through an argv slice -- never a shell. The env file must contain the matching section.\n\n" +
			"" + clientProgramText + " The arguments stay the platform's: " + bt + "--kubeconfig" + bt + " with " + bt + "kubernetes.contextFile" + bt + " and " + bt + "--context" + bt + " with " + bt + "kubernetes.context" + bt + " on kubernetes, and " + bt + "--context" + bt + " with " + bt + "docker.context" + bt + " on docker, each when stated; a refusal names the key it came from. Before anything is written or applied, a read-only preflight must succeed, or the run stops: on docker and podman the engine's own info, and on kubernetes an " + bt + "auth can-i create" + bt + " of each kind the manifest writes (deployments, secrets and, when it writes them, services, persistentvolumeclaims and, cluster-wide, persistentvolumes), all asked before the first write. A refusal names the missing permission, and a login hint is given when the cluster cannot be reached. " + platformResolutionPointer + "\n\n" +
			"A redeploy leaves the decision to the platform and asks before anything is written. On docker, compose recreates the container when the file or any credential changed (a digest label records both) and leaves an unchanged one alone; on podman the unit, each secret and, for a running service, the container itself (its digest label and the secret IDs it was created with) are compared first, and only a change restarts the service. When a docker or podman service is running and would be recreated or restarted, " + bt + "deploy" + bt + " asks first, and answering anything but " + bt + "y" + bt + "/" + bt + "yes" + bt + " cancels and exits 0 having changed nothing, so the next deploy asks again. " +
			noPromptSpan + " approves without asking, which is what a script or CI job passes -- without it a non-TTY run fails fast with that hint rather than hanging. Kubernetes asks nothing -- " + bt + "kubectl apply" + bt + " and the rollout decide -- so " + noPromptSpan + " is accepted there and ignored. A rootless podman deploy enables linger for the user's own account after that question and before anything is written, so a declined deploy changes nothing. When nothing changed and the unit is running, nothing is enabled or written.\n\n" +
			"Every generated file is held in a secret, on every platform: a Kubernetes Secret " + bt + "<name>-config" + bt + " (so " + bt + "deploy" + bt + " always needs " + bt + "create secrets" + bt + "), compose secrets read from " + bt + "_GEN_" + bt + " variables that " + bt + "deploy" + bt + " sets for the " + bt + "docker compose" + bt + " child, and podman's secret store. A Secret named in an " + bt + "existing" + bt + " key must not carry a name " + bt + "deploy" + bt + " writes itself, such as " + bt + "<name>-config" + bt + ": " + bt + "validate" + bt + ", " + bt + "generate" + bt + " and " + bt + "deploy" + bt + " refuse it (exit 2). A leading " + bt + "~" + bt + " in a path key (" + bt + "workflows.dir" + bt + ", " + bt + "libs.dir" + bt + ", " + bt + "kubernetes.contextFile" + bt + ", the files a TLS store names) is the home directory of the user running the tool.\n\n" +
			"On kubernetes the manifest carries no Namespace document: the namespace is read first, and only one that does not exist is created, on its own and only when this identity may create namespaces (an existing one asks for no cluster-wide permission, and an absent one that cannot be created stops the deploy, naming who can create it). After the apply, " + bt + "deploy" + bt + " waits for the Deployment to roll out, up to 300 seconds: a wait the cluster refuses is a warning, since the change is applied, and a rollout that times out or fails exits 1.",
	},
	{
		Name: "remove", Args: platformArgBracket + " [" + noPromptFlagName + "] [" + deleteNamespaceFlagName + "] [-e env.yaml]",
		Flags: []string{noPromptFlagName, deleteNamespaceFlagName, platformFlagName, "-e"}, PosArg: posNone, Aliases: []string{"rm"},
		Synopsis:   "remove [flags]",
		Summary:    "Tear down what deploy created for a platform",
		Example:    "solmq-conn-util remove --platform kubernetes -e env.yaml",
		TreeSuffix: bt + platformArgBracket + bt + " " + bt + "[" + noPromptFlagName + "]" + bt + " " + bt + "[" + deleteNamespaceFlagName + "]" + bt,
		Detail: "Tears down what " + bt + "deploy" + bt + " created for the platform, the same way (through the program the section names with its " + clientKeysText + ", and the same read-only preflight before anything is torn down). " + platformResolutionPointer + "\n\n" +
			"It reads env.yaml decoded strictly and derives what to delete from the keys the file states (see [What each command reads from env.yaml](#what-each-command-reads-from-envyaml)): nothing is rendered, no check runs, no credential is resolved and no TLS store opened, so it runs with no " + bt + "-env" + bt + " variable exported. Each object is the one " + bt + "deploy" + bt + " builds from those keys, under the name it derives -- never found by label -- and one that is not there is not an error. A part the file leaves out is left out of the teardown, and no workflow is read, so a file other than the one used to deploy removes what that file names, and an object it does not name stays (on kubernetes it then keeps the namespace)." + "\n\n" +
			"On kubernetes " + bt + "kubernetes.namespace" + bt + " must be stated -- it is where the instance was deployed, and remove does not guess it (exit 2, before the question) -- and the set is: always the Deployment and the config Secret " + bt + "<name>-config" + bt + "; the Service when " + bt + "kubernetes.service.ports" + bt + " lists a port; the libs volume claim when " + bt + "kubernetes.libs.pvc.create" + bt + " is stated, and its PersistentVolume when that block names " + bt + "nfs" + bt + "; " + bt + "<name>-image-pull" + bt + " when the " + bt + "image" + bt + " block states a registry account; " + bt + "<name>-stores" + bt + " when " + bt + "tls.stores" + bt + " lists a store the tool holds (" + bt + "create" + bt + " or " + bt + "existing.pkcs12" + bt + "); and " + bt + "<name>-credentials" + bt + " when env.yaml states a credential (a connection's username or password, the leader-election session's, a management user's or a store's password). A Secret named in " + bt + "kubernetes.secrets.credentials.existing" + bt + ", " + bt + "kubernetes.secrets.imagePull.existing" + bt + " or a store's " + bt + "existing.secret.name" + bt + " is never deleted. The set goes in one " + bt + "kubectl delete --ignore-not-found" + bt + ", after an " + bt + "auth can-i delete" + bt + " of exactly the kinds in it. On docker the compose project's container and network come down with " + bt + "docker compose down" + bt + "; a " + bt + "docker.projectName" + bt + " that is not a compose project name exits 2 before the question. On podman the unit is stopped and removed, then the instance's secrets are deleted from podman's store: those env.yaml names (each credential's, the document secrets, a store secret for each store the tool holds) and each one the deployed unit mounts, read before the unit is removed." + "\n\n" +
			"Because it is the one verb that destroys rather than creates, it asks for confirmation first, naming what it is about to tear down -- the deployment and its namespace on kubernetes, the container on docker/podman -- so a run pointed at the wrong " + bt + "env.yaml" + bt + " is caught before anything is deleted. " +
			"Answering anything but " + bt + "y" + bt + "/" + bt + "yes" + bt + " cancels and exits 0, having touched nothing at all: the question comes before even the preflight probe. " +
			noPromptSpan + " skips that confirmation, which is what a script or CI job passes -- without it a non-TTY run fails fast with that hint rather than hanging on a read that will never return. It does not remove a namespace.\n\n" +
			"On kubernetes the namespace is handled separately, and never as part of the manifest delete: deleting a Namespace cascades to every object inside it, including workloads this tool never deployed. " +
			"So once the teardown succeeds, " + bt + "remove" + bt + " looks at what is left in the namespace. Anything this deployment does not own -- another deployment, a stateful set, a volume claim, a secret -- is listed and the namespace is kept. Only a namespace with nothing else in it is offered for removal, and only on a terminal: a yes, then the namespace's name typed back. " + noPromptSpan + " alone never removes a namespace; " + noPromptSpan + " " + deleteNamespaceSpan + " removes an empty one without asking, which is the form for a script. The permission to delete namespaces is checked before any question is asked, so nobody is asked one that would be refused.\n\n" +
			"That is an invariant rather than a default: no flag removes a namespace that still holds someone else's work. The cluster namespaces (" + bt + "default" + bt + ", " + bt + "kube-system" + bt + ", " + bt + "kube-public" + bt + ", " + bt + "kube-node-lease" + bt + ") are never removed either, and a check that cannot run leaves the namespace alone rather than assuming it is empty. Nothing in this step fails the remove, which has already succeeded: a refused permission, a declined question or a wrong name typed, no terminal to ask on (" + noPromptSpan + " " + deleteNamespaceSpan + " deletes without one), " + noPromptSpan + " without " + deleteNamespaceSpan + " and a failed namespace delete each keep the namespace with a warning and exit 0. The one exception is a namespace delete whose wait runs out (below).\n\n" +
			"Each " + bt + "kubectl delete" + bt + " waits at most 300 seconds. When kubectl stops waiting, the deletion has been asked for and goes on in the cluster: the remove says so and exits 1. When it is the manifest delete, the namespace is kept without asking and nothing after it is deleted. Run " + bt + "remove" + bt + " again to see whether it has finished.\n\n" +
			"A remove can be repeated, and removing what is already gone exits 0. On podman the unit's load state is read first: a unit systemd does not know is never stopped; an " + bt + "[info]" + bt + " line says so, and a unit file left on disk is removed and systemd reloaded. The secrets are deleted only after the unit is gone and the engine confirms the container is gone; with no unit file they are the ones " + bt + "env.yaml" + bt + " names. On docker the same check follows " + bt + "docker compose down" + bt + ", and on both a container that is still there fails the remove.",
	},
	{
		Name: "start", Args: platformArgBracket + " [-e env.yaml]",
		Flags: []string{platformFlagName, "-e"}, PosArg: posNone,
		Synopsis:   "start [flags]",
		Summary:    "Start the instance deploy created, as it stands",
		Example:    "solmq-conn-util start --platform docker -e env.yaml",
		TreeSuffix: bt + platformArgBracket + bt,
		Detail: "Starts the instance " + bt + "deploy" + bt + " created for the platform, in place: on kubernetes the Deployment is scaled back to " + bt + "kubernetes.replicas" + bt + "; on docker the container is started (" + bt + "docker start" + bt + "), decoding any created store again; on podman the unit is started (" + bt + "systemctl [--user] start" + bt + "), which creates the container from it. " + platformResolutionPointer + "\n\n" +
			"It reads " + bt + "env.yaml" + bt + " for the platform section's names and " + clientKeysText + " only: nothing is rendered or applied, no credential is resolved and no TLS store opened, so it runs with no " + bt + "-env" + bt + " variable exported. It runs the program the section's cli key names, after the same read-only preflight probe, as " + bt + "deploy" + bt + "; on kubernetes the probe asks to patch the Deployment's scale subresource (" + bt + "patch" + bt + " on " + bt + "deployments/scale" + bt + "). It asks nothing first: every one of the three is undone by another. On kubernetes, start and restart then wait for the Deployment to roll out (up to 300 seconds): a wait the cluster refuses is a warning, since the change is made, and one that times out or sees the rollout fail exits 1; stop makes no wait.",
	},
	{
		Name: "stop", Args: platformArgBracket + " [-e env.yaml]",
		Flags: []string{platformFlagName, "-e"}, PosArg: posNone,
		Synopsis:   "stop [flags]",
		Summary:    "Stop the instance deploy created, keeping it to start again",
		Example:    "solmq-conn-util stop --platform kubernetes -e env.yaml",
		TreeSuffix: bt + platformArgBracket + bt,
		Detail: "Stops the instance " + bt + "deploy" + bt + " created for the platform, keeping everything it needs to start again: on kubernetes the Deployment is scaled to 0 replicas (its Secrets stay; a later " + bt + "deploy" + bt + " or " + bt + "start" + bt + " scales it back); on docker the container is stopped, and the restart policy " + bt + "always" + bt + " starts it again when the docker daemon or the host restarts (" + bt + "docker.restart: unless-stopped" + bt + " keeps it stopped); on podman the unit is stopped, which removes its container, and it stays stopped until the next boot (a rootless unit with linger starts at boot). " + platformResolutionPointer + "\n\n" +
			"It reads " + bt + "env.yaml" + bt + " for the platform section's names and " + clientKeysText + " only: nothing is rendered or applied, no credential is resolved and no TLS store opened, so it runs with no " + bt + "-env" + bt + " variable exported. It runs the program the section's cli key names, after the same read-only preflight probe, as " + bt + "deploy" + bt + "; on kubernetes the probe asks to patch the Deployment's scale subresource (" + bt + "patch" + bt + " on " + bt + "deployments/scale" + bt + "). It asks nothing first: every one of the three is undone by another. On kubernetes, start and restart then wait for the Deployment to roll out (up to 300 seconds): a wait the cluster refuses is a warning, since the change is made, and one that times out or sees the rollout fail exits 1; stop makes no wait.",
	},
	{
		Name: "restart", Args: platformArgBracket + " [-e env.yaml]",
		Flags: []string{platformFlagName, "-e"}, PosArg: posNone,
		Synopsis:   "restart [flags]",
		Summary:    "Restart the instance, so it reloads its config and TLS stores",
		Example:    "solmq-conn-util restart --platform kubernetes -e env.yaml",
		TreeSuffix: bt + platformArgBracket + bt,
		Detail: "Restarts the instance " + bt + "deploy" + bt + " created for the platform -- what makes the connector load a rotated TLS store or a changed " + bt + "application.yml" + bt + " where " + bt + "deploy" + bt + " does not restart it: on kubernetes it is " + bt + "kubectl rollout restart" + bt + ", which replaces the pods one at a time; on docker the container is restarted, decoding any created store again (a store a docker " + bt + "deploy" + bt + " changed has already recreated it); on podman the unit is restarted, which creates its container again from the unit. " + platformResolutionPointer + "\n\n" +
			"It reads " + bt + "env.yaml" + bt + " for the platform section's names and " + clientKeysText + " only: nothing is rendered or applied, no credential is resolved and no TLS store opened, so it runs with no " + bt + "-env" + bt + " variable exported. It runs the program the section's cli key names, after the same read-only preflight probe, as " + bt + "deploy" + bt + "; on kubernetes the probe asks to patch the Deployment. It asks nothing first: every one of the three is undone by another. On kubernetes, start and restart then wait for the Deployment to roll out (up to 300 seconds): a wait the cluster refuses is a warning, since the change is made, and one that times out or sees the rollout fail exits 1; stop makes no wait.",
	},
	{
		Name: "status", Args: statusTargetArgBracket + " " + statusFlagArgs, TargetArgs: statusFlagArgs,
		Flags:  []string{detailsFlagShort, watchFlagShort, verboseFlagShort, allFlagName, outputFlagName, installFlagName, rawFlagName, platformFlagName, "-e", podFlagName, containerFlagName, namespaceFlagName, managementPortFlagName, userFlagName},
		PosArg: posNone, Aliases: []string{"sts"},
		Synopsis:   "status <container|application|all> [flags]",
		Blurb:      "Report each instance: container (engine), application (connector), or all",
		TreeSuffix: bt + statusTargetArgBracket + bt + " " + bt + "[" + detailsFlagName + "]" + bt + " " + bt + platformArgBracket + bt,
		Detail: "Reports the state of every connector instance of the resolved platform. The target word picks which half is reported, because they answer different questions and come from different places: " +
			bt + "container" + bt + " is what the container engine knows, read from outside through read-only " + bt + "kubectl" + bt + "/" + bt + "docker" + bt + "/" + bt + "podman" + bt + " queries -- state, restarts, age and the image actually running, in one table per platform; " +
			bt + "application" + bt + " is what the connector knows about itself, read from inside by running the generated status script in each instance -- leader-election mode and state, health, and per-workflow state, naming any connection a running workflow rides on that is not UP (which exits 1); " +
			bt + "all" + bt + " reports both, container first, since a container that is not running is the reason the application half is missing. " +
			"Each word has a short spelling (" + bt + "cnt" + bt + ", " + bt + "app" + bt + "); the word itself is required, and " + bt + "status" + bt + " on its own prints this list.\n\n" +
			detailsSpan + " adds the enrichment lines to whichever view is being printed: worker node, CPU and memory use against allocation, the image digest, and the objects the workload references (secrets, config maps, volume claims, mounts) on the container side; app version, java version, the configuration file the report was read from, and JVM heap use on the application side. The one sampling query it needs (" + bt + "kubectl top" + bt + ", " + bt + "docker stats" + bt + "), and the four extra actuator calls and the JVM start the script makes for its half, are why those lines are opt-in: on kubernetes it also needs a metrics API in the cluster, and reports a note instead of the lines when there is none.\n\n" +
			watchSpan + " re-renders the report every 5s until interrupted, and keeps the previous report on screen while the next one is collected. " + outputSpan + " " + bt + "json" + bt + " emits one machine-readable document per run instead of the tables, carrying every fact either view collected under " + bt + "schemaVersion" + bt + " 2 (a podman instance's " + bt + "restarts" + bt + " is left out when systemd did not report it). " +
			"Collection can take a while -- the application views run the status script in every instance, up to four at a time, and the script makes three actuator calls, or seven under " + detailsSpan + " -- so a spinner on stderr names the step being waited on whenever stderr is a terminal, and " + verboseSpan + " replaces it with one durable line per step carrying how long that step took, which is how a slow environment is diagnosed. Neither ever reaches stdout, and neither appears under " + watchSpan + ". " +
			allSpan + " ignores the instance names in " + bt + "env.yaml" + bt + " and reports every connector instance it can find by any of three keys together: the label " + bt + allLabel + bt + " the tool stamped at deploy, a part of the name (" + bt + allNameStem + bt + ") and the image's own name (" + bt + statusreport.ImageMatch + bt + ", last path element, no tag or digest) -- across every namespace on kubernetes (when listing every namespace is refused it warns and looks in the namespace of " + bt + "env.yaml" + bt + "), and every container, running or not, on docker/podman. It only reads: every action stays by name.\n\n" +
			"For the application views, " + bt + installFlagName + bt + " installs the status script without asking where it is missing; without it, a declined install prompt just skips the instances that lack it. " +
			bt + rawFlagName + bt + " prints each instance's health document in full, as the instance answered it, which is what shows a connection the report cannot place. " +
			bt + podFlagName + bt + " and " + bt + containerFlagName + bt + " (both repeatable) narrow which instances are reported; " + bt + namespaceFlagName + bt + " overrides the kubernetes namespace and " + bt + managementPortFlagName + bt + " the actuator port; " + bt + userFlagName + bt + " names the read-only actuator account the script authenticates as, for an instance whose config does not carry the reserved " + bt + spec.StatusUserName + bt + " account. " + platformResolutionPointer,
		Targets: []cliTarget{
			{
				Name: statusTargetContainer, Aliases: []string{"cnt"},
				Summary: "Report what the engine knows: state, restarts, age and image per instance",
				Example: "solmq-conn-util status container --platform kubernetes -e env.yaml",
			},
			{
				Name: statusTargetApplication, Aliases: []string{"app"},
				Summary: "Report what the connector knows: leader-election state, health and workflows",
				Example: "solmq-conn-util status application -e env.yaml",
			},
			{
				Name:    statusTargetAll,
				Summary: "Report both halves: the container table, then the application block per instance",
				Example: "solmq-conn-util status all -d",
			},
		},
	},
	{
		Name: "logs", Args: "[" + followFlagName + "] [" + previousFlagName + "] [" + tailFlagName + " N] [" + sinceFlagName + " d] [" + timestampsFlagName + "] " + platformArgBracket + " [-e env.yaml] [" + podFlagName + " name|index] [" + containerFlagName + " name|index] [" + namespaceFlagName + " ns]",
		Flags:  []string{followFlagName, previousFlagName, tailFlagName, sinceFlagName, timestampsFlagName, platformFlagName, "-e", podFlagName, containerFlagName, namespaceFlagName},
		PosArg: posNone, Aliases: []string{"lg"},
		Synopsis:   "logs [flags]",
		Summary:    "Print one instance log, where status says what but not why",
		Example:    "solmq-conn-util logs " + tailFlagName + " 100 -e env.yaml",
		TreeSuffix: bt + "[" + followFlagName + "]" + bt + " " + bt + "[" + previousFlagName + "]" + bt + " " + bt + platformArgBracket + bt,
		Detail: "Prints what one connector instance of the resolved platform has written, read through the same read-only " + bt + "kubectl" + bt + "/" + bt + "docker" + bt + "/" + bt + "podman" + bt + " path " + bt + "status" + bt + " uses -- the same program from the section's " + clientKeysText + " and the same preflight, which on kubernetes asks for no permission up front (the read itself reports a refusal) -- and discovering the same instances from " + bt + "env.yaml" + bt + ", so the two verbs can never disagree about which ones they mean. " +
			"It is the answer to the question " + bt + "status" + bt + " leaves open: that view reports a restart count and an exit code, and this one reports the lines that preceded them.\n\n" +
			"One instance is read per run. When discovery finds several and none was named, nothing is read: the matching instances are listed on stdout as commands that can be pasted back verbatim, carrying the flags already typed, and the run exits 2 (a " + bt + "[fail]" + bt + " line on stderr says so). " +
			bt + podFlagName + bt + " and " + bt + containerFlagName + bt + " name the instance, and each may be given once -- a second is refused rather than silently losing the first. " +
			"Either accepts an **index** as well as a name: " + bt + podFlagName + " 0" + bt + " is the first instance in the listed order, which is alphabetical by name and the same order " + bt + "status" + bt + " prints. A name always wins, so an instance genuinely called " + bt + "0" + bt + " is still reachable by name.\n\n" +
			previousSpan + " is the pairing that matters most -- it reads what the previous container printed before it died, which is the only place a crash loop explains itself; kubernetes keeps that log, docker and podman do not, so it is refused there rather than quietly ignored. " +
			followSpan + " keeps the log open and prints new lines until interrupted (Ctrl-C, which is a clean exit, not a failure). " +
			tailSpan + " limits how far back the read starts to the last N lines (leaving it out reads the whole log), " + sinceSpan + " limits it by age, and " + timestampsSpan + " prefixes each line with the time the platform recorded.\n\n" +
			bt + namespaceFlagName + bt + " overrides the kubernetes namespace, the same as status. " +
			"The log itself goes to stdout and everything else to stderr, so " + bt + "logs > app.log" + bt + " captures the log and nothing but. " + platformResolutionPointer,
	},
	{
		Name: "cli", Args: platformArgBracket + " [-e env.yaml] [" + podFlagName + " name|index] [" + containerFlagName + " name|index] [" + namespaceFlagName + " ns] [-- command ...]",
		Flags:      []string{platformFlagName, "-e", podFlagName, containerFlagName, namespaceFlagName},
		PosArg:     posNone,
		Synopsis:   "cli [flags] [-- command ...]",
		Summary:    "Open a shell inside one instance, or run one command in it",
		Example:    "solmq-conn-util cli -e env.yaml",
		TreeSuffix: bt + "[-- command ...]" + bt + " " + bt + platformArgBracket + bt,
		Detail: "Opens an interactive shell inside one connector instance of the resolved platform, reached through the same read-only " + bt + "kubectl" + bt + "/" + bt + "docker" + bt + "/" + bt + "podman" + bt + " path " + bt + "status" + bt + " and " + bt + "logs" + bt + " use -- the same program from the section's " + clientKeysText + ", the same preflight (on kubernetes it asks for no permission up front: the exec itself reports a refusal), and the same instance discovery from " + bt + "env.yaml" + bt + ", so the three verbs can never disagree about which instance they mean. " +
			"It is where the questions " + bt + "status" + bt + " and " + bt + "logs" + bt + " cannot answer get settled: whether the truststore really mounted, what is actually in " + bt + "/app/external/libs" + bt + ", which " + bt + "application.yml" + bt + " the process is running. " + platformResolutionPointer + "\n\n" +
			"Everything after " + bt + "--" + bt + " is run in the instance instead of a shell, non-interactively, which is the form for a script -- an interactive run with no terminal on stdin is refused with that as the next step rather than opening a session nobody can type into. " +
			"The shell is " + bt + "sh" + bt + ": the connector image is Alpine, so its userland is busybox and there is no " + bt + "bash" + bt + " to ask for.\n\n" +
			"One instance is reached per run. When discovery finds several and none was named, nothing is opened: the matching instances are listed on stdout as commands that can be pasted back verbatim, carrying the flags already typed, and the run exits 2 (a " + bt + "[fail]" + bt + " line on stderr says so). " +
			bt + podFlagName + bt + " and " + bt + containerFlagName + bt + " name the instance, each may be given once, and either accepts an **index** as well as a name -- " + bt + podFlagName + " 0" + bt + " is the first instance in the listed order, alphabetical by name and the same order " + bt + "status" + bt + " prints. A name always wins. " +
			"On kubernetes the container is always named explicitly (" + bt + "-c " + spec.ConnectorContainerName + bt + "), so a pod carrying a sidecar cannot be entered by mistake; a pod with no such container is refused by the platform rather than guessed at.\n\n" +
			"Every token of a " + bt + "--" + bt + " command is held to the same safe charset as every other value that reaches an argv, because " + bt + "cli" + bt + " runs an argv and never a shell line: a pipe, a redirect or a glob has to be written inside the session instead. " +
			"**Exit status** is the one place " + bt + "cli" + bt + " leaves the usual contract: once the session or command is running, whatever it exited with is passed straight back. The engines give no way to be more precise -- " + bt + "kubectl exec" + bt + " reports an unreachable pod and a command that exited non-zero with the same status -- so a non-zero " + bt + "cli" + bt + " exit means one of the two, and the message the engine printed on stderr is what says which.",
	},
	{
		Name: "version", Args: "", Flags: nil, PosArg: posNone, Aliases: []string{"ver"},
		Synopsis: "version",
		Summary:  "Print the utility name, version, Go version and OS/arch",
		Example:  "solmq-conn-util version",
		Detail:   "Prints solmq-conn-util's own version (stamped in at build time), the Go version it was built with, and its OS/arch (" + bt + "GOOS" + bt + "/" + bt + "GOARCH" + bt + ") -- for bug reports and to confirm which build is installed -- on one line, followed by a short notice that this is not a supported Solace product: it was created by Solace Professional Services and is supported only by them. The first line is unchanged by the notice, so a script can still read the version off it. Takes no flags.",
	},
	{
		Name: "validate", Args: "[-e env.yaml]", Flags: []string{"-e"}, PosArg: posNone, Aliases: []string{"vld"},
		Synopsis: "validate [flags]",
		Summary:  "Lint the whole env.yaml + workflows", Example: "solmq-conn-util validate -e env.yaml",
		Detail: "Runs every check across the whole " + bt + "env.yaml" + bt + " (including any " + bt + "kubernetes:" + bt + "/" + bt + "docker:" + bt + "/" + bt + "podman:" + bt + " sections) and its workflows, printing one row per check on stdout (" + bt + "env.yaml" + bt + ", " + bt + "workflows" + bt + ", " + bt + "docker host" + bt + ", " + bt + "podman host" + bt + "; tagged " + bt + "[ ok ]" + bt + ", " + bt + "[warn]" + bt + ", " + bt + "[fail]" + bt + " or " + bt + "[skip]" + bt + ") and a closing summary. Exits 2 if " + bt + "env.yaml" + bt + " or its workflows have any error, and 1 if only a docker or podman host check fails. Use it as a linter.\n\n" +
			"It reports every error " + bt + "generate" + bt + " and " + bt + "deploy" + bt + " would stop at before they reach a platform: once the spec itself validates, it reads each TLS store a present platform loads and opens each existing PKCS12 with its password, builds each created one in memory and discards it, holds them, the generated files and the kubernetes config Secret to each platform's size limit, and checks docker's bind-mount sources on this host. An unset " + bt + "-env" + bt + " variable is a warning. Logins, the image, and the cluster or engine itself are left to " + bt + "deploy" + bt + ".",
	},
	{
		Name: "examples", Args: "[dir] [-f]", Flags: []string{"-f"}, TreeSuffix: bt + "[dir]" + bt, PosArg: posDir, Aliases: []string{"eg"},
		Synopsis: "examples [dir] [flags]",
		Summary:  "Write a starter env.yaml + workflows", Example: "solmq-conn-util examples ./myconfig",
		Detail: "Writes a starter " + bt + "env.yaml" + bt + " plus workflow files into " + bt + "dir" + bt + " (default: the current directory). Use " + bt + "-f" + bt + " to overwrite existing files.",
	},
	{
		Name: "download", Args: "[dir] [-e env.yaml] [" + urlFlagName + " u] [" + versionFlagName + " v] [" + omitLibFileFlagName + " file] [" + includeProvidedFlagName + "] [-f]",
		Flags: []string{"-e", urlFlagName, versionFlagName, omitLibFileFlagName, includeProvidedFlagName, "-f"}, PosArg: posDir, Aliases: []string{"dl"},
		Synopsis: "download jar <mq|syslog> [dir] [flags]",
		Blurb:    "Download IBM MQ or syslog encoder jars and their dependencies",
		Detail: "Downloads a fixed set of jars and their dependencies into a directory. All three words -- " +
			bt + "download" + bt + ", then " + bt + "jar" + bt + ", then " + bt + libs.SetMQ + bt + " or " + bt + libs.SetSyslog + bt + " -- are required; a missing or unknown word is a loud error listing the valid words. " +
			bt + libs.SetMQ + bt + " seeds from the IBM MQ client jar; " + bt + libs.SetSyslog + bt + " seeds from the logstash syslog encoder jar. " +
			"The " + bt + libs.SetMQ + bt + " seed is the Jakarta build of the client, and there is no flag to change it: the connector image is a Jakarta stack, so the javax build could only ever produce a classpath that fails at run time.\n\n" +
			bt + "-e" + bt + " is read for one thing only: the " + bt + "image" + bt + " block, whose release picks the built-in jar list the command omits against and the syslog encoder line, and lets it say when no built-in list describes the image being deployed. It reads no credentials, no platform and no workflows, and a missing env.yaml is not an error -- download is the verb you run before you have a deployment.\n\n" +
			"The seed artifact resolves to its latest stable release, or to the exact release named by " + versionSpan + " when given; an empty value means latest stable, the same as leaving the flag off. The " + bt + libs.SetSyslog + bt + " encoder is the exception: it has to match the connector's Jackson generation, so with no " + versionSpan + " a 2.x connector (Jackson 2) gets the newest 8.x and a 3.x connector, or none named in env.yaml, the newest release -- the report's " + bt + "seed:" + bt + " line says which and why. Every dependency version instead comes from the Maven POM chain of the resolved seed release. " +
			urlSpan + " (repeatable) overrides all of that: when given, exactly those URLs are downloaded and no Maven resolution happens.\n\n" +
			"By default, an artifact resolved through Maven is omitted when the connector image already ships that jar, matched by artifact base name, at a version equal to or newer than the one resolved here; every omission is reported, never silent. The seed artifact -- the jar the command was run to fetch in the first place -- is never a candidate for omission no matter what the omit file says about it, so the command stays useful against an older image that lacks it entirely, and a stale or hostile omit file can never cause the one jar that matters to be skipped. " +
			omitLibFileSpan + " replaces the built-in jar list (captured from the connector image, the one whose release range holds the deployed release) with one captured from a different image, so the comparison runs against that image instead; it replaces the built-in list completely rather than merging with it, so an omit file containing nothing omits nothing. " +
			includeProvidedSpan + " disables omission entirely and downloads the whole closure regardless of what the image already has. " +
			"Omission never applies to an explicit " + urlSpan + ": the operator named that URL directly, so it is always downloaded verbatim and never second-guessed.\n\n" +
			"Matching is by jar artifact base name plus version, since a jar filename carries no groupId. The version comparison still tells the Jackson generations apart: a 9.x encoder's Jackson 3 (" + bt + "tools.jackson.core" + bt + ") downloads even against a 2.x image's Jackson 2 under the same jar names, because its 3.x versions compare higher.\n\n" +
			"The destination is the trailing " + bt + "[dir]" + bt + " positional (default " + bt + "./libs" + bt + "). " +
			"Every jar is checked against the sha1 digest the repository publishes beside it before it is written, catching a truncated or corrupted transfer; that is integrity, not authenticity -- it is not proof against a compromised repository. https is still required on the initial URL and on every redirect hop. An existing file is skipped unless " + bt + "-f" + bt + " is given, exactly like " + bt + "examples" + bt + ".",
		Targets: []cliTarget{
			{
				Name: "jar", Summary: "Download a set of jars and their dependencies into a directory", Example: "solmq-conn-util download jar " + libs.SetMQ + " ./libs",
				Sets: []cliTarget{
					{Name: libs.SetMQ, Summary: "Download the IBM MQ client jar and its dependencies", Example: "solmq-conn-util download jar " + libs.SetMQ + " ./libs"},
					{Name: libs.SetSyslog, Summary: "Download the logstash syslog encoder jar and its dependencies", Example: "solmq-conn-util download jar " + libs.SetSyslog + " ./libs"},
				},
			},
		},
	},
	{
		Name: "auto-complete", Args: "", Flags: nil, PosArg: posNone,
		Synopsis: "auto-complete <bash|zsh|fish|powershell>",
		Blurb:    "Print a shell completion script",
		Detail:   "Prints a completion script for the named shell on stdout, for you to source or drop into the shell's completion directory (see the per-shell examples below). The script is rendered from the same command model as this help, so the completion a binary prints always matches the verbs that binary accepts.",
		Targets: []cliTarget{
			{Name: "bash", Summary: "Print the bash completion script", Example: "solmq-conn-util auto-complete bash > /etc/bash_completion.d/solmq-conn-util"},
			{Name: "zsh", Summary: "Print the zsh completion script", Example: "solmq-conn-util auto-complete zsh > ~/.zsh/completions/_solmq-conn-util"},
			{Name: "fish", Summary: "Print the fish completion script", Example: "solmq-conn-util auto-complete fish > ~/.config/fish/completions/solmq-conn-util.fish"},
			{Name: "powershell", Summary: "Print the PowerShell completion script", Example: "solmq-conn-util auto-complete powershell > solmq-conn-util-completion.ps1"},
		},
	},
	{
		Name: "help", Args: "[verb]", Flags: nil, TreeSuffix: "(" + bt + "-h" + bt + ", " + bt + "--help" + bt + ")", PosArg: posNone,
		Synopsis: "help [verb]",
		Summary:  "Print this summary, or the help page of one verb",
		Example:  "solmq-conn-util help status",
		Detail:   "Prints the command summary (same as " + bt + "-h" + bt + " / " + bt + "--help" + bt + "). With a verb name, prints that verb's own page -- its arguments, flags, and examples -- exactly like " + bt + "<verb> -h" + bt + ". Requested help goes to stdout and exits 0; the same pages printed after a usage mistake go to stderr with exit 2.",
	},
}

// verbBlurb is the one-line description the completion scripts show for a verb:
// Blurb where the verb fans out into targets (those carry no Summary of their
// own), Summary for a leaf. Kept as a lookup rather than a duplicated field so
// there is exactly one description string per verb to keep current.
func verbBlurb(v cliVerb) string {
	if v.Blurb != "" {
		return v.Blurb
	}
	return v.Summary
}

// flagSpan renders one flag as backtick-quoted markdown code spans: "`-e`,
// `--env`" for a short+long pair, or just "`--platform`" when the flag has
// no short alias (Short == Long).
func flagSpan(f cliFlag) string {
	if f.Short == f.Long {
		return bt + f.Long + bt
	}
	return bt + f.Short + bt + ", " + bt + f.Long + bt
}

// flagsLine renders the "Flags: ..." line for a verb's detail block ("" if none).
func flagsLine(v cliVerb) string {
	if len(v.Flags) == 0 {
		return ""
	}
	parts := make([]string, 0, len(v.Flags))
	for _, sh := range v.Flags {
		for _, f := range cliFlags {
			if f.key() == sh {
				parts = append(parts, flagSpan(f))
			}
		}
	}
	return "Flags: " + strings.Join(parts, "; ") + "."
}

// invocation builds "solmq-conn-util <verb> [words...] [args]", skipping any
// empty word -- invocation(v, "") (no target) and invocation(v, tg.Name,
// s.Name) (download/jar's three-level form) share the same helper. Once a
// real word is given, TargetArgs stands in for Args when the verb sets one:
// status's target word is itself one of the choices Args spells out
// (statusTargetArgBracket), so appending Args after the word would re-append
// the placeholder the word already answered.
func invocation(v cliVerb, words ...string) string {
	s := "solmq-conn-util " + v.Name
	targeted := false
	for _, w := range words {
		if w != "" {
			s += " " + w
			targeted = true
		}
	}
	args := v.Args
	if targeted && v.TargetArgs != "" {
		args = v.TargetArgs
	}
	if args != "" {
		s += " " + args
	}
	return s
}

// targetSuffix renders one target's own arrow suffix when it fans out into
// Sets (download/jar's mq | syslog), so a third command level shows in the
// command tree the same way a verb's Targets do -- "" when tg has none.
func targetSuffix(tg cliTarget) string {
	if len(tg.Sets) == 0 {
		return ""
	}
	names := make([]string, 0, len(tg.Sets))
	for _, s := range tg.Sets {
		names = append(names, bt+s.Name+bt)
	}
	return " -> " + strings.Join(names, " | ")
}

// tableCell escapes a markdown table's column delimiter so a literal "|" in
// rendered text (--platform's enumerated kubernetes|docker|podman value) does
// not fracture the row into extra columns.
func tableCell(s string) string {
	return strings.ReplaceAll(s, "|", `\|`)
}

// renderCommandsDoc produces docs/commands.md from the model. Deterministic and
// byte-stable so TestCommandsDocInSync can gate the committed file against it.
func renderCommandsDoc() string {
	var l []string
	add := func(s string) { l = append(l, s) }

	add("# solmq-conn-util command reference")
	add("")
	add("<!-- GENERATED -- do not edit by hand.")
	add("Source of truth: cmd/solmq-conn-util/commands.go (the cliSpec model).")
	add("Regenerate: go test ./cmd/solmq-conn-util -run TestCommandsDocInSync -update")
	add("TestCommandsDocInSync fails the build if this file drifts from the model. -->")
	add("")
	for _, ln := range supportNotice.Lines() {
		add(ln)
	}
	add("")
	add("The full " + bt + "solmq-conn-util" + bt + " command tree. The first argument is a **verb**.")
	add(bt + "generate" + bt + " takes an optional second argument, " + bt + "config" + bt + ", to render")
	add(bt + "application.yml" + bt + " instead of a platform's artifacts.")
	if f, ok := abbrevFlagByShort(platformFlagName); ok {
		add(f.AppliesTo + " all accept")
		add(bt + platformFlagName + bt + " to pick a **platform**")
	}
	add("(" + bt + "kubernetes" + bt + ", " + bt + "docker" + bt + ", or " + bt + "podman" + bt + ") instead of resolving it from")
	add(bt + "env.yaml" + bt + ". Every short spelling in here is also listed on its own, keyed")
	add("by the abbreviation, in [abbreviation.md](abbreviation.md). Generated from the")
	add("command model in")
	add("[" + bt + "cmd/solmq-conn-util/commands.go" + bt + "](../cmd/solmq-conn-util/commands.go); see")
	add("[DEVELOPMENT.md](DEVELOPMENT.md#testing) to regenerate.")
	add("")
	add("## Command tree")
	add("")
	for _, v := range cliVerbs {
		suffix := ""
		switch {
		case v.TreeSuffix != "":
			// TreeSuffix wins over an auto-rendered Targets arrow: generate needs
			// both (a completable "config" target and a hand-written flag sketch).
			suffix = " " + v.TreeSuffix
		case len(v.Targets) > 0:
			names := make([]string, 0, len(v.Targets))
			for _, tg := range v.Targets {
				names = append(names, bt+tg.Name+bt+targetSuffix(tg))
			}
			suffix = " -> " + strings.Join(names, " | ")
		}
		alias := ""
		if len(v.Aliases) > 0 {
			aliasSpans := make([]string, 0, len(v.Aliases))
			for _, a := range v.Aliases {
				aliasSpans = append(aliasSpans, bt+a+bt)
			}
			alias = " (" + strings.Join(aliasSpans, ", ") + ")"
		}
		add("- " + bt + v.Name + bt + alias + suffix)
	}
	add("")
	add("## All commands")
	add("")
	add("| Command | Summary |")
	add("|---------|---------|")
	for _, v := range cliVerbs {
		for _, tg := range v.Targets {
			if len(tg.Sets) == 0 {
				add("| " + bt + tableCell(invocation(v, tg.Name)) + bt + " | " + tg.Summary + " |")
				continue
			}
			for _, s := range tg.Sets {
				add("| " + bt + tableCell(invocation(v, tg.Name, s.Name)) + bt + " | " + s.Summary + " |")
			}
		}
		if v.Summary != "" {
			add("| " + bt + tableCell(invocation(v, "")) + bt + " | " + v.Summary + " |")
		}
	}
	add("")
	add("## Flags")
	add("")
	add("| Flag | Applies to | Meaning |")
	add("|------|-----------|---------|")
	for _, f := range cliFlags {
		add("| " + flagSpan(f) + " | " + f.AppliesTo + " | " + f.Meaning + " |")
	}
	add("")
	add("Flags may appear before, after, or between the positional arguments.")
	add("")
	add("## Platform resolution")
	add("")
	add(platformResolutionDetail)
	add("")
	add("## What each command reads from env.yaml")
	add("")
	add(envReadsDetail)
	add("")
	add("## Exit codes")
	add("")
	add("| Code | Meaning |")
	add("|------|---------|")
	add("| " + bt + "0" + bt + " | success |")
	add("| " + bt + "1" + bt + " | processing error: something ran and failed, or the live system refused it (a preflight, a host check, a deploy command that failed), a " + bt + "[fail]" + bt + " row in " + bt + "status" + bt + " or a " + bt + "validate" + bt + " host check, or a question that needs an answer when there is no terminal |")
	add("| " + bt + "2" + bt + " | usage error: refused before acting because of what it was given -- the command line, " + bt + "env.yaml" + bt + ", the files and variables it names, or the platform selected (including every " + bt + "validate" + bt + " error in " + bt + "env.yaml" + bt + " or its workflows, an extra word the verb does not take, and several instances matching with none named) |")
	add("| _other_ | " + bt + "cli" + bt + " only: once a session or command is running inside the instance, its own exit status is passed straight back. Anything that fails before that still uses the three codes above |")
	add("")
	add("## Output")
	add("")
	add(outputDetail)
	add("")
	add("## Command details")
	add("")
	for _, v := range cliVerbs {
		add("### " + v.Name)
		add("")
		if len(v.Aliases) > 0 {
			aliasSpans := make([]string, 0, len(v.Aliases))
			for _, a := range v.Aliases {
				aliasSpans = append(aliasSpans, bt+a+bt)
			}
			add("Alias: " + strings.Join(aliasSpans, ", ") + ".")
			add("")
		}
		// A Detail with topic-scoped paragraphs carries "\n\n" between them
		// (generate, deploy, remove, status, logs, cli, download); splitting
		// here keeps each one its own markdown paragraph instead of one wall
		// of text. A Detail with no "\n\n" renders exactly as before: one
		// paragraph.
		for _, p := range strings.Split(v.Detail, "\n\n") {
			add(p)
			add("")
		}
		if fl := flagsLine(v); fl != "" {
			add(fl)
			add("")
		}
		if v.Example != "" {
			add("```sh")
			add(v.Example)
			add("```")
			add("")
		}
		for _, tg := range v.Targets {
			if len(tg.Sets) == 0 {
				add("#### " + bt + invocation(v, tg.Name) + bt)
				add("")
				add(tg.Summary + ".")
				add("")
				add("```sh")
				add(tg.Example)
				add("```")
				add("")
				continue
			}
			for _, s := range tg.Sets {
				add("#### " + bt + invocation(v, tg.Name, s.Name) + bt)
				add("")
				add(s.Summary + ".")
				add("")
				add("```sh")
				add(s.Example)
				add("```")
				add("")
			}
		}
	}

	return strings.TrimRight(strings.Join(l, "\n"), "\n") + "\n"
}

// verbUsage renders one command's own help page from the model: description,
// invocation, target words, the command's flags with their terse Usage texts,
// and an example. This page is the routing target for `help <verb>`,
// `<verb> -h`, and the "run 'solmq-conn-util help <verb>'" hint after a
// usage error -- the detail deferred from the main summary lands here.
//
// Like the summary, it shows no aliases: the short spellings keep working but
// are documented only in docs/commands.md and the user guide.
func verbUsage(name string) string {
	for _, v := range cliVerbs {
		if v.Name != name {
			continue
		}
		var b strings.Builder
		b.WriteString(plainText(verbBlurb(v)) + "\n")
		b.WriteString("\nUsage:\n  solmq-conn-util " + v.Synopsis + "\n")

		if entries := targetEntries(v); len(entries) > 0 {
			b.WriteString("\nTargets:\n")
			writeAligned(&b, entries)
		}
		if entries := flagEntries(v); len(entries) > 0 {
			b.WriteString("\nFlags:\n")
			writeAligned(&b, entries)
		}
		if ex := verbExample(v); ex != "" {
			b.WriteString("\nExample:\n  " + ex + "\n")
		}
		return b.String()
	}
	return ""
}

// helpEntry is one aligned label/description pair on a help page.
type helpEntry struct{ label, desc string }

// helpPageWidth is the terminal width every help page fits in; a description
// longer than its column wraps with a hanging indent rather than running over.
const helpPageWidth = 100

// targetEntries flattens a verb's target words -- and their own further words
// (download jar mq) -- into help entries, canonical spellings only.
func targetEntries(v cliVerb) []helpEntry {
	var out []helpEntry
	for _, tg := range v.Targets {
		out = append(out, helpEntry{tg.Name, plainText(tg.Summary)})
		for _, st := range tg.Sets {
			out = append(out, helpEntry{tg.Name + " " + st.Name, plainText(st.Summary)})
		}
	}
	return out
}

// flagEntries renders the verb's flags in their modeled order: the offered
// spellings, a value placeholder for a flag that takes one, and the terse
// Usage text.
func flagEntries(v cliVerb) []helpEntry {
	byShort := make(map[string]cliFlag, len(cliFlags))
	for _, f := range cliFlags {
		byShort[f.key()] = f
	}
	var out []helpEntry
	for _, sh := range v.Flags {
		f, ok := byShort[sh]
		if !ok {
			continue // an unmodeled flag key; TestCompletionModelMetadataComplete catches it
		}
		label := strings.Join(flagOffered(f), ", ")
		switch f.Arg {
		case argFile:
			label += " <file>"
		case argName:
			label += " <value>"
		}
		out = append(out, helpEntry{label, f.Usage})
	}
	return out
}

// writeAligned prints entries as two columns: labels padded to the widest, and
// descriptions wrapped at helpPageWidth with a hanging indent, so a long Usage
// text folds under itself rather than past the edge of the terminal.
func writeAligned(b *strings.Builder, entries []helpEntry) {
	width := 0
	for _, e := range entries {
		if len(e.label) > width {
			width = len(e.label)
		}
	}
	indent := "  " + strings.Repeat(" ", width) + "  "
	for _, e := range entries {
		lines := wrapText(e.desc, helpPageWidth-len(indent))
		b.WriteString("  " + pad(e.label, width) + "  " + lines[0] + "\n")
		for _, more := range lines[1:] {
			b.WriteString(indent + more + "\n")
		}
	}
}

// wrapText breaks text on spaces into lines of at most width characters; a
// single word longer than width gets a line of its own rather than being cut.
// Always returns at least one line, so a caller can print lines[0] unguarded.
func wrapText(text string, width int) []string {
	words := strings.Fields(text)
	if len(words) == 0 {
		return []string{""}
	}
	lines := []string{words[0]}
	for _, w := range words[1:] {
		last := lines[len(lines)-1]
		if len(last)+1+len(w) <= width {
			lines[len(lines)-1] = last + " " + w
		} else {
			lines = append(lines, w)
		}
	}
	return lines
}

// verbExample is the example a help page shows: the verb's own, or its first
// target's when the verb-level invocation is not the interesting one
// (download's example lives on its jar target).
func verbExample(v cliVerb) string {
	if v.Example != "" {
		return v.Example
	}
	for _, tg := range v.Targets {
		if tg.Example != "" {
			return tg.Example
		}
	}
	return ""
}

// resolveTarget returns name's canonical target word for verb if name is a
// modeled alias, otherwise name unchanged (already canonical, or unknown --
// either way the caller's own switch decides that). Model-driven for the same
// reason resolveVerb is: an alias added to cliVerbs is accepted everywhere
// without a second table to keep in step.
func resolveTarget(verb, name string) string {
	if set, ok := targetAbbrev[verb]; ok {
		if canon, ok := set.Expand(name); ok {
			return canon
		}
	}
	return name
}

// targetAbbrev holds one abbreviation set per verb that models targets, keyed by
// the verb's name and built from each cliTarget's Name and Aliases.
var targetAbbrev = newTargetAbbrev()

func newTargetAbbrev() map[string]*abbrev.Set {
	m := make(map[string]*abbrev.Set)
	for _, v := range cliVerbs {
		if len(v.Targets) == 0 {
			continue
		}
		entries := make([]abbrev.Entry, 0, len(v.Targets))
		for _, tg := range v.Targets {
			entries = append(entries, abbrev.Entry{Canonical: tg.Name, Short: tg.Aliases})
		}
		m[v.Name] = abbrev.New(v.Name+" target", entries)
	}
	return m
}

// usageText is the in-binary help summary: one line per command, description
// from the model, nothing else -- everything more belongs to the command's own
// page (`help <verb>` / `<verb> -h`), which is where the old page's
// 30-line flag table and full argument forms went. Rendered from cliVerbs so
// it cannot drift, kept narrow enough never to wrap in a 100-column terminal
// (TestCommandsModelMatchesUsage gates the width), and deliberately free of
// aliases: the short spellings keep working but are documented only in
// docs/commands.md and the user guide.
func usageText() string {
	width := 0
	for _, v := range cliVerbs {
		if len(v.Name) > width {
			width = len(v.Name)
		}
	}
	var b strings.Builder
	b.WriteString("solmq-conn-util -- generate, deploy, and check the Solace PubSub+ Connector for IBM MQ\n")
	b.WriteString("\nUsage:\n  solmq-conn-util <verb> [arguments] [flags]\n")
	b.WriteString("\nCommands:\n")
	for _, v := range cliVerbs {
		b.WriteString("  " + pad(v.Name, width) + "  " + plainText(verbBlurb(v)) + "\n")
	}
	b.WriteString("\nRun 'solmq-conn-util help <verb>' (or '<verb> -h') for its arguments, flags, and examples.\n")
	return b.String()
}

// pad right-pads s with spaces to width, the alignment every help column uses.
func pad(s string, width int) string {
	for len(s) < width {
		s += " "
	}
	return s
}
