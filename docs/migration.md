# Moving an env.yaml to this release

> [!WARNING]
> **Not a supported Solace product.** `solmq-conn-util` was created by Solace
> Professional Services and is supported only by Solace Professional Services --
> not by Solace Support. For help with this tool, contact your Solace
> Professional Services representative rather than opening a Solace Support
> case. This notice covers this tool only, not the Solace PubSub+ Connector for
> IBM MQ that it configures and deploys.

This release renames the keys of the platform sections and of `image`, changes
five top-level names, and reads `env.yaml` strictly. An `env.yaml` written for
the previous release fails to load until it is edited. There is no converter:
edit the file by hand with the tables below, then run `validate`, which names
every key it does not read. Workflow files keep their keys, but a `${VAR}` in
one is no longer expanded either ([section 1](#1-what-changes-in-how-the-file-is-read)).

The keys are explained in [configuration.md](configuration.md).

## Contents

1. [What changes in how the file is read](#1-what-changes-in-how-the-file-is-read)
2. [Renamed keys](#2-renamed-keys)
3. [Removed keys](#3-removed-keys)
4. [New keys](#4-new-keys)
5. [A whole file, before and after](#5-a-whole-file-before-and-after)
6. [Flags, namespaces and secrets](#6-flags-namespaces-and-secrets)

## 1. What changes in how the file is read

- **Unknown keys are errors.** A key the tool does not read stops the load
  with its name: a typo, a key in the wrong block, or a key this release
  renamed or removed. Earlier releases dropped such a key in silence. Inside
  `connections.<name>.solace`, `connections.<name>.mq` and
  `leaderElection.session`, any other key is still a connector property, passed
  through ([configuration.md section 4.6](configuration.md#46-passthrough-keys)).
  A `transform` key at the top level or directly under a connection is told
  that a transform belongs in a workflow file, as one inside those blocks is.
  `kubernetes.libs.download.image` still written as one string is told it is a
  block now ([section 2.4](#24-kubernetes)).
- **No `${VAR}` is expanded.** Earlier releases replaced `${VAR}` and
  `${VAR:default}` in most string fields of `env.yaml` and of the workflow
  files with the environment the tool ran in.
  Now a `${VAR}` in a free-text field is passed on as written, and one in a
  field with a grammar (a name, a port, a size, `javaOptions`) is an error.
  The table in [configuration.md section 3](configuration.md#3-variable-references)
  says which is which. Write the value itself. Credentials keep their `-env`
  form, which is not expansion and does not change.
- **A leading `~` in a path key is your home directory**: `workflows.dir`,
  `docker.libs.dir`, `podman.libs.dir`, `kubernetes.contextFile` and the files
  a TLS store names.
- **Messages for the shared keys come from the shared module.** The keys
  `solmq-conn-util` shares with `solace-util` (`image`, `timezone`,
  `extraHosts` and most platform keys) are checked by one module. Its messages
  name the full key path and never show the value.
- **Every command but `validate` prints all the problems of the shared keys,
  then stops.** It still stops at the first problem of the tool's own rules.
  `validate` prints everything, as before.
- **The kubernetes Secrets follow the material in the file.** There is no
  `create:` switch. The tool builds `<name>-credentials` whenever the config
  names a credential, and `<name>-image-pull` whenever `image.user` and
  `image.pass` are set, unless `secrets.credentials.existing` or
  `secrets.imagePull.existing` names a Secret you manage. Setting only one of
  `image.user` and `image.pass`, with no `imagePull.existing`, is an error, and
  so is `imagePull.existing` beside an `image` account (earlier releases used
  the Secret and ignored the account): keep one.
- **`run-as: image` is now `runAs: default`.** On kubernetes the one `run-as`
  becomes two id pairs ([section 2.4](#24-kubernetes)).
- **`host-gateway` on kubernetes is an error in `validate`.** It was a warning.
  Every other command still leaves the entry out of the Deployment, now
  without a word.
- **An empty toleration is an error.** Kubernetes reads `- {}` as tolerating
  every taint.
- **A Service is written only when `kubernetes.service.ports` lists a port.**
  Its port no longer defaults to the management port: state it.
- **`docker.projectName` may hold `_`.** The rule is compose's own now:
  lower-case letters, digits, `_` and `-`, starting with a letter or digit.
- **Every artifact is written anew.** The shared module writes the compose
  file, the quadlet unit and the manifests: each string quoted, the five
  ownership labels on everything, the privilege posture and the pull policy
  stated. The first `deploy` after the upgrade recreates the container or
  rolls the pods even when nothing else changed.
- **The docker restart default is `always`.** It was `unless-stopped`; write
  `restart: unless-stopped` to keep it.
- **`/tmp` stays writable under the read-only root**: a `tmpfs` on docker, an
  `emptyDir` on kubernetes; podman keeps one on its own.
- **podman needs 4.6 or newer, and 5.3 or newer with `extraHosts`.** Extra
  hosts are written as `AddHost=` lines, which quadlet takes from 5.3. Below
  5.3, `validate` reports an error and `deploy` warns and goes on.
- **`network.ports` beside `network.mode: host` or `none` is an error.** Neither
  network publishes a port; earlier releases dropped them.
- **The kubernetes credentials Secret is mounted one key at a time.** A
  `secrets.credentials.existing` Secret that lacks a key the config names stops
  the pod at mount.

## 2. Renamed keys

Only the top-level names below change outside the platform sections and
`image`. A key inside a block keeps its spelling: `conn-ref`, `fail-over`,
`health-show-details`, `password-env`, `workflows.file_pattern`, every key of
`connections`, `tls`, `logging`, `management` and `security`.

### 2.1 Top level

| Previous key | This release |
|---|---|
| `java-options` | `javaOptions` |
| `extra-hosts` | `extraHosts` |
| `leader-election` | `leaderElection` |
| `solace-defaults` | `solaceDefaults` |
| `mq-defaults` | `mqDefaults` |

### 2.2 image

| Previous key | This release |
|---|---|
| `image.repo` | `image.registry` |
| `image.user-env` | `image.userEnv` |
| `image.pass-env` | `image.passEnv` |

`image.name`, `image.tag`, `image.user` and `image.pass` keep their names.

### 2.3 docker and podman

| Previous key | This release |
|---|---|
| `docker.command` | `docker.cli` (`docker`), with `docker.context` for a `--context <name>` it carried |
| `docker.project-name` | `docker.projectName` |
| `docker.run-as`, `podman.run-as` | `docker.runAs`, `podman.runAs`; the value `image` becomes `default` |
| `docker.ports`, `podman.ports` | `docker.network.ports`, `podman.network.ports`; each entry a string, `8090` and `"8081:8090"` as before |

`name`, `restart`, `rootful`, `resources.memory`, `resources.cpu`,
`resources.cpuset` and `libs.dir` keep their names.

### 2.4 kubernetes

| Previous key | This release |
|---|---|
| `kubernetes.command` | `kubernetes.cli` (`kubectl` or `oc`), with `kubernetes.context` for a `--context <name>` and `kubernetes.contextFile` for a `--kubeconfig <file>` it carried |
| `kubernetes.deployment.name` | `kubernetes.name` |
| `kubernetes.deployment.namespace` | `kubernetes.namespace` |
| `kubernetes.deployment.replicas` | `kubernetes.replicas` |
| `kubernetes.deployment.resources.cpu`, `.memory` | `kubernetes.resources.cpu`, `.memory` |
| `kubernetes.deployment.node-selector` | `kubernetes.placement.nodeSelector` |
| `kubernetes.deployment.tolerations` | `kubernetes.placement.tolerations` |
| `kubernetes.deployment.spread` | `kubernetes.placement.spread` |
| `kubernetes.deployment.affinity` | `kubernetes.placement.affinity` |
| `kubernetes.service.enabled: true` with `kubernetes.service.port` | `kubernetes.service.ports`, a list: `- port: 8090`. A `port: "8081:8090"` becomes `port: 8081` with `targetPort: 8090`. No list, no Service |
| `kubernetes.run-as: "<uid>:<gid>"` | `kubernetes.containerSecurity.runAsUser: <uid>` and `runAsGroup: <gid>`, the container's ids, and `kubernetes.securityContext.runAsUser: <uid>` and `fsGroup: <gid>`, the pod's. Both pairs default to `1000` and `0`, so `"1000:0"` can go |
| `kubernetes.run-as: image` | `default` in all four ids: `containerSecurity.runAsUser`, `containerSecurity.runAsGroup`, `securityContext.runAsUser`, `securityContext.fsGroup` |
| `kubernetes.secrets.credentials.existing` | unchanged |
| `kubernetes.secrets.image-pull.name` | `kubernetes.secrets.imagePull.existing` |
| `kubernetes.libs.download.image: busybox:1.37` | `kubernetes.libs.download.image`, a block: `name: busybox` and `tag: "1.37"`, with `registry` when it names one |

## 3. Removed keys

Each of these is now an unknown key, and the load stops naming it.

| Previous key | What to do |
|---|---|
| `kubernetes.secrets.credentials.create` | delete it: the tool builds `<name>-credentials` from the config's credentials |
| `kubernetes.secrets.credentials.create.name`, `.source`, `.variables`, `.values-file` | delete them; the Secret is always `<name>-credentials` |
| `kubernetes.secrets.image-pull.create` | delete it: the tool builds `<name>-image-pull` from `image.user` and `image.pass` |
| `kubernetes.secrets.image-pull.name` beside `create: true` | delete it; the Secret is always `<name>-image-pull` |
| `kubernetes.secrets.stores` | delete it. A store kept in a Secret you manage names it on the store: `tls.stores.<name>.existing.secret.name` |
| `kubernetes.libs.pvc.create.name` | delete it; the claim is always `<name>-libs` |
| `kubernetes.deployment.image`, `kubernetes.deployment.timezone` | use the top-level `image` and `timezone` |
| `kubernetes.deployment.resources.cpuset` | delete it: a pod cannot be pinned to cores |
| `kubernetes.logging` | use the top-level `logging` |
| `kubernetes.service.enabled`, `kubernetes.service.port` | use `kubernetes.service.ports` ([section 2.4](#24-kubernetes)) |
| `docker.image`, `podman.image`, `docker.timezone`, `podman.timezone` | use the top-level `image` and `timezone` |
| `docker.secrets`, `podman.secrets`, `docker.stores`, `podman.stores` | delete them: credentials and selected stores are delivered with nothing to configure |
| `docker.libs.mount-path`, `podman.libs.mount-path` | delete it: the jars are always at `/app/external/libs` |
| `podman.command` | delete it; `podman.cli` ([section 4](#4-new-keys)) is the new key for a program other than `podman` |
| `podman.mode`, `podman.quadlet`, `podman.base-dir` | delete them: the unit's place is fixed ([configuration.md section 9.4](configuration.md#94-podman)) |
| `management.exposure`, `security.enabled` | delete them: the exposure list is fixed and management security is always on |
| `leader-election.solace` | rename the block `leaderElection.session` |
| `tls.truststore`, `tls.keystore` | define each store under `tls.stores.<name>` and select it on the connection with `truststore:` or `keystore:` |
| `tls.stores.<name>.file`, `.type` | use `existing.pkcs12: <file>`, or `create.jks: <file>` for a JKS |

## 4. New keys

Each has a default, so a file needs none of them. A key marked *later* is
checked now and used by a later release.

| Key | Default | Meaning |
|---|---|---|
| `docker.compose` | unset | `plugin` (`docker compose`) or `standalone` (`docker-compose`); takes effect |
| `podman.cli` | `podman` | the program for the tool's own podman calls; it must be the podman systemd runs the units with, which `deploy` checks after writing the unit and before creating any secret ([configuration.md section 9.1](configuration.md#91-keys-common-to-every-platform)) |
| `docker.context` | unset | `--context` for every docker command |
| `docker.imagePullPolicy`, `podman.imagePullPolicy` | `missing` | when the engine pulls the image |
| `docker.readOnlyRoot`, `podman.readOnlyRoot` | `true` | a read-only root file system |
| `docker.network.mode`, `podman.network.mode` | unset | the engine's network word |
| `kubernetes.contextFile` | unset | `--kubeconfig` for every kubectl command |
| `kubernetes.context` | unset | `--context` for every kubectl command |
| `kubernetes.imagePullPolicy` | unset | `Always`, `IfNotPresent` or `Never` |
| `kubernetes.service.type` | `ClusterIP` | `ClusterIP`, `NodePort` or `LoadBalancer` |
| `kubernetes.service.ports[].name`, `.port`, `.targetPort`, `.protocol` | none; `targetPort` is `port`, `protocol` is TCP | the Service's ports |
| `kubernetes.securityContext.runAsUser`, `.fsGroup` | `1000`, `0` | the pod's ids |
| `kubernetes.containerSecurity.runAsUser`, `.runAsGroup` | `1000`, `0` | the connector's identity, which replaces `run-as` |
| `kubernetes.containerSecurity.readOnlyRootFilesystem` | `true` | a read-only root file system |

## 5. A whole file, before and after

Before, for the previous release:

```yaml
workflows:
  dir: .
  file_pattern: "*"
connections:
  prod-solace:
    solace:
      host: tcps://broker.internal:55443
      msg-vpn: prod
      client-username: connector
      client-password-env: SOL_PASSWORD
      truststore: solace-ca
tls:
  stores:
    solace-ca:
      password-env: SOLACE_TRUSTSTORE_PASSWORD
      existing:
        pkcs12: ./certs/solace-ca.p12
leader-election:
  mode: active_standby
  queue: solmq-connector-mgmt
  conn-ref: prod-solace
solace-defaults:
  reconnect-retries: -1
mq-defaults:
  use-authentication-mqcsp: false
image:
  repo: registry.internal:5000
  name: solace/solace-pubsub-connector-ibmmq
  tag: 3.1.0
  user: svc-puller
  pass-env: REGISTRY_PASSWORD
java-options:
  tool: -Xms512m -Xmx${CONNECTOR_HEAP:1g}
extra-hosts:
- ip: 10.0.0.5
  hostnames:
  - mq1.internal
kubernetes:
  command: kubectl --context prod
  deployment:
    name: solmq-connector
    namespace: solace-connectors
    replicas: 2
    resources:
      cpu: "1"
      memory: 1Gi
    spread: preferred
  service:
    enabled: true
    port: 8090
  run-as: "1000:0"
  libs:
    download:
      urls:
      - https://repo.internal/libs/ibmmq-client.jar
      image: busybox:1.37
  secrets:
    credentials:
      create: true
    image-pull:
      create: true
docker:
  command: docker --context build-host
  name: solmq-connector
  project-name: solace-ibmmq-connectors
  run-as: "1000:0"
  ports:
  - 8090
  resources:
    memory: 1g
  libs:
    dir: ./libs
podman:
  name: solmq-connector
  run-as: "1000:0"
  ports:
  - "8081:8090"
  libs:
    dir: ./libs
```

After, for this release:

```yaml
workflows:
  dir: .
  file_pattern: "*"
connections:
  prod-solace:
    solace:
      host: tcps://broker.internal:55443
      msg-vpn: prod
      client-username: connector
      client-password-env: SOL_PASSWORD
      truststore: solace-ca
tls:
  stores:
    solace-ca:
      password-env: SOLACE_TRUSTSTORE_PASSWORD
      existing:
        pkcs12: ./certs/solace-ca.p12
leaderElection:
  mode: active_standby
  queue: solmq-connector-mgmt
  conn-ref: prod-solace
solaceDefaults:
  reconnect-retries: -1
mqDefaults:
  use-authentication-mqcsp: false
image:
  registry: registry.internal:5000
  name: solace/solace-pubsub-connector-ibmmq
  tag: 3.1.0
  user: svc-puller
  passEnv: REGISTRY_PASSWORD
javaOptions:
  tool: -Xms512m -Xmx1g
extraHosts:
- ip: 10.0.0.5
  hostnames:
  - mq1.internal
kubernetes:
  cli: kubectl
  context: prod
  name: solmq-connector
  namespace: solace-connectors
  replicas: 2
  resources:
    cpu: "1"
    memory: 1Gi
  placement:
    spread: preferred
  service:
    ports:
    - name: management
      port: 8090
  libs:
    download:
      urls:
      - https://repo.internal/libs/ibmmq-client.jar
      image:
        name: busybox
        tag: "1.37"
docker:
  cli: docker
  context: build-host
  name: solmq-connector
  projectName: solace-ibmmq-connectors
  runAs: "1000:0"
  network:
    ports:
    - 8090
  resources:
    memory: 1g
  libs:
    dir: ./libs
podman:
  name: solmq-connector
  runAs: "1000:0"
  network:
    ports:
    - "8081:8090"
  libs:
    dir: ./libs
```

What moved:

- The five top-level names and the three `image` keys took their new spelling.
- `-Xmx${CONNECTOR_HEAP:1g}` became `-Xmx1g`: `javaOptions` refuses a `$`.
- `kubernetes.command` split into `cli` and `context`; `deployment` dissolved
  into `name`, `namespace`, `replicas`, `resources` and `placement`.
- The Service is one entry of `service.ports`; `run-as: "1000:0"` went, since
  it is the default; `secrets` went, since the tool builds both Secrets from
  the credentials and the `image` account.
- The download image became a block.
- `docker.command` split into `cli` and `context`; `ports` moved under
  `network` on docker and podman.

## 6. Flags, namespaces and secrets

- **`--allow-command` and `--command` are gone.** `--allow-command` (every verb
  that runs a program) and `--command` (`status`, `logs`, `cli`) are no longer
  flags, and a script passing either stops with an unknown-flag error (exit 2).
  The program is now the `cli` key of the section (`kubernetes.cli`,
  `docker.cli`, and the new `podman.cli`), which takes any single program: a
  bare name or an absolute path, no whitespace, no shell or control character,
  no leading `-`, run directly and never through a shell. Use `context` and
  `contextFile` for what `--context` and `--kubeconfig` carried. The tool
  prints an info line once per run when the program is not the standard one.
  A privilege-escalation wrapper (`sudo`, `doas`) is still refused: run
  `sudo solmq-conn-util` instead.
- **U+0085 (NEL) is refused** in a checked value, where the earlier character
  check let it through.
- **`remove --no-prompt` keeps the namespace.** `remove` has a new
  `--delete-namespace` flag, and a namespace is removed only when it is given.
  `--no-prompt` alone keeps the namespace and prints the reason. A CI job that
  relied on `remove --no-prompt` deleting an empty namespace must now pass
  `--no-prompt --delete-namespace`. With a terminal the gate asks a yes, then
  the namespace's own name typed back. Reading what the namespace holds needs
  `list` on every namespaced kind; when one is refused the namespace is kept.
  `--delete-namespace` exists for Kubernetes only: on a docker or podman remove
  it is a usage error (exit 2), since those platforms have no namespace.
- **A half-failed podman deploy is redeployed.** A deploy compares the running
  container too (the unit digest label it carries and the secret ids it
  recorded, against podman's store), so one that failed part-way is applied again
  on the next `deploy`.
- **A podman redeploy removes every secret the previous unit mounted that the
  new one does not**, a credential's included; the earlier release removed only
  the document and store secrets.
- **A secret dropped from `env.yaml` stays elsewhere**, apart from what
  `podman remove` and a podman redeploy remove. Only names the current file
  derives are looked at. Remove a dropped one by hand: `podman secret rm <name>` on podman,
  `kubectl delete secret <name> -n <namespace>` on kubernetes.
- **Pods are found by name**, the deployment's name, and no longer by the
  `app=<name>` label selector. A deployment with no pods reports
  `no pods found for deployment/<name> in <namespace>`.
- **`status --all` finds instances by three keys together**: the label
  `app.kubernetes.io/managed-by=solmq-conn-util` the tool stamped at deploy, a
  part of the default instance name (`connector`), and the image's own name
  (`solace-pubsub-connector-ibmmq`, the last path element without tag or digest).
  On kubernetes, if listing every namespace is refused it warns and looks in the
  namespace of `env.yaml`.
