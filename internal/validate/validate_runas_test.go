package validate

import (
	"testing"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// runAsCtx is a valid context for docker or podman with its runAs set.
func runAsCtx(section, runAs string) Context {
	c := Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK()}
	switch section {
	case PlatformDocker:
		d := dockerOK()
		d.RunAs = runAs
		c.Docker, c.CheckDocker = d, true
	case PlatformPodman:
		p := podmanOK()
		p.RunAs = runAs
		c.Podman, c.CheckPodman = p, true
	}
	return c
}

// TestRunAsCheckedOnEveryPlatform pins the runAs findings of docker and podman:
// the default, an unset value, a bare uid (uid:0 once ParseEnv has filled it
// in), the word default and an explicit non-root pair are quiet; a value
// outside the grammar is the module's error under the section's key; and uid 0
// warns that the connector runs as root -- which on docker and rootful podman,
// run without a user namespace, is root on the host as well.
func TestRunAsCheckedOnEveryPlatform(t *testing.T) {
	for _, section := range []string{PlatformDocker, PlatformPodman} {
		t.Run(section, func(t *testing.T) {
			for _, v := range []string{"", spec.DefaultRunAs, "1001", spec.RunAsDefault, "1001:1001"} {
				errs, warns := Run(runAsCtx(section, v))
				if hasErr(errs, "runAs") || hasErr(warns, "runAs") {
					t.Errorf("runAs %q should be quiet, got errors %v, warnings %v", v, errs, warns)
				}
			}
			errs, _ := Run(runAsCtx(section, "root"))
			want := "env.yaml: " + section + ".runAs: must be numeric uid:gid, for example 1000:0 (the value is not shown)"
			if len(errs) != 1 || !errs[0].Shared || !hasErr(errs, want) {
				t.Errorf("want the module's one error %q, got %v", want, errs)
			}
			for _, v := range []string{"0:0", "0"} {
				_, warns := Run(runAsCtx(section, v))
				if !hasErr(warns, section+`.runAs "0:0" runs the connector as root`) || !hasErr(warns, "so that is root on the host") {
					t.Errorf("uid 0 (%q) should warn, got %v", v, warns)
				}
			}
			// A value the module refused gets no warning of the tool's own.
			if _, warns := Run(runAsCtx(section, "0:x")); hasErr(warns, "runs the connector as root") {
				t.Errorf("a refused runAs must not also warn, got %v", warns)
			}
		})
	}
}

// TestKubernetesRunAsRootWarns pins the kubernetes half: the four ids are the
// module's keys, so a value outside their grammar is its error; a uid of 0 on
// either the pod or the container warns, naming the key, without the host
// note docker and podman carry.
func TestKubernetesRunAsRootWarns(t *testing.T) {
	run := func(edit func(*spec.Kubernetes)) ([]Issue, []Issue) {
		k := kubeOK()
		edit(k)
		return Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: k, CheckKubernetes: true})
	}
	for _, key := range []string{"kubernetes.securityContext.runAsUser", "kubernetes.containerSecurity.runAsUser"} {
		errs, warns := run(func(k *spec.Kubernetes) {
			if key == "kubernetes.securityContext.runAsUser" {
				k.SecurityContext.RunAsUser, k.SecurityContext.FSGroup = "0", "0"
			} else {
				k.ContainerSecurity.RunAsUser, k.ContainerSecurity.RunAsGroup = "0", "0"
			}
		})
		if len(errs) != 0 || !hasErr(warns, key+" 0 runs the connector as root") || hasErr(warns, "root on the host") {
			t.Errorf("%s 0: want one root warning, got errs %v, warns %v", key, errs, warns)
		}
	}
	errs, warns := run(func(k *spec.Kubernetes) { k.ContainerSecurity.RunAsUser, k.ContainerSecurity.RunAsGroup = "root", "0" })
	if len(errs) != 1 || !errs[0].Shared || !hasErr(errs, "kubernetes.containerSecurity.runAsUser: must be a plain decimal number") || hasErr(warns, "runs the connector as root") {
		t.Errorf("want the module's one id error and no warning, got errs %v, warns %v", errs, warns)
	}
	if errs, warns := run(func(*spec.Kubernetes) {}); len(errs) != 0 || hasErr(warns, "runs the connector as root") {
		t.Errorf("the default ids are quiet, got errs %v, warns %v", errs, warns)
	}
}

// TestPodmanRunAsBeyondTheSubuidRangeWarns pins the podman-only validate
// warning: rootless podman maps container ids 1..65536 into a stock
// 65536-wide subordinate range, so an id past 65536 is unmapped and the unit
// would not start. 65536 itself still fits, the gid counts as well as the uid,
// docker, which maps no ids, stays quiet -- and generate and deploy (no Lint)
// stay quiet too, deploy checking the host's real ranges.
func TestPodmanRunAsBeyondTheSubuidRangeWarns(t *testing.T) {
	for _, c := range []struct {
		section, runAs string
		lint, warns    bool
	}{
		{PlatformPodman, "65536:65536", true, false},
		{PlatformPodman, "65537", true, true},
		{PlatformPodman, "1000:70000", true, true},
		{PlatformPodman, spec.RunAsDefault, true, false},
		{PlatformPodman, "65537", false, false},
		{PlatformPodman, "x:70000", true, false},
		{PlatformDocker, "70000:70000", true, false},
	} {
		ctx := runAsCtx(c.section, c.runAs)
		ctx.Lint = c.lint
		_, warns := Run(ctx)
		if got := hasErr(warns, "names an id above 65536"); got != c.warns {
			t.Errorf("%s runAs %q (lint %v): subuid warning = %v, want %v (%v)", c.section, c.runAs, c.lint, got, c.warns, warns)
		}
	}
}
