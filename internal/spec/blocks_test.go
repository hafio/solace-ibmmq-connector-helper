package spec

import (
	"reflect"
	"testing"

	"github.com/hafio/go-deploy-utility/envblock"
)

// TestDockerSet pins the docker set handed to the module's check: the
// top-level image, timezone and extraHosts, the section's keys with every
// default filled, its network and resources, and cpu only when stated. The
// defaults are filled on a copy: the section itself is not changed.
func TestDockerSet(t *testing.T) {
	hosts := []ExtraHost{{IP: "10.0.0.5", Hostnames: []string{"mq1"}}}
	d := &Docker{Network: envblock.Network{Ports: []string{"8090"}}}
	d.Resources.Memory = "1g"
	got := DockerSet(imageOf("", "team/connector", "1"), "UTC", hosts, d)
	want := envblock.DockerEnv{Image: imageOf("", "team/connector", "1").Image, Timezone: "UTC", ExtraHosts: hosts}
	want.Docker = envblock.Docker{CLI: DefaultDockerCommand, ProjectName: DefaultComposeProject, Name: DefaultConnectorName}
	want.Docker.Restart, want.Docker.ImagePullPolicy = DefaultRestart, DefaultPullPolicy
	want.Docker.RunAs, want.Docker.ReadOnlyRoot = DefaultRunAs, boolPtr(true)
	want.Network = envblock.Network{Ports: []string{"8090"}}
	want.Resources = envblock.Resources{Memory: "1g"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DockerSet() =\n%+v\nwant\n%+v", got, want)
	}
	if d.CLI != "" || d.Name != "" || d.RunAs != "" || d.ReadOnlyRoot != nil {
		t.Errorf("the section was changed: %+v", d.Docker)
	}

	d.Resources.CPU = "1.5"
	if cpu := DockerSet(nil, "", nil, d).CPU; cpu == nil || *cpu != "1.5" {
		t.Errorf("a stated cpu = %v, want 1.5", cpu)
	}
	if img := DockerSet(nil, "", nil, d).Image; img != (envblock.Image{}) {
		t.Errorf("a nil image = %+v, want the zero block", img)
	}
}

// TestPodmanSet pins the podman set the same way: podman's own defaults
// (systemd's always), cpu only when stated, the section unchanged.
func TestPodmanSet(t *testing.T) {
	p := &Podman{}
	p.Rootful = true
	got := PodmanSet(imageOf("", "team/connector", "1"), "UTC", nil, p)
	want := envblock.PodmanEnv{Image: imageOf("", "team/connector", "1").Image, Timezone: "UTC"}
	want.Podman = envblock.Podman{Rootful: true, Name: DefaultConnectorName, Restart: DefaultPodmanRestart}
	want.Podman.ImagePullPolicy, want.Podman.RunAs, want.Podman.ReadOnlyRoot = DefaultPullPolicy, DefaultRunAs, boolPtr(true)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("PodmanSet() =\n%+v\nwant\n%+v", got, want)
	}
	if p.Name != "" || p.RunAs != "" || p.ReadOnlyRoot != nil {
		t.Errorf("the section was changed: %+v", p.Podman)
	}
	p.Resources.CPU = "2"
	if cpu := PodmanSet(nil, "", nil, p).CPU; cpu == nil || *cpu != "2" {
		t.Errorf("a stated cpu = %v, want 2", cpu)
	}
}

// TestKubernetesSet pins the kubernetes set: the module's keys and blocks of
// the section with the shared defaults filled (cli, one replica, the default
// ids in each unset pair, readOnlyRootFilesystem, the Service type), cpu only
// when stated, and the section unchanged. The tool's own keys -- nodeSelector,
// tolerations, affinity, libs -- are not part of it.
func TestKubernetesSet(t *testing.T) {
	k := &Kubernetes{Kubernetes: envblock.Kubernetes{Name: "solmq", Namespace: "ns"}}
	k.Resources.Memory = "1Gi"
	k.Secrets.ImagePull.Existing = "regcred"
	k.Placement.Spread = SpreadRequired
	k.Placement.NodeSelector = map[string]string{"gpu": "true"}
	k.Service.Ports = []envblock.ServicePort{{Port: 8090}}
	got := KubernetesSet(imageOf("", "team/connector", "1"), "UTC", nil, k)
	one := 1
	want := envblock.KubernetesEnv{
		Image:             imageOf("", "team/connector", "1").Image,
		Timezone:          "UTC",
		Kubernetes:        envblock.Kubernetes{CLI: DefaultKubeCommand, Name: "solmq", Namespace: "ns"},
		Resources:         envblock.KubeResources{Memory: "1Gi"},
		Secrets:           envblock.Secrets{ImagePull: envblock.Existing{Existing: "regcred"}},
		SecurityContext:   envblock.SecurityContext{RunAsUser: DefaultRunAsUID, FSGroup: DefaultRunAsGID},
		ContainerSecurity: envblock.ContainerSecurity{RunAsUser: DefaultRunAsUID, RunAsGroup: DefaultRunAsGID},
		Placement:         envblock.Placement{Spread: SpreadRequired},
		Service:           envblock.Service{Type: DefaultServiceType, Ports: []envblock.ServicePort{{Port: 8090}}},
		Replicas:          &one,
	}
	want.ReadOnlyRootFilesystem = boolPtr(true)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("KubernetesSet() =\n%+v\nwant\n%+v", got, want)
	}
	if k.CLI != "" || k.Replicas != nil || k.SecurityContext != (envblock.SecurityContext{}) ||
		k.ContainerSecurity.ReadOnlyRootFilesystem != nil || k.Service.Type != "" {
		t.Errorf("the section was changed: %+v", k)
	}
	k.Resources.CPU = "500m"
	if cpu := KubernetesSet(nil, "", nil, k).CPU; cpu == nil || *cpu != "500m" {
		t.Errorf("a stated cpu = %v, want 500m", cpu)
	}
}
