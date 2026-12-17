// Package dockergen builds the docker-compose.yml for the Solace PubSub+
// Connector for IBM MQ through the shared module's compose renderer: one
// workload.Spec from the module's docker keys (spec.DockerSet), then the tool's
// own parts, written by compose.File.Render. It is pure: no os/exec, no
// filesystem, no globals, no network -- the caller resolves credentials to their
// stable names and stores/libs to host bind mounts, then this package fills the
// description and the module writes the file, holding every value to compose's
// grammar first.
package dockergen

import (
	"strconv"
	"time"

	"github.com/hafio/go-deploy-utility/containerart/compose"
	"github.com/hafio/go-deploy-utility/containerart/workload"
	"github.com/hafio/go-deploy-utility/containerart/writer"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/logback"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusscript"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/storescript"
)

// Instance is the connector's rendered config: what the service carries beside
// the module's docker keys.
type Instance struct {
	AppYAML      string // the rendered application.yml (has a trailing newline)
	MQTLS        bool   // when true, add JAVA_TOOL_OPTIONS for IBM cipher mappings
	StatusScript string // the rendered status script, held as a second compose secret
	LeaderMode   string // effective leader-election mode; empty means standalone

	// JavaOptions is the top-level javaOptions: block, nil when absent. It is
	// merged with the MQTLS flag by spec.JavaEnv, as on every platform.
	JavaOptions *spec.JavaOptions
}

// Mount is one read-only bind mount (host path -> container path).
type Mount struct {
	Source string // host path, used verbatim (caller has resolved it)
	Target string // absolute container path
}

// CreatedStore is a created store the service carries: its tls.stores name,
// and the compose secret -- read from the environment variable of the same
// name -- its base64-encoded bytes travel in.
type CreatedStore struct {
	Name   string
	Secret string
}

// StoresDigestVar is the environment variable compose fills the
// spec.LabelStoresDigestKey label from: deploy sets it to the sha256 of the
// created stores, so a changed store changes the service and compose recreates
// the container.
const StoresDigestVar = "_GEN_TLS_STORES_SHA256"

// DeployDigestVar is the environment variable compose fills the
// spec.LabelDeployDigestKey label from: deploy sets it to
// containercli.ComposeDigest of the file and the rest of the compose
// environment. Its name starts with the generated-variable prefix, so no
// operator credential can collide with it.
const DeployDigestVar = "_GEN_DEPLOY_SHA256"

// The variables compose reads the text of each generated file from: the reserved
// prefix and the file's name, so no credential or created store can take one.
const (
	AppYAMLVar    = spec.GeneratedNamePrefix + "APPLICATION_YML"
	StatusVar     = spec.GeneratedNamePrefix + "STATUS_SCRIPT"
	LogbackVar    = spec.GeneratedNamePrefix + "LOGBACK"
	StoresInitVar = spec.GeneratedNamePrefix + "STORES_INIT"
)

// File is one generated file the service holds in a compose secret: what it is
// called in messages, the variable compose reads its text from, and the text.
// The text is secret material (application.yml holds the status account's
// password): deploy hands it to the compose child's environment only.
type File struct {
	What string
	Var  string
	Text string
}

// TmpDir is the writable directory a read-only root keeps, as a tmpfs: the
// connector, a Spring Boot application, creates its web server's work
// directory there at start, and the documented heap-dump path points there.
const TmpDir = "/tmp"

// Input is everything the compose renderer needs. The caller resolves stores/libs
// to host bind mounts and reduces credentials to their stable names before
// calling.
type Input struct {
	// Image, Timezone and ExtraHosts are the top-level image, timezone and
	// extraHosts keys, which every platform shares; Docker is the docker
	// section. Together they are the module's docker set (spec.DockerSet), with
	// the tool's defaults filled.
	Image      *spec.Image
	Timezone   string
	ExtraHosts []spec.ExtraHost
	Docker     *spec.Docker
	Instance   Instance
	// Syslog is the top-level logging.syslog block, nil when absent. The logback
	// config it implies is a third file held in a compose secret, not a file on
	// disk.
	Syslog  *spec.Syslog
	Secrets []string // stable secret names; nil/empty when there are no credentials
	Stores  []Mount  // existing stores' bind mounts (read-only); nil/empty when none
	Libs    *Mount   // libs dir bind mount (read-only); nil when no libs
	// Created are the created stores the service carries, decoded at every
	// start by the storescript entrypoint; nil when none, and then nothing
	// about the service changes.
	Created []CreatedStore
	// Digest labels the service with the stores digest: some store, created
	// or existing, is selected.
	Digest bool
}

// Render returns the full docker-compose.yml, written by the module
// (compose.File.Render) from the docker set's workload.Spec and the tool's own
// parts: the identity, the le-mode and role labels, the stores digest label
// when a store is selected and the deploy digest label always, the Java and
// syslog environment, the credentials and created stores as secrets, the
// application.yml, the status script, the logback config and the stores
// script as secrets too (Files), the store and libs bind mounts, the
// healthcheck, and the entrypoint, command and tmpfs extras. The file holds
// the name of each variable and never the text of a file. The error is the
// first problem of the docker set, or every problem the renderer found, joined; nothing
// partial is returned.
func Render(in Input) (string, error) {
	set := spec.DockerSet(in.Image, in.Timezone, in.ExtraHosts, in.Docker)
	s, err := set.Spec()
	if err != nil {
		return "", err
	}
	inst := in.Instance
	s.Identity = spec.Owner(s.Name, "")
	s.Labels = spec.LeaderLabels(inst.LeaderMode)
	// Left for compose to interpolate from deploy's environment: the stores
	// are not in this file, so their digest cannot be either. The :- default
	// keeps a hand-run compose up silent, with an empty label.
	if in.Digest {
		s.Labels = append(s.Labels, workload.Label{Key: spec.LabelStoresDigestKey, Var: StoresDigestVar})
	}
	// Always present, stores or not: it is what makes compose notice a rotated
	// credential, whose value is not part of the service's configuration.
	s.Digest = workload.DigestLabel{Key: spec.LabelDeployDigestKey, EnvVar: DeployDigestVar}
	s.Env = spec.ContainerEnv(s.Name, inst.MQTLS, inst.JavaOptions, in.Syslog)
	s.Secrets = secretList(in)
	s.Configs = configList(in, s.Name)
	s.Mounts = mountList(in)
	s.Health = health()
	f := compose.File{Project: set.Docker.ProjectName, Service: s, Extra: extras(in, s)}
	out, err := f.Render()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// secretList is the service's secrets in the order both the service block and
// the top-level map list them: the credentials, each mounted at
// spec.SecretsMountPath/<name> where the connector's configtree import reads it
// as a property, then the created stores, each encoded under its store name in
// spec.EncodedStoresMountPath for the storescript to decode. Every secret is
// read from the environment variable of its own name, never written to a file:
// compose's environment provider takes it from the environment `docker
// compose` runs with. The targets are absolute because the short form mounts
// at compose's own /run/secrets, the directory spec.SecretsMountPath exists to
// stay off.
func secretList(in Input) []workload.Secret {
	var out []workload.Secret
	for _, n := range in.Secrets {
		out = append(out, workload.Secret{Name: n, Target: spec.SecretsMountPath + "/" + n, EnvVar: n})
	}
	for _, c := range in.Created {
		out = append(out, workload.Secret{Name: c.Secret, Target: spec.EncodedStoresMountPath + "/" + c.Name, EnvVar: c.Secret})
	}
	return out
}

// genFile is one generated file as the service holds it: the suffix of its
// compose secret's name, what it is, where it is mounted, its variable and text.
type genFile struct {
	suffix, what, envVar, target, text string
}

// generated lists the files the service holds, in order: the application.yml and
// the status script always, the logback config when syslog is configured, and
// the stores script when the service carries created stores.
func generated(in Input) []genFile {
	out := []genFile{
		{"-app", "application.yml", AppYAMLVar, statusscript.ConfigPath, in.Instance.AppYAML},
		{"-status", "status script", StatusVar, statusscript.ContainerPath, in.Instance.StatusScript},
	}
	if in.Syslog != nil {
		out = append(out, genFile{"-logback", "logback config", LogbackVar, logback.ContainerPath, logback.XML(in.Syslog.Protocol)})
	}
	if len(in.Created) > 0 {
		out = append(out, genFile{"-stores-init", "stores script", StoresInitVar, storescript.ContainerPath, storescript.Render()})
	}
	return out
}

// Files is the text of every file the service holds in a compose secret, for
// deploy to set in the environment compose runs with.
func Files(in Input) []File {
	var out []File
	for _, g := range generated(in) {
		out = append(out, File{What: g.what, Var: g.envVar, Text: g.text})
	}
	return out
}

// configList is the service's files as configs, each a compose secret read from
// its variable: none of the targets is nested inside a bind mount, so the
// engine's mount order between configs and volumes cannot shadow one. The text
// is read from the environment, so the module has no '$' to double.
func configList(in Input, name string) []workload.Config {
	var out []workload.Config
	for _, g := range generated(in) {
		out = append(out, workload.Config{Name: name + g.suffix, Target: g.target, EnvVar: g.envVar, Content: g.text})
	}
	return out
}

// mountList is the service's read-only bind mounts: the existing stores, then
// the libs directory.
func mountList(in Input) []workload.Mount {
	var out []workload.Mount
	for _, m := range in.Stores {
		out = append(out, workload.Mount{Source: m.Source, Target: m.Target})
	}
	if in.Libs != nil {
		out = append(out, workload.Mount{Source: in.Libs.Source, Target: in.Libs.Target})
	}
	return out
}

// health is the service's healthcheck: the status script in its --health
// mode, which answers with an exit status instead of a report, at the engines'
// cadence (statusscript.HealthIntervalSeconds and the rest). Without it the
// engine has no healthcheck to run and `status container` reports n/a in the
// HEALTH column. The status script is always mounted, so the check can always
// reach it. The test is the exec form: there is no shell syntax to need one.
// Deliberately no autoheal or restart behaviour hangs off it: the check
// reports, and what to do about an unhealthy instance stays the operator's
// call.
func health() *workload.Health {
	return &workload.Health{
		Test:        []string{statusscript.HealthShell, statusscript.ContainerPath, statusscript.HealthArg},
		Interval:    statusscript.HealthIntervalSeconds * time.Second,
		Timeout:     statusscript.HealthTimeoutSeconds * time.Second,
		Retries:     statusscript.HealthRetries,
		StartPeriod: statusscript.HealthStartPeriodSeconds * time.Second,
	}
}

// extras are the service keys the module does not model. A read-only root
// keeps TmpDir writable as a tmpfs of its own, listed first. A service
// carrying created stores starts through the storescript, which decodes them
// and then execs the image's own command, handed over here -- setting
// entrypoint drops the image's CMD too -- and decodes them into a tmpfs owned
// by the identity the connector runs as and closed to everyone else (the
// existing stores bind-mounted there land inside it, the engine mounting the
// directory first).
func extras(in Input, s workload.Spec) []compose.Setting {
	var out []compose.Setting
	var tmpfs []writer.Node
	if s.Root == workload.RootReadOnly {
		tmpfs = append(tmpfs, writer.Str(TmpDir))
	}
	if len(in.Created) > 0 {
		out = append(out,
			compose.Setting{Key: "entrypoint", Value: strs(storescript.Shell, storescript.ContainerPath)},
			compose.Setting{Key: "command", Value: strs(storescript.Command()...)})
		opts := "mode=0700"
		if s.RunAs.Stated() {
			opts += ",uid=" + strconv.FormatUint(uint64(s.RunAs.UID()), 10) + ",gid=" + strconv.FormatUint(uint64(s.RunAs.GID()), 10)
		}
		tmpfs = append(tmpfs, writer.Str(spec.DefaultStoresMountPath+":"+opts))
	}
	if len(tmpfs) > 0 {
		out = append(out, compose.Setting{Key: "tmpfs", Value: writer.Seq(tmpfs...)})
	}
	return out
}

// strs is a list of strings, each written quoted.
func strs(items ...string) writer.Node {
	nodes := make([]writer.Node, len(items))
	for i, s := range items {
		nodes[i] = writer.Str(s)
	}
	return writer.Seq(nodes...)
}
