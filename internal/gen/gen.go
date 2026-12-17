// Package gen is the in-memory generation core behind the CLI. It ties together
// parse -> validate -> consolidate -> render for every target (application.yml,
// kubernetes manifests, docker compose, podman quadlet). All I/O (folder
// scan, env lookups, file reads, path resolution) is injected by callers so the
// package stays pure and testable.
package gen

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hafio/go-deploy-utility/containerart/quadlet"
	"github.com/hafio/go-deploy-utility/envref"
	"github.com/hafio/go-deploy-utility/kube/nsgate"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/consolidate"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/deploy"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/dockergen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/logback"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/podmangen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/render"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusscript"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/tls"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/validate"
)

// fileEnv labels issues that are not tied to a specific workflow file.
const fileEnv = "env.yaml"

// File is one named input document.
type File struct {
	Name string
	Data []byte
}

// Request is a full set of inputs: the env.yaml document and the workflow files.
type Request struct {
	Env       *File
	Workflows []File
}

// Resolver injects the environment-dependent bits generation needs.
type Resolver struct {
	// Env looks up an environment variable (CLI: os.LookupEnv; nil skips checks).
	Env func(string) (string, bool)
	// ReadFile reads a file env.yaml names -- an existing store's PKCS12, a
	// created store's sources -- resolved against env.yaml (nil = no access).
	ReadFile func(string) ([]byte, error)
	// Abs resolves a config-relative path (store/libs dir) to a host path for
	// bind mounts. Nil leaves the path unchanged.
	Abs func(string) string
	// Rand fills b with cryptographically random bytes, used to generate the
	// reserved status account's password (see resolveStatusPassword). Tests
	// inject a deterministic or failing implementation; nil means
	// crypto/rand.Read.
	Rand func(b []byte) error
	// Now is the time a created store's certificates are judged against for
	// expiry. Tests pin it; nil means time.Now.
	Now func() time.Time
	// GOOS is the operating system the command runs on, which bounds what one
	// environment variable holds for a docker created store or generated file
	// (EnvVarMax).
	// Tests pin it; empty means runtime.GOOS.
	GOOS string
	// Home returns the home directory a leading ~ in a path key expands to
	// (spec.LoadEnv; CLI: os.UserHomeDir). Nil fails such a path.
	Home func() (string, error)
}

func (res Resolver) now() time.Time {
	if res.Now == nil {
		return time.Now()
	}
	return res.Now()
}

func (res Resolver) goos() string {
	if res.GOOS == "" {
		return runtime.GOOS
	}
	return res.GOOS
}

func (res Resolver) abs(p string) string {
	if res.Abs == nil {
		return p
	}
	return res.Abs(p)
}

// KV is one resolved credential entry (re-exported for CLI env-file writing).
type KV = deploy.KV

// Issue re-exports validate.Issue for callers that only import gen.
type Issue = validate.Issue

// Config parses+validates the request and returns the application.yml -- the
// same document deploy ships on every platform: each store at its mount path,
// each credential a placeholder resolved from the mounted secrets. One folder
// is one connector instance: validate rejects a folder holding more workflows
// than the image's release runs (validate.WorkflowCap) rather than splitting it.
func Config(r Request, res Resolver) (out string, errs, warns []Issue) {
	wfs, e, pissues, ewarns := parse(r, res)
	// Image carries the release the workflow cap follows; with no platform flag
	// set, checkImage still skips the image block itself.
	verrs, w := validate.Run(validate.Context{Workflows: wfs, Defaults: &e.Defaults, Image: e.Image, Env: res.Env})
	errs = append(pissues, verrs...)
	warns = append(ewarns, w...)
	if len(errs) > 0 {
		return "", errs, warns
	}
	// No platform, so no artifact a redeploy compares: random, as on kubernetes.
	statusPW, err := resolveStatusPassword(res, "", nil)
	if err != nil {
		return "", []Issue{{File: fileEnv, Msg: err.Error()}}, warns
	}
	b, cw, err := build(wfs, &e.Defaults, statusPW)
	warns = append(warns, toIssues(cw)...)
	if err != nil {
		return "", []Issue{{File: fileEnv, Msg: err.Error()}}, warns
	}
	return b.appYAML, nil, warns
}

// Validate runs every check for every section present and returns all findings:
// every error generate and deploy would stop at before they reach a platform,
// short of what only the deploy host can tell -- the validate verb adds those
// (docker's bind-mount sources) -- so a clean validate leaves only the live
// system to fail: logins, the image, the cluster or engine itself. An unset
// -env variable is a warning.
func Validate(r Request, res Resolver) (errs, warns []Issue) {
	wfs, e, pissues, ewarns := parse(r, res)
	verrs, w := validate.Run(validate.Context{
		Workflows:       wfs,
		Defaults:        &e.Defaults,
		Image:           e.Image,
		Timezone:        e.Timezone,
		JavaOptions:     e.JavaOptions,
		ExtraHosts:      e.ExtraHosts,
		Kube:            e.Kubernetes,
		Docker:          e.Docker,
		Podman:          e.Podman,
		CheckKubernetes: e.Kubernetes != nil,
		CheckDocker:     e.Docker != nil,
		CheckPodman:     e.Podman != nil,
		Env:             res.Env,
		Lint:            true,
	})
	errs, warns = append(pissues, verrs...), append(ewarns, w...)

	// A mount-name collision is only visible once names are assigned, which
	// happens in consolidate rather than in validate.Run -- so lint it here
	// instead of leaving it to generate/deploy, matching the rule every other
	// credential check follows: catch it while authoring, not mid-deploy. The
	// stores the rendered connections select are known only then too, so the
	// store files are read, and the created stores built, here as well
	// (validateStores).
	//
	// Only on an otherwise-clean spec: consolidate assumes validated input.
	// The status password is the one deploy would use only for its length, which
	// the size limits below count (sizingPassword): it is rendered as a literal
	// and never becomes a mount name, so it cannot affect the model, and the
	// rendered document is discarded.
	if len(errs) == 0 {
		b, _, berr := build(wfs, &e.Defaults, sizingPassword(res, e, wfs))
		if berr != nil {
			return append(errs, Issue{File: fileEnv, Msg: berr.Error()}), warns
		}
		serrs, swarns := validateStores(e, b.model.Stores, res)
		errs, warns = append(errs, serrs...), append(warns, swarns...)
		status := statusscript.Render(e.Defaults.EffectiveManagementPort(), spec.StatusUserName)
		if k := e.Kubernetes; k != nil {
			if err := kubeConfigSecretSizeError(k.Name+spec.ConfigSecretSuffix, b.appYAML, status, syslogXML(&e.Defaults)); err != nil {
				errs = append(errs, Issue{File: fileEnv, Msg: err.Error()})
			}
		}
		if e.Docker != nil {
			in := dockergen.Input{
				Syslog:   e.Defaults.Syslog,
				Created:  dockerCreated(dockerStores(b.model.Stores, e.Defaults.TLS)),
				Instance: dockergen.Instance{AppYAML: b.appYAML, StatusScript: status},
			}
			errs = append(errs, issuesOf(dockerFilesSizeError(dockergen.Files(in), res.goos()))...)
		}
		if len(errs) == 0 {
			errs = append(errs, renderChecks(r, res, e)...)
		}
	}
	return errs, warns
}

// renderChecks renders each platform env.yaml has a section for, as generate
// would, and returns what the module's renderers refused: the issues marked
// Shared (renderIssues), every one of them. Anything else a render stops at
// -- an unset credential, a store -- is already a validate error or warning,
// so it is left to those. Run on an otherwise clean spec only, so a clean
// validate means generate renders too.
func renderChecks(r Request, res Resolver, e *spec.Env) []Issue {
	var out []Issue
	keep := func(errs []Issue) {
		for _, i := range errs {
			if i.Shared {
				out = append(out, i)
			}
		}
	}
	if e.Docker != nil {
		_, errs, _ := GenerateDocker(r, res)
		keep(errs)
	}
	if e.Podman != nil {
		_, errs, _ := GeneratePodman(r, res)
		keep(errs)
	}
	if e.Kubernetes != nil {
		_, errs, _ := GenerateKubernetes(r, res, KubeOpts{})
		keep(errs)
	}
	return out
}

// statusPasswordPlaceholder stands in for the reserved status account's password
// on the validate path, which never emits the document it renders.
const statusPasswordPlaceholder = "validate-only-placeholder"

// GenerateKubernetes parses+validates and returns the manifest set on success.
// Credentials/stores are resolved and embedded (base64 under each Secret's
// data), so this is the same rendered output the deploy path applies.
// KubeOpts steers the kubernetes render, mirroring PodmanOpts rather than
// widening the signature every time a caller needs a variant.
type KubeOpts struct {
	// OmitNamespace renders a deploy without the Namespace document
	// (deploy.Input.OmitNamespace), for a caller that creates the namespace on its
	// own only when it is absent. `generate kubernetes` leaves it false.
	OmitNamespace bool
	// Written, when non-nil, receives the objects the rendered set writes, by kind
	// and name (deploy.Written), for the permission probes that run before the
	// apply.
	Written *[]nsgate.Object
	// Probes, when non-nil, receives the Secrets the rendered pod reads but the
	// tool does not write -- each operator Secret a store names
	// (existing.secret) and an existing credentials Secret -- with the keys the
	// pod needs from each, for deploy to check on the cluster before applying.
	Probes *[]SecretProbe
	// Version is the tool's own version, which every document carries as the
	// deploy.solace.com/version annotation (deploy.Input.Version); empty
	// leaves it out.
	Version string
}

// SecretProbe is one Secret the operator manages that the pod mounts, and the
// data keys the pod reads from it.
type SecretProbe struct {
	Name string
	Keys []string
	// Field is the env.yaml position that names the Secret, for messages.
	Field string
}

func GenerateKubernetes(r Request, res Resolver, opts KubeOpts) (out string, errs, warns []Issue) {
	wfs, e, pissues, ewarns := parse(r, res)
	k := e.Kubernetes
	if k == nil {
		pissues = append(pissues, Issue{File: fileEnv, Msg: "kubernetes target requires a 'kubernetes:' section in env.yaml"})
	}
	verrs, w := validate.Run(validate.Context{
		Workflows:       wfs,
		Defaults:        &e.Defaults,
		Image:           e.Image,
		Timezone:        e.Timezone,
		JavaOptions:     e.JavaOptions,
		ExtraHosts:      e.ExtraHosts,
		Kube:            k,
		CheckKubernetes: true,
		Env:             res.Env,
	})
	errs = append(pissues, verrs...)
	warns = append(ewarns, w...)
	if len(errs) > 0 {
		return "", errs, warns
	}

	// Random, never derived: on kubernetes the literal sits in the config Secret, which
	// may be readable where the credentials' Secrets are not (resolveStatusPassword).
	statusPW, err := resolveStatusPassword(res, "", nil)
	if err != nil {
		return "", []Issue{{File: fileEnv, Msg: err.Error()}}, warns
	}
	b, cw, err := build(wfs, &e.Defaults, statusPW)
	warns = append(warns, toIssues(cw)...)
	if err != nil {
		return "", []Issue{{File: fileEnv, Msg: err.Error()}}, warns
	}

	in := deploy.Input{Kube: k, Image: e.Image, Timezone: e.Timezone, ExtraHosts: e.ExtraHosts, Defaults: &e.Defaults,
		Syslog: e.Defaults.Syslog, Version: opts.Version, OmitNamespace: opts.OmitNamespace}
	// The tool builds the credentials Secret from the config's own credentials
	// unless the operator names one they manage.
	if _, created := k.CredentialsSecretName(); created && len(b.model.Secrets) > 0 {
		kvs, err := ResolveCredentials(b.model.Secrets, res)
		if err != nil {
			return "", []Issue{{File: fileEnv, Msg: err.Error()}}, warns
		}
		in.CredKVs = kvs
	}
	files, sw, err := resolveStores(b.model.Stores, e.Defaults.TLS, res)
	warns = append(warns, sw...)
	if err != nil {
		return "", []Issue{{File: fileEnv, Msg: err.Error()}}, warns
	}
	in.Stores = files
	if name, created := k.ImagePullSecretName(e.Image); name != "" {
		ps, err := resolvePullSecret(name, created, e.Image, res)
		if err != nil {
			return "", []Issue{{File: fileEnv, Msg: err.Error()}}, warns
		}
		in.ImagePull = ps
	}
	if opts.Probes != nil {
		*opts.Probes = secretProbes(k, b.model)
	}
	in.Instance = deploy.Instance{
		AppYAML:      b.appYAML,
		StatusScript: statusscript.Render(deploy.ManagementPort(in), spec.StatusUserName),
		Model:        b.model,
		JavaOptions:  e.JavaOptions,
	}
	if err := kubeConfigSecretSizeError(k.Name+spec.ConfigSecretSuffix, b.appYAML, in.Instance.StatusScript, syslogXML(&e.Defaults)); err != nil {
		return "", []Issue{{File: fileEnv, Msg: err.Error()}}, warns
	}
	if opts.Written != nil {
		*opts.Written = deploy.Written(in)
	}
	// The module holds every value to Kubernetes' grammar as it writes, and
	// prints every problem it finds.
	rendered, err := deploy.Render(in)
	if err != nil {
		return "", renderIssues(err), warns
	}
	return rendered, nil, warns
}

// secretProbes lists the operator-managed Secrets the rendered pod mounts and
// the keys it reads from each: every Secret a selected store names, in
// first-use order, then an existing credentials Secret with every credential's
// mount name.
func secretProbes(k *spec.Kubernetes, m *consolidate.Model) []SecretProbe {
	var out []SecretProbe
	at := map[string]int{}
	for _, st := range m.Stores {
		if !st.ClusterHeld() {
			continue
		}
		key := st.Secret.EffectiveKey(st.Name)
		i, ok := at[st.Secret.Name]
		if !ok {
			i = len(out)
			at[st.Secret.Name] = i
			out = append(out, SecretProbe{Name: st.Secret.Name, Field: "tls.stores." + st.Name + ".existing.secret"})
		}
		if !slices.Contains(out[i].Keys, key) {
			out[i].Keys = append(out[i].Keys, key)
		}
	}
	if name, created := k.CredentialsSecretName(); name != "" && !created && len(m.Secrets) > 0 {
		keys := make([]string, 0, len(m.Secrets))
		for _, r := range m.Secrets {
			keys = append(keys, r.Stable)
		}
		out = append(out, SecretProbe{Name: name, Keys: keys, Field: "kubernetes.secrets.credentials.existing"})
	}
	return out
}

// DockerPlan is the rendered compose plus the secret references it declares.
// Values are not resolved here: the compose file names secrets only, and the CLI
// resolves the values into the `docker compose` child environment at deploy time
// so nothing secret is ever written to disk.
type DockerPlan struct {
	Compose string
	Secrets []consolidate.SecretRef
	RunAs   spec.RunAsID // the identity the compose service runs as, for deploy's mount checks
	Mounts  []HostMount  // the host paths the compose file bind-mounts, for the same checks
	// Stores are the created stores the compose file carries as secrets read
	// from the environment, built and encoded at deploy (ResolveDockerStores).
	Stores []DockerStore
	// Existing are the existing stores the compose file bind-mounts: deploy
	// reads each into the stores digest and opens it with its password.
	Existing []DockerExisting
	// Digest is whether the service carries the stores digest label: some
	// store is selected, created or existing.
	Digest bool
	// Files are the generated files the compose file holds as secrets read from
	// the environment (dockergen.Files), their text included: secret material
	// that deploy hands to the child environment only (DockerFileKVs) and that
	// is never printed.
	Files []dockergen.File
	// Image is the reference the service runs, which deploy inspects before
	// overriding its entrypoint for the stores.
	Image string
}

// HostMount is one host path a compose file or podman unit bind-mounts, as the
// artifact names it -- expanded and absolute -- so deploy checks the path the
// container will read rather than the env.yaml spelling of it.
type HostMount struct {
	Field   string // the env.yaml key it comes from: StoreField(<name>) or MountLibs
	Path    string
	Private bool // a store some connection uses as a keystore: it holds a private key
}

// MountLibs is the env.yaml key of the libs directory mount.
const MountLibs = "libs.dir"

// StoreField is the env.yaml key an existing store's PKCS12 comes from, for
// messages.
func StoreField(store string) string { return "tls.stores." + store + ".existing.pkcs12" }

// GenerateDocker parses+validates and renders the docker-compose.yml (holding no
// text of any generated file: each is a compose secret, read from a variable
// deploy sets, Files). Store/libs host paths are resolved to absolute so the
// compose is portable regardless of cwd.
func GenerateDocker(r Request, res Resolver) (plan DockerPlan, errs, warns []Issue) {
	wfs, e, pissues, ewarns := parse(r, res)
	d := e.Docker
	if d == nil {
		pissues = append(pissues, Issue{File: fileEnv, Msg: "docker target requires a 'docker:' section in env.yaml"})
	}
	verrs, w := validate.Run(validate.Context{
		Workflows: wfs, Defaults: &e.Defaults, Image: e.Image, Timezone: e.Timezone, JavaOptions: e.JavaOptions, ExtraHosts: e.ExtraHosts, Docker: d, CheckDocker: true, Env: res.Env,
	})
	errs = append(pissues, verrs...)
	warns = append(ewarns, w...)
	if len(errs) > 0 {
		return DockerPlan{}, errs, warns
	}

	statusPW, err := statusPasswordFor(res, d.Name, wfs, &e.Defaults)
	if err != nil {
		return DockerPlan{}, []Issue{{File: fileEnv, Msg: err.Error()}}, warns
	}
	b, cw, err := build(wfs, &e.Defaults, statusPW)
	warns = append(warns, toIssues(cw)...)
	if err != nil {
		return DockerPlan{}, []Issue{{File: fileEnv, Msg: err.Error()}}, warns
	}

	runAs, rerrs := runAsOf("docker", spec.NormalizeRunAs(d.RunAs))
	if rerrs != nil {
		return DockerPlan{}, rerrs, warns
	}
	sm, lm := targetMounts(b.model.Stores, d.Libs, res)
	stores := dockerStores(b.model.Stores, e.Defaults.TLS)
	existing := dockerExisting(b.model.Stores, e.Defaults.TLS, res)
	digest := len(stores)+len(existing) > 0
	in := dockergen.Input{
		Image:      e.Image,
		Timezone:   e.Timezone,
		ExtraHosts: e.ExtraHosts,
		Docker:     d,
		Syslog:     e.Defaults.Syslog,
		Secrets:    stableNames(b.model.Secrets),
		Stores:     toDockerMounts(sm),
		Libs:       toDockerMount(lm),
		Created:    dockerCreated(stores),
		Digest:     digest,
		Instance: dockergen.Instance{
			AppYAML:      b.appYAML,
			MQTLS:        b.model.MQTLS,
			StatusScript: statusscript.Render(e.Defaults.EffectiveManagementPort(), spec.StatusUserName),
			LeaderMode:   e.Defaults.LeaderElection.EffectiveMode(),
			JavaOptions:  e.JavaOptions,
		},
	}
	compose, err := dockergen.Render(in)
	if err != nil {
		return DockerPlan{}, renderIssues(err), warns
	}
	files := dockergen.Files(in)
	if ferrs := dockerFilesSizeError(files, res.goos()); len(ferrs) > 0 {
		return DockerPlan{}, issuesOf(ferrs), warns
	}
	return DockerPlan{Compose: compose, Secrets: b.model.Secrets, RunAs: runAs, Mounts: hostMounts(sm, lm), Stores: stores, Existing: existing, Digest: digest, Files: files, Image: e.Image.Ref()}, nil, warns
}

// renderIssues is a renderer's refusal as issues, one per problem and each
// Shared, so the caller prints the whole list and stops: the module joins
// every problem it finds (errors.Join), and reporting only the first would
// take one run per problem to clear them.
func renderIssues(err error) []Issue {
	errs := []error{err}
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		errs = j.Unwrap()
	}
	out := make([]Issue, 0, len(errs))
	for _, e := range errs {
		out = append(out, Issue{File: fileEnv, Msg: e.Error(), Shared: true})
	}
	return out
}

// resolvePullSecret turns the image-pull Secret into the wiring deploy renders.
// A Secret the operator manages (kubernetes.secrets.imagePull.existing, which
// the module's check refuses beside a registry account) resolves to the name
// alone -- deploy then emits the imagePullSecrets entry and no Secret, so
// theirs is left untouched. One the tool builds (create, from the
// registry account in the image block) additionally reads the account here,
// keeping deploy pure and the resolving inside this call.
func resolvePullSecret(name string, create bool, img *spec.Image, res Resolver) (*deploy.PullSecret, error) {
	out := &deploy.PullSecret{Name: name}
	if !create {
		return out, nil
	}
	user, pass := img.UserCred(), img.PassCred()
	// validate rejects create without both, so reaching here means a caller
	// skipped it. The guard makes that an error rather than a Secret built from
	// an empty account.
	if user.Empty() || pass.Empty() {
		return nil, fmt.Errorf("the image-pull Secret is built from image.user and image.pass (or image.userEnv and image.passEnv), and one of them is not set")
	}
	// Resolved through the same path as every other credential, so a literal
	// passes through, an -env form is read from the environment, and an unset
	// variable fails with a message naming both the position and the variable.
	kvs, err := ResolveCredentials([]consolidate.SecretRef{
		{Stable: "image.user", Literal: user.Literal, EnvVar: user.EnvVar},
		{Stable: "image.pass", Literal: pass.Literal, EnvVar: pass.EnvVar},
	}, res)
	if err != nil {
		return nil, err
	}
	// The module builds the .dockerconfigjson payload from the account
	// (kubernetes.RegistrySecret), marshalled rather than concatenated, so a
	// password carrying a quote or a backslash cannot reshape it.
	out.Build = true
	out.Registry = img.AuthRegistry()
	out.Username, out.Password = kvs[0].Val, kvs[1].Val
	return out, nil
}

// stableNames projects secret references down to the names an artifact declares.
func stableNames(refs []consolidate.SecretRef) []string {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		out = append(out, r.Stable)
	}
	return out
}

// PodmanFile is one file the quadlet unit mounts out of podman's secret store
// rather than from the host: a rendered document, carried whole in Data, or a
// TLS store -- an existing one named by Source, a created one by Build -- read
// or built only when deploy loads it (ResolvePodmanFiles); generate never opens
// a store, and remove builds no plan.
type PodmanFile struct {
	StoreName string      // the secret's name in podman's store: <name>-<document>, or <name>-tls-<store>
	Data      string      // a rendered document; empty for a store
	Source    string      // an existing store's PKCS12 as written in env.yaml; empty otherwise
	Field     string      // a store's env.yaml key, e.g. tls.stores.mq-ca.existing.pkcs12, for errors
	Build     *StoreBuild // a created store, built when deploy loads it; nil otherwise
	// Use and Password let deploy open an existing store with its password
	// before loading it (checkExistingStore); zero for anything else.
	Use      consolidate.StoreUse
	Password spec.Cred
}

// PodmanPlan carries the rendered quadlet unit plus everything a deploy loads
// into podman's secret store before activating it. Nothing but the unit itself
// is written to the host.
type PodmanPlan struct {
	Unit podmangen.Unit // the .container quadlet unit
	// Files are the documents and stores the unit mounts from the secret store,
	// in unit order, under the same names its Secret= lines carry, so what
	// deploy creates cannot drift from what the unit mounts.
	Files   []PodmanFile
	Secrets []consolidate.SecretRef // credentials to place in podman's secret store
	Service string                  // systemd service name, e.g. name.service
	RunAs   spec.RunAsID            // the identity the unit runs as, for deploy's mount checks
	Mounts  []HostMount             // the host paths the unit bind-mounts (libs.dir alone), for the same checks
}

// The secret-store names of the documents a podman unit mounts, each appended
// to the container name by PodmanSecretStoreName. Every suffix holds a '-' or a
// '.', which no credential's stable name can (those match
// [A-Za-z_][A-Za-z0-9_]*), so a file never takes a credential's name. A store
// is named podmanStorePrefix + its tls.stores name.
const (
	podmanAppYAMLSuffix = "application.yml"
	podmanStatusSuffix  = "status-script"
	podmanLogbackSuffix = logback.FileName
	podmanStorePrefix   = "tls-"
)

// PodmanFileSecretNames lists every document secret an instance can own,
// mounted by its current spec or not: deploy deletes the ones it no longer
// mounts, and remove deletes them all. Store secrets are named after stores the
// spec may no longer define, so they cannot be listed from it; deploy removes what
// the previous unit mounted and the new one does not (quadlet.StaleSecrets), and
// remove reads every secret of the unit (PodmanUnitSecrets).
func PodmanFileSecretNames(container string) []string {
	suffixes := []string{podmanAppYAMLSuffix, podmanStatusSuffix, podmanLogbackSuffix}
	out := make([]string, 0, len(suffixes))
	for _, s := range suffixes {
		out = append(out, PodmanSecretStoreName(container, s))
	}
	return out
}

// PodmanStoreSecretName is the secret-store name of a tls.stores entry the
// container's unit mounts.
func PodmanStoreSecretName(container, store string) string {
	return PodmanSecretStoreName(container, podmanStorePrefix+store)
}

// PodmanUnitSecrets returns every secret a previously written unit for
// container mounts that is named after the container -- its credentials, its
// documents and its stores -- in the order of the unit's Secret= lines: what
// remove deletes from podman's store, read from the instance's own unit by name,
// since the credentials' names come from a config remove does not read.
func PodmanUnitSecrets(unit, container string) []string {
	return unitSecrets(unit, PodmanSecretStoreName(container, ""))
}

// unitSecrets returns the names of a unit's Secret= lines that start with prefix
// and run past it. The lines are read by the module (quadlet.SecretNames); this
// keeps only the names the instance owns.
func unitSecrets(unit, prefix string) []string {
	var out []string
	for _, name := range quadlet.SecretNames([]byte(unit)) {
		if strings.HasPrefix(name, prefix) && len(name) > len(prefix) {
			out = append(out, name)
		}
	}
	return out
}

// podmanSecretMax is the most data one podman secret holds: containers/common
// refuses empty data and anything of 512000 bytes or more.
const podmanSecretMax = 511999

// podmanSecretSizeError refuses what podman's secret store cannot hold: an
// empty secret, or one over podmanSecretMax. what names the secret's source.
func podmanSecretSizeError(what string, n int) error {
	switch {
	case n == 0:
		return fmt.Errorf("%s is empty, and podman's secret store cannot hold an empty secret; point it at the real file", what)
	case n > podmanSecretMax:
		return fmt.Errorf("%s is %d bytes, over the %d bytes podman's secret store holds per secret; trim it to what this connector needs (for a truststore, the CA certificates of the brokers and queue managers it connects to)", what, n, podmanSecretMax)
	}
	return nil
}

// ResolvePodmanFiles turns a plan's files into the name/value pairs deploy
// loads into podman's secret store: a rendered document as it stands, an
// existing TLS store read from its file (resolved against env.yaml, as
// resolveStores reads it for kubernetes), a created one built (BuildStore),
// whose findings come back as warnings. Every value is held to podman's size
// limit here, so a file podman would refuse stops the deploy before any secret
// is created. The result is secret material -- callers hand it straight to the
// store.
//
// Errors name the file or secret and its size, never its content.
func ResolvePodmanFiles(files []PodmanFile, res Resolver) ([]KV, []Issue, error) {
	out := make([]KV, 0, len(files))
	var warns []Issue
	for _, f := range files {
		data, what := f.Data, f.StoreName
		switch {
		case f.Build != nil:
			what = f.Field
			b, w, err := BuildStore(*f.Build, res)
			if err != nil {
				return nil, nil, err
			}
			warns = append(warns, w...)
			data = string(b)
		case f.Source != "":
			what = fmt.Sprintf("%s %q", f.Field, f.Source)
			if res.ReadFile == nil {
				return nil, nil, fmt.Errorf("cannot read %s for podman's secret store (no file access)", what)
			}
			b, err := res.ReadFile(f.Source)
			if err != nil {
				return nil, nil, fmt.Errorf("reading %s for podman's secret store: %w", what, err)
			}
			if f.Use.Name != "" {
				w, err := checkExistingStore(f.Use, b, f.Password, res)
				if err != nil {
					return nil, nil, err
				}
				warns = append(warns, w...)
			}
			data = string(b)
		}
		if err := podmanSecretSizeError(what, len(data)); err != nil {
			return nil, nil, err
		}
		out = append(out, KV{Key: f.StoreName, Val: data})
	}
	return out, warns, nil
}

// GeneratePodman parses+validates and renders the .container quadlet unit. The
// documents and stores it mounts are returned on the plan for deploy to load
// into podman's secret store; nothing is read from or written to the host here.
func GeneratePodman(r Request, res Resolver) (plan PodmanPlan, errs, warns []Issue) {
	wfs, e, pissues, ewarns := parse(r, res)
	p := e.Podman
	if p == nil {
		pissues = append(pissues, Issue{File: fileEnv, Msg: "podman target requires a 'podman:' section in env.yaml"})
	}
	verrs, w := validate.Run(validate.Context{
		Workflows: wfs, Defaults: &e.Defaults, Image: e.Image, Timezone: e.Timezone, JavaOptions: e.JavaOptions, ExtraHosts: e.ExtraHosts, Podman: p, CheckPodman: true, Env: res.Env,
	})
	errs = append(pissues, verrs...)
	warns = append(ewarns, w...)
	if len(errs) > 0 {
		return PodmanPlan{}, errs, warns
	}

	statusPW, err := statusPasswordFor(res, p.Name, wfs, &e.Defaults)
	if err != nil {
		return PodmanPlan{}, []Issue{{File: fileEnv, Msg: err.Error()}}, warns
	}
	b, cw, err := build(wfs, &e.Defaults, statusPW)
	warns = append(warns, toIssues(cw)...)
	if err != nil {
		return PodmanPlan{}, []Issue{{File: fileEnv, Msg: err.Error()}}, warns
	}

	plan.Secrets = b.model.Secrets
	runAs, rerrs := runAsOf("podman", spec.NormalizeRunAs(p.RunAs))
	if rerrs != nil {
		return PodmanPlan{}, rerrs, warns
	}
	plan.RunAs = runAs

	// Everything the unit mounts but the libs directory comes from podman's
	// secret store, in unit order: application.yml, the stores (at the path
	// application.yml names each one by), the status script, the logback config.
	// podman.base-dir, which used to hold the documents, is ignored.
	appSecret := PodmanSecretStoreName(p.Name, podmanAppYAMLSuffix)
	plan.Files = append(plan.Files, PodmanFile{StoreName: appSecret, Data: b.appYAML})
	var stores []podmangen.FileSecret
	for _, st := range b.model.Stores {
		name := PodmanStoreSecretName(p.Name, st.Name)
		pf := PodmanFile{StoreName: name, Source: st.File, Field: storeField(st), Build: storeBuild(st, e.Defaults.TLS)}
		if pf.Build == nil {
			pf.Use, pf.Password = st, e.Defaults.TLS.Store(st.Name).Secret()
		}
		plan.Files = append(plan.Files, pf)
		stores = append(stores, podmangen.FileSecret{StoreName: name, Target: tls.MountPath(st.Name)})
	}
	statusSecret := PodmanSecretStoreName(p.Name, podmanStatusSuffix)
	plan.Files = append(plan.Files, PodmanFile{StoreName: statusSecret, Data: statusscript.Render(e.Defaults.EffectiveManagementPort(), spec.StatusUserName)})
	logbackSecret := ""
	if sl := e.Defaults.Syslog; sl != nil {
		logbackSecret = PodmanSecretStoreName(p.Name, podmanLogbackSuffix)
		plan.Files = append(plan.Files, PodmanFile{StoreName: logbackSecret, Data: logback.XML(sl.Protocol)})
	}
	// Only the libs directory stays a host path, resolved against env.yaml like
	// every other; the stores are left out of targetMounts on purpose.
	_, lm := targetMounts(nil, p.Libs, res)
	plan.Mounts = hostMounts(nil, lm)
	plan.Service = PodmanServiceName(p.Name)
	in := podmangen.Input{
		Image:      e.Image,
		Timezone:   e.Timezone,
		ExtraHosts: e.ExtraHosts,
		Podman:     p,
		Syslog:     e.Defaults.Syslog,
		Secrets:    podmanSecretRefs(p.Name, plan.Secrets),
		Stores:     stores,
		Libs:       toPodmanMount(lm),
		Instance: podmangen.Instance{
			AppYAMLSecret:      appSecret,
			MQTLS:              b.model.MQTLS,
			StatusScriptSecret: statusSecret,
			LogbackSecret:      logbackSecret,
			LeaderMode:         e.Defaults.LeaderElection.EffectiveMode(),
			JavaOptions:        e.JavaOptions,
		},
	}
	unit, err := podmangen.RenderQuadlet(in)
	if err != nil {
		return PodmanPlan{}, renderIssues(err), warns
	}
	plan.Unit = unit
	return plan, nil, warns
}

// runAsOf parses a platform section's runAs for its renderer. validate.Run
// has already refused every value ParseRunAs rejects, so a failure here means a
// caller rendered without validating -- reported as an issue rather than
// rendered as the zero identity, which would be root.
func runAsOf(section, raw string) (spec.RunAsID, []Issue) {
	id, err := spec.ParseRunAs(raw)
	if err != nil {
		return spec.RunAsID{}, []Issue{{File: fileEnv, Msg: fmt.Sprintf("%s.runAs %q: %v", section, raw, err)}}
	}
	return id, nil
}

// ResolveCredentials turns a model's secret references into the ordered
// key/value pairs a platform's secret store needs: a literal contributes its own
// value, an -env reference the value of that host variable. The result is secret
// material -- callers hand it straight to the secret store and never log it.
//
// An -env variable that is unset or set but empty is an error: deploying with a
// blank password is worse than refusing to deploy. Errors name the stable secret
// name and the variable, never a value.
func ResolveCredentials(refs []consolidate.SecretRef, res Resolver) ([]KV, error) {
	out := make([]KV, 0, len(refs))
	for _, r := range refs {
		if r.EnvVar == "" {
			out = append(out, KV{Key: r.Stable, Val: r.Literal})
			continue
		}
		field := "secret " + r.Stable
		v, err := envref.Ref{Field: field, EnvKey: field, Name: r.EnvVar}.Resolve(res.Env)
		if err != nil {
			return nil, err
		}
		out = append(out, KV{Key: r.Stable, Val: v})
	}
	return out, nil
}

// statusPasswordLabel versions the derivation of the reserved status account's
// password (see resolveStatusPassword): changing how it is derived must change
// every password, so the label changes with it.
const statusPasswordLabel = "solmq-conn-util/status-password/v1"

// statusPasswordFor is the password for a docker or podman deployment name, resolved from
// the workflows and defaults it will render. The credentials it is derived from are
// the model's secret references, and those do not depend on the status password
// (it is a literal user, never a secret reference), so the model is built once with a
// placeholder to collect them and the real build follows with the result: no
// circularity. A model that cannot be built (a mount-name collision) or whose
// credentials cannot be resolved here -- generate and validate tolerate an unset
// -env variable; deploy refuses one separately, before it uses the artifact --
// gets no derived password: resolveStatusPassword then falls back to a random one,
// and the real build reports the collision.
func statusPasswordFor(res Resolver, name string, wfs []spec.Workflow, d *spec.Defaults) (string, error) {
	var refs []consolidate.SecretRef
	if b, _, err := build(wfs, d, statusPasswordPlaceholder); err == nil {
		refs = b.model.Secrets
	}
	return resolveStatusPassword(res, name, refs)
}

// resolveStatusPassword returns the password for the tool-reserved status
// actuator account (spec.StatusUserName): the operator's override from
// spec.StatusUserPasswordEnvVar when set and non-empty (validate.Run has
// already charset-checked it, so it is used verbatim); otherwise one derived from
// the deployment's own secrets, so it is the same on every render until a
// credential changes; and only when there is nothing to derive it from, 16
// random bytes.
//
// The derivation is the first 16 bytes of an HMAC-SHA-256, hex-encoded into the
// same 32-lowercase-hex-char literal a random one is. The key is every resolved
// credential (key and value, each length-prefixed, sorted by key so the order the
// spec lists them in does not matter); the message is the versioned label and the
// deployment name. A random password on every render made every redeploy look
// changed, while a credential rotation changes the artifact anyway. With no
// credentials, or one that cannot be resolved, the key would be empty or partial,
// so that case is the random path, never a keyed one.
//
// Only docker and podman pass refs: whoever can read their artifact (the docker
// group, or the podman secret's owner) can read the credentials themselves. On
// kubernetes the literal sits in the config Secret, which RBAC may let someone read who
// cannot read the credentials' Secrets, and a value derived from the credentials
// would give them an offline check for every guess at one. Kubernetes and
// `generate config` therefore pass none and stay random.
//
// The result is rendered as a literal that the in-container status script
// (internal/statusscript) reads back out of application.yml, so it must be strong:
// never a fixed or predictable fallback. It stays stable within one generate call
// because every call site resolves it exactly once and threads the same value
// through. It is secret material: nothing here prints it, and an error never
// carries a credential value.
func resolveStatusPassword(res Resolver, name string, refs []consolidate.SecretRef) (string, error) {
	if res.Env != nil {
		if v, ok := res.Env(spec.StatusUserPasswordEnvVar); ok && v != "" {
			return v, nil
		}
	}
	if len(refs) > 0 {
		if kvs, err := ResolveCredentials(refs, res); err == nil {
			return deriveStatusPassword(kvs, name), nil
		}
	}
	read := res.Rand
	if read == nil {
		read = func(b []byte) error { _, err := rand.Read(b); return err }
	}
	b := make([]byte, 16)
	if err := read(b); err != nil {
		return "", fmt.Errorf("generating the %s account password: %v; set %s to provide one explicitly", spec.StatusUserName, err, spec.StatusUserPasswordEnvVar)
	}
	return hex.EncodeToString(b), nil
}

// deriveStatusPassword is the HMAC described on resolveStatusPassword. kvs must not
// be empty. Every field is length-prefixed, so no two different inputs are the same
// bytes ("a"+"bc" is not "ab"+"c").
func deriveStatusPassword(kvs []KV, name string) string {
	sorted := slices.Clone(kvs)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Key < sorted[j].Key })
	var key []byte
	for _, kv := range sorted {
		key = appendField(appendField(key, kv.Key), kv.Val)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(appendField(appendField(nil, statusPasswordLabel), name))
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

// appendField appends s to b behind its length as eight big-endian bytes.
func appendField(b []byte, s string) []byte {
	return append(binary.BigEndian.AppendUint64(b, uint64(len(s))), s...)
}

// ---- config building ---------------------------------------------------------

// built is the consolidated model and its rendered application.yml. One folder
// yields exactly one of these: a connector instance runs at most the
// validate.WorkflowCap of its release, and validate rejects a folder holding
// more rather than splitting it.
type built struct {
	appYAML string
	model   *consolidate.Model
}

// ConfigImport is the Spring config-data import every generated application.yml
// carries. Credentials are mounted one file per name under spec.SecretsMountPath
// on all three platforms, so a single line makes the same config resolve
// everywhere -- which it must, since `generate config` takes no platform.
//
// It stays `optional:` because a config with no credentials mounts no such
// directory. The cost of that is worth knowing: a secrets directory that is
// missing, shadowed, or unreadable is not a startup failure either, so the
// connector comes up with placeholders unresolved and fails later instead.
const ConfigImport = "optional:configtree:" + spec.SecretsMountPath + "/"

// build consolidates the workflows and renders the application.yml.
// statusPassword is the already-resolved password for the reserved status
// account (see resolveStatusPassword); it flows straight into
// consolidate.Opts so it is threaded through, never recomputed.
func build(wfs []spec.Workflow, d *spec.Defaults, statusPassword string) (built, []string, error) {
	m, warns := consolidate.Build(wfs, d, consolidate.Opts{
		ConfigImport:   ConfigImport,
		StatusPassword: statusPassword,
	})
	// One mounted name holds one value, so two different credentials landing on
	// it means one of them would silently run with the other's value. Refuse
	// before anything is rendered; the operator renames the -env variable or the
	// connection it collides with.
	if err := secretConflictError(m.SecretConflicts); err != nil {
		return built{}, warns, err
	}
	return built{appYAML: render.Application(m), model: m}, warns, nil
}

// secretConflictError turns consolidate's collision records into the operator's
// error, or nil when there are none. It names *both* claiming positions, since
// the contested key alone does not say which field to edit -- a derived name
// appears nowhere in the spec.
//
// With spec.GeneratedNamePrefix reserved (validate rejects an -env variable
// inside it), a derived name and an operator's name can no longer meet. What is
// left is two derived names folding together: stableToken maps every
// non-alphanumeric run to one '_', so security.users "ops.1" and "ops-1" both
// reach _GEN_SECURITY_USER_OPS_1_PASSWORD. Hence "rename one of them" rather
// than advice about -env variables.
func secretConflictError(cs []consolidate.SecretConflict) error {
	if len(cs) == 0 {
		return nil
	}
	parts := make([]string, 0, len(cs))
	for _, c := range cs {
		parts = append(parts, fmt.Sprintf("%s (claimed by %s and %s)", c.Name, c.First, c.Second))
	}
	return fmt.Errorf("two different credentials are mounted under one name: %s. One mounted file holds one value, so rename one of them; names differing only in punctuation (\"ops.1\" vs \"ops-1\") fold to the same mount name", strings.Join(parts, "; "))
}

// ---- mount resolution --------------------------------------------------------

// mount is a resolved host->container bind mount, converted to the target
// renderer's own Mount type at the call site. Field is the env.yaml key the
// source comes from (StoreField(<name>) or MountLibs); Private marks a store
// holding a private key.
type mount struct {
	Field, Source, Target string
	Private               bool
}

// targetMounts resolves the stores the rendered connections select (each
// bind-mounted under its tls.stores name in the in-container store dir,
// tls.MountPath, which is where application.yml references it) and the libs
// directory into host->container mounts. The container side is fixed: the
// image fixes the directories, and the store's name the file in it; the spec
// only chooses the host source. Docker bind-mounts both; podman passes no
// stores (they come from its secret store) and takes only the libs mount.
//
// The stores are exactly consolidate's Model.Stores: application.yml references
// the mounted path for every one of them, and a store no connection selects is
// neither referenced nor mounted. libs stays opt-in -- it has a host dir to name.
func targetMounts(stores []consolidate.StoreUse, libs *spec.LibsMount, res Resolver) (sm []mount, lm *mount) {
	for _, st := range stores {
		if st.Created || st.File == "" {
			// No host file: a created store travels as a secret, and one held
			// only in a kubernetes Secret is refused for docker by validate.
			continue
		}
		sm = append(sm, mount{Field: StoreField(st.Name), Source: res.abs(st.File), Target: tls.MountPath(st.Name), Private: st.Private})
	}
	if libs != nil && libs.Dir != "" {
		lm = &mount{Field: MountLibs, Source: res.abs(libs.Dir), Target: spec.DefaultLibsMountPath}
	}
	return sm, lm
}

// hostMounts lists the host side of a plan's bind mounts, stores first.
func hostMounts(sm []mount, lm *mount) []HostMount {
	var out []HostMount
	for _, m := range sm {
		out = append(out, HostMount{Field: m.Field, Path: m.Source, Private: m.Private})
	}
	if lm != nil {
		out = append(out, HostMount{Field: lm.Field, Path: lm.Source})
	}
	return out
}

func toDockerMounts(ms []mount) []dockergen.Mount {
	out := make([]dockergen.Mount, 0, len(ms))
	for _, m := range ms {
		out = append(out, dockergen.Mount{Source: m.Source, Target: m.Target})
	}
	return out
}

func toDockerMount(m *mount) *dockergen.Mount {
	if m == nil {
		return nil
	}
	return &dockergen.Mount{Source: m.Source, Target: m.Target}
}

func toPodmanMount(m *mount) *podmangen.Mount {
	if m == nil {
		return nil
	}
	return &podmangen.Mount{Source: m.Source, Target: m.Target}
}

// PodmanServiceName is the systemd unit name a quadlet .container file
// generates for an instance. Shared with the status verb, which asks systemd
// for that unit's restart count: under quadlet a restart recreates the
// container, so the container's own counter reads 0 and only the unit knows how
// many times the instance has died.
func PodmanServiceName(name string) string { return name + ".service" }

// PodmanSecretStoreName is the name a credential is stored under in podman's
// secret store. That store is per-user and shared across every project on the
// host, so the container name namespaces it; the in-container file name comes
// from the mount target instead and stays the bare stable name.
func PodmanSecretStoreName(container, stable string) string {
	return container + "-" + stable
}

// podmanSecretRefs maps stable names onto the store-name/mount-target pairs the
// quadlet renderer emits.
func podmanSecretRefs(container string, refs []consolidate.SecretRef) []podmangen.SecretRef {
	out := make([]podmangen.SecretRef, 0, len(refs))
	for _, r := range refs {
		out = append(out, podmangen.SecretRef{
			StoreName: PodmanSecretStoreName(container, r.Stable),
			Target:    r.Stable,
		})
	}
	return out
}

// ---- parsing -----------------------------------------------------------------

func parse(r Request, res Resolver) (wfs []spec.Workflow, e *spec.Env, issues, warns []Issue) {
	files := append([]File(nil), r.Workflows...)
	// A workflow's id is its position here, in the order a directory listing
	// shows the names (spec.WorkflowFileLess), so the scan and an explicit
	// file list number the same files the same way.
	sort.Slice(files, func(i, j int) bool { return spec.WorkflowFileLess(files[i].Name, files[j].Name) })
	for _, f := range files {
		wf, err := spec.ParseWorkflow(f.Data, f.Name)
		if err != nil {
			issues = append(issues, Issue{File: f.Name, Msg: err.Error()})
			continue
		}
		wfs = append(wfs, *wf)
	}
	data := []byte(nil)
	if r.Env != nil {
		data = r.Env.Data
	}
	// The strict decode, the tool's defaults and the ~ step; the module's check
	// and the tool's own rules follow in validate.Run. A ${VAR} is passed on as
	// written: a field with a grammar refuses it there.
	pe, err := spec.LoadEnv(data, res.Home)
	if err != nil {
		issues = append(issues, Issue{File: fileEnv, Msg: err.Error()})
		pe, _ = spec.ParseEnv(nil) // fall back to a defaulted env so downstream code has a value
	}
	return wfs, pe, issues, warns
}

// ---- secret resolution -------------------------------------------------------

// kubeApplyMax is the most one object can carry through kubectl's client-side
// `apply`, which is how deploy applies the manifest: apply records the whole
// object in its last-applied-configuration annotation, and the API server caps
// an object's annotations at 256 KiB -- well under the 1 MiB a Secret may hold.
const kubeApplyMax = 256 << 10

// kubeApplyAllowance is what the rest of the object -- its metadata, the keys,
// and the annotation's JSON re-encoding -- is allowed beside the base64 data.
const kubeApplyAllowance = 4096

// kubeStoresSizeError refuses a stores Secret kubectl apply would reject for
// size: total is its base64-encoded data, sizes each store's share of it.
func kubeStoresSizeError(total int, sizes []string) error {
	if total+kubeApplyAllowance <= kubeApplyMax {
		return nil
	}
	return fmt.Errorf("the stores Secret would hold %d bytes once base64-encoded (%s); with %d bytes for the rest of the object that is over the %d bytes kubectl apply carries in its last-applied-configuration annotation. Trim the stores to the certificates these connections need, or load a large store into a Secret yourself (kubectl create secret generic <name> --from-file=...) and name it on the store with existing: {secret: {name: <name>}}", total, strings.Join(sizes, ", "), kubeApplyAllowance, kubeApplyMax)
}

// kubeConfigSecretSizeError refuses a config Secret kubectl apply would reject
// for size, the same 256 KiB as the stores Secret and counted the same way, in
// base64: what it carries is the rendered application.yml, the status script
// and, with syslog, the logback config.
func kubeConfigSecretSizeError(name, appYAML, statusScript, logbackXML string) error {
	enc := func(s string) int { return base64.StdEncoding.EncodedLen(len(s)) }
	total := enc(appYAML) + enc(statusScript) + enc(logbackXML)
	if total+kubeApplyAllowance <= kubeApplyMax {
		return nil
	}
	return fmt.Errorf("the Secret %s would hold %d bytes once base64-encoded (application.yml %d, status script %d, logback config %d); with %d bytes for the rest of the object that is over the %d bytes kubectl apply carries in its last-applied-configuration annotation. Split these workflows across instances, or move long passthrough blocks out of the connections", name, total, enc(appYAML), enc(statusScript), enc(logbackXML), kubeApplyAllowance, kubeApplyMax)
}

// sizingPassword is the status password validate builds with: the one deploy
// would use, so the application.yml it holds to a size limit is the length deploy
// writes, or the placeholder, which only its length differs from, when the
// password cannot be had here (validate.Run reports why). The rendered document
// is discarded, so the value never leaves the check.
func sizingPassword(res Resolver, e *spec.Env, wfs []spec.Workflow) string {
	name := ""
	switch {
	case e.Docker != nil:
		name = e.Docker.Name
	case e.Kubernetes != nil:
		name = e.Kubernetes.Name
	}
	if pw, err := statusPasswordFor(res, name, wfs, &e.Defaults); err == nil {
		return pw
	}
	return statusPasswordPlaceholder
}

// syslogXML is the logback config a spec with logging.syslog ships, "" without.
func syslogXML(d *spec.Defaults) string {
	if d.Syslog == nil {
		return ""
	}
	return logback.XML(d.Syslog.Protocol)
}

// resolveStores reads the files of the existing stores the rendered
// connections select, and builds the created ones (BuildStore), so the
// kubernetes stores Secret can carry their bytes. A store kept in an
// operator's Secret (existing.secret) is skipped: the pod reads it from there,
// and its file, if it names one, is never opened. Unlike credentials, these
// are files the cluster must hold verbatim, so their bytes are embedded (the
// module base64-encodes them under the Secret's data) rather than named. Each is keyed by its tls.stores name, the name it is mounted
// under, whatever the file is called. A set kubectl would refuse for size
// stops here, naming the stores, rather than at kubectl apply.
func resolveStores(stores []consolidate.StoreUse, defs spec.TLSConfig, res Resolver) ([]deploy.StoreFile, []Issue, error) {
	var own []consolidate.StoreUse
	for _, st := range stores {
		if !st.ClusterHeld() {
			own = append(own, st)
		}
	}
	if len(own) == 0 {
		return nil, nil, nil
	}
	if res.ReadFile == nil {
		return nil, nil, fmt.Errorf("cannot read store files (no file access)")
	}
	var out []deploy.StoreFile
	var warns []Issue
	total := 0
	var sizes []string
	for _, st := range own {
		var b []byte
		if sb := storeBuild(st, defs); sb != nil {
			built, w, err := BuildStore(*sb, res)
			if err != nil {
				return nil, nil, err
			}
			warns = append(warns, w...)
			b = built
		} else {
			read, err := res.ReadFile(st.File)
			if err != nil {
				return nil, nil, fmt.Errorf("reading %s %q: %v", StoreField(st.Name), st.File, err)
			}
			w, err := checkExistingStore(st, read, defs.Store(st.Name).Secret(), res)
			if err != nil {
				return nil, nil, err
			}
			warns = append(warns, w...)
			b = read
		}
		enc := base64.StdEncoding.EncodedLen(len(b))
		total += enc
		sizes = append(sizes, fmt.Sprintf("%s %d bytes", st.Name, enc))
		out = append(out, deploy.StoreFile{Name: st.Name, Data: b})
	}
	if err := kubeStoresSizeError(total, sizes); err != nil {
		return nil, nil, err
	}
	return out, warns, nil
}

func toIssues(ss []string) []Issue {
	out := make([]Issue, 0, len(ss))
	for _, s := range ss {
		out = append(out, Issue{Msg: s})
	}
	return out
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
