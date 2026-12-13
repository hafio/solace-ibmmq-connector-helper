package spec

import (
	"strings"

	"github.com/hafio/go-deploy-utility/containerart/workload"
	"github.com/hafio/go-deploy-utility/envblock"
)

// The CLI each target section runs: docker.cli when unset, and podman, which
// has no client key. kubernetes.cli's is DefaultKubeCommand.
const (
	DefaultDockerCommand = "docker"
	DefaultPodmanCommand = "podman"
)

// DefaultPullPolicy is docker.imagePullPolicy and podman.imagePullPolicy when
// unset: pull the image only when the host does not hold it. It is read by the
// module's renderers (step 2 of the adoption round); today it is checked only.
const DefaultPullPolicy = "missing"

// Shared docker/podman container defaults.
//
// DefaultConnectorName is deliberately the same word as ConnectorContainerName,
// the name this tool gives the container inside a generated kubernetes pod, so
// that the connector is called one thing on every platform. It was
// "solmq-connector" before, which meant an operator reading a `docker exec`
// line and a `kubectl exec -c` line saw two different names for the same
// process.
const (
	DefaultConnectorName = ConnectorContainerName
	DefaultMgmtPort      = 8090

	// DefaultRestart is docker's, in compose's words. DefaultPodmanRestart is
	// systemd's: podman's restart lands in the quadlet as Restart=, where the
	// compose word unless-stopped is unknown -- systemd ignores the line and
	// never restarts the connector -- and always already means "unless you
	// stopped it", since systemd never restarts a unit that was stopped.
	DefaultRestart       = "unless-stopped"
	DefaultPodmanRestart = "always"
)

// DefaultComposeProject is the compose project every generated compose file
// declares, so a stack's grouping comes from the spec rather than from the
// basename of whichever directory env.yaml happens to live in.
//
// Docker only, and deliberately not in the shared block above: podman has no
// project or pod concept for it to mean anything against.
const DefaultComposeProject = "solace-ibmmq-connectors"

// EffectiveManagementPort returns d.Management.Port, falling back to
// DefaultMgmtPort when unset. Nil-receiver safe so callers can invoke it on a
// *Defaults that was never parsed (no defaults.yaml/env.yaml section) without
// a guard at every call site.
func (d *Defaults) EffectiveManagementPort() int {
	if d == nil || d.Management.Port == 0 {
		return DefaultMgmtPort
	}
	return d.Management.Port
}

// DefaultHealthShowDetails is management.endpoint.health.show-details when
// env.yaml sets no management.health-show-details: always, so /actuator/health
// names each component and its status. The status script's health components
// block, and the failing component in a DOWN report, depend on it. The details
// only ever reach an authenticated caller, since the actuator is always behind
// the injected read-only account (see StatusUserName).
const DefaultHealthShowDetails = "always"

// EffectiveHealthShowDetails returns d.Management.HealthShowDetails, falling
// back to DefaultHealthShowDetails when unset. Nil-receiver safe, like
// EffectiveManagementPort.
func (d *Defaults) EffectiveHealthShowDetails() string {
	if d == nil || d.Management.HealthShowDetails == "" {
		return DefaultHealthShowDetails
	}
	return d.Management.HealthShowDetails
}

// Container mount points inside the connector image (mirror the k8s layout so
// application.yml keystore/truststore/libs paths are identical everywhere).
const (
	DefaultStoresMountPath = "/app/external/classpath/truststores"
	DefaultLibsMountPath   = "/app/external/libs"

	// SecretsMountPath is where the credentials Secret is mounted, one file per
	// name, on every platform. The connector's configtree import reads exactly
	// this directory, so one value keeps the generated application.yml
	// platform-independent -- which it has to be, since `generate config` takes
	// no platform at all.
	//
	// It is deliberately NOT /run/secrets, the conventional place and where this
	// tool used to put it. On RHEL and OpenShift, CRI-O bind-mounts host
	// subscription data over /run/secrets in every container by default, which
	// silently shadows a kubelet volume mounted at the same path: `oc describe
	// pod` reports the mount, /proc/mounts inside the container shows CRI-O's
	// tmpfs instead, the directory holds only rhsm, and the connector starts
	// with every credential placeholder unresolved because the import is
	// optional. Nothing owns /app/external, so nothing can take it away, and
	// keeping docker and podman on the same path costs one flag each and leaves
	// one path to know rather than two.
	SecretsMountPath = "/app/external/var/secrets"

	// EncodedStoresMountPath is where docker mounts each created store
	// base64-encoded, as compose delivers it (a secret read from the
	// environment carries text only), for the container's startup script to
	// decode into DefaultStoresMountPath. It sits beside SecretsMountPath, not
	// in it: the configtree import would read every file there as a property.
	EncodedStoresMountPath = "/app/external/var/stores"
)

// BaseName returns the final element of a path, splitting on both '/' and '\'
// so a config authored on Windows resolves to the same name when the CLI runs on
// Linux. It is the single definition, used for the libs download filename, so
// a URL's last element is named the same way everywhere; separate copies once
// disagreed about backslashes.
func BaseName(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// LibsMount bind-mounts a host directory of IBM MQ jars into the container.
//
// Only the host side is configurable. The container side is fixed at
// DefaultLibsMountPath because the connector image launches with that directory
// literally on its classpath (-cp /app/external/libs), so mounting anywhere else
// puts the jars where the JVM never looks -- and kubernetes, which has no
// mount-path key at all, always used the fixed path anyway.
type LibsMount struct {
	Dir string `yaml:"dir"` // host dir (relative to env.yaml or absolute)
}

// ContainerResources is the resources: block of docker and podman: the
// module's memory and cpuset, and cpu, a CPU count such as 1.5, which the tool
// declares beside them and hands to the module's check as its optional key.
// Each set key is a limit in the compose file or a PodmanArgs= line in the
// unit; an unset one is left out.
type ContainerResources struct {
	envblock.Resources `yaml:",inline"`
	CPU                string `yaml:"cpu"`
}

// Docker is the parsed docker section of env.yaml: the module's keys (cli,
// compose, context, projectName, name, restart, imagePullPolicy, runAs,
// readOnlyRoot), its network and resources blocks, and the tool's own libs.
// Deploy runs the command line CommandLine builds, with compose appended.
//
// There is no secrets: or stores: block: credentials are derived from the
// config's own credential fields and delivered as compose secrets, and the
// selected tls stores are bind-mounted or carried as compose secrets, so there
// is nothing left to configure for either.
type Docker struct {
	envblock.Docker `yaml:",inline"`
	Network         envblock.Network   `yaml:"network"`
	Resources       ContainerResources `yaml:"resources"`
	Libs            *LibsMount         `yaml:"libs"`
}

// Podman is the parsed podman section of env.yaml: the module's keys (rootful,
// name, restart, imagePullPolicy, runAs, readOnlyRoot), its network and
// resources blocks, and the tool's own libs. generate renders a .container
// quadlet unit; deploy/remove install and tear that same unit down via
// systemctl. The program is always podman: the section has no client key.
type Podman struct {
	envblock.Podman `yaml:",inline"`
	Network         envblock.Network   `yaml:"network"`
	Resources       ContainerResources `yaml:"resources"`
	Libs            *LibsMount         `yaml:"libs"`
}

// Command is a command line as argv entries, each with the env.yaml key (or the
// flag) it came from: Keys[i] is where Argv[i] was written, which the command
// guard's messages name in place of an argv index. A flag given with no entry
// at all is the one exception: no argv, and the flag as the one key, so the
// guard's empty-command refusal names the flag (OverrideCommand).
type Command struct {
	Argv []string
	Keys []string
}

// String is the command line as one line, for a message or a test. It is never
// split again: the runner takes Argv.
func (c Command) String() string { return strings.Join(c.Argv, " ") }

// SectionCommand builds a section's command line from its client keys -- until
// the module's clients take those keys over (step 3 of the adoption round): each
// word of cli, then --kubeconfig with the context file and --context with the
// context, each when stated. section is the key prefix the entries are named by
// ("kubernetes", "docker"). Every value stays one argv entry, so a path holding
// a space is never torn apart (the guard then refuses it as one argument). A
// backslash in the file, as a Windows path writes it, becomes '/', which every
// CLI reads the same and the command guard accepts.
func SectionCommand(section, cli, contextFile, context string) Command {
	var c Command
	add := func(key string, args ...string) {
		for _, a := range args {
			c.Argv = append(c.Argv, a)
			c.Keys = append(c.Keys, key)
		}
	}
	add(section+".cli", strings.Fields(cli)...)
	if contextFile != "" {
		add(section+".contextFile", "--kubeconfig", strings.ReplaceAll(contextFile, `\`, "/"))
	}
	if context != "" {
		add(section+".context", "--context", context)
	}
	return c
}

// OverrideCommand is the value of a command-line flag that replaces a section's
// command line (status, logs and cli's --command): split on whitespace, every
// entry named by the flag. A value with no entry is no argv and the flag as the
// one key, so the guard says the flag is empty, not a cli key the platform may
// not have (podman has none).
func OverrideCommand(flag, line string) Command {
	var c Command
	for _, a := range strings.Fields(line) {
		c.Argv = append(c.Argv, a)
		c.Keys = append(c.Keys, flag)
	}
	if len(c.Argv) == 0 {
		c.Keys = []string{flag}
	}
	return c
}

// CommandLine is the docker command line: docker.cli (docker when unset), with
// --context when docker.context is stated. docker.compose takes effect with the
// module's client (step 3); until then the runner appends the compose
// subcommand to this line. Nil-safe.
func (d *Docker) CommandLine() Command {
	if d == nil {
		return SectionCommand("docker", DefaultDockerCommand, "", "")
	}
	return SectionCommand("docker", orDefault(d.CLI, DefaultDockerCommand), "", d.Context)
}

// CommandLine is the podman command line: always podman, which no key names, so
// its one entry is named by the section. Nil-safe.
func (p *Podman) CommandLine() Command {
	return Command{Argv: []string{DefaultPodmanCommand}, Keys: []string{"podman"}}
}

// orDefault returns v, or def when v is empty.
func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// PortText writes one network.ports entry the way the compose file and the
// quadlet unit publish it: host:container, a bare port N as N:N, with a bind
// address and a protocol when stated. An entry the module's check refuses is
// returned as written; validate has reported it before anything renders.
func PortText(s string) string {
	p, f := workload.ParsePort(s)
	if f != nil {
		return s
	}
	return p.String()
}

// applyDockerDefaults fills the keys the module's check expects stated:
// cli, name, projectName, runAs (a bare uid is turned into uid:0 first),
// imagePullPolicy and readOnlyRoot. restart keeps the tool's own default
// until the module's renderer writes the file (step 2 of the adoption round).
//
// ports is deliberately not defaulted: publishing a container port to the host
// is an exposure decision, and nothing the tool does needs one -- status execs
// into the container rather than reaching it over a published port. An omitted
// network.ports therefore publishes nothing, and the operator opts in by
// listing the ports they want.
func applyDockerDefaults(d *Docker) {
	if d.CLI == "" {
		d.CLI = DefaultDockerCommand
	}
	if d.Name == "" {
		d.Name = DefaultConnectorName
	}
	if d.ProjectName == "" {
		d.ProjectName = DefaultComposeProject
	}
	if d.Restart == "" {
		d.Restart = DefaultRestart
	}
	d.RunAs = NormalizeRunAs(d.RunAs)
	if d.ImagePullPolicy == "" {
		d.ImagePullPolicy = DefaultPullPolicy
	}
	if d.ReadOnlyRoot == nil {
		d.ReadOnlyRoot = boolPtr(true)
	}
}

// applyPodmanDefaults mirrors applyDockerDefaults (ports left unpublished
// included) for the keys podman has: name, restart (systemd's always), runAs,
// imagePullPolicy and readOnlyRoot. rootful stays false unless stated.
func applyPodmanDefaults(p *Podman) {
	if p.Name == "" {
		p.Name = DefaultConnectorName
	}
	if p.Restart == "" {
		p.Restart = DefaultPodmanRestart
	}
	p.RunAs = NormalizeRunAs(p.RunAs)
	if p.ImagePullPolicy == "" {
		p.ImagePullPolicy = DefaultPullPolicy
	}
	if p.ReadOnlyRoot == nil {
		p.ReadOnlyRoot = boolPtr(true)
	}
}

// boolPtr returns a pointer to a copy of b.
func boolPtr(b bool) *bool { return &b }
