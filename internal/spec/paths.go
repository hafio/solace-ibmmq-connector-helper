package spec

import (
	"errors"
	"strconv"

	"github.com/hafio/go-deploy-utility/tilde"
)

// errNoHome is what the ~ step reports when the caller gave it no way to find
// the home directory.
var errNoHome = errors.New("no home directory lookup was given")

// ExpandPaths expands a leading ~ in every path key of e through tilde.Expand,
// with the home directory home returns: workflows.dir, docker.libs.dir,
// podman.libs.dir, kubernetes.contextFile, and every file a tls store names
// (existing.pkcs12, and create's certs, keys and jks). Nothing else is
// expanded: a ${VAR} anywhere is passed on as written, and a field with a
// grammar refuses it with its own error. home is called only when a path
// starts with ~, and a nil home fails such a path. Every refusal is returned,
// joined.
func (e *Env) ExpandPaths(home func() (string, error)) error {
	if home == nil {
		home = func() (string, error) { return "", errNoHome }
	}
	var errs []error
	expand := func(field string, p *string) {
		out, err := tilde.Expand(field, *p, home)
		if err != nil {
			errs = append(errs, err)
			return
		}
		*p = out
	}
	if e.Workflows != nil {
		expand("workflows.dir", &e.Workflows.Dir)
	}
	if d := e.Docker; d != nil && d.Libs != nil {
		expand("docker.libs.dir", &d.Libs.Dir)
	}
	if p := e.Podman; p != nil && p.Libs != nil {
		expand("podman.libs.dir", &p.Libs.Dir)
	}
	if k := e.Kubernetes; k != nil {
		expand("kubernetes.contextFile", &k.ContextFile)
	}
	for _, name := range e.TLS.StoreNames() {
		st := e.TLS.Stores[name]
		if st == nil {
			continue
		}
		at := "tls.stores." + name
		if st.Existing != nil {
			expand(at+".existing.pkcs12", &st.Existing.PKCS12)
		}
		if c := st.Create; c != nil {
			for i := range c.Certs.Items {
				expand(at+".create.certs["+strconv.Itoa(i)+"]", &c.Certs.Items[i].File)
			}
			for i := range c.Keys {
				k := &c.Keys[i]
				entry := at + ".create.keys[" + strconv.Itoa(i) + "]"
				expand(entry+".cert", &k.Cert)
				for j := range k.Chain {
					expand(entry+".chain["+strconv.Itoa(j)+"]", &k.Chain[j])
				}
				expand(entry+".key", &k.Key)
			}
			expand(at+".create.jks", &c.JKS)
		}
	}
	return errors.Join(errs...)
}
