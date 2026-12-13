package validate

import (
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/envblock"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// res is a docker or podman resources: block: memory, cpuset and cpu.
func res(memory, cpuset, cpu string) spec.ContainerResources {
	return spec.ContainerResources{Resources: envblock.Resources{Memory: memory, CPUSet: cpuset}, CPU: cpu}
}

// resourcesCtx is a docker or podman run that is otherwise clean, carrying r
// as its resources: block -- so any error it returns is the block's.
func resourcesCtx(platform string, r spec.ContainerResources) Context {
	ctx := Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK()}
	if platform == PlatformPodman {
		p := podmanOK()
		p.Resources = r
		ctx.Podman, ctx.CheckPodman = p, true
		return ctx
	}
	d := dockerOK()
	d.Resources = r
	ctx.Docker, ctx.CheckDocker = d, true
	return ctx
}

// TestContainerResourcesAccepted pins what docker and podman may carry: a
// decimal cpu count, a cpuset list of cores and ranges beside it, and a memory
// size in the engines' own grammar with its units in either case.
func TestContainerResourcesAccepted(t *testing.T) {
	for _, platform := range []string{PlatformDocker, PlatformPodman} {
		for _, r := range []spec.ContainerResources{
			{},
			res("1g", "0", "1"),
			res("512m", "0-1", "1.5"),
			res("6m", "0-3,5,7-9", "0.25"),
			res("8192K", "", ""),
			res("6291456b", "", ""),
			res("100G", "", ""),
			res("999999999999999999g", "", ""), // too large to multiply; far above the floor
		} {
			if errs, _ := Run(resourcesCtx(platform, r)); len(errs) != 0 {
				t.Errorf("%s resources %+v should pass, got %v", platform, r, errs)
			}
		}
	}
}

// TestContainerResourcesRejected covers every value refused, on both
// platforms: the grammar is the module's (Shared, the value not shown), the 6m
// floor the tool's own, after it. The newline cases would otherwise add a key
// to the compose file or a directive to the unit, and a ${...} is refused like
// any other character outside the grammar.
func TestContainerResourcesRejected(t *testing.T) {
	cases := []struct {
		name   string
		r      spec.ContainerResources
		shared bool
		want   []string
	}{
		{"cpu zero", res("", "", "0"), true, []string{"resources.cpu: is zero"}},
		{"cpu zero decimal", res("", "", "0.0"), true, []string{"resources.cpu: is zero"}},
		{"cpu millicpu", res("", "", "500m"), true, []string{"resources.cpu: must be a number of CPUs", "a Kubernetes quantity such as 500m is not taken here"}},
		{"cpu negative", res("", "", "-1"), true, []string{"resources.cpu: must be a number of CPUs"}},
		{"cpu leading zero", res("", "", "000002"), true, []string{"resources.cpu: must be a number of CPUs"}},
		{"cpu too many digits", res("", "", "1234567"), true, []string{"resources.cpu: must be a number of CPUs"}},
		{"cpu newline injection", res("", "", "1\nprivileged: true"), true, []string{"resources.cpu: must be a number of CPUs"}},
		{"cpu variable reference", res("", "", "${CPUS}"), true, []string{"resources.cpu: must be a number of CPUs"}},
		{"cpuset descending range", res("", "3-1", ""), true, []string{"resources.cpuset: must be a list of CPU numbers and ranges", "low to high"}},
		{"cpuset empty item", res("", "0,,1", ""), true, []string{"resources.cpuset: must be a list of CPU numbers"}},
		{"cpuset trailing comma", res("", "0,", ""), true, []string{"resources.cpuset: must be a list of CPU numbers"}},
		{"cpuset space", res("", "0, 1", ""), true, []string{"resources.cpuset: must be a list of CPU numbers"}},
		{"cpuset open range", res("", "0-", ""), true, []string{"resources.cpuset: must be a list of CPU numbers"}},
		{"cpuset too many digits", res("", "0-1234567", ""), true, []string{"resources.cpuset: must be a list of CPU numbers"}},
		{"cpuset newline injection", res("", "0\nprivileged: true", ""), true, []string{"resources.cpuset: must be a list of CPU numbers"}},
		{"cpuset variable reference", res("", "${SET}", ""), true, []string{"resources.cpuset: must be a list of CPU numbers"}},
		{"memory kubernetes quantity", res("1Gi", "", ""), true, []string{"resources.memory: must be a number with an optional unit b, k, m or g", "such as 512m or 8g"}},
		{"memory no digits", res("g", "", ""), true, []string{"resources.memory: must be a number with an optional unit"}},
		{"memory fraction", res("1.5g", "", ""), true, []string{"resources.memory: must be a number with an optional unit"}},
		{"memory too many digits", res("1234567890123456789", "", ""), true, []string{"resources.memory: must be a number with an optional unit"}},
		{"memory newline injection", res("1g\nprivileged: true", "", ""), true, []string{"resources.memory: must be a number with an optional unit"}},
		{"memory variable reference", res("${MEM}", "", ""), true, []string{"resources.memory: must be a number with an optional unit"}},
		{"memory below floor in m", res("5m", "", ""), false, []string{`resources.memory "5m" is below 6m`, "at least 6m"}},
		{"memory bare bytes", res("6291455", "", ""), true, []string{"resources.memory: has no unit"}},
		{"memory below floor in k", res("6143k", "", ""), false, []string{"is below 6m"}},
		{"memory bare zero", res("0", "", ""), true, []string{"resources.memory: has no unit"}},
	}
	for _, platform := range []string{PlatformDocker, PlatformPodman} {
		for _, c := range cases {
			errs, _ := Run(resourcesCtx(platform, c.r))
			if len(errs) != 1 {
				t.Errorf("%s %s: want exactly one error, got %v", platform, c.name, errs)
				continue
			}
			for _, w := range append([]string{"env.yaml: " + platform + ".resources."}, c.want...) {
				if !hasErr(errs, w) {
					t.Errorf("%s %s: want %q in %v", platform, c.name, w, errs)
				}
			}
			if errs[0].Shared != c.shared {
				t.Errorf("%s %s: Shared = %v, want %v", platform, c.name, errs[0].Shared, c.shared)
			}
		}
	}
}

// TestKubernetesResources pins the kubernetes resources: block: memory is the
// module's Kubernetes quantity and cpu the tool's key handed to the module's
// check, so both are refused there; cpuset is no kubernetes key (a pod spec
// has no field for it), which the strict decode refuses at load.
func TestKubernetesResources(t *testing.T) {
	run := func(memory, cpu string) []Issue {
		k := kubeOK()
		k.Resources.Memory, k.Resources.CPU = memory, cpu
		errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: k, CheckKubernetes: true})
		return errs
	}
	for _, c := range []struct{ memory, cpu, want string }{
		{"1g", "", "kubernetes.resources.memory: must be a number with an optional fraction"},
		{"512m", "", "kubernetes.resources.memory: is a milli, micro or nano quantity"},
		{"", "1.5x", "kubernetes.resources.cpu: must be a number with an optional fraction, then nothing or m"},
		{"", "0m", "kubernetes.resources.cpu: is zero"},
	} {
		if errs := run(c.memory, c.cpu); len(errs) != 1 || !errs[0].Shared || !hasErr(errs, c.want) {
			t.Errorf("memory %q cpu %q: want the module's one error %q, got %v", c.memory, c.cpu, c.want, errs)
		}
	}
	if errs := run("1Gi", "500m"); len(errs) != 0 {
		t.Errorf("Kubernetes quantities must pass, got %v", errs)
	}
}

// extraHostsCtx is a run of one platform that is otherwise clean, carrying
// hosts as its extraHosts: list.
func extraHostsCtx(platform string, hosts []spec.ExtraHost) Context {
	ctx := Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), ExtraHosts: hosts}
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

// TestExtraHostsAccepted covers what every platform takes: IPv4, IPv6, several
// names to one address, a single-label name, and an empty list. host-gateway
// is the docker and podman address.
func TestExtraHostsAccepted(t *testing.T) {
	both := []spec.ExtraHost{
		{IP: "10.0.0.5", Hostnames: []string{"mq1.internal", "mq1"}},
		{IP: "::1", Hostnames: []string{"loop6"}},
		{IP: "2001:db8::5", Hostnames: []string{"mq2.example.com"}},
	}
	for _, platform := range []string{PlatformKubernetes, PlatformDocker, PlatformPodman} {
		if errs, _ := Run(extraHostsCtx(platform, both)); len(errs) != 0 {
			t.Errorf("%s: addresses and names should pass, got %v", platform, errs)
		}
		if errs, _ := Run(extraHostsCtx(platform, []spec.ExtraHost{})); len(errs) != 0 {
			t.Errorf("%s: an empty list should pass, got %v", platform, errs)
		}
	}
	gw := []spec.ExtraHost{{IP: spec.HostGateway, Hostnames: []string{"host.docker.internal"}}}
	for _, platform := range []string{PlatformDocker, PlatformPodman} {
		if errs, _ := Run(extraHostsCtx(platform, gw)); len(errs) != 0 {
			t.Errorf("%s: host-gateway should pass, got %v", platform, errs)
		}
	}
}

// TestExtraHostsRejected covers every refusal, now the module's: each message
// names the entry and the part, shows no address or refused name, and says
// what to write instead; a name listed twice names the entry it repeats.
func TestExtraHostsRejected(t *testing.T) {
	long := strings.Repeat("a", 64)
	cases := []struct {
		name  string
		hosts []spec.ExtraHost
		want  []string
	}{
		{"missing ip", []spec.ExtraHost{{Hostnames: []string{"a"}}}, []string{"extraHosts[0].ip: is empty"}},
		{"bad ip", []spec.ExtraHost{{IP: "10.0.0.300", Hostnames: []string{"a"}}}, []string{"extraHosts[0].ip: is not an IPv4 or IPv6 address", "host-gateway"}},
		{"ip is a name", []spec.ExtraHost{{IP: "mq1.internal", Hostnames: []string{"a"}}}, []string{"is not an IPv4 or IPv6 address"}},
		{"ip newline injection", []spec.ExtraHost{{IP: "10.0.0.5\nprivileged: true", Hostnames: []string{"a"}}}, []string{"extraHosts[0].ip: is not an IPv4 or IPv6 address"}},
		{"ip zone", []spec.ExtraHost{{IP: "fe80::1%eth0", Hostnames: []string{"a"}}}, []string{"extraHosts[0].ip: carries a zone", "remove the zone"}},
		{"no hostnames", []spec.ExtraHost{{IP: "10.0.0.5"}}, []string{"extraHosts[0].hostnames: is empty"}},
		{"empty hostname", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{""}}}, []string{"extraHosts[0].hostnames[0]: must be a DNS-1123 host name"}},
		{"uppercase hostname", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{"MQ1"}}}, []string{"extraHosts[0].hostnames[0]: must be a DNS-1123 host name", "lower-case"}},
		{"underscore hostname", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{"mq_1"}}}, []string{"must be a DNS-1123 host name"}},
		{"hostname with colon", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{"a:b"}}}, []string{"must be a DNS-1123 host name"}},
		{"hostname newline injection", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{"a\nprivileged: true"}}}, []string{"hostnames[0]: must be a DNS-1123 host name"}},
		{"hostname label too long", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{long + ".internal"}}}, []string{"must be a DNS-1123 host name"}},
		{"hostname too long", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{strings.Repeat("a.", 127) + "a"}}}, []string{"must be a DNS-1123 host name"}},
		{"duplicate across entries", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{"mq1"}}, {IP: "10.0.0.6", Hostnames: []string{"mq1"}}}, []string{`extraHosts[1].hostnames[0] "mq1": is already listed at extraHosts[0].hostnames[0]`, "under one entry"}},
		{"duplicate within an entry", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{"mq1", "mq1"}}}, []string{`extraHosts[0].hostnames[1] "mq1": is already listed at extraHosts[0].hostnames[0]`}},
		{"a variable reference", []spec.ExtraHost{{IP: "${MQ_IP}", Hostnames: []string{"mq1"}}}, []string{"extraHosts[0].ip: is not an IPv4 or IPv6 address"}},
	}
	for _, platform := range []string{PlatformKubernetes, PlatformDocker, PlatformPodman} {
		for _, c := range cases {
			errs, _ := Run(extraHostsCtx(platform, c.hosts))
			for _, w := range c.want {
				if !hasErr(errs, w) {
					t.Errorf("%s %s: want %q in %v", platform, c.name, w, errs)
				}
			}
			if len(errs) != 1 || !errs[0].Shared {
				t.Errorf("%s %s: want exactly one Shared error, got %v", platform, c.name, errs)
			}
		}
	}
}

// TestExtraHostsHostGatewayOnKubernetesIsAValidateError pins the value only
// docker and podman resolve, on kubernetes: the module leaves the entry out of
// the pod (KubernetesEnv.Unwritten), which validate alone (Lint) reports as an
// error, one per entry, naming it; generate and deploy leave it out without a
// word.
func TestExtraHostsHostGatewayOnKubernetesIsAValidateError(t *testing.T) {
	hosts := []spec.ExtraHost{
		{IP: "10.0.0.5", Hostnames: []string{"mq1"}},
		{IP: spec.HostGateway, Hostnames: []string{"host.docker.internal"}},
	}
	ctx := extraHostsCtx(PlatformKubernetes, hosts)
	errs, warns := Run(ctx)
	if len(errs) != 0 || hasErr(warns, "extraHosts") {
		t.Errorf("outside validate host-gateway is left out without a word, got errs %v, warns %v", errs, warns)
	}
	ctx.Lint = true
	errs, _ = Run(ctx)
	if len(errs) != 1 || !errs[0].Shared || !hasErr(errs, `env.yaml: extraHosts[1].ip "host-gateway": has no form on Kubernetes`) || !hasErr(errs, "write the host's address") {
		t.Errorf("validate must report the one host-gateway entry, got %v", errs)
	}
	// On docker and podman the entry is written, under validate too.
	for _, platform := range []string{PlatformDocker, PlatformPodman} {
		c := extraHostsCtx(platform, hosts)
		c.Lint = true
		if errs, _ := Run(c); len(errs) != 0 {
			t.Errorf("%s: host-gateway is written, got %v", platform, errs)
		}
	}
}

// TestExtraHostsCheckedOnlyWhenAPlatformIsInPlay pins that a bare `generate
// config`, which enables no platform, does not lint a list it never renders.
func TestExtraHostsCheckedOnlyWhenAPlatformIsInPlay(t *testing.T) {
	ctx := extraHostsCtx(PlatformDocker, []spec.ExtraHost{{IP: "nope"}})
	ctx.Docker, ctx.CheckDocker = nil, false
	if errs, _ := Run(ctx); hasErr(errs, "extraHosts") {
		t.Errorf("no platform in play, so no extraHosts check: %v", errs)
	}
}
