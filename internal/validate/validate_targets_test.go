package validate

import (
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/envblock"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// platformCtx is a run of one platform that passes every check.
func platformCtx(platform string) Context {
	ctx := Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK()}
	switch platform {
	case PlatformKubernetes:
		ctx.Kube, ctx.CheckKubernetes = kubeOK(), true
	case PlatformPodman:
		ctx.Podman, ctx.CheckPodman = podmanOK(), true
	default:
		ctx.Docker, ctx.CheckDocker = dockerOK(), true
	}
	return ctx
}

// TestMovedKeysReportedByTheModule pins every key whose grammar moved from the
// tool to the module's check: a bad value is reported once, by the module,
// under the key's full path, marked Shared and with the value not shown, and
// the tool's former message for the key is gone.
func TestMovedKeysReportedByTheModule(t *testing.T) {
	d, p, k := PlatformDocker, PlatformPodman, PlatformKubernetes
	for _, c := range []struct {
		key, platform string
		set           func(*Context)
		want, old     string
	}{
		{"docker.cli", d, func(c *Context) { c.Docker.CLI = "lima" }, "docker.cli: must be empty or docker", "docker.command"},
		{"docker.compose", d, func(c *Context) { c.Docker.Compose = "v1" }, "docker.compose: must be empty, plugin or standalone", ""},
		{"docker.context", d, func(c *Context) { c.Docker.Context = "-x" }, "docker.context: starts with '-'", `docker.context = "`},
		{"docker.projectName", d, func(c *Context) { c.Docker.ProjectName = "Bad" }, "docker.projectName: is not a compose project name", "docker.project-name"},
		{"docker.name", d, func(c *Context) { c.Docker.Name = "Bad_Name" }, "docker.name: must be a DNS label", "is not a valid DNS-1123 label"},
		{"docker.restart", d, func(c *Context) { c.Docker.Restart = "sometimes" }, "docker.restart: is not a compose restart word", "is not a compose restart policy"},
		{"docker.imagePullPolicy", d, func(c *Context) { c.Docker.ImagePullPolicy = "newer" }, "docker.imagePullPolicy: is not a compose pull policy", ""},
		{"docker.runAs", d, func(c *Context) { c.Docker.RunAs = "root" }, "docker.runAs: must be numeric uid:gid", "docker.run-as"},
		{"docker.network.mode", d, func(c *Context) { c.Docker.Network.Mode = "pasta" }, "docker.network.mode: is not a compose network word", ""},
		{"docker.network.ports[0]", d, func(c *Context) { c.Docker.Network.Ports = []string{"0:8090"} }, `docker.network.ports[0] "0": is outside 1 to 65535`, "host port 0 must be 1-65535"},
		{"docker.resources.memory", d, func(c *Context) { c.Docker.Resources.Memory = "1Gi" }, "docker.resources.memory: must be a number with an optional unit", "is not a container memory size"},
		{"docker.resources.cpu", d, func(c *Context) { c.Docker.Resources.CPU = "500m" }, "docker.resources.cpu: must be a number of CPUs", "is not a number of CPUs"},
		{"docker.resources.cpuset", d, func(c *Context) { c.Docker.Resources.CPUSet = "3-1" }, "docker.resources.cpuset: must be a list of CPU numbers", "is not a CPU list"},
		{"podman.name", p, func(c *Context) { c.Podman.Name = "Bad_Name" }, "podman.name: must be a DNS label", "is not a valid DNS-1123 label"},
		{"podman.restart", p, func(c *Context) { c.Podman.Restart = "unless-stopped" }, "podman.restart: is not a quadlet restart word", "is docker's word"},
		{"podman.imagePullPolicy", p, func(c *Context) { c.Podman.ImagePullPolicy = "daily" }, "podman.imagePullPolicy: is not a quadlet pull policy", ""},
		{"podman.runAs", p, func(c *Context) { c.Podman.RunAs = "root" }, "podman.runAs: must be numeric uid:gid", "podman.run-as"},
		{"podman.network.mode", p, func(c *Context) { c.Podman.Network.Mode = "nat" }, "podman.network.mode: is not a quadlet network word", ""},
		{"podman.network.ports[0]", p, func(c *Context) { c.Podman.Network.Ports = []string{"8090:70000"} }, `podman.network.ports[0] "70000": is outside 1 to 65535`, "container port 70000 must be 1-65535"},
		{"podman.resources.memory", p, func(c *Context) { c.Podman.Resources.Memory = "1Gi" }, "podman.resources.memory: must be a number with an optional unit", "is not a container memory size"},
		{"podman.resources.cpu", p, func(c *Context) { c.Podman.Resources.CPU = "0" }, "podman.resources.cpu: is zero", "is zero: write a number above 0"},
		{"podman.resources.cpuset", p, func(c *Context) { c.Podman.Resources.CPUSet = "0,,1" }, "podman.resources.cpuset: must be a list of CPU numbers", "is not a CPU list"},
		{"kubernetes.cli", k, func(c *Context) { c.Kube.CLI = "lima" }, "kubernetes.cli: must be empty, kubectl or oc", "kubernetes.command"},
		{"kubernetes.contextFile", k, func(c *Context) { c.Kube.ContextFile = "./$(id)/kc" }, "kubernetes.contextFile contains a character from the unsafe set", `kubernetes.contextFile = "`},
		{"kubernetes.context", k, func(c *Context) { c.Kube.Context = "prod x" }, "kubernetes.context: is not a context name", `kubernetes.context = "`},
		{"kubernetes.name", k, func(c *Context) { c.Kube.Name = "Bad_Name" }, "kubernetes.name: must be a DNS label", "deployment.name"},
		{"kubernetes.namespace", k, func(c *Context) { c.Kube.Namespace = "Bad_NS" }, "kubernetes.namespace: must be a DNS label", "deployment.namespace"},
		{"kubernetes.imagePullPolicy", k, func(c *Context) { c.Kube.ImagePullPolicy = "missing" }, "kubernetes.imagePullPolicy: is not a Kubernetes pull policy", ""},
		{"kubernetes.replicas", k, func(c *Context) { zero := 0; c.Kube.Replicas = &zero }, `kubernetes.replicas "0": must be 1 or more`, "requires replicas"},
		{"kubernetes.resources.memory", k, func(c *Context) { c.Kube.Resources.Memory = "1g" }, "kubernetes.resources.memory: must be a number with an optional fraction", "is not a Kubernetes quantity"},
		{"kubernetes.resources.cpu", k, func(c *Context) { c.Kube.Resources.CPU = "1.5x" }, "kubernetes.resources.cpu: must be a number with an optional fraction", "is not a Kubernetes quantity"},
		{"kubernetes.secrets.credentials.existing", k, func(c *Context) { c.Kube.Secrets.Credentials.Existing = "my creds" }, "kubernetes.secrets.credentials.existing: must be at most 253 letters", "is not a valid DNS-1123 label"},
		{"kubernetes.secrets.imagePull.existing", k, func(c *Context) { c.Kube.Secrets.ImagePull.Existing = "my creds" }, "kubernetes.secrets.imagePull.existing: must be at most 253 letters", "is not a valid DNS-1123 label"},
		{"kubernetes.securityContext.runAsUser", k, func(c *Context) { c.Kube.SecurityContext.RunAsUser, c.Kube.SecurityContext.FSGroup = "root", "0" }, "kubernetes.securityContext.runAsUser: must be a plain decimal number", ""},
		{"kubernetes.securityContext.fsGroup", k, func(c *Context) { c.Kube.SecurityContext.RunAsUser, c.Kube.SecurityContext.FSGroup = "1000", "x" }, "kubernetes.securityContext.fsGroup: must be a plain decimal number", ""},
		{"kubernetes.containerSecurity.runAsUser", k, func(c *Context) { c.Kube.ContainerSecurity.RunAsGroup = "1000" }, "kubernetes.containerSecurity.runAsUser: is not stated while kubernetes.containerSecurity.runAsGroup is", ""},
		{"kubernetes.containerSecurity.runAsGroup", k, func(c *Context) {
			c.Kube.ContainerSecurity.RunAsUser, c.Kube.ContainerSecurity.RunAsGroup = "1000", "-1"
		}, "kubernetes.containerSecurity.runAsGroup: must be a plain decimal number", ""},
		{"kubernetes.placement.spread", k, func(c *Context) { c.Kube.Placement.Spread = "always" }, "kubernetes.placement.spread: is not one of none, preferred or required", "kubernetes.deployment.spread"},
		{"kubernetes.service.type", k, func(c *Context) { c.Kube.Service.Type = "ExternalName" }, `kubernetes.service.type "ExternalName": is refused`, ""},
		{"kubernetes.service.ports[0].port", k, func(c *Context) { c.Kube.Service.Ports = []envblock.ServicePort{{Port: 70000}} }, `kubernetes.service.ports[0].port "70000": is outside 1 to 65535`, "must be 1-65535"},
		{"kubernetes.libs.download.image.name", k, func(c *Context) {
			c.Kube.Libs = &spec.Libs{Download: &spec.LibsDownload{URLs: []string{"https://x/a.jar"}, Image: envblock.ImageRef{Name: "Busybox", Tag: "1"}}}
		}, "kubernetes.libs.download.image.name: the repository must be", "contains an unsafe character"},
		{"image.registry", d, func(c *Context) { c.Image.Registry = "reg istry" }, "image.registry: the registry must be a host name", "contains an unsafe character"},
		{"image.name", d, func(c *Context) { c.Image.Name = "Solace/Connector" }, "image.name: the repository must be", "image.name is required"},
		{"image.tag", k, func(c *Context) { c.Image.Tag = "" }, "image.tag: needs a tag or a sha256 digest", "image.tag is required"},
		{"image.userEnv", p, func(c *Context) { c.Image.UserEnv = "${USER}" }, "image.userEnv holds a variable reference, not a name", ""},
		{"timezone", d, func(c *Context) { c.Timezone = "Mars/Base 1" }, "timezone: must be an IANA time zone name", "contains an unsafe character"},
		{"extraHosts[0].ip", p, func(c *Context) { c.ExtraHosts = []spec.ExtraHost{{IP: "nope", Hostnames: []string{"mq1"}}} }, "extraHosts[0].ip: is not an IPv4 or IPv6 address", "extra-hosts"},
		{"extraHosts[0].hostnames[0]", k, func(c *Context) { c.ExtraHosts = []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{"MQ1"}}} }, "extraHosts[0].hostnames[0]: must be a DNS-1123 host name", "is not a valid DNS-1123 hostname"},
	} {
		t.Run(c.key, func(t *testing.T) {
			ctx := platformCtx(c.platform)
			c.set(&ctx)
			errs, _ := Run(ctx)
			if len(errs) != 1 || !errs[0].Shared || errs[0].File != fileEnv {
				t.Fatalf("want exactly one Shared error in %s, got %v", fileEnv, errs)
			}
			if !strings.HasPrefix(errs[0].Msg, c.key) || !hasErr(errs, c.want) {
				t.Errorf("want the module's message %q under %s, got %v", c.want, c.key, errs)
			}
			if c.old != "" && hasErr(errs, c.old) {
				t.Errorf("the tool's former message %q must be gone, got %v", c.old, errs)
			}
		})
	}
}

// TestSharedProblemsFirstAndOnce pins the order and the count: the module's
// problems come before every rule of the tool's own (the one rule here comes
// last and is not Shared), and a problem of a block
// every platform shares (the image, the timezone, extraHosts) is reported
// once however many platforms the run checks.
func TestSharedProblemsFirstAndOnce(t *testing.T) {
	d := dockerOK()
	d.Resources.Memory = "5m"  // the module's floor, a shared problem like the rest
	d.Libs = &spec.LibsMount{} // the tool's own rule: libs.dir is required
	img := imageOK()
	img.Tag = ""
	ctx := Context{
		Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: img, Timezone: "A B",
		ExtraHosts: []spec.ExtraHost{{IP: "nope", Hostnames: []string{"mq1"}}},
		Kube:       kubeOK(), CheckKubernetes: true,
		Docker: d, CheckDocker: true,
		Podman: podmanOK(), CheckPodman: true,
	}
	errs, _ := Run(ctx)
	count := map[string]int{}
	for _, e := range errs {
		for _, key := range []string{"image.tag:", "timezone:", "extraHosts[0].ip:"} {
			if strings.HasPrefix(e.Msg, key) {
				count[key]++
			}
		}
	}
	for _, key := range []string{"image.tag:", "timezone:", "extraHosts[0].ip:"} {
		if count[key] != 1 {
			t.Errorf("%s reported %d times, want once: %v", key, count[key], errs)
		}
	}
	if len(errs) != 5 {
		t.Fatalf("want the three shared problems, the memory floor and the libs.dir rule, got %v", errs)
	}
	for i, e := range errs[:4] {
		if !e.Shared {
			t.Errorf("errs[%d] = %v: the module's problems come first", i, e)
		}
	}
	if last := errs[4]; last.Shared || !strings.Contains(last.Msg, "docker.libs.dir is required when libs is set") {
		t.Errorf("the tool's own rule comes last and is not shared, got %v", last)
	}
	n := 0
	for _, e := range errs {
		if strings.Contains(e.Msg, "docker.resources.memory: is below 6m") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the memory floor reported %d times, want once: %v", n, errs)
	}
}

// TestToolRuleQuietOnARefusedKey pins that a rule of the tool's own stays
// quiet on a key the module refused: the key already has its problem, and its
// value may not even parse. Each case is a value the tool's rule would also
// trip on, were the module's refusal not read first.
func TestToolRuleQuietOnARefusedKey(t *testing.T) {
	for _, c := range []struct {
		name, platform string
		set            func(*Context)
		quiet          string
	}{
		{"derived names", PlatformKubernetes, func(c *Context) { c.Kube.Name = strings.Repeat("A", 60) }, "is too long"},
		{"command guard on docker.cli", PlatformDocker, func(c *Context) { c.Docker.CLI = "docker;id" }, `docker.cli = "`},
		{"command guard on docker.context", PlatformDocker, func(c *Context) { c.Docker.Context = "a\x01b" }, `docker.context = "`},
		{"command guard on kubernetes.context", PlatformKubernetes, func(c *Context) { c.Kube.Context = "a;b" }, `kubernetes.context = "`},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := platformCtx(c.platform)
			c.set(&ctx)
			errs, warns := Run(ctx)
			if len(errs) != 1 || !errs[0].Shared {
				t.Fatalf("want the module's one error, got %v", errs)
			}
			if hasErr(errs, c.quiet) || hasErr(warns, c.quiet) {
				t.Errorf("the tool's rule %q must stay quiet, got errs %v, warns %v", c.quiet, errs, warns)
			}
		})
	}
}
