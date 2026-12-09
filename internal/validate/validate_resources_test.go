package validate

import (
	"strings"
	"testing"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// resourcesCtx is a docker or podman run that is otherwise clean, carrying r
// as its resources: block -- so any error it returns is the block's.
func resourcesCtx(platform string, r spec.Resources) Context {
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
// decimal cpu quota, a cpuset list of cores and ranges, and a memory size in
// the engines' own grammar with its units in either case.
func TestContainerResourcesAccepted(t *testing.T) {
	for _, platform := range []string{PlatformDocker, PlatformPodman} {
		for _, r := range []spec.Resources{
			{},
			{CPU: "1", CPUSet: "0", Memory: "1g"},
			{CPU: "1.5", CPUSet: "0-1", Memory: "512m"},
			{CPU: "0.25", CPUSet: "0-3,5,7-9", Memory: "6m"},
			{CPU: "000002", Memory: "8192K"},
			{Memory: "6291456"},
			{Memory: "100G"},
			{Memory: "999999999999999999g"}, // too large to multiply; far above the floor
		} {
			if errs, _ := Run(resourcesCtx(platform, r)); len(errs) != 0 {
				t.Errorf("%s resources %+v should pass, got %v", platform, r, errs)
			}
		}
	}
}

// TestContainerResourcesRejected covers every value the gate refuses, on both
// platforms. Each message names the field path, quotes the value and says
// what to write instead, and the newline cases would otherwise add a key to
// the compose file or a directive to the unit.
func TestContainerResourcesRejected(t *testing.T) {
	cases := []struct {
		name string
		r    spec.Resources
		want []string
	}{
		{"cpu zero", spec.Resources{CPU: "0"}, []string{`resources.cpu "0" is zero`, "above 0"}},
		{"cpu zero decimal", spec.Resources{CPU: "0.0"}, []string{`resources.cpu "0.0" is zero`}},
		{"cpu millicpu", spec.Resources{CPU: "500m"}, []string{`resources.cpu "500m" is not a number of CPUs`, "not a Kubernetes quantity"}},
		{"cpu negative", spec.Resources{CPU: "-1"}, []string{`resources.cpu "-1" is not a number of CPUs`}},
		{"cpu too many digits", spec.Resources{CPU: "1234567"}, []string{"is not a number of CPUs"}},
		{"cpu newline injection", spec.Resources{CPU: "1\nprivileged: true"}, []string{`resources.cpu "1\nprivileged: true" is not a number of CPUs`}},
		{"cpu leftover variable", spec.Resources{CPU: "${CPUS}"}, []string{`resources.cpu "${CPUS}" still holds a ${...} reference`, ":default"}},
		{"cpuset descending range", spec.Resources{CPUSet: "3-1"}, []string{`resources.cpuset "3-1" is not a CPU list`, "low to high"}},
		{"cpuset empty item", spec.Resources{CPUSet: "0,,1"}, []string{"is not a CPU list"}},
		{"cpuset trailing comma", spec.Resources{CPUSet: "0,"}, []string{"is not a CPU list"}},
		{"cpuset space", spec.Resources{CPUSet: "0, 1"}, []string{"is not a CPU list"}},
		{"cpuset open range", spec.Resources{CPUSet: "0-"}, []string{"is not a CPU list"}},
		{"cpuset too many digits", spec.Resources{CPUSet: "0-1234567"}, []string{"is not a CPU list"}},
		{"cpuset newline injection", spec.Resources{CPUSet: "0\nprivileged: true"}, []string{`resources.cpuset "0\nprivileged: true" is not a CPU list`}},
		{"cpuset leftover variable", spec.Resources{CPUSet: "${SET}"}, []string{`resources.cpuset "${SET}" still holds a ${...} reference`}},
		{"memory kubernetes quantity", spec.Resources{Memory: "1Gi"}, []string{`resources.memory "1Gi" is not a container memory size`, "such as 512m or 1g"}},
		{"memory no digits", spec.Resources{Memory: "g"}, []string{"is not a container memory size"}},
		{"memory fraction", spec.Resources{Memory: "1.5g"}, []string{"is not a container memory size"}},
		{"memory too many digits", spec.Resources{Memory: "1234567890123456789"}, []string{"is not a container memory size"}},
		{"memory newline injection", spec.Resources{Memory: "1g\nprivileged: true"}, []string{`resources.memory "1g\nprivileged: true" is not a container memory size`}},
		{"memory leftover variable", spec.Resources{Memory: "${MEM}"}, []string{`resources.memory "${MEM}" still holds a ${...} reference`}},
		{"memory below floor in m", spec.Resources{Memory: "5m"}, []string{`resources.memory "5m" is below 6m`, "at least 6m"}},
		{"memory below floor in bytes", spec.Resources{Memory: "6291455"}, []string{"is below 6m"}},
		{"memory below floor in k", spec.Resources{Memory: "6143k"}, []string{"is below 6m"}},
		{"memory zero", spec.Resources{Memory: "0"}, []string{"is below 6m"}},
	}
	for _, platform := range []string{PlatformDocker, PlatformPodman} {
		for _, c := range cases {
			errs, _ := Run(resourcesCtx(platform, c.r))
			for _, w := range append([]string{platform + ".resources."}, c.want...) {
				if !hasErr(errs, w) {
					t.Errorf("%s %s: want %q in %v", platform, c.name, w, errs)
				}
			}
			if len(errs) != 1 {
				t.Errorf("%s %s: want exactly one error, got %v", platform, c.name, errs)
			}
		}
	}
}

// kubeResources is a kubernetes section that is otherwise clean, carrying r as
// its deployment resources.
func kubeResources(r spec.Resources) *spec.Kubernetes {
	dep := baseKubeDeploy()
	dep.Resources = r
	return &spec.Kubernetes{Deployment: dep, Command: spec.DefaultKubeCommand, Service: baseKubeService(), Secrets: credsCreated()}
}

// kubeResourcesErrs runs validate over kubeResources(r), returning the errors.
func kubeResourcesErrs(r spec.Resources) []Issue {
	errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: kubeResources(r), CheckKubernetes: true})
	return errs
}

// TestKubernetesResourcesRefuseCPUSet pins that cpuset is a docker and podman
// key: kubernetes has no field for it, so it is an error rather than ignored.
// The cpu and memory beside it keep their Kubernetes quantity grammar.
func TestKubernetesResourcesRefuseCPUSet(t *testing.T) {
	errs := kubeResourcesErrs(spec.Resources{CPU: "500m", CPUSet: "0-1", Memory: "1Gi"})
	if len(errs) != 1 || !hasErr(errs, `kubernetes.deployment.resources.cpuset "0-1" is not supported`) || !hasErr(errs, "Remove kubernetes.deployment.resources.cpuset") {
		t.Errorf("want one cpuset refusal, got %v", errs)
	}
	if errs := kubeResourcesErrs(spec.Resources{CPU: "1", Memory: "1Gi"}); len(errs) != 0 {
		t.Errorf("a kubernetes quantity without cpuset must pass, got %v", errs)
	}
}

// extraHostsCtx is a docker run (or a kubernetes one) that is otherwise clean,
// carrying hosts as its extra-hosts: list.
func extraHostsCtx(platform string, hosts []spec.ExtraHost) Context {
	ctx := Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), ExtraHosts: hosts}
	switch platform {
	case PlatformKubernetes:
		ctx.Kube = kubeResources(spec.Resources{})
		ctx.CheckKubernetes = true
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

// TestExtraHostsRejected covers every refusal. Each message names the entry,
// quotes the value and says what to write instead.
func TestExtraHostsRejected(t *testing.T) {
	long := strings.Repeat("a", 64)
	cases := []struct {
		name  string
		hosts []spec.ExtraHost
		want  []string
	}{
		{"missing ip", []spec.ExtraHost{{Hostnames: []string{"a"}}}, []string{"extra-hosts[0].ip is required"}},
		{"bad ip", []spec.ExtraHost{{IP: "10.0.0.300", Hostnames: []string{"a"}}}, []string{`extra-hosts[0].ip "10.0.0.300" is not an IP address`, "host-gateway"}},
		{"ip is a name", []spec.ExtraHost{{IP: "mq1.internal", Hostnames: []string{"a"}}}, []string{"is not an IP address"}},
		{"ip newline injection", []spec.ExtraHost{{IP: "10.0.0.5\nprivileged: true", Hostnames: []string{"a"}}}, []string{`extra-hosts[0].ip "10.0.0.5\nprivileged: true" is not an IP address`}},
		{"ip zone", []spec.ExtraHost{{IP: "fe80::1%eth0", Hostnames: []string{"a"}}}, []string{`extra-hosts[0].ip "fe80::1%eth0" carries a zone`, "remove the %eth0 suffix"}},
		{"no hostnames", []spec.ExtraHost{{IP: "10.0.0.5"}}, []string{`extra-hosts[0].hostnames is required`, `"10.0.0.5"`}},
		{"empty hostname", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{""}}}, []string{`extra-hosts[0].hostnames[0] "" is not a valid DNS-1123 hostname`}},
		{"uppercase hostname", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{"MQ1"}}}, []string{`extra-hosts[0].hostnames[0] "MQ1" is not a valid DNS-1123 hostname`, "lowercase"}},
		{"underscore hostname", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{"mq_1"}}}, []string{"is not a valid DNS-1123 hostname"}},
		{"hostname with colon", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{"a:b"}}}, []string{"is not a valid DNS-1123 hostname"}},
		{"hostname newline injection", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{"a\nprivileged: true"}}}, []string{`hostnames[0] "a\nprivileged: true" is not a valid DNS-1123 hostname`}},
		{"hostname label too long", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{long + ".internal"}}}, []string{"is not a valid DNS-1123 hostname"}},
		{"hostname too long", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{strings.Repeat("a.", 127) + "a"}}}, []string{"is not a valid DNS-1123 hostname"}},
		{"duplicate across entries", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{"mq1"}}, {IP: "10.0.0.6", Hostnames: []string{"mq1"}}}, []string{`extra-hosts[1].hostnames[0] "mq1" is already listed in extra-hosts[0].hostnames[0]`, "under one entry"}},
		{"duplicate within an entry", []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{"mq1", "mq1"}}}, []string{`extra-hosts[0].hostnames[1] "mq1" is already listed in extra-hosts[0].hostnames[0]`}},
	}
	for _, platform := range []string{PlatformKubernetes, PlatformDocker, PlatformPodman} {
		for _, c := range cases {
			errs, _ := Run(extraHostsCtx(platform, c.hosts))
			for _, w := range c.want {
				if !hasErr(errs, w) {
					t.Errorf("%s %s: want %q in %v", platform, c.name, w, errs)
				}
			}
			if len(errs) != 1 {
				t.Errorf("%s %s: want exactly one error, got %v", platform, c.name, errs)
			}
		}
	}
}

// TestExtraHostsHostGatewayWarnsOnKubernetes pins that the value only docker
// and podman resolve is a warning, one per entry, where a pod spec takes an
// address alone, and that the message says to give one.
func TestExtraHostsHostGatewayWarnsOnKubernetes(t *testing.T) {
	hosts := []spec.ExtraHost{
		{IP: "10.0.0.5", Hostnames: []string{"mq1"}},
		{IP: spec.HostGateway, Hostnames: []string{"host.docker.internal"}},
	}
	errs, warns := Run(extraHostsCtx(PlatformKubernetes, hosts))
	if len(errs) != 0 {
		t.Errorf("host-gateway must not be an error on kubernetes, got %v", errs)
	}
	if len(warns) != 1 || !hasErr(warns, `extra-hosts[1].ip "host-gateway" is left out of the kubernetes Deployment`) || !hasErr(warns, "Give the node's IP") {
		t.Errorf("want one host-gateway warning naming entry 1, got %v", warns)
	}
}

// TestExtraHostsCheckedOnlyWhenAPlatformIsInPlay pins that a bare `generate
// config`, which enables no platform, does not lint a list it never renders.
func TestExtraHostsCheckedOnlyWhenAPlatformIsInPlay(t *testing.T) {
	ctx := extraHostsCtx(PlatformDocker, []spec.ExtraHost{{IP: "nope"}})
	ctx.Docker, ctx.CheckDocker = nil, false
	if errs, _ := Run(ctx); hasErr(errs, "extra-hosts") {
		t.Errorf("no platform in play, so no extra-hosts check: %v", errs)
	}
}
