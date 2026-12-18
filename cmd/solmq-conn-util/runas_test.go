package main

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/capturetest"
	"github.com/hafio/go-deploy-utility/envblock"
	"github.com/hafio/go-deploy-utility/filetest"
	"github.com/hafio/go-deploy-utility/podman"
	"github.com/hafio/go-deploy-utility/podman/podmantest"
	"github.com/hafio/go-deploy-utility/runner/runnertest"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/gen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/runner"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// writeMode writes a file and sets its mode exactly (umask aside).
func writeMode(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	filetest.WriteFile(t, path, "x", 0o600)
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// skipOffUnix skips where file modes carry no Unix owner or permission bits.
func skipOffUnix(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows file modes carry no Unix owner or permission bits")
	}
}

// TestHostReaderFollowsTheKernelsRule pins how a container's identity is
// judged against a host file, as the kernel does: the owner bits when the uid
// owns the file, else the group bits when the gid is its group, else the
// other bits. The files belong to the test's own uid and gid, so a reader with
// different ids sees only the other bits.
func TestHostReaderFollowsTheKernelsRule(t *testing.T) {
	skipOffUnix(t)
	dir := t.TempDir()
	me, myGroup := os.Getuid(), os.Getgid()
	stranger := hostReader{uid: me + 1, gid: myGroup + 1}
	owner := hostReader{uid: me, gid: myGroup + 1}
	group := hostReader{uid: me + 1, gid: myGroup}
	for _, c := range []struct {
		mode                     os.FileMode
		stranger, owner, inGroup bool
	}{
		{0o600, false, true, false},
		{0o640, false, true, true},
		{0o604, true, true, false},
		{0o644, true, true, true},
		{0o044, true, false, true}, // the owner bits decide for the owner, however open the rest is
	} {
		p := filepath.Join(dir, c.mode.String())
		writeMode(t, p, c.mode)
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []struct {
			name   string
			reader hostReader
			want   bool
		}{{"stranger", stranger, c.stranger}, {"owner", owner, c.owner}, {"group", group, c.inGroup}} {
			if got := r.reader.can(info, 0o4); got != r.want {
				t.Errorf("mode %04o, %s: can read = %v, want %v", c.mode, r.name, got, r.want)
			}
		}
	}
}

// TestMountChecksLabelEachPathByItsKey pins how a plan's host mounts become
// deploy's checks: labelled "<section> mounts <env.yaml key>", at the plan's
// path unchanged, with a store used as a keystore judged as a private key,
// libs.dir as a directory and any other store as a file anyone may read.
func TestMountChecksLabelEachPathByItsKey(t *testing.T) {
	got := mountChecks("docker", []gen.HostMount{
		{Field: gen.StoreField("mq-ca"), Path: "/certs/t.jks"},
		{Field: gen.StoreField("mq-client"), Path: "/certs/k.jks", Private: true},
		{Field: gen.MountLibs, Path: "/srv/jars"},
	})
	want := []mountCheck{
		{label: "docker mounts tls.stores.mq-ca.existing.pkcs12", path: "/certs/t.jks", kind: mountPublic},
		{label: "docker mounts tls.stores.mq-client.existing.pkcs12", path: "/certs/k.jks", kind: mountPrivate},
		{label: "docker mounts libs.dir", path: "/srv/jars", kind: mountDir},
	}
	if !slices.Equal(got, want) {
		t.Errorf("mountChecks = %+v, want %+v", got, want)
	}
	if got := mountChecks("podman", nil); len(got) != 0 {
		t.Errorf("no mounts should yield no checks, got %+v", got)
	}
}

// TestUnreadableMountsNamesWhatTheConnectorCannotRead covers the deploy
// warning: a store file and a libs directory the runAs identity cannot read,
// and a jar inside a readable directory, are each named with their mode and a
// remedy that fits what the path holds -- r and x for a directory, r for a
// truststore or jar, and the reader's group rather than everyone for a private
// key. Readable paths, non-jar files and paths that do not exist (the engine
// reports those) are not named.
func TestUnreadableMountsNamesWhatTheConnectorCannotRead(t *testing.T) {
	skipOffUnix(t)
	dir := t.TempDir()
	open, trust, key := filepath.Join(dir, "open.jks"), filepath.Join(dir, "trust.jks"), filepath.Join(dir, "key.jks")
	writeMode(t, open, 0o644)
	writeMode(t, trust, 0o600)
	writeMode(t, key, 0o600)
	libs := filepath.Join(dir, "libs")
	if err := os.Mkdir(libs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(libs, 0o755); err != nil { // umask aside
		t.Fatal(err)
	}
	writeMode(t, filepath.Join(libs, "ok.jar"), 0o644)
	writeMode(t, filepath.Join(libs, "shut.jar"), 0o600)
	writeMode(t, filepath.Join(libs, "notes.txt"), 0o600)
	shutDir := filepath.Join(dir, "shut")
	if err := os.Mkdir(shutDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ra := spec.RunAsID{UID: os.Getuid() + 1, GID: os.Getgid() + 1}
	g := strconv.Itoa(ra.GID)
	got := sharedIDs(ra).unreadable("docker", []mountCheck{
		{label: "docker mounts tls.stores.ca.existing.pkcs12", path: open, kind: mountPublic},
		{label: "docker mounts tls.stores.ca.existing.pkcs12", path: trust, kind: mountPublic},
		{label: "docker mounts tls.stores.client.existing.pkcs12", path: key, kind: mountPrivate},
		{label: "docker mounts libs.dir", path: libs, kind: mountDir},
		{label: "docker mounts libs.dir", path: shutDir, kind: mountDir},
		{label: "docker mounts tls.stores.ca.existing.pkcs12", path: filepath.Join(dir, "missing.jks"), kind: mountPublic},
	})
	const because = " is not readable by the connector, which runs as "
	want := []struct{ prefix, suffix string }{
		{"docker mounts tls.stores.ca.existing.pkcs12 " + trust + " (mode 0600)" + because + ra.String(),
			"Make it readable: chmod o+r, or give it to group " + g + " with g+r -- or change docker.runAs"},
		{"docker mounts tls.stores.client.existing.pkcs12 " + key + " (mode 0600)" + because + ra.String(),
			"Give it to group " + g + " and chmod g+r rather than opening a private key to everyone, or set docker.runAs to its owner's uid"},
		{"docker mounts libs.dir jar " + filepath.Join(libs, "shut.jar") + " (mode 0600)",
			"Make it readable: chmod o+r, or give it to group " + g + " with g+r -- or change docker.runAs"},
		{"docker mounts libs.dir " + shutDir + " (mode 0700)",
			"Make it listable: chmod o+rx, or give it to group " + g + " with g+rx -- or change docker.runAs"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d warnings, want %d: %q", len(got), len(want), got)
	}
	for i, w := range want {
		if !strings.HasPrefix(got[i], w.prefix) || !strings.HasSuffix(got[i], w.suffix) {
			t.Errorf("warning %d = %q, want it to start %q and end %q", i, got[i], w.prefix, w.suffix)
		}
	}
}

// TestUnreadableMountsJudgesRootByTheModeBits pins that root gets no pass: the
// artifacts drop every capability, so the connector running as uid 0 -- the
// image's own user under runAs: default -- cannot read a 0600 file another uid
// owns any more than a non-root uid can. The platform gate checks on Linux
// only, where the engine sees the host's modes.
func TestUnreadableMountsJudgesRootByTheModeBits(t *testing.T) {
	skipOffUnix(t)
	if os.Getuid() == 0 {
		t.Skip("the test's files must belong to a uid other than root")
	}
	dir := t.TempDir()
	shut, open := filepath.Join(dir, "key.jks"), filepath.Join(dir, "trust.jks")
	writeMode(t, shut, 0o600)
	writeMode(t, open, 0o644)
	checks := []mountCheck{
		{label: "docker mounts tls.stores.client.existing.pkcs12", path: shut, kind: mountPrivate},
		{label: "docker mounts tls.stores.ca.existing.pkcs12", path: open, kind: mountPublic},
	}
	for _, c := range []struct {
		ra  spec.RunAsID
		who string
	}{
		{spec.RunAsID{Image: true}, "root, the image's own user (runAs: default)"},
		{spec.RunAsID{UID: 0, GID: 0}, "0:0"},
	} {
		got := sharedIDs(c.ra).unreadable("docker", checks)
		if len(got) != 1 || !strings.Contains(got[0], shut+" (mode 0600) is not readable by the connector, which runs as "+c.who+" with no capability") {
			t.Errorf("runAs %s: want one warning for the 0600 file naming %q, got %q", c.ra, c.who, got)
		}
		gated := unreadableMounts(sharedIDs(c.ra), "docker", checks)
		if (runtime.GOOS == "linux" && len(gated) != 1) || (runtime.GOOS != "linux" && gated != nil) {
			t.Errorf("runAs %s on %s: unreadableMounts = %q", c.ra, runtime.GOOS, gated)
		}
	}
}

// TestRootlessReaderSeesTheInvokersGroup pins rootless podman's mapping: a
// non-zero container uid never owns a host file, and container gid 0 is the
// invoking user's own group -- so a 0640 jar of the invoker's is readable
// through the group bits, a 0600 one is not, and a non-zero gid maps to no host
// group. Container root -- uid 0, or the image's own -- is the invoking user.
func TestRootlessReaderSeesTheInvokersGroup(t *testing.T) {
	skipOffUnix(t)
	dir := t.TempDir()
	group, private := filepath.Join(dir, "g.jar"), filepath.Join(dir, "p.jar")
	writeMode(t, group, 0o640)
	writeMode(t, private, 0o600)
	gi, _ := os.Stat(group)
	pi, _ := os.Stat(private)
	r := rootlessIDs(spec.RunAsID{UID: 1000, GID: 0})
	if !r.can(gi, 0o4) || r.can(pi, 0o4) {
		t.Errorf("rootless gid 0: 0640 readable = %v (want true), 0600 readable = %v (want false)", r.can(gi, 0o4), r.can(pi, 0o4))
	}
	if r2 := rootlessIDs(spec.RunAsID{UID: 1000, GID: 1000}); r2.gid != -1 || r2.uid != -1 || r2.can(gi, 0o4) {
		t.Errorf("rootless gid 1000 must map to no host group: %+v", r2)
	}
	// Container root, uid 0 or the image's own, is the invoking user.
	for _, ra := range []spec.RunAsID{{UID: 0, GID: 0}, {Image: true}} {
		if r3 := rootlessIDs(ra); r3.uid != os.Geteuid() || r3.gid != os.Getegid() || !r3.can(pi, 0o4) {
			t.Errorf("rootless %s must be the invoking user and read its 0600 file: %+v", ra, r3)
		}
	}
}

// fakeHostFiles is a read func over fixed file contents; a missing name is an
// unreadable file.
func fakeHostFiles(files map[string]string) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		if data, ok := files[name]; ok {
			return []byte(data), nil
		}
		return nil, os.ErrNotExist
	}
}

// currentUserName names the effective user, which is who rootless podman runs
// as and whom an administrator's usermod line must name, and never comes back
// empty: it falls back to the uid in decimal.
func TestCurrentUserNameIsTheEffectiveUser(t *testing.T) {
	euid := strconv.Itoa(os.Geteuid())
	want := euid
	if u, err := user.LookupId(euid); err == nil && u.Username != "" {
		want = u.Username
	}
	if got := currentUserName(); got == "" || got != want {
		t.Errorf("currentUserName() = %q, want %q", got, want)
	}
}

// missingStoreFiles refuses every bind-mounted store that is missing or a
// directory -- docker would mount, or once mounted, an empty directory in its
// place -- each naming the env.yaml key and the path, in mount order, and
// leaves a present file and libs.dir alone.
func TestMissingStoreFiles(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "ts.p12")
	writeMode(t, file, 0o644)
	asDir := filepath.Join(dir, "made-by-docker")
	if err := os.Mkdir(asDir, 0o755); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "gone.p12")
	store := func(p string) gen.HostMount { return gen.HostMount{Field: gen.StoreField("ts"), Path: p} }
	if errs := missingStoreFiles("docker", []gen.HostMount{store(file), {Field: gen.MountLibs, Path: missing}}); len(errs) != 0 {
		t.Errorf("a present store, and a libs dir left to the engine, pass: %v", errs)
	}
	errs := missingStoreFiles("docker", []gen.HostMount{store(missing), store(file), store(asDir)})
	wants := []string{
		"docker mounts tls.stores.ts.existing.pkcs12 " + missing + ", which does not exist: put the PKCS12 there, or fix the path",
		"docker mounts tls.stores.ts.existing.pkcs12 " + asDir + ", which is a directory, not a PKCS12 file",
	}
	if len(errs) != len(wants) {
		t.Fatalf("errs = %v, want one per bad source", errs)
	}
	for i, want := range wants {
		if !strings.Contains(errs[i].Error(), want) {
			t.Errorf("errs[%d] = %v, want %q", i, errs[i], want)
		}
	}
}

// A podman unit's bind mounts are read with the host's own ids when it is
// deployed as root, and through the subordinate ranges when rootless -- the
// reader deploy and validate both judge a libs directory by.
func TestPodmanReader(t *testing.T) {
	ra := spec.RunAsID{UID: 4242, GID: 4242}
	plan := gen.PodmanPlan{RunAs: ra}
	if got := podmanReader(plan, runner.QuadletScope{}); got != sharedIDs(ra) {
		t.Errorf("as root: reader = %+v, want the host's own ids", got)
	}
	if got := podmanReader(plan, runner.QuadletScope{UserMode: true}); got != rootlessIDs(ra) {
		t.Errorf("rootless: reader = %+v, want the subordinate ranges", got)
	}
}

// hostInfoJSON is the host section of `podman info`, as liveFake returns it.
func hostInfoJSON(cpus int, controllers ...string) string {
	quoted := make([]string, len(controllers))
	for i, c := range controllers {
		quoted[i] = strconv.Quote(c)
	}
	return fmt.Sprintf(`{"cgroupControllers":[%s],"cpus":%d}`, strings.Join(quoted, ","), cpus)
}

// liveFake answers the three podman calls a deploy or validate makes about the host -- the
// preflight `info`, `info --format {{json .Host}}` and `version` -- and records every call
// (its fake does). Anything else succeeds with "out". A test sets the fields before
// it runs the code under test, or after it builds the fake: the script reads them per call.
type liveFake struct {
	host       string
	hostErr    error
	version    string
	versionErr error
	infoErr    error // fails the engine check, the plain `podman info`

	fake *runnertest.Fake // the runner newLive built over this description
}

// newLive builds the recording runner (l.fake) that answers by l's fields, read on every
// call, and refuses Attach; it returns l.
func newLive(l *liveFake) *liveFake {
	l.fake = &runnertest.Fake{Script: l.script(), NoAttach: true}
	return l
}

// script answers by what each command is, behind defaultScript. A plain version goes
// through podmantest.Version; a version the test left empty, that is "unknown" or that
// fails is this fake's own rule.
func (l *liveFake) script() runnertest.Script {
	own := func(_ int, c runnertest.Call) runnertest.Reply {
		switch {
		case slices.Contains(c.Argv, "--format") && slices.Contains(c.Argv, "info"):
			return runnertest.Reply{Stdout: l.host, Err: l.hostErr}
		case slices.Contains(c.Argv, "version"):
			return runnertest.Reply{Stdout: l.version, Err: l.versionErr}
		case slices.Contains(c.Argv, "info") && l.infoErr != nil:
			return runnertest.Reply{Err: l.infoErr}
		}
		return runnertest.Reply{Stdout: "out"}
	}
	return func(n int, c runnertest.Call) runnertest.Reply {
		rest := defaultScript(own)
		if l.versionErr == nil && l.version != "" && l.version != "unknown" {
			rest = podmantest.Version(rest, l.version)
		}
		return rest(n, c)
	}
}

// argvs is the argv of every recorded call.
func (l *liveFake) argvs() [][]string {
	var out [][]string
	for _, c := range l.fake.Calls() {
		out = append(out, c.Argv)
	}
	return out
}

// liveClient is the podman client of the tests below, built over l with no output
// kept, as the deploy and validate paths build theirs (newPodman).
func liveClient(t *testing.T, l *liveFake) *podman.Client {
	t.Helper()
	pc, err := newPodman(l.fake, &spec.Podman{}, runner.QuadletScope{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return pc
}

// podmanRes builds a podman.resources block: memory and cpuset are the module's
// keys, and cpu the tool's own beside them.
func podmanRes(cpu, cpuset, memory string) spec.ContainerResources {
	return spec.ContainerResources{Resources: envblock.Resources{Memory: memory, CPUSet: cpuset}, CPU: cpu}
}

// TestPodmanResourceProblems walks podman.resources against what podman
// reports of the host. Rootless, each set key needs its controller delegated
// and the error says how; an empty list is cgroup v1. Either way a quota or
// core beyond the CPU count is an error, and rootful skips the controllers.
func TestPodmanResourceProblems(t *testing.T) {
	all := podmanRes("1.5", "0-3", "1g")
	for _, c := range []struct {
		name     string
		res      spec.ContainerResources
		host     runner.PodmanHostInfo
		rootless bool
		want     []string // one substring per expected error, in order
	}{
		{"every controller delegated", all, runner.PodmanHostInfo{CgroupControllers: []string{"cpu", "cpuset", "memory", "pids"}, CPUs: 4}, true, nil},
		{"memory controller missing", all, runner.PodmanHostInfo{CgroupControllers: []string{"cpu", "cpuset", "pids"}, CPUs: 4}, true,
			[]string{"podman.resources.memory needs the memory cgroup controller, which is not delegated to this user (delegated: cpu cpuset pids). Create /etc/systemd/system/user@.service.d/delegate.conf containing [Service] and Delegate=cpu cpuset io memory pids, run systemctl daemon-reload, and log in again; or remove podman.resources.memory"}},
		{"cpu and cpuset missing", all, runner.PodmanHostInfo{CgroupControllers: []string{"memory", "pids"}, CPUs: 4}, true,
			[]string{"podman.resources.cpu needs the cpu cgroup controller", "podman.resources.cpuset needs the cpuset cgroup controller"}},
		{"unset keys need no controller", podmanRes("", "", "1g"), runner.PodmanHostInfo{CgroupControllers: []string{"memory"}, CPUs: 4}, true, nil},
		{"cgroup v1 names every key set", all, runner.PodmanHostInfo{CPUs: 4}, true,
			[]string{"podman.resources.memory needs the memory cgroup controller, and this host reports none: it runs cgroup v1", "podman.resources.cpu needs the cpu cgroup controller, and this host reports none", "podman.resources.cpuset needs the cpuset cgroup controller, and this host reports none"}},
		{"cgroup v1 asks for cgroup v2", podmanRes("", "", "1g"), runner.PodmanHostInfo{CPUs: 4}, true,
			[]string{"Rootless limits need cgroup v2: switch the host to cgroup v2, or remove podman.resources.memory"}},
		{"rootful skips the controllers", all, runner.PodmanHostInfo{CPUs: 4}, false, nil},
		{"cpu above the host", podmanRes("4.5", "", ""), runner.PodmanHostInfo{CgroupControllers: []string{"cpu"}, CPUs: 4}, true,
			[]string{`podman.resources.cpu "4.5" asks for more CPUs than this host has (4): lower it to at most 4`}},
		{"cpu equal to the host", podmanRes("4", "", ""), runner.PodmanHostInfo{CgroupControllers: []string{"cpu"}, CPUs: 4}, true, nil},
		{"cpu above the host, rootful", podmanRes("8", "", ""), runner.PodmanHostInfo{CPUs: 4}, false,
			[]string{`podman.resources.cpu "8" asks for more CPUs than this host has (4)`}},
		{"cpuset range past the host", podmanRes("", "0-4", ""), runner.PodmanHostInfo{CgroupControllers: []string{"cpuset"}, CPUs: 4}, true,
			[]string{`podman.resources.cpuset "0-4" names CPU 4, but this host has CPUs 0-3: use only those`}},
		{"cpuset single core past the host", podmanRes("", "0,9", ""), runner.PodmanHostInfo{CPUs: 4}, false,
			[]string{`podman.resources.cpuset "0,9" names CPU 9, but this host has CPUs 0-3`}},
		{"cpuset last core of the host", podmanRes("", "3", ""), runner.PodmanHostInfo{CPUs: 4}, false, nil},
		{"unknown cpu count skips the range checks", podmanRes("64", "63", ""), runner.PodmanHostInfo{}, false, nil},
	} {
		errs := podmanResourceProblems(c.res, c.host, c.rootless)
		if len(errs) != len(c.want) {
			t.Errorf("%s: got %d errors, want %d: %v", c.name, len(errs), len(c.want), errs)
			continue
		}
		for i, w := range c.want {
			if !strings.Contains(errs[i].Error(), w) {
				t.Errorf("%s: error %d = %q, want %q in it", c.name, i, errs[i], w)
			}
		}
	}
}

// TestCpusetMax reads the highest core a cpuset list names, and -1 for
// nothing it can read.
func TestCpusetMax(t *testing.T) {
	for in, want := range map[string]int{"0": 0, "0-3": 3, "5,1-2": 5, "0-1,7-9": 9, "": -1, "x": -1, "1-": -1, "1,,2": -1} {
		if got := cpusetMax(in); got != want {
			t.Errorf("cpusetMax(%q) = %d, want %d", in, got, want)
		}
	}
}

// TestPodmanLiveChecks pins when podman is asked about the host and what each
// answer means: nothing is run unless env.yaml raises the question, one `info`
// answers for every resource key, one `version` for every extraHosts entry,
// a podman below the module's floor is an error when validating and a warning
// on deploy, and a probe that cannot run, or a version that cannot be told,
// is a warning, never an error.
func TestPodmanLiveChecks(t *testing.T) {
	infoArgv := []string{"podman", "info", "--format", "{{json .Host}}"}
	versionArgv := []string{"podman", "version", "--format", "{{.Client.Version}}"}
	hosts := []spec.ExtraHost{
		{IP: "10.0.0.5", Hostnames: []string{"mq1"}},
		{IP: spec.HostGateway, Hostnames: []string{"host.containers.internal"}},
	}
	rootless := runner.QuadletScope{UserMode: true}

	t.Run("nothing asked, nothing run", func(t *testing.T) {
		l := newLive(&liveFake{})
		errs, warns := podmanLiveChecks(liveClient(t, l), &spec.Podman{}, nil, rootless, true)
		if len(errs)+len(warns) != 0 || len(l.argvs()) != 0 {
			t.Errorf("errs=%v warns=%v calls=%v", errs, warns, l.argvs())
		}
	})
	t.Run("resources run one info", func(t *testing.T) {
		l := newLive(&liveFake{host: hostInfoJSON(4, "cpu", "memory")})
		p := &spec.Podman{Resources: podmanRes("1", "0", "1g")}
		errs, warns := podmanLiveChecks(liveClient(t, l), p, nil, rootless, false)
		if len(warns) != 0 || len(errs) != 1 || !strings.Contains(errs[0].Error(), "podman.resources.cpuset needs the cpuset cgroup controller") {
			t.Errorf("errs=%v warns=%v", errs, warns)
		}
		if len(l.argvs()) != 1 || !slices.Equal(l.argvs()[0], infoArgv) {
			t.Errorf("calls = %v, want one %v", l.argvs(), infoArgv)
		}
	})
	t.Run("rootful skips the controllers", func(t *testing.T) {
		l := newLive(&liveFake{host: hostInfoJSON(4)})
		p := &spec.Podman{Resources: podmanRes("", "", "1g")}
		if errs, warns := podmanLiveChecks(liveClient(t, l), p, nil, runner.QuadletScope{}, false); len(errs)+len(warns) != 0 {
			t.Errorf("errs=%v warns=%v", errs, warns)
		}
	})
	t.Run("an unreadable host is a warning", func(t *testing.T) {
		l := newLive(&liveFake{hostErr: fmt.Errorf("exit status 125")})
		p := &spec.Podman{Resources: podmanRes("", "", "1g")}
		errs, warns := podmanLiveChecks(liveClient(t, l), p, nil, rootless, false)
		if len(errs) != 0 || len(warns) != 1 || !strings.Contains(warns[0], "podman.resources was not checked against this host: podman info: ") || !strings.Contains(warns[0], "exit status 125") {
			t.Errorf("errs=%v warns=%v", errs, warns)
		}
	})
	t.Run("extraHosts below the floor is an error when validating", func(t *testing.T) {
		l := newLive(&liveFake{version: "5.2.1"})
		errs, warns := podmanLiveChecks(liveClient(t, l), &spec.Podman{}, hosts, rootless, true)
		if len(warns) != 0 || len(errs) != 1 || !strings.Contains(errs[0].Error(), "extraHosts: podman 5.2 is older than 5.3: a unit written for 5.3 may not load on this host; upgrade podman to 5.3 or newer; or remove extraHosts") {
			t.Errorf("errs=%v warns=%v", errs, warns)
		}
		if len(l.argvs()) != 1 || !slices.Equal(l.argvs()[0], versionArgv) {
			t.Errorf("one version call answers for every entry, got %v", l.argvs())
		}
	})
	t.Run("extraHosts below the floor is a warning on deploy", func(t *testing.T) {
		l := newLive(&liveFake{version: "4.9.4-rhel"})
		errs, warns := podmanLiveChecks(liveClient(t, l), &spec.Podman{}, hosts, rootless, false)
		if len(errs) != 0 || len(warns) != 1 || !strings.Contains(warns[0], "extraHosts: podman 4.9 is older than 5.3") || !strings.Contains(warns[0], "The deploy goes on") {
			t.Errorf("errs=%v warns=%v", errs, warns)
		}
	})
	t.Run("extraHosts from the floor passes", func(t *testing.T) {
		for _, v := range []string{"5.3.0", "v5.8.2", "6.0.0-rc1"} {
			l := newLive(&liveFake{version: v})
			if errs, warns := podmanLiveChecks(liveClient(t, l), &spec.Podman{}, hosts, rootless, true); len(errs)+len(warns) != 0 {
				t.Errorf("version %q: errs=%v warns=%v", v, errs, warns)
			}
		}
	})
	t.Run("an unreadable version is a warning", func(t *testing.T) {
		l := newLive(&liveFake{versionErr: fmt.Errorf("exit status 1")})
		errs, warns := podmanLiveChecks(liveClient(t, l), &spec.Podman{}, hosts, rootless, true)
		if len(errs) != 0 || len(warns) != 1 || !strings.Contains(warns[0], "extraHosts was not checked against this host's podman (the unit's AddHost= needs podman 5.3): podman version: exit status 1") {
			t.Errorf("errs=%v warns=%v", errs, warns)
		}
	})
	t.Run("a version that cannot be told is a warning", func(t *testing.T) {
		l := newLive(&liveFake{version: "unknown"})
		errs, warns := podmanLiveChecks(liveClient(t, l), &spec.Podman{}, hosts, rootless, true)
		if len(errs) != 0 || len(warns) != 1 || !strings.Contains(warns[0], "extraHosts was not checked against this host's podman (the unit's AddHost= needs podman 5.3): podman: the podman version could not be read") {
			t.Errorf("errs=%v warns=%v", errs, warns)
		}
	})
}

// podmanLiveEnv is a podman env.yaml carrying the given top-level and podman
// keys, with its workflow written beside it; it returns the env path.
func podmanLiveEnv(t *testing.T, top, podmanKeys string) string {
	t.Helper()
	dir := t.TempDir()
	filetest.Write(t, dir, "env.yaml", sharedEnv+top+podmanEnv()+podmanKeys)
	filetest.Write(t, dir, "10.yaml", validWF)
	return filepath.Join(dir, "env.yaml")
}

// TestDeployPodmanRefusesWhatTheHostCannotHonourBeforeAnyWrite pins that
// deploy asks podman about the host before it creates anything: with the
// controller missing, the exit is non-zero, the error says why, the only calls
// are the preflight and the one probe, and no unit is written.
func TestDeployPodmanRefusesWhatTheHostCannotHonourBeforeAnyWrite(t *testing.T) {
	for _, c := range []struct {
		name, top, keys string
		l               *liveFake
		want            string
		probe           []string
	}{
		{"memory controller missing", "", "  resources:\n    memory: 1g\n",
			newLive(&liveFake{host: hostInfoJSON(4, "cpu", "pids")}),
			"podman.resources.memory needs the memory cgroup controller", []string{"podman", "info", "--format", "{{json .Host}}"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := testApp(nil)
			quadletDir := podmanQuadletHome(t, &a)
			envPath := podmanLiveEnv(t, c.top, c.keys)
			var code int
			stderr := capturetest.Stderr(t, func() {
				code = dispatch([]string{"deploy", "--platform", "podman", "-e", envPath}, a.withRunner(c.l.fake))
			})
			if code == 0 || !strings.Contains(stderr, c.want) {
				t.Fatalf("exit = %d, want a refusal naming %q:\n%s", code, c.want, stderr)
			}
			if len(c.l.argvs()) != 2 || !slices.Equal(c.l.argvs()[0], []string{"podman", "info"}) || !slices.Equal(c.l.argvs()[1], c.probe) {
				t.Errorf("only the preflight and the probe may run, got %v", c.l.argvs())
			}
			if ents, err := os.ReadDir(quadletDir); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			} else if len(ents) != 0 {
				t.Errorf("no unit may be written on a refused deploy, got %d files", len(ents))
			}
		})
	}
}

// TestDeployPodmanBelowTheExtraHostsFloorWarnsAndGoesOn pins that a deploy
// with extraHosts on a podman below the module's floor warns and goes on past
// the check: the host's podman may take AddHost= all the same, and only a
// start tells.
func TestDeployPodmanBelowTheExtraHostsFloorWarnsAndGoesOn(t *testing.T) {
	a := testApp(nil)
	podmanQuadletHome(t, &a)
	envPath := podmanLiveEnv(t, "extraHosts:\n  - ip: 10.0.0.5\n    hostnames:\n      - mq1\n", "")
	l := newLive(&liveFake{version: "4.6.2"})
	stderr := capturetest.Stderr(t, func() {
		dispatch([]string{"deploy", "--platform", "podman", "-e", envPath}, a.withRunner(l.fake))
	})
	if !strings.Contains(stderr, "[warn] extraHosts: podman 4.6 is older than 5.3") || !strings.Contains(stderr, "The deploy goes on") {
		t.Errorf("a podman below the floor must be a warning on deploy:\n%s", stderr)
	}
	if strings.Contains(stderr, "[fail] extraHosts") {
		t.Errorf("a podman below the floor must not stop a deploy:\n%s", stderr)
	}
	if len(l.argvs()) <= 2 {
		t.Errorf("the deploy must go on past the version probe, got only %v", l.argvs())
	}
}

// TestValidateReportsPodmanHostProblems pins that validate reports the same
// errors deploy refuses on, and a podman below the extraHosts floor, in one
// run, and that a clean host passes.
func TestValidateReportsPodmanHostProblems(t *testing.T) {
	a := testApp(nil)
	podmanQuadletHome(t, &a)
	envPath := podmanLiveEnv(t, "extraHosts:\n  - ip: host-gateway\n    hostnames:\n      - host.docker.internal\n",
		"  resources:\n    memory: 1g\n    cpuset: \"0-9\"\n")
	l := newLive(&liveFake{host: hostInfoJSON(4, "cpu", "pids"), version: "4.6.2"})
	var code int
	stderr := capturetest.Stdout(t, func() { code = dispatch([]string{"validate", "-e", envPath}, a.withRunner(l.fake)) })
	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	for _, want := range []string{
		"podman.resources.memory needs the memory cgroup controller",
		"podman.resources.cpuset needs the cpuset cgroup controller",
		`podman.resources.cpuset "0-9" names CPU 9, but this host has CPUs 0-3`,
		"extraHosts: podman 4.6 is older than 5.3: a unit written for 5.3 may not load on this host; upgrade podman to 5.3 or newer; or remove extraHosts",
	} {
		if !strings.Contains(stderr, "[fail] podman host : "+want) {
			t.Errorf("validate does not report %q:\n%s", want, stderr)
		}
	}

	ok := newLive(&liveFake{host: hostInfoJSON(16, "cpu", "cpuset", "memory", "pids"), version: "5.8.2"})
	stderr = capturetest.Stdout(t, func() { code = dispatch([]string{"validate", "-e", envPath}, a.withRunner(ok.fake)) })
	if code != 0 {
		t.Errorf("a capable host: exit = %d, want 0:\n%s", code, stderr)
	}
}

// TestValidatePodmanNotAnsweringIsOneWarning pins that validate checks the engine once,
// before the first question to podman: a podman that does not answer is one warning with
// the client's error and hint (exit 0, since validate may run off the deploy host), and
// neither the host question nor the version question is then asked.
func TestValidatePodmanNotAnsweringIsOneWarning(t *testing.T) {
	a := testApp(nil)
	podmanQuadletHome(t, &a)
	envPath := podmanLiveEnv(t, "extraHosts:\n  - ip: host-gateway\n    hostnames:\n      - host.docker.internal\n",
		"  resources:\n    memory: 1g\n")
	l := newLive(&liveFake{infoErr: errors.New("exit status 125")})
	var code int
	out := capturetest.Stdout(t, func() { code = dispatch([]string{"validate", "-e", envPath}, a.withRunner(l.fake)) })
	if code != 0 {
		t.Errorf("exit = %d, want 0 (a warning, never an error):\n%s", code, out)
	}
	if n := strings.Count(out, "podman was not checked on this host"); n != 1 {
		t.Errorf("want one warning, got %d:\n%s", n, out)
	}
	for _, want := range []string{"[warn] podman host : podman was not checked on this host: ", "exit status 125"} {
		if !strings.Contains(out, want) {
			t.Errorf("the warning should carry %q:\n%s", want, out)
		}
	}
	if len(l.argvs()) != 1 || !slices.Equal(l.argvs()[0][len(l.argvs()[0])-1:], []string{"info"}) {
		t.Errorf("only the engine check may run, got %v", l.argvs())
	}
}

// TestValidatePodmanNotAnsweringSkipsTheSubIDQuestion is the same for a rootless unit on
// Linux with a numeric runAs: the id maps are not asked (so no error about them), the
// linger check, which asks logind, still runs and still fails the host when it should, and
// a spec with no question for podman makes no engine call at all.
func TestValidatePodmanNotAnsweringSkipsTheSubIDQuestion(t *testing.T) {
	for _, c := range []struct {
		name     string
		runAs    string
		r        *probeFake
		wantCode int
		wantWarn bool
	}{
		{"podman down, linger on", "1000:0", newProbe(&probeFake{infoErr: errors.New("exit status 125")}), 0, true},
		{"podman down, linger off still fails", "1000:0", newProbe(&probeFake{infoErr: errors.New("exit status 125"), linger: "no"}), 1, true},
		{"nothing to ask podman", "default", newProbe(&probeFake{infoErr: errors.New("exit status 125")}), 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := testApp(nil)
			useHost(&a, linuxHost(t.TempDir(), nil))
			code, out := runPodmanVerb(t, "validate", podmanEnv()+"  runAs: \""+c.runAs+"\"\n", a.withRunner(c.r.fake))
			if code != c.wantCode {
				t.Errorf("exit = %d, want %d:\n%s", code, c.wantCode, out)
			}
			if got := strings.Count(out, "podman was not checked on this host"); (got == 1) != c.wantWarn || got > 1 {
				t.Errorf("warnings = %d, want one: %v\n%s", got, c.wantWarn, out)
			}
			if c.r.idProbes() != 0 || strings.Contains(out, "cannot check podman.runAs") {
				t.Errorf("the id maps must not be asked of a podman that did not answer:\n%s", out)
			}
			if !c.r.ran("loginctl", "show-user") {
				t.Error("the linger check asks logind, not podman, and still runs")
			}
			if !c.wantWarn && c.r.ran("podman", "info") {
				t.Errorf("no engine call without a question for podman, got %v", c.r.fake.Calls())
			}
		})
	}
}

// TestValidatePodmanHostProbesAreOptional pins that validate on a spec that
// raises no host question runs nothing, however many podman sections it has.
func TestValidatePodmanHostProbesAreOptional(t *testing.T) {
	a := testApp(nil)
	podmanQuadletHome(t, &a)
	l := newLive(&liveFake{})
	var code int
	stderr := capturetest.Stderr(t, func() { code = dispatch([]string{"validate", "-e", podmanLiveEnv(t, "", "")}, a.withRunner(l.fake)) })
	if code != 0 || len(l.argvs()) != 0 {
		t.Errorf("exit = %d, calls = %v:\n%s", code, l.argvs(), stderr)
	}
}
