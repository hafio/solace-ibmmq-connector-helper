# solmq-conn-util command reference

<!-- GENERATED -- do not edit by hand.
Source of truth: cmd/solmq-conn-util/commands.go (the cliSpec model).
Regenerate: go test ./cmd/solmq-conn-util -run TestCommandsDocInSync -update
TestCommandsDocInSync fails the build if this file drifts from the model. -->

> [!WARNING]
> **Not a supported Solace product.** `solmq-conn-util` was created by Solace
> Professional Services and is supported only by Solace Professional Services --
> not by Solace Support. For help with this tool, contact your Solace
> Professional Services representative rather than opening a Solace Support
> case. This notice covers this tool only, not the Solace PubSub+ Connector for
> IBM MQ that it configures and deploys.

The full `solmq-conn-util` command tree. The first argument is a **verb**.
`generate` takes an optional second argument, `config`, to render
`application.yml` instead of a platform's artifacts.
`generate`/`deploy`/`remove`/`start`/`stop`/`restart`/`status`/`logs`/`cli` all accept
`--platform` to pick a **platform**
(`kubernetes`, `docker`, or `podman`) instead of resolving it from
`env.yaml`. Every short spelling in here is also listed on its own, keyed
by the abbreviation, in [abbreviation.md](abbreviation.md). Generated from the
command model in
[`cmd/solmq-conn-util/commands.go`](../cmd/solmq-conn-util/commands.go); see
[DEVELOPMENT.md](DEVELOPMENT.md#testing) to regenerate.

## Command tree

- `generate` (`gen`) `[config]` `[--platform kubernetes|docker|podman]` `[--no-prompt]`
- `deploy` (`dp`) `[--platform kubernetes|docker|podman]` `[--no-prompt]`
- `remove` (`rm`) `[--platform kubernetes|docker|podman]` `[--no-prompt]` `[--delete-namespace]`
- `start` `[--platform kubernetes|docker|podman]`
- `stop` `[--platform kubernetes|docker|podman]`
- `restart` `[--platform kubernetes|docker|podman]`
- `status` (`sts`) `<container|application|all>` `[--details]` `[--platform kubernetes|docker|podman]`
- `logs` (`lg`) `[--follow]` `[--previous]` `[--platform kubernetes|docker|podman]`
- `cli` `[-- command ...]` `[--platform kubernetes|docker|podman]`
- `version` (`ver`)
- `validate` (`vld`)
- `examples` (`eg`) `[dir]`
- `download` (`dl`) -> `jar` -> `mq` | `syslog`
- `auto-complete` -> `bash` | `zsh` | `fish` | `powershell`
- `help` (`-h`, `--help`)

## All commands

| Command | Summary |
|---------|---------|
| `solmq-conn-util generate config [--platform kubernetes\|docker\|podman] [--no-prompt] [-e env.yaml] [-o out]` | Emit application.yml |
| `solmq-conn-util generate [--platform kubernetes\|docker\|podman] [--no-prompt] [-e env.yaml] [-o out]` | Render the artifacts for the resolved platform to stdout or a file |
| `solmq-conn-util deploy [--platform kubernetes\|docker\|podman] [--no-prompt] [-e env.yaml]` | Generate for a platform, then apply it |
| `solmq-conn-util remove [--platform kubernetes\|docker\|podman] [--no-prompt] [--delete-namespace] [-e env.yaml]` | Tear down what deploy created for a platform |
| `solmq-conn-util start [--platform kubernetes\|docker\|podman] [-e env.yaml]` | Start the instance deploy created, as it stands |
| `solmq-conn-util stop [--platform kubernetes\|docker\|podman] [-e env.yaml]` | Stop the instance deploy created, keeping it to start again |
| `solmq-conn-util restart [--platform kubernetes\|docker\|podman] [-e env.yaml]` | Restart the instance, so it reloads its config and TLS stores |
| `solmq-conn-util status container [--details] [--watch] [--verbose] [--all] [--output table\|json] [--install] [--raw] [--platform kubernetes\|docker\|podman] [-e env.yaml] [--pod name] [--container name] [--namespace ns] [--management-port port] [--user name]` | Report what the engine knows: state, restarts, age and image per instance |
| `solmq-conn-util status application [--details] [--watch] [--verbose] [--all] [--output table\|json] [--install] [--raw] [--platform kubernetes\|docker\|podman] [-e env.yaml] [--pod name] [--container name] [--namespace ns] [--management-port port] [--user name]` | Report what the connector knows: leader-election state, health and workflows |
| `solmq-conn-util status all [--details] [--watch] [--verbose] [--all] [--output table\|json] [--install] [--raw] [--platform kubernetes\|docker\|podman] [-e env.yaml] [--pod name] [--container name] [--namespace ns] [--management-port port] [--user name]` | Report both halves: the container table, then the application block per instance |
| `solmq-conn-util logs [--follow] [--previous] [--tail N] [--since d] [--timestamps] [--platform kubernetes\|docker\|podman] [-e env.yaml] [--pod name\|index] [--container name\|index] [--namespace ns]` | Print one instance log, where status says what but not why |
| `solmq-conn-util cli [--platform kubernetes\|docker\|podman] [-e env.yaml] [--pod name\|index] [--container name\|index] [--namespace ns] [-- command ...]` | Open a shell inside one instance, or run one command in it |
| `solmq-conn-util version` | Print the utility name, version, Go version and OS/arch |
| `solmq-conn-util validate [-e env.yaml]` | Lint the whole env.yaml + workflows |
| `solmq-conn-util examples [dir] [-f]` | Write a starter env.yaml + workflows |
| `solmq-conn-util download jar mq [dir] [-e env.yaml] [--url u] [--version v] [--omit-lib-file file] [--include-provided] [-f]` | Download the IBM MQ client jar and its dependencies |
| `solmq-conn-util download jar syslog [dir] [-e env.yaml] [--url u] [--version v] [--omit-lib-file file] [--include-provided] [-f]` | Download the logstash syslog encoder jar and its dependencies |
| `solmq-conn-util auto-complete bash` | Print the bash completion script |
| `solmq-conn-util auto-complete zsh` | Print the zsh completion script |
| `solmq-conn-util auto-complete fish` | Print the fish completion script |
| `solmq-conn-util auto-complete powershell` | Print the PowerShell completion script |
| `solmq-conn-util help [verb]` | Print this summary, or the help page of one verb |

## Flags

| Flag | Applies to | Meaning |
|------|-----------|---------|
| `-e`, `--env` | all except `examples`/`version`/`auto-complete`/`help` | config file, relative or absolute path (default: `env.yaml`) |
| `-o`, `--out` | `generate` | write output to a file (default: stdout); an existing file is replaced only after a yes, or with `--no-prompt` |
| `-f`, `--force` | `examples`/`download` | overwrite existing files |
| `--platform` | `generate`/`deploy`/`remove`/`start`/`stop`/`restart`/`status`/`logs`/`cli` | the platform: `kubernetes`, `docker`, or `podman` (short: `kube`, `dk`, `pm`; default: resolved from env.yaml, or an interactive menu -- see [Platform resolution](commands.md#platform-resolution)) |
| `--url` | `download` | exact URL to download instead of Maven resolution; repeatable; when given, no resolution happens at all |
| `--version` | `download` | pin the seed release (the IBM MQ client jar, or the syslog encoder jar) instead of resolving it; empty means latest stable -- for the syslog encoder, the newest release that fits the Jackson generation the connector ships |
| `--omit-lib-file` | `download` | a jar list that replaces (never merges with) the built-in list the omission rule compares against; an empty file omits nothing |
| `--include-provided` | `download` | download the whole closure even where the connector image already provides a jar, instead of omitting it |
| `--install` | `status` | install the status script on every instance without prompting |
| `--raw` | `status` | print the health document of each instance in full, as the instance answered it, under its application block; with `--output json` it is the `healthDocument` object |
| `--delete-namespace` | `remove` | with `--no-prompt`, remove the namespace after the teardown without asking, once it holds nothing this deployment does not own; without `--no-prompt` a terminal is asked for a yes and then the name of the namespace typed back, and a run with no terminal keeps the namespace. On its own with `--no-prompt` left off it adds nothing a terminal does not ask anyway. Kubernetes only: it is refused on docker and podman (exit 2). A cluster namespace, or one holding anything else, is never removed |
| `--no-prompt` | `generate`/`deploy`/`remove` | approve without asking anything -- what a script or CI job passes, since the prompts refuse to read a non-TTY rather than hang. On `generate` it approves replacing a file `-o` names that already exists. On `remove` it answers the teardown confirmation only; it does not remove a namespace, which takes `--delete-namespace` as well (without that the namespace is kept with a warning and the remove still succeeds). On `deploy` it approves restarting or recreating a docker or podman service that is running and whose artifact or secrets changed; kubernetes deploy asks nothing, so the flag is accepted there and ignored. It cannot authorise more than that: a namespace holding anything this deployment does not own is never removed, with or without it |
| `-d`, `--details` | `status` | add the enrichment lines each view can report: worker node, CPU/memory use against allocation, image digest and referenced components; app version, java version, config path and heap |
| `-w`, `--watch` | `status` | re-render the report every 5s until interrupted (Ctrl-C) |
| `-v`, `--verbose` | `status` | print one line per collection step, naming the call and how long it took, instead of the spinner a terminal gets by default. Both go to stderr, never to stdout, so the report stays byte-identical either way; the step lines are printed whether or not stderr is a terminal, which is what makes `2>steps.log` useful for finding which call is slow. Nothing is printed under `--watch` |
| `--all` | `status` | reach every connector instance found by the label this tool stamped at deploy, a part of the name (`connector`) or the name of the image itself (`solace-pubsub-connector-ibmmq`) instead of the ones `env.yaml` describes -- every namespace on kubernetes, every container on docker/podman; cannot be combined with `--pod`/`--container` |
| `--output` | `status` | output format: `table` (default) or `json`, one machine-readable document per run; `json` cannot be combined with `--watch` |
| `--pod` | `status`/`logs`/`cli` | the kubernetes pod to reach, by name or by index into the listed order (alphabetical, the order `status` prints); a name always wins over the index reading. Repeatable on `status`; on `logs` and `cli`, which reach one instance, it may be given once. Default: every running pod on `status`, and on `logs`/`cli` the matching instances are listed instead. No effect on docker/podman |
| `--container` | `status`/`logs`/`cli` | the docker/podman container to reach, by name or by index into the listed order (alphabetical, the order `status` prints); a name always wins over the index reading. Repeatable on `status`; on `logs` and `cli`, which reach one instance, it may be given once. Default: every running container on `status`, and on `logs`/`cli` the one the section in env.yaml names. No effect on kubernetes |
| `--namespace` | `status`/`logs`/`cli` | kubernetes namespace to query (default: the namespace of the deployment in env.yaml); no effect on docker/podman |
| `--management-port` | `status` | actuator management port to reach inside each instance (default: the configured management port) |
| `--user` | `status` | actuator account the status script authenticates as (default `solmq-status`) |
| `-f`, `--follow` | `logs` | keep the log open and print new lines as they arrive, until interrupted (Ctrl-C); reads one instance, so it cannot be combined with `--all` or `--previous` |
| `--previous` | `logs` | read the log of the previous container instead of the running one -- what a pod that is restarting printed before it died; kubernetes only, since neither docker nor podman keeps a prior run under the same name |
| `--tail` | `logs` | read only the last N lines, a whole number from 0 to 100000 (default: the whole log) |
| `--since` | `logs` | read only lines newer than this duration, spelled as a Go duration (`30s`, `10m`, `2h`) |
| `--timestamps` | `logs` | prefix every line with the time the platform recorded for it |

Flags may appear before, after, or between the positional arguments.

## Platform resolution

The platform is resolved in order: `--platform` (which accepts the short spellings `kube`, `dk` and `pm`), if given; otherwise the single `kubernetes:`/`docker:`/`podman:` section in env.yaml, when exactly one is present; otherwise an interactive menu, when more than one is present. A `--platform` value with no matching section in env.yaml is a loud error, and so are zero sections.

`status`, `logs` and `cli` are the exception, and only when the operator has already named the instances themselves (`--pod`/`--container`, or `--all` under `status`) alongside an explicit `--platform`: there is then nothing left to read from env.yaml, so a missing file and a section-less platform are both fine -- which is how an instance this tool never deployed is reached.

Every question -- the menu, `status`'s install confirmation, `deploy`'s question about restarting a running service, `remove`'s teardown confirmation and `generate -o`'s question about replacing a file -- fails with guidance naming the flag that skips it (exit 1) when stdin is not a TTY, instead of hanging.

## What each command reads from env.yaml

`validate`, `generate` and `deploy` need the whole file: it is decoded strictly, then checked -- the shared module's checks and this tool's own rules -- and every error is reported before anything is rendered or applied.

`remove`, `start`, `stop`, `restart`, `status`, `logs` and `cli` need only the keys they use, so a file holding just those is enough: the platform section's names (`kubernetes.name` and `kubernetes.namespace`, `docker.name` and `docker.projectName`, `podman.name` and `podman.rootful`) and its client keys (`cli` and its context keys). The file is still decoded strictly -- an unknown key, or a value of the wrong type, is refused -- and each name they put on a command line is held to a DNS-1123 label, but neither check runs, so a value `validate` would refuse elsewhere in the file does not stop them. `remove` deletes what the keys the file states make, and nothing a key left out would have made (see [remove](#remove)); on kubernetes it needs `kubernetes.namespace`. `start` reads `kubernetes.replicas`; `status` reads the management port, `kubernetes.service.ports` and the `image` block, to compare what is running.

## Exit codes

| Code | Meaning |
|------|---------|
| `0` | success |
| `1` | processing error: something ran and failed, or the live system refused it (a preflight, a host check, a deploy command that failed), a `[fail]` row in `status` or a `validate` host check, or a question that needs an answer when there is no terminal |
| `2` | usage error: refused before acting because of what it was given -- the command line, `env.yaml`, the files and variables it names, or the platform selected (including every `validate` error in `env.yaml` or its workflows, an extra word the verb does not take, and several instances matching with none named) |
| _other_ | `cli` only: once a session or command is running inside the instance, its own exit status is passed straight back. Anything that fails before that still uses the three codes above |

## Output

Every line has one look: a tag (`[ ok ]`, `[warn]`, `[fail]`, `[info]`, `[skip]`), `::` for a step the tool is taking, and `>` for a further line of a message. Progress, warnings and the closing line go to stderr; stdout holds only what a command returns. What the programs a command runs print appears as it happens. A command that changes something ends with one closing line, `[ ok ] deploy podman` or `[fail] deploy podman: <cause>`. `validate` and every `status` report in table form end with `--- summary` and one closing line holding every tally; `status --output json` prints the document only and still exits 1 on a `[fail]` row. A question answered no prints `[info] cancelled; nothing was changed` and exits 0.

## Command details

### generate

Alias: `gen`.

Renders artifacts and prints them to stdout (or `-o`). Fails fast: stops at the first error and writes nothing; output is buffered, so a failed run never leaves a half-written `-o` file.

The `-o` file is written beside its target and renamed over it, so a write that fails leaves the old file whole, and it takes the mode the umask gives a new file, like a shell redirect -- `generate config` and `generate --platform kubernetes` put secrets in it, so set `umask 077` first on a shared host. A symbolic link, a directory or any other file that is not a regular one (`/dev/stdout`) is refused, and so is a target directory that does not exist; nothing is created. A replaced file is a new file: it takes the umask's mode, not the old file's owner or mode. When the file already exists, `generate` asks once, after the rendering, whether to replace it, and answering anything but `y`/`yes` cancels and exits 0 having changed nothing; `--no-prompt` approves, which is what a script passes, since without it a non-TTY run fails fast with that hint.

The `config` positional renders the `application.yml` deploy ships on every platform -- each TLS store at its mount path, each credential a placeholder resolved from the mounted secrets -- and never involves a platform (`--platform` is ignored); leaving it off renders the resolved platform's artifacts instead. For how the platform is picked, see [Platform resolution](#platform-resolution).

Flags: `--no-prompt`; `--platform`; `-e`, `--env`; `-o`, `--out`.

```sh
solmq-conn-util generate --platform kubernetes -e env.yaml -o k8s.yaml
```

#### `solmq-conn-util generate config [--platform kubernetes|docker|podman] [--no-prompt] [-e env.yaml] [-o out]`

Emit application.yml.

```sh
solmq-conn-util generate config -e env.yaml -o application.yml
```

### deploy

Alias: `dp`.

Generates for the platform, then applies it by shelling out to the program the section names with its client keys (`cli` and its context keys) (`kubectl`/`oc`, `docker`, or `podman` + `systemctl`) through an argv slice -- never a shell. The env file must contain the matching section.

The `cli` keys (`kubernetes.cli`, `docker.cli`, `podman.cli`) take any single program: a bare name looked up on the PATH, or an absolute path, run directly and never through a shell. When it is not the standard one (`kubectl`, `docker`, `podman`) the client prints an info line saying which program runs in its place. A privilege wrapper such as `sudo` is refused: run `sudo solmq-conn-util` instead. On podman the key reaches only this tool's own calls (secrets, inspect, logs, ps, the version floor): systemd starts the unit with the podman its generator belongs to. On kubernetes the context is read once per run (`kubernetes.context`, else the current context of the session) and every kubectl call of the run carries it; the platform line of `deploy`, `remove`, `start`, `stop` and `restart` names it, or says there is none, as inside a pod acting as its service account. With `kubernetes.context` set nothing is read. A context that cannot be read stops every command that reaches the cluster before anything is done, exit 1, naming the cause and pointing to `kubernetes.context` and the kubeconfig. The arguments stay the platform's: `--kubeconfig` with `kubernetes.contextFile` and `--context` with `kubernetes.context` on kubernetes, and `--context` with `docker.context` on docker, each when stated; a refusal names the key it came from. Before anything is written or applied, a read-only preflight must succeed, or the run stops: on docker and podman the engine's own info, and on kubernetes an `auth can-i create` of each kind the manifest writes (deployments, secrets and, when it writes them, services, persistentvolumeclaims and, cluster-wide, persistentvolumes), all asked before the first write. A refusal names the missing permission, and a login hint is given when the cluster cannot be reached. For how the platform is picked, see [Platform resolution](#platform-resolution).

A redeploy leaves the decision to the platform and asks before anything is written. On docker, compose recreates the container when the file or any credential changed (a digest label records both) and leaves an unchanged one alone; on podman the unit, each secret and, for a running service, the container itself (its digest label and the secret IDs it was created with) are compared first, and only a change restarts the service. When a docker or podman service is running and would be recreated or restarted, `deploy` asks first, and answering anything but `y`/`yes` cancels and exits 0 having changed nothing, so the next deploy asks again. `--no-prompt` approves without asking, which is what a script or CI job passes -- without it a non-TTY run fails fast with that hint rather than hanging. Kubernetes asks nothing -- `kubectl apply` and the rollout decide -- so `--no-prompt` is accepted there and ignored. A rootless podman deploy enables linger for the user's own account after that question and before anything is written, so a declined deploy changes nothing. When nothing changed and the unit is running, nothing is enabled or written.

Every generated file is held in a secret, on every platform: a Kubernetes Secret `<name>-config` (so `deploy` always needs `create secrets`), compose secrets read from `_GEN_` variables that `deploy` sets for the `docker compose` child, and podman's secret store. A Secret named in an `existing` key must not carry a name `deploy` writes itself, such as `<name>-config`: `validate`, `generate` and `deploy` refuse it (exit 2). A leading `~` in a path key (`workflows.dir`, `libs.dir`, `kubernetes.contextFile`, the files a TLS store names) is the home directory of the user running the tool.

On kubernetes the manifest carries no Namespace document: the namespace is read first, and only one that does not exist is created, on its own and only when this identity may create namespaces (an existing one asks for no cluster-wide permission, and an absent one that cannot be created stops the deploy, naming who can create it). After the apply, `deploy` waits for the Deployment to roll out, up to 300 seconds: a wait the cluster refuses is a warning, since the change is applied, and a rollout that times out or fails exits 1.

Flags: `--no-prompt`; `--platform`; `-e`, `--env`.

```sh
solmq-conn-util deploy --platform kubernetes -e env.yaml
```

### remove

Alias: `rm`.

Tears down what `deploy` created for the platform, the same way (through the program the section names with its client keys (`cli` and its context keys), and the same read-only preflight before anything is torn down). For how the platform is picked, see [Platform resolution](#platform-resolution).

It reads env.yaml decoded strictly and derives what to delete from the keys the file states (see [What each command reads from env.yaml](#what-each-command-reads-from-envyaml)): nothing is rendered, no check runs, no credential is resolved and no TLS store opened, so it runs with no `-env` variable exported. Each object is the one `deploy` builds from those keys, under the name it derives -- never found by label -- and one that is not there is not an error. A part the file leaves out is left out of the teardown, and no workflow is read, so a file other than the one used to deploy removes what that file names, and an object it does not name stays (on kubernetes it then keeps the namespace).

On kubernetes `kubernetes.namespace` must be stated -- it is where the instance was deployed, and remove does not guess it (exit 2, before the question) -- and the set is: always the Deployment and the config Secret `<name>-config`; the Service when `kubernetes.service.ports` lists a port; the libs volume claim when `kubernetes.libs.pvc.create` is stated, and its PersistentVolume when that block names `nfs`; `<name>-image-pull` when the `image` block states a registry account; `<name>-stores` when `tls.stores` lists a store the tool holds (`create` or `existing.pkcs12`); and `<name>-credentials` when env.yaml states a credential (a connection's username or password, the leader-election session's, a management user's or a store's password). A Secret named in `kubernetes.secrets.credentials.existing`, `kubernetes.secrets.imagePull.existing` or a store's `existing.secret.name` is never deleted. The set goes in one `kubectl delete --ignore-not-found`, after an `auth can-i delete` of exactly the kinds in it. On docker the compose project's container and network come down with `docker compose down`; a `docker.projectName` that is not a compose project name exits 2 before the question. On podman the unit is stopped and removed, then the instance's secrets are deleted from podman's store: those env.yaml names (each credential's, the document secrets, a store secret for each store the tool holds) and each one the deployed unit mounts, read before the unit is removed.

Because it is the one verb that destroys rather than creates, it asks for confirmation first, naming what it is about to tear down -- the deployment and its namespace on kubernetes, the container on docker/podman -- so a run pointed at the wrong `env.yaml` is caught before anything is deleted. Answering anything but `y`/`yes` cancels and exits 0, having touched nothing at all: the question comes before even the preflight probe. `--no-prompt` skips that confirmation, which is what a script or CI job passes -- without it a non-TTY run fails fast with that hint rather than hanging on a read that will never return. It does not remove a namespace.

On kubernetes the namespace is handled separately, and never as part of the manifest delete: deleting a Namespace cascades to every object inside it, including workloads this tool never deployed. So once the teardown succeeds, `remove` looks at what is left in the namespace. Anything this deployment does not own -- another deployment, a stateful set, a volume claim, a secret -- is listed and the namespace is kept. Only a namespace with nothing else in it is offered for removal, and only on a terminal: a yes, then the namespace's name typed back. `--no-prompt` alone never removes a namespace; `--no-prompt` `--delete-namespace` removes an empty one without asking, which is the form for a script. The permission to delete namespaces is checked before any question is asked, so nobody is asked one that would be refused.

That is an invariant rather than a default: no flag removes a namespace that still holds someone else's work. The cluster namespaces (`default`, `kube-system`, `kube-public`, `kube-node-lease`) are never removed either, and a check that cannot run leaves the namespace alone rather than assuming it is empty. Nothing in this step fails the remove, which has already succeeded: a refused permission, a declined question or a wrong name typed, no terminal to ask on (`--no-prompt` `--delete-namespace` deletes without one), `--no-prompt` without `--delete-namespace` and a failed namespace delete each keep the namespace with a warning and exit 0. The one exception is a namespace delete whose wait runs out (below).

Each `kubectl delete` waits at most 300 seconds. When kubectl stops waiting, the deletion has been asked for and goes on in the cluster: the remove says so and exits 1. When it is the manifest delete, the namespace is kept without asking and nothing after it is deleted. Run `remove` again to see whether it has finished.

A remove can be repeated, and removing what is already gone exits 0. On podman the unit's load state is read first: a unit systemd does not know is never stopped; an `[info]` line says so, and a unit file left on disk is removed and systemd reloaded. The secrets are deleted only after the unit is gone and the engine confirms the container is gone; with no unit file they are the ones `env.yaml` names. On docker the same check follows `docker compose down`, and on both a container that is still there fails the remove.

Flags: `--no-prompt`; `--delete-namespace`; `--platform`; `-e`, `--env`.

```sh
solmq-conn-util remove --platform kubernetes -e env.yaml
```

### start

Starts the instance `deploy` created for the platform, in place: on kubernetes the Deployment is scaled back to `kubernetes.replicas`; on docker the container is started (`docker start`), decoding any created store again; on podman the unit is started (`systemctl [--user] start`), which creates the container from it. For how the platform is picked, see [Platform resolution](#platform-resolution).

It reads `env.yaml` for the platform section's names and client keys (`cli` and its context keys) only: nothing is rendered or applied, no credential is resolved and no TLS store opened, so it runs with no `-env` variable exported. It runs the program the section's cli key names, after the same read-only preflight probe, as `deploy`; on kubernetes the probe asks to patch the Deployment's scale subresource (`patch` on `deployments/scale`). It asks nothing first: every one of the three is undone by another. On kubernetes, start and restart then wait for the Deployment to roll out (up to 300 seconds): a wait the cluster refuses is a warning, since the change is made, and one that times out or sees the rollout fail exits 1; stop makes no wait.

Flags: `--platform`; `-e`, `--env`.

```sh
solmq-conn-util start --platform docker -e env.yaml
```

### stop

Stops the instance `deploy` created for the platform, keeping everything it needs to start again: on kubernetes the Deployment is scaled to 0 replicas (its Secrets stay; a later `deploy` or `start` scales it back); on docker the container is stopped, and the restart policy `always` starts it again when the docker daemon or the host restarts (`docker.restart: unless-stopped` keeps it stopped); on podman the unit is stopped, which removes its container, and it stays stopped until the next boot (a rootless unit with linger starts at boot). For how the platform is picked, see [Platform resolution](#platform-resolution).

It reads `env.yaml` for the platform section's names and client keys (`cli` and its context keys) only: nothing is rendered or applied, no credential is resolved and no TLS store opened, so it runs with no `-env` variable exported. It runs the program the section's cli key names, after the same read-only preflight probe, as `deploy`; on kubernetes the probe asks to patch the Deployment's scale subresource (`patch` on `deployments/scale`). It asks nothing first: every one of the three is undone by another. On kubernetes, start and restart then wait for the Deployment to roll out (up to 300 seconds): a wait the cluster refuses is a warning, since the change is made, and one that times out or sees the rollout fail exits 1; stop makes no wait.

Flags: `--platform`; `-e`, `--env`.

```sh
solmq-conn-util stop --platform kubernetes -e env.yaml
```

### restart

Restarts the instance `deploy` created for the platform -- what makes the connector load a rotated TLS store or a changed `application.yml` where `deploy` does not restart it: on kubernetes it is `kubectl rollout restart`, which replaces the pods one at a time; on docker the container is restarted, decoding any created store again (a store a docker `deploy` changed has already recreated it); on podman the unit is restarted, which creates its container again from the unit. For how the platform is picked, see [Platform resolution](#platform-resolution).

It reads `env.yaml` for the platform section's names and client keys (`cli` and its context keys) only: nothing is rendered or applied, no credential is resolved and no TLS store opened, so it runs with no `-env` variable exported. It runs the program the section's cli key names, after the same read-only preflight probe, as `deploy`; on kubernetes the probe asks to patch the Deployment. It asks nothing first: every one of the three is undone by another. On kubernetes, start and restart then wait for the Deployment to roll out (up to 300 seconds): a wait the cluster refuses is a warning, since the change is made, and one that times out or sees the rollout fail exits 1; stop makes no wait.

Flags: `--platform`; `-e`, `--env`.

```sh
solmq-conn-util restart --platform kubernetes -e env.yaml
```

### status

Alias: `sts`.

Reports the state of every connector instance of the resolved platform. The target word picks which half is reported, because they answer different questions and come from different places: `container` is what the container engine knows, read from outside through read-only `kubectl`/`docker`/`podman` queries -- state, restarts, age and the image actually running, in one table per platform; `application` is what the connector knows about itself, read from inside by running the generated status script in each instance -- leader-election mode and state, health, and per-workflow state, naming any connection a running workflow rides on that is not UP (which exits 1); `all` reports both, container first, since a container that is not running is the reason the application half is missing. Each word has a short spelling (`cnt`, `app`); the word itself is required, and `status` on its own prints this list.

`-d`/`--details` adds the enrichment lines to whichever view is being printed: worker node, CPU and memory use against allocation, the image digest, and the objects the workload references (secrets, config maps, volume claims, mounts) on the container side; app version, java version, the configuration file the report was read from, and JVM heap use on the application side. The one sampling query it needs (`kubectl top`, `docker stats`), and the four extra actuator calls and the JVM start the script makes for its half, are why those lines are opt-in: on kubernetes it also needs a metrics API in the cluster, and reports a note instead of the lines when there is none.

`-w`/`--watch` re-renders the report every 5s until interrupted, and keeps the previous report on screen while the next one is collected. `--output` `json` emits one machine-readable document per run instead of the tables, carrying every fact either view collected under `schemaVersion` 2 (a podman instance's `restarts` is left out when systemd did not report it). Collection can take a while -- the application views run the status script in every instance, up to four at a time, and the script makes three actuator calls, or seven under `-d`/`--details` -- so a spinner on stderr names the step being waited on whenever stderr is a terminal, and `-v`/`--verbose` replaces it with one durable line per step carrying how long that step took, which is how a slow environment is diagnosed. Neither ever reaches stdout, and neither appears under `-w`/`--watch`. `--all` ignores the instance names in `env.yaml` and reports every connector instance it can find by any of three keys together: the label `app.kubernetes.io/managed-by=solmq-conn-util` the tool stamped at deploy, a part of the name (`connector`) and the image's own name (`solace-pubsub-connector-ibmmq`, last path element, no tag or digest) -- across every namespace on kubernetes (when listing every namespace is refused it warns and looks in the namespace of `env.yaml`), and every container, running or not, on docker/podman. It only reads: every action stays by name.

For the application views, `--install` installs the status script without asking where it is missing; without it, a declined install prompt just skips the instances that lack it. `--raw` prints each instance's health document in full, as the instance answered it, which is what shows a connection the report cannot place. `--pod` and `--container` (both repeatable) narrow which instances are reported; `--namespace` overrides the kubernetes namespace and `--management-port` the actuator port; `--user` names the read-only actuator account the script authenticates as, for an instance whose config does not carry the reserved `solmq-status` account. For how the platform is picked, see [Platform resolution](#platform-resolution).

Flags: `-d`, `--details`; `-w`, `--watch`; `-v`, `--verbose`; `--all`; `--output`; `--install`; `--raw`; `--platform`; `-e`, `--env`; `--pod`; `--container`; `--namespace`; `--management-port`; `--user`.

#### `solmq-conn-util status container [--details] [--watch] [--verbose] [--all] [--output table|json] [--install] [--raw] [--platform kubernetes|docker|podman] [-e env.yaml] [--pod name] [--container name] [--namespace ns] [--management-port port] [--user name]`

Report what the engine knows: state, restarts, age and image per instance.

```sh
solmq-conn-util status container --platform kubernetes -e env.yaml
```

#### `solmq-conn-util status application [--details] [--watch] [--verbose] [--all] [--output table|json] [--install] [--raw] [--platform kubernetes|docker|podman] [-e env.yaml] [--pod name] [--container name] [--namespace ns] [--management-port port] [--user name]`

Report what the connector knows: leader-election state, health and workflows.

```sh
solmq-conn-util status application -e env.yaml
```

#### `solmq-conn-util status all [--details] [--watch] [--verbose] [--all] [--output table|json] [--install] [--raw] [--platform kubernetes|docker|podman] [-e env.yaml] [--pod name] [--container name] [--namespace ns] [--management-port port] [--user name]`

Report both halves: the container table, then the application block per instance.

```sh
solmq-conn-util status all -d
```

### logs

Alias: `lg`.

Prints what one connector instance of the resolved platform has written, read through the same read-only `kubectl`/`docker`/`podman` path `status` uses -- the same program from the section's client keys (`cli` and its context keys) and the same preflight, which on kubernetes asks for no permission up front (the read itself reports a refusal) -- and discovering the same instances from `env.yaml`, so the two verbs can never disagree about which ones they mean. It is the answer to the question `status` leaves open: that view reports a restart count and an exit code, and this one reports the lines that preceded them.

One instance is read per run. When discovery finds several and none was named, nothing is read: the matching instances are listed on stdout as commands that can be pasted back verbatim, carrying the flags already typed, and the run exits 2 (a `[fail]` line on stderr says so). `--pod` and `--container` name the instance, and each may be given once -- a second is refused rather than silently losing the first. Either accepts an **index** as well as a name: `--pod 0` is the first instance in the listed order, which is alphabetical by name and the same order `status` prints. A name always wins, so an instance genuinely called `0` is still reachable by name.

`--previous` is the pairing that matters most -- it reads what the previous container printed before it died, which is the only place a crash loop explains itself; kubernetes keeps that log, docker and podman do not, so it is refused there rather than quietly ignored. `-f`/`--follow` keeps the log open and prints new lines until interrupted (Ctrl-C, which is a clean exit, not a failure). `--tail` limits how far back the read starts to the last N lines (leaving it out reads the whole log), `--since` limits it by age, and `--timestamps` prefixes each line with the time the platform recorded.

`--namespace` overrides the kubernetes namespace, the same as status. The log itself goes to stdout and everything else to stderr, so `logs > app.log` captures the log and nothing but. For how the platform is picked, see [Platform resolution](#platform-resolution).

Flags: `-f`, `--follow`; `--previous`; `--tail`; `--since`; `--timestamps`; `--platform`; `-e`, `--env`; `--pod`; `--container`; `--namespace`.

```sh
solmq-conn-util logs --tail 100 -e env.yaml
```

### cli

Opens an interactive shell inside one connector instance of the resolved platform, reached through the same read-only `kubectl`/`docker`/`podman` path `status` and `logs` use -- the same program from the section's client keys (`cli` and its context keys), the same preflight (on kubernetes it asks for no permission up front: the exec itself reports a refusal), and the same instance discovery from `env.yaml`, so the three verbs can never disagree about which instance they mean. It is where the questions `status` and `logs` cannot answer get settled: whether the truststore really mounted, what is actually in `/app/external/libs`, which `application.yml` the process is running. For how the platform is picked, see [Platform resolution](#platform-resolution).

Everything after `--` is run in the instance instead of a shell, non-interactively, which is the form for a script -- an interactive run with no terminal on stdin is refused with that as the next step rather than opening a session nobody can type into. The shell is `sh`: the connector image is Alpine, so its userland is busybox and there is no `bash` to ask for.

One instance is reached per run. When discovery finds several and none was named, nothing is opened: the matching instances are listed on stdout as commands that can be pasted back verbatim, carrying the flags already typed, and the run exits 2 (a `[fail]` line on stderr says so). `--pod` and `--container` name the instance, each may be given once, and either accepts an **index** as well as a name -- `--pod 0` is the first instance in the listed order, alphabetical by name and the same order `status` prints. A name always wins. On kubernetes the container is always named explicitly (`-c connector`), so a pod carrying a sidecar cannot be entered by mistake; a pod with no such container is refused by the platform rather than guessed at.

Every token of a `--` command is held to the same safe charset as every other value that reaches an argv, because `cli` runs an argv and never a shell line: a pipe, a redirect or a glob has to be written inside the session instead. **Exit status** is the one place `cli` leaves the usual contract: once the session or command is running, whatever it exited with is passed straight back. The engines give no way to be more precise -- `kubectl exec` reports an unreachable pod and a command that exited non-zero with the same status -- so a non-zero `cli` exit means one of the two, and the message the engine printed on stderr is what says which.

Flags: `--platform`; `-e`, `--env`; `--pod`; `--container`; `--namespace`.

```sh
solmq-conn-util cli -e env.yaml
```

### version

Alias: `ver`.

Prints solmq-conn-util's own version (stamped in at build time), the Go version it was built with, and its OS/arch (`GOOS`/`GOARCH`) -- for bug reports and to confirm which build is installed -- on one line, followed by a short notice that this is not a supported Solace product: it was created by Solace Professional Services and is supported only by them. The first line is unchanged by the notice, so a script can still read the version off it. Takes no flags.

```sh
solmq-conn-util version
```

### validate

Alias: `vld`.

Runs every check across the whole `env.yaml` (including any `kubernetes:`/`docker:`/`podman:` sections) and its workflows, printing one row per check on stdout (`env.yaml`, `workflows`, `docker host`, `podman host`; tagged `[ ok ]`, `[warn]`, `[fail]` or `[skip]`) and a closing summary. Exits 2 if `env.yaml` or its workflows have any error, and 1 if only a docker or podman host check fails. Use it as a linter.

It reports every error `generate` and `deploy` would stop at before they reach a platform: once the spec itself validates, it reads each TLS store a present platform loads and opens each existing PKCS12 with its password, builds each created one in memory and discards it, holds them, the generated files and the kubernetes config Secret to each platform's size limit, and checks docker's bind-mount sources on this host. An unset `-env` variable is a warning. Logins, the image, and the cluster or engine itself are left to `deploy`.

Flags: `-e`, `--env`.

```sh
solmq-conn-util validate -e env.yaml
```

### examples

Alias: `eg`.

Writes a starter `env.yaml` plus workflow files into `dir` (default: the current directory). Use `-f` to overwrite existing files.

Flags: `-f`, `--force`.

```sh
solmq-conn-util examples ./myconfig
```

### download

Alias: `dl`.

Downloads a fixed set of jars and their dependencies into a directory. All three words -- `download`, then `jar`, then `mq` or `syslog` -- are required; a missing or unknown word is a loud error listing the valid words. `mq` seeds from the IBM MQ client jar; `syslog` seeds from the logstash syslog encoder jar. The `mq` seed is the Jakarta build of the client, and there is no flag to change it: the connector image is a Jakarta stack, so the javax build could only ever produce a classpath that fails at run time.

`-e` is read for one thing only: the `image` block, whose release picks the built-in jar list the command omits against and the syslog encoder line, and lets it say when no built-in list describes the image being deployed. It reads no credentials, no platform and no workflows, and a missing env.yaml is not an error -- download is the verb you run before you have a deployment.

The seed artifact resolves to its latest stable release, or to the exact release named by `--version` when given; an empty value means latest stable, the same as leaving the flag off. The `syslog` encoder is the exception: it has to match the connector's Jackson generation, so with no `--version` a 2.x connector (Jackson 2) gets the newest 8.x and a 3.x connector, or none named in env.yaml, the newest release -- the report's `seed:` line says which and why. Every dependency version instead comes from the Maven POM chain of the resolved seed release. `--url` (repeatable) overrides all of that: when given, exactly those URLs are downloaded and no Maven resolution happens.

By default, an artifact resolved through Maven is omitted when the connector image already ships that jar, matched by artifact base name, at a version equal to or newer than the one resolved here; every omission is reported, never silent. The seed artifact -- the jar the command was run to fetch in the first place -- is never a candidate for omission no matter what the omit file says about it, so the command stays useful against an older image that lacks it entirely, and a stale or hostile omit file can never cause the one jar that matters to be skipped. `--omit-lib-file` replaces the built-in jar list (captured from the connector image, the one whose release range holds the deployed release) with one captured from a different image, so the comparison runs against that image instead; it replaces the built-in list completely rather than merging with it, so an omit file containing nothing omits nothing. `--include-provided` disables omission entirely and downloads the whole closure regardless of what the image already has. Omission never applies to an explicit `--url`: the operator named that URL directly, so it is always downloaded verbatim and never second-guessed.

Matching is by jar artifact base name plus version, since a jar filename carries no groupId. The version comparison still tells the Jackson generations apart: a 9.x encoder's Jackson 3 (`tools.jackson.core`) downloads even against a 2.x image's Jackson 2 under the same jar names, because its 3.x versions compare higher.

The destination is the trailing `[dir]` positional (default `./libs`). Every jar is checked against the sha1 digest the repository publishes beside it before it is written, catching a truncated or corrupted transfer; that is integrity, not authenticity -- it is not proof against a compromised repository. https is still required on the initial URL and on every redirect hop. An existing file is skipped unless `-f` is given, exactly like `examples`.

Flags: `-e`, `--env`; `--url`; `--version`; `--omit-lib-file`; `--include-provided`; `-f`, `--force`.

#### `solmq-conn-util download jar mq [dir] [-e env.yaml] [--url u] [--version v] [--omit-lib-file file] [--include-provided] [-f]`

Download the IBM MQ client jar and its dependencies.

```sh
solmq-conn-util download jar mq ./libs
```

#### `solmq-conn-util download jar syslog [dir] [-e env.yaml] [--url u] [--version v] [--omit-lib-file file] [--include-provided] [-f]`

Download the logstash syslog encoder jar and its dependencies.

```sh
solmq-conn-util download jar syslog ./libs
```

### auto-complete

Prints a completion script for the named shell on stdout, for you to source or drop into the shell's completion directory (see the per-shell examples below). The script is rendered from the same command model as this help, so the completion a binary prints always matches the verbs that binary accepts.

#### `solmq-conn-util auto-complete bash`

Print the bash completion script.

```sh
solmq-conn-util auto-complete bash > /etc/bash_completion.d/solmq-conn-util
```

#### `solmq-conn-util auto-complete zsh`

Print the zsh completion script.

```sh
solmq-conn-util auto-complete zsh > ~/.zsh/completions/_solmq-conn-util
```

#### `solmq-conn-util auto-complete fish`

Print the fish completion script.

```sh
solmq-conn-util auto-complete fish > ~/.config/fish/completions/solmq-conn-util.fish
```

#### `solmq-conn-util auto-complete powershell`

Print the PowerShell completion script.

```sh
solmq-conn-util auto-complete powershell > solmq-conn-util-completion.ps1
```

### help

Prints the command summary (same as `-h` / `--help`). With a verb name, prints that verb's own page -- its arguments, flags, and examples -- exactly like `<verb> -h`. Requested help goes to stdout and exits 0; the same pages printed after a usage mistake go to stderr with exit 2.

```sh
solmq-conn-util help status
```
