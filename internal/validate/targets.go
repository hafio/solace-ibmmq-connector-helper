package validate

import (
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/hafio/go-deploy-utility/containerart/workload"
	"github.com/hafio/go-deploy-utility/envblock"
	"github.com/hafio/go-deploy-utility/envref"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// keyDownloadImage is the tool's own key that holds the module's image block:
// the image of the libs download init container.
const keyDownloadImage = "kubernetes.libs.download.image"

// sharedProblems runs the module's check (envblock) on the shared blocks of
// every platform the run checks, and returns every problem, each once: the
// image, the timezone and extraHosts belong to every set, so a run checking two
// platforms would otherwise report a problem of theirs twice. Kubernetes adds
// the libs download image, the module's image block in a key of the tool's own,
// and for validate alone (Lint) the extraHosts entries the module leaves out of
// the pod (KubernetesEnv.Unwritten): a host-gateway entry is an error there,
// while every other command leaves it out without a word.
func sharedProblems(ctx Context) []envblock.Problem {
	var all []envblock.Problem
	if ctx.CheckKubernetes && ctx.Kube != nil {
		set := spec.KubernetesSet(ctx.Image, ctx.Timezone, ctx.ExtraHosts, ctx.Kube)
		all = append(all, set.Check()...)
		if lb := ctx.Kube.Libs; lb != nil && lb.Download != nil {
			all = append(all, lb.Download.ImageRef().Check(keyDownloadImage)...)
		}
		if ctx.Lint {
			all = append(all, set.Unwritten()...)
		}
	}
	if ctx.CheckDocker && ctx.Docker != nil {
		all = append(all, spec.DockerSet(ctx.Image, ctx.Timezone, ctx.ExtraHosts, ctx.Docker).Check()...)
	}
	if ctx.CheckPodman && ctx.Podman != nil {
		all = append(all, spec.PodmanSet(ctx.Image, ctx.Timezone, ctx.ExtraHosts, ctx.Podman).Check()...)
	}
	seen := map[string]bool{}
	var out []envblock.Problem
	for _, p := range all {
		if seen[p.Error()] {
			continue
		}
		seen[p.Error()] = true
		out = append(out, p)
	}
	return out
}

// sharedRefused is the set of keys the module's check refused. A rule of the
// tool's own on one of those keys stays quiet: the key already has its
// problem, and the value may not even parse.
func sharedRefused(ps []envblock.Problem) map[string]bool {
	out := map[string]bool{}
	for _, p := range ps {
		out[p.Key] = true
	}
	return out
}

// checkTargets runs the tool's own rules for whichever deploy targets are
// enabled, after the module's check. Each gate is independent so `config`
// skips them all, a per-target command lints only its section, and `validate`
// enables every section present.
func checkTargets(add, warn func(string, string, ...any), ctx Context, resolved []spec.Workflow, refused map[string]bool) {
	if ctx.CheckKubernetes && ctx.Kube != nil {
		checkKube(add, warn, ctx, resolved, refused)
	}
	// No platform carries a "stores not wired" check: every store a connection
	// selects is delivered with nothing to configure -- the tool's stores Secret
	// or an operator's Secret on kubernetes, a bind mount or a decoded compose
	// secret on docker, podman's secret store on podman. What docker and podman
	// cannot deliver is a store kept only in a kubernetes Secret.
	if d := ctx.Docker; ctx.CheckDocker && d != nil {
		if strings.Contains(d.Context, "$") && !refused["docker.context"] {
			add(fileEnv, "docker.context: holds '$', which is no part of a context name; the tool never expands a "+
				"variable reference (the value is not shown)")
		}
		checkContainerTarget(add, ctx, PlatformDocker, d.Libs, d.Resources)
		checkRunAsRoot(warn, PlatformDocker, d.RunAs)
		checkClusterOnlyStores(add, PlatformDocker, resolved, ctx.Defaults)
	}
	if p := ctx.Podman; ctx.CheckPodman && p != nil {
		checkContainerTarget(add, ctx, PlatformPodman, p.Libs, p.Resources)
		checkRunAsRoot(warn, PlatformPodman, p.RunAs)
		checkClusterOnlyStores(add, PlatformPodman, resolved, ctx.Defaults)
		if ctx.Lint {
			checkRootlessRange(warn, p.RunAs)
		}
	}
}

// rootlessIDRange is how many subordinate ids /etc/subuid and /etc/subgid hand
// a user by default (useradd's SUB_UID_COUNT). Rootless podman maps container
// id 0 to the invoking user and ids 1..n to the user's n subordinate ids, so
// the largest container id a stock range maps is the range itself.
const rootlessIDRange = 65536

// checkRunAsRoot warns when docker.runAs or podman.runAs names uid 0: allowed,
// but it runs the connector as root. The grammar is the module's: a value that
// does not parse is its problem, and stays quiet here.
func checkRunAsRoot(warn func(string, string, ...any), platform, raw string) {
	key := platform + ".runAs"
	raw = spec.NormalizeRunAs(raw)
	id, err := spec.ParseRunAs(raw)
	if err != nil || id.Image || id.UID != 0 {
		return
	}
	host := map[string]string{
		PlatformDocker: "; docker runs the container without a user namespace, so that is root on the host",
		PlatformPodman: "; deployed as root, podman runs it without a user namespace, so that is root on the host",
	}[platform]
	warn(fileEnv, "%s %q runs the connector as root%s. Leave %s unset for the non-root default %q", key, raw, host, key, spec.DefaultRunAs)
}

// checkKubeRoot warns when a kubernetes uid is 0: allowed, but the pod or the
// container then runs as root.
func checkKubeRoot(warn func(string, string, ...any), k *spec.Kubernetes, refused map[string]bool) {
	for _, id := range []struct{ key, val string }{
		{"kubernetes.securityContext.runAsUser", k.SecurityContext.RunAsUser},
		{"kubernetes.containerSecurity.runAsUser", k.ContainerSecurity.RunAsUser},
	} {
		if id.val == "0" && !refused[id.key] {
			warn(fileEnv, "%s 0 runs the connector as root. Leave it unset for the non-root default %s", id.key, spec.DefaultRunAsUID)
		}
	}
}

// checkRootlessRange warns, for validate alone, when podman.runAs names an id
// a stock subordinate range cannot map: deployed rootless, the unit would not
// start. It is a guess about a host validate may not be running on, so deploy
// skips it and, when it deploys rootless, checks the invoking user's actual
// ranges instead. A value outside the grammar is the module's to report.
func checkRootlessRange(warn func(string, string, ...any), raw string) {
	raw = spec.NormalizeRunAs(raw)
	id, err := spec.ParseRunAs(raw)
	if err != nil || id.Image {
		return
	}
	if id.UID > rootlessIDRange || id.GID > rootlessIDRange {
		warn(fileEnv, "podman.runAs %q names an id above %d: deployed rootless, podman maps container ids 1 and up into the invoking user's subordinate uid and gid ranges, which useradd makes %d ids wide, so a larger id is unmapped and the unit will not start. Widen the ranges (usermod --add-subuids / --add-subgids, then podman system migrate), deploy rootful (podman.rootful: true, as root), or pick a smaller id; deploy checks the actual ranges when it runs rootless", raw, rootlessIDRange, rootlessIDRange)
	}
}

// minContainerMemory is the least memory docker and podman accept for a
// container, 6 MiB; below it the engine refuses to create the container.
const minContainerMemory = 6 << 20

// checkContainerTarget runs the tool's own rules common to the docker and
// podman sections: the memory floor, the PKCS12 paths docker bind-mounts, and
// the libs directory, which lands unquoted in a compose line or a Volume=
// directive.
func checkContainerTarget(add func(string, string, ...any), ctx Context, platform string, libs *spec.LibsMount, res spec.ContainerResources) {
	checkMemoryFloor(add, platform+".resources.memory", res.Memory)
	checkContainerStores(add, platform, platform, ctx.Defaults.TLS)
	if libs != nil {
		if libs.Dir == "" {
			add(fileEnv, "%s.libs.dir is required when libs is set", platform)
		} else if !safeHostPath(libs.Dir) {
			add(fileEnv, "%s.libs.dir %q contains an unsafe character (no whitespace, quotes, backslash, control chars, or shell metacharacters)", platform, libs.Dir)
		}
	}
}

// checkMemoryFloor refuses a docker or podman memory limit below 6m, which the
// engine would refuse only when it creates the container, at the very end of a
// deploy. The grammar is the module's: a value that does not parse is its
// problem, and stays quiet here.
func checkMemoryFloor(add func(string, string, ...any), key, v string) {
	if v == "" {
		return
	}
	m := containerMemoryRE.FindStringSubmatch(v)
	if m == nil {
		return
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	mult := int64(1)
	switch strings.ToLower(m[2]) {
	case "k":
		mult = 1 << 10
	case "m":
		mult = 1 << 20
	case "g":
		mult = 1 << 30
	}
	// A count too large to multiply is far above the floor, so it passes.
	if n <= math.MaxInt64/mult && n*mult < minContainerMemory {
		add(fileEnv, "%s %q is below 6m, the least docker and podman accept for a container: write at least 6m, or remove the key", key, v)
	}
}

// checkKube runs the tool's own kubernetes rules, after the module's check.
func checkKube(add, warn func(string, string, ...any), ctx Context, resolved []spec.Workflow, refused map[string]bool) {
	k := ctx.Kube
	// Every object the tool creates is named after kubernetes.name, and each of
	// those names must still be a valid DNS-1123 label -- caught here rather than
	// by the API server mid-apply. Which ones exist depends on what the config
	// asks the tool to build, so the list is the instance's own rather than a
	// fixed longest suffix.
	if k.Name != "" && !refused["kubernetes.name"] {
		for _, o := range k.CreatedNames(ctx.Image, usesCredentials(resolved, ctx.Defaults)) {
			if len(o.Name) > 63 {
				add(fileEnv, "kubernetes.name %q is too long: it derives the name %q, which exceeds the 63-char DNS-1123 limit", k.Name, o.Name)
				break
			}
		}
	}
	checkNodeSelector(add, k.Placement.NodeSelector)
	checkTolerations(add, k.Placement.Tolerations)
	checkSpreadAndAffinity(add, k.Placement.Spread, &k.Placement.Affinity)

	// standalone requires a single replica.
	mode := ctx.Defaults.LeaderElection.Mode
	if n := k.ReplicaCount(); (mode == "" || mode == spec.LeaderStandalone) && n > 1 {
		add(fileEnv, "leaderElection.mode standalone requires kubernetes.replicas: 1 (got %d)", n)
	}
	checkKubeRoot(warn, k, refused)
	checkImagePull(add, ctx)
	checkLibs(add, k)
	if k.Name != "" && !refused["kubernetes.name"] {
		checkOwnSecretNames(add, ctx, usesCredentials(resolved, ctx.Defaults))
	}
}

// checkOwnSecretNames refuses an existing: key that names a Secret deploy
// writes itself for this env file. deploy would add its keys to the operator's
// Secret and remove would leave them there. A name the tool writes nothing under
// is allowed, so credentials.existing may be <name>-credentials: the tool then
// writes no such Secret. The keys are walked in a fixed order, the stores in
// name order.
func checkOwnSecretNames(add func(string, string, ...any), ctx Context, creds bool) {
	k := ctx.Kube
	written := map[string]bool{k.Name + spec.ConfigSecretSuffix: true}
	if n, created := k.CredentialsSecretName(); created && creds {
		written[n] = true
	}
	for _, name := range ctx.Defaults.TLS.StoreNames() {
		if st := ctx.Defaults.TLS.Store(name); (st.Created() || st.Path() != "") && st.SecretRef() == nil {
			n, _ := k.StoresSecretName()
			written[n] = true
		}
	}
	if ctx.Image != nil {
		if n, created := k.ImagePullSecretName(ctx.Image); created {
			written[n] = true
		}
	}
	check := func(key, secret string) {
		if secret != "" && written[secret] {
			add(fileEnv, "%s names the Secret %q, but deploy writes a Secret of that name itself: copy your Secret under another name, remove the old one from the namespace, name the new one in this key, then run again", key, secret)
		}
	}
	check("kubernetes.secrets.credentials.existing", k.Secrets.Credentials.Existing)
	check("kubernetes.secrets.imagePull.existing", k.Secrets.ImagePull.Existing)
	for _, name := range ctx.Defaults.TLS.StoreNames() {
		if ref := ctx.Defaults.TLS.Store(name).SecretRef(); ref != nil {
			check("tls.stores."+name+".existing.secret.name", ref.Name)
		}
	}
}

// checkImagePull holds the image-pull Secret the tool builds to its material:
// with no kubernetes.secrets.imagePull.existing, a registry account in the
// image block is what the Secret is built from, so it needs both halves. A
// Secret the operator manages needs neither; one named beside an account is the
// module's refusal, so this rule stays quiet then.
func checkImagePull(add func(string, string, ...any), ctx Context) {
	if ctx.Kube.Secrets.ImagePull.Existing != "" || !ctx.Image.HasPullAccount() {
		return
	}
	if ctx.Image.UserCred().Empty() || ctx.Image.PassCred().Empty() {
		add(fileEnv, "the image-pull Secret is built from image.user and image.pass (or image.userEnv and image.passEnv), and only one of them is set: set both, or remove both and name a Secret you manage in kubernetes.secrets.imagePull.existing")
	}
}

// checkImageCreds runs the tool's own rules on the registry account of the
// image block, after the module's check of the pair (a literal or a variable
// name, never both; a valid name): the reserved _GEN_ prefix, and the
// advisories for a variable that is not exported and a literal that looks like
// a variable reference. It runs only when a platform is in play, as the module's
// check of the image does.
func checkImageCreds(add, warn func(string, string, ...any), ctx Context) {
	if (!ctx.CheckKubernetes && !ctx.CheckDocker && !ctx.CheckPodman) || ctx.Image == nil {
		return
	}
	user, pass := ctx.Image.Refs("image")
	for _, r := range []envref.Ref{user, pass} {
		if r.Check() != nil {
			continue
		}
		checkRefOwn(add, warn, ctx.Env, r)
	}
}

// checkRefOwn is checkCred's own half for a pair the module has checked
// already: the reserved prefix, the unset-variable warning and the ${ warning.
func checkRefOwn(add, warn func(string, string, ...any), env func(string) (string, bool), r envref.Ref) {
	if r.Name == "" {
		if strings.Contains(r.Literal, "${") {
			warn(fileEnv, "%s looks like a variable reference; it is used as a literal value. Use %s: VAR to read it from the environment instead", r.Field, r.EnvKey)
		}
		return
	}
	if strings.HasPrefix(r.Name, spec.GeneratedNamePrefix) {
		add(fileEnv, "%s %q starts with %s, which is reserved for the mount names this tool derives for itself; rename the variable so it falls outside that prefix", r.EnvKey, r.Name, spec.GeneratedNamePrefix)
		return
	}
	if env != nil {
		var unset *envref.UnsetError
		if _, err := r.Resolve(env); errors.As(err, &unset) {
			warn(fileEnv, "%s", unset)
		}
	}
}

// checkLibs validates the optional kubernetes.libs block (exactly one
// provisioning mode). The download image is the module's block and checked by
// it (sharedProblems).
func checkLibs(add func(string, string, ...any), k *spec.Kubernetes) {
	lb := k.Libs
	if lb == nil {
		return
	}
	modes := 0
	for _, set := range []bool{lb.PVC != nil, lb.Download != nil} {
		if set {
			modes++
		}
	}
	if modes != 1 {
		add(fileEnv, "libs must set exactly one of 'pvc' or 'download' (got %d)", modes)
		return
	}
	switch {
	case lb.PVC != nil:
		p := lb.PVC
		if (p.Create != nil) == (p.Existing != "") {
			add(fileEnv, "libs.pvc must set exactly one of 'create' or 'existing'")
			return
		}
		if p.Existing != "" && !workload.ValidDNSLabel(p.Existing) {
			add(fileEnv, "libs.pvc.existing %q is not a valid DNS-1123 label", p.Existing)
		}
		if c := p.Create; c != nil {
			// The PersistentVolume is cluster-scoped, so its name carries the
			// namespace to stop two releases fighting over one object -- and the
			// result is still a single DNS-1123 label. Caught here rather than by
			// the API server mid-apply, the same way the claim itself is checked
			// with kubernetes.name.
			if pv := spec.LibsPVName(k.Namespace, k.LibsPVCName()); len(pv) > 63 {
				add(fileEnv, "libs.pvc.create derives the PersistentVolume name %q, which exceeds the 63-char DNS-1123 limit: shorten kubernetes.name or kubernetes.namespace", pv)
			}
			checkQuantity(add, "libs.pvc.create.storage", c.Storage)
			if c.NFS.Server == "" || c.NFS.Path == "" {
				add(fileEnv, "libs.pvc.create requires nfs.server and nfs.path")
			} else {
				// Both land unquoted in the PersistentVolume manifest piped to
				// kubectl, so a newline would inject a sibling key.
				if !hostRE.MatchString(c.NFS.Server) {
					add(fileEnv, "libs.pvc.create nfs.server %q may only contain letters, digits, '.', ':', '_' and '-'", c.NFS.Server)
				}
				if !safeHostPath(c.NFS.Path) {
					add(fileEnv, "libs.pvc.create nfs.path %q contains an unsafe character (no whitespace, quotes, backslash, control chars, or shell metacharacters)", c.NFS.Path)
				}
			}
		}
	case lb.Download != nil:
		d := lb.Download
		if len(d.URLs) == 0 {
			add(fileEnv, "libs.download requires a non-empty 'urls' list")
		}
		for _, u := range d.URLs {
			if !safeLibsURL(u) {
				add(fileEnv, "libs.download url %q must be http(s) and contain no spaces, quotes, or control characters", u)
			}
		}
		if d.PVC != "" && !workload.ValidDNSLabel(d.PVC) {
			add(fileEnv, "libs.download.pvc %q is not a valid DNS-1123 label", d.PVC)
		}
	}
}
