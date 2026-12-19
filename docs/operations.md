# solmq-conn-util operations reference

> [!WARNING]
> **Not a supported Solace product.** `solmq-conn-util` was created by Solace
> Professional Services and is supported only by Solace Professional Services --
> not by Solace Support. For help with this tool, contact your Solace
> Professional Services representative rather than opening a Solace Support
> case. This notice covers this tool only, not the Solace PubSub+ Connector for
> IBM MQ that it configures and deploys.

Every verb, what it runs, and what it prints. The `env.yaml` keys are in
[configuration.md](configuration.md); the generated flag reference with an
example per command is [commands.md](commands.md); every short spelling is in
[abbreviation.md](abbreviation.md).

## Contents

1. [Commands](#1-commands)
2. [validate](#2-validate)
3. [generate](#3-generate)
4. [deploy](#4-deploy)
5. [remove](#5-remove)
6. [start, stop, restart](#6-start-stop-restart)
7. [status](#7-status)
8. [logs](#8-logs)
9. [cli](#9-cli)
10. [download jar](#10-download-jar)
11. [What gets generated](#11-what-gets-generated)
12. [Shell completion](#12-shell-completion)

## 1. Commands

| Verb | Alias | Does |
|---|---|---|
| `generate [config]` | `gen` | render `application.yml` (`config`), or the platform's deploy artifacts |
| `deploy` | `dp` | generate for a platform, then apply it |
| `remove` | `rm` | tear down what `deploy` created |
| `start` / `stop` / `restart` | | act on the instance in place |
| `status container\|application\|all` | `sts` | report each instance |
| `logs` | `lg` | print one instance's log |
| `cli` | | open a shell in one instance, or run one command |
| `validate` | `vld` | lint `env.yaml` and the workflows |
| `examples [dir]` | `eg` | write a starter set |
| `download jar mq\|syslog [dir]` | `dl` | fetch jars from Maven Central |
| `auto-complete bash\|zsh\|fish\|powershell` | | print a completion script |
| `version` | `ver` | print the build's version |
| `help [verb]` | | usage, or one verb's page |

`-h` lists one line per verb; `help <verb>` or `<verb> -h` prints that verb's
flags and examples. Flags may go before, after or between positional arguments.

**Platform.** `generate`, `deploy`, `remove`, `start`, `stop`, `restart`,
`status`, `logs` and `cli` resolve the platform in this order:

1. `--platform kubernetes|docker|podman` (short `kube`, `dk`, `pm`). It must
   name a section present in `env.yaml`.
2. Otherwise the single platform section present in `env.yaml`.
3. Otherwise an interactive menu over the sections present.
4. No section at all is an error.

**Non-TTY rule.** The menu, the `status` install prompt, the `deploy` question
about restarting a running docker or podman service, the `remove` confirmation,
the `generate -o` question about replacing a file and an interactive `cli` all
fail immediately when stdin is not a terminal, naming the flag to pass instead
(exit 1). Scripts and CI pass `--platform`, `--install` and `--no-prompt`
explicitly. The checks and prompts come from the
shared `confirm` package.

**Exit codes.** 0 success; 1 something ran and failed, or the live system
refused it (a preflight, a host check, a failed platform command); 2 refused
before acting because of what it was given (an unknown verb, flag or
combination, an unreadable or invalid `env.yaml`, a file or variable it names,
the platform selected, an extra word the verb does not take, several instances
matching with none named). A `[fail]` row in a `status` report or a `validate`
host check, and a question that needs an answer when there is no terminal, are
exit 1. `cli` passes the remote command's own status back once
it is running. A question answered no prints `[info] cancelled; nothing was changed` and
exits 0.

**What is printed.** Every line has one look: a tag (`[ ok ]`, `[warn]`, `[fail]`, `[info]`,
`[skip]`), `::` for a step the tool is taking (the env file, the platform), and `>` for a
further line of a message. Progress, warnings and the closing line go to stderr; stdout holds
only what a command returns. What the programs a command runs print appears as it happens. A
command that changes something ends with one closing line, `[ ok ] deploy podman` or
`[fail] deploy podman: <cause>`. `validate` and every `status` report end with
`--- summary` and one closing line holding every tally. On kubernetes,
`deploy`, `remove`, `start`, `stop` and `restart` print the platform line with the
context the run is pinned to, `:: platform: kubernetes (context prod)`: the context is
read once, from `kubernetes.context` or else the session's current one, and
every kubectl call of the run carries it. Inside a pod acting as its service
account the line says there is none. With `kubernetes.context` set nothing is read.
A context that cannot be read stops every command that reaches the cluster, exit 1,
before anything is done.

**Trust model.** `env.yaml` is executable configuration: the command line its
`cli`, `context` and `contextFile` keys build runs with your privileges, and a
context or kubeconfig decides where it lands. Review a file someone hands you
before `deploy` or `remove`. `generate` is the dry run. `cli` takes any single
program, run directly; a privilege-escalation wrapper (`sudo` and the like) is
refused and has no place in the file: run `sudo solmq-conn-util` instead.

## 2. validate

```sh
solmq-conn-util validate -e env.yaml
```

Runs every check across `env.yaml`, every platform section present, and the
workflows, and prints every finding in one run, on stdout: one row per check, keyed by
what was checked (`env.yaml`, `workflows`, `docker host`, `podman host`). A check that
found nothing is an `[ ok ]` row; one that found something prints a `[fail]` or `[warn]`
row for each problem in its place, with any remedy on `>` lines; a host check that cannot
run until the file is valid is a `[skip]` row. A `summary` line and one closing line with
every tally end the report. Exit 2 for a problem in `env.yaml` or the workflows, 1 for a
failed host check, 0 otherwise (warnings and skipped rows alone exit 0).

```text
[warn] env.yaml    : tls.stores.client: ./certs/client.p12 (CN=mq-client) expires on 2027-01-08, in 20 days
[ ok ] workflows   : 2 files, each valid
[fail] docker host : docker mounts tls.stores.ca.existing.pkcs12 ./certs/ca.p12, which does not exist: put the PKCS12 there, or fix the path -- docker would create an empty directory in its place
--- summary ------------------------------------------------
[fail] validate: 1 ok, 1 warn, 0 skip, 1 fail
```

- Reports every error `generate` and `deploy` would stop at, including the TLS
  store checks: it opens each existing PKCS12 with its password, builds each
  created store in memory, holds every store, each docker generated file and the
  kubernetes config Secret to the platform's size limit, and checks docker
  bind-mount sources.
- An unset `-env` variable is a warning, so it runs without production secrets
  exported. A created store is then built with a stand-in password. A variable
  set but empty is an error.
- Logins, the image and the cluster itself are left to `deploy`.

## 3. generate

```sh
solmq-conn-util generate config -e env.yaml                 # application.yml on stdout
solmq-conn-util generate config -e env.yaml -o application.yml
solmq-conn-util generate --platform kubernetes -e env.yaml  # the manifest set
```

- `generate config` reads the workflows and the connector defaults and prints
  the `application.yml` that `deploy` ships on every platform. It never opens a
  store.
- `generate` without `config` renders the resolved platform's artifacts,
  resolving credentials and building created stores where the artifact embeds
  them (kubernetes). See [section 11](#11-what-gets-generated).
- It fails fast: the first error stops it and nothing is written. The
  problems of the keys shared with `solace-util` are the one exception: they
  are printed together, then the run stops
  ([configuration.md section 1.1](configuration.md#11-how-envyaml-is-read)).
  Output is buffered, so `-o` never leaves a half-written file: it is written beside the
  target and renamed over it, so a failed write keeps the old file. The file takes the
  mode the umask gives a new file, like a shell redirect (0644 under 022). `generate
  config` and `generate --platform kubernetes` put secrets in it, so set `umask 077`
  first on a shared host. A symbolic link, a directory or any other file that is not a
  regular one (`/dev/stdout`) is refused, and so is a target directory that does not
  exist; nothing is created. A replaced file is a new file: it takes the umask's mode,
  not the old file's owner or mode.
- When the `-o` file already exists, `generate` asks once, after the rendering, whether
  to replace it; anything but `y`/`yes` exits 0 having changed nothing. `--no-prompt`
  approves, and with no terminal and no flag the run fails with exit 1 naming it.
- Point `-o` outside the workflow folder, or the output is scanned as a
  workflow next time.

## 4. deploy

```sh
solmq-conn-util deploy --platform kubernetes -e env.yaml [--no-prompt]
```

Generates for the resolved platform, then applies it through the section's
program (`<command>` below: the `cli` key, `kubectl`, `docker` or `podman` by default,
with `--kubeconfig` and `--context` from `contextFile` and `context`). Any single
program may be named, run directly and never through a shell; the tool prints an info
line once per run when it is not the standard one:

| Platform | Runs |
|---|---|
| kubernetes | asks `auth can-i create` of each kind it writes (below); reads every Secret you manage that the pod mounts and stops if one lacks a key; reads the namespace and creates it, on its own, only if it is absent; then `<command> apply -f -` with the manifest on stdin, which carries no Namespace document; then waits for the rollout |
| docker | lists the running containers (`ps --all --no-trunc --filter status=running`) and, for a running one, reads its deploy digest label (`container inspect`); asks if compose would recreate it (below); then `<command> compose -f - --project-directory <env.yaml's folder> up -d`, with the compose file on stdin, and the credentials, the text of each generated file (`_GEN_APPLICATION_YML`, `_GEN_STATUS_SCRIPT`, `_GEN_LOGBACK`, `_GEN_STORES_INIT`) and the deploy digest in the child environment |
| podman | resolves the scope (below), compares the unit and each secret with what is installed, asks if a running unit would restart (below), writes the unit if it changed, `systemctl [--user] daemon-reload` if anything changed, reads the program the unit runs (`systemctl show -p ExecStart`) and refuses unless `podman.cli` is that same program (below), then stores only the changed secrets, and `start`, or `restart` if the unit was running and something changed |

Before anything is written or applied, a read-only preflight runs: `info` on
docker and podman, and on kubernetes `auth can-i` for each write the verb is
about to make. A failed `info` prints one message: the engine, the command, the
engine's own output and one next step, which differs for Docker, rootless podman
and rootful podman:

| Verb | Asks |
|---|---|
| `deploy` | `create` of each kind the manifest writes: `deployments`, `secrets` (always: the config Secret, and with it the credentials Secret when created, the stores Secret when a store is carried in it, the image-pull Secret when built) and, when written, `services`, `persistentvolumeclaims` and, for `libs.pvc.create`, `persistentvolumes` (asked cluster-wide, since it is cluster-scoped) |
| `remove` | `delete` of exactly the kinds it deletes, derived from the keys the env file states: `deployments` and `secrets` always (the config Secret), `services`, `persistentvolumeclaims` and, cluster-wide, `persistentvolumes` only when the file makes one (section 5) |
| `start`, `stop` | `patch deployments/scale` (`kubectl scale` writes the scale subresource) |
| `restart` | `patch deployments` |
| `status`, `logs`, `cli` | nothing on kubernetes: they read what they may and report what they are refused. On docker and podman the engine check (`info`) runs before every command that reaches the engine, status, logs and cli included; `validate` runs it only when a check needs podman, and a podman that does not answer is one warning |

Every probe of a command runs before its first write, and the first refusal
stops the run, naming the missing permission and namespace (or the cluster, for a
cluster-scoped one), or giving a login hint when the cluster cannot be reached.
There is no skip flag. The Namespace is not among the probes.

A Secret named in an `existing` key must not carry a name `deploy` writes
itself, such as `<name>-config`: `validate`, `generate` and `deploy` refuse it
with exit 2 ([configuration.md section 9.2](configuration.md#92-kubernetes)).

**The namespace on deploy.** The deploy manifest carries no Namespace document
(`generate` emits one first, for a manual `kubectl apply`). After the
probes and before the apply, the tool reads the namespace (`get namespace <ns>`):

- it exists: nothing more, and no cluster-wide permission is asked;
- it is absent: `auth can-i create namespaces` is asked, and the Namespace is
  applied on its own, before the manifest. If this identity may not create it,
  the deploy stops with the namespace's name and who can create it (`kubectl
  create namespace <ns>`); a probe that cannot be answered (no login) is its own
  error;
- the read was refused (no `get namespaces`): the same probe. Allowed, the
  Namespace is applied; refused, a warning says the namespace could not be read
  and this identity may not create it, and the deploy carries on, since the
  first write stops it if the namespace is missing.

**The rollout wait.** After a successful apply the tool runs `kubectl rollout
status deployment/<name> --timeout=300s`. It is a convenience, and the change is
already applied: if kubectl refuses it (Forbidden) the tool prints a `[warn]` row
and exits 0; a timeout or a rollout that fails is an error, exit 1.

The `cli` key names the program: `docker`, `kubectl` or `podman` by default, and
any single program is taken, with an info line once per run when it is not the
standard one. A privilege-escalation wrapper (`sudo`, `doas`, `su` and the like)
is refused in the file: run `sudo solmq-conn-util ...` instead (for podman, with
`podman.rootful: true`). The command runs as an argv slice, never through a
shell, and every token, the context and kubeconfig included, is checked against
a safe charset.

**Podman scope.** Podman is rootless unless `podman.rootful: true` asks for the
rootful engine, which needs root. Resolved before the preflight, a non-root user
asking for rootful, root without it, a relative `XDG_CONFIG_HOME` and an
unresolvable home directory are refused (exit 2, nothing runs); a user runtime
directory that does not exist is a failure (exit 1). Rootless on Linux the tool
repairs the session `sudo`, `su` and cron strip, attaching `XDG_RUNTIME_DIR` and
`DBUS_SESSION_BUS_ADDRESS` to its own `systemctl --user` and `loginctl` calls
only. The deploy question about restarting a running unit comes first, so a
declined deploy changes nothing. After a yes (or when nothing asks) and before
anything is stored or written, a rootless deploy:

1. asks logind for your linger state (`loginctl show-user <uid>
   --property=Linger`; a probe that cannot run ends the deploy) and, when it is
   not `yes`, runs `loginctl enable-linger` for your own account, printing one
   `[info]` row. A refused enable ends the deploy with `sudo loginctl
   enable-linger <user>` for an administrator. When nothing changed and the unit is
   running, nothing is enabled or written;
2. for a numeric `runAs` other than `default` and id 0, asks `podman info` for
   your uid and gid maps and refuses an id outside them, with the `usermod`
   line for a range no other user holds and `podman system migrate`.

Secrets are replaced in one `secret create --replace` on podman 4.7 and newer,
and removed then created below that.

**Same podman as systemd.** systemd starts the unit with the podman its quadlet
generator belongs to, while `podman.cli` is what the tool's own `secret create`
runs. They must be the same file, or the secrets land in a store the unit does
not read. After the unit is written and systemd reloaded, and before any secret
is created or anything started, the deploy reads the unit's program
(`systemctl [--user] show <unit> -p ExecStart`), resolves it and `podman.cli`
(default `podman`) through PATH and links, and stops with exit 1 when they are
not the same file or either cannot be resolved. The error names both programs and
the fix (set `podman.cli` to the unit's program, or leave it out) and says the
unit is in place, no secret was created and nothing was started; run the deploy
again once it is fixed. A wrapper script differs from the program it runs and is
refused too.

**What a redeploy restarts.** The platform decides, and an unchanged deploy
changes nothing.

- Docker: the compose file carries a `solace-connector/deploy-sha256` label set
  from a digest of the file and every value the compose child receives (the
  credentials, the created stores, the stores digest). Compose recreates the
  container exactly when the label, or anything else in the service, changed, and
  leaves an unchanged one running; a stopped one is started.
- Podman: the unit is compared with the file on disk and, on podman 4.7 and
  newer, each secret's stored value is read back (`secret inspect --showsecret`)
  and compared with the one about to be written; below 4.7 every secret counts
  as changed. A running container is compared too: the unit digest label it
  carries and the secret ids it recorded against the unit about to be written and
  podman's store, so a deploy that failed half-way is redeployed next time (a
  read that fails counts as changed). Only a change is written, and only a change
  restarts an active (or `reloading`) unit.
  A unit that is not running is started. An unchanged, running unit is left
  alone, and the deploy says so and names `solmq-conn-util restart` for a restart
  anyway.
- Kubernetes does not restart pods when only `application.yml`, the status script
  or a store changed; follow such a deploy with `restart`.

**The redeploy question.** When a docker container is running and compose would
recreate it, or a podman unit is running and something changed, `deploy` asks
before anything is written:

```text
deploy: container solmq-connector is running and its compose file or credentials changed (or cannot be compared), so compose will recreate it -- continue? [y/N]
deploy: solmq-connector.service is running and the secrets solmq-connector-application.yml changed, so it will be restarted -- continue? [y/N]
```

Anything but `y`/`yes` exits 0 having changed nothing, so the next deploy asks
again. `--no-prompt` approves without asking, and with no terminal and no flag the
deploy fails with exit 1 naming it, so a CI job passes `--no-prompt`. Kubernetes
asks nothing, so `--no-prompt` there is accepted and ignored. A docker listing that
cannot be read is an error, exit 1.

The comparison includes the status account's password, which docker and podman
derive from the credentials and the container name, so it is stable until a
credential changes; rotating one rotates it, which is a change anyway. It is
random only when the deployment has no secret at all.

## 5. remove

```sh
solmq-conn-util remove --platform kubernetes -e env.yaml [--no-prompt] [--delete-namespace]
```

Tears down what `deploy` created, after asking. It derives what to delete from
the keys the env file states: nothing is rendered, no check runs, no credential
is resolved, no store opened and no workflow read, so a file holding just the
names is enough and a value `validate` would refuse elsewhere does not stop it
([commands.md](commands.md#what-each-command-reads-from-envyaml)). Each object
is the one `deploy` builds from those keys, under the name it derives, never
found by label, and one that is not there is not an error. A part the file
leaves out is left out, so a file other than the one used to deploy removes
what that file names, and an object it does not name stays.
`--delete-namespace` is Kubernetes-only: docker and podman have no namespace, so
`--delete-namespace` on those is a usage error (exit 2), never ignored.

```text
remove kubernetes: this tears down deployment solmq-connector in namespace prod -- continue? [y/N]
```

Anything but `y`/`yes` exits 0 having touched nothing. `--no-prompt` answers
this question and is required when stdin is not a terminal. It never removes a
namespace by itself: that takes `--delete-namespace` (below), and the namespace
question never fails a remove.

- kubernetes: `kubernetes.namespace` must be stated (exit 2 otherwise, before
  the question): it is where the instance was deployed. Then one names-only list goes to `<command>
  delete -f - --ignore-not-found`, after `auth can-i delete` of exactly its
  kinds, in this order:

  | Object | Deleted when the file states |
  |---|---|
  | Service `<name>` | `kubernetes.service.ports` with a port |
  | Deployment `<name>` | always |
  | claim `<name>-libs`, then its PersistentVolume | `kubernetes.libs.pvc.create`; the volume when that block names `nfs` |
  | Secret `<name>-image-pull` | a registry account in `image` (`user`, `pass`, `userEnv`, `passEnv`) |
  | Secret `<name>-stores` | a `tls.stores` entry the tool holds (`create` or `existing.pkcs12`) |
  | Secret `<name>-credentials` | a credential: a connection's username or password, the leader-election session's, a management user's or a store's password |
  | Secret `<name>-config` | always |

  A Secret named in `secrets.credentials.existing`,
  `secrets.imagePull.existing` or a store's `existing.secret.name` is yours and
  never deleted. When every
  credential is stated in a workflow file, which remove does not read, the
  credentials Secret is not in the list and stays (and keeps the namespace).
  No Namespace is in the list. Then the namespace
  gate runs, in this order, and nothing in it fails the remove (exit 0
  throughout; the namespace is kept with one `[warn]` row that says why):
  1. the cluster namespaces (`default`, `kube-system`, `kube-public`,
     `kube-node-lease`) are never removed;
  2. what is left in the namespace is listed with one read per namespaced kind,
     which needs `list` on every one of them. A listing that is refused, fails
     or cannot be read keeps the namespace. Anything the deployment does not own is kept
     and the occupants listed, on every path; the deployment's own objects -- the
     set just deleted -- are matched by kind and name, with what they own, so a
     ConfigMap that merely shares the Deployment's name is an occupant;
  3. `auth can-i delete namespaces` is asked before the question, so nobody is
     asked and then refused; a refusal, or no answer, keeps the namespace with a
     warning;
  4. an empty namespace is removed only on `--delete-namespace`. `--no-prompt`
     alone keeps it and prints why. On a terminal the namespace takes a yes, then
     its own name typed back; a "no" or a wrong name keeps it. With no terminal
     it needs `--no-prompt --delete-namespace` together, else it is kept with a
     warning that names the flags;
  5. `delete namespace <ns>`; if it fails the namespace is kept with a warning.

Each `kubectl delete` waits at most 300 seconds. When kubectl stops waiting, the
deletion has been asked for and goes on in the cluster: the remove says so and
exits 1. When it is the manifest delete, the namespace is kept without asking
and nothing after it is deleted. Run `remove` again to see whether it has
finished.

A remove can be repeated, and removing what is already gone exits 0. On podman
the unit's load state is read first: a unit systemd does not know is never
stopped; an `[info]` row says so, and a unit file left on disk is removed and
systemd reloaded. The secrets are deleted only after the unit is gone and the
engine confirms the container is gone; with no unit file they are the ones
`env.yaml` names. On docker the same check follows `docker compose down`, and on
both a container that is still there fails the remove.
- docker: `compose down` against `projectName`, with a compose file naming only
  the project and the `name` service; no credential or store source is needed.
  A `projectName` that is not a compose project name exits 2 before the
  question.
- podman: reads the deployed unit, stops it, removes it, reloads systemd, then
  removes by name the secrets env.yaml names (each credential's, the
  `application.yml` and status-script secrets, the logback one with
  `logging.syslog`, one per `tls.stores` entry the tool holds) and every secret
  the unit mounted, each once. With the unit already gone, a credential stated
  only in a workflow file is not known and its secret stays (`podman secret ls`
  lists it).

A podman redeploy removes every secret the previous unit mounted that the new
unit does not, a credential's too, after creating the new ones and before the
start. Any other secret a different `env.yaml` created and the current one does
not name is never looked for, so it stays, apart from what `podman remove`
removes above.
Remove it by hand: `podman secret rm <name>` (podman) or
`kubectl delete secret <name> -n <namespace>` (kubernetes).

## 6. start, stop, restart

```sh
solmq-conn-util restart --platform kubernetes -e env.yaml
```

| Platform | `stop` | `start` | `restart` |
|---|---|---|---|
| kubernetes | scale the Deployment to 0 | scale back to `replicas`, then wait for the rollout | `kubectl rollout restart`, then wait for the rollout |
| docker | `docker stop <name>` | `docker start <name>` | `docker restart <name>` |
| podman | `systemctl [--user] stop` | `start` | `restart` |

They read only the section's names and command line. Nothing is rendered, no
credential resolved, no store opened. `restart` is how the connector picks up a
rotated store or a changed `application.yml` where `deploy` does not restart it.

A stopped instance stays stopped until something starts it. On docker the
restart policy `always` (the default) starts the container again when the docker
daemon or the host restarts; `docker.restart: unless-stopped` keeps it stopped. On
podman a stopped unit stays stopped until the next boot, when it starts again
(a rootless unit with linger starts at boot). On kubernetes the Deployment stays
at 0 replicas.

On kubernetes `start` and `restart` then wait for the rollout (`rollout status`,
300s); `stop` does not. A wait kubectl refuses prints a `[warn]` row and the verb
exits 0, since the change is made; a timeout or failed rollout is exit 1.

## 7. status

```sh
solmq-conn-util status container    # what the engine knows
solmq-conn-util status application  # what the connector knows about itself
solmq-conn-util status all          # both, container first
```

| Word | Short | Answers | Read from |
|---|---|---|---|
| `container` | `cnt` | Is it up? How often has it died? Which image is running? | `kubectl get` / `docker container inspect` / `podman container inspect` |
| `application` | `app` | Is it active? Healthy? Are the workflows running? | the status script, run inside each instance |
| `all` | | both | |

The target word is required. Instances are every pod matching the Deployment's
name (pods are found by the Deployment's name, never by a label selector), or the
configured container name, narrowed with
`--pod` / `--container` (repeatable here) or widened with `--all`.

### 7.1 Container view

```text
=== kubernetes  prod / solmq-connector =====================
       NAME                             STATE                          READY  RESTARTS  AGE   IMAGE
[fail] solmq-connector-7d9f8c6b5-k8m1r  restarting (CrashLoopBackOff)  no     7         3d7h  solace/solace-pubsub-connector-ibmmq:2.13.0
[ ok ] solmq-connector-7d9f8c6b5-x2n4q  running                        yes    0         3d7h  solace/solace-pubsub-connector-ibmmq:2.13.0
[warn] deployment : solmq-connector  1/2 ready, 2 up-to-date, 1 available
       service    : solmq-connector  8090/TCP
--- summary ------------------------------------------------
[fail] status: 1 ok, 1 warn, 0 skip, 1 fail
```

Every row of a report carries a tag, or none when it only states a value. `[ ok ]` is
the expected steady state, `[warn]` is "exists, not there yet" and `[fail]` is "needs
intervention" (section 7.5 lists every condition). The report ends with a `summary`
line counting the tagged rows, and the exit code follows it.

| Column | Meaning |
|---|---|
| `STATE` | `running`, `exited`, `waiting`, `restarting`, `paused` or `unknown`, with the engine's reason (`CrashLoopBackOff`, `OOMKilled`) or exit code |
| `READY` (kubernetes) | the readiness probe, which runs the status script's `--health` mode, so `yes` means the connector reported `UP`. `n/a` when the pod has no probe |
| `HEALTH` (docker/podman) | the engine's healthcheck verdict: `healthy`, `unhealthy`, `starting`. `n/a` when the container declares none |
| `RESTARTS` | restart count. On podman it comes from systemd, since a quadlet restart recreates the container; `unknown` when systemd did not report it |
| `AGE`, `IMAGE` | how long it has run, and the image reference it is running |

On kubernetes the Deployment's replica counts and the Service follow the table.
The deployment row is `[ ok ]` when every replica is ready, `[warn]` when some are
not, and `[fail]` when none is. A read that fails becomes a `[warn]` row, not a failed run.

### 7.2 Application view

```text
=== kubernetes  prod / solmq-connector / solmq-connector-7d9f8c6b5-x2n4q ===
       leader-election mode  : active_standby
       leader-election state : active
[ ok ] health                : UP
       workflows
[ ok ]   0  : running
[ ok ]   9  : running
[warn]   10 : stopped
--- summary ------------------------------------------------
[ ok ] status: 3 ok, 1 warn, 0 skip, 0 fail
```

One section per instance, under a heading naming it (namespace / deployment / pod;
compose project / container; or the container alone). The workflows, connections and
health components are groups: their heading has no tag and their rows sit two columns
in, the tags staying in the first column.

| Line | From |
|---|---|
| `leader-election mode` | `env.yaml`, `leaderElection.mode` |
| `leader-election state` | `/actuator/leaderelection`: `active` or `standby` |
| `health` | `/actuator/health`: `UP`, or the status plus a `health-detail` line with the raw document. Once a `connections` block names the failing binder, that line is shown under `-d` only |
| `connections` | `/actuator/health`: one row per binder with its status and the first line of its error. Shown only when a binder is not `UP`, and then only those binders. `-d` lists every binder |
| `workflows` | `/actuator/workflows`: one `<id> : <state>` row per configured workflow, ordered numerically. A `running` row whose own health, bindings or binders are not `UP` names them in parentheses |

`running` means only that the workflow's bindings have started. A workflow can
read `running` while its MQ or Solace connection is still retrying. The row's
parentheses and the `connections` block show that case:

```text
[warn] health                : RECONNECTING
       connections
[warn]   mq-conn-1 : RECONNECTING  JMSWMQ0018: Failed to connect to queue manager 'QM1'
       workflows
[fail]   0 : running (mq-conn-1: RECONNECTING)
[ ok ]   1 : running
```

A `DOWN` instance answers `/actuator/health` with HTTP 503, which the script
cannot read. The script therefore reads the `solmq` health group first, which
answers 200 at any status. With a config that lacks that group, a `DOWN` instance shows no health row, and a `[warn]` row says
the health endpoint answered nothing. Redeploy and restart to add the group.

Each workflow is matched to its binders through the `binder:` keys of its
`input-N` and `output-N` bindings in the instance's config. A binding with no
`binder:` key is checked against every binder. A binder the health document
does not list is unknown and never marks a row. An instance whose status script lacks the
connection rows reports no connections until it is redeployed.

- A standby carries no workflow lines. That is the normal shape.
- Unconfigured slots (`N/A`) are filtered out. An active instance with every
  slot empty gets a note.
- An instance that cannot be reached still gets a section, with the failure as a
  `[fail]` row.
- On docker, a compose project that differs from `projectName` in `env.yaml`
  gets a `[warn]` row, since `remove` would then miss the stack.

### 7.3 Installing the status script

Every artifact the tool deploys carries the script. An instance deployed some
other way may not. The first application view that finds it missing asks once:

```text
status script missing on solmq-connector-7d9f8c6b5-x2n4q -- install it now? [y/N]
```

`--install` skips the prompt (required on a non-TTY). Declining skips those
instances: each gets a `[skip]` row saying the script is not installed, and the exit
code is 0 unless another row failed. With no terminal and no `--install` nothing can be
asked, so each of those instances is a `[fail]` row and the exit code is 1. `--install`, `--user` and `--management-port` apply to
the `application` and `all` views only; with `container` they are a usage error.

### 7.4 Flags

| Flag | Meaning |
|---|---|
| `--raw` | print each instance's health document in full under its section, as JSON, on lines of their own after the workflows. With `--output json` it is the `healthDocument` object. An instance whose script predates it gets a `[warn]` row instead. Not with the `container` view |
| `-d`, `--details` | add the enrichment lines below. Costs one sampling call (`kubectl top`, `docker stats`), and four more actuator calls and a `java -version` inside each instance; kubernetes needs a metrics API |
| `--all` | report every instance found by any of three keys together: the label `app.kubernetes.io/managed-by=solmq-conn-util` stamped at deploy, a part of the default instance name (`connector`), or the image's own name `solace-pubsub-connector-ibmmq` (last path element, no tag or digest): every namespace on kubernetes (a `NAMESPACE` column appears when they span several), every container on docker/podman, stopped ones included. If listing every namespace is refused it warns and looks in the env file's namespace. Needs no `env.yaml` but still a `--platform`. Not with `--pod`/`--container` |
| `-w`, `--watch` | re-render every 5s until Ctrl-C (exit 0); the 5s is the pause after each refresh, so a slow collection never shortens it. The previous report stays on screen while the next one is collected. On a terminal the screen is redrawn under an `Every 5s: ...` header; when stdout is not a terminal each refresh is appended under a `=== <time> ===` line, with no escape bytes. Every refresh is a whole report with its own summary, and the watch ends with 0 whatever the rows said. A refresh that fails is reported on stderr as a `[warn]` row naming the retry, and the next one still runs. The install prompt is asked at most once. Not with `--verbose` |
| `--output json` | one document on stdout, notes on stderr. Fields are a compatibility contract under `schemaVersion` (2: a podman instance's `restarts` is left out when systemd did not report it); empty fields are omitted. The rows and the summary are not printed, but the exit code still follows the `[fail]` rows the table would have shown. Not with `--watch` |
| `-v`, `--verbose` | one `::` step line per engine call on stderr, with its elapsed time in the text, instead of the spinner. Printed whether or not stderr is a terminal. With `--watch` it is a usage error (exit 2): the redraw owns the screen, so it would have no effect |
| `--pod`, `--container` | limit to these instances, by name or by index into the listed (alphabetical) order; repeatable |
| `--namespace` | kubernetes namespace (default: the deployment's) |
| `--management-port`, `--user` | the actuator port and account the script uses (defaults: the configured port, `solmq-status`) |

`--details` adds, per instance:

- Container side: the worker node, image digest, start time, CPU and memory
  against allocation, and the objects the pod or container references
  (Secrets, ConfigMaps, PVCs) with their presence, each instance as a group under
  the table. `image-expected` is a `[warn]` row, printed only when the running image
  differs from `env.yaml`.
- Application side: uptime, version, java, the config path the script read,
  heap against `-Xmx`, every binder in `connections`, and per-component health. A line whose source answers
  nothing is dropped. Without `-d` the script does not collect uptime,
  version, java or heap, so `--output json` omits them too.

```json
{
  "schemaVersion": 2,
  "platform": "kubernetes",
  "namespace": "prod",
  "workload": { "deployment": "solmq-connector", "ready": 1, "desired": 2, "upToDate": 2, "available": 1 },
  "instances": [
    {
      "name": "solmq-connector-7d9f8c6b5-x2n4q",
      "container": { "state": "running", "ready": "yes", "restarts": 0, "age": "3d7h",
                     "image": "solace/solace-pubsub-connector-ibmmq:2.13.0" },
      "application": { "leaderElectionMode": "active_standby", "leaderElectionState": "active",
                       "health": "UP", "workflows": [ { "id": "0", "state": "running" } ] }
    }
  ]
}
```

By default a spinner on stderr names the step in flight (`/ status script on
2 instance(s)  4s`) and is erased before the report. Under `-v` each instance
gets its own step line as its script finishes (`    :: status script pod-a 1/2 0.4s`),
then one line for the whole batch. The spinner appears only when stderr is
a terminal. Progress never changes stdout or the exit code, so
`status --output json > report.json` is the same bytes either way.

### 7.5 Exit code and cost

The exit code follows the rows. A `[fail]` row makes `status` exit 1, in the tables and
under `--output json` alike, and the summary's closing line is tagged `[fail]` then.
Otherwise it is 0. A watch ends with 0 when Ctrl-C stops it.

- **0**: no row failed. `[warn]` rows are findings, not failures: an instance still
  starting, a deployment short of replicas, a restart while serving, an image that
  differs from `env.yaml`, a missing metrics API, a stopped workflow or a binder that
  is down with no running workflow. A standby carries no tag, and a declined status
  install is a `[skip]` row.
- **1**: a `[fail]` row, which is what needs a person (the list below), or the run could
  not start (no instances, failed preflight).
- **2**: usage error, including `--verbose` with `--watch`, and an `env.yaml` that is
  missing, unreadable or invalid.

Which rows are `[fail]` and which `[warn]`:

| Condition | Row |
|---|---|
| running and ready (kubernetes), running and `healthy` or with no healthcheck (docker, podman) | `[ ok ]` |
| `starting`, `ContainerCreating`, `PodInitializing`, a pending pod, paused, running but not ready yet | `[warn]` |
| restarted while serving (RESTARTS above 0 on an instance that is otherwise `[ ok ]`) | `[warn]` |
| stopped: `exited`, dead or an unknown state | `[fail]` |
| a crash loop: `restarting`, or `waiting` with an error reason such as `CrashLoopBackOff`, `ImagePullBackOff` or `CreateContainerConfigError` | `[fail]` |
| unhealthy: the engine's own healthcheck fails | `[fail]` |
| deployment: all replicas ready / some / none | `[ ok ]` / `[warn]` / `[fail]` |
| image differs from `env.yaml`; compose project differs; no metrics API; a read that degraded | `[warn]` |
| application `health`: `UP` / another word / `DOWN` | `[ ok ]` / `[warn]` / `[fail]` |
| a running workflow whose own health, binding or binder is not `UP` | `[fail]` |
| a workflow that is not running | `[warn]` |
| a binder or health component that is `UP` / not `UP` | `[ ok ]` / `[warn]` |
| `leader-election` mode and state (`standby` included), `service`, uptime, version, java, config, heap, digest and the other values only read | no tag |
| the status script could not run, is not installed with no terminal to ask on, could not be installed, or is still missing after the install | `[fail]` |
| the status install was declined at the prompt | `[skip]` |
| the script's own notes and lines the parser did not know | `[warn]` |

| View | kubernetes | docker | podman |
|---|---|---|---|
| `container` | 1 `get pods` (+ `get deployment`/`get service`); no preflight | preflight + 1 `inspect` | preflight + 1 `inspect` + 1 `systemctl show` per instance (none when the podman scope cannot be resolved, which keeps podman's own count) |
| `application` | + 1 script run per instance, up to 4 at once; 1 install and 1 more run per instance missing the script | same | same |
| `-d` adds | 1 `top pod` + 1 `get` per referenced object | 1 `stats` + 1 `image inspect` per image | as docker |
| `--all` adds | nothing | 1 `ps` | 1 `ps` |

### 7.6 Instances this tool did not deploy

The container view needs nothing. The application view needs the script
(install it with `--install`) and a reachable actuator account:

```sh
solmq-conn-util status all --platform kubernetes --pod other-team-connector-0 \
  --namespace other-ns --management-port 9090 --user ops-readonly
```

The script finds the connector's config the way Spring does and reads the
account password from it; with no config it queries unauthenticated. A pod with
several containers and none named `connector` is reported at pod level only.

To run the script by hand:

```sh
kubectl exec <pod> -- sh /app/external/.status-script
docker exec <container> sh /app/external/.status-script --details
```

Without `--details` it skips uptime, version, java and heap, which saves four
actuator calls and a JVM start.

It always exits 0 and prints problems on stderr, so branch on its output
(`| grep -q 'state: active'`), not on `$?`. Run with `--health` it makes one
health call and exits 0 only on `UP`; that is what the probes and healthchecks
run.

## 8. logs

```sh
solmq-conn-util logs                                   # one instance, or a list to choose from
solmq-conn-util logs --tail 100
solmq-conn-util logs --pod 0                           # the first instance in listed order
solmq-conn-util logs --previous                        # what the last container printed before it died
solmq-conn-util logs --follow --pod solmq-connector-7d9f8c6b5-x2n4q
```

Prints what one connector instance wrote. Platform and instances resolve
exactly as for `status`. `--all` is not a `logs` flag.

| Flag | Meaning |
|---|---|
| `-f`, `--follow` | keep the log open until Ctrl-C (exit 0). Not with `--previous` |
| `--previous` | the previous container's log; kubernetes only, refused elsewhere |
| `--tail N` | the last N lines, a whole number from 0 to 100000; leave it out to read the whole log. `0` is a real request |
| `--since d` | a Go duration (`30s`, `10m`, `2h`), not a date |
| `--timestamps` | prefix each line with the platform's time |
| `--pod`, `--container` | one value, by name or by index. A second value is refused |
| `--namespace` | as `status` |

When several instances match and none is named, nothing is read. The matches
are listed as commands to paste back, with the flags already typed, on stdout, and the run
exits 2, with a `[fail]` row on stderr:

```text
$ solmq-conn-util logs --tail 50
[fail] logs kubernetes: 3 pods match and none was named
3 pods match; logs takes one. Run one of:

  solmq-conn-util logs --platform kubernetes --tail 50 --pod solmq-connector-7d9f8c6b5-abc12
  ...
or by index, 0-2 in the order listed:

  solmq-conn-util logs --platform kubernetes --tail 50 --pod 0
```

A `logs > app.log` against several replicas therefore puts this listing in the
file. Log lines go to stdout; the platform CLI's own diagnostics go to stderr.

By hand:

```sh
kubectl logs <pod> -n <namespace> -c connector --tail 100
docker logs --tail 100 <container>
podman logs --tail 100 <container>     # quadlet units are ordinary containers
```

## 9. cli

```sh
solmq-conn-util cli -e env.yaml                              # an interactive sh
solmq-conn-util cli -e env.yaml -- ls -la /app/external/libs # one command, then exit
echo hi | solmq-conn-util cli -e env.yaml -- cat             # stdin is attached when piped
```

Opens a shell in one instance, for the questions `status` and `logs` cannot
answer: did the truststore mount, what is in `/app/external/libs`, which
`application.yml` is loaded. Same resolution, program, preflight and picker
as `logs`; on kubernetes nothing is asked up front, and a refused exec is kubectl's
own message. The picker keeps a one-shot command behind its `--`.

- The shell is `sh`: the image is Alpine with busybox, and there is no `bash`.
- Everything after `--` reaches the engine as argv, never `sh -c`. A pipe,
  redirect or glob is refused; use an interactive session for those.
- An interactive run needs a terminal on stdin. Without one, `cli` refuses and
  names the one-shot form.
- Exit status: 2 for usage, 1 for an unreachable engine or a refused token,
  then the remote command's own status. The engines overload that status, so
  a non-zero exit means either the command failed or the session could not be
  established; the engine's stderr says which.
- On kubernetes the container is always `-c connector`. A foreign pod whose
  container is named otherwise is not reachable here; use `kubectl exec`.

| Path inside the container | What is there |
|---|---|
| `/app/external/spring/config/application.yml` | the configuration the process loaded |
| `/app/external/libs` | the jars `download jar` put there |
| `/app/external/classpath/truststores` | each selected store, under its store name |
| `/app/external/var/secrets` | the credentials |

## 10. download jar

```sh
solmq-conn-util download jar mq     [dir] [-e env.yaml] [--version v] [--omit-lib-file f] [--include-provided] [--url u] [-f]
solmq-conn-util download jar syslog [dir] [-e env.yaml] [--version v] [--omit-lib-file f] [--include-provided] [--url u] [-f]
```

Fetches jars over HTTPS from Maven Central into `<dir>` (default `./libs`), for
`libs.dir` (docker, podman) or `libs.pvc` / `libs.download` (kubernetes). It
reads `env.yaml` for the `image` block only, and a missing file is not an error.

| Set | Seed | For |
|---|---|---|
| `mq` | `com.ibm.mq:com.ibm.mq.jakarta.client` (JMS 3.0) and its dependencies | the IBM MQ connection |
| `syslog` | `net.logstash.logback:logstash-logback-encoder` and its dependencies | `logging.syslog.protocol: tcp` |

**Resolution.**

1. The seed resolves to `--version`, or to its latest stable release. For
   `syslog` without `--version`, it is the newest 8.x for a connector 2.x
   image and the newest release otherwise; the `seed:` line says which.
2. Every dependency is pinned to the version the seed's own POM declares. One
   that cannot be resolved falls back to its latest stable and is reported
   under `fallback`.
3. Each dependency is compared with the image's jar list and **omitted** when
   the image ships it at an equal or newer version (Maven ordering: `Final`
   equals the release, `SP` is above it, `rc`/`alpha`/`SNAPSHOT` below). The
   seed is never omitted. Every omission is reported.
4. Each jar's `.sha1` sidecar is fetched and checked before the file lands. A
   mismatch or a missing sidecar on a Maven-resolved jar fails that artifact.

With no `--version` the exact files change over time. Pin one in scripts.

**The image jar list.** Built-in lists are captured from connector images and
each describes a range: 2.13.0 (2.10.0 and later, before 3.0.0), 3.1.0 (3.1.0
before 3.2.0), 3.2.0 (3.2.0 and later). The command picks the list whose range
holds the `image.tag` you deploy and prints it (`omit list: ...`). When none
does (a 3.0.x, `latest`, a digest, another image) it warns that omissions are
judged against the nearest list. With no `env.yaml` the newest list is used.

For a custom image, capture its list and pass it:

```sh
docker run --rm --entrypoint sh <your-image> -c 'find / -name "*.jar" -not -path "/proc/*" 2>/dev/null | xargs -n1 basename | sort' > omit-lib-file.txt
solmq-conn-util download jar mq --omit-lib-file omit-lib-file.txt
```

| Flag | Meaning |
|---|---|
| `[dir]` | destination, created if missing; default `./libs` |
| `--version v` | pin the seed release |
| `--omit-lib-file f` | a jar list that replaces the built-in one entirely; an empty file omits nothing |
| `--include-provided` | skip the omission check and download the whole closure |
| `--url u` | repeatable; download exactly these URLs, with no resolution and no omission. A `.sha1` sidecar that 404s leaves the jar written but reported `unverified` |
| `-f`, `--force` | overwrite an existing file; never reaches a jar the omission check dropped |

https is mandatory on every hop. sha1 proves integrity, not authenticity; for a
regulated environment vendor the jars yourself or use `--url` against a mirror
you verified.

Notes:

- The `mq` seed is always the Jakarta client. `com.ibm.mq.allclient`
  (`javax.jms`) cannot serve the connector, and both on one classpath clash.
- The image already ships an encoder (2.x: 8.0, 3.x: 9.0), so `download jar
  syslog` leaves two copies across the classpath. Verify tcp syslog loads in
  your deployment, or pin with `--version` or `--url`.
- The `mq`/`syslog` sets contact Maven Central even when every file exists;
  `--url` checks for an existing file first.

## 11. What gets generated

For the meaning of the connector's own keys, see the connector documentation.
This is what the tool decides for you.

**`generate config`**: one multi-binder `application.yml` with deduplicated
binders, numbered workflows, the mandatory `undefined` binder (always last),
derived destination types, auto durable subscription names, the TLS wiring,
`spring.main.sources` on every MQ binder, the configtree import, the
`solmq-status` account, and the fixed management exposure. Stores are referenced
at `/app/external/classpath/truststores/<name>` and credentials as
`${NAME}`, so the document runs only where a platform mounts them.

**Every platform** also ships the status script at
`/app/external/.status-script` and labels the instance with
`solace-connector/le-mode`. `solace-connector/role: active` is added for
`standalone` and `active_active`, where the artifact already knows; under
`active_standby` the role is left to run time. When an MQ binder uses TLS,
`JAVA_TOOL_OPTIONS=-Dcom.ibm.mq.cfg.useIBMCipherMappings=false` is set. With
`logging.syslog`, a `logback-spring.xml` and `LOGGING_SYSLOG_*` variables are
added.

| Platform | Artifacts |
|---|---|
| kubernetes | a Namespace (`generate` only); a Secret `<name>-config` (`application.yml`, the status script and, with syslog, the logback config, `subPath` mounts, mode 0400); a Deployment with a `tcpSocket` liveness probe and a readiness probe running `--health`; an optional Service; the `<name>-credentials` and `<name>-stores` Secrets; any libs PV/PVC |
| docker | a `docker-compose.yml`: `application.yml` and the script as environment-provider `secrets:` read from `_GEN_` variables `deploy` sets (the file holds no text of them), credentials the same way, bind mounts for stores and libs, a healthcheck, and the stores digest label |
| podman | a `.container` quadlet unit mounting everything from podman's secret store, which `deploy` fills |

## 12. Shell completion

```sh
solmq-conn-util auto-complete bash|zsh|fish|powershell
```

Prints a completion script for verbs, targets, flags, a path after `-e`/`-o`
and a directory after `examples`. It is rendered from the command model in the
binary, so re-run it after upgrading. Install per shell:

```sh
# bash: add to ~/.bashrc
source <(solmq-conn-util auto-complete bash)

# fish: writing the file is the install
mkdir -p ~/.config/fish/completions
solmq-conn-util auto-complete fish > ~/.config/fish/completions/solmq-conn-util.fish

# zsh: the file must be named _solmq-conn-util and sit on $fpath before compinit
mkdir -p ~/.zsh/completions
solmq-conn-util auto-complete zsh > ~/.zsh/completions/_solmq-conn-util
#   in ~/.zshrc, ahead of compinit:  fpath=(~/.zsh/completions $fpath)
```

```powershell
solmq-conn-util auto-complete powershell >> $PROFILE
```

| Shell | Gotcha |
|---|---|
| bash | `/etc/bash_completion.d/` is read only where the bash-completion package is installed; the `source` line needs nothing |
| zsh | `compinit` caches: `rm -f ~/.zcompdump* && exec zsh` |
| fish | `solmq-conn-util auto-complete fish \| source` covers the current session |
| PowerShell | `\| Out-String \| Invoke-Expression` is the current session only |

The scripts complete the command named `solmq-conn-util`. Rename a downloaded
release binary (`solmq-conn-util-linux-amd64`) to that name, or completion will
not fire.
