package spec

import (
	"errors"
	"strings"
	"testing"
)

// homeAt is a home directory lookup answering dir, counting its calls.
func homeAt(dir string, calls *int) func() (string, error) {
	return func() (string, error) {
		*calls++
		return dir, nil
	}
}

// TestLoadEnvExpandsEveryPathKey pins the ~ step of the load on every path
// key: workflows.dir, both libs.dir, kubernetes.contextFile, an existing
// store's pkcs12 and every file a created store is built from (certs as a list
// and as a mapping, each key entry's cert, chain and key, and jks). A
// backslash after the ~ becomes '/'.
func TestLoadEnvExpandsEveryPathKey(t *testing.T) {
	calls := 0
	e, err := LoadEnv([]byte(`workflows:
  dir: ~/flows
docker:
  libs:
    dir: ~/libs
podman:
  libs:
    dir: ~\plibs
kubernetes:
  name: solmq
  namespace: ns
  contextFile: ~/.kube/config
tls:
  stores:
    held:
      existing:
        pkcs12: ~/held.p12
    trust:
      create:
        certs:
        - ~/ca.pem
        jks: ~/old.jks
    named:
      create:
        certs:
          root: ~/root.pem
    id:
      create:
        keys:
        - cert: ~/c.pem
          chain:
          - ~/i.pem
          key: ~/c.key
    empty:
`), homeAt("/home/u", &calls))
	if err != nil {
		t.Fatalf("LoadEnv: %v", err)
	}
	id := e.TLS.Store("id").Create.Keys[0]
	for _, c := range []struct{ key, got, want string }{
		{"workflows.dir", e.Workflows.Dir, "/home/u/flows"},
		{"docker.libs.dir", e.Docker.Libs.Dir, "/home/u/libs"},
		{"podman.libs.dir", e.Podman.Libs.Dir, "/home/u/plibs"},
		{"kubernetes.contextFile", e.Kubernetes.ContextFile, "/home/u/.kube/config"},
		{"tls.stores.held.existing.pkcs12", e.TLS.Store("held").Path(), "/home/u/held.p12"},
		{"tls.stores.trust.create.certs[0]", e.TLS.Store("trust").Create.Certs.Items[0].File, "/home/u/ca.pem"},
		{"tls.stores.trust.create.jks", e.TLS.Store("trust").Create.JKS, "/home/u/old.jks"},
		{"tls.stores.named.create.certs[0]", e.TLS.Store("named").Create.Certs.Items[0].File, "/home/u/root.pem"},
		{"tls.stores.id.create.keys[0].cert", id.Cert, "/home/u/c.pem"},
		{"tls.stores.id.create.keys[0].chain[0]", id.Chain[0], "/home/u/i.pem"},
		{"tls.stores.id.create.keys[0].key", id.Key, "/home/u/c.key"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.key, c.got, c.want)
		}
	}
	if name := e.TLS.Store("named").Create.Certs.Items[0].Name; name != "root" {
		t.Errorf("an alias is a name, not a path: got %q", name)
	}
	if calls != 11 {
		t.Errorf("home was asked %d times, want once for each of the 11 paths", calls)
	}
}

// TestLoadEnvLeavesOtherValuesAsWritten pins that the ~ step is the only
// expansion: a path that does not start with ~ is untouched (a ~ further in
// included) and the home directory is never asked for, and a ${VAR} anywhere --
// in a path or in javaOptions -- is passed on as written.
func TestLoadEnvLeavesOtherValuesAsWritten(t *testing.T) {
	calls := 0
	e, err := LoadEnv([]byte(`docker:
  libs:
    dir: ${HOME}/libs
podman:
  libs:
    dir: ./a/~b
kubernetes:
  contextFile: /k/config
javaOptions:
  tool: -Xmx${HEAP:512m}
tls:
  stores:
    held:
      existing:
        pkcs12: C:\certs\held.p12
`), homeAt("/home/u", &calls))
	if err != nil {
		t.Fatalf("LoadEnv: %v", err)
	}
	for _, c := range []struct{ key, got, want string }{
		{"workflows.dir", e.Workflows.Dir, "."},
		{"docker.libs.dir", e.Docker.Libs.Dir, "${HOME}/libs"},
		{"podman.libs.dir", e.Podman.Libs.Dir, "./a/~b"},
		{"kubernetes.contextFile", e.Kubernetes.ContextFile, "/k/config"},
		{"javaOptions.tool", e.JavaOptions.Tool, "-Xmx${HEAP:512m}"},
		{"tls.stores.held.existing.pkcs12", e.TLS.Store("held").Path(), `C:\certs\held.p12`},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want it as written, %q", c.key, c.got, c.want)
		}
	}
	if calls != 0 {
		t.Errorf("home was asked %d times, want never: no path starts with ~", calls)
	}
}

// TestLoadEnvPathRefusals pins every way the ~ step fails: no home lookup
// given, a lookup that fails (the cause kept), and the ~user form. Every
// refusal is returned at once, each naming its key, and a decode error comes
// first, before any path is looked at.
func TestLoadEnvPathRefusals(t *testing.T) {
	doc := []byte("docker:\n  libs:\n    dir: ~/libs\nkubernetes:\n  contextFile: ~other/config\n")
	_, err := LoadEnv(doc, nil)
	if err == nil {
		t.Fatal("a ~ path with no home lookup must fail")
	}
	for _, want := range []string{
		"docker.libs.dir starts with '~'", "no home directory lookup was given",
		"kubernetes.contextFile starts with '~' followed by something other than a path separator",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should contain %q", err, want)
		}
	}
	if !errors.Is(err, errNoHome) {
		t.Errorf("error %q should wrap errNoHome", err)
	}

	cause := errors.New("no passwd entry")
	_, err = LoadEnv([]byte("workflows:\n  dir: ~/flows\n"), func() (string, error) { return "", cause })
	if err == nil || !errors.Is(err, cause) || !strings.Contains(err.Error(), "workflows.dir") {
		t.Errorf("error = %v, want workflows.dir named and the lookup's own error kept", err)
	}

	calls := 0
	_, err = LoadEnv([]byte("bogus: 1\ndocker:\n  libs:\n    dir: ~/libs\n"), homeAt("/home/u", &calls))
	if err == nil || !strings.Contains(err.Error(), "the key bogus is not one this tool reads here") || calls != 0 {
		t.Errorf("error = %v (home asked %d times), want the decode error and no path looked at", err, calls)
	}
}

// TestExpandPathsOnAnEmptyEnv pins that a hand-built Env with no section, no
// workflows block and no store has nothing to expand.
func TestExpandPathsOnAnEmptyEnv(t *testing.T) {
	if err := (&Env{}).ExpandPaths(nil); err != nil {
		t.Errorf("ExpandPaths on an empty Env = %v, want nil", err)
	}
}
