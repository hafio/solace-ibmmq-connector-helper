# solmq-conn-util fish completion -- GENERATED, do not edit by hand.
#
# Rendered from the command model in cmd/solmq-conn-util/commands.go by
# `solmq-conn-util auto-complete fish`, so it matches the binary that printed it.
# Re-run that command after upgrading solmq-conn-util.
#
# Install:
#   fish autoloads this path, so writing the file is the whole install --
#   no rc edit, and new shells pick it up:
#   mkdir -p ~/.config/fish/completions
#   solmq-conn-util auto-complete fish > ~/.config/fish/completions/solmq-conn-util.fish
#   
#   This session only, without installing anything:
#   solmq-conn-util auto-complete fish | source
#
# No bare filename completion: every position below opts back in explicitly.
complete -c solmq-conn-util -f

# Verbs, offered only while no verb has been given yet. Aliases are
# deliberately absent here -- the TAB menu for word 1 keeps showing only
# canonical verbs.
complete -c solmq-conn-util -n '__fish_use_subcommand' -a 'generate' -d 'Render application.yml, or the deploy artifacts for the resolved platform'
complete -c solmq-conn-util -n '__fish_use_subcommand' -a 'deploy' -d 'Generate for a platform, then apply it'
complete -c solmq-conn-util -n '__fish_use_subcommand' -a 'remove' -d 'Tear down what deploy created for a platform'
complete -c solmq-conn-util -n '__fish_use_subcommand' -a 'start' -d 'Start the instance deploy created, as it stands'
complete -c solmq-conn-util -n '__fish_use_subcommand' -a 'stop' -d 'Stop the instance deploy created, keeping it to start again'
complete -c solmq-conn-util -n '__fish_use_subcommand' -a 'restart' -d 'Restart the instance, so it reloads its config and TLS stores'
complete -c solmq-conn-util -n '__fish_use_subcommand' -a 'status' -d 'Report each instance: container (engine), application (connector), or all'
complete -c solmq-conn-util -n '__fish_use_subcommand' -a 'logs' -d 'Print one instance log, where status says what but not why'
complete -c solmq-conn-util -n '__fish_use_subcommand' -a 'cli' -d 'Open a shell inside one instance, or run one command in it'
complete -c solmq-conn-util -n '__fish_use_subcommand' -a 'version' -d 'Print the utility name, version, Go version and OS/arch'
complete -c solmq-conn-util -n '__fish_use_subcommand' -a 'validate' -d 'Lint the whole env.yaml + workflows'
complete -c solmq-conn-util -n '__fish_use_subcommand' -a 'examples' -d 'Write a starter env.yaml + workflows'
complete -c solmq-conn-util -n '__fish_use_subcommand' -a 'download' -d 'Download IBM MQ or syslog encoder jars and their dependencies'
complete -c solmq-conn-util -n '__fish_use_subcommand' -a 'auto-complete' -d 'Print a shell completion script'
complete -c solmq-conn-util -n '__fish_use_subcommand' -a 'help' -d 'Print this summary, or the help page of one verb'
complete -c solmq-conn-util -n '__fish_use_subcommand' -s h -l help -d 'Print the usage summary'

# Targets, offered once their verb (or an alias of it) is seen and until one
# is chosen.
complete -c solmq-conn-util -n '__fish_seen_subcommand_from generate gen; and not __fish_seen_subcommand_from config cfg' -a 'config' -d 'Emit application.yml'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts; and not __fish_seen_subcommand_from container cnt application app all' -a 'container' -d 'Report what the engine knows: state, restarts, age and image per instance'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts; and not __fish_seen_subcommand_from container cnt application app all' -a 'application' -d 'Report what the connector knows: leader-election state, health and workflows'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts; and not __fish_seen_subcommand_from container cnt application app all' -a 'all' -d 'Report both halves: the container table, then the application block per instance'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from download dl; and not __fish_seen_subcommand_from jar' -a 'jar' -d 'Download a set of jars and their dependencies into a directory'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from auto-complete; and not __fish_seen_subcommand_from bash zsh fish powershell' -a 'bash' -d 'Print the bash completion script'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from auto-complete; and not __fish_seen_subcommand_from bash zsh fish powershell' -a 'zsh' -d 'Print the zsh completion script'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from auto-complete; and not __fish_seen_subcommand_from bash zsh fish powershell' -a 'fish' -d 'Print the fish completion script'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from auto-complete; and not __fish_seen_subcommand_from bash zsh fish powershell' -a 'powershell' -d 'Print the PowerShell completion script'

# Sets, the third command level: a target's own further words, offered
# once the verb and that specific target are both seen and until one is
# chosen. Fish has no position counter of its own -- __fish_seen_subcommand_from
# matches anywhere on the command line -- so nesting this a level deeper
# than Targets above is just one more clause, not a special case.
complete -c solmq-conn-util -n '__fish_seen_subcommand_from download dl; and __fish_seen_subcommand_from jar; and not __fish_seen_subcommand_from mq syslog' -a 'mq' -d 'Download the IBM MQ client jar and its dependencies'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from download dl; and __fish_seen_subcommand_from jar; and not __fish_seen_subcommand_from mq syslog' -a 'syslog' -d 'Download the logstash syslog encoder jar and its dependencies'

# Positional arguments that are not targets or sets. A verb whose target
# itself fans out into sets only offers this once one of those sets has
# been seen too.
complete -c solmq-conn-util -n '__fish_seen_subcommand_from examples eg' -a '(__fish_complete_directories)' -d 'directory'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from download dl; and __fish_seen_subcommand_from jar; and __fish_seen_subcommand_from mq syslog' -a '(__fish_complete_directories)' -d 'directory'

# Flags, scoped to the verbs that accept them (recognizing any alias too).
# -r means the flag takes a value; -F completes a file for it.
# --allow-command takes a value but not a filename, so it gets -r without -F
# and offers nothing.
complete -c solmq-conn-util -n '__fish_seen_subcommand_from generate gen' -l platform -r -d 'the platform: kubernetes, docker, or podman (short: kube, dk, pm; default: resolved from env.yaml, or an interactive menu -- see [Platform resolution](commands.md#platform-resolution))'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from generate gen' -s e -l env -r -F -d 'config file, relative or absolute path (default: env.yaml)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from generate gen' -s o -l out -r -F -d 'write output to a file (default: stdout)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from deploy dp' -l no-prompt -d 'approve without asking anything -- what a script or CI job passes, since the prompts refuse to read a non-TTY rather than hang. On remove it covers both questions: the teardown confirmation, and whether to remove a namespace that turned out to be empty (with no terminal to ask it on, the namespace is kept with a warning and the remove still succeeds). On deploy it approves restarting or recreating a docker or podman service that is running and whose artifact or secrets changed; kubernetes deploy asks nothing, so the flag is refused there (exit 2). It cannot authorise more than that: a namespace holding anything this release does not own is never removed, with or without it'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from deploy dp' -l platform -r -d 'the platform: kubernetes, docker, or podman (short: kube, dk, pm; default: resolved from env.yaml, or an interactive menu -- see [Platform resolution](commands.md#platform-resolution))'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from deploy dp' -s e -l env -r -F -d 'config file, relative or absolute path (default: env.yaml)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from deploy dp' -l allow-command -r -d 'approve an extra command binary for a --command override; repeatable. The env.yaml cli keys take only docker, kubectl or oc'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from remove rm' -l no-prompt -d 'approve without asking anything -- what a script or CI job passes, since the prompts refuse to read a non-TTY rather than hang. On remove it covers both questions: the teardown confirmation, and whether to remove a namespace that turned out to be empty (with no terminal to ask it on, the namespace is kept with a warning and the remove still succeeds). On deploy it approves restarting or recreating a docker or podman service that is running and whose artifact or secrets changed; kubernetes deploy asks nothing, so the flag is refused there (exit 2). It cannot authorise more than that: a namespace holding anything this release does not own is never removed, with or without it'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from remove rm' -l platform -r -d 'the platform: kubernetes, docker, or podman (short: kube, dk, pm; default: resolved from env.yaml, or an interactive menu -- see [Platform resolution](commands.md#platform-resolution))'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from remove rm' -s e -l env -r -F -d 'config file, relative or absolute path (default: env.yaml)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from remove rm' -l allow-command -r -d 'approve an extra command binary for a --command override; repeatable. The env.yaml cli keys take only docker, kubectl or oc'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from start' -l platform -r -d 'the platform: kubernetes, docker, or podman (short: kube, dk, pm; default: resolved from env.yaml, or an interactive menu -- see [Platform resolution](commands.md#platform-resolution))'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from start' -s e -l env -r -F -d 'config file, relative or absolute path (default: env.yaml)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from start' -l allow-command -r -d 'approve an extra command binary for a --command override; repeatable. The env.yaml cli keys take only docker, kubectl or oc'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from stop' -l platform -r -d 'the platform: kubernetes, docker, or podman (short: kube, dk, pm; default: resolved from env.yaml, or an interactive menu -- see [Platform resolution](commands.md#platform-resolution))'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from stop' -s e -l env -r -F -d 'config file, relative or absolute path (default: env.yaml)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from stop' -l allow-command -r -d 'approve an extra command binary for a --command override; repeatable. The env.yaml cli keys take only docker, kubectl or oc'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from restart' -l platform -r -d 'the platform: kubernetes, docker, or podman (short: kube, dk, pm; default: resolved from env.yaml, or an interactive menu -- see [Platform resolution](commands.md#platform-resolution))'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from restart' -s e -l env -r -F -d 'config file, relative or absolute path (default: env.yaml)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from restart' -l allow-command -r -d 'approve an extra command binary for a --command override; repeatable. The env.yaml cli keys take only docker, kubectl or oc'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -s d -l details -d 'add the enrichment lines each view can report: worker node, CPU/memory use against allocation, image digest and referenced components; app version, java version, config path and heap'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -s w -l watch -d 're-render the report every 5s until interrupted (Ctrl-C)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -s v -l verbose -d 'print one line per collection step, naming the call and how long it took, instead of the spinner a terminal gets by default. Both go to stderr, never to stdout, so the report stays byte-identical either way; the step lines are printed whether or not stderr is a terminal, which is what makes 2>steps.log useful for finding which call is slow. Nothing is printed under --watch'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -l all -d 'reach every connector instance found by image name (solace-pubsub-connector-ibmmq) instead of the ones env.yaml describes -- every namespace on kubernetes, every container on docker/podman; cannot be combined with --pod/--container'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -l output -r -d 'output format: table (default) or json, one machine-readable document per run; json cannot be combined with --watch'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -l install -d 'install the status script on every instance without prompting'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -l raw -d 'print the health document of each instance in full, as the instance answered it, under its application block; with --output json it is the healthDocument object'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -l platform -r -d 'the platform: kubernetes, docker, or podman (short: kube, dk, pm; default: resolved from env.yaml, or an interactive menu -- see [Platform resolution](commands.md#platform-resolution))'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -s e -l env -r -F -d 'config file, relative or absolute path (default: env.yaml)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -l pod -r -d 'the kubernetes pod to reach, by name or by index into the listed order (alphabetical, the order status prints); a name always wins over the index reading. Repeatable on status; on logs and cli, which reach one instance, it may be given once. Default: every running pod on status, and on logs/cli the matching instances are listed instead. No effect on docker/podman'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -l container -r -d 'the docker/podman container to reach, by name or by index into the listed order (alphabetical, the order status prints); a name always wins over the index reading. Repeatable on status; on logs and cli, which reach one instance, it may be given once. Default: every running container on status, and on logs/cli the one the section in env.yaml names. No effect on kubernetes'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -l namespace -r -d 'kubernetes namespace to query (default: the namespace of the deployment in env.yaml); no effect on docker/podman'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -l management-port -r -d 'actuator management port to reach inside each instance (default: the configured management port)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -l user -r -d 'actuator account the status script authenticates as (default solmq-status)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -l command -r -d 'override the platform CLI binary (kubectl/oc, docker, or podman) used to reach each instance, instead of the command line the section builds from its client keys (cli and its context keys); the override replaces that whole line'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from status sts' -l allow-command -r -d 'approve an extra command binary for a --command override; repeatable. The env.yaml cli keys take only docker, kubectl or oc'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from logs lg' -l follow -d 'keep the log open and print new lines as they arrive, until interrupted (Ctrl-C); reads one instance, so it cannot be combined with --all or --previous'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from logs lg' -l previous -d 'read the log of the previous container instead of the running one -- what a pod that is restarting printed before it died; kubernetes only, since neither docker nor podman keeps a prior run under the same name'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from logs lg' -l tail -r -d 'read only the last N lines, or all for the whole log (default: all)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from logs lg' -l since -r -d 'read only lines newer than this duration, spelled as a Go duration (30s, 10m, 2h)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from logs lg' -l timestamps -d 'prefix every line with the time the platform recorded for it'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from logs lg' -l platform -r -d 'the platform: kubernetes, docker, or podman (short: kube, dk, pm; default: resolved from env.yaml, or an interactive menu -- see [Platform resolution](commands.md#platform-resolution))'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from logs lg' -s e -l env -r -F -d 'config file, relative or absolute path (default: env.yaml)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from logs lg' -l pod -r -d 'the kubernetes pod to reach, by name or by index into the listed order (alphabetical, the order status prints); a name always wins over the index reading. Repeatable on status; on logs and cli, which reach one instance, it may be given once. Default: every running pod on status, and on logs/cli the matching instances are listed instead. No effect on docker/podman'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from logs lg' -l container -r -d 'the docker/podman container to reach, by name or by index into the listed order (alphabetical, the order status prints); a name always wins over the index reading. Repeatable on status; on logs and cli, which reach one instance, it may be given once. Default: every running container on status, and on logs/cli the one the section in env.yaml names. No effect on kubernetes'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from logs lg' -l namespace -r -d 'kubernetes namespace to query (default: the namespace of the deployment in env.yaml); no effect on docker/podman'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from logs lg' -l command -r -d 'override the platform CLI binary (kubectl/oc, docker, or podman) used to reach each instance, instead of the command line the section builds from its client keys (cli and its context keys); the override replaces that whole line'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from logs lg' -l allow-command -r -d 'approve an extra command binary for a --command override; repeatable. The env.yaml cli keys take only docker, kubectl or oc'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from cli' -l platform -r -d 'the platform: kubernetes, docker, or podman (short: kube, dk, pm; default: resolved from env.yaml, or an interactive menu -- see [Platform resolution](commands.md#platform-resolution))'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from cli' -s e -l env -r -F -d 'config file, relative or absolute path (default: env.yaml)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from cli' -l pod -r -d 'the kubernetes pod to reach, by name or by index into the listed order (alphabetical, the order status prints); a name always wins over the index reading. Repeatable on status; on logs and cli, which reach one instance, it may be given once. Default: every running pod on status, and on logs/cli the matching instances are listed instead. No effect on docker/podman'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from cli' -l container -r -d 'the docker/podman container to reach, by name or by index into the listed order (alphabetical, the order status prints); a name always wins over the index reading. Repeatable on status; on logs and cli, which reach one instance, it may be given once. Default: every running container on status, and on logs/cli the one the section in env.yaml names. No effect on kubernetes'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from cli' -l namespace -r -d 'kubernetes namespace to query (default: the namespace of the deployment in env.yaml); no effect on docker/podman'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from cli' -l command -r -d 'override the platform CLI binary (kubectl/oc, docker, or podman) used to reach each instance, instead of the command line the section builds from its client keys (cli and its context keys); the override replaces that whole line'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from cli' -l allow-command -r -d 'approve an extra command binary for a --command override; repeatable. The env.yaml cli keys take only docker, kubectl or oc'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from validate vld' -s e -l env -r -F -d 'config file, relative or absolute path (default: env.yaml)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from examples eg' -s f -l force -d 'overwrite existing files'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from download dl' -s e -l env -r -F -d 'config file, relative or absolute path (default: env.yaml)'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from download dl' -l url -r -d 'exact URL to download instead of Maven resolution; repeatable; when given, no resolution happens at all'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from download dl' -l version -r -d 'pin the seed release (the IBM MQ client jar, or the syslog encoder jar) instead of resolving it; empty means latest stable -- for the syslog encoder, the newest release that fits the Jackson generation the connector ships'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from download dl' -l omit-lib-file -r -F -d 'a jar list that replaces (never merges with) the built-in list the omission rule compares against; an empty file omits nothing'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from download dl' -l include-provided -d 'download the whole closure even where the connector image already provides a jar, instead of omitting it'
complete -c solmq-conn-util -n '__fish_seen_subcommand_from download dl' -s f -l force -d 'overwrite existing files'
