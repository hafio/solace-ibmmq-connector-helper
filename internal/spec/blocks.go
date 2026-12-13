package spec

import "github.com/hafio/go-deploy-utility/envblock"

// The module's sets: the shared blocks of one platform, as the module checks
// them (envblock.DockerEnv, PodmanEnv, KubernetesEnv). Each builder fills the
// defaults the module's check expects stated on a copy of the section, the
// same defaults ParseEnv fills, so a section built in code checks the same as
// one parsed from env.yaml, and the section itself is never changed. The
// optional cpu key is passed only when it is stated.

// DockerSet is the docker set of the top-level image, timezone and extraHosts
// and the docker section d.
func DockerSet(img *Image, tz string, hosts []ExtraHost, d *Docker) envblock.DockerEnv {
	c := *d
	applyDockerDefaults(&c)
	return envblock.DockerEnv{
		Image:      img.block(),
		Timezone:   tz,
		ExtraHosts: hosts,
		Docker:     c.Docker,
		Network:    c.Network,
		Resources:  c.Resources.Resources,
		CPU:        stated(c.Resources.CPU),
	}
}

// PodmanSet is the podman set of the top-level image, timezone and extraHosts
// and the podman section p.
func PodmanSet(img *Image, tz string, hosts []ExtraHost, p *Podman) envblock.PodmanEnv {
	c := *p
	applyPodmanDefaults(&c)
	return envblock.PodmanEnv{
		Image:      img.block(),
		Timezone:   tz,
		ExtraHosts: hosts,
		Podman:     c.Podman,
		Network:    c.Network,
		Resources:  c.Resources.Resources,
		CPU:        stated(c.Resources.CPU),
	}
}

// KubernetesSet is the kubernetes set of the top-level image, timezone and
// extraHosts and the kubernetes section k.
func KubernetesSet(img *Image, tz string, hosts []ExtraHost, k *Kubernetes) envblock.KubernetesEnv {
	c := *k
	fillKubeShared(&c)
	return envblock.KubernetesEnv{
		Image:                  img.block(),
		Timezone:               tz,
		ExtraHosts:             hosts,
		Kubernetes:             c.Kubernetes,
		Resources:              c.Resources.KubeResources,
		Secrets:                c.Secrets,
		SecurityContext:        c.SecurityContext,
		ContainerSecurity:      c.ContainerSecurity.ContainerSecurity,
		Placement:              c.Placement.Placement,
		Service:                c.Service,
		Replicas:               c.Replicas,
		CPU:                    stated(c.Resources.CPU),
		ReadOnlyRootFilesystem: c.ContainerSecurity.ReadOnlyRootFilesystem,
	}
}

// stated returns a pointer to a copy of v, or nil when v is empty: the module
// reads a nil optional key as not stated.
func stated(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}
