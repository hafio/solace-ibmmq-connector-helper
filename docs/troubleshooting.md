# solmq-conn-util troubleshooting

> [!WARNING]
> **Not a supported Solace product.** `solmq-conn-util` was created by Solace
> Professional Services and is supported only by Solace Professional Services --
> not by Solace Support. For help with this tool, contact your Solace
> Professional Services representative rather than opening a Solace Support
> case. This notice covers this tool only, not the Solace PubSub+ Connector for
> IBM MQ that it configures and deploys.

Things that surprise people, grouped by where they bite. The keys are explained
in [configuration.md](configuration.md), the verbs in
[operations.md](operations.md).

## Contents

1. [Workflows and numbering](#workflows-and-numbering)
2. [Passthrough keys](#passthrough-keys)
3. [TLS](#tls)
4. [Secrets and credentials](#secrets-and-credentials)
5. [Platforms](#platforms)
6. [Status, logs and cli](#status-logs-and-cli)
7. [Upgrading from an earlier release](#upgrading-from-an-earlier-release)

## Workflows and numbering

- **`workflow-10.yaml` is workflow 2, not 10.** Files sort in byte order, so
  `10` comes before `2`. Zero-pad past 9. Renaming or adding a file renumbers
  everything after it, and the `input-<N>`/`output-<N>` bindings move too.
- **Too many workflows is an error.** The limit is 20 before connector 3.2 and
  100 from 3.2, read from `image.tag`. The connector silently ignores the rest.
  Split the folder; each folder is one connector.
- **Renaming a workflow file orphans its MQ durable subscription.** The file
  name is part of the derived name.
- **A Solace `topic:` source is rejected.** The connector would start cleanly
  and never consume. Consume from a queue subscribed to the topic.
- **A `transform:` block does nothing without `enabled: true`.** The connector
  leaves it off by default. `validate` warns when the block has content and no
  `enabled: true`.
- **The `undefined` binder is always emitted.** Multi-binder syntax is always
  used; this is expected.

## Passthrough keys

- **Any other key under `solace:`/`mq:` reaches the connector, typos
  included.** The connector ignores what it does not read. `validate` warns on a
  key within a typo of one the tool reads; a wrong name with no near neighbour
  passes through unremarked.
- **An `-env` suffix means something only on credential pairs.**
  `client-id-env` under `mq:` is a plain property, passed as written.
- **A cipher clash across two sides of one binder is not detected.** `cipher:`
  on one side and `ssl-cipher-suite:` on another that share a binder both reach
  the connector. On one side it is an error.
- **Two sides on one connection must share a password.** Disagreeing passwords
  are an error, not a last-wins merge. A differing `cipher` warns and takes the
  last value.

## TLS

- **`tls: true` alone does not make an MQ connection use TLS.** The IBM MQ
  client negotiates TLS only with a cipher suite set. Without `cipher:` it
  connects in plaintext and a TLS-only channel refuses it. `validate` warns.
- **A hand-written `application.yml` and the tool's differ on MQ TLS.** Each
  MQ binder has its own `environment:` and so its own Spring context, which is
  why every MQ binder carries `spring.main.sources`. Moving `ibm.mq` into a
  binder `environment:` by hand without it silently drops `ssl-bundle` and the
  connection fails with `MQRC_JSSE_ERROR` (2397).
- **An `openssl pkcs12 -nokeys` truststore loads in Java as empty.** Java
  keeps only certificates marked as trust anchors, which OpenSSL writes only
  from 3.2 with `-jdktrust anyExtendedKeyUsage`. Let the tool build the store
  (`create: {certs: [...]}`). The error is "the trustAnchors parameter must be
  non-empty".
- **A created keystore takes no `key-alias`.** It holds one key, which Java
  names `1`. Use one created store per client identity.
- **TLS without a store selection trusts the JVM's CAs.** A `tcps://` host or
  `tls: true` with no `truststore:` validates against the default CA bundle. An
  MQ binder that selects nothing gets no SSL bundle at all.
- **The tool writes no certificate-validation policy.** `SSL_VALIDATE_CERTIFICATE`
  is whatever the connection's `api-properties` say, truststore or not, and
  every command warns when it is `false`.
- **A store is `existing` or `create`, always PKCS12.** A store with neither is
  an error. `file:` and `type:` are retired; convert a JKS with `create: {jks:
  <file>}` or `keytool -importkeystore`.
- **Stores mount under their names.** Every selected store is
  `/app/external/classpath/truststores/<name>` on every platform, whatever its
  file is called. Two stores may share a file, or be one file.
- **The connector reads stores at start only.** After rotating one, podman
  `deploy` restarts the unit and docker `deploy` recreates the container (each
  after asking, if it is running), but kubernetes needs `solmq-conn-util
  restart`.

## Secrets and credentials

- **The `solmq-status` password is a literal in `application.yml`.** Anyone
  who can read the config Secret, the environment the compose child runs
  with or the podman secret can read it. Never reuse a password you use elsewhere. Unless
  `SECURITY_USER_SOLMQ_STATUS_PASSWORD` sets it, docker and podman derive it from
  the credentials and the deployment name, so it survives a redeploy unchanged and
  changes only when a credential does. Kubernetes keeps it random, since its
  config Secret may be readable where the credentials' Secret is not, and so
  does a docker or podman deployment with no secret at all.
- **`generate --platform kubernetes` embeds every Secret.** With `-o` the manifest
  takes the umask's mode (0644 under 022), so set `umask 077` first on a shared host and
  treat the file as sensitive. Docker and podman write no
  credential to disk.
- **A kubernetes `secrets.credentials.existing` Secret needs the derived keys
  too.** `-env` credentials use your variable names; a literal needs its
  `_GEN_...` key. Run `generate --platform kubernetes` once without
  `secrets.credentials.existing` and read the `stringData:` keys. A missing key fails quietly: the pod starts and the
  connector fails later to authenticate.
- **Two names that differ only in punctuation fold together.** Users `ops.1`
  and `ops-1` both mount as `_GEN_SECURITY_USER_OPS_1_PASSWORD`; the run
  refuses, naming both.
- **`${VAR}` inside a credential is not expanded.** It is used as the literal
  value, and `validate` warns. Use the `-env` form.
- **Every `$` in a generated compose file is doubled.** Compose would otherwise
  substitute `${...}` placeholders from the environment and write plaintext
  credentials into the file. Keep the doubling when editing by hand.

## Platforms

- **The connector runs as `1000:0`, not root.** A host file that identity
  cannot read (a `0600` truststore on docker, a `0600` jar) fails the connector
  at run time, not at deploy. `runAs: default` does not help: root runs with
  every capability dropped. `deploy` warns on Linux about each unreadable
  mounted path.
- **Rootless podman needs the run-as ids inside your subuid/subgid ranges.**
  The default 1000 fits a standard 65536 range; a bigger id does not. `deploy`
  and `validate` ask `podman info` and refuse an id outside it, printing the
  `usermod --add-subuids --add-subgids` line for a free range and `podman system
  migrate`. Or pick an id inside the range, or set `runAs: default`.
- **`podman.rootful=true requires root`, or `running as root ... rootful podman
  is deployed only when asked for`.** Rootless is the default and runs as the
  user itself, without `sudo`. Only root may deploy rootful, and only with
  `podman.rootful: true`; root without it is refused, because deploying for a
  rootless user is not built yet. Exit 2, nothing runs.
- **`linger is not enabled`, or the user runtime directory does not exist.**
  A rootless unit stops at logout and does not start at boot without linger.
  `deploy` enables it for your own account; if that is refused, an
  administrator runs `sudo loginctl enable-linger <user>`. A missing
  `/run/user/<uid>` means no login session: run as the user in its own session
  (not `sudo` or `su`), or enable linger first.
- **Rootless podman: `podman.resources.<key> needs the <controller> cgroup
  controller, which is not delegated to this user`.** systemd does not hand
  `memory`, `cpu` or `cpuset` to a user by default. Create
  `/etc/systemd/system/user@.service.d/delegate.conf` containing `[Service]` and
  `Delegate=cpu cpuset io memory pids`, run `systemctl daemon-reload`, and log in
  again; or remove `podman.resources.<key>`.
- **Rootless podman: `this host reports none: it runs cgroup v1`.** Rootless
  limits need cgroup v2. Switch the host to cgroup v2, or remove
  `podman.resources.<key>`.
- **OpenShift assigns its own ids.** Set `kubernetes.containerSecurity.runAsUser`
  and `runAsGroup`, and `kubernetes.securityContext.runAsUser` and `fsGroup`, to
  `default`.
- **The safe-charset gate covers more than the command line.** Bind-mounted
  store files, `libs.dir`, referenced Secret names and `libs.pvc.create.nfs.*`
  are rejected when they carry whitespace, quotes, control or invisible
  characters, invalid UTF-8 or shell metacharacters. One charset serves them
  all. Names (namespace, pod, role and the like) refuse a `~`, host paths admit
  it and a backslash, and command-line tokens refuse only a leading `~`. A
  leading `~` in a path key is expanded to your home directory first. `image`,
  `restart` and `timezone` are held to their own grammar by the shared module.
- **`sudo` has no place in `env.yaml`.** A `cli` takes any single program, but a
  privilege-escalation wrapper (`sudo`, `doas`) is refused: it would elevate every
  command for the life of the env file. `--allow-command` and `--command` no longer
  exist. Run `sudo solmq-conn-util ...` instead, with `podman.rootful: true`.
- **A set but empty `-env` variable fails deploy**, like an unset one; `validate`
  warns about both.
- **`javaOptions` has its own gate.** Spaces separate options and shell
  metacharacters are fine, since no value reaches a shell. Quotes, backslash,
  backtick, any `$` (a `${VAR}` is not expanded), control characters and a `#`
  comment inside a `>-` block are rejected.
- **`name` is a DNS label; `docker.projectName` follows compose's rule.** A
  name takes lowercase alphanumerics and hyphens, starting and ending
  alphanumeric. A project name may also hold `_`.
- **Docker: `COMPOSE_PROJECT_NAME` in your shell wins** over `projectName`.
  Unset it.
- **Docker: a project-name mismatch means `remove` misses the stack.** `status`
  flags it. Set `projectName` to the reported value, or run `docker compose -p
  <name> down`.
- **Docker: two stacks need two `name` values.** Container names are
  host-unique regardless of project.
- **Docker: a hand-run `docker compose up` with a created store fails.** The
  store secret is filled only by `deploy`; the error names the unset
  `_GEN_TLS_<STORE>_STORE` variable.
- **Docker: a hand-run `docker compose up` fails without the `_GEN_` file
  variables.** `application.yml`, the status script, the logback config and the
  stores script are filled only by `deploy`, which sets `_GEN_APPLICATION_YML`,
  `_GEN_STATUS_SCRIPT`, `_GEN_LOGBACK` and `_GEN_STORES_INIT` for the compose
  child. `generate` shows the names and none of the text; `generate config` prints
  `application.yml`.
- **Docker: a generated file must fit one environment variable.** The same 131072
  bytes on Linux and 32767 characters on Windows. `validate`, `generate` and
  `deploy` refuse a larger `application.yml`, status script or logback config,
  naming the file. Split the workflows across instances, or deploy with podman or
  kubernetes.
- **Docker: a created store must fit one environment variable.** 131072 bytes
  on Linux, 32767 characters on Windows, base64. Trim the certificates or
  deploy that store with podman or kubernetes.
- **Podman: a store of 512000 bytes or more is refused.** Podman secrets hold
  up to 511999 bytes.
- **Podman: `restart: unless-stopped` is an error.** Use systemd's words;
  `always` means the same thing.
- **Podman: `extraHosts` needs podman 5.3.** The unit writes each entry as
  `AddHost=`, which quadlet takes from 5.3. `validate` reports an older podman
  as an error; `deploy` warns and goes on, and the unit may then fail to load.
  Upgrade podman, or remove `extraHosts`.
- **Kubernetes: a key missing from `secrets.credentials.existing` stops the
  pod at mount.** The Secret is mounted one key at a time; `deploy` checks the
  keys before applying and names the one that is missing.
- **Kubernetes: an `existing` key names a Secret `deploy` writes itself.** `validate`,
  `generate` and `deploy` refuse it with exit 2, before anything runs: `deploy` would
  add its keys to your Secret and `remove` would leave them there. Copy your Secret
  under another name, remove the old one from the namespace, name the new one in the
  key, then run again. The names the tool writes are `<name>-config` always, and
  `<name>-credentials`, `<name>-stores` and `<name>-image-pull` when the file asks for them.
- **Kubernetes: `deploy` needs `create secrets` and `start` and `stop` need `patch`
  on `deployments/scale`.** The config Secret is always written, and `kubectl
  scale` writes the scale subresource; `restart` needs `patch` on `deployments`.
- **Kubernetes: `deploy` does not restart pods** when only `application.yml`,
  the status script or a store changed. Run `restart`.
- **Kubernetes: the files in `<name>-config` are limited to about 189 KiB.**
  They are base64 in a Secret, and client-side `kubectl apply` cannot carry more
  than 256 KiB. `validate` and `deploy` name the Secret and each file's share:
  split the workflows across instances, or move long passthrough blocks out of
  the connections.
- **Kubernetes: a store in `<name>-stores` is limited to 256 KiB.**
  Client-side `kubectl apply` cannot carry more. Keep a store in a Secret you
  manage (`existing.secret`) instead.
- **Kubernetes: PV capacity and NFS settings are immutable.** Raising `storage`
  and redeploying looks like it worked but leaves the claim asking for more
  than the volume has. `deploy` warns; delete the volume and deploy again.
- **Kubernetes: `remove` deletes the workload first.** Deleting in creation
  order deadlocks on `pvc-protection` when a `libs.pvc.create` claim precedes
  the Deployment that mounts it, so the Service and the Deployment go first.
  The `<name>-libs` claim and its PV go only while `libs.pvc.create` is stated;
  a `libs.pvc.existing` claim is never deleted.
- **`remove` left an object behind, and the namespace with it.** `remove`
  deletes what the env file it is given names (configuration.md section 9.6),
  so a key removed from the file since the deploy, or a credential stated only
  in a workflow file, leaves its object in place, listed as an occupant. Put the
  key back for the remove, or delete the object by name (`kubectl -n <ns> delete
  secret <name>-credentials`).
- **Kubernetes: `remove` says `kubernetes.namespace is not set`.** It deletes
  where the instance was deployed and never guesses from the context: set
  `kubernetes.namespace` to that namespace.
- **A file `validate` refuses can still be torn down.** `remove`, `start`,
  `stop`, `restart`, `status`, `logs` and `cli` read only the names and client
  keys and run no check past the strict decode. An unknown key, or a value of
  the wrong type, still stops them: fix or delete that line.
- **Kubernetes: a namespace with anything else in it is never removed.** The
  occupants are listed and the namespace kept, with or without `--delete-namespace`.
- **Kubernetes: `remove` says the namespace "was left in place".** The gate
  never fails a remove that succeeded. The `[warn]` row names why: the listing could
  not be read, you may not `delete namespaces` (asked before the question), you
  passed no `--delete-namespace` (`--no-prompt` alone keeps it), the question has no
  terminal (pass `--no-prompt --delete-namespace`), a list of one kind was
  refused, or the delete itself failed. The exit code is 0 either way; delete the
  namespace by hand if you want it gone.
- **Kubernetes: `deploy` says the namespace does not exist and you may not create
  it.** The namespace is created only when absent, and only if you may. Have a
  cluster admin run the `create namespace` command in the message, or ask for
  `create namespaces`, then re-run.
- **Kubernetes: `deploy` warns the rollout wait was refused.** The apply
  succeeded; your identity just may not watch the Deployment. A wait that times
  out, or a rollout that fails, exits 1: read `kubectl rollout status` and the
  pod's logs.
- **A piped run hangs? It does not; it fails.** Every prompt refuses a
  non-TTY and names the flag to pass: `--platform`, `--install`, `--no-prompt`,
  or the one-shot `cli` form. (The namespace after a `remove` is the exception:
  with no terminal and no `--delete-namespace` it keeps the namespace with a
  warning instead of failing.)
- **`deploy` asks "continue?" on a service that is running.** Docker or podman
  would recreate or restart it: the compose file or a credential changed
  (docker), or the unit or a secret changed (podman). Answering `n` exits 0 and
  changes nothing; `--no-prompt` approves, and a CI job needs it, since with no
  terminal the deploy exits 1 naming the flag. A container an earlier build
  created has no deploy digest label, so the first deploy after upgrading asks
  once. On podman older than 4.7 every secret counts as changed (the stored value
  cannot be read back), so a running unit always asks. It asks every time? Something in the artifact differs each run; a
  deployment with no credentials at all gets a random status password.
- **podman `deploy` says the unit is "unchanged and left running".** Nothing
  differed, so nothing was written or restarted. `solmq-conn-util restart`
  restarts it anyway.
- **docker `deploy` fails with "checking whether ... is running".** The container
  listing could not be read, so the deploy cannot say whether it would restart a
  running service. Fix the engine error it carries and re-run.

## Status, logs and cli

- **`status` exit 0 does not mean healthy.** It means every instance was
  reported and every running workflow is connected. A crash loop or a `DOWN`
  health status still exits 0. Read the report, or `--output json`, for the
  state.
- **The health line disappeared when a connection went `DOWN`.** The actuator
  answers a `DOWN` `/actuator/health` with HTTP 503, and busybox `wget` prints
  no body for it. Configs from this release declare the `solmq` health group,
  which answers 200, and the script reads it first. Redeploy and restart an
  older instance to get it. `status app --raw` then prints the whole document.
- **A workflow reads `running` but nothing moves.** `running` means only that
  its bindings started. Its row names any connection that is not `UP`, and the
  `connections` block gives the binder's error. A row with nothing in
  parentheses on an instance deployed by an older release may still be
  reconnecting: redeploy so the instance carries the current status script.
- **A standby shows no workflow lines.** That is the normal shape.
- **Podman restart counts come from systemd.** A quadlet restart recreates the
  container, so podman's own counter reads 0. When systemd cannot answer (the
  podman scope is refused, or `systemctl show` returns nothing or a negative
  number), the count is `unknown` (never `[warn]`; `restarts` is left out of the JSON)
  rather than podman's 0, which would read as never restarted; `status` does not fail.
- **`HEALTH` reads `n/a`.** The container declares no healthcheck: created
  before this tool emitted one, deployed without the script, or run by hand.
- **A line you expect under `-d` is missing.** The installed script may be out
  of date. Reinstall it with `--install`.
- **The script's `heap:` line is raw bytes.** The CLI converts to `Mi`/`Gi`;
  busybox arithmetic cannot handle scientific notation.
- **`logs > app.log` wrote a list of commands.** Several instances matched.
  Name one with `--pod`/`--container`, by name or by index.
- **`cli` exited non-zero: command or connection?** The engines use the same
  code for both. The engine's stderr says which.
- **`cli` cannot reach a foreign pod** whose connector container is not named
  `connector`. Use `kubectl exec` directly.
- **`cli -- cat file | grep x` is refused.** The one-shot form is argv, not a
  shell line. Pipe outside, or use an interactive session.
- **`java:` under `-d` is dropped.** The image has no `java` on `PATH`.

## Upgrading from an earlier release

Each of these is reported by `validate`. `generate` and `deploy` keep working
where noted.

- **This release renames keys and reads `env.yaml` strictly.** A key it does
  not read stops every command with its name. The platform sections and `image`
  move to a new layout, five top-level names change, and no `${VAR}` is
  expanded. [migration.md](migration.md) lists every key, old and new.

- **Unpadded workflow names past 9 renumber.** Earlier releases sorted
  numerically. `workflow-10.yaml` becomes workflow 2, and its bindings move.
  Durable names do not change.
- **Passthrough keys that were dropped now reach the connector.** Regenerating
  can add keys to `application.yml` that were silently ignored before, and
  `deploy` then rolls the pods. A camelCase spelling of a tool key that used to
  be ignored is now an error.
- **`tls.truststore` / `tls.keystore` are retired.** Define each store under
  `tls.stores.<name>` and select it on the connection with `truststore:` /
  `keystore:`. `key-alias` now needs a `keystore:`. Both old keys are unknown
  keys.
- **A store's `file:` / `type:` are retired.** Use `existing: {pkcs12: <file>}`
  or `create: {jks: <file>}`.
- **`SSL_VALIDATE_CERTIFICATE: true` is no longer written.** The API's default
  applies unless the connection sets it.
- **Kubernetes: `secrets.stores` is gone.** It is an unknown key, so every
  command stops on it: delete the block. A store kept in a Secret you manage
  names the Secret itself (`existing.secret.name`; the key defaults to the
  store's name). The first deploy rolls the pods once.
- **Kubernetes: object names are derived from `kubernetes.name`.** The old
  `secrets.credentials.create.name`, `secrets.image-pull.name` with `create:
  true`, and `libs.pvc.create.name` are unknown keys. The first deploy creates
  the new objects and moves the pods; the old ones stay behind and `remove`
  does not know them:

  ```sh
  kubectl -n <namespace> delete secret <old-credentials-name> <old-stores-name> <old-image-pull-name>
  kubectl -n <namespace> delete pvc <old-claim-name>
  kubectl delete pv <namespace>-<old-claim-name>-pv
  ```

- **Kubernetes: the credentials and image-pull Secrets follow the file.**
  `create:` is gone. The tool builds `<name>-credentials` whenever the config
  names a credential, and `<name>-image-pull` from `image.user` and
  `image.pass`, unless `secrets.credentials.existing` or
  `secrets.imagePull.existing` names a Secret you manage. Naming a pull Secret
  beside an `image` account is refused: keep one.
- **Podman: files move into the secret store.** The first `deploy` loads
  `application.yml`, the status script, the logback config and the stores into
  podman's secret store and restarts the unit. Files earlier releases wrote
  under `podman.base-dir` (`<name>-application.yml`, `<name>-status`,
  `<name>-logback-spring.xml`) stay until you delete them; the first holds the
  status password in clear. Delete the files and the key.
- **The connector now runs as `1000:0`.** The first `deploy` rolls the pods,
  recreates the compose service and restarts the podman unit. Check that
  mounted store files and jars are readable by that identity.
