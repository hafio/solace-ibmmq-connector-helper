# solmq-conn-util design notes

> [!WARNING]
> **Not a supported Solace product.** `solmq-conn-util` was created by Solace
> Professional Services and is supported only by Solace Professional Services --
> not by Solace Support. For help with this tool, contact your Solace
> Professional Services representative rather than opening a Solace Support
> case. This notice covers this tool only, not the Solace PubSub+ Connector for
> IBM MQ that it configures and deploys.

Why the tool behaves the way it does. This is for someone changing it or judging
a change. For using it, read [getting-started.md](getting-started.md),
[configuration.md](configuration.md) and [operations.md](operations.md). For
building and releasing it, read [DEVELOPMENT.md](DEVELOPMENT.md). For what is
shared with the sibling `solace-util` on Docker, Podman and Kubernetes, read
[parity.md](parity.md).

## Contents

1. [Architecture](#1-architecture)
2. [CLI](#2-cli)
3. [Deploy execution](#3-deploy-execution)
4. [Kubernetes](#4-kubernetes)
5. [Docker](#5-docker)
6. [Podman](#6-podman)
7. [Container posture](#7-container-posture)
8. [TLS](#8-tls)
9. [Secrets](#9-secrets)
10. [Status, logs and cli](#10-status-logs-and-cli)
11. [download jar](#11-download-jar)
12. [Runner seams](#12-runner-seams)
13. [Open questions against the 3.2.4 reference](#13-open-questions-against-the-324-reference)

## 1. Architecture

**Layered core.** The CLI (`cmd/solmq-conn-util`) is a thin shell over
`internal/gen`, which ties parse, validate, consolidate and render together.
Packages: `scan`, `spec`, `consolidate`, `tls`, `render`, `deploy`, `dockergen`,
`podmangen`, `runner`, `validate`, `examples`, `gen`, `libs`, `statusscript`,
`statusreport`, `yamlwriter`, `logback`, `storebuild`, `storescript`.
`certfixture` mints certificates, keys and JKS files for tests only.

**Byte-for-byte output.** `application.yml` and every artifact come from a
deterministic ordered emitter, not generic YAML marshaling, which would re-sort
keys. Regenerated files diff cleanly and match the golden fixture exactly.
The artifacts are written by the shared module's renderers: `compose.File.Render`,
`quadlet.Unit.Render` and `kubernetes.Manifest.Render`. Each is fed one
`workload.Spec` built from the module's keys (`spec.DockerSet`, `PodmanSet` and
`KubernetesSet`, then envblock's `Spec`), and `dockergen`, `podmangen` and
`deploy` add the tool's own parts: the identity (`spec.Owner`), the le-mode and
role labels, the digest labels, the Java and syslog environment, the secrets,
configs and mounts, the health check, and on kubernetes the pod template. The
module states the posture, quotes every string it writes (on compose with every
`$` doubled), writes the five ownership labels everywhere, and holds every value
to the sink's grammar before it writes a byte; a refusal lists every problem
and stops `validate`, `generate` and `deploy`. Nothing in `env.yaml` is expanded from the
environment the tool runs in: a `${VAR}` is passed on as written, or refused
where the key has a grammar
([configuration.md section 3](configuration.md#3-variable-references)).
Credentials alone come from the environment, through their `-env` names.

**One folder is one connector instance.** The connector binds workflow ids 0 to
19 before release 3.2 and 0 to 99 from 3.2, and silently ignores anything higher.
One workflow past the cap would generate, deploy and never run, with nothing
saying why. The tool therefore refuses a folder over the cap instead of warning.
The release comes from `image.tag` alone, as its leading `major.minor`. Which
flows belong together is a deployment decision: an instance shares one leader
election, one credential set and one resource budget, so the tool never splits a
folder for you.

**Workflow ids follow byte order.** Files are numbered in the order `LC_ALL=C
ls` lists them, so the ids are identical on every machine. A UTF-8 locale can
order punctuation differently. Earlier releases sorted numerically, which is why
an unpadded folder renumbers on upgrade.

**Solace topic sources are an error, not a warning.** The connector's Solace
consumer binds to an endpoint. A topic source generates, deploys and starts
cleanly, then never consumes, with nothing in the output saying why. Producing
to a Solace queue only warns: it works, it just couples the flow to one
endpoint against publish-subscribe practice.

**Transforms live in the workflow file.** Workflows are numbered by sorted file
name, so only the file knows which `<N>` it becomes. A workflow file is parsed
leniently, and `env.yaml`, though strict, passes any key of a connector block
on as a connector property, so a transform in any other place would be dropped
silently or reach the connector as a stray property. Every
key beginning `transform` outside a workflow file's top level is therefore an
error.

**`env.yaml` is decoded strictly.** A key the tool does not read is an error
naming it, so a typo, or a key a release renamed, fails the load instead of
being dropped while the file says otherwise. No key is kept only to refuse it
by name: a retired key is an unknown key like any other, and
[migration.md](migration.md) lists them. The blocks of connector properties
(`connections.<name>.solace`, `.mq`, `leaderElection.session`) are the
exception, since the connector owns that vocabulary. The keys shared with
`solace-util` are the shared module's typed blocks: the tool fills their
defaults before the module's check and runs its own rules after it.

**Durable subscription names** are UUIDv5 (namespace
`6ba7f4e2-9c1d-5a3b-8e47-2f9a0c7d13e5`, key = `conn-name || queue-manager ||
topic || file-basename` joined by `0x1F`). The file name is part of the key, so
renaming a workflow file orphans its old subscription.

## 2. CLI

**Terminal help is shorter than the docs.** `-h` lists one line per verb; each
verb's page carries its flags and examples. Aliases work everywhere but appear
only in the generated reference, never in terminal help or TAB completion. The
completion menu lists the canonical verbs only, so an alias is a convenience for
people who already know it.

**Platform short spellings** (`kube`, `dk`, `pm`) are resolved before anything
reads the value, so errors name the `env.yaml` section, not the spelling. `kube`
is in common use; `dk` and `pm` are this tool's own, which is why the docs list
them.

**Prompts never block a non-TTY.** The platform menu, the `status` install
confirmation, the `remove` confirmation and an interactive `cli` session all fail
immediately when stdin is not a terminal, naming the flag that replaces them.
A CI job that hangs on a hidden prompt is worse than one that fails with a
message. One prompter from the shared `confirm` package serves every question in
a run, so it holds the run's single stdin reader and the `cli` terminal check
agrees with the prompts.

**`validate` reports everything; `generate` fails fast.** `validate` is the
linter and must surface every error `generate` or `deploy` would hit, TLS store
files included. `generate` stops at the first error and writes nothing, with
one exception: the keys shared with `solace-util` are checked by the shared
module as one list, and every command prints that whole list before it stops,
so a file with three wrong shared keys is fixed in one pass. Its
output is buffered, so a failed run never leaves a half-written `-o` file.

**Exit codes are 0, 1 or 2**, except for `cli`. 2 means the tool refused before
acting because of what it was given: the command line, `env.yaml`, the files and
variables it names, or the platform it selects. 1 means something ran and
failed, or the live system said no. Once a session or command runs
inside the instance, its own status is passed back. The engines overload that
status: `kubectl exec` reports an unreachable pod and a failing command with the
same code, and docker adds 125, 126 and 127. `cli` does not guess between them;
the engine's stderr says which it was.

**The connector container is always named `connector`.** Every kubernetes `exec`
and `logs` argv names it with `-c`, built from the constant, never from
discovery. A pod with a sidecar cannot have the wrong container read, and a pod
without a `connector` container fails loudly. The cost is that a foreign pod
whose container is called something else is not reachable this way. Docker and
podman default `name` to the same word.

**One instance resolver.** `status`, `logs` and `cli` share
`cmd/solmq-conn-util/instances.go` for platform and namespace resolution, the
safe-token checks, command parsing and discovery. A debugging set of verbs that
disagreed about which instance they meant would be worse than any one alone.
Because the container name is a constant, naming an instance costs no extra
query.

**`logs` and `cli` read one instance.** When several match and none is named,
they print the matching commands, ready to paste, on stdout and exit 2 with a `[fail]`
line on stderr: the request was ambiguous. A guess or an interleave would be worse than a
list.

## 3. Deploy execution

**Never a shell.** The shared clients run the command line each section's
`cli`, `context` and `contextFile` build through an argv slice: each value is its
own entry, so a context file holding a space is one argument (which the check
refuses), never split again. A refusal names the key the entry came from (`docker.context`,
`kubernetes.contextFile`), not an argv index. The shared clients (`kube`,
`containercli`, `podman`, `systemd`), built from the `runner.Setup` the tool hands in,
build every command line and run it. A `cli` key takes any single program, a bare name
or an absolute path with no whitespace, shell or control character and no leading `-`;
it is run directly and the client says so once when it is not the standard one. A
privilege-escalation wrapper is still refused, and a refusal is a usage error (exit 2).
A program that is not on `PATH` reads `x: not found on PATH`.

**Authority lives with whoever runs the command.** There is no flag that approves a
program: any program is taken, and the tool says aloud when it is not the standard
one, so nothing hides. A privilege-escalation wrapper such as `sudo` is refused, in
the file as anywhere: elevate the tool (`sudo solmq-conn-util ...`), not the commands
it issues. `env.yaml` is still
executable configuration: its command line runs with your privileges, and its
context decides where, so review it like a Makefile. `generate` is the dry run.

**Preflight is read-only and asks for the least it needs.** Docker and podman run
`info`. Kubernetes asks `auth can-i` only for what the command is about to write:
`create` (deploy) of each kind the manifest holds (deployments, secrets -- always,
for the config Secret -- and, when written, services, persistentvolumeclaims, and
cluster-wide persistentvolumes), `delete` (remove) of exactly the kinds in the set
it derives from the env file (so an identity whose Role covers only what was
deployed passes), `patch deployments/scale` for start and stop (what `kubectl scale`
writes) and `patch deployments` for restart. `status`, `logs` and `cli` are not
probed at all on kubernetes: they read what they may and report what they are refused, so a
read-only account is never turned away by a question. Every probe of a command
runs before its first write, and the first refusal stops it. The namespace is not
among them: the namespace flow asks `create namespaces` only when it is absent.
There is no skip flag: the real command would fail anyway.

**Secret material crosses on stdin, never argv**, and is never logged. Podman
secrets, kubernetes manifests and the compose file all travel that way.

**`remove` asks before it probes.** It names what it will tear down, with the
namespace or container name, because a run against the wrong `env.yaml` looks
identical until you read that line. Declining exits 0 having read nothing.

**`deploy` asks before it restarts something that is running.** On docker and
podman, a deploy that would recreate or restart a running service whose artifact
or secrets changed asks first, through the same prompter `remove` uses
(`confirmRedeploy`). A "no" exits 0 having written nothing, so the next deploy
asks again. `--no-prompt` approves without asking, and with no terminal and no
flag the deploy fails with exit 1 naming it. An unchanged deploy asks nothing.
Kubernetes asks nothing: `kubectl apply` and the rollout decide, so `--no-prompt`
is accepted there and ignored, as on every platform a command takes it on.

**The namespace is never in the manifest `remove` deletes, and the deploy creates
it only when it is absent.** Deleting a Namespace cascades. A namespace holding
anything the release does not own is never removed, on any path, with or without
`--delete-namespace`. The gate (`kube/nsgate`) runs after a successful remove in a fixed
order: cluster namespaces are protected; the listing and the occupants (this
release's objects are passed by kind and name, with what they own); then the
permission to delete namespaces, probed before anyone is asked; then, on a
terminal, a yes and then the typed namespace name, because consenting to a
deployment's removal is not consenting to the namespace's (`--no-prompt` alone
keeps the namespace; `--no-prompt --delete-namespace` goes straight on); then the
delete. Nothing in the gate fails the remove, which has already succeeded: a
refusal, a listing that cannot be read, an occupant, a declined question, no
terminal to ask on (`--no-prompt --delete-namespace` answers it) and a failed
delete each keep the namespace with one `[warn]` row and exit 0. The deploy manifest
carries no Namespace document either (`generate` still does, for a manual apply):
the namespace is read, and only an absent one is created, on its own, when this
identity may.

**Teardown deletes what the file names, workload first.** Only `validate`,
`generate` and `deploy` need the whole env file. `remove` decodes it strictly,
runs neither the shared module's check nor the tool's own rules, reads no
workflow and renders nothing; it derives the objects `deploy` builds from the
keys the file states (`gen.KubernetesRemoveSet`, `gen.PodmanRemoveSecrets`,
`dockergen.Teardown`) and hands kubectl their kinds and names alone
(`deploy.Refs`, written by the module's `kubernetes.Manifest.Refs`). A part the file leaves out is left out, never an error, so
a file other than the one used to deploy removes what that file names, and the
permission probes ask only for the kinds in the set. `--ignore-not-found`
makes a missing object no error, and a Secret the file names as the
operator's (`secrets.*.existing`, a store's `existing.secret`) is never in the
set. The namespace is the one key past the name it requires: deleting in the
context's namespace on a guess could reach another instance, so it is checked,
with the names, before the confirmation is asked. kubectl deletes documents in
file order and waits on each; `kubernetes.io/pvc-protection` holds a claim
while a pod still mounts it, so the Service and the Deployment go first and the
claim after, its PersistentVolume right behind it.

## 4. Kubernetes

**`deploy` does not restart pods.** `application.yml` and the status script are
mounted from the config Secret `<name>-config` with `subPath` (mode 0400), and
kubernetes never refreshes a `subPath` mount when its Secret changes, which also
keeps the status password a pod started with in step with the connector's own
copy. The `restart` verb exists for this:
it runs `kubectl rollout restart`. After a deploy, start and restart the tool
waits for the rollout (300s). The wait is a convenience: a refusal warns and the
command succeeds, a timeout or failed rollout is exit 1.

**Everything is named after `kubernetes.name`.** `<name>-config`,
`<name>-credentials`, `<name>-stores`, `<name>-image-pull`, `<name>-libs`. A
Deployment name is unique in its namespace, so these are too. Earlier releases
let each object take its own name, and two instances given the same one shared
it: each deploy overwrote the other's credentials, either `remove` deleted them
for both, and a shared libs claim made `remove` hang on `pvc-protection`. A
PersistentVolume is cluster-scoped, so its name also carries the namespace.
`spec.CreatedNames` lists them by kind and name (Deployment, Service, each Secret
-- the config Secret included -- the claim), the list that `validate` holds to 63 characters;
`gen.KubernetesRemoveSet` is the ones the env file makes, the list `remove`
deletes and passes to the namespace gate as its own, so another kind of object
that merely shares a name, or one of ours the file no longer names, still keeps
the namespace.

**Liveness and readiness are different checks.** Liveness is a `tcpSocket` probe
on the management port, because it decides whether kubelet restarts the
container, and a slow downstream must not become a restart loop. Readiness execs
the status script's `--health` mode, so `READY` means the connector reported
`UP`. The docker and podman healthchecks run the same mode, so the verdict means
the same thing everywhere.

**Credentials are a volume, never `envFrom`.** The Secret mounts at
`/app/external/var/secrets`, `0400`, and Spring reads it as a configtree. The
pod sets `automountServiceAccountToken: false`, since the connector never calls
the API and the token would land in the same tree. The files belong to root, so
`fsGroup` (the run-as gid) is what makes them readable to a non-root uid.

**`generate --platform kubernetes` embeds secrets.** The manifest has to be
complete for `kubectl apply`, so the credentials Secret and every store the tool
holds are rendered into it. With `-o` the file takes the mode the umask
gives a new file, like a shell redirect (0644 under 022), so set `umask 077` first on a
shared host. The other platforms never write a credential to disk.

**The image-pull Secret follows the file.** The tool builds `<name>-image-pull`
only when `image.user` and `image.pass` are set, and a Secret named in
`secrets.imagePull.existing` is used as named, never overwritten. Setting both
is refused by the shared module's check, so neither silently wins. The registry
account stays optional in `env.yaml`.

**A store kept in a Secret you manage** (`existing.secret`) is read by the pod
directly. `deploy` checks that the Secret holds every key the pod reads before
applying, because `validate` cannot see the cluster. The tool never writes or
deletes such a Secret.

**The credentials Secret follows the file.** The tool builds
`<name>-credentials` whenever the config names a credential, unless
`secrets.credentials.existing` names a Secret you manage. There is no switch to
forget: without the Secret the connector would still start, since the
configtree import is optional, and fail later against whatever it could not
authenticate to.

**`host-gateway` fails `validate` and is left out elsewhere, and there is no
`cpuset`.** A pod has no static host address, and `hostAliases` takes an
address only, so the entry cannot be applied. `validate`, whose job is to say
what will not be applied, fails on it. One `env.yaml` serves every platform, so
an entry meant for docker and podman does not block `generate` or `deploy` of
the `kubernetes` section: they leave it out of the Deployment without a word.
A pod spec has no field that pins to cores, so `kubernetes.resources` has no
`cpuset` key, and the strict decoder refuses one instead of dropping the
pinning you asked for.

## 5. Docker

**The compose file is handed to compose on stdin.** It holds the names of the
generated files and none of their text, since `application.yml` carries the status
account's password; `deploy` never writes it. `generate -o` writes it for a
hand run, with the umask's mode, which then needs the `_GEN_` file variables set.

**Every generated file is a compose secret read from a `_GEN_` variable.**
`application.yml`, the status script, the logback config and the stores script are
set, as text, in the environment of the compose child only (`_GEN_APPLICATION_YML`,
`_GEN_STATUS_SCRIPT`, `_GEN_LOGBACK`, `_GEN_STORES_INIT`), next to the created
stores, and taken into the deploy digest, so a changed file is noticed and the
redeploy question is asked. The prefix is reserved for the tool, so no credential or
created store can take one. Each must fit one environment variable (131072 bytes on
Linux, 32767 characters on Windows); `validate`, `generate` and `deploy` refuse one
that does not, naming the file.

**Secrets use compose's environment provider** and the long `secrets:` syntax.
The short form always lands at `/run/secrets/<name>`, and the connector reads
only `/app/external/var/secrets/`. The CLI injects each value into the compose
child process only. Requires Compose v2.23.1 or newer.

**A created store rides in an environment variable, base64.** Docker has no
secret store for a binary file, and an environment variable cannot hold NUL
bytes. The service starts through `/app/external/.stores-init`, which decodes
every such store into a `tmpfs` at `/app/external/classpath/truststores` on
every start and then runs the image's own command. Setting `entrypoint:` drops
the image's command, so the compose file carries it as `command:`; `deploy`
compares that with the image the engine reports and refuses an image that starts
any other way. A store too large for one environment variable (131072 bytes on
Linux, 32767 characters on Windows) fails the deploy by name.

**The `deploy-sha256` label makes compose recreate on any change, and tells
`deploy` whether it will.** Compose compares a service's configuration, which
covers the file but not the content of a secret, so a rotated credential would
leave the old container running. `deploy` computes one digest of the file and
every value the compose child receives (`containercli.ComposeDigest`), hands it
to compose in `_GEN_DEPLOY_SHA256`, and the file writes it as the
`solace-connector/deploy-sha256` label. Compose therefore recreates exactly when
something changed and leaves an unchanged container alone, and `deploy` always
runs a plain `up -d` and lets compose decide. Before `up` it lists the running
containers (`ps --filter status=running`, matched by exact name in Go) and, for a
running one, reads that label off `container inspect`: a different label, a
missing one (a container an earlier build created) or a failed inspect counts as
changed, and `deploy` asks first. A listing that cannot be read is an error, exit
1, since the deploy could not say whether it would restart a running service. The
digest holds the status account's password, which is derived from the credentials
and the container name (see the `solmq-status` password below), so it is the same
on every render until a credential changes and an unchanged redeploy is a no-op.

**The `stores-sha256` label makes compose recreate on store change.** The stores
are not in the compose file, so compose's own change detection cannot see them.
The label carries a digest of every selected store's bytes, so `compose up`
recreates the container exactly when one changed. A bind mount pins an inode, so
a store replaced in place needs that recreate, not a restart.

**The healthcheck is exec form and never restarts.** Exec form gives compose no
shell string to reinterpret. What to do about an unhealthy instance stays yours.

**`projectName` is declared in the file.** Without `name:` compose names the
project after the directory, which would make `status`'s grouping an accident of
where `env.yaml` lives. Compose resolves `-p`, then `COMPOSE_PROJECT_NAME`, then
the file, so an exported variable silently wins. `container_name` is host-unique
regardless of project, so two stacks need different `name` values too.

**`resources` uses the engine's grammar, not Kubernetes'.** Docker reads a
memory size as `<n>[b|k|m|g]` and takes the `i` of `1Gi` as a malformed unit,
so `memory` is checked against that grammar and `1Gi` is refused with the fix.
`cpu` is a quota in the same sense as on Kubernetes, but a plain number, since
neither engine reads `500m`. `cpuset` is a separate key because a quota limits
CPU time and does not choose cores; pinning needs both.

**`extraHosts` is written as `host:ip`.** Compose, docker and podman all split
at the first colon, so a bare IPv6 address survives. The `host=ip` separator
needs Compose 2.24.1, above the Compose 2.23.1 floor.

**Docker has no host probe for `resources`.** `docker.context` can name a
remote engine, and `docker` may be podman's docker shim, so the host this tool
can inspect need not be the host the container lands on. An answer from the wrong machine is worse
than none, so the engine reports an unmet limit when it creates the container.

**`name` is a DNS label; `projectName` takes compose's own rule.** The project
name is a key both tools share, so the shared module checks it, with compose's
grammar: lower-case letters, digits, `_` and `-`, starting with a letter or
digit. The container name stays a DNS label, the grammar of every other name in
the spec.

**Bind-mount sources are checked before `up`.** Compose creates a missing bind
source as an empty directory, so the connector would start without its store and
the directory would then sit where the PKCS12 belongs. A directory found there is
refused for the same reason.

## 6. Podman

**Everything the connector reads from a file comes from podman's secret store.**
A quadlet unit cannot inline content, and writing files beside `env.yaml` would
leave the status password on disk. `deploy` loads credentials, `application.yml`,
the status script, the logback config and every selected store as secrets, on
stdin, and writes only the `.container` unit. `libs.dir` is the one `Volume=`.
Secrets are named `<name>-<role>` so `deploy` can delete the ones a spec stops
mounting and `remove` can delete them all by name: those env.yaml names and
those the deployed unit mounts, read before it is removed, without a workflow.

**`target=` is an absolute path.** Given a bare name podman places a mount secret
under `/run/secrets`, and the connector reads credentials only from
`/app/external/var/secrets/`. Requires podman 4.6 or newer.

**Rootless is the default, and rootful is asked for.** `podman.rootful: true`
deploys the rootful engine and needs root; `rootless.Decide` (the shared
`rootless` package) refuses a non-root user who asks for it and root who does not,
since deploying on behalf of a rootless user needs a key naming the user and a way
to run podman as them, which is not built. The mode and the directory come from
one decision, so they cannot disagree. Both are refused as usage errors (exit 2)
before the preflight.

**The unit directory is not configurable.** systemd scans only
`/etc/containers/systemd` (rootful) and the user's config directory under
`containers/systemd`, so the deploy derives the directory from the mode:
`podman.QuadletDir` takes `$XDG_CONFIG_HOME` or `$HOME/.config`, as podman's own
generator does, and refuses a relative `XDG_CONFIG_HOME` and an unresolvable home.
A key could only name a directory systemd ignores or the account cannot write.

**Rootless needs a session, and linger.** `sudo`, `su` and cron strip
`XDG_RUNTIME_DIR` and the bus address, which `systemctl --user` and `loginctl`
need. `runner.ResolveQuadletScope` has `rootless.UserSession` derive what is
missing (and refuse a runtime directory that does not exist, exit 1), and the scope
carries the result as `Cmd.Env` for those calls alone: nothing is set
process-wide, and podman's own calls never carry it. Without linger the user's
manager stops at logout and starts nothing at boot, so a rootless deploy asks
logind (`systemd.ShowLinger`) after the preflight and before any write, and turns
it on for the user's own account (`systemd.EnableLinger`, which needs no
privilege). A refusal ends the deploy with the `sudo loginctl enable-linger <user>`
an administrator runs. `validate` changes nothing, so a user that does not linger
is a host error there.

**`restart` takes systemd's words.** The value lands in the unit as `Restart=`.
systemd never restarts a unit you stopped, so its `always` is what compose's
`unless-stopped` means; `unless-stopped` itself is an error on podman, since
systemd would ignore it and never restart the connector.

**Restart counts come from systemd.** Under quadlet a restart recreates the
container, so podman's own `RestartCount` reads 0 forever. `status` asks
`systemctl show -p NRestarts`. Where systemd cannot answer (`systemd.ParseNRestarts`
refuses an empty or negative answer, the scope is refused or the client cannot be
built) the count of the deployment's own instances is unknown, not the container's 0,
which would read as "never restarted": `unknown` in the table, a detail row saying
systemd did not report NRestarts, no `restarts` field in the JSON, and never `[warn]`.
A container `--all` lists that `env.yaml` does not name keeps the engine's count.

**`deploy` compares, asks, writes, then restarts only what changed.** Podman
copies a mount secret into the container when it creates it, so only a new
container sees the configuration this deploy loaded, and `daemon-reload` never
restarts a unit. Nothing is written before the answer:

1. The podman version is read first. The rendered unit is compared with the
   file on disk (a missing one is a change), and on podman 4.7 and newer each
   secret's stored value is read back (`podman.SecretData`, `secret inspect
   --showsecret`, the release that also brings `secret create --replace`) and
   compared exactly (`podman.SecretMatches`); a missing secret or a failed probe
   is a change. Below 4.7, or with a version that cannot be read, every secret
   counts as changed and none is probed. No digest of a value is written as a
   label, since a label goes on `secret create`'s argv, which any local user can
   read; the value is read on stdout only and never printed.
2. A unit `systemctl is-active` reports as `active` or `reloading` is running;
   any other answer, or none (the exit status is ignored, since every state but
   active exits non-zero), is not.
3. If something changed and the unit is running, the deploy asks. A "no" exits 0
   having written nothing.
4. The unit is written if it changed and `daemon-reload` runs if something
   changed. Then the program the unit runs is read (`systemctl show -p
   ExecStart`, `systemd.Client.UnitProgram`) and held to `podman.cli`
   (`podman.CheckSameProgram`, both resolved to real files): systemd starts the
   unit with its own podman, and a secret created by another file lands in a
   store the unit does not read. A mismatch, a program that cannot be resolved
   or a failed read ends the deploy here, with the unit written and loaded, no
   secret created and nothing started.
5. Only the changed secrets are written. On podman 4.7 and newer they are
   loaded with `podman.CreateSecret(..., replace)`, so a failed load leaves the
   previous secret intact; below that it is `RemoveSecrets` then create.
6. A unit that is not running is started. A running one is restarted when
   something changed, and left alone when nothing did: the deploy says so and
   names `solmq-conn-util restart` for a restart anyway.

The `systemctl`, `loginctl` and `podman` argv come from the shared `systemd` and
`podman` packages, and the docker commands from `containercli`.

**`resources` uses `PodmanArgs=`, `extraHosts` uses `AddHost=`.** The module
writes them. The quadlet `Memory=` key needs podman 5.5, so each limit is its own
`PodmanArgs=` line (`--memory`, `--cpus`, `--cpuset-cpus`), which works from
4.4. Each extra host is an `AddHost=<host>:<ip>` line, which quadlet takes from
podman 5.3 (`podman.Floor`). The tool's floor is podman 4.6 for a unit without
extra hosts. `memory` and `cpuset` follow the docker grammar and the `host:ip`
separator, for the reasons in [section 5](#5-docker).

**Podman checks the host for `resources`.** A rootless user gets only the cgroup
v2 controllers systemd delegates, and `memory`, `cpu` and `cpuset` are not among
the defaults, so the container would fail to start with a message that does not
name the cause. `deploy` and `validate` read the delegated controllers and the
CPU count from `podman info` and refuse a limit the host cannot honour. A probe
that cannot run is a warning, since `validate` may run on another machine.

**Extra hosts need podman 5.3.** When `extraHosts` is stated, `deploy` and
`validate` read the installed version and hold it to `podman.Floor` with
`podman.CheckFloor`. Below it `validate` reports an error and `deploy` warns
and goes on, since the host's podman may take the key all the same and only a
start tells; a version that cannot be read is a warning in both.

**`HealthOnFailure=` is left unset.** The check reports a verdict and never
restarts, kills or stops anything.

## 7. Container posture

**Posture is stated, never inherited.** The connector image declares no `USER`,
so left alone it runs as root, and on docker or rootful podman that is root on
the host. Every artifact writes the run-as identity (default `1000:0`) and a
fixed set of restrictions, written by the shared module: kubernetes
`allowPrivilegeEscalation: false`, `privileged: false`, `capabilities.drop:
- ALL`, `readOnlyRootFilesystem` and `seccompProfile: RuntimeDefault`; compose
`privileged: false`, `cap_drop: - ALL`, `security_opt: -
no-new-privileges=true` and `read_only`; quadlet `NoNewPrivileges=true`,
`DropCapability=all` and `ReadOnly=`. Under the read-only root `/tmp` stays
writable: a compose `tmpfs` and a kubernetes `emptyDir`; podman keeps one on
its own. The libs-download init container takes a read-only root and the
connector's container ids. The checks come from `containerart/artifacttest`.
`TestArtifactsStateTheirPosture` pins what each platform writes, with the
ownership labels and the network mode, and `TestArtifactsCarryNoWideningTokens`
forbids the spellings that would widen it. `TestQuadletKeysAreWithinTheFloor`
holds every quadlet key to podman 4.6, and `TestSecretTargetsAreAbsolutePaths`
holds every secret to an absolute target.

**`runAs: default` keeps the restrictions.** It drops only the identity. Root
without `CAP_DAC_OVERRIDE` reads only what the file modes allow, so deploy's
mount check (`cmd/solmq-conn-util/runas.go`) judges root by the mode bits like
any uid. Group 0 is the default gid because the image's own files belong to it.

**Rootless podman** maps uid 0 to the invoking user and higher ids into the
subordinate ranges, which `useradd` sizes at 65536. `deploy` and `validate` ask
`podman info` what is actually mapped (`podman.IDMap`), which covers a range an NSS
source such as SSSD grants and which the files cannot show, and `rootless.CheckIDMap`
refuses a numeric run-as id outside it. A refusal appends `rootless.SubIDFix`, the
`usermod` line for a range `rootless.NextFreeRange` computes from `/etc/subuid` and
`/etc/subgid` (marked as not computed when they cannot be read), then this tool's
own alternatives. Id 0 and `runAs: default` need no range. Deploy exits 1 before it
stores or writes anything; validate reports a host error. The static
`checkRootlessRange` lint in validate stays, for a host that is not this one. No
core-limit check: the unit sets no core ulimit, so there is nothing to compare the
session against.

## 8. TLS

**Stores are named and selected per connection.** Each connection picks its own
`truststore:` and `keystore:`, so Solace and MQ can trust different CAs and
present different certificates, and several queue managers can each have their
own. Earlier releases had one `tls.truststore` and `tls.keystore` for the whole
instance; those keys are now an error naming the replacement. A store no
connection selects is neither mounted nor built.

**The tool writes no certificate-validation policy.** Earlier releases wrote
`SSL_VALIDATE_CERTIFICATE: true` on every `tcps://` connection with a truststore
and dropped a connection's own `false`. Now the Solace API's default (validate)
applies unless the connection's `api-properties` say otherwise, and every
command warns when one turns it off.

**Solace `api-properties` keys are compared without regard to letter case.**
The Solace API matches a key's text against the property's constant name
case-insensitively, so `ssl_validate_certificate: false` turns validation off.
Dashes and camelCase are not folded, so `ssl-validate-certificate` still has no
effect and keeps its warning. The posture checks, the binder conflict check and
the passthrough collision with a tool-managed key (`SSL_TRUST_STORE`) all use
that comparison, for the Solace binder and the leader-election session. Two
entries of one block that differ only in case are an error, because the API
would read them as one property and keep one of them. MQ additional-properties
keys keep exact matching.

**Every MQ binder carries `spring.main.sources:
org.springframework.boot.autoconfigure.ssl.SslAutoConfiguration`.** Spring Cloud
Stream runs a binder with its own `environment:` in a child context with no
parent: it inherits properties, `spring.ssl.bundle.*` included, but no beans and
no auto-configuration. Without that line the binder context has no SSL bundles,
the IBM MQ connection factory silently skips `ssl-bundle`, and the connection
uses the JVM's default SSL context, which a queue manager with a private CA or
mutual TLS refuses with `MQRC_JSSE_ERROR` (2397). A hand-written
`application.yml` with `ibm.mq` at the top level needs none of this, at the cost
of one queue manager per connector.

**`useIBMCipherMappings=false`** is set in `JAVA_TOOL_OPTIONS` whenever an MQ
binder uses TLS, because `cipher:` takes a JCE name. User `javaOptions.tool`
values are appended after it, so a user option that sets the same property wins.
IBM MQ 9.3.3 CD and 9.4.0 removed the property, so with the client `download
jar mq` fetches by default the flag is inert.

**Created stores are built, not made with `openssl pkcs12 -export`.** A
truststore made with `-nokeys` loads in Java as empty: Java keeps only
certificates carrying Oracle's trusted-certificate attribute, which OpenSSL
writes only from 3.2 with `-jdktrust`. The connection then fails with "the
trustAnchors parameter must be non-empty". A created store always carries the
attribute, and the tool warns about an existing truststore that lacks it.

**Created stores are deterministic.** PKCS12 with AES-256 (PBES2,
PBKDF2-HMAC-SHA-256, 10000 iterations) and an HMAC-SHA-256 MAC, readable by Java
12 and later. The bytes are a function of the password and the sources, so an
unchanged store builds to the same bytes and the kubernetes Secret stays
unchanged across deploys.

**A created keystore holds exactly one key.** The PKCS12 writer cannot name it,
so Java lists it as alias `1` and a `key-alias` on such a store is an error. One
store per client identity replaces a multi-key keystore.

**Store paths are the same everywhere.** `generate config` writes the
`application.yml` that `deploy` ships, so every store is read from
`/app/external/classpath/truststores/<store name>` on every platform, whatever
its host file is called. The mount follows the configuration and needs no
switch.

## 9. Secrets

**One mechanism everywhere.** Each credential becomes a file under
`/app/external/var/secrets/` and Spring imports the directory as an optional
configtree. No credential value reaches `application.yml`, a compose file, a
quadlet unit or any file the tool leaves on disk, apart from the kubernetes
manifest `generate` prints.

**`_GEN_` is a reserved namespace.** An `-env` credential mounts under the
variable name you wrote; a literal mounts under a derived name. Both land in one
directory, so the prefix is what stops a derived name from colliding with a
variable you exported. Two derived names can still fold together, since
punctuation collapses to `_`; that is rejected by name.

**The leader-election session shares the binder's credentials** when its broker
tuple matches one the workflows bind. The `_GEN_LEADER_ELECTION_*` pair is a
fallback for a session on a broker no workflow uses.

**The `solmq-status` password is a literal.** The status script reads it back
out of the mounted `application.yml` at run time, so there is nothing for the
secrets model to mount separately. Anyone who can read the artifact can read it:
the config Secret, the environment the compose child runs with, or the podman
secret entry. Unless
`SECURITY_USER_SOLMQ_STATUS_PASSWORD` sets it, docker and podman derive the
password rather than draw it: the first 16 bytes of an HMAC-SHA-256, hex-encoded
(32 lowercase hex characters), keyed by every resolved credential (key and value,
each length-prefixed, sorted by key) over a versioned label and the container
name. The same spec therefore renders the same password on every generate and
deploy, so an unchanged redeploy changes nothing. Rotating a credential rotates it,
which changes the artifact anyway. Whoever can read a docker or podman artifact
(the docker group, or the podman secret's owner) can read the credentials too, so
the derivation exposes nothing new there. Kubernetes and `generate config` stay
random (`Resolver.Rand`): on kubernetes the literal sits in the config Secret, which RBAC
may let someone read who cannot read the credentials' Secret, and a value derived
from the credentials would let them check guesses at one offline. The credentials
do not depend on the status password (it is a literal user, never a secret
reference), so `gen.statusPasswordFor` builds the model once with a placeholder to
collect them, derives, then builds for real. Docker and podman are random too when
there is nothing to key on: no credentials, or an `-env` credential that cannot be
resolved at that moment (generate and validate tolerate an unset variable; deploy
refuses one separately). Empty material never keys the HMAC.
The account is GET-only, and the tool never adds a role to it.

**Management security is always on and the exposure list is fixed**
(`health,info,metrics,leaderelection,workflows`). The status script and the
readiness probe depend on both, so neither is configurable.

## 10. Status, logs and cli

**Two halves from two places.** The container view reads the engine from
outside with read-only `get`/`inspect`. The application view runs the status
script inside each instance against its own actuator. The script cannot know
what surrounds it, so the banner (namespace, deployment, compose project) is
read from the engine, and the compose project from the container's own label
rather than guessed from a directory.

**The script always exits 0.** The report goes to stdout and every problem to
stderr, so a non-zero exec exit means exactly one thing: the exec did not reach
the instance. `--health` is the one exception and has to be asked for by name:
it makes one health call and exits 0 only on `UP`. It does none of the rest of
the report, because even the basic report makes three actuator calls, and the
details report seven plus a JVM start. That is far too much for a timer in a
CPU-limited container.

**The basic report skips the details calls.** Uptime, version, java and heap
cost four actuator calls and a JVM start per instance, and only the details
level renders them. The CLI passes `--details` to the script only at that
level, so a basic run makes three calls. The trade is that basic-level JSON
carries none of those four fields. A script deployed by an older release
ignores the argument and prints everything, so either pairing still works.

**One exec per instance.** The run checks for the script and runs it in one
exec, with the path and arguments as positional parameters rather than shell
text. It echoes a marker line instead when the script is missing. A separate
probe doubled the per-instance cost to learn something only a missing script
needs.

**Script runs go four at a time.** The in-container script is the run's
dominant cost, so the instances run side by side and the wall time is the
slowest one's, not the sum. Four bounds the exec streams an `--all` opens
against one API server. Only the coordinating goroutine touches the report and
the progress line.

**Health is read under either key order.** Spring Boot 3 (connector 2.x) writes
the instance's own status first; Spring Boot 4 (connector 3.x) sorts every key,
so the status comes last. The script finds the instance's own status either way,
never a component's.

**Degraded queries are notes, not exit codes.** `status` exits 1 when an
instance could not be reached or run, when the run could not start, or when a
running workflow is not connected. A standby, a crash loop or a missing metrics
API are answers, printed in the report. The connection case is the one answer
that fails the run: a monitor needs it from the exit code alone, and it fails
only on a status that is present and not `UP`, never on a missing one. A
component that cannot be checked becomes a `status:` line in the same idiom the
in-container script uses.

**Running is not connected.** The connector reports a workflow `running` once
its bindings start, while its MQ or Solace connection may still be retrying.
The connection truth is in the health document: one entry per binder, binding
entries under some binders, and a per-workflow indicator. The script hands the
CLI that document on one line and the binder each binding names, read from the
config with sed. The CLI parses the JSON, because nested JSON in busybox sed is
fragile and Go can be tested against the documented shape. Hand runs leave
`--raw` off and keep the readable report. A binding with no `binder:` key is
judged against every binder, so a down binder that cannot be placed never
leaves a workflow looking connected.

**The status script reads its own health group.** The actuator answers a `DOWN`
`/actuator/health` with HTTP 503, and busybox `wget`, the only HTTP client in the
connector image, exits on any error status without printing the body. A
connection that went from `RECONNECTING` to `DOWN` therefore vanished from the
report. Remapping `/actuator/health` to 200 would mislead every other monitor
polling it, so the generated config declares a separate `solmq` group instead.
It includes every contributor, shows details as the operator set them, and maps
`DOWN` and `OUT_OF_SERVICE` to 200. The script reads it first and falls back to
`/actuator/health` for configs without it. The `--health` check keeps its one
call to `/actuator/health`, because an empty answer already fails it.

**`--raw` keeps the document, not a second fetch.** The script already sends
the health document for the connection verdict, so `status --raw` prints that
same document. Without the flag the CLI drops it, so the report and its JSON
stay the size they were.

**An instance that cannot answer still gets a block**, with the failure under
the container facts that explain it. The crash-looping instance is the one you
most need to see.

**One call for many instances.** Every engine query lists or inspects once for
the run, so cost barely grows with replica count. `-d` is opt-in because it adds
a sampling call (`top`, `stats`) and on kubernetes needs a metrics API.

**Progress goes to stderr and only stderr.** The report owns stdout, so
`--output json > report.json` produces the same bytes with a spinner, with `-v`
or with neither. The spinner draws with carriage return and spaces, no ANSI,
capped at 79 columns so a wrapped line never leaves residue above the cursor.
`--watch` prints no progress: the redraw owns the screen, and the same holds when
stdout is a pipe, where each refresh is a section line instead of a redraw.

**A watch refresh collects before it clears.** Status runs on the shared
`watch.LoopFrames`, which hands each refresh a frame to render into and writes
the clear-screen, the header and the frame in one write once the collection is
complete, so the previous report stays readable for the whole collection. A
refresh cut short by Ctrl-C draws nothing, which leaves the last complete report
in place. A collection that fails goes back to the loop, which draws the header
and then warns on stderr, naming the retry.

**JSON is the same model the tables render from**, so they cannot disagree.
Fields are a compatibility contract: additions keep `schemaVersion`, renames and
removals bump it (2: `restarts` is left out when the count is not known), and empty
fields are omitted so presence is a meaningful test.

**Workflows are filtered and numerically ordered.** The connector reports every
slot and marks the unconfigured ones `N/A`; one real workflow would otherwise
print twenty lines. Real states are never filtered against a fixed list.

**The script prints heap in raw bytes.** Micrometer may report a large heap in
scientific notation, which busybox integer arithmetic would read as `4`. The
CLI converts.

**The script finds the config the way Spring does**: `SPRING_CONFIG_LOCATION`,
then `SPRING_CONFIG_ADDITIONAL_LOCATION`, then `/app/external/spring/config/`,
then `./` and `./config/`, with `SPRING_CONFIG_NAME` and both extensions. A
`${PLACEHOLDER}` password is followed into `/app/external/var/secrets/`. That
is what lets it report a foreign instance. With no config at all it queries
unauthenticated, which is right for a foreign instance with security disabled.

**`cli` opens `sh`.** The image is Alpine with busybox; there is no `bash` to
ask for, so there is no `--shell` flag. A one-shot command reaches the engine as
argv, never `sh -c`, so shell metacharacters are refused rather than misread.

**`cli` attaches the real terminal.** See `Attach` in
[section 12](#12-runner-seams).

## 11. download jar

**The `mq` seed is always `com.ibm.mq.jakarta.client`.** The connector image is
a Jakarta stack on every line, and `com.ibm.mq.allclient` (`javax.jms`) cannot
satisfy a `jakarta.jms` binder. Both builds carry the same packages, so with
both on one classpath load order decides, silently.

**Dependencies are pinned to the seed's POM**, not to each dependency's latest.
This keeps a multi-jar family such as BouncyCastle's three jars mutually
consistent. A version that cannot be resolved through the parent chain falls
back to that artifact's latest stable and is reported as a fallback.

**The seed is never omitted.** Omission applies only to dependencies. The seed
is the jar you ran the command for, the same command has to work against an
older image that never shipped it, and a crafted jar list cannot omit the one
jar that matters most.

**A jar list is a declaration, not something the command verifies.** Every
non-seed entry is trusted as written, so a list that does not describe the
image you deploy produces wrong omissions. That is why the command reads the
`image` block, picks the built-in list whose range holds your release, and
warns when none does. Deploying a covered release is silent, since a warning on
every correct run is noise.

**Matching is by jar filename, not groupId.** A filename carries no groupId, so
`com.fasterxml.jackson.core:jackson-databind` and
`tools.jackson.core:jackson-databind` share a base name. The version comparison
still tells the generations apart, because Jackson 3's version is higher.

**The syslog encoder follows the connector line.** `logstash-logback-encoder`
8.x is built on Jackson 2 (connector 2.x); 9.0 moved to Jackson 3 (connector
3.x). With no `--version` the command resolves the newest 8.x for a 2.x
connector and says why on its `seed:` line. The image already ships an encoder,
so two copies end up across the classpath; nothing in the tool confirms the
result loads with `protocol: tcp`.

**sha1 proves integrity, not authenticity.** The digest comes from the same host
as the jar, so it catches truncation and corruption, not a compromised
repository. A Maven-resolved artifact must verify; a `--url` artifact whose
sidecar 404s is written and reported unverified. https is mandatory on every hop,
with no opt-out.

## 12. Runner seams

Every external command crosses the shared `runner.Runner`
(`github.com/hafio/go-deploy-utility/runner`, imported as `gdurunner` because this
module's own package is also `runner`). It has two methods: `Run(ctx, cmd, stdout,
stderr)` executes a `gdurunner.Cmd` (argv, stdin bytes, extra environment) and writes
the two streams to the writers it is given, and `Attach(cmd, stdin, stdout, stderr)`
hands the terminal to a session. `Combined`, `Split` and `Output` are capture helpers
over `Run`, so a test fake implements two methods and every mode works.

The docker and podman commands are built by the shared `containercli` package (the
preflight `info` and its one failure message, compose with its file on stdin, the
lifecycle verbs, the container listing, exec, upload and logs) and read back with
`containercli/inspect`, which decodes `container inspect` and strips control
characters (`inspect.Printable`) from anything the engine supplied before it is
printed. This module calls the clients through the `runner.Runner` it hands in. Names
read back from the engine are held to `containercli.ValidName` before they can reach an
argv.

- **Combined** is what each helper that reports output uses: stdout and stderr merged
  in arrival order, returned even when the command fails.
- **Split** is what `runParsed` uses for every helper that parses output (the JSON
  readers, `KubernetesTop`, `EngineList`, `EngineStats`, `SystemctlNRestarts`, the
  podman version, id-map and image-command reads, and `systemctl is-active`'s state), because a platform CLI writes warnings to
  stderr whenever it likes (OpenShift greets `oc get` with a deprecation notice), and
  merged into stdout that line lands in front of the JSON. A failure carries both
  streams, trimmed, so the message is no less useful. `RunStatusScript` still
  captures combined: it reads its absent marker line by line, so an extra line does
  no harm, and it wants the script's stderr advisories.
- **`logs`** calls `Run` with the process's own stdout and stderr, so output arrives
  while the command runs and `logs > app.log` captures the log and leaves the platform
  CLI's diagnostics on the terminal. Under `--follow` the operator's Ctrl-C cancels the
  context; `Exec` interrupts the command, then kills it when its grace period ends, and
  reports the cancel as an error wrapping `context.Canceled`. That is policy here, not
  in the runner: `readLog` reads an error with `ctx.Err() != nil` that wraps
  `context.Canceled` as the clean end of a follow and exits 0, and anything else is a
  failure (exit 1).
- **`cli`** calls `Attach`, where the child must have the operator's real terminal. Its
  parameters are `*os.File`, because `os/exec` interposes a pipe for any other writer,
  a pipe is not a terminal, and the engine would refuse the pty. It returns the child's
  own exit status and reserves the error for a child that never started. No context: a
  session is ended from inside by typing `exit`, and the runner never interrupts it.
  The module's `Attach` (`clientcore.Attach`, reached through the runner) catches
  Ctrl-C for every session and turns on escape processing on a Windows terminal; this
  tool does neither itself. It catches the signal with `signal.Notify` onto a channel
  nobody reads, which keeps the parent alive while the terminal delivers the interrupt
  to the child. Not `signal.Ignore`, whose `SIG_IGN` would be inherited across exec and
  leave the container's shell uninterruptible.
- **Process facts are inputs.** `runner.ResolveQuadletScope` takes a `ScopeEnv`
  (euid, `getenv`, home, `isDir`, whether the host is Linux) and the `rootful`
  setting instead of reading the process; `LiveScopeEnv` is the production value.
  `cmd/solmq-conn-util` reaches it, the subid files and the user's name through the
  `host` field of `app` (`hostFacts`), so a test supplies its own euid and files and
  passes the same as root or off Linux. `QuadletScope.WithEnv` attaches the session to
  each `systemctl --user` and `loginctl` command as `Cmd.Env`; the runner allows an
  environment on any command.
- **Contexts.** Every helper in `internal/runner` takes a `context.Context` first.
  `cmd/solmq-conn-util` passes `bg()` (`context.Background()`) at every helper call,
  so Ctrl-C keeps its default effect everywhere except `logs --follow`. A context that
  is already done starts nothing.
- **Errors** read `<program>: <cause>` (`kubectl: exit status 1`) and never carry an
  argument, the stdin bytes or an environment value.

Every runner prints nothing of its own. The child's output is returned to the
caller, which shows it as it happens and ends with `[ ok ] <action> <platform>` or
`[fail] <action> <platform>: <cause>` (`output.Sink.Result`).

## 13. Open questions against the 3.2.4 reference

The owner's configuration reference was re-verified against the `3.2.4` jar.
Where it disagrees with what the tool does and the difference is not proven, the
tool is unchanged and the question is recorded here.

**`transform.enabled` is the operator's to write.** Confirmed on 2026-12-13
against the images `solace/solace-pubsub-connector-ibmmq` 2.14.1, 3.1.0, 3.2.0,
3.2.4 and 3.3.0: each ships `solace.connector.default.workflow.transform.enabled:
false` in `/app/resources/application.yml`, commented "[INTERNAL] For backwards
compatibility with legacy transforms". Each `application-solaceCloud.yml` sets it
to `true`, to override the override in `application.yml`. The tool writes the
`transform:` block verbatim, so a block without `enabled: true` is not applied
outside that profile. The tool does not add the
key. `validate` warns when a block has expressions or a payload content-type and
no `enabled: true`, and stays quiet for `enabled: false`, a legal state.

**Resolved: workflow cap.** Counting lines containing `input-bindings` in
`/app/resources/application.yml` of each image gave 21 for 2.14.1, 20 for 3.1.0
and 100 for 3.2.0, 3.2.4 and 3.3.0. The cap is therefore 20 before release 3.2
and 100 from 3.2. The 2.14.1 count of 21 was not broken down and is held to 20,
as before. A tag naming no release (a digest, `latest`, empty, no image) leaves
the count unchecked. Owner decision, 2026-12-13: do nothing for now, document it.

**Resolved: MQCSP key.** The reference lists `use-authentication-m-q-c-s-p`;
the tool's examples used `user-authentication-mqcsp`. Checked on 2026-12-13 in
`com.ibm.mq.spring.boot.MQConfigurationProperties` of the IBM starter in images
2.13.0 and 2.14.1 (starter 3.4.3), 3.2.4 (4.1.0) and 3.3.0 (4.1.2). Each has the
property `useAuthenticationMQCSP` with getter and setter, plus a setter-only
`setUserAuthenticationMQCSP`. Spring Boot binds a setter-only property, so both
spellings work on every release; the metadata lists only the first. The docs,
the starter `env.yaml` and the generator page now show
`use-authentication-mqcsp`. Passthrough tests keep the older spelling, which is
still a valid key.

**Open questions.**

- **`session.api-properties` for the leader-election session's TLS.** The tool
  writes the session's store wiring there. Whether the 3.2.4 session reads it is
  unproven.
- **`transform-headers` deprecation.** The tool says "since connector 2.9.0".
  The reference says "since 2.12.13". The warning text is unchanged.
- **Actuator port.** The tool writes `management.server.port`. The reference
  names root-level `server.port` as the connector's HTTP port and treats
  `management.server.port` as a way to move the actuator endpoints only.
- **Syslog logback file.** The tool's `logback-spring.xml` replaces the
  connector's own. Whether that drops settings the connector's file carries,
  such as its rate-limit and profile switches, is unproven.
- **Built-in lib lists.** The tool has no built-in jar list for 3.2.4.
