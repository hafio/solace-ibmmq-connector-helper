// Package podmangen builds the podman deployment artifact for the Solace PubSub+
// Connector for IBM MQ, a systemd .container quadlet unit, through the shared
// module's quadlet renderer: one workload.Spec from the module's podman keys
// (spec.PodmanSet), then the tool's own parts, written by quadlet.Unit.Render.
// It is pure: no os/exec, no filesystem, no globals, no network. The caller
// resolves credentials, the rendered documents and the TLS stores to
// secret-store references and libs to a host bind mount before calling; the
// module holds every value to the unit's grammar before it writes a line.
package podmangen

import (
	"time"

	"github.com/hafio/go-deploy-utility/containerart/quadlet"
	"github.com/hafio/go-deploy-utility/containerart/workload"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/logback"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/statusscript"
)

// Instance is the connector: the secret-store names of the documents rendered
// for it, and what decides its labels and environment. A quadlet unit cannot
// inline file content, so each document reaches the container from podman's
// secret store, like the credentials.
type Instance struct {
	// AppYAMLSecret is the secret-store name holding the rendered
	// application.yml, mounted at statusscript.ConfigPath; empty omits the
	// mount.
	AppYAMLSecret string
	MQTLS         bool // when true, add JAVA_TOOL_OPTIONS env for IBM cipher mappings
	// StatusScriptSecret is the secret-store name holding the rendered status
	// script; empty omits the mount and the healthcheck that runs it.
	StatusScriptSecret string
	// LogbackSecret is the secret-store name holding the rendered
	// logback-spring.xml; empty (no syslog) omits the mount.
	LogbackSecret string
	LeaderMode    string // leader-election mode; empty means standalone (spec.LeaderLabels)
	// JavaOptions is the top-level javaOptions: block, nil when absent. It is
	// merged with the MQTLS flag by spec.JavaEnv, as on every platform.
	JavaOptions *spec.JavaOptions
}

// Mount is one read-only bind mount (host path -> container path). Only the
// libs directory is one: everything else comes from the secret store.
type Mount struct {
	Source string // host path
	Target string // absolute container path
}

// FileSecret is one file mounted out of podman's secret store at an absolute
// in-container path: a TLS store, at the path application.yml names it by.
type FileSecret struct {
	StoreName string
	Target    string // absolute container path
}

// SecretRef is one credential from podman's secret store, mounted into the
// container. StoreName is how podman knows it (namespaced by container name,
// since the store is shared across every project on the host); Target is the
// stable name the connector's config references, which is also the file name it
// appears under in spec.SecretsMountPath.
type SecretRef struct {
	StoreName string
	Target    string
}

// Input is everything the podman renderer needs. The caller resolves
// credentials and stores to secret-store references and libs to a host bind
// mount before calling.
type Input struct {
	// Image, Timezone and ExtraHosts are the top-level image, timezone and
	// extraHosts keys, which every platform shares; Podman is the podman
	// section. Together they are the module's podman set (spec.PodmanSet), with
	// the tool's defaults filled.
	Image      *spec.Image
	Timezone   string
	ExtraHosts []spec.ExtraHost
	Podman     *spec.Podman
	Instance   Instance
	// Syslog is the top-level logging.syslog block, nil when absent. It supplies
	// the three env vars the mounted logback config reads at runtime.
	Syslog  *spec.Syslog
	Secrets []SecretRef  // credentials from podman's secret store; nil/empty when none
	Stores  []FileSecret // TLS stores from podman's secret store; nil/empty when none
	Libs    *Mount       // libs dir bind mount (read-only); nil when none
}

// Unit is one rendered quadlet file.
type Unit struct {
	Filename string // e.g. "solmq-connector.container"
	Content  string
	// Digest is the unit's deploy digest, the value of its digest label: deploy compares
	// it with the label the running container carries (podman.Changed).
	Digest string
}

// RenderQuadlet returns the .container quadlet unit, written by the module
// (quadlet.Unit.Render) from the podman set's workload.Spec and the tool's own
// parts: the identity, the le-mode and role labels, the deploy digest label
// (the sha256 of the unit text without that line), the Java and syslog
// environment, the secrets, the libs bind mount, the healthcheck when the
// status script is mounted, the description and Rootful. The filename is
// "<Name>.container". The error is the first problem of the podman set, or
// every problem the renderer found, joined; nothing partial is returned.
func RenderQuadlet(in Input) (Unit, error) {
	set := spec.PodmanSet(in.Image, in.Timezone, in.ExtraHosts, in.Podman)
	s, err := set.Spec()
	if err != nil {
		return Unit{}, err
	}
	inst := in.Instance
	s.Identity = spec.Owner(s.Name, "")
	s.Labels = spec.LeaderLabels(inst.LeaderMode)
	s.Digest = workload.DigestLabel{Key: spec.LabelDeployDigestKey}
	s.Env = spec.ContainerEnv(s.Name, inst.MQTLS, inst.JavaOptions, in.Syslog)
	s.Secrets = secretList(in)
	if in.Libs != nil {
		s.Mounts = []workload.Mount{{Source: in.Libs.Source, Target: in.Libs.Target}}
	}
	// The healthcheck runs the status script in its --health mode, so it is
	// written only when that script is mounted. Without it podman populates no
	// .State.Health and `status container` reports n/a in the HEALTH column.
	// HealthOnFailure is deliberately left unset (podman defaults it to none):
	// the check reports a verdict and never acts on it.
	if inst.StatusScriptSecret != "" {
		s.Health = &workload.Health{
			Test:        []string{statusscript.HealthShell, statusscript.ContainerPath, statusscript.HealthArg},
			Interval:    statusscript.HealthIntervalSeconds * time.Second,
			Timeout:     statusscript.HealthTimeoutSeconds * time.Second,
			Retries:     statusscript.HealthRetries,
			StartPeriod: statusscript.HealthStartPeriodSeconds * time.Second,
		}
	}
	f, err := quadlet.Unit{
		Spec:        s,
		Description: "Solace PubSub+ Connector for IBM MQ (" + s.Name + ")",
		Rootful:     set.Podman.Rootful,
	}.Render()
	if err != nil {
		return Unit{}, err
	}
	return Unit{Filename: f.Name, Content: string(f.Content), Digest: f.Digest}, nil
}

// secretList is every file the unit mounts from podman's secret store, in unit
// order: the credentials, each at spec.SecretsMountPath/<stable name> (an
// absolute target, since a bare one would leave the secret in podman's
// default /run/secrets, the directory spec.SecretsMountPath exists to avoid),
// then the application.yml, the TLS stores, the status script and the logback
// config, each at the fixed path the image or application.yml reads it from.
// So the unit names no host file but the libs directory. An empty document
// name is left out.
func secretList(in Input) []workload.Secret {
	var out []workload.Secret
	add := func(name, target string) {
		if name != "" {
			out = append(out, workload.Secret{Name: name, Target: target})
		}
	}
	for _, s := range in.Secrets {
		add(s.StoreName, spec.SecretsMountPath+"/"+s.Target)
	}
	add(in.Instance.AppYAMLSecret, statusscript.ConfigPath)
	for _, st := range in.Stores {
		add(st.StoreName, st.Target)
	}
	add(in.Instance.StatusScriptSecret, statusscript.ContainerPath)
	add(in.Instance.LogbackSecret, logback.ContainerPath)
	return out
}

// UnitFilename is the quadlet file of the container name: <name>.container,
// which remove deletes by that name alone. It is the name the module gives the
// file it renders.
func UnitFilename(name string) string { return name + ".container" }
