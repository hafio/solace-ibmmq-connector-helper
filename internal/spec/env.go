package spec

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// Env is the fully parsed env.yaml: the shared connector defaults (embedded)
// plus the optional per-target deploy sections and the workflow-discovery
// config. It replaces the old split of defaults.yaml + kubernetes.yaml.
type Env struct {
	Defaults              // connections, tls, logging.level, management, security, leader-election, solace-defaults
	Workflows  *Workflows // discovery config (never nil after ParseEnv)
	Image      *Image     // the one image every platform deploys
	Timezone   string     // the container TZ every platform sets
	Kubernetes *Kubernetes
	Docker     *Docker
	Podman     *Podman

	// JavaOptions is the top-level java-options: block, nil when absent: extra
	// JVM options every platform sets through the environment.
	JavaOptions *JavaOptions

	// ExtraHosts is the top-level extra-hosts: list: static host entries every
	// platform adds to the container's /etc/hosts. Nil when absent.
	ExtraHosts []ExtraHost
}

// ExtraHost is one extra-hosts: entry, in the shape of a Kubernetes
// hostAliases item: one address and the names that resolve to it. IP is an IP
// literal, or HostGateway on docker and podman, which resolve it to the host.
type ExtraHost struct {
	IP        string   `yaml:"ip"`
	Hostnames []string `yaml:"hostnames"`
}

// HostGateway is the special extra-hosts ip that docker and podman resolve to
// the host's address. Kubernetes has no such value, and validate rejects it
// there.
const HostGateway = "host-gateway"

// Workflows drives which files in a folder are treated as workflows.
type Workflows struct {
	Dir         string // relative (to env.yaml) or absolute; default "."
	FilePattern string // only leading/middle/trailing '*' wildcard; default "*"
}

// rawEnv inlines the existing rawDefaults field set (so every current top-level
// key parses unchanged) and adds the new sections.
type rawEnv struct {
	rawDefaults `yaml:",inline"`
	Workflows   *rawWorkflows `yaml:"workflows"`
	Image       *Image        `yaml:"image"`
	Timezone    string        `yaml:"timezone"`
	JavaOptions *JavaOptions  `yaml:"java-options"`
	ExtraHosts  []ExtraHost   `yaml:"extra-hosts"`
	Kubernetes  *Kubernetes   `yaml:"kubernetes"`
	Docker      *Docker       `yaml:"docker"`
	Podman      *Podman       `yaml:"podman"`
}

type rawWorkflows struct {
	Dir         string `yaml:"dir"`
	FilePattern string `yaml:"file_pattern"`
}

// ParseEnv decodes env.yaml into an Env, applying every section's defaults. An
// empty/absent file yields a zero Env with default discovery (dir ".", "*").
func ParseEnv(data []byte) (*Env, error) {
	var raw rawEnv
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("env.yaml: %v", err)
	}
	e := &Env{
		Defaults:    *defaultsFromRaw(raw.rawDefaults),
		Workflows:   workflowsFromRaw(raw.Workflows),
		Image:       raw.Image,
		Timezone:    raw.Timezone,
		JavaOptions: raw.JavaOptions,
		ExtraHosts:  raw.ExtraHosts,
	}
	e.Defaults.MisplacedTransforms = envTransforms(data)
	// The effective management port drives the kubernetes service default, so an
	// unset service.port targets the port the connector actually listens on
	// rather than a bare constant. docker/podman publish nothing unless the
	// operator lists ports, so neither needs it.
	if raw.Kubernetes != nil {
		applyKubeDefaults(raw.Kubernetes, e.EffectiveManagementPort())
		e.Kubernetes = raw.Kubernetes
	}
	if raw.Docker != nil {
		applyDockerDefaults(raw.Docker)
		e.Docker = raw.Docker
	}
	if raw.Podman != nil {
		applyPodmanDefaults(raw.Podman)
		e.Podman = raw.Podman
	}
	return e, nil
}

// workflowsFromRaw always returns a non-nil config so callers have a dir and
// pattern to scan with even when the section is omitted.
func workflowsFromRaw(r *rawWorkflows) *Workflows {
	w := &Workflows{Dir: ".", FilePattern: "*"}
	if r != nil {
		if r.Dir != "" {
			w.Dir = r.Dir
		}
		if r.FilePattern != "" {
			w.FilePattern = r.FilePattern
		}
	}
	return w
}
