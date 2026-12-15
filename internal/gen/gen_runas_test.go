package gen

import (
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/containerart/artifacttest"
	"github.com/hafio/go-deploy-utility/podman"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/certfixture"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// quadletFloor is the podman release a unit without extra hosts is held to:
// Pull=, which every unit writes (imagePullPolicy defaults to missing), is its
// newest key, at 4.6. A unit with extraHosts writes AddHost=, which needs the
// module's podman.Floor, and validate and deploy hold the host to that floor
// then.
const quadletFloor = "4.6"

// shape is one rendered compose file or quadlet unit: its name for failure
// messages, the instance it renders, the network mode it states ("" for the
// default), the podman release a unit's keys are held to, and the text.
type shape struct {
	name, instance, network, floor, out string
}

// renderEngines renders the compose file of the docker request and the quadlet
// unit of the podman one, and fails the test on any error.
func renderEngines(t *testing.T, what string, dockerReq, podmanReq Request, res Resolver) (compose, unit string) {
	t.Helper()
	dp, errs, _ := GenerateDocker(dockerReq, res)
	if len(errs) > 0 {
		t.Fatalf("docker %s: %v", what, errs)
	}
	pp, errs, _ := GeneratePodman(podmanReq, res)
	if len(errs) > 0 {
		t.Fatalf("podman %s: %v", what, errs)
	}
	return dp.Compose, pp.Unit.Content
}

// renderAll renders the kubernetes manifests, the compose file and the quadlet
// unit for one connector with the given identity (empty: none written) under
// every platform section, and fails the test on any error: docker.runAs and
// podman.runAs as written, and on kubernetes the pod's securityContext pair
// and the containerSecurity pair it names -- a bare uid with gid 0, the word
// default on both ids.
func renderAll(t *testing.T, runAs string) map[string]string {
	t.Helper()
	line, kubeIDs := "", ""
	if runAs != "" {
		line = "  runAs: \"" + runAs + "\"\n"
		uid, gid, ok := strings.Cut(runAs, ":")
		if !ok {
			gid = spec.DefaultRunAsGID
			if uid == spec.RunAsDefault {
				gid = uid
			}
		}
		kubeIDs = "  securityContext:\n    runAsUser: \"" + uid + "\"\n    fsGroup: \"" + gid + "\"\n" +
			"  containerSecurity:\n    runAsUser: \"" + uid + "\"\n    runAsGroup: \"" + gid + "\"\n"
	}
	const base = "image:\n  name: img\n  tag: v1\n"
	kube := "kubernetes:\n  cli: kubectl\n  name: solmq\n  namespace: ns\n" + kubeIDs +
		"  secrets:\n    credentials:\n      existing: their-creds\n" +
		"  libs:\n    download:\n      urls:\n        - https://repo1.maven.org/maven2/a/b/1/b-1.jar\n      pvc: libs\n"
	dockerSection := "docker:\n  cli: docker\n  name: solmq\n" + line
	podmanSection := "podman:\n  name: solmq\n" + line
	res := Resolver{Rand: fixedStatusRand, Env: func(string) (string, bool) { return "v", true }}
	req := func(env string) Request {
		return Request{Env: &File{Name: "env.yaml", Data: []byte(env)}, Workflows: synthWorkflowFiles(1)}
	}
	k8s, errs, _ := GenerateKubernetes(req(base+kube), res, KubeOpts{})
	if len(errs) > 0 {
		t.Fatalf("kubernetes runAs %q: %v", runAs, errs)
	}
	compose, unit := renderEngines(t, "runAs "+runAs, req(base+dockerSection), req(base+podmanSection), res)
	return map[string]string{"kubernetes": k8s, "docker": compose, "podman": unit}
}

// renderShapes renders the compose file and the quadlet unit for every shape
// the generators vary: each runAs value; one connector with every optional
// block set -- timezone, javaOptions, syslog and a created store -- so a line
// written behind a conditional is held to the same checks as the rest; each
// network mode that is not the default; and extra hosts, whose AddHost= lines
// hold the unit to podman.Floor rather than quadletFloor.
func renderShapes(t *testing.T) (composes, units []shape) {
	t.Helper()
	add := func(name, instance, network, floor, compose, unit string) {
		composes = append(composes, shape{name: "docker " + name, instance: instance, network: network, out: compose})
		units = append(units, shape{name: "podman " + name, instance: instance, network: network, floor: floor, out: unit})
	}
	for _, runAs := range []string{"", "1234:5678", "0", spec.RunAsDefault} {
		out := renderAll(t, runAs)
		add("runAs "+runAs, "solmq", "", quadletFloor, out["docker"], out["podman"])
	}

	ca := certfixture.CA(t, "Root")
	res := Resolver{Env: storeEnv, Rand: fixedStatusRand, ReadFile: storeFiles(map[string][]byte{"./ca.pem": certfixture.PEM(ca)})}
	const extras = "timezone: UTC\njavaOptions:\n  tool: -Xms512m\n  jdk: -Dregion=apac\nlogging:\n  syslog:\n    host: syslog.corp\n    port: 514\n"
	compose, unit := renderEngines(t, "with every optional block",
		createdEnv(extras+"docker:\n  cli: docker\n  name: c\n"), createdEnv(extras+"podman:\n  name: c\n"), res)
	add("with every optional block", "c", "", quadletFloor, compose, unit)

	const base = "image:\n  name: img\n  tag: v1\n"
	plain := Resolver{Rand: fixedStatusRand, Env: func(string) (string, bool) { return "v", true }}
	req := func(env string) Request {
		return Request{Env: &File{Name: "env.yaml", Data: []byte(env)}, Workflows: synthWorkflowFiles(1)}
	}
	for _, mode := range []string{"host", "none"} {
		network := "  network:\n    mode: " + mode + "\n"
		compose, unit := renderEngines(t, "network "+mode,
			req(base+"docker:\n  cli: docker\n  name: solmq\n"+network), req(base+"podman:\n  name: solmq\n"+network), plain)
		add("network "+mode, "solmq", mode, quadletFloor, compose, unit)
	}

	const hosts = "extraHosts:\n- ip: 10.0.0.5\n  hostnames:\n  - mq1.internal\n"
	compose, unit = renderEngines(t, "with extra hosts",
		req(base+hosts+"docker:\n  cli: docker\n  name: solmq\n"), req(base+hosts+"podman:\n  name: solmq\n"), plain)
	add("with extra hosts", "solmq", "", podman.Floor, compose, unit)
	return composes, units
}

// TestArtifactsStateTheirPosture pins what every artifact says about the
// container's identity and privileges, for the default (no identity written),
// an explicit id, uid 0 and the word default. The posture -- no privilege
// escalation or new privileges, every capability dropped, not privileged, the
// runtime's seccomp profile -- holds whatever the identity, and on every
// other shape the generators vary; the ids follow it, default writes none, and
// only a non-root uid asks the kubelet for runAsNonRoot. The kubernetes
// libs-download init container carries the same container posture.
func TestArtifactsStateTheirPosture(t *testing.T) {
	for _, c := range []struct {
		runAs                 string
		kube, docker, podman  []string
		noKube, noDock, noPod []string
	}{
		{"", []string{"runAsUser: 1000\n", "runAsGroup: 0\n", "fsGroup: 0\n", "runAsNonRoot: true\n"}, []string{`user: "1000:0"`}, []string{"User=1000\nGroup=0\n"}, nil, nil, nil},
		{"1234:5678", []string{"runAsUser: 1234\n", "runAsGroup: 5678\n", "fsGroup: 5678\n", "runAsNonRoot: true\n"}, []string{`user: "1234:5678"`}, []string{"User=1234\nGroup=5678\n"}, nil, nil, nil},
		{"0", []string{"runAsUser: 0\n", "runAsGroup: 0\n", "fsGroup: 0\n"}, []string{`user: "0:0"`}, []string{"User=0\nGroup=0\n"}, []string{"runAsNonRoot"}, nil, nil},
		// The compose service's own user: key sits at four spaces; the inlined
		// application.yml carries user: keys of its own, deeper in.
		{spec.RunAsDefault, nil, nil, nil, []string{"runAsUser", "runAsGroup", "fsGroup", "runAsNonRoot"}, []string{"\n    user: "}, []string{"User=", "Group="}},
	} {
		t.Run("runAs "+c.runAs, func(t *testing.T) {
			out := renderAll(t, c.runAs)
			// The posture of each artifact is the shared block, held to it by
			// the shared check; the identity lines stay local.
			artifacttest.AssertComposePosture(t, "docker runAs "+c.runAs, out["docker"])
			artifacttest.AssertQuadletPosture(t, "podman runAs "+c.runAs, out["podman"])
			artifacttest.AssertKubernetesPosture(t, "kubernetes runAs "+c.runAs, out["kubernetes"])
			for platform, want := range map[string][]string{"kubernetes": c.kube, "docker": c.docker, "podman": c.podman} {
				for _, w := range want {
					if !strings.Contains(out[platform], w) {
						t.Errorf("%s artifact missing %q:\n%s", platform, w, out[platform])
					}
				}
			}
			for platform, no := range map[string][]string{"kubernetes": c.noKube, "docker": c.noDock, "podman": c.noPod} {
				for _, n := range no {
					if strings.Contains(out[platform], n) {
						t.Errorf("%s artifact must not carry %q for runAs %q:\n%s", platform, n, c.runAs, out[platform])
					}
				}
			}
			// The init container gets the container posture too: two
			// container securityContexts, one per container.
			if n := strings.Count(out["kubernetes"], "allowPrivilegeEscalation: false"); n != 2 {
				t.Errorf("want the connector and the libs-download init container hardened, got %d container securityContexts", n)
			}
		})
	}
	composes, units := renderShapes(t)
	for _, s := range composes {
		artifacttest.AssertComposePosture(t, s.name, s.out)
	}
	for _, s := range units {
		artifacttest.AssertQuadletPosture(t, s.name, s.out)
	}
}

// TestArtifactsCarryTheirOwnership holds every artifact to the module's
// ownership labels for its instance, in the module's order, with no later
// label of the tool's under a prefix the module owns: the compose service and
// the quadlet unit of every shape, and every document of the kubernetes
// manifest, which also carries the lib annotation and, with KubeOpts{}, no
// version.
func TestArtifactsCarryTheirOwnership(t *testing.T) {
	composes, units := renderShapes(t)
	for _, s := range composes {
		artifacttest.AssertComposeOwnership(t, s.name, s.out, spec.Owner(s.instance, ""))
	}
	for _, s := range units {
		artifacttest.AssertQuadletOwnership(t, s.name, s.out, spec.Owner(s.instance, ""))
	}
	for _, runAs := range []string{"", "1234:5678", "0", spec.RunAsDefault} {
		artifacttest.AssertKubernetesOwnership(t, "kubernetes runAs "+runAs, renderAll(t, runAs)["kubernetes"], spec.Owner("solmq", ""))
	}
}

// TestArtifactsStateTheirNetwork holds every compose file and quadlet unit to
// the one network its shape asks for: the default -- the project network on
// compose, Network=private on quadlet -- when network.mode is not written, and
// the mode itself when it is, host included, which the tool writes only when
// the operator asks for it.
func TestArtifactsStateTheirNetwork(t *testing.T) {
	composes, units := renderShapes(t)
	for _, s := range append(composes, units...) {
		artifacttest.AssertNetwork(t, s.name, s.out, s.network)
	}
}

// TestArtifactsCarryNoWideningTokens forbids, in every artifact and for every
// shape, the spellings that would widen what the container may do: running
// privileged, escalating privileges, adding capabilities, dropping the
// seccomp or SELinux confinement, or sharing the host's namespaces -- and, on
// kubernetes, the pod's own spellings of the same. None is emitted today; this
// keeps it that way. Host networking is not among them: the network check
// holds each artifact to the mode its shape asks for.
func TestArtifactsCarryNoWideningTokens(t *testing.T) {
	engine := artifacttest.Widening()
	kube := append(artifacttest.Widening(), artifacttest.KubernetesWidening()...)
	for _, runAs := range []string{"", "1234:5678", "0", spec.RunAsDefault} {
		for platform, out := range renderAll(t, runAs) {
			tokens := engine
			if platform == "kubernetes" {
				tokens = kube
			}
			artifacttest.AssertAbsent(t, platform+" runAs "+runAs, out, tokens)
		}
	}
	composes, units := renderShapes(t)
	for _, s := range append(composes, units...) {
		artifacttest.AssertAbsent(t, s.name, s.out, engine)
	}
}

// TestQuadletKeysAreWithinTheFloor holds every [Container] key of every unit
// shape to its podman release: quadlet refuses a unit carrying a key it does
// not know, so a key newer than the floor fails the unit on an older host.
// Every unit without extra hosts stays within quadletFloor; the unit with
// extra hosts needs podman.Floor for AddHost=, and is above quadletFloor,
// which is why the host is held to podman.Floor when extraHosts is set.
func TestQuadletKeysAreWithinTheFloor(t *testing.T) {
	_, units := renderShapes(t)
	for _, s := range units {
		artifacttest.AssertQuadletKeys(t, s.name, s.out, s.floor)
		if s.floor != quadletFloor && artifacttest.CheckQuadletKeys(s.out, quadletFloor) == nil {
			t.Errorf("%s is held to podman %s but its keys are all within %s; hold it to %s", s.name, s.floor, quadletFloor, quadletFloor)
		}
	}
}

// TestSecretTargetsAreAbsolutePaths holds every secret of every compose file and
// quadlet unit shape to an absolute target: a bare name lands under the
// engine's own /run/secrets, where the connector never looks.
func TestSecretTargetsAreAbsolutePaths(t *testing.T) {
	composes, units := renderShapes(t)
	for _, s := range append(composes, units...) {
		artifacttest.AssertSecretTargets(t, s.name, s.out)
	}
}

// TestRunAsOfRefusesWhatValidateRefuses covers the renderers' own parse of a
// runAs. validate refuses a bad value first, so this only fires for a caller
// that rendered without validating -- and then it must be an error, never the
// zero identity, which is root.
func TestRunAsOfRefusesWhatValidateRefuses(t *testing.T) {
	if id, errs := runAsOf("docker", "1000:0"); errs != nil || id.UID != 1000 || id.GID != 0 {
		t.Errorf("runAsOf(1000:0) = %+v, %v", id, errs)
	}
	id, errs := runAsOf("podman", "root")
	if len(errs) != 1 || !strings.Contains(errs[0].Msg, `podman.runAs "root": the uid "root" is not a decimal number`) {
		t.Errorf("runAsOf(root) errs = %v", errs)
	}
	if id.UID != 0 || id.Image {
		t.Errorf("a refused runAs returns the zero id alongside its error, got %+v", id)
	}
}
