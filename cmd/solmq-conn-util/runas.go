package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/gen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/runner"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/validate"
)

// mountKind is what a bind-mounted host path holds, which decides both what
// the container needs of it and what to suggest when it cannot get it.
type mountKind int

const (
	mountPublic  mountKind = iota // a file anyone may read: a truststore, a jar
	mountPrivate                  // a file holding a private key: the keystore
	mountDir                      // a directory mounted whole: libs.dir
)

// mountCheck is one host path a container bind-mounts and has to read.
type mountCheck struct {
	label string // what env.yaml calls it, e.g. "docker mounts tls.stores.mq-ca.existing.pkcs12"
	path  string // the resolved host path
	kind  mountKind
}

// mountChecks turns the host paths a plan bind-mounts into deploy's checks,
// labelled as env.yaml names them ("docker mounts libs.dir"): a store some
// connection uses as a keystore holds a private key, libs.dir is a directory
// of jars, and anything else is a file anyone may read.
func mountChecks(section string, ms []gen.HostMount) []mountCheck {
	out := make([]mountCheck, 0, len(ms))
	for _, m := range ms {
		kind := mountPublic
		switch {
		case m.Private:
			kind = mountPrivate
		case m.Field == gen.MountLibs:
			kind = mountDir
		}
		out = append(out, mountCheck{label: section + " mounts " + m.Field, path: m.Path, kind: kind})
	}
	return out
}

// hostReader is the identity a container's process reads its bind mounts as,
// in host terms. On docker and rootful podman the container shares the host's
// ids, so the run-as uid and gid are the host's own -- and run-as image is the
// image's root, uid 0. Rootless podman maps container id 0 to the invoking user
// and every other id into the invoker's subordinate ranges, which own no host
// file. An id of -1 matches no file.
//
// Root gets no exemption: the artifacts drop every capability, so even uid 0
// has no CAP_DAC_OVERRIDE and is held to the mode bits like any other uid.
// run-as image is judged as uid 0 and gid 0 because the connector image
// declares no USER, so its own user is root.
type hostReader struct {
	runAs    spec.RunAsID
	uid, gid int
}

// sharedIDs is the reader for an engine that runs the container with the
// host's ids: docker, and podman deployed as root.
func sharedIDs(ra spec.RunAsID) hostReader {
	return hostReader{runAs: ra, uid: ra.UID, gid: ra.GID}
}

// rootlessIDs is the reader for rootless podman: container id 0 is the
// invoking user (and group), any other id a subordinate one no host file
// belongs to.
func rootlessIDs(ra spec.RunAsID) hostReader {
	h := hostReader{runAs: ra, uid: -1, gid: -1}
	if ra.Image || ra.UID == 0 {
		h.uid = os.Getuid()
	}
	if ra.Image || ra.GID == 0 {
		h.gid = os.Getgid()
	}
	return h
}

// who names the identity for a message.
func (h hostReader) who() string {
	if h.runAs.Image {
		return "root, the image's own user (run-as image)"
	}
	return h.runAs.String()
}

// unreadableMounts returns a warning for each mounted host path the
// container's run-as identity cannot read, for deploy to print before it
// starts anything: a connector that cannot read its truststore or its MQ jars
// starts anyway and fails later, far from the cause. Nothing is checked off
// Linux, where Docker Desktop's file sharing does not carry the host's modes
// into the container.
func unreadableMounts(h hostReader, section string, checks []mountCheck) []string {
	if runtime.GOOS != "linux" {
		return nil
	}
	return h.unreadable(section, checks)
}

// missingStoreFiles refuses each bind-mounted store that is not a file
// there. Compose's short bind syntax creates a missing source as an empty
// directory, so the connector would start without its store and fail when it
// needs it, and the directory would be left where the PKCS12 belongs -- which
// is also why a directory found there is refused: an earlier deploy may have
// made it. libs.dir is a directory by design and is left to the engine. A path
// that cannot be checked for another reason is left too: the engine may still
// reach it.
func missingStoreFiles(section string, ms []gen.HostMount) []error {
	var out []error
	for _, m := range ms {
		if m.Field == gen.MountLibs {
			continue
		}
		info, err := os.Stat(m.Path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			out = append(out, fmt.Errorf("%s mounts %s %s, which does not exist: put the PKCS12 there, or fix the path -- docker would create an empty directory in its place", section, m.Field, m.Path))
		case err == nil && info.IsDir():
			out = append(out, fmt.Errorf("%s mounts %s %s, which is a directory, not a PKCS12 file -- docker creates one at a missing bind source, so an earlier deploy may have left it: remove it and put the PKCS12 there", section, m.Field, m.Path))
		}
	}
	return out
}

// dockerHostChecks is what a docker deploy checks on its own host before it
// starts anything, and validate on its host too: every bind-mounted store
// source that is missing or a directory, as errors, and a warning for each
// mount the run-as identity cannot read.
func dockerHostChecks(plan gen.DockerPlan) (errs []error, warns []string) {
	return missingStoreFiles(validate.PlatformDocker, plan.Mounts),
		unreadableMounts(sharedIDs(plan.RunAs), validate.PlatformDocker, mountChecks(validate.PlatformDocker, plan.Mounts))
}

// podmanReader is the identity a podman unit's bind mounts are read with: the
// host's own ids when deployed as root, the subordinate ranges when rootless.
func podmanReader(plan gen.PodmanPlan, sc runner.QuadletScope) hostReader {
	if sc.UserMode {
		return rootlessIDs(plan.RunAs)
	}
	return sharedIDs(plan.RunAs)
}

// podmanHostChecks warns, for deploy and validate alike, about each mount the
// podman unit's run-as identity cannot read on this host -- only the libs
// directory: everything else reaches the container from podman's secret store.
func podmanHostChecks(plan gen.PodmanPlan, sc runner.QuadletScope) []string {
	return unreadableMounts(podmanReader(plan, sc), validate.PlatformPodman, mountChecks(validate.PlatformPodman, plan.Mounts))
}

// podmanLiveChecks is what a podman deploy asks of podman itself before it
// writes anything, and validate asks too: whether this host can honour
// podman.resources, and whether the podman release takes a host-gateway
// extra-hosts address. Each question is put only when env.yaml raises it, so
// an unremarkable spec makes no extra call.
//
// A probe that cannot run is a warning, not an error: validate may be run on a
// machine that is not the deploy host, and deploy has already confirmed podman
// answers (preflight), so a failure here means the answer could not be read,
// not that the spec is wrong. docker has no counterpart: docker.command may
// name a remote --context or podman's docker shim, so the host this tool can
// probe need not be the host the container lands on.
func podmanLiveChecks(r runner.Runner, p *spec.Podman, hosts []spec.ExtraHost, sc runner.QuadletScope, extraAllowed []string) (errs []error, warns []string) {
	if res := p.Resources; res.Memory != "" || res.CPU != "" || res.CPUSet != "" {
		info, err := runner.PodmanHost(r, p.Command, extraAllowed)
		if err != nil {
			warns = append(warns, fmt.Sprintf("podman.resources was not checked against this host: %v", err))
		} else {
			errs = append(errs, podmanResourceProblems(res, info, sc.UserMode)...)
		}
	}
	// One probe answers for every entry, so only the first host-gateway is named.
	if i := slices.IndexFunc(hosts, func(h spec.ExtraHost) bool { return h.IP == spec.HostGateway }); i >= 0 {
		version, err := runner.PodmanVersion(r, p.Command, extraAllowed)
		switch {
		case err != nil:
			warns = append(warns, fmt.Sprintf("extra-hosts host-gateway was not checked against this host's podman: %v", err))
		case !runner.PodmanSupportsHostGateway(version):
			errs = append(errs, fmt.Errorf("extra-hosts[%d].ip %q needs podman 4.7 or newer, and this host has %s: --add-host does not accept it before 4.7. Upgrade podman, or give the host's IP address", i, spec.HostGateway, version))
		}
	}
	return errs, warns
}

// rootlessController is the cgroup v2 controller each podman.resources key
// needs delegated to the user a rootless podman runs as.
var rootlessController = []struct{ key, controller string }{
	{"memory", "memory"},
	{"cpu", "cpu"},
	{"cpuset", "cpuset"},
}

// podmanResourceProblems checks podman.resources against what podman reports
// of this host. Rootless, each key needs its cgroup controller delegated to the
// user, which systemd does not do for memory-class controllers by default;
// either way a quota or core number beyond the CPUs podman sees can never be
// met. The values were checked for grammar before this runs, so one that does
// not parse is skipped rather than reported twice.
func podmanResourceProblems(res spec.Resources, host runner.PodmanHostInfo, rootless bool) (errs []error) {
	set := map[string]string{"memory": res.Memory, "cpu": res.CPU, "cpuset": res.CPUSet}
	if rootless {
		for _, rc := range rootlessController {
			if set[rc.key] == "" || slices.Contains(host.CgroupControllers, rc.controller) {
				continue
			}
			if len(host.CgroupControllers) == 0 {
				errs = append(errs, fmt.Errorf("podman.resources.%s needs the %s cgroup controller, and this host reports none: it runs cgroup v1, which cannot hand controllers to a rootless user. Rootless limits need cgroup v2: switch the host to cgroup v2, or remove podman.resources.%s", rc.key, rc.controller, rc.key))
				continue
			}
			errs = append(errs, fmt.Errorf("podman.resources.%s needs the %s cgroup controller, which is not delegated to this user (delegated: %s). Create /etc/systemd/system/user@.service.d/delegate.conf containing [Service] and Delegate=cpu cpuset io memory pids, run systemctl daemon-reload, and log in again; or remove podman.resources.%s", rc.key, rc.controller, strings.Join(host.CgroupControllers, " "), rc.key))
		}
	}
	if host.CPUs <= 0 {
		return errs
	}
	if cpu, err := strconv.ParseFloat(res.CPU, 64); err == nil && cpu > float64(host.CPUs) {
		errs = append(errs, fmt.Errorf("podman.resources.cpu %q asks for more CPUs than this host has (%d): lower it to at most %d, or remove the key", res.CPU, host.CPUs, host.CPUs))
	}
	if top := cpusetMax(res.CPUSet); top >= host.CPUs {
		errs = append(errs, fmt.Errorf("podman.resources.cpuset %q names CPU %d, but this host has CPUs 0-%d: use only those, or remove the key", res.CPUSet, top, host.CPUs-1))
	}
	return errs
}

// cpusetMax is the highest CPU number a cpuset list names, or -1 when the list
// is empty or does not parse.
func cpusetMax(set string) int {
	top := -1
	for _, item := range strings.Split(set, ",") {
		lo, hi, isRange := strings.Cut(item, "-")
		last := lo
		if isRange {
			last = hi
		}
		n, err := strconv.Atoi(last)
		if err != nil {
			return -1
		}
		top = max(top, n)
	}
	return top
}

// unreadable is unreadableMounts without the platform gate. A path that
// cannot be stat'ed is skipped: deploy has already refused a missing store
// (missingStoreFiles), and a missing libs directory is the engine's to report
// when it mounts it.
func (h hostReader) unreadable(section string, checks []mountCheck) []string {
	var out []string
	warn := func(label, path string, info fs.FileInfo, kind mountKind) {
		out = append(out, fmt.Sprintf("%s %s (mode %04o) is not readable by the connector, which runs as %s with no capability to bypass file permissions: it would start and then fail when it needs it. %s",
			label, path, info.Mode().Perm(), h.who(), h.remedy(kind, section)))
	}
	for _, c := range checks {
		info, err := os.Stat(c.path)
		if err != nil {
			continue
		}
		if c.kind != mountDir {
			if !h.can(info, 0o4) {
				warn(c.label, c.path, info, c.kind)
			}
			continue
		}
		// A directory has to be listable (r) and enterable (x) for the JVM to
		// find the jars in it.
		if !h.can(info, 0o5) {
			warn(c.label, c.path, info, mountDir)
			continue
		}
		entries, err := os.ReadDir(c.path)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".jar") {
				continue
			}
			if fi, err := e.Info(); err == nil && !h.can(fi, 0o4) {
				warn(c.label+" jar", filepath.Join(c.path, e.Name()), fi, mountPublic)
			}
		}
	}
	return out
}

// remedy is the fix to suggest for a path of kind the reader cannot use: open
// a directory with r and x, a public file with r, and hand a private key to the
// reader's group rather than to everyone. The group is named only when the
// reader's gid is a host group at all.
func (h hostReader) remedy(kind mountKind, section string) string {
	group := ""
	if h.gid >= 0 {
		group = strconv.Itoa(h.gid)
	}
	switch {
	case kind == mountDir && group != "":
		return fmt.Sprintf("Make it listable: chmod o+rx, or give it to group %s with g+rx -- or change %s.run-as", group, section)
	case kind == mountDir:
		return fmt.Sprintf("Make it listable: chmod o+rx -- or change %s.run-as", section)
	case kind == mountPrivate && group != "":
		return fmt.Sprintf("Give it to group %s and chmod g+r rather than opening a private key to everyone, or set %s.run-as to its owner's uid", group, section)
	case kind == mountPrivate:
		return fmt.Sprintf("Set %s.run-as to a gid it can be given to (chgrp, chmod g+r) rather than opening a private key to everyone", section)
	case group != "":
		return fmt.Sprintf("Make it readable: chmod o+r, or give it to group %s with g+r -- or change %s.run-as", group, section)
	default:
		return fmt.Sprintf("Make it readable: chmod o+r -- or change %s.run-as", section)
	}
}

// can reports whether h may access info for want (an "other"-position mask:
// 4 read, 1 execute) by the kernel's rule: the owner bits when h's uid owns
// the file, else the group bits when h's gid is its group, else the other bits.
// Supplementary groups are not counted; the container is given none.
func (h hostReader) can(info fs.FileInfo, want fs.FileMode) bool {
	perm := info.Mode().Perm()
	uid, gid, ok := fileOwner(info)
	switch {
	case ok && uid == h.uid:
		return perm&(want<<6) == want<<6
	case ok && gid == h.gid:
		return perm&(want<<3) == want<<3
	default:
		return perm&want == want
	}
}

// subIDWarnings checks that rootless podman can map the run-as ids at all.
// Container id 0 is the invoking user and ids 1..n are the n subordinate ids
// /etc/subuid and /etc/subgid grant that user (several ranges add up), so a
// non-zero id needs a range at least that wide; with none at all the user
// namespace holds only the invoker, and the unit fails to start where root in
// the container used to work. A grant can also come from elsewhere (an NSS
// subid plugin), which is why this only warns. read is os.ReadFile; uid and
// name identify the invoking user.
func subIDWarnings(ra spec.RunAsID, read func(string) ([]byte, error), uid int, name string) []string {
	if ra.Image || (ra.UID == 0 && ra.GID == 0) || !subIDsFromFiles(read) {
		return nil
	}
	var out []string
	for _, c := range []struct {
		file, what string
		id         int
	}{{"/etc/subuid", "uid", ra.UID}, {"/etc/subgid", "gid", ra.GID}} {
		if c.id == 0 {
			continue // id 0 is the invoking user or group itself
		}
		n := subIDCount(read, c.file, uid, name)
		switch {
		case n >= c.id:
			continue
		case n == 0:
			out = append(out, fmt.Sprintf("podman.run-as %s needs a subordinate %s range, but %s grants %s none, so rootless podman cannot map %s %d and the unit will not start. Add a range no other user holds (for example sudo usermod --add-sub%ss 100000-165535 %s, then podman system migrate), deploy as root, or set podman.run-as: image",
				ra, c.what, c.file, name, c.what, c.id, c.what, name))
		default:
			out = append(out, fmt.Sprintf("podman.run-as %s needs %s %d mapped, but %s grants %s %d subordinate ids, which map container ids up to %d, so the unit will not start. Widen the range (sudo usermod --add-sub%ss, then podman system migrate), pick a smaller id, or deploy as root",
				ra, c.what, c.id, c.file, name, n, n, c.what))
		}
	}
	return out
}

// subIDCount totals the subordinate ids file grants the user named name (or
// numbered uid): lines are owner:start:count, and an owner may hold several.
// An unreadable file grants none.
func subIDCount(read func(string) ([]byte, error), file string, uid int, name string) int {
	data, err := read(file)
	if err != nil {
		return 0
	}
	total := 0
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Split(strings.TrimSpace(line), ":")
		if len(f) != 3 || (f[0] != name && f[0] != strconv.Itoa(uid)) {
			continue
		}
		if n, err := strconv.Atoi(f[2]); err == nil && n > 0 {
			total += n
		}
	}
	return total
}

// subIDsFromFiles reports whether the subordinate ids come from /etc/subuid
// and /etc/subgid: yes unless /etc/nsswitch.conf names another source on a
// subid: line. shadow-utils reads one source, so an SSSD or other plugin there
// replaces the files, and their contents say nothing.
func subIDsFromFiles(read func(string) ([]byte, error)) bool {
	data, err := read("/etc/nsswitch.conf")
	if err != nil {
		return true
	}
	for _, line := range strings.Split(string(data), "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(key) != "subid" {
			continue
		}
		src := strings.Fields(val)
		return len(src) == 0 || (len(src) == 1 && src[0] == "files")
	}
	return true
}

// currentUserName is the invoking user's login name, which /etc/subuid lines
// usually start with, or its uid in decimal when the name cannot be looked up
// (subIDCount matches either).
func currentUserName() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return strconv.Itoa(os.Getuid())
}
