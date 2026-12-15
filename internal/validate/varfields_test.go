package validate

import (
	"os"
	"strings"
	"testing"

	"github.com/hafio/go-deploy-utility/envblock"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// varRef is the variable reference every VarFields row is set to.
const varRef = "${X}"

// varFieldsCtx is a run that passes every check while setting every key
// VarFields lists: all three platforms, Lint on, two workflows (a Solace
// source over TLS to an MQ target over TLS, and an MQ source to a Solace
// topic), each kind of store, both kinds of connection and an inline
// leaderElection session. Every connection is its own binder, so a value set
// on one side meets no other.
func varFieldsCtx() Context {
	solace := func(host, user, passEnv string) spec.Side {
		return spec.Side{System: spec.SystemSolace, Host: host, MsgVPN: "prod", ClientUser: user, ClientPassEnv: passEnv}
	}
	mq := func(conn, qm, user, passEnv string) spec.Side {
		return spec.Side{System: spec.SystemMQ, ConnName: conn, QueueManager: qm, Channel: "CH", User: user, PasswordEnv: passEnv}
	}
	withTLS := func(s spec.Side, alias string) spec.Side {
		s.Truststore, s.Keystore, s.KeyAlias = "ts", "ks", alias
		if s.System == spec.SystemMQ {
			s.TLS, s.Cipher = true, "TLS_AES_256_GCM_SHA384"
		}
		return s
	}
	dest := func(s spec.Side, kind, name string) spec.Side {
		s.DestKind, s.Dest = kind, name
		return s
	}
	sess := withTLS(solace("tcps://mgmt:55443", "m", "MGMT_PASSWORD"), "lc")

	d := &spec.Defaults{
		TLS: spec.TLSConfig{Stores: map[string]*spec.Store{
			"ts":  {PasswordEnv: "TS_PASSWORD", Existing: &spec.StoreExisting{PKCS12: "./t.p12"}},
			"ks":  {PasswordEnv: "KS_PASSWORD", Existing: &spec.StoreExisting{PKCS12: "./k.p12"}},
			"ca":  {PasswordEnv: "CA_PASSWORD", Create: certsOf("./ca.pem")},
			"id":  {PasswordEnv: "ID_PASSWORD", Create: &spec.StoreSources{Keys: []spec.KeySource{{Cert: "./id.pem", Chain: []string{"./int.pem"}, Key: "./id.key"}}}},
			"old": {PasswordEnv: "OLD_PASSWORD", Create: &spec.StoreSources{JKS: "./old.jks"}},
			"named": {PasswordEnv: "NAMED_PASSWORD", Create: &spec.StoreSources{Certs: spec.CertSources{
				Named: true, Items: []spec.CertSource{{Name: "root", File: "./root.pem"}},
			}}},
			"ext": {PasswordEnv: "EXT_PASSWORD", Existing: &spec.StoreExisting{Secret: &spec.StoreSecret{Name: "my-tls", Key: "ca.p12"}}},
		}},
		Syslog:     &spec.Syslog{Host: "logs.example.com", Port: 514, Protocol: spec.SyslogUDP},
		Management: spec.Management{Port: 8090, HealthShowDetails: "always"},
		Security:   spec.Security{Users: []spec.User{{Name: "ops", PasswordEnv: "OPS_PASSWORD", Roles: []string{"admin"}}}},
		LeaderElection: spec.LeaderElection{
			Present: true, Mode: spec.LeaderActiveStby, Queue: "mgmt-q", Session: &sess,
		},
		Connections: map[string]spec.Side{
			"edge": withTLS(solace("tcps://edge:55443", "e", "EDGE_PASSWORD"), "ec"),
			"qm":   withTLS(mq("q(1414)", "QM3", "q", "QM_PASSWORD"), "qc"),
		},
	}
	wfs := []spec.Workflow{
		wf("0.yaml",
			dest(withTLS(solace("tcps://b:55443", "u", "SOL_PASSWORD"), "sc"), spec.DestQueue, "Q.IN"),
			dest(withTLS(mq("h(1414)", "QM1", "u", "MQ_PASSWORD"), "mc"), spec.DestQueue, "MQ.OUT")),
		wf("1.yaml",
			dest(mq("h2(1414)", "QM2", "u", "MQ2_PASSWORD"), spec.DestQueue, "MQ.IN"),
			dest(solace("tcp://b2:55555", "u", "SOL2_PASSWORD"), spec.DestTopic, "evt/out")),
	}

	img := imageOf("solace/connector", "9.9")
	img.Registry, img.User, img.PassEnv = "ghcr.io", "svc", "REG_PASSWORD"

	k := kubeOK()
	k.CLI, k.ContextFile, k.Context = "kubectl", "./kc", "prod"
	k.ImagePullPolicy = "IfNotPresent"
	k.Resources.Memory, k.Resources.CPU = "1Gi", "500m"
	k.Placement.Spread = spec.SpreadPreferred
	k.Placement.NodeSelector = map[string]string{"zone": "a"}
	k.Placement.Tolerations = []spec.Toleration{{Key: "dedicated", Operator: "Equal", Value: "solace", Effect: "NoSchedule"}}
	k.Service = envblock.Service{Type: "ClusterIP", Ports: []envblock.ServicePort{{Name: "management", Port: 8090, Protocol: "TCP"}}}
	// The image block states a registry account above, so no pull Secret is
	// named here: the module refuses both together. The account stays, so the
	// image.user and image.pass rows run beside it.
	k.Secrets.Credentials.Existing = "my-creds"
	k.SecurityContext.RunAsUser, k.SecurityContext.FSGroup = "1000", "0"
	k.ContainerSecurity.RunAsUser, k.ContainerSecurity.RunAsGroup = "1000", "0"
	k.Libs = &spec.Libs{Download: &spec.LibsDownload{
		URLs:  []string{"https://repo.example.com/a.jar"},
		Image: envblock.ImageRef{Registry: "registry.local:5000", Name: "tools/busybox", Tag: "1.37"},
		PVC:   "libs-pvc",
	}}

	dk := dockerOK()
	dk.CLI, dk.Compose, dk.Context = "docker", "plugin", "prod"
	dk.ImagePullPolicy, dk.RunAs = "missing", spec.DefaultRunAs
	dk.Network.Mode = "bridge"
	dk.Resources = res("1g", "0-1", "1.5")
	dk.Libs = &spec.LibsMount{Dir: "./libs"}

	pm := podmanOK()
	pm.Restart, pm.ImagePullPolicy, pm.RunAs = "always", "missing", spec.DefaultRunAs
	pm.Network.Mode = "bridge"
	pm.Resources = res("1g", "0-1", "1.5")
	pm.Libs = &spec.LibsMount{Dir: "./libs"}

	return Context{
		Workflows: wfs, Defaults: d, Image: img, Timezone: "UTC",
		JavaOptions: &spec.JavaOptions{Tool: "-Xmx512m", JDK: "-Dfile.encoding=UTF-8"},
		ExtraHosts:  []spec.ExtraHost{{IP: "10.0.0.5", Hostnames: []string{"mq1"}}},
		Kube:        k, CheckKubernetes: true,
		Docker: dk, CheckDocker: true,
		Podman: pm, CheckPodman: true,
		Lint: true,
	}
}

// varSetter sets one VarFields key of a varFieldsCtx run to varRef. A key Run
// never reads (workflows.dir and workflows.file_pattern, which only the folder
// scan reads) checks instead that env.yaml keeps the value as written.
type varSetter func(t *testing.T, c *Context)

// varFieldSetters is one setter per VarFields row, keyed by the row's key.
func varFieldSetters() map[string]varSetter {
	s := map[string]varSetter{}
	parsed := func(key, doc string, got func(*spec.Env) string) {
		s[key] = func(t *testing.T, _ *Context) {
			env, err := spec.ParseEnv([]byte(doc))
			if err != nil {
				t.Fatalf("ParseEnv: %v", err)
			}
			if v := got(env); v != varRef {
				t.Errorf("%s = %q, want %q kept as written", key, v, varRef)
			}
		}
	}
	parsed("workflows.dir", "workflows:\n  dir: ${X}\n", func(e *spec.Env) string { return e.Workflows.Dir })
	parsed("workflows.file_pattern", "workflows:\n  file_pattern: ${X}\n", func(e *spec.Env) string { return e.Workflows.FilePattern })

	set := func(key string, edit func(c *Context)) {
		s[key] = func(_ *testing.T, c *Context) { edit(c) }
	}
	store := func(c *Context, name string) *spec.Store { return c.Defaults.TLS.Stores[name] }

	set("image.registry", func(c *Context) { c.Image.Registry = varRef })
	set("image.name", func(c *Context) { c.Image.Name = varRef })
	set("image.tag", func(c *Context) { c.Image.Tag = varRef })
	set("image.user", func(c *Context) { c.Image.User = varRef })
	set("image.pass", func(c *Context) { c.Image.Pass, c.Image.PassEnv = varRef, "" })
	set("image.userEnv", func(c *Context) { c.Image.User, c.Image.UserEnv = "", varRef })
	set("image.passEnv", func(c *Context) { c.Image.PassEnv = varRef })
	set("timezone", func(c *Context) { c.Timezone = varRef })
	set("javaOptions.tool", func(c *Context) { c.JavaOptions.Tool = varRef })
	set("javaOptions.jdk", func(c *Context) { c.JavaOptions.JDK = varRef })
	set("extraHosts[i].ip", func(c *Context) { c.ExtraHosts[0].IP = varRef })
	set("extraHosts[i].hostnames[j]", func(c *Context) { c.ExtraHosts[0].Hostnames[0] = varRef })

	set("tls.stores.<name>.password", func(c *Context) { st := store(c, "ts"); st.Password, st.PasswordEnv = varRef, "" })
	set("tls.stores.<name>.password-env", func(c *Context) { store(c, "ts").PasswordEnv = varRef })
	set("tls.stores.<name>.create.certs[i]", func(c *Context) { store(c, "ca").Create.Certs.Items[0].File = varRef })
	set("tls.stores.<name>.create.certs.<alias>", func(c *Context) { store(c, "named").Create.Certs.Items[0].File = varRef })
	set("tls.stores.<name>.create.keys[i].cert", func(c *Context) { store(c, "id").Create.Keys[0].Cert = varRef })
	set("tls.stores.<name>.create.keys[i].chain[j]", func(c *Context) { store(c, "id").Create.Keys[0].Chain[0] = varRef })
	set("tls.stores.<name>.create.keys[i].key", func(c *Context) { store(c, "id").Create.Keys[0].Key = varRef })
	set("tls.stores.<name>.create.jks", func(c *Context) { store(c, "old").Create.JKS = varRef })
	set("tls.stores.<name>.existing.pkcs12", func(c *Context) { store(c, "ts").Existing.PKCS12 = varRef })
	set("tls.stores.<name>.existing.secret.name", func(c *Context) { store(c, "ext").Existing.Secret.Name = varRef })
	set("tls.stores.<name>.existing.secret.key", func(c *Context) { store(c, "ext").Existing.Secret.Key = varRef })

	set("logging.syslog.host", func(c *Context) { c.Defaults.Syslog.Host = varRef })
	set("logging.syslog.protocol", func(c *Context) { c.Defaults.Syslog.Protocol = varRef })
	set("management.health-show-details", func(c *Context) { c.Defaults.Management.HealthShowDetails = varRef })
	set("security.users[i].name", func(c *Context) { c.Defaults.Security.Users[0].Name = varRef })
	set("security.users[i].password", func(c *Context) {
		u := &c.Defaults.Security.Users[0]
		u.Password, u.PasswordEnv = varRef, ""
	})
	set("security.users[i].password-env", func(c *Context) { c.Defaults.Security.Users[0].PasswordEnv = varRef })
	set("security.users[i].roles[j]", func(c *Context) { c.Defaults.Security.Users[0].Roles[0] = varRef })

	set("leaderElection.mode", func(c *Context) { c.Defaults.LeaderElection.Mode = varRef })
	set("leaderElection.queue", func(c *Context) { c.Defaults.LeaderElection.Queue = varRef })
	set("leaderElection.conn-ref", func(c *Context) {
		c.Defaults.Connections[varRef] = c.Defaults.Connections["edge"]
		c.Defaults.LeaderElection.ConnRef, c.Defaults.LeaderElection.Session = varRef, nil
	})

	// The connection fields, set on the leaderElection session, on a
	// connection and on a workflow side alike.
	solaceFields := map[string]func(*spec.Side){
		"host":                func(s *spec.Side) { s.Host = "tcps://" + varRef },
		"msg-vpn":             func(s *spec.Side) { s.MsgVPN = varRef },
		"client-username":     func(s *spec.Side) { s.ClientUser, s.ClientUserEnv = varRef, "" },
		"client-username-env": func(s *spec.Side) { s.ClientUser, s.ClientUserEnv = "", varRef },
		"client-password":     func(s *spec.Side) { s.ClientPass, s.ClientPassEnv = varRef, "" },
		"client-password-env": func(s *spec.Side) { s.ClientPass, s.ClientPassEnv = "", varRef },
		"key-alias":           func(s *spec.Side) { s.KeyAlias = varRef },
		"truststore":          func(s *spec.Side) { s.Truststore = varRef },
		"keystore":            func(s *spec.Side) { s.Keystore = varRef },
	}
	mqFields := map[string]func(*spec.Side){
		"conn-name":     func(s *spec.Side) { s.ConnName = varRef + "(1414)" },
		"queue-manager": func(s *spec.Side) { s.QueueManager = varRef },
		"channel":       func(s *spec.Side) { s.Channel = varRef },
		"user":          func(s *spec.Side) { s.User, s.UserEnv = varRef, "" },
		"user-env":      func(s *spec.Side) { s.User, s.UserEnv = "", varRef },
		"password":      func(s *spec.Side) { s.Password, s.PasswordEnv = varRef, "" },
		"password-env":  func(s *spec.Side) { s.Password, s.PasswordEnv = "", varRef },
		"cipher":        func(s *spec.Side) { s.Cipher = varRef },
		"key-alias":     func(s *spec.Side) { s.KeyAlias = varRef },
		"truststore":    func(s *spec.Side) { s.Truststore = varRef },
		"keystore":      func(s *spec.Side) { s.Keystore = varRef },
	}
	conn := func(c *Context, name string, edit func(*spec.Side)) {
		side := c.Defaults.Connections[name]
		edit(&side)
		c.Defaults.Connections[name] = side
	}
	for field, edit := range solaceFields {
		set("leaderElection.session."+field, func(c *Context) { edit(c.Defaults.LeaderElection.Session) })
		set("connections.<name>.solace."+field, func(c *Context) { conn(c, "edge", edit) })
		set("<side>.solace."+field, func(c *Context) { edit(&c.Workflows[0].Source) })
	}
	for field, edit := range mqFields {
		set("connections.<name>.mq."+field, func(c *Context) { conn(c, "qm", edit) })
		set("<side>.mq."+field, func(c *Context) { edit(&c.Workflows[0].Target) })
	}
	set("<side>.solace.conn-ref", func(c *Context) {
		c.Defaults.Connections[varRef] = c.Defaults.Connections["edge"]
		c.Workflows[0].Source = spec.Side{System: spec.SystemSolace, ConnRef: varRef, DestKind: spec.DestQueue, Dest: "Q.IN"}
	})
	set("<side>.solace.queue", func(c *Context) { c.Workflows[0].Source.Dest = varRef })
	set("<side>.solace.topic", func(c *Context) { c.Workflows[1].Target.Dest = varRef })
	set("<side>.mq.conn-ref", func(c *Context) {
		c.Defaults.Connections[varRef] = c.Defaults.Connections["qm"]
		c.Workflows[0].Target = spec.Side{System: spec.SystemMQ, ConnRef: varRef, DestKind: spec.DestQueue, Dest: "MQ.OUT"}
	})
	set("<side>.mq.queue", func(c *Context) { c.Workflows[0].Target.Dest = varRef })
	set("<side>.mq.topic", func(c *Context) { c.Workflows[0].Target.DestKind, c.Workflows[0].Target.Dest = spec.DestTopic, varRef })

	set("kubernetes.cli", func(c *Context) { c.Kube.CLI = varRef })
	set("kubernetes.contextFile", func(c *Context) { c.Kube.ContextFile = varRef })
	set("kubernetes.context", func(c *Context) { c.Kube.Context = varRef })
	set("kubernetes.name", func(c *Context) { c.Kube.Name = varRef })
	set("kubernetes.namespace", func(c *Context) { c.Kube.Namespace = varRef })
	set("kubernetes.imagePullPolicy", func(c *Context) { c.Kube.ImagePullPolicy = varRef })
	set("kubernetes.resources.memory", func(c *Context) { c.Kube.Resources.Memory = varRef })
	set("kubernetes.resources.cpu", func(c *Context) { c.Kube.Resources.CPU = varRef })
	set("kubernetes.placement.spread", func(c *Context) { c.Kube.Placement.Spread = varRef })
	set("kubernetes.placement.nodeSelector.<label>", func(c *Context) { c.Kube.Placement.NodeSelector["zone"] = varRef })
	set("kubernetes.placement.tolerations[i].key", func(c *Context) { c.Kube.Placement.Tolerations[0].Key = varRef })
	set("kubernetes.placement.tolerations[i].operator", func(c *Context) { c.Kube.Placement.Tolerations[0].Operator = varRef })
	set("kubernetes.placement.tolerations[i].value", func(c *Context) { c.Kube.Placement.Tolerations[0].Value = varRef })
	set("kubernetes.placement.tolerations[i].effect", func(c *Context) { c.Kube.Placement.Tolerations[0].Effect = varRef })
	set("kubernetes.service.type", func(c *Context) { c.Kube.Service.Type = varRef })
	set("kubernetes.service.ports[i].name", func(c *Context) { c.Kube.Service.Ports[0].Name = varRef })
	set("kubernetes.service.ports[i].protocol", func(c *Context) { c.Kube.Service.Ports[0].Protocol = varRef })
	set("kubernetes.secrets.credentials.existing", func(c *Context) { c.Kube.Secrets.Credentials.Existing = varRef })
	set("kubernetes.secrets.imagePull.existing", func(c *Context) { c.Kube.Secrets.ImagePull.Existing = varRef })
	set("kubernetes.securityContext.runAsUser", func(c *Context) { c.Kube.SecurityContext.RunAsUser = varRef })
	set("kubernetes.securityContext.fsGroup", func(c *Context) { c.Kube.SecurityContext.FSGroup = varRef })
	set("kubernetes.containerSecurity.runAsUser", func(c *Context) { c.Kube.ContainerSecurity.RunAsUser = varRef })
	set("kubernetes.containerSecurity.runAsGroup", func(c *Context) { c.Kube.ContainerSecurity.RunAsGroup = varRef })
	pvc := func(c *Context, create *spec.PVCCreate, existing string) {
		c.Kube.Libs = &spec.Libs{PVC: &spec.LibsPVC{Create: create, Existing: existing}}
	}
	set("kubernetes.libs.pvc.existing", func(c *Context) { pvc(c, nil, varRef) })
	set("kubernetes.libs.pvc.create.storage", func(c *Context) {
		pvc(c, &spec.PVCCreate{Storage: varRef, NFS: spec.NFS{Server: "nfs1", Path: "/libs"}}, "")
	})
	set("kubernetes.libs.pvc.create.nfs.server", func(c *Context) {
		pvc(c, &spec.PVCCreate{Storage: "1Gi", NFS: spec.NFS{Server: varRef, Path: "/libs"}}, "")
	})
	set("kubernetes.libs.pvc.create.nfs.path", func(c *Context) {
		pvc(c, &spec.PVCCreate{Storage: "1Gi", NFS: spec.NFS{Server: "nfs1", Path: varRef}}, "")
	})
	set("kubernetes.libs.download.urls[i]", func(c *Context) { c.Kube.Libs.Download.URLs[0] = "https://repo.example.com/" + varRef + ".jar" })
	set("kubernetes.libs.download.image.registry", func(c *Context) { c.Kube.Libs.Download.Image.Registry = varRef })
	set("kubernetes.libs.download.image.name", func(c *Context) { c.Kube.Libs.Download.Image.Name = varRef })
	set("kubernetes.libs.download.image.tag", func(c *Context) { c.Kube.Libs.Download.Image.Tag = varRef })
	set("kubernetes.libs.download.pvc", func(c *Context) { c.Kube.Libs.Download.PVC = varRef })

	set("docker.cli", func(c *Context) { c.Docker.CLI = varRef })
	set("docker.compose", func(c *Context) { c.Docker.Compose = varRef })
	set("docker.context", func(c *Context) { c.Docker.Context = varRef })
	set("docker.projectName", func(c *Context) { c.Docker.ProjectName = varRef })
	set("docker.name", func(c *Context) { c.Docker.Name = varRef })
	set("docker.restart", func(c *Context) { c.Docker.Restart = varRef })
	set("docker.imagePullPolicy", func(c *Context) { c.Docker.ImagePullPolicy = varRef })
	set("docker.runAs", func(c *Context) { c.Docker.RunAs = varRef })
	set("docker.network.mode", func(c *Context) { c.Docker.Network.Mode = varRef })
	set("docker.network.ports[i]", func(c *Context) { c.Docker.Network.Ports[0] = varRef })
	set("docker.resources.memory", func(c *Context) { c.Docker.Resources.Memory = varRef })
	set("docker.resources.cpu", func(c *Context) { c.Docker.Resources.CPU = varRef })
	set("docker.resources.cpuset", func(c *Context) { c.Docker.Resources.CPUSet = varRef })
	set("docker.libs.dir", func(c *Context) { c.Docker.Libs.Dir = varRef })
	set("podman.cli", func(c *Context) { c.Podman.CLI = varRef })
	set("podman.name", func(c *Context) { c.Podman.Name = varRef })
	set("podman.restart", func(c *Context) { c.Podman.Restart = varRef })
	set("podman.imagePullPolicy", func(c *Context) { c.Podman.ImagePullPolicy = varRef })
	set("podman.runAs", func(c *Context) { c.Podman.RunAs = varRef })
	set("podman.network.mode", func(c *Context) { c.Podman.Network.Mode = varRef })
	set("podman.network.ports[i]", func(c *Context) { c.Podman.Network.Ports[0] = varRef })
	set("podman.resources.memory", func(c *Context) { c.Podman.Resources.Memory = varRef })
	set("podman.resources.cpu", func(c *Context) { c.Podman.Resources.CPU = varRef })
	set("podman.resources.cpuset", func(c *Context) { c.Podman.Resources.CPUSet = varRef })
	set("podman.libs.dir", func(c *Context) { c.Podman.Libs.Dir = varRef })
	return s
}

// TestVarFieldsRefusedExactlyWhenMarked holds every VarFields row to Run: the
// fixture passes, and with the row's key set to ${X} it is refused exactly when
// the row says Refused. Every row has a setter and every setter a row, so a key
// added to the table without a case, or a case left over from a removed key,
// fails here.
func TestVarFieldsRefusedExactlyWhenMarked(t *testing.T) {
	if errs, _ := Run(varFieldsCtx()); len(errs) != 0 {
		t.Fatalf("the fixture must pass before any key is set, got %v", errs)
	}
	setters := varFieldSetters()
	rows := map[string]bool{}
	for _, f := range VarFields {
		if rows[f.Key] {
			t.Errorf("VarFields lists %s twice", f.Key)
		}
		rows[f.Key] = true
		set, ok := setters[f.Key]
		if !ok {
			t.Errorf("VarFields row %s has no setter in varFieldSetters", f.Key)
			continue
		}
		t.Run(f.Key, func(t *testing.T) {
			ctx := varFieldsCtx()
			set(t, &ctx)
			errs, _ := Run(ctx)
			if got := len(errs) > 0; got != f.Refused {
				t.Errorf("%s = %s: refused = %v, want %v (errors: %v)", f.Key, varRef, got, f.Refused, errs)
			}
		})
	}
	for key := range setters {
		if !rows[key] {
			t.Errorf("varFieldSetters sets %s, which VarFields does not list", key)
		}
	}
}

// TestVarFieldsDocsInSync pins the table in docs/configuration.md section 3,
// between the var-fields markers, to VarFields: the same keys, in the same
// order, each with its verdict -- "refused" or "passed on".
func TestVarFieldsDocsInSync(t *testing.T) {
	raw, err := os.ReadFile("../../docs/configuration.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	const begin, end = "<!-- var-fields:begin -->", "<!-- var-fields:end -->"
	i, j := strings.Index(doc, begin), strings.Index(doc, end)
	if i < 0 || j < i {
		t.Fatalf("docs/configuration.md has no %s ... %s section", begin, end)
	}
	type row struct{ key, verdict string }
	var got []row
	for _, line := range strings.Split(doc[i+len(begin):j], "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "| "), "|")
		if len(cells) != 2 {
			t.Errorf("table row %q does not have two cells", line)
			continue
		}
		got = append(got, row{strings.Trim(strings.TrimSpace(cells[0]), "`"), strings.TrimSpace(cells[1])})
	}
	want := make([]row, 0, len(VarFields))
	for _, f := range VarFields {
		verdict := "passed on"
		if f.Refused {
			verdict = "refused"
		}
		want = append(want, row{f.Key, verdict})
	}
	for n := 0; n < len(got) || n < len(want); n++ {
		switch {
		case n >= len(got):
			t.Errorf("docs table ends before %s (%s)", want[n].key, want[n].verdict)
		case n >= len(want):
			t.Errorf("docs table lists %s, which VarFields does not", got[n].key)
		case got[n] != want[n]:
			t.Errorf("docs table row %d is %s (%s), want %s (%s)", n+1, got[n].key, got[n].verdict, want[n].key, want[n].verdict)
		}
	}
}
