# solmq-conn-util configuration reference

> [!WARNING]
> **Not a supported Solace product.** `solmq-conn-util` was created by Solace
> Professional Services and is supported only by Solace Professional Services --
> not by Solace Support. For help with this tool, contact your Solace
> Professional Services representative rather than opening a Solace Support
> case. This notice covers this tool only, not the Solace PubSub+ Connector for
> IBM MQ that it configures and deploys.

Every key of `env.yaml` and of a workflow file. New here? Start with
[getting-started.md](getting-started.md). For the commands, see
[operations.md](operations.md); for known pitfalls,
[troubleshooting.md](troubleshooting.md); for why things are the way they are,
[DESIGN.md](DESIGN.md).

Write YAML in block style. Flow style (`{ }` / `[ ]`) parses, but a `${VAR}`
passed on to the connector breaks inside flow braces.

## Contents

1. [env.yaml layout](#1-envyaml-layout)
2. [Workflow discovery](#2-workflow-discovery)
3. [Variable references](#3-variable-references)
4. [Workflow files](#4-workflow-files)
5. [Connections](#5-connections)
6. [TLS stores](#6-tls-stores)
7. [Connector defaults](#7-connector-defaults)
8. [Image, timezone and JVM options](#8-image-timezone-and-jvm-options)
9. [Platform sections](#9-platform-sections)
10. [Secrets](#10-secrets)

## 1. env.yaml layout

One `env.yaml` (chosen with `-e`, default `env.yaml`) holds everything but the
workflows:

| Top-level key | Purpose | Section |
|---|---|---|
| `workflows` | which files are workflow files | [2](#2-workflow-discovery) |
| `connections` | reusable connections, referenced by `conn-ref` | [5](#5-connections) |
| `tls.stores` | named truststores and keystores | [6](#6-tls-stores) |
| `logging`, `management`, `security`, `leaderElection`, `solaceDefaults`, `mqDefaults` | connector defaults | [7](#7-connector-defaults) |
| `image`, `timezone`, `javaOptions`, `extraHosts` | shared by every platform | [8](#8-image-timezone-and-jvm-options) |
| `kubernetes`, `docker`, `podman` | one section per platform you deploy to | [9](#9-platform-sections) |

Every section is optional. `env.yaml` holds no secret values, only literals you
choose to put there and `-env` variable names ([section 10](#10-secrets)).

Only the top-level names are camelCase. A key inside a block keeps the spelling
of what it lands in: `conn-ref`, `fail-over`, `health-show-details`,
`password-env` and `workflows.file_pattern` keep the connector's spelling.
The keys shared with the sibling tool `solace-util`, `image` and most platform
keys, are camelCase throughout: `image.userEnv`, `docker.runAs`,
`docker.projectName`.

Relative paths in `env.yaml` (`workflows.dir`, store files, `libs.dir`) resolve
against the env file's directory, so a config folder is portable. A leading
`~` in a path key is the home directory of the user running the tool, as in
`~/certs/ca.p12`. The path keys are `workflows.dir`, `docker.libs.dir`,
`podman.libs.dir`, `kubernetes.contextFile` and every file a TLS store names
(`existing.pkcs12`, `create.certs`, `create.keys`, `create.jks`). `~user/...`,
another account's home, is an error. A `~` anywhere else, or in any other key,
is not expanded.

### 1.1 How env.yaml is read

`validate`, `generate` and `deploy` need the whole file and read it in five
steps. `remove`, `start`, `stop`, `restart`, `status`, `logs` and `cli` take
only steps 1 to 3 and read only the keys they use, so a file holding just
those is enough: the platform section's names (`name`, plus `namespace` on
kubernetes, `projectName` on docker, `rootful` on podman) and its `cli`,
`context` and `contextFile`. Neither check of steps 4 and 5 runs for them, so
a value `validate` would refuse elsewhere in the file does not stop a
teardown, a restart or a look at the logs
([commands.md](commands.md#what-each-command-reads-from-envyaml)). A
kubernetes `remove` also needs `namespace`, and `remove` deletes only what the
keys the file states make ([section 9.6](#96-what-remove-deletes)).

1. The file is decoded strictly. A key the tool does not read is an error that
   names it: a misspelled key, a key in the wrong block, or a key the tool does
   not take. A value of the
   wrong kind is an error that names its key and the kind it takes, such as
   `line 4: kubernetes.service.ports[0].port takes a number`, and never shows
   the value. The exceptions are
   the blocks of connector properties: any other key under
   `connections.<name>.solace`, `connections.<name>.mq` or
   `leaderElection.session` is passed to the connector
   ([section 4.6](#46-passthrough-keys)), and `solaceDefaults`, `mqDefaults`,
   `logging.level`, `leaderElection.fail-over` and
   `kubernetes.placement.affinity` are taken as they stand.
2. Defaults are filled in (each key's default is in its table below).
3. The leading `~` of each path key is expanded.
4. The keys shared with `solace-util` (`image`, `timezone`, `extraHosts` and
   most platform keys) are checked by the shared module, for the platform
   section the command reads. Its messages name the full key path, such as
   `docker.network.ports[1]`, and never show the value.
5. The tool's own rules run.

`validate` prints every problem it finds. `generate` and `deploy` print all
the problems of the shared keys at once, then stop; past those, they stop at
the first problem of the tool's own rules.

No value is expanded from the environment: a `${VAR}` is passed on as written,
or refused where the key has a grammar ([section 3](#3-variable-references)).

## 2. Workflow discovery

```yaml
workflows:
  dir: .                 # folder to scan; default "." (beside env.yaml)
  file_pattern: "*"      # matches workflow base names; default "*"
```

- Every `*.yaml` / `*.yml` file in `dir` whose base name matches `file_pattern`
  is a workflow. The env file itself is always excluded.
- `file_pattern` supports only the `*` wildcard. `?`, `[` and `]` are errors.
- Workflows are numbered `0..N` by sorted file name, after filtering. The number
  is the workflow id in the output (`input-<N>`, `output-<N>`,
  `solace.connector.workflows.<N>`).
- The sort is byte order, as `LC_ALL=C ls` lists the folder: `workflow-10.yaml`
  sorts before `workflow-2.yaml`. Zero-pad past 9 (`workflow-00.yaml` ...
  `workflow-19.yaml`) to keep a file's number equal to its id.
- A folder holds at most 20 workflows (ids 0 to 19) before connector release
  3.2, and at most 100 (ids 0 to 99) from 3.2. The release is the leading
  `major.minor` of `image.tag`. More is an error. A digest, or a tag naming no
  version such as `latest`, leaves the count unchecked. Split the workflows
  across folders, each with its own `env.yaml` and deployment name, and deploy
  each as its own connector.

> [!WARNING]
> Renaming or adding files renumbers the ones after them, and their bindings
> and `solace.connector.workflows.<N>` settings move with them. Durable
> subscription names come from the file's base name and do not change.

## 3. Variable references

<!-- var-fields:begin -->

`solmq-conn-util` never expands a variable reference. A `${VAR}` in a value of
env.yaml or of a workflow file is taken as written, the `$`, braces and all:

- A key with a grammar of its own -- a name, a word from a fixed list, a
  number, an address, a path written into a compose file, unit or manifest --
  refuses `${VAR}` with its usual error, as it refuses any other character
  outside that grammar.
- Any other key passes `${VAR}` on as written: into `application.yml` for a
  connection field, a destination or a user name, or as part of the name for a
  file or folder the tool reads (`workflows.dir`, a store's source files).
- Credential fields never expand. A literal credential (`client-password`,
  `password`, `image.pass`, ...) is used as written, and a `${...}` in it
  warns; to read a credential from the environment, name the variable in the
  `-env` form ([section 10.1](#101-declaring-a-credential)), which takes a
  bare name and refuses `${VAR}`.
- `tls.stores.<name>.existing.pkcs12` is refused only when a docker section is
  checked, which bind-mounts the file by its path; kubernetes and podman read
  the file under the name as written.
- The generator page does not expand either: it previews `${VAR}` as written.
- Verbatim passthrough is not checked: `api-properties`,
  `additional-properties`, any other `solace:`/`mq:` key, `consumer`,
  `producer`, `transform`, `transform-headers`, `solaceDefaults`,
  `mqDefaults`, `logging.level` and `leaderElection.fail-over` reach the
  connector as typed, for Spring to resolve at run time, and
  `kubernetes.placement.affinity` reaches the Deployment as typed.

Every other string key, and what validate does with `${X}` in it. In a key,
`<name>` is a store or connection name, `<alias>` a `create.certs` alias,
`<label>` a nodeSelector label, `[i]` and `[j]` list indexes, and `<side>` is
`source` or `target` in a workflow file.

| Key | `${X}` |
| --- | --- |
| `workflows.dir` | passed on |
| `workflows.file_pattern` | passed on |
| `image.registry` | refused |
| `image.name` | refused |
| `image.tag` | refused |
| `image.user` | passed on |
| `image.pass` | passed on |
| `image.userEnv` | refused |
| `image.passEnv` | refused |
| `timezone` | refused |
| `javaOptions.tool` | refused |
| `javaOptions.jdk` | refused |
| `extraHosts[i].ip` | refused |
| `extraHosts[i].hostnames[j]` | refused |
| `tls.stores.<name>.password` | passed on |
| `tls.stores.<name>.password-env` | refused |
| `tls.stores.<name>.create.certs[i]` | passed on |
| `tls.stores.<name>.create.certs.<alias>` | passed on |
| `tls.stores.<name>.create.keys[i].cert` | passed on |
| `tls.stores.<name>.create.keys[i].chain[j]` | passed on |
| `tls.stores.<name>.create.keys[i].key` | passed on |
| `tls.stores.<name>.create.jks` | passed on |
| `tls.stores.<name>.existing.pkcs12` | refused |
| `tls.stores.<name>.existing.secret.name` | refused |
| `tls.stores.<name>.existing.secret.key` | refused |
| `logging.syslog.host` | refused |
| `logging.syslog.protocol` | refused |
| `management.health-show-details` | passed on |
| `security.users[i].name` | passed on |
| `security.users[i].password` | passed on |
| `security.users[i].password-env` | refused |
| `security.users[i].roles[j]` | refused |
| `leaderElection.mode` | refused |
| `leaderElection.queue` | passed on |
| `leaderElection.conn-ref` | passed on |
| `leaderElection.session.host` | passed on |
| `leaderElection.session.msg-vpn` | passed on |
| `leaderElection.session.client-username` | passed on |
| `leaderElection.session.client-username-env` | refused |
| `leaderElection.session.client-password` | passed on |
| `leaderElection.session.client-password-env` | refused |
| `leaderElection.session.key-alias` | passed on |
| `leaderElection.session.truststore` | refused |
| `leaderElection.session.keystore` | refused |
| `connections.<name>.solace.host` | passed on |
| `connections.<name>.solace.msg-vpn` | passed on |
| `connections.<name>.solace.client-username` | passed on |
| `connections.<name>.solace.client-username-env` | refused |
| `connections.<name>.solace.client-password` | passed on |
| `connections.<name>.solace.client-password-env` | refused |
| `connections.<name>.solace.key-alias` | passed on |
| `connections.<name>.solace.truststore` | refused |
| `connections.<name>.solace.keystore` | refused |
| `connections.<name>.mq.conn-name` | passed on |
| `connections.<name>.mq.queue-manager` | passed on |
| `connections.<name>.mq.channel` | passed on |
| `connections.<name>.mq.user` | passed on |
| `connections.<name>.mq.user-env` | refused |
| `connections.<name>.mq.password` | passed on |
| `connections.<name>.mq.password-env` | refused |
| `connections.<name>.mq.cipher` | passed on |
| `connections.<name>.mq.key-alias` | passed on |
| `connections.<name>.mq.truststore` | refused |
| `connections.<name>.mq.keystore` | refused |
| `kubernetes.cli` | refused |
| `kubernetes.contextFile` | refused |
| `kubernetes.context` | refused |
| `kubernetes.name` | refused |
| `kubernetes.namespace` | refused |
| `kubernetes.imagePullPolicy` | refused |
| `kubernetes.resources.memory` | refused |
| `kubernetes.resources.cpu` | refused |
| `kubernetes.placement.spread` | refused |
| `kubernetes.placement.nodeSelector.<label>` | refused |
| `kubernetes.placement.tolerations[i].key` | refused |
| `kubernetes.placement.tolerations[i].operator` | refused |
| `kubernetes.placement.tolerations[i].value` | refused |
| `kubernetes.placement.tolerations[i].effect` | refused |
| `kubernetes.service.type` | refused |
| `kubernetes.service.ports[i].name` | refused |
| `kubernetes.service.ports[i].protocol` | refused |
| `kubernetes.secrets.credentials.existing` | refused |
| `kubernetes.secrets.imagePull.existing` | refused |
| `kubernetes.securityContext.runAsUser` | refused |
| `kubernetes.securityContext.fsGroup` | refused |
| `kubernetes.containerSecurity.runAsUser` | refused |
| `kubernetes.containerSecurity.runAsGroup` | refused |
| `kubernetes.libs.pvc.existing` | refused |
| `kubernetes.libs.pvc.create.storage` | refused |
| `kubernetes.libs.pvc.create.nfs.server` | refused |
| `kubernetes.libs.pvc.create.nfs.path` | refused |
| `kubernetes.libs.download.urls[i]` | refused |
| `kubernetes.libs.download.image.registry` | refused |
| `kubernetes.libs.download.image.name` | refused |
| `kubernetes.libs.download.image.tag` | refused |
| `kubernetes.libs.download.pvc` | refused |
| `docker.cli` | refused |
| `docker.compose` | refused |
| `docker.context` | refused |
| `docker.projectName` | refused |
| `docker.name` | refused |
| `docker.restart` | refused |
| `docker.imagePullPolicy` | refused |
| `docker.runAs` | refused |
| `docker.network.mode` | refused |
| `docker.network.ports[i]` | refused |
| `docker.resources.memory` | refused |
| `docker.resources.cpu` | refused |
| `docker.resources.cpuset` | refused |
| `docker.libs.dir` | refused |
| `podman.cli` | refused |
| `podman.name` | refused |
| `podman.restart` | refused |
| `podman.imagePullPolicy` | refused |
| `podman.runAs` | refused |
| `podman.network.mode` | refused |
| `podman.network.ports[i]` | refused |
| `podman.resources.memory` | refused |
| `podman.resources.cpu` | refused |
| `podman.resources.cpuset` | refused |
| `podman.libs.dir` | refused |
| `<side>.solace.conn-ref` | passed on |
| `<side>.solace.host` | passed on |
| `<side>.solace.msg-vpn` | passed on |
| `<side>.solace.client-username` | passed on |
| `<side>.solace.client-username-env` | refused |
| `<side>.solace.client-password` | passed on |
| `<side>.solace.client-password-env` | refused |
| `<side>.solace.key-alias` | passed on |
| `<side>.solace.truststore` | refused |
| `<side>.solace.keystore` | refused |
| `<side>.solace.queue` | passed on |
| `<side>.solace.topic` | passed on |
| `<side>.mq.conn-ref` | passed on |
| `<side>.mq.conn-name` | passed on |
| `<side>.mq.queue-manager` | passed on |
| `<side>.mq.channel` | passed on |
| `<side>.mq.user` | passed on |
| `<side>.mq.user-env` | refused |
| `<side>.mq.password` | passed on |
| `<side>.mq.password-env` | refused |
| `<side>.mq.cipher` | passed on |
| `<side>.mq.key-alias` | passed on |
| `<side>.mq.truststore` | refused |
| `<side>.mq.keystore` | refused |
| `<side>.mq.queue` | passed on |
| `<side>.mq.topic` | passed on |
<!-- var-fields:end -->

## 4. Workflow files

One file is one flow: consume from `source`, produce to `target`.

```yaml
enabled: true          # optional; default true
source:                # exactly one of solace:/mq:, with exactly one queue:/topic:
  mq:
    conn-name: mqhost.internal(1414)
    queue-manager: QM1
    channel: DSU.SVRCONN
    user: appuser
    password-env: MQ_PASSWORD
    tls: true
    cipher: TLS_RSA_WITH_AES_256_CBC_SHA256
    truststore: mq-ca          # a tls.stores name
    keystore: mq-client        # presents a client certificate (mTLS)
    key-alias: mq-client
    queue: ORDERS.OUT
target:
  solace:
    host: tcps://broker.internal:55443
    msg-vpn: prod
    client-username: connector
    client-password-env: SOL_PASSWORD
    truststore: solace-ca
    keystore: solace-client
    key-alias: solace-client
    queue: Q.FROM-MQ.ORDERS
```

Each side names exactly one system and exactly one destination. Any direction
works. The one rejected shape is a Solace `topic:` as a source
([section 4.7](#47-destination-rules)). You never write `destination-type` or a
durable name; both are derived.

### 4.1 Top-level keys

| Key | Required | Default | Meaning |
|---|---|---|---|
| `enabled` | no | `true` | `false` emits the workflow disabled |
| `source` | yes | | the consuming side |
| `target` | yes | | the producing side |
| `transform` | no | | header and payload transforms ([section 4.8](#48-transforms)) |
| `transform-headers` | no | | deprecated header-only transforms; not with `transform` |

### 4.2 `solace:` side

| Key | Required | Meaning |
|---|---|---|
| `host` | yes | `tcp://` (plaintext) or `tcps://` (TLS) |
| `msg-vpn` | yes | message VPN |
| `client-username` | no | omit only for certificate or OAuth auth |
| `client-password` / `-env` | no | prefer `-env` ([section 10.1](#101-declaring-a-credential)) |
| `truststore` | no | `tls.stores` name the broker certificate is validated against; needs `tcps://`. Unset: the JVM's default CA bundle |
| `keystore` | no | `tls.stores` name holding the client certificate (mTLS); needs `tcps://` |
| `key-alias` | no | picks one key in that keystore; needs `keystore` |
| `queue` / `topic` | one of | `topic` is valid on a target only |
| `api-properties` | no | verbatim map to `solace.java.api-properties` |
| `consumer` / `producer` | no | verbatim per-binding tuning |
| any other key | no | passed through as `solace.java.<key>` ([section 4.6](#46-passthrough-keys)) |

Notes:

- For certificate authentication by the broker, also set
  `AUTHENTICATION_SCHEME: AUTHENTICATION_SCHEME_CLIENT_CERTIFICATE` in
  `api-properties`. The tool does not write it.
- The tool writes only store wiring into `api-properties`
  (`SSL_TRUST_STORE*`, `SSL_KEY_STORE*`, `SSL_PRIVATE_KEY_ALIAS`). Validation
  policy is yours: `SSL_VALIDATE_CERTIFICATE`,
  `SSL_VALIDATE_CERTIFICATE_HOST`, `SSL_VALIDATE_CERTIFICATE_DATE`
  ([section 6.3](#63-certificate-validation)).

### 4.3 `mq:` side

| Key | Required | Meaning |
|---|---|---|
| `conn-name` | yes | `host(port)`; comma-separate for multi-instance queue managers |
| `queue-manager` | yes | |
| `channel` | yes | server-connection channel |
| `user` / `-env` | no | omit for certificate or channel (MCA) auth |
| `password` / `-env` | no | prefer `-env` |
| `tls` | no | `true` enables TLS |
| `cipher` | no | JCE cipher name, to `WMQ_SSL_CIPHER_SUITE`; needs `tls: true` |
| `truststore` | no | `tls.stores` name; needs `tls: true`. Unset: the JVM's default CA bundle |
| `keystore` | no | `tls.stores` name holding the client certificate (mTLS); needs `tls: true` |
| `key-alias` | no | picks one key in that keystore; needs `keystore` |
| `queue` / `topic` | one of | a `topic:` source is a durable subscription, auto-named |
| `additional-properties` | no | verbatim map to `ibm.mq.additional-properties` |
| `consumer` / `producer` | no | verbatim per-binding tuning |
| any other key | no | passed through as `ibm.mq.<key>` ([section 4.6](#46-passthrough-keys)) |

Notes:

- `tls: true` alone does not negotiate TLS. The IBM MQ client needs a cipher
  suite, so without `cipher:` (or an `ssl-cipher-suite` / `ssl-cipher-spec`
  key) the connection is plaintext. `validate` warns. Name the JCE equivalent
  of the channel's `SSLCIPH`, for example `TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384`
  for `ECDHE_RSA_AES_256_GCM_SHA384`.
- `additional-properties` keys are `WMQ_*` constant names or raw `XMSC_*`
  names. `USER_AUTHENTICATION_MQCSP` must be written
  `XMSC_USER_AUTHENTICATION_MQCSP`. A value that reads as a number or boolean
  is typed as such.
- Common passthrough keys: `use-authentication-mqcsp: false` (pre-9.2.1
  password mode), `application-name`, `client-id`, `ccdt-url`, `reconnect`, a
  `pool:` block. `user-authentication-mqcsp` is accepted too.

### 4.4 Reusing a connection (`conn-ref`)

A side may set `conn-ref: <name>` instead of connection fields, naming an entry
of `connections:` ([section 5](#5-connections)):

```yaml
source:
  mq:
    conn-ref: mq-archive
    queue: ARCHIVE.REPLAY.OUT
target:
  solace:
    conn-ref: prod-solace
    topic: archive/from-mq
```

- A `conn-ref` side carries only `queue:`/`topic:` and `consumer:`/`producer:`.
  Any connection field beside `conn-ref` is an error.
- The referenced connection must exist and match the side's system.

### 4.5 Binders and durable names

- Two sides with the same connection details, inline or by `conn-ref`,
  collapse into one binder. Only connections a workflow uses become binders.
- Binder names come from the connection name. Inline connections get
  `sol-conn-N` / `mq-conn-N`. A clash is disambiguated with `-2`, `-3`.
- Two sides on one binder must agree on password, `truststore`, `keystore` and
  `key-alias`. Disagreement is an error. A differing `cipher` warns and takes
  the last value.
- An MQ `topic:` source gets a stable, auto-generated
  `durable-subscription-name` derived from the connection, the topic and the
  file name. Renaming the file changes the name and orphans the old
  subscription.

### 4.6 Passthrough keys

Any key under `solace:` or `mq:` that the tool does not read itself passes
through verbatim, as `solace.java.<key>`, `ibm.mq.<key>`, or
`solace.connector.management.session.<key>` for the management session. There
is no allowlist: the connector owns that vocabulary and ignores what it does not
read. Rules, checked on every command:

| Found | Result |
|---|---|
| another spelling of a key the tool reads (`queueManager`, `clientPassword`) | error: Spring would bind it twice, or a credential would land as a literal |
| `ssl-bundle` | error: derived from `tls:` and the selected stores |
| a key that is not a plain property name (letters, digits, `. _ - [ ]`) | error |
| `ssl-cipher-suite` beside `cipher:` on one side | error: the cipher suite set twice |
| a key within a typo of one the tool reads | warning ("did you mean") |
| an `-env` suffix on a non-credential key | warning: it is a plain property |
| a secret-looking key with a literal value | warning: reference a mounted credential as `${NAME}` |
| `use-ibm-cipher-mappings` or `jks.*` on a `tls: true` side | warning: fights the tool's TLS wiring |
| a fixed `client-name` under `active_*` | warning: every replica shares it; use `${HOSTNAME}` |

Two sides on one binder merge their passthrough keys; the last by file name
wins a disagreement, with a warning.

### 4.7 Destination rules

| Shape | Result | Fix |
|---|---|---|
| Solace `topic:` as a source | error | consume from a queue subscribed to the topic |
| Solace `queue:` as a target | warning | publish to a topic and let the broker route |
| MQ `topic:` as a source | allowed; durable subscription auto-named | |
| any MQ queue or topic | allowed | |

Warnings never block generation.

### 4.8 Transforms

The connector's `transform:` block goes at the top level of the workflow file
and is written to `solace.connector.workflows.<N>.transform` verbatim:

```yaml
transform:
  enabled: true
  source-payload:
    content-type: application/json
  target-payload:
    content-type: application/json
  expressions:
    - transform: "target['payload'] = source['payload']"
    - transform: "var['split'] = #splitString(source['payload']['passengers'], ',', 3)"
    - transform: "target['payload']['passengers'] = {:}"
    - transform: "target['payload']['passengers']['capacity'] = #convertStringToNumber(var['split'][0])"
```

| Key | Meaning |
|---|---|
| `enabled` | `true` applies the block; the connector's default is `false`, which leaves it off |
| `source-payload.content-type` | `application/json`, or the default `application/vnd.solace.micro-integration.unspecified` (payload unreadable) |
| `target-payload.content-type` | the same for the target |
| `expressions` | ordered list of `- transform: "<SpEL>"` |

Behaviour worth knowing:

- No source header reaches the target unless an expression sets it.
- Setting `scst_targetDestination` routes the message to that destination.
- Until an expression writes `target['payload']`, the payload is copied through.
- Quote each expression. Unquoted, YAML cuts it at the first ` #`, which every
  `#function()` call has. That cut is reported as an error.
- The tool checks the block's shape, not the SpEL. Reference: Solace's
  [Message transforms](https://docs.solace.com/Micro-Integrations/Self-Managed/Message-transforms.htm)
  and [Transformation functions](https://docs.solace.com/Micro-Integrations/Self-Managed/Transformation-functions.htm).

Shape checks, on every command:

| Found | Result |
|---|---|
| `transform:` not a mapping, `expressions:` not a list, a malformed item, a key given twice | error, with the correct shape |
| an unknown key at any level | warning: passed through |
| a `content-type` other than the two above | warning: passed through |
| empty `expressions:`, or neither expressions nor a content type | warning: the block does nothing |
| expressions or a content type, and no `enabled: true` | warning: the block is not applied |
| `enabled:` not a true or false value (`yes`, `1`) | warning: the tool cannot report whether the block applies |
| `enabled:` a list or mapping | error |
| `transform` or `transform-headers` under a side or its blocks | error: move it to the top level |
| `transform-payload(s)` anywhere | error: write payload expressions in `transform:` |
| any other `transform...` key, in a workflow file or in `env.yaml` | error: a typo, or the wrong file |

**`transform-headers` is deprecated** (by Solace since connector 2.9.0, still
read by 3.1.0). The tool passes it through and `validate` warns per file. A file
carrying both sections is an error. To migrate:

```yaml
# before
transform-headers:
  expressions:
    route: "T(String).format('%s/%s', headers.region, headers.status)"
    count: "headers.count.toString()"
```

```yaml
# after
transform:
  enabled: true
  expressions:
    - transform: "target['headers']['route'] = #joinString('/', source['headers']['region'], source['headers']['status'])"
    - transform: "target['headers']['count'] = #convertNumberToString(source['headers']['count'])"
```

1. Add `enabled: true` to the block.
2. Each `<header>: <expr>` becomes `- transform: "target['headers']['<header>'] = <expr>"`.
3. `headers.<name>` becomes `source['headers']['<name>']`; Java methods become
   Solace functions (`T(String).join()` to `#joinString()`, `.split()` to
   `#splitString()`, `.toString()` to `#convertNumberToString()`).
4. Add an expression for every header the target still needs.
   `transform-headers` carried headers over by default; `transform:` carries
   none.

## 5. Connections

Define a connection once and reference it with `conn-ref`:

```yaml
connections:
  prod-solace:
    solace:
      host: tcps://broker.internal:55443
      msg-vpn: prod
      client-username: connector
      client-password-env: SOL_PASSWORD
      truststore: solace-ca
      keystore: solace-client
      key-alias: solace-client
      api-properties:
        REAPPLY_SUBSCRIPTIONS: true
  mq-archive:
    mq:
      conn-name: mqhost-archive.internal(1414)
      queue-manager: QM_ARCHIVE
      channel: DSU.SVRCONN
      user: appuser
      password-env: MQ_ARCHIVE_PASSWORD
      tls: true
      cipher: TLS_RSA_WITH_AES_256_CBC_SHA256
      truststore: mq-ca
```

A connection takes every key of a side except `queue:`/`topic:`. Identical
connections, referenced or inline, share one binder.

## 6. TLS stores

```yaml
tls:
  stores:
    solace-ca:                         # a PKCS12 you provide
      password-env: SOLACE_TRUSTSTORE_PASSWORD
      existing:
        pkcs12: ./certs/solace-ca.p12
    mq-ca:                             # built at deploy from certificate files
      password-env: MQ_TRUSTSTORE_PASSWORD
      create:
        certs:
          root: ./pem/mq-root.pem
          issuing: ./pem/mq-issuing.pem
```

| Key | Meaning |
|---|---|
| `<name>` | lowercase letters, digits and single hyphens, at most 63 characters; it names the mounted file |
| `password` / `password-env` | opens an existing store, encrypts a created one; required |
| `existing.pkcs12` | a PKCS12 file on the deploy host |
| `existing.secret` | kubernetes only: `{name, key}` of a Secret you manage that holds the store ([section 9.2](#92-kubernetes)) |
| `create` | built by `deploy` from certificate files or a JKS ([section 6.2](#62-created-stores)) |

Rules:

- A store has at most one host-side source, `existing.pkcs12` or `create`, and
  may name a Secret beside it. Kubernetes then reads the Secret; docker and
  podman use the host source. A store with only a Secret is kubernetes-only.
- A store with neither `create` nor `existing` is an error.
- Every store is PKCS12. `tls.truststore`, `tls.keystore`, and a store's
  `file` / `type` are unknown keys, so they are errors: name each store under
  `tls.stores`.
- A store no connection selects is neither mounted nor built, and warns.
- Inside the container every selected store is
  `/app/external/classpath/truststores/<name>`, on every platform.

### 6.1 Existing stores

Every verb that reads a PKCS12 (`validate`, kubernetes `generate`/`deploy`,
docker and podman `deploy`) opens it with its password first. It refuses a file
that is not PKCS12 (a renamed JKS, a PEM) or that the password does not open.
It warns about a truststore without Java's trusted-certificate attribute, which
Java loads as empty; an `openssl pkcs12 -export -nokeys` store made without
`-jdktrust` is the usual case. Let the tool build it instead.

### 6.2 Created stores

```yaml
tls:
  stores:
    broker-ca:                     # truststore from a list (aliases broker-ca-1, -2, ...)
      password-env: BROKER_CA_PASSWORD
      create:
        certs:
          - ./pem/broker-root.pem
          - ./pem/broker-issuing.pem
    partner-ca:                    # truststore from a map (each name is the alias)
      password-env: PARTNER_CA_PASSWORD
      create:
        certs:
          root: ./pem/partner-root.pem
    client-id:                     # keystore
      password-env: CLIENT_ID_PASSWORD
      create:
        keys:
          - cert: ./pem/client.pem   # may hold its chain
            chain:
              - ./pem/broker-issuing.pem
            key: ./pem/client.key    # unencrypted PKCS#1, PKCS#8 or SEC1
    legacy-ca:
      password-env: LEGACY_CA_PASSWORD
      create:
        jks: ./legacy/truststore.jks
```

| `create:` key | Takes | Makes |
|---|---|---|
| `certs` | a list or alias map of certificate files (PEM or DER, several per file) | a truststore, each certificate a trust anchor |
| `keys` | exactly one `{cert, chain?, key}` | a keystore holding that key with its chain, ordered by issuer |
| `jks` | a JKS opened with the store's password | a truststore of its trusted entries, or a keystore if it holds one private key and nothing else |

Rules:

- A created store is a truststore or a keystore, never both. Define a second
  store for the other role.
- Selecting a key-based store as `truststore:`, or a certificate-based one as
  `keystore:`, is an error.
- A created keystore holds one key, which Java names `1`. A `key-alias` on a
  connection selecting it is an error.
- Aliases ignore case; two that differ only in case are an error, and so is
  an alias listed twice or one that is not a plain name.

What is checked, and when:

- `deploy`, and `generate --platform kubernetes`, read the sources and the
  password, so both must be present. `validate` builds the store too, for every
  platform section, with a stand-in password when the variable is unset. A
  variable set but empty is an error. `generate config` never opens stores.
- Errors: a file with no certificate, an encrypted private key (decrypt with
  `openssl pkey -in key.pem -out plain.pem`), more than one key in a key file,
  no certificate matching the key, an expired client certificate, a JKS the
  password does not open, a JCEKS (convert with `keytool -importkeystore
  -srcstoretype JCEKS -deststoretype PKCS12`), a file that is already PKCS12
  (use `existing:`).
- Warnings: a certificate expired or expiring within 30 days, a certificate
  that is not a CA, a certificate outside the key's chain (left out), a
  repeated certificate (kept once).

Where a created store goes:

| Platform | Delivery |
|---|---|
| kubernetes | the `<name>-stores` Secret, or not built when the store also names `existing.secret` |
| docker | a base64 compose secret from deploy's environment, decoded into memory at every start |
| podman | the podman secret `<name>-tls-<store>` |
| `generate config` | referenced at its mount path, never built |

### 6.3 Certificate validation

A connection that selects no truststore validates against the JVM's default CA
bundle (an MQ binder that selects nothing gets no SSL bundle). One that selects
no keystore presents no client certificate.

The tool writes no validation policy for Solace. The API validates the broker
certificate by default. A `tcps://` connection whose `api-properties` set
`SSL_VALIDATE_CERTIFICATE: false` gets exactly that, truststore or not. The
API reads the key in any letter case, so `ssl_validate_certificate` counts too.
Every command reports it:

| Found | Result |
|---|---|
| `SSL_VALIDATE_CERTIFICATE: false` | warning naming the host and every side it reaches |
| a value other than `true`/`false` (`no`, `0`, `${VAR}`) | warning: posture cannot be reported |
| a dash or camelCase spelling (`ssl-validate-certificate`) | warning: likely ignored by the API |
| two spellings that differ only in case, in one `api-properties` block | error: keep one |
| two sides on one binder with different values | error |
| an inline management session differing from the workflow sides | warning: use `conn-ref` |

Prefer trusting the broker's CA. Reach for `SSL_VALIDATE_CERTIFICATE_HOST:
false` or `SSL_VALIDATE_CERTIFICATE_DATE: false` when only the host name or the
expiry is the problem.

### 6.4 Rotating a store

Replace the file (a created store's source or an existing PKCS12) and run
`deploy`. The connector reads stores only at start:

| Platform | After `deploy` |
|---|---|
| podman | the unit is restarted by `deploy` |
| docker | the container is recreated when any selected store changed |
| kubernetes | pods are not restarted: run `solmq-conn-util restart`, also after updating a Secret you manage |

## 7. Connector defaults

```yaml
logging:
  level:
    root: INFO
    com.solace.connector: INFO
  syslog:                        # optional; also ships log lines to syslog
    host: syslog.internal
    port: 514
    protocol: udp
management:
  port: 8090
  health-show-details: always
security:                        # optional; the tool's own read-only account is added regardless
  users:
  - name: ops
    password-env: OPS_PASSWORD
    roles:
    - admin                      # needed to POST to /actuator/workflows
leaderElection:                  # standalone | active_active | active_standby
  mode: active_standby
  queue: solmq-connector-mgmt    # exclusive management queue (active_* only)
  conn-ref: prod-solace          # management session (or an inline session: block)
  fail-over:                     # optional; emitted verbatim
    max-attempts: 5
solaceDefaults:
  connect-retries: -1
  reconnect-retries: -1
mqDefaults:
  use-authentication-mqcsp: false
```

| Key | Meaning |
|---|---|
| `logging.level` | verbatim, order preserved |
| `logging.syslog` | `host`, `port`, `protocol` (`udp` default, or `tcp`). Emits `logback-spring.xml` and `LOGGING_SYSLOG_*` env vars on every platform; appname is the instance name. `tcp` needs the `logstash-logback-encoder` jar on the classpath: fetch it with `download jar syslog` and ship it via `libs` |
| `management.port` | always emitted, default `8090`. Keep it above 1023. Nothing publishes it on its own: list it in `docker.network.ports`, `podman.network.ports` or `kubernetes.service.ports` to reach it from outside |
| `management.health-show-details` | default `always`, so `/actuator/health` names each component; `when-authorized` or `never` restricts it. The status health group below uses the same value |
| `security.users` | extra accounts: `{name, password or password-env, roles}`. Omit `roles` for a read-only account; add `admin` for read/write. Roles are passed through verbatim, not checked against a list |
| `leaderElection.mode` | `standalone` (default; requires `kubernetes.replicas: 1`), `active_active`, `active_standby` |
| `leaderElection.queue` | management queue; required for `active_*` |
| `leaderElection.conn-ref` / `session` | the Solace management session; required for `active_*`. Exactly one. `session:` is a full Solace connection block; `queue:`, `topic:`, `consumer:` and `producer:` inside it are errors |
| `leaderElection.fail-over` | optional map, emitted verbatim |
| `solaceDefaults` | merged into every Solace binder's `solace.java.*` and into the management session. A connection's own key of the same name wins |
| `mqDefaults` | merged into every MQ binder's `ibm.mq.*`. A connection's own key wins. `channel` and `user` are rejected here |

Not configurable: management security is always on, and the actuator exposure
list is always `health,info,metrics,leaderelection,workflows`. `security.enabled` and `management.exposure` are unknown keys.

Every generated config also declares a health group named `solmq`, served at
`/actuator/health/solmq`. It includes every health component and answers HTTP
200 even when the status is `DOWN` or `OUT_OF_SERVICE`. The status script reads
the health document from it. `/actuator/health` keeps the standard 503 for a
`DOWN` instance, so a monitor polling it sees no change.

The management session reuses a binder's credential secrets when it points at a
broker the workflows already bind. Changing `solaceDefaults` changes the
rendered session too, so the next `deploy` writes a different `application.yml`.
On docker and podman a running service is recreated or restarted after the deploy
question; on kubernetes run `solmq-conn-util restart`.

### 7.1 The reserved status account

Every generated `application.yml` carries a read-only actuator account named
`solmq-status`. The `status` script and the health probes authenticate as it.

- The name is reserved: a `security.users` entry called `solmq-status` is an
  error.
- The password comes from `SECURITY_USER_SOLMQ_STATUS_PASSWORD` when that
  variable is set and non-empty. Otherwise, on docker and podman, the tool derives one (32
  lowercase hex characters, an HMAC keyed by the deployment's resolved credentials over its
  name), so it is the same on every regenerate until a credential or the name changes. On
  kubernetes, for `generate config`, and with no credential to key on, it generates a random
  one from a CSPRNG instead: on kubernetes the password sits in the config Secret
  `<name>-config`, which may be readable where the credentials' Secret is not, and a
  derived value would let that reader check guesses at a credential offline.
- It is rendered as a literal inside `application.yml`, so anyone who can read
  the config Secret, the environment `deploy` hands compose or the podman secret
  can read it; the compose file itself holds none of it. Never reuse a password you
  use elsewhere.
- The account is GET-only on `health`, `leaderelection` and `workflows`.

## 8. Image, timezone and JVM options

These are declared once, at the top level. An `image:` or `timezone:` inside a
platform section is an unknown key.

```yaml
image:
  registry: registry.internal:5000   # registry host only; omit for Docker Hub
  name: solace/solace-pubsub-connector-ibmmq
  tag: 2.13.0
  user: svc-puller                   # only to build the kubernetes image-pull Secret
  passEnv: REGISTRY_PASSWORD
timezone: Asia/Singapore             # optional; the container's TZ
javaOptions:
  tool: >-                           # JAVA_TOOL_OPTIONS
    -Xms512m
    -Xmx1g
    -XX:+HeapDumpOnOutOfMemoryError
    -XX:HeapDumpPath=/tmp
  jdk: --add-opens=java.base/java.lang=ALL-UNNAMED   # JDK_JAVA_OPTIONS
```

| Key | Meaning |
|---|---|
| `image.registry` | registry host, with an optional port, only. A Docker Hub namespace such as `solace/` belongs in `name` |
| `image.name` | the repository path: lower case, no registry host |
| `image.tag` | a tag, or a `sha256:` digest; one is required. Pin it: `latest` moves between connector lines, and a digest pins exactly |
| `image.user` / `userEnv`, `image.pass` / `passEnv` | registry account, used only to build the kubernetes image-pull Secret ([section 10.4](#104-registry-credentials)) |
| `timezone` | an IANA name such as `Europe/Paris`. Unset: no `TZ` is set |
| `javaOptions.tool` | JVM options only (`-X`, `-XX`, `-D`, `-javaagent`); read by every JVM in the container |
| `javaOptions.jdk` | anything the `java` launcher accepts, `--add-opens` and `@argfiles` included; not `-jar` |

The `image` block and `timezone` are checked by the shared module on every
platform section the command reads.

`javaOptions` rules:

- Each value is one string of space-separated options; a `>-` block is the same
  thing. A list is a parse error.
- Quotes, backslash, backtick, any `$` and control characters (C0 and C1) are
  errors, as are invisible formatting characters (a zero-width space, a
  bidirectional override) and invalid UTF-8; re-save the env file as UTF-8. A
  `${VAR}` is not expanded, so write the value itself (`-Xmx1g`, not
  `-Xmx${HEAP}`). A ` #` inside a `>-` block is an error (it would be part of
  the value).
- When an MQ binder uses TLS the tool sets
  `-Dcom.ibm.mq.cfg.useIBMCipherMappings=false` first and appends `tool` after
  it, so your value of the same property wins.
- Both variables make the JVM print a `Picked up ...` line at start.
- The run-as identity cannot write to `/`, so point a heap dump at `/tmp`.
- docker and podman `resources.memory` is the container memory limit, and the
  JVM sizes its default heap from it. Set `-Xmx` below it to leave headroom.

### Extra hosts

`extraHosts` adds static entries to the container's `/etc/hosts`. It is
top-level and applies to every platform in the file. It is a key of the shared
module, checked by it.

```yaml
extraHosts:
- ip: 10.0.0.5
  hostnames:
  - mq1.internal
  - mq1
- ip: host-gateway                   # docker and podman only
  hostnames:
  - host.docker.internal
```

| Key | Meaning |
|---|---|
| `extraHosts[].ip` | required; an IPv4 or IPv6 address with no zone and no brackets, or `host-gateway` |
| `extraHosts[].hostnames` | required; one or more DNS host names such as `mq1.internal` |

Rules:

- A hostname listed twice, in one entry or two, is an error. An empty list is
  fine. Every problem of every entry is reported, each at its entry, such as
  `extraHosts[1].ip`.
- `host-gateway` is the host itself. It works on docker and podman only.
- On podman any entry needs podman 5.3 or newer, the first release whose quadlet
  takes `AddHost=`. `deploy` and `validate` ask the installed podman: below 5.3
  `validate` reports an error and `deploy` warns and goes on; a version that
  cannot be read is a warning in both.
- A pod's `hostAliases` takes an address only, so on kubernetes a `host-gateway`
  entry is an error in `validate` when the `kubernetes` section is present.
  Every other command leaves the entry out of the Deployment without a word, so
  one file can serve docker, podman and kubernetes. Give the node's IP instead
  if pods need it.

| Platform | Where each hostname goes |
|---|---|
| docker | compose `extra_hosts:`, one `<hostname>:<ip>` item per hostname |
| podman | one `AddHost=<hostname>:<ip>` line per hostname in the unit |
| kubernetes | the pod's `hostAliases:`, one item per entry |

### Connector 2.x and 3.x

| | 2.x | 3.x |
|---|---|---|
| Spring Boot | 3 | 4 |
| Java | 17 | 25 |
| Jackson | 2 | 3 |
| Solace Spring Cloud | 5 | 6 |

Driven by `tag`: `download jar` picks the jar list and the syslog encoder line
for the release you deploy, and the status script reads health under either
Spring Boot's key order. The generated `application.yml` is the same for both.
Solace Spring Cloud 6 changes some message headers (`contentType` is not
mapped to `httpContentType`; `solace_scst_messageVersion` and `SOURCE_DATA` are
not set); check your `api-properties` and downstream consumers.

## 9. Platform sections

Each section is optional. `generate` renders the resolved platform's artifacts,
`deploy` applies them, `remove` tears down what the keys the file states make
([section 9.6](#96-what-remove-deletes),
[operations.md](operations.md#1-commands)). A run whose resolved section is
absent is an error.

Every artifact is written by the shared module's renderers. Each one states its
privilege posture (section 9.5), quotes every string it writes, and carries the
five ownership labels `app.kubernetes.io/managed-by` and
`services.solace.com/product` (`solmq-conn-util`), `services.solace.com/solution`
(`accelerator`), `services.solace.com/developed-by` (`apac-psg`) and
`deploy.solace.com/instance` (the section's `name`). Kubernetes documents also
carry the `deploy.solace.com/lib` annotation and `deploy.solace.com/version`,
the tool's version. A value the module refuses stops `validate`, `generate`
and `deploy`, every problem listed.

### 9.1 Keys common to every platform

| Key | Platforms | Meaning |
|---|---|---|
| `cli` | all | the program the tool runs, any single program: a bare name or an absolute path. Default `docker` (docker), `podman` (podman), `kubectl` (kubernetes; `oc` and other kubectl-compatible programs are taken as they are) |
| `context` | docker, kubernetes | the docker context or kubeconfig context every command runs against, passed as `--context`; optional |
| `contextFile` | kubernetes | the kubeconfig file, passed as `--kubeconfig`; optional. A leading `~` is expanded |
| `name` | all | the instance name, a DNS label (docker and podman default to `connector`; kubernetes requires it). Every object the tool creates is named after it, and `status`, `logs` and `cli` find instances by it |
| `imagePullPolicy` | all | when the engine pulls the image, in the engine's own words; default `missing` on docker and podman (compose `pull_policy:`, the unit's `Pull=`), none on kubernetes (`imagePullPolicy:` when set) |
| `runAs` | docker, podman | `"<uid>:<gid>"`, `"<uid>"` (gid 0), or `default`; default `1000:0` ([section 9.5](#95-run-as-and-hardening)). Kubernetes states the identity in `securityContext` and `containerSecurity` |
| `libs` | all | where the IBM MQ jars come from; fill with `download jar mq` ([operations.md](operations.md#10-download-jar)) |

The command line is `<cli> [--kubeconfig <contextFile>] [--context <context>]`,
run as an argv slice, never through a shell. A `cli` is any single program: a
bare name or an absolute path, with no whitespace, shell or control character
(U+0085 included) and no leading `-`. The arguments stay the platform's:
kubectl or oc style on kubernetes, docker or podman style on the others.
Nothing is approved and no flag overrides it. When the program is not the
standard one the tool prints an info line once per run, for example
`kubernetes.cli: running /opt/bin/kubectl in place of kubectl`. `context` and
`contextFile` keep their grammar (neither may start with `-`). A backslash in
`contextFile` is written as `/`, and an embedded `~` (`C:/RUNNER~1/config`) is
accepted. A privilege-escalation wrapper (`sudo`, `doas`, `su` and the like) is
still refused as a `cli`: run `sudo solmq-conn-util ...` instead, so the
privilege belongs to one invocation you chose.

On podman, `podman.cli` reaches only the tool's own calls: secrets, inspect,
ps, stats, the version floor and info. systemd starts a quadlet unit with the
podman its generator belongs to, never with this program, so `podman.cli` must be
that same podman: a program that is another file would create secrets in another
store, or pass the 5.3 floor while systemd runs an older podman. `deploy` checks
it: after it writes the unit and reloads systemd it reads the program the unit
runs (`systemctl show -p ExecStart`), resolves both to real files (PATH, then
links) and, when they differ, stops with an error naming both and the fix, before
any secret is created and before anything is started (the unit is already
written). A wrapper script is another file and is refused too. Leave `podman.cli`
unset unless it is that podman. `validate` checks the key's own grammar only,
since there is no unit yet.

No section takes a `secrets:` block for application credentials (kubernetes
takes one for how they are delivered), and none configures in-container paths.

### 9.2 kubernetes

```yaml
kubernetes:
  cli: kubectl                   # or oc
  context: prod                  # optional; --context
  contextFile: ~/.kube/prod      # optional; --kubeconfig
  name: solmq-connector
  namespace: solace-connectors
  replicas: 2                    # standalone needs 1
  resources:                     # requests and limits are the same value
    cpu: "1"
    memory: 1Gi
  placement:                     # optional
    spread: preferred            # none (default) | preferred | required
    nodeSelector:
      kubernetes.io/os: linux
    tolerations:                 # Kubernetes' own shape
    - key: dedicated
      operator: Equal
      value: solace
      effect: NoSchedule
    # affinity:                  # the pod's affinity block, written as it stands
  service:                       # optional; no ports, no Service
    ports:
    - name: management
      port: 8090                 # targetPort defaults to port
  containerSecurity:             # the defaults, written out
    runAsUser: 1000
    runAsGroup: 0
  libs:                          # optional; exactly one of pvc / download
    pvc:
      existing: jar-libs-pvc
      # create:                  # or an NFS-backed PV + PVC named <name>-libs
      #   storage: 1Gi
      #   nfs:
      #     server: nfs1.corp
      #     path: /solace-libs
    # download:                  # or an initContainer that wgets the jars at start
    #   urls:
    #   - https://repo.internal/libs/ibmmq-client.jar
    #   image:                   # default busybox, tag 1.37
    #     name: busybox
    #     tag: "1.37"
    #   pvc: jar-libs-pvc        # optional; otherwise an emptyDir
  # secrets:                     # optional; without it the tool builds what it needs
  #   credentials:
  #     existing: my-credentials
  #   imagePull:
  #     existing: regcred
```

| Key | Meaning |
|---|---|
| `cli`, `context`, `contextFile` | the command line ([section 9.1](#91-keys-common-to-every-platform)) |
| `name`, `namespace` | required DNS labels. `generate kubernetes` emits a labelled `kind: Namespace` document first, so a manual apply works; `deploy` applies none and creates the namespace on its own only when it is absent. Every name derived from `name` (`<name>-credentials`, `<name>-image-pull` and the rest) and `<namespace>-<name>-libs-pv` must stay within 63 characters |
| `imagePullPolicy` | `Always`, `IfNotPresent` or `Never`; unset writes none |
| `replicas` | default `1`; 1 or more. `standalone` requires `1` |
| `resources.cpu`, `resources.memory` | Kubernetes quantities such as `500m` and `1Gi`, written as identical requests and limits. A `cpu` of zero is an error. There is no `cpuset`: a pod spec has no field that pins to cores |
| `placement.spread` | `none` (default), `preferred` or `required`: pod anti-affinity on `kubernetes.io/hostname`. `required` leaves replicas beyond the node count `Pending` |
| `placement.nodeSelector` | node labels the node must carry; keys written sorted |
| `placement.tolerations` | Kubernetes' own fields: `key`, `operator`, `value`, `effect`, `tolerationSeconds`. `validate` applies the API server's rules. An entry with no field at all is an error: Kubernetes reads it as tolerating every taint |
| `placement.affinity` | written as it stands; `validate` checks only the outline and refuses `podAntiAffinity` together with a `spread` other than `none` |
| `service.ports` | the Service's ports, one entry each: `name` (a DNS label, required when there are several), `port` (1 to 65535), `targetPort` (the container port; default `port`) and `protocol` (`TCP` or `UDP`). No two entries share a port and protocol. With no entry the tool writes no Service. A single unnamed port is named `management` |
| `service.type` | `ClusterIP` (default), `NodePort` or `LoadBalancer`, written as the Service's `type`. `service.ports[].protocol` is written when stated |
| `securityContext.runAsUser`, `fsGroup` | the pod's ids: each a plain id from 0 to 2147483647, or `default`; both or neither; default `1000` and `0`. Written as the pod's `runAsUser` and `fsGroup`; `default` in both writes neither |
| `containerSecurity.runAsUser`, `runAsGroup` | the connector's identity: each a plain id, or `default`; both or neither; default `1000` and `0`. Written as the container's `runAsUser` and `runAsGroup`, with `runAsNonRoot: true` when the uid is not 0, and the same on the libs-download init container. `default` in both writes no ids ([section 9.5](#95-run-as-and-hardening)) |
| `containerSecurity.readOnlyRootFilesystem` | `true` (default) or `false`. With `true` the pod mounts an `emptyDir` at `/tmp`, which stays writable |
| `secrets.credentials.existing` | a Secret you manage, mounted in place of `<name>-credentials`, one key at a time; it must carry the keys of [section 10.2](#102-mount-names), and a key it lacks stops the pod at mount. Unset: the tool builds `<name>-credentials` from the resolved values whenever the config names a credential |
| `secrets.imagePull.existing` | a pull Secret you made. Unset: the tool builds `<name>-image-pull` from the `image` account when one is set ([section 10.4](#104-registry-credentials)). Set beside an `image` account: refused, keep one |
| `libs.pvc.existing` | a PVC that already holds the jars; never deleted by `remove` |
| `libs.pvc.create` | `storage` (default `1Gi`) and `nfs.server` / `nfs.path`: an NFS PersistentVolume `<namespace>-<name>-libs-pv` and claim `<name>-libs`. Capacity and NFS settings are immutable once created; `deploy` warns when it re-applies an existing PV |
| `libs.download` | `urls`, `image` (`registry`, `name`, `tag`, as the top-level `image`; default `busybox` with tag `1.37`), optional `pvc`; an initContainer wgets each URL into `/libs`, with a read-only root and the connector's container ids |

TLS stores need no kubernetes setting. Every store a connection selects reaches
the pod in one projected volume at `/app/external/classpath/truststores`, mode
`0400`, readable through `fsGroup`:

- A store the tool holds (`existing.pkcs12` or `create`) travels in
  `<name>-stores`. Over 256 KiB, the limit of client-side `kubectl apply`, the
  run stops and names the store.
- A store in a Secret you manage names it:

  ```yaml
  tls:
    stores:
      broker-id:
        password-env: BROKER_ID_PASSWORD
        existing:
          secret:
            name: broker-cert          # e.g. a cert-manager Certificate's secretName
            key: keystore.p12          # defaults to the store's name
  ```

  Only a PKCS12 key works; cert-manager's `keystores.jks` output cannot be
  read. The store's password stays a credential: export it under the `-env`
  name or carry it in your `secrets.credentials.existing` Secret. Keep
  `pkcs12:` or `create:` beside `secret:` when a `docker:` or `podman:` section
  reads the same file. `deploy` checks the Secret holds every key before
  applying.

> [!IMPORTANT]
> **Redeploying does not restart the pods.** `application.yml` and the status
> script are `subPath` mounts, which kubernetes never refreshes. After a
> `deploy` that changes either, or after rotating a store, run:
>
> ```sh
> solmq-conn-util restart --platform kubernetes -e env.yaml
> ```

Everything the tool creates is named after `kubernetes.name`: `<name>-config`,
`<name>-credentials`, `<name>-stores`, `<name>-image-pull`, `<name>-libs`. Two
instances in one namespace can never share an object. To share one libs claim
on purpose, create it yourself and reference it with `libs.pvc.existing`.

A Secret you name in `secrets.credentials.existing`, `secrets.imagePull.existing` or a
store's `existing.secret.name` must not carry a name `deploy` writes itself for the
same file (`<name>-config`, and `<name>-credentials`, `<name>-stores` or
`<name>-image-pull` when the file has them built): `validate`, `generate` and
`deploy` refuse it. Copy your Secret under another name, remove the old one from the
namespace, name the new one in the key, then run again.

`<name>-config` is a Secret holding `application.yml`, the status script and, with
`logging.syslog`, the logback config, each mounted by `subPath` so a file keeps the
text the pod started with. A Secret is base64, so the files together may hold about
189 KiB (what `kubectl apply` carries in its last-applied annotation, 256 KiB, less
the base64 growth); `validate` and `deploy` refuse more, naming the Secret and each
file. `deploy` therefore always needs `create secrets`.

### 9.3 docker

```yaml
docker:
  cli: docker
  compose: plugin                # or standalone (docker-compose)
  context: build-host            # optional; --context
  name: solmq-connector
  projectName: solace-ibmmq-connectors   # the compose project
  restart: always                # the default
  runAs: "1000:0"
  network:
    ports:
    - 8090                       # publish 8090:8090
    - "8081:8090"                # or host:container
  resources:
    cpu: "1.5"
    cpuset: 0-1
    memory: 1g
  libs:
    dir: ./libs                  # bind-mounted at /app/external/libs
```

| Key | Meaning |
|---|---|
| `cli`, `context` | the command line ([section 9.1](#91-keys-common-to-every-platform)). `context` cannot be used with `compose: standalone` |
| `compose` | how compose runs: `plugin` (`docker compose`, the default) or `standalone` (`docker-compose`); takes effect on `deploy` and `remove` |
| `projectName` | the compose project, emitted as the file's `name:`; default `solace-ibmmq-connectors`. Lower-case letters, digits, `_` and `-`, starting with a letter or digit. `status` reads it back off the container and flags a mismatch |
| `name` | the container name, a DNS label; default `connector` |
| `restart` | compose's words: `no`, `always` (default), `on-failure`, `on-failure:<n>`, `unless-stopped` |
| `imagePullPolicy` | compose's pull policy: `always`, `missing` (default), `never`, `daily`, `weekly`, `if_not_present`, or `every_<duration>` such as `every_12h` |
| `runAs` | the identity ([section 9.5](#95-run-as-and-hardening)) |
| `readOnlyRoot` | `true` (default) or `false`: whether the container's root file system is read-only (compose `read_only:`). With `true`, `/tmp` is a `tmpfs` and stays writable |
| `network.mode` | `bridge`, `host` or `none`, written as `network_mode:`; unset gives the project's own `default` bridge network |
| `network.ports` | `[ip:]host:container[/tcp\|/udp]`, one entry each. A bare port `N` means `N:N`, a range such as `8080-8081` works on both sides, and an IPv6 bind address goes in brackets. Ports run 1 to 65535. Omit it and nothing is published; the tool never needs one. Ports beside `network.mode` `host` or `none` are refused: neither network publishes a port |
| `resources.cpu` | a quota of CPUs, a plain number such as `1.5`, above 0. Not a Kubernetes quantity such as `500m`. Written as compose `cpus:` |
| `resources.cpuset` | the cores to pin to, comma-separated numbers and `low-high` ranges such as `0-3,5`. Written as compose `cpuset:` |
| `resources.memory` | `<n>[b\|k\|m\|g]` in either case; the unit is required and the value is at least `6m`. Not a Kubernetes quantity such as `1Gi`. Written as compose `mem_limit:`. This is the limit the JVM sees |
| `libs.dir` | the only `libs` key: a host directory bind-mounted read-only |

What `deploy` produces:

- `application.yml`, the status script and, with `logging.syslog`, the logback
  config are compose `secrets:`, each read from a variable of the reserved
  `_GEN_` prefix that `deploy` sets in the environment of the `docker compose`
  child (`_GEN_APPLICATION_YML`, `_GEN_STATUS_SCRIPT`, `_GEN_LOGBACK`, and
  `_GEN_STORES_INIT` with a created store). The compose file holds the names and
  none of the text, so `generate` shows no file and no status password; read the
  config with `generate config`. A file must fit one environment variable: 131072
  bytes on Linux, 32767 characters on Windows. `validate` and `deploy` refuse a
  larger one, naming the file: split the workflows across instances, or deploy with
  podman or kubernetes.
- Credentials are compose `secrets:` read from the environment `deploy` hands
  compose. A compose file from `generate` cannot be brought up by hand without
  the `_GEN_` file variables, and without the credential variables of an `-env`
  credential. Requires Compose v2.23.1 or newer.
- Each selected existing store is bind-mounted at
  `/app/external/classpath/truststores/<store name>`. `deploy` and `validate`
  refuse a missing file or a directory there.
- A created store travels as a base64 compose secret and is decoded into memory
  at every start. The file then also carries `entrypoint:`, `command:` and an
  init script (held in `_GEN_STORES_INIT`), and a second `tmpfs` entry for the
  stores directory. A hand-run `docker compose up` on such a file fails naming the
  unset `_GEN_TLS_<STORE>_STORE` variable.
- The service is labelled with a digest of every selected store, so `compose
  up` recreates the container exactly when a store changed, and with a deploy
  digest of the file and its environment -- the generated files' text included --
  so a rotated credential or a changed `application.yml` does too.
- A healthcheck runs the status script's `--health` mode every 30s, which fills
  the `HEALTH` column of `status container`. Nothing restarts on failure.

Notes:

- `COMPOSE_PROJECT_NAME` in your shell overrides `projectName` on both
  `deploy` and `remove`. Unset it to make `env.yaml` the authority.
- Container names are host-unique regardless of project. Two stacks need
  different `name` values, not just different projects.
- A project-name mismatch reported by `status` means `remove` would leave that
  stack running. Set `projectName` to the reported value, or run `docker
  compose -p <name> down`.

### 9.4 podman

```yaml
podman:
  cli: podman                    # optional; the tool's own calls only, never systemd's
  name: solmq-connector
  restart: always                # systemd's words; this is the default
  runAs: "1000:0"
  rootful: false                 # the default: rootless, as the user running deploy
  network:
    ports:
    - 8090
    - "8081:8090"
  resources:
    cpu: "1.5"
    cpuset: 0-1
    memory: 1g
  libs:
    dir: ./libs
```

| Key | Meaning |
|---|---|
| `cli` | the program for the tool's own podman calls ([section 9.1](#91-keys-common-to-every-platform)); default `podman`. systemd runs the unit with its own podman, not this one |
| `rootful` | `false` by default: podman is deployed rootless, as the user running `deploy`, with no `sudo`. `true` deploys the rootful engine and needs root. A non-root user setting it is refused, and so is root without it (exit 2, nothing runs): deploying on behalf of a rootless user is not built yet, so run as that user itself |
| `name` | the container name, a DNS label; default `connector` |
| `restart` | systemd's `Restart=` values: `no`, `always` (default), `on-success`, `on-failure`, `on-abnormal`, `on-abort`, `on-watchdog`. Compose's `unless-stopped` is an error |
| `imagePullPolicy` | quadlet's pull policy: `always`, `missing` (default), `never` or `newer`, written as `Pull=` |
| `runAs` | the identity ([section 9.5](#95-run-as-and-hardening)) |
| `readOnlyRoot` | as docker, written as `ReadOnly=`; podman keeps `/tmp` writable on its own |
| `network.mode` | `private`, `bridge`, `pasta`, `slirp4netns`, `host` or `none`, written as `Network=`; unset writes `Network=private` |
| `network.ports`, `libs.dir` | as docker, ports beside `host` or `none` refused alike |
| `resources` | `cpu`, `cpuset` and `memory` follow the docker rules. Each set key becomes a `PodmanArgs=` line: `--cpus`, `--cpuset-cpus`, `--memory` |

What `deploy` produces: one `.container` quadlet unit, and nothing else on
disk. Credentials, `application.yml`, the status script, the logback config and
every selected store are loaded into podman's secret store and mounted back by
`Secret=` lines:

| Secret | Mounted at |
|---|---|
| `<name>-<KEY>`, one per credential | `/app/external/var/secrets/<KEY>` |
| `<name>-application.yml` | `/app/external/spring/config/application.yml` |
| `<name>-tls-<store>`, one per selected store | `/app/external/classpath/truststores/<store>` |
| `<name>-status-script` | `/app/external/.status-script` |
| `<name>-logback-spring.xml` (syslog only) | `/app/external/classpath/logback-spring.xml` |

- The unit goes to `$XDG_CONFIG_HOME/containers/systemd/` (`$HOME/.config/...`
  when it is unset) rootless, and to `/etc/containers/systemd/` with
  `rootful: true`; `systemctl --user` or `systemctl` manages it. A relative
  `XDG_CONFIG_HOME`, or a home directory that cannot be resolved, is refused
  (exit 2). The directory is not configurable; `podman.quadlet`, `podman.mode`
  and `podman.base-dir` are unknown keys.
- Rootless on Linux, `deploy` repairs the session `sudo`, `su` and cron strip
  (`XDG_RUNTIME_DIR` and `DBUS_SESSION_BUS_ADDRESS`, for its own `systemctl
  --user` and `loginctl` calls only; nothing is exported), and, after the
  question about restarting a running unit has been answered yes and before
  anything is written, enables linger for your own account when it is off, so
  the unit survives logout and starts at boot. A refused enable ends the deploy with
  `sudo loginctl enable-linger <user>` for an administrator to run. When nothing
  changed and the unit is running, nothing is enabled or written.
- `deploy` resolves everything first, compares, asks if a running unit would
  change, writes the unit and reloads systemd, checks that `podman.cli` is the
  unit's podman, loads the changed secrets, deletes every one the previous unit
  mounted that the new unit does not, then starts a stopped unit or restarts a
  running one. `remove` stops the unit, removes it, then
  removes the secrets by name ([section 9.6](#96-what-remove-deletes)).
- Secrets hold 1 to 511999 bytes; an empty or larger store is refused.
- When `resources` sets a key, `deploy` and `validate` ask podman about the host.
  A `cpu` above the host's CPU count, or a `cpuset` naming a CPU the host lacks, is an error.
- Rootless podman also needs the matching cgroup v2 controller delegated to your
  user: `memory` for `memory`, `cpu` for `cpu`, `cpuset` for `cpuset`. A host on
  cgroup v1 cannot delegate any. See
  [troubleshooting.md](troubleshooting.md#platforms).
- The unit carries a healthcheck (`HealthCmd=`, 30s) that fills the `HEALTH`
  column. Nothing restarts on failure.
- `generate` writes nothing, so its unit is a preview naming secrets only
  `deploy` creates.
- With the default `file` driver the secrets live under
  `~/.local/share/containers/storage/secrets/` (rootless) or
  `/var/lib/containers/storage/secrets/` (root).
- Every unit needs podman 4.6 or newer, and podman 5.3 or newer when it carries
  `extraHosts` ([Extra hosts](#extra-hosts)).

### 9.5 Run-as and hardening

The connector image declares no `USER`. Every artifact states the identity and a
fixed set of restrictions. On docker and podman the identity is `runAs`:

| `runAs` | Means |
|---|---|
| unset | `1000:0`: an unprivileged uid and the group the image's files belong to |
| `"<uid>:<gid>"` | decimal ids, up to 2147483647 |
| `"<uid>"` | that uid with gid 0 |
| `default` | the image's own user (root); no ids written. Use on OpenShift, where the SCC assigns them |

On kubernetes it is `containerSecurity.runAsUser` and `runAsGroup`, default
`1000` and `0`, or `default` in both to write no ids
([section 9.2](#92-kubernetes)).

Quote the value. A uid of 0 warns. The restrictions are always written:
kubernetes `seccompProfile: RuntimeDefault` and `automountServiceAccountToken:
false` on the pod, and `allowPrivilegeEscalation: false`, `privileged: false`,
all capabilities dropped, `readOnlyRootFilesystem` and, for a uid other than 0,
`runAsNonRoot: true` on every container; docker `privileged: false`, `cap_drop:
- ALL`, `no-new-privileges=true` and `read_only`; podman `NoNewPrivileges=true`,
`DropCapability=all` and `ReadOnly=`. Under `default` the connector is root
without root's capabilities.

What the identity has to read:

- **kubernetes**: Secrets, the config Secret included, mount `0400` and `fsGroup`
  makes them readable. An
  NFS volume behind `libs` ignores `fsGroup`, so the export must be readable
  (and writable for `libs.download`) by the run-as uid or gid.
- **docker**: store files and `libs.dir` are bind-mounted with their host
  modes. `deploy` warns on Linux about each path the identity cannot read, with
  a `chmod`/`chgrp` fix. A keystore should be `chgrp` to the run-as gid rather
  than opened to everyone.
- **podman**: only `libs.dir` is a bind mount. Rootless, a non-zero uid maps to
  a subordinate id that owns no host file, so jars must be readable by others
  or by your group. With `rootful: true` the ids are the host's own.

`download jar` writes jars `0644`, so a directory it filled needs nothing.

**Rootless podman** (the default) needs a numeric run-as id other than 0 inside
your subordinate uid and gid ranges (65536 by default). `deploy` and `validate`
ask `podman info` what is mapped, which covers ranges an NSS source such as SSSD
grants, and refuse an id outside it. The refusal prints the `usermod
--add-subuids --add-subgids` line naming a range no other user holds (computed
from `/etc/subuid` and `/etc/subgid`, and marked as not computed when they cannot
be read) and `podman system migrate`. Or pick an id inside the range, or set
`runAs: default`. Id 0 is you and needs no range; so does `default`. `deploy`
exits 1 before it stores or writes anything; `validate` reports a host error.

**OpenShift**: set `containerSecurity.runAsUser` and `runAsGroup` to `default`,
and `securityContext.runAsUser` and `fsGroup` too, so the pod's pair is left to
the SCC as well. The restrictions match the `restricted-v2` SCC.

### 9.6 What remove deletes

`remove` reads the env file decoded strictly and deletes what the keys it
states make, under the names `deploy` gives them. It runs no check, renders
nothing, resolves no credential and reads no workflow. A part the file leaves
out is left out of the teardown, never an error, so a file other than the one
used to deploy removes what that file names, and an object it does not name
stays. An object that is not there is not an error either.

| Platform | Always | Only when the file states |
|---|---|---|
| kubernetes | Deployment `<name>`, Secret `<name>-config` (the generated files) | Service: `service.ports` with a port. Claim `<name>-libs`: `libs.pvc.create`; its PersistentVolume when that block names `nfs`. `<name>-image-pull`: a registry account in `image`. `<name>-stores`: a `tls.stores` entry the tool holds (`create` or `existing.pkcs12`). `<name>-credentials`: a credential (a connection's username or password, the leader-election session's, a management user's or a store's password) |
| docker | the compose project `projectName` and its `name` service, with its network | - |
| podman | the unit, the `application.yml` and status-script secrets | each credential's secret, the logback secret with `logging.syslog`, a store secret per `tls.stores` entry the tool holds; and every secret the deployed unit still names |

On kubernetes `namespace` is required: it is where the instance was deployed,
and `remove` does not guess it from the context (exit 2). The permission probes
ask `delete` of exactly the kinds in the set. A Secret named in
`secrets.credentials.existing`, `secrets.imagePull.existing` or a store's
`existing.secret.name` is never deleted, even under a name the tool derives.
Each name `remove` puts on a command line, the namespace and on docker
`projectName` are checked before it asks for confirmation. A credential stated only in a workflow file is not seen: on
kubernetes the credentials Secret then stays, and keeps the namespace; on
podman the deployed unit still names its secret while the unit is there.

A secret a different env file created and the current one does not name is not looked
for, so it stays, except what `remove` already removes on podman (above). Remove it by
hand: `podman secret rm <name>` on podman, `kubectl delete secret <name> -n <namespace>`
on kubernetes.

## 10. Secrets

Each credential becomes a file under `/app/external/var/secrets/`, and the
connector reads it through `spring.config.import: optional:configtree:`. No
credential value appears in `application.yml`, a compose file, a quadlet unit or
any file the tool leaves on disk. Two exceptions: the `solmq-status` password
([section 7.1](#71-the-reserved-status-account)), which sits in `application.yml`
and so in the secret that holds it on every platform, and the kubernetes manifest
`generate --platform kubernetes` prints, which embeds every Secret.

### 10.1 Declaring a credential

Every credential is a pair: a literal, or the name of a host environment
variable. Never both.

| Literal | Environment reference |
|---|---|
| `client-username` / `client-password` | `client-username-env` / `client-password-env` |
| `user` / `password` (mq) | `user-env` / `password-env` |
| `tls.stores.<name>.password` | `password-env` |
| `security.users[].password` | `password-env` |
| `image.user` / `image.pass` | `image.userEnv` / `image.passEnv` |

An `-env` value is a bare name (`SOL_PASSWORD`), not `${SOL_PASSWORD}`. A name
starting with `_GEN_` is rejected. A literal is used as written: a `${...}` in
one is not expanded, and `validate` warns. Prefer `-env` everywhere: the file
then stays safe to commit.

### 10.2 Mount names

| Declared as | Mounted under |
|---|---|
| `-env` | the variable name you wrote |
| a literal | a derived name prefixed `_GEN_`: `_GEN_<BINDER>_CLIENT_PASSWORD`, `_GEN_TLS_<STORE>_PASSWORD`, `_GEN_SECURITY_USER_<NAME>_PASSWORD`, ... |

`<BINDER>`, `<STORE>` and `<NAME>` are upper-cased with every run of
punctuation folded to `_`. Two positions naming the same variable are one
credential, mounted once. Two different credentials folding to one name (users
`ops.1` and `ops-1`) are an error naming both.

A spec written entirely with `-env` mounts its credentials under exactly the
names it wrote, so `application.yml` reads `${SOL_PASSWORD}` and a
`secrets.credentials.existing` Secret can be built by hand from those names.

### 10.3 How each platform delivers them

| Platform | Delivery | Requires |
|---|---|---|
| kubernetes | the `<name>-credentials` Secret, built by the tool, or your `secrets.credentials.existing` one, mounted as a projected volume one key at a time, `0400`, no `envFrom`; `automountServiceAccountToken: false` | nothing: the tool builds the Secret whenever the config names a credential |
| docker | compose `secrets:` from the environment provider, injected into the compose child process only | Compose v2.23.1+ |
| podman | podman secrets `<name>-<KEY>`, mounted by `Secret=` lines; removed by `remove` | podman 4.6+ |

For a kubernetes `existing` Secret, create it from your `-env` names:

```sh
kubectl create secret generic my-credentials \
  --from-literal=SOL_PASSWORD="$SOL_PASSWORD" \
  --from-literal=MQ_CORE_PASSWORD="$MQ_CORE_PASSWORD"
```

A literal credential still needs its derived key. Run `generate --platform
kubernetes` once without `secrets.credentials.existing` and read the
`stringData:` keys of `<name>-credentials` off the manifest for the
authoritative list. A missing key fails quietly: the pod
starts and the connector fails later to authenticate.

### 10.4 Registry credentials

Pulling the image is the engine's job, not the connector's.

| Platform | Mechanism |
|---|---|
| kubernetes | `secrets.imagePull.existing` names a Secret you made (`kubectl create secret docker-registry`). Without it, the tool builds `<name>-image-pull` from `image.user` and `image.pass` (or `userEnv` and `passEnv`); setting only one of the two is an error. With neither, nothing is created. Both a Secret and an account is an error: keep one |
| docker, podman | none generated. Run `docker login` / `podman login` on the host first |
