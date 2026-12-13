package validate

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/hafio/go-deploy-utility/envblock"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

func wfOK() []spec.Workflow {
	return []spec.Workflow{wf("x.yaml", vSolace("Q", spec.DestQueue, ""), vMQ("M", spec.DestQueue, false))}
}

// vSolacePlainTCP is vSolace but with a plain tcp:// host (no TLS) -- for
// exercising the selectsStores negative path, where no side has a tcps:// Solace host.
func vSolacePlainTCP(dest, kind string) spec.Side {
	return spec.Side{System: spec.SystemSolace, Host: "tcp://b:55443", MsgVPN: "prod",
		ClientUser: "u", ClientPassEnv: "SOLACE_CLIENT_PASSWORD", DestKind: kind, Dest: dest}
}

func TestCheckSideMQMissingFields(t *testing.T) {
	m := spec.Side{System: spec.SystemMQ, DestKind: spec.DestQueue, Dest: "Q"}
	errs, _ := Run(Context{Workflows: []spec.Workflow{wf("x.yaml", vSolace("Q", spec.DestQueue, ""), m)}, Defaults: &spec.Defaults{}})
	for _, sub := range []string{"missing 'conn-name'", "missing 'queue-manager'", "missing 'channel'"} {
		if !hasErr(errs, sub) {
			t.Errorf("want %q, got %v", sub, errs)
		}
	}
	// user/password are optional (cert-based or channel auth) — never flagged missing.
	for _, sub := range []string{"missing 'user'", "missing 'password'"} {
		if hasErr(errs, sub) {
			t.Errorf("user/password are optional; did not want %q, got %v", sub, errs)
		}
	}
}

func TestCheckSideSolaceMissingAndBadScheme(t *testing.T) {
	empty := spec.Side{System: spec.SystemSolace, DestKind: spec.DestQueue, Dest: "Q"}
	errs, _ := Run(Context{Workflows: []spec.Workflow{wf("x.yaml", empty, vMQ("M", spec.DestQueue, false))}, Defaults: &spec.Defaults{}})
	for _, sub := range []string{"missing 'host'", "missing 'msg-vpn'"} {
		if !hasErr(errs, sub) {
			t.Errorf("want %q, got %v", sub, errs)
		}
	}
	// client-username/client-password are optional (cert-only/OAuth auth) — never flagged missing.
	for _, sub := range []string{"missing 'client-username'", "missing 'client-password'"} {
		if hasErr(errs, sub) {
			t.Errorf("client credentials are optional; did not want %q, got %v", sub, errs)
		}
	}
	bad := spec.Side{System: spec.SystemSolace, Host: "http://x", MsgVPN: "v", ClientUser: "u", ClientPass: "p", DestKind: spec.DestQueue, Dest: "Q"}
	errs2, _ := Run(Context{Workflows: []spec.Workflow{wf("x.yaml", bad, vMQ("M", spec.DestQueue, false))}, Defaults: &spec.Defaults{}})
	if !hasErr(errs2, "must start with tcp:// or tcps://") {
		t.Errorf("want scheme error, got %v", errs2)
	}
}

func TestSolaceKeyAliasRequiresTCPSAndKeystore(t *testing.T) {
	s := spec.Side{System: spec.SystemSolace, Host: "tcp://x", MsgVPN: "v", ClientUser: "u", ClientPass: "p", KeyAlias: "a", Truststore: "ts", Keystore: "ks", DestKind: spec.DestQueue, Dest: "Q"}
	errs, _ := Run(Context{Workflows: []spec.Workflow{wf("x.yaml", s, vMQ("M", spec.DestQueue, false))}, Defaults: defsWithStores()})
	for _, want := range []string{
		"source solace: key-alias (mTLS) requires a tcps:// host",
		"source solace: truststore/keystore select TLS stores, which need a tcps:// host",
	} {
		if !hasErr(errs, want) {
			t.Errorf("want %q, got %v", want, errs)
		}
	}
	// key-alias without a keystore selection is pinned by TestKeyAliasNeedsKeystore (validate_test.go).
}

func TestMQKeyAliasRequiresKeystore(t *testing.T) {
	m := vMQ("M", spec.DestQueue, true)
	m.KeyAlias = "mc"
	errs, _ := Run(Context{Workflows: []spec.Workflow{wf("x.yaml", vSolace("Q", spec.DestQueue, ""), m)}, Defaults: &spec.Defaults{}})
	if !hasErr(errs, `target mq: key-alias "mc" selects a key from a keystore, but no keystore is selected; add keystore: <store>`) {
		t.Errorf("want keystore error, got %v", errs)
	}
}

// TestMQStoreSelectionRequiresTLS pins that an MQ side selecting a store must
// opt into TLS: without tls: true there is no bundle to put the store in.
func TestMQStoreSelectionRequiresTLS(t *testing.T) {
	m := vMQ("M", spec.DestQueue, false)
	m.Truststore = "ts"
	errs, _ := Run(Context{Workflows: []spec.Workflow{wf("x.yaml", vSolace("Q", spec.DestQueue, ""), m)}, Defaults: defsWithStores()})
	if !hasErr(errs, "target mq: truststore/keystore require 'tls: true'") {
		t.Errorf("want tls requirement, got %v", errs)
	}
}

// TestStoreSelectionMustBeDefined pins that a selector names a tls.stores
// entry, and the message lists the defined ones.
func TestStoreSelectionMustBeDefined(t *testing.T) {
	m := vMQ("M", spec.DestQueue, true)
	m.Truststore = "mq-ca"
	s := vSolace("Q", spec.DestQueue, "")
	s.Keystore = "nope"
	errs, _ := Run(Context{Workflows: []spec.Workflow{wf("x.yaml", s, m)}, Defaults: defsWithStores()})
	for _, want := range []string{
		`target mq: truststore "mq-ca" is not defined under tls.stores (defined: ks, ts); add it or fix the name`,
		`source solace: keystore "nope" is not defined under tls.stores (defined: ks, ts); add it or fix the name`,
	} {
		if !hasErr(errs, want) {
			t.Errorf("want %q, got %v", want, errs)
		}
	}
	if errs, _ := Run(Context{Workflows: []spec.Workflow{wf("x.yaml", vSolace("Q", spec.DestQueue, ""), m)}, Defaults: &spec.Defaults{}}); !hasErr(errs, "(defined: none)") {
		t.Errorf("with no stores the message says none are defined, got %v", errs)
	}
}

// TestCheckKubeRequiredAndReplicas pins the two halves of a kubernetes section
// with neither name nor namespace and three replicas: the name and namespace
// are the module's required keys (Shared), and one replica under standalone is
// the tool's own rule, after it. Under an active mode the replicas pass.
func TestCheckKubeRequiredAndReplicas(t *testing.T) {
	three := 3
	k := &spec.Kubernetes{Replicas: &three}
	errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: k, CheckKubernetes: true})
	for _, sub := range []string{"env.yaml: kubernetes.name: is empty: state it", "env.yaml: kubernetes.namespace: is empty: state it"} {
		if !hasErr(errs, sub) {
			t.Errorf("want %q, got %v", sub, errs)
		}
	}
	if want := "env.yaml: leaderElection.mode standalone requires kubernetes.replicas: 1 (got 3)"; !hasErr(errs, want) {
		t.Errorf("want %q, got %v", want, errs)
	}
	for _, e := range errs {
		if strings.Contains(e.Msg, "requires kubernetes.replicas") == e.Shared {
			t.Errorf("only the module's problems are Shared: %+v", e)
		}
	}
	// One replica, or an active mode, passes.
	one := 1
	k1 := kubeOK()
	k1.Replicas = &one
	if errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: k1, CheckKubernetes: true}); len(errs) != 0 {
		t.Errorf("standalone with one replica should pass, got %v", errs)
	}
	d := defsWithStores()
	d.Connections = map[string]spec.Side{"mgmt": mgmtSide()}
	d.LeaderElection = spec.LeaderElection{Present: true, Mode: spec.LeaderActiveStby, Queue: "mgmt-q", ConnRef: "mgmt"}
	k3 := kubeOK()
	k3.Replicas = &three
	if errs, _ := Run(Context{Workflows: leWorkflows(), Defaults: d, Image: imageOK(), Kube: k3, CheckKubernetes: true}); len(errs) != 0 {
		t.Errorf("active_standby with three replicas should pass, got %v", errs)
	}
}

// TestCheckKubeServicePort pins kubernetes.service, the module's block: a
// Service is written only for the ports it lists, each port 1-65535, a
// targetPort 0 (the port) or 1-65535, a protocol of TCP or UDP, a name that is
// a DNS label and required when there are several, and no port and protocol
// twice; the type is ClusterIP when unset. Every problem is Shared.
func TestCheckKubeServicePort(t *testing.T) {
	run := func(svc envblock.Service) []Issue {
		k := kubeOK()
		k.Service = svc
		errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: k, CheckKubernetes: true})
		return errs
	}
	ports := func(ps ...envblock.ServicePort) envblock.Service { return envblock.Service{Ports: ps} }
	for _, svc := range []envblock.Service{
		{},
		ports(envblock.ServicePort{Port: 8090}),
		ports(envblock.ServicePort{Name: "management", Port: 8080, TargetPort: 8090, Protocol: "TCP"}),
		ports(envblock.ServicePort{Name: "http", Port: 80}, envblock.ServicePort{Name: "dns", Port: 80, Protocol: "UDP"}),
		{Type: "NodePort", Ports: []envblock.ServicePort{{Port: 8090}}},
	} {
		if e := run(svc); len(e) != 0 {
			t.Errorf("service %+v should pass, got %v", svc, e)
		}
	}
	for _, c := range []struct {
		name string
		svc  envblock.Service
		want string
	}{
		{"port 0", ports(envblock.ServicePort{Port: 0}), `kubernetes.service.ports[0].port "0": is outside 1 to 65535`},
		{"port above range", ports(envblock.ServicePort{Port: 70000}), `kubernetes.service.ports[0].port "70000": is outside 1 to 65535`},
		{"targetPort above range", ports(envblock.ServicePort{Port: 8090, TargetPort: 70000}), `kubernetes.service.ports[0].targetPort "70000": is outside 0 to 65535`},
		{"protocol", ports(envblock.ServicePort{Port: 8090, Protocol: "SCTP"}), "kubernetes.service.ports[0].protocol: must be empty, TCP or UDP"},
		{"unnamed among several", ports(envblock.ServicePort{Port: 80}, envblock.ServicePort{Name: "b", Port: 81}), "kubernetes.service.ports[0].name: is empty: name every port when a Service has several"},
		{"name not a label", ports(envblock.ServicePort{Name: "Mgmt", Port: 8090}), "kubernetes.service.ports[0].name: must be a DNS label"},
		{"port and protocol twice", ports(envblock.ServicePort{Name: "a", Port: 80}, envblock.ServicePort{Name: "b", Port: 80, Protocol: "TCP"}), "kubernetes.service.ports[1].port: repeats the port and protocol of kubernetes.service.ports[0]"},
		{"type", envblock.Service{Type: "Headless", Ports: []envblock.ServicePort{{Port: 8090}}}, "kubernetes.service.type: "},
	} {
		e := run(c.svc)
		if len(e) != 1 || !e[0].Shared || !hasErr(e, "env.yaml: "+c.want) {
			t.Errorf("%s: want the module's one error %q, got %v", c.name, c.want, e)
		}
	}
	if kubeOK().HasService() {
		t.Error("a section listing no service port writes no Service")
	}
}

// tlsSelectingWF is wfOK with a tcps:// Solace source selecting the ts store.
func tlsSelectingWF() []spec.Workflow {
	s := vSolace("Q", spec.DestQueue, "")
	s.Truststore = "ts"
	return []spec.Workflow{wf("x.yaml", s, vMQ("M", spec.DestQueue, false))}
}

// TestNoStoresWiringWarning pins that selecting a store is the whole request on
// kubernetes, as on docker and podman: no secrets.stores block, no warning.
func TestNoStoresWiringWarning(t *testing.T) {
	k := kubeOK()
	_, warns := Run(Context{Workflows: tlsSelectingWF(), Defaults: defsWithStores(), Image: imageOK(), Kube: k, CheckKubernetes: true})
	if hasErr(warns, "secrets.stores") {
		t.Errorf("a selected store needs no stores block: %v", warns)
	}
}

// TestClusterOnlyStoreNeedsAHostSource pins that docker and podman refuse a
// selected store kept only in a kubernetes Secret, and accept it with a file or
// sources beside the Secret, or when no connection selects it.
func TestClusterOnlyStoreNeedsAHostSource(t *testing.T) {
	secret := &spec.StoreSecret{Name: "my-tls"}
	for _, c := range []struct {
		name string
		st   *spec.Store
		want bool
	}{
		{"secret only", &spec.Store{PasswordEnv: "PW", Existing: &spec.StoreExisting{Secret: secret}}, true},
		{"secret and a file", &spec.Store{PasswordEnv: "PW", Existing: &spec.StoreExisting{PKCS12: "./t.p12", Secret: secret}}, false},
		{"secret and sources", &spec.Store{PasswordEnv: "PW", Create: certsOf("./ca.pem"), Existing: &spec.StoreExisting{Secret: secret}}, false},
	} {
		d := defsWithStores()
		d.TLS.Stores["ts"] = c.st
		for _, ctx := range []Context{
			{Workflows: tlsSelectingWF(), Defaults: d, Image: imageOK(), Docker: dockerOK(), CheckDocker: true},
			{Workflows: tlsSelectingWF(), Defaults: d, Image: imageOK(), Podman: podmanOK(), CheckPodman: true},
		} {
			errs, _ := Run(ctx)
			if got := hasErr(errs, "tls.stores.ts is held only in a kubernetes Secret (existing.secret)"); got != c.want {
				t.Errorf("%s (docker %v): refused = %v, want %v: %v", c.name, ctx.CheckDocker, got, c.want, errs)
			}
		}
		if errs, _ := Run(Context{Workflows: tlsSelectingWF(), Defaults: d, Image: imageOK(), Kube: kubeOK(), CheckKubernetes: true}); hasErr(errs, "held only in a kubernetes Secret") {
			t.Errorf("%s: kubernetes reads the Secret: %v", c.name, errs)
		}
	}
	// Not selected by any TLS side: nothing delivers it, nothing to refuse.
	d := defsWithStores()
	d.TLS.Stores["ts"] = &spec.Store{PasswordEnv: "PW", Existing: &spec.StoreExisting{Secret: secret}}
	if errs, _ := Run(Context{Workflows: wfOK(), Defaults: d, Image: imageOK(), Docker: dockerOK(), CheckDocker: true}); hasErr(errs, "held only in a kubernetes Secret") {
		t.Errorf("an unselected store is not refused: %v", errs)
	}
}

func TestSolaceQueueDestinationWarnsNotErrors(t *testing.T) {
	// MQ source -> Solace queue target: allowed, but flagged with an EDA advisory.
	errs, warns := Run(Context{Workflows: []spec.Workflow{wf("x.yaml", vMQ("MQ", spec.DestQueue, false), vSolace("Q", spec.DestQueue, ""))}, Defaults: &spec.Defaults{}})
	if len(errs) != 0 {
		t.Fatalf("Solace queue destination should be allowed, got errors %v", errs)
	}
	if !hasErr(warns, "point-to-point") {
		t.Fatalf("want EDA warning for a Solace queue destination, got %v", warns)
	}
}

func TestIdiomaticSolaceCombosNoEDAWarn(t *testing.T) {
	// Idiomatic pair: publish to a Solace topic (target), consume from a Solace queue
	// (source). The queue source is also the supported counterpart to
	// TestSolaceTopicSourceIsError, so this doubles as its clean case.
	errs, warns := Run(Context{Workflows: []spec.Workflow{
		wf("0.yaml", vMQ("MQ", spec.DestQueue, false), vSolace("evt/out", spec.DestTopic, "")),
		wf("1.yaml", vSolace("Q.IN", spec.DestQueue, ""), vMQ("MQ2", spec.DestQueue, false)),
	}, Defaults: &spec.Defaults{}})
	if len(errs) != 0 {
		t.Fatalf("idiomatic combos should have no errors, got %v", errs)
	}
	if hasErr(warns, "point-to-point") {
		t.Errorf("idiomatic combos should emit no EDA warnings, got %v", warns)
	}
}

func TestConnRefSolaceTopicSourceIsError(t *testing.T) {
	// The topic-source rejection sits before checkSide's conn-ref branch returns, so
	// a referenced side is caught too -- not just an inline one.
	d := connDefaults()
	src := spec.Side{System: spec.SystemSolace, ConnRef: "edge", DestKind: spec.DestTopic, Dest: "evt/in"}
	errs, _ := Run(Context{Workflows: []spec.Workflow{wf("x.yaml", src, vMQ("M", spec.DestQueue, false))}, Defaults: d})
	if !hasErr(errs, "cannot be consumed from") {
		t.Fatalf("want a topic-source error on a conn-ref side, got %v", errs)
	}
}

func connDefaults() *spec.Defaults {
	d := defsWithStores()
	d.Connections = map[string]spec.Side{
		"edge": {System: spec.SystemSolace, Host: "tcps://b:55443", MsgVPN: "prod", ClientUser: "u", ClientPassEnv: "EDGE_CLIENT_PASSWORD"},
		"qm":   {System: spec.SystemMQ, ConnName: "h(1414)", QueueManager: "QM", Channel: "C", User: "u", PasswordEnv: "QM_PASSWORD"},
	}
	return d
}

func TestConnRefStrictOnlyDestination(t *testing.T) {
	d := connDefaults()
	// A conn-ref side that also sets a connection field (host) is rejected.
	src := spec.Side{System: spec.SystemSolace, ConnRef: "edge", Host: "tcps://other", DestKind: spec.DestQueue, Dest: "Q"}
	errs, _ := Run(Context{Workflows: []spec.Workflow{wf("x.yaml", src, vMQ("M", spec.DestQueue, false))}, Defaults: d})
	if !hasErr(errs, "may set only queue/topic") {
		t.Fatalf("want strict conn-ref error, got %v", errs)
	}
}

func TestConnRefUnknownAndSystemMismatch(t *testing.T) {
	d := connDefaults()
	e1, _ := Run(Context{Workflows: []spec.Workflow{wf("x.yaml", spec.Side{System: spec.SystemSolace, ConnRef: "nope", DestKind: spec.DestQueue, Dest: "Q"}, vMQ("M", spec.DestQueue, false))}, Defaults: d})
	if !hasErr(e1, "is not defined under connections") {
		t.Errorf("want unknown-ref error, got %v", e1)
	}
	// MQ side referencing a solace connection.
	e2, _ := Run(Context{Workflows: []spec.Workflow{wf("x.yaml", vSolace("Q", spec.DestQueue, ""), spec.Side{System: spec.SystemMQ, ConnRef: "edge", DestKind: spec.DestQueue, Dest: "Q"})}, Defaults: d})
	if !hasErr(e2, `is a "solace" connection but is referenced under "mq"`) {
		t.Errorf("want system-mismatch error, got %v", e2)
	}
}

func TestConnRefValidResolvesNoError(t *testing.T) {
	d := connDefaults()
	src := spec.Side{System: spec.SystemSolace, ConnRef: "edge", DestKind: spec.DestQueue, Dest: "Q"}
	tgt := spec.Side{System: spec.SystemMQ, ConnRef: "qm", DestKind: spec.DestQueue, Dest: "MQ"}
	if errs, _ := Run(Context{Workflows: []spec.Workflow{wf("x.yaml", src, tgt)}, Defaults: d}); len(errs) != 0 {
		t.Fatalf("valid conn-ref should pass, got %v", errs)
	}
}

// kubeOK is a kubernetes section that passes every check: the name and the
// namespace the module's check requires. The defaults ParseEnv fills (cli,
// replicas, the ids, readOnlyRootFilesystem, the Service type) are filled on a
// copy by spec.KubernetesSet, so a test need not state them.
func kubeOK() *spec.Kubernetes {
	return &spec.Kubernetes{Kubernetes: envblock.Kubernetes{Name: "c", Namespace: "ns"}}
}

func TestCheckSyslog(t *testing.T) {
	run := func(sys *spec.Syslog) (errs, warns []Issue) {
		return Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{Syslog: sys}, Image: imageOK(), Kube: kubeOK(), CheckKubernetes: true})
	}
	if e, _ := run(&spec.Syslog{Port: 514, Protocol: spec.SyslogUDP}); !hasErr(e, "logging.syslog.host is required") {
		t.Errorf("want missing host, got %v", e)
	}
	if e, _ := run(&spec.Syslog{Host: "bad host;", Port: 514, Protocol: spec.SyslogUDP}); !hasErr(e, "may only contain") {
		t.Errorf("want bad host chars, got %v", e)
	}
	if e, _ := run(&spec.Syslog{Host: "h", Port: 0, Protocol: spec.SyslogUDP}); !hasErr(e, "must be 1-65535") {
		t.Errorf("want bad port (0), got %v", e)
	}
	if e, _ := run(&spec.Syslog{Host: "h", Port: 70000, Protocol: spec.SyslogUDP}); !hasErr(e, "must be 1-65535") {
		t.Errorf("want bad port (70000), got %v", e)
	}
	if e, _ := run(&spec.Syslog{Host: "h", Port: 514, Protocol: "xxx"}); !hasErr(e, `must be "udp" or "tcp"`) {
		t.Errorf("want bad protocol, got %v", e)
	}
	if e, w := run(&spec.Syslog{Host: "h", Port: 514, Protocol: spec.SyslogTCP}); len(e) != 0 || !hasErr(w, "logstash-logback-encoder") {
		t.Errorf("want tcp warning only, errs=%v warns=%v", e, w)
	}
	if e, _ := run(&spec.Syslog{Host: "h", Port: 514, Protocol: spec.SyslogUDP}); len(e) != 0 {
		t.Errorf("valid udp syslog should have no errors, got %v", e)
	}
}

func TestCheckLibs(t *testing.T) {
	run := func(lb *spec.Libs) (errs, warns []Issue) {
		k := kubeOK()
		k.Libs = lb
		return Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: k, CheckKubernetes: true})
	}
	if e, _ := run(&spec.Libs{}); !hasErr(e, "exactly one of 'pvc' or 'download'") {
		t.Errorf("want zero-modes error, got %v", e)
	}
	if e, _ := run(&spec.Libs{PVC: &spec.LibsPVC{Existing: "x"}, Download: &spec.LibsDownload{URLs: []string{"https://x/a.jar"}}}); !hasErr(e, "exactly one of 'pvc' or 'download'") {
		t.Errorf("want two-modes error, got %v", e)
	}
	if e, _ := run(&spec.Libs{PVC: &spec.LibsPVC{}}); !hasErr(e, "exactly one of 'create' or 'existing'") {
		t.Errorf("want pvc-neither error, got %v", e)
	}
	if e, _ := run(&spec.Libs{PVC: &spec.LibsPVC{Create: &spec.PVCCreate{NFS: spec.NFS{Server: "s", Path: "/x"}}, Existing: "x"}}); !hasErr(e, "exactly one of 'create' or 'existing'") {
		t.Errorf("want pvc-both error, got %v", e)
	}
	if e, _ := run(&spec.Libs{PVC: &spec.LibsPVC{Create: &spec.PVCCreate{}}}); !hasErr(e, "requires nfs.server and nfs.path") {
		t.Errorf("want missing nfs error, got %v", e)
	}
	if e, _ := run(&spec.Libs{PVC: &spec.LibsPVC{Existing: "Bad_Name"}}); !hasErr(e, `libs.pvc.existing "Bad_Name" is not a valid DNS-1123 label`) {
		t.Errorf("want DNS-1123 pvc.existing error, got %v", e)
	}
	if e, _ := run(&spec.Libs{PVC: &spec.LibsPVC{Create: &spec.PVCCreate{NFS: spec.NFS{Server: "s", Path: "/x"}}}}); len(e) != 0 {
		t.Errorf("valid pvc.create should have no errors, got %v", e)
	}
	if e, _ := run(&spec.Libs{Download: &spec.LibsDownload{}}); !hasErr(e, "non-empty 'urls' list") {
		t.Errorf("want empty urls error, got %v", e)
	}
	if e, _ := run(&spec.Libs{Download: &spec.LibsDownload{URLs: []string{"ftp://x/a.jar"}}}); !hasErr(e, "must be http(s)") {
		t.Errorf("want non-http url error, got %v", e)
	}
	if e, _ := run(&spec.Libs{Download: &spec.LibsDownload{URLs: []string{"https://x/a';rm -rf /'"}}}); !hasErr(e, "no spaces, quotes, or control characters") {
		t.Errorf("want injection url error, got %v", e)
	}
	if e, _ := run(&spec.Libs{Download: &spec.LibsDownload{URLs: []string{"https://x/a$(id).jar"}}}); !hasErr(e, "no spaces, quotes, or control characters") {
		t.Errorf("want dollar-injection url error, got %v", e)
	}
	if e, _ := run(&spec.Libs{Download: &spec.LibsDownload{URLs: []string{"https://x/a.jar"}, PVC: "Bad"}}); !hasErr(e, "DNS-1123") {
		t.Errorf("want DNS-1123 pvc error, got %v", e)
	}
	if e, _ := run(&spec.Libs{PVC: &spec.LibsPVC{Existing: "my-pvc"}}); len(e) != 0 {
		t.Errorf("valid pvc.existing should have no errors, got %v", e)
	}
	if e, _ := run(&spec.Libs{Download: &spec.LibsDownload{URLs: []string{"https://x/a.jar"}}}); len(e) != 0 {
		t.Errorf("valid download should have no errors, got %v", e)
	}
}

// dockerOK is a docker section that passes every check. The defaults ParseEnv
// fills (cli, runAs, imagePullPolicy, readOnlyRoot) are filled on a copy by
// spec.DockerSet.
func dockerOK() *spec.Docker {
	return &spec.Docker{
		Docker:  envblock.Docker{Name: "c", ProjectName: "proj", Restart: "unless-stopped"},
		Network: envblock.Network{Ports: []string{"8090:8090"}},
	}
}

func TestCheckDocker(t *testing.T) {
	// Valid docker section: no errors.
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: dockerOK(), CheckDocker: true}); len(e) != 0 {
		t.Fatalf("valid docker should pass, got %v", e)
	}
	// A cli that is not docker and a bad port: the module's problems, each.
	d := dockerOK()
	d.CLI = "docker; rm -rf /"
	d.Network.Ports = []string{"0:0"}
	e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: d, CheckDocker: true})
	for _, sub := range []string{"env.yaml: docker.cli: must be empty or docker", `env.yaml: docker.network.ports[0] "0": is outside 1 to 65535`} {
		if !hasErr(e, sub) {
			t.Errorf("want %q, got %v", sub, e)
		}
	}
	if len(e) != 2 {
		t.Errorf("want exactly the two problems, got %v", e)
	}
	// libs set but no dir.
	d4 := dockerOK()
	d4.Libs = &spec.LibsMount{}
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: d4, CheckDocker: true}); !hasErr(e, "docker.libs.dir is required") {
		t.Errorf("want libs-dir error, got %v", e)
	}
	// Gate off: the docker section is not checked when CheckDocker is false. The
	// probe has to name an error a checked section WOULD produce -- an empty one
	// passes once its defaults are filled, so asserting its silence would pass
	// whether the gate worked or not.
	off := dockerOK()
	off.CLI = "podman"
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Docker: off}); hasErr(e, "docker.") {
		t.Errorf("docker checks must be gated by CheckDocker, got %v", e)
	}
	// An empty section is complete once ParseEnv's defaults are in.
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: &spec.Docker{}, CheckDocker: true}); len(e) != 0 {
		t.Errorf("an empty docker section takes every default, got %v", e)
	}
}

// TestCheckDockerProjectName covers the compose project name, the module's
// key: compose's own grammar, lower-case letters, digits, '_' and '-',
// starting with a letter or digit -- so an underscore and a trailing hyphen
// pass. An empty value takes the default ParseEnv fills.
func TestCheckDockerProjectName(t *testing.T) {
	for _, c := range []struct {
		name    string
		project string
		wantErr bool
	}{
		{"lowercase and hyphens", "solace-ibmmq-connectors", false},
		{"digits", "stack1", false},
		{"single char", "a", false},
		{"underscore", "solmq_prod", false},
		{"trailing hyphen", "solmq-", false},
		{"empty -- takes the default", "", false},
		{"uppercase", "Solace-Connectors", true},
		{"leading hyphen", "-solmq", true},
		{"leading underscore", "_solmq", true},
		{"embedded space", "solmq prod", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := dockerOK()
			d.ProjectName = c.project
			e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: d, CheckDocker: true})
			got := hasErr(e, "env.yaml: docker.projectName: is not a compose project name")
			if got != c.wantErr {
				t.Errorf("projectName %q: error = %v, want %v (errors: %v)", c.project, got, c.wantErr, e)
			}
			if c.wantErr && (len(e) != 1 || !e[0].Shared || (c.project != "" && hasErr(e, strconv.Quote(c.project)))) {
				t.Errorf("projectName %q: want the module's one error, the value not shown, got %v", c.project, e)
			}
		})
	}
}

// TestCheckPodmanHasNoProjectName pins that projectName is docker-only. It
// names a compose project, and podman has no equivalent grouping, so a podman
// section is not held to it.
func TestCheckPodmanHasNoProjectName(t *testing.T) {
	e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Podman: podmanOK(), CheckPodman: true})
	if hasErr(e, "projectName") {
		t.Errorf("podman must not be checked for a project name, got %v", e)
	}
}

// TestCheckPodman pins the podman section: a valid one passes, its network
// mode takes the quadlet words (bridge is one, docker's nat is not), and the
// section is not checked when CheckPodman is false.
func TestCheckPodman(t *testing.T) {
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Podman: podmanOK(), CheckPodman: true}); len(e) != 0 {
		t.Fatalf("valid podman should pass, got %v", e)
	}
	for mode, ok := range map[string]bool{"bridge": true, "pasta": true, "host": true, "nat": false} {
		p := podmanOK()
		p.Network.Mode = mode
		e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Podman: p, CheckPodman: true})
		if got := hasErr(e, "env.yaml: podman.network.mode: is not a quadlet network word"); got == ok {
			t.Errorf("network mode %q: refused = %v, want %v (%v)", mode, got, !ok, e)
		}
	}
	off := podmanOK()
	off.Name = "Bad_Name"
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Podman: off}); hasErr(e, "podman.") {
		t.Errorf("podman checks must be gated by CheckPodman, got %v", e)
	}
}

// TestSafeHostPathAllowsWindowsShortNames pins the tilde exception. A Windows 8.3
// short name is a real directory an operator cannot rename -- RUNNER~1 is what
// %TEMP% expands to on a GitHub Windows runner, and PROGRA~1 is Program Files --
// so a path gate that rejects '~' rejects valid input. It reached us as a CI-only
// failure precisely because no fixture had a tilde in it; this one does.
//
// The check is on safeHostPath directly because it guards every host path
// (docker's tls.*.file, libs.dir, nfs.path), not just the one that surfaced it.
func TestSafeHostPathAllowsWindowsShortNames(t *testing.T) {
	for _, ok := range []string{
		`C:\Users\RUNNER~1\AppData\Local\Temp\x`,
		"C:/Users/RUNNER~1/AppData/Local/Temp/x",
		`C:\PROGRA~1\solmq`,
		"~/certs/truststore.jks",
	} {
		if !safeHostPath(ok) {
			t.Errorf("safeHostPath(%q) = false, want true: a tilde is legal in a host path", ok)
		}
	}
	// The rest of the metacharacter set is still refused -- the tilde is the only
	// concession, and only for paths.
	for _, bad := range []string{
		"/opt/a b", "/opt/a\nb", "/opt/$HOME", "/opt/a;rm", "/opt/a|b",
		"/opt/a*b", "/opt/a(b)", "/opt/a#b", "/opt/a!b", "/opt/a`b",
	} {
		if safeHostPath(bad) {
			t.Errorf("safeHostPath(%q) = true, want false", bad)
		}
	}
}

// TestCheckCommandMultiToken pins the command line built from the client keys
// (docker.cli, then --context with docker.context): fine when every token is
// safe, while an unsafe token the module's check lets through is flagged by
// the guard.
func TestCheckCommandMultiToken(t *testing.T) {
	d := dockerOK()
	d.Context = "prod"
	if got := d.CommandLine().String(); got != "docker --context prod" {
		t.Errorf("CommandLine() = %q, want docker --context prod", got)
	}
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: d, CheckDocker: true}); hasErr(e, "docker.cli =") || hasErr(e, "docker.context =") {
		t.Errorf("safe multi-token command should pass, got %v", e)
	}
	d2 := dockerOK()
	d2.Context = "$(evil)"
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: d2, CheckDocker: true}); !hasErr(e, "docker.context = \"$(evil)\" contains \"$\", which is not allowed in a command token") {
		t.Errorf("want unsafe-token error, got %v", e)
	}
}

func TestSafeToken(t *testing.T) {
	for tok, want := range map[string]bool{
		"kubectl": true, "docker": true, "--context=prod": true,
		// Legitimate CLI tokens (paths, flags, server URLs) must pass -- guards
		// against the safe charset being tightened into rejecting real commands.
		"/usr/local/bin/kubectl": true, "--namespace=solace-connectors": true, "--server=https://api.k8s.local:6443": true,
		"a b": false, "a;b": false, "a$b": false, "a`b": false, `a\b`: false, "a'b": false, `a"b`: false,
		// shellMeta-only chars: safeShellChars alone would pass these, so they pin
		// the SafeToken metacharacter layer specifically.
		"a|b": false, "a&b": false, "a>b": false, "a<b": false, "a(b)": false, "a*b": false, "a?b": false, "a#b": false, "a!b": false,
		// Mutation-coverage rows: these protect shellMeta (validate.go:712) and the
		// 0x7f disjunct of safeShellChars (validate.go:488) -- 100 percent statement
		// coverage does not. Deleting the 0x7f check, or trimming brackets/braces/
		// tilde from shellMeta, would pass the suite without these rows.
		"a\x00b": false, "a\x7fb": false, "a[b": false, "a]b": false, "a{b": false, "a}b": false, "a~b": false,
	} {
		if got := SafeToken(tok); got != want {
			t.Errorf("SafeToken(%q)=%v want %v", tok, got, want)
		}
	}
	// SafeToken("") is true: unreachable from both callers (strings.Fields never
	// yields an empty token), pinned here as documented exported-API behavior.
	if !SafeToken("") {
		t.Errorf(`SafeToken("")=false want true`)
	}
}

// TestSafeActuatorUser pins the tighter allowlist the status account name needs
// on top of SafeToken: the name is spliced into a sed address inside the
// generated status script, so '/' (which would end the address early and leave
// the script unauthenticated) and every other non-allowlisted character are
// rejected here even though SafeToken permits some of them as argv tokens.
func TestSafeActuatorUser(t *testing.T) {
	for name, want := range map[string]bool{
		"solmq-status": true, "healthcheck": true, "svc.status": true, "a_b-c.9": true,
		// Rejected here but accepted by SafeToken: these are what make the
		// separate, stricter gate necessary rather than reusing SafeToken.
		"bad/user": false, "user:1": false, "a=b": false, "a,b": false, "a+b": false, "a@b": false,
		// Already rejected by SafeToken; pinned so the two gates cannot diverge.
		"a b": false, "a$b": false, `a\b`: false, "a'b": false, `a"b`: false, "a*b": false, "a[b": false,
		// Empty is rejected: callers default to spec.StatusUserName instead.
		"": false,
	} {
		if got := SafeActuatorUser(name); got != want {
			t.Errorf("SafeActuatorUser(%q)=%v want %v", name, got, want)
		}
		// Anything this gate accepts must also be safe as an argv token, since
		// the same value reaches the exec call.
		if want && !SafeToken(name) {
			t.Errorf("SafeActuatorUser(%q) accepted a value SafeToken rejects", name)
		}
	}
}

func TestConnectionDefinitionValidation(t *testing.T) {
	d := defsWithStores()
	d.Connections = map[string]spec.Side{
		"bad-dest":   {System: spec.SystemSolace, Host: "tcps://b", MsgVPN: "v", ClientUser: "u", ClientPass: "p", DestKind: spec.DestQueue, Dest: "Q"},
		"incomplete": {System: spec.SystemMQ, ConnName: "h(1414)"},
	}
	errs, _ := Run(Context{Workflows: wfOK(), Defaults: d})
	if !hasErr(errs, "must not define queue/topic") {
		t.Errorf("want no-destination error, got %v", errs)
	}
	if !hasErr(errs, "connections.incomplete mq: missing 'queue-manager'") {
		t.Errorf("want incomplete-connection error, got %v", errs)
	}
}

// podmanOK is a podman section that passes every check, its defaults filled on
// a copy by spec.PodmanSet.
func podmanOK() *spec.Podman {
	return &spec.Podman{Podman: envblock.Podman{Name: "c"}, Network: envblock.Network{Ports: []string{"8090:8090"}}}
}

func TestCheckContainerNameRejected(t *testing.T) {
	// docker.name/podman.name flow into filesystem paths and a systemctl unit
	// token, so the module's check holds them to a DNS label; traversal and
	// uppercase/underscore names are rejected, the value not shown. (Defaults
	// fill a valid name before validate, so only a user-supplied bad name
	// reaches here.)
	for _, bad := range []string{"../evil", "Bad_Name"} {
		d := dockerOK()
		d.Name = bad
		if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: d, CheckDocker: true}); len(e) != 1 || !e[0].Shared || !hasErr(e, "env.yaml: docker.name: must be a DNS label") || hasErr(e, bad) {
			t.Errorf("docker.name %q should be the module's one error, got %v", bad, e)
		}
		p := podmanOK()
		p.Name = bad
		if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Podman: p, CheckPodman: true}); len(e) != 1 || !e[0].Shared || !hasErr(e, "env.yaml: podman.name: must be a DNS label") || hasErr(e, bad) {
			t.Errorf("podman.name %q should be the module's one error, got %v", bad, e)
		}
	}
	// The default name is a valid DNS-1123 label and passes.
	d := dockerOK()
	d.Name = "solmq-connector"
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: d, CheckDocker: true}); hasErr(e, "docker.name") {
		t.Errorf("default docker.name should be accepted, got %v", e)
	}
}

// TestDockerPodmanTLSNeedsNoStoresOptIn replaces the old TLS-without-stores
// warning. Every store a connection selects is mounted (bind mounts on docker,
// podman's secret store on podman), so a TLS workflow with no stores: block is
// complete rather than half-wired, and neither section has anything to warn
// about.
func TestDockerPodmanTLSNeedsNoStoresOptIn(t *testing.T) {
	tlsWF := tlsSelectingWF()

	if _, w := Run(Context{Workflows: tlsWF, Defaults: defsWithStores(), Image: imageOK(), Docker: dockerOK(), CheckDocker: true}); hasErr(w, "stores is omitted") {
		t.Errorf("docker should not warn about an omitted stores:, got %v", w)
	}
	if _, w := Run(Context{Workflows: tlsWF, Defaults: defsWithStores(), Image: imageOK(), Podman: podmanOK(), CheckPodman: true}); hasErr(w, "stores is omitted") {
		t.Errorf("podman should not warn about an omitted stores:, got %v", w)
	}
}

// TestContainerStorePathsGatedPerPlatform pins the store-path gate by what
// each platform does with a store's file, with no stores: block to opt in.
// Docker bind-mounts the path into a compose document, so the whole path takes
// the host-path gate. Podman never names the path -- deploy reads the file into
// its secret store -- and mounts each store under its name, so no store path or
// file name is refused there.
func TestContainerStorePathsGatedPerPlatform(t *testing.T) {
	defs := defsWithStores()
	defs.TLS.Stores["ts"].Existing.PKCS12 = "./certs/$(evil).jks"

	if e, _ := Run(Context{Workflows: wfOK(), Defaults: defs, Image: imageOK(), Docker: dockerOK(), CheckDocker: true}); !hasErr(e, "docker bind-mounts tls.stores.ts.existing.pkcs12") {
		t.Errorf("docker should reject an unsafe tls.stores.ts.existing.pkcs12 with no stores: block, got %v", e)
	}
	spaced := defsWithStores()
	spaced.TLS.Stores["ts"].Existing.PKCS12 = "/opt/my certs/truststore.jks"
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: spaced, Image: imageOK(), Docker: dockerOK(), CheckDocker: true}); !hasErr(e, "unsafe character") {
		t.Errorf("docker bind-mounts the path, so a spaced directory is refused, got %v", e)
	}
	for _, file := range []string{"./certs/$(evil).jks", "/opt/my certs/truststore.jks", "./certs/trust,store.jks", "./certs/trust%n.jks", "./certs/trust store.jks"} {
		d := defsWithStores()
		d.TLS.Stores["ts"].Existing.PKCS12 = file
		d.TLS.Stores["ks"].Existing.PKCS12 = file
		if e, _ := Run(Context{Workflows: wfOK(), Defaults: d, Image: imageOK(), Podman: podmanOK(), CheckPodman: true}); hasErr(e, ".existing.pkcs12") {
			t.Errorf("podman reads the store itself and mounts it under its name, so %q is fine, got %v", file, e)
		}
	}
	// Kubernetes stays exempt: it embeds the store content in a Secret rather
	// than naming a host path, so it never reaches this gate.
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: defs, Image: imageOK(), Kube: kubeOK(), CheckKubernetes: true}); hasErr(e, "unsafe character") {
		t.Errorf("kubernetes should not gate the host store path, got %v", e)
	}
}

// TestStoresMayShareAFileName pins what in-container names per store buy: two
// stores sharing a file name, or one file defined under two names, mount at two
// paths on every container platform, so neither is a finding.
func TestStoresMayShareAFileName(t *testing.T) {
	for _, c := range []struct{ trust, key string }{
		{"./trust/store.p12", "./key/store.p12"},
		{"./certs/combined.jks", "./certs/combined.jks"},
	} {
		d := defsWithStores()
		d.TLS.Stores["ts"].Existing.PKCS12 = c.trust
		d.TLS.Stores["ks"].Existing.PKCS12 = c.key
		for _, ctx := range []Context{
			{Workflows: wfOK(), Defaults: d, Image: imageOK(), Docker: dockerOK(), CheckDocker: true},
			{Workflows: wfOK(), Defaults: d, Image: imageOK(), Podman: podmanOK(), CheckPodman: true},
		} {
			if e, _ := Run(ctx); hasErr(e, ".existing.pkcs12") {
				t.Errorf("%s + %s: want no store finding, got %v", c.trust, c.key, e)
			}
		}
	}
}

// TestStoreNamesHeldToGrammar pins checkStoreFiles's name rule: a store's name
// is the mounted file, the stores Secret key and part of the podman secret
// name, and its upper-cased form names a literal password's mount, so it is
// held to lowercase letters and digits joined by single hyphens -- which every
// one of those accepts and which keeps two names' password mounts apart.
func TestStoreNamesHeldToGrammar(t *testing.T) {
	for _, c := range []struct {
		name string
		ok   bool
	}{
		{"mq-ca", true},
		{"solace2", true},
		{"a", true},
		{strings.Repeat("a", 63), true},
		{strings.Repeat("a", 64), false},
		{"MQ-CA", false},
		{"mq_ca", false},
		{"mq--ca", false},
		{"-mq", false},
		{"mq-", false},
		{"mq.ca", false},
	} {
		d := &spec.Defaults{TLS: spec.TLSConfig{Stores: map[string]*spec.Store{c.name: {Existing: &spec.StoreExisting{PKCS12: "t.jks"}}}}}
		errs, _ := Run(Context{Workflows: wfOK(), Defaults: d})
		want := fmt.Sprintf("tls.stores %q: a store name must be lowercase letters and digits joined by single hyphens, at most 63 characters, because it names the mounted file, the Kubernetes Secret key and the podman secret; rename it", c.name)
		if got := hasErr(errs, want); got == c.ok {
			t.Errorf("%q: name error = %v, want %v (errs %v)", c.name, got, !c.ok, errs)
		}
	}
}

// TestSelectsStores pins the predicate behind the kubernetes stores rules:
// something rendered mounts a store when a TLS side, or the rendered
// leader-election session, selects one.
func TestSelectsStores(t *testing.T) {
	sel := func(s spec.Side, ts string) spec.Side { s.Truststore = ts; return s }
	plainMQ := vMQ("M", spec.DestQueue, false)
	cases := []struct {
		name string
		wfs  []spec.Workflow
		d    *spec.Defaults
		want bool
	}{
		{"solace tcps selecting", []spec.Workflow{wf("x.yaml", sel(vSolace("Q", spec.DestQueue, ""), "ts"), plainMQ)}, defsWithStores(), true},
		{"solace tcps selecting nothing", []spec.Workflow{wf("x.yaml", vSolace("Q", spec.DestQueue, ""), plainMQ)}, defsWithStores(), false},
		{"mq tls selecting", []spec.Workflow{wf("x.yaml", vSolacePlainTCP("Q", spec.DestQueue), sel(vMQ("M", spec.DestQueue, true), "ts"))}, defsWithStores(), true},
		{"mq without tls selecting (an error elsewhere)", []spec.Workflow{wf("x.yaml", vSolacePlainTCP("Q", spec.DestQueue), sel(plainMQ, "ts"))}, defsWithStores(), false},
		{"plain tcp solace selecting (an error elsewhere)", []spec.Workflow{wf("x.yaml", sel(vSolacePlainTCP("Q", spec.DestQueue), "ts"), plainMQ)}, defsWithStores(), false},
	}
	inline := defsWithStores()
	s := sel(vSolace("", "", ""), "ts")
	inline.LeaderElection = spec.LeaderElection{Present: true, Mode: spec.LeaderActiveStby, Queue: "q", Session: &s}
	cases = append(cases, struct {
		name string
		wfs  []spec.Workflow
		d    *spec.Defaults
		want bool
	}{"inline leader session selecting", wfOK(), inline, true})
	ref := defsWithStores()
	ref.Connections = map[string]spec.Side{"edge": sel(vSolace("", "", ""), "ts")}
	ref.LeaderElection = spec.LeaderElection{Present: true, Mode: spec.LeaderActiveActive, Queue: "q", ConnRef: "edge"}
	cases = append(cases, struct {
		name string
		wfs  []spec.Workflow
		d    *spec.Defaults
		want bool
	}{"conn-ref leader session selecting", wfOK(), ref, true})
	for _, c := range cases {
		if got := len(selectedStoreNames(resolvedOf(c.wfs, c.d), c.d)) > 0; got != c.want {
			t.Errorf("%s: selectedStoreNames selects=%v want %v", c.name, got, c.want)
		}
	}
}

func TestBinderIdentityUsesTheCredentialPair(t *testing.T) {
	// Regression: validate and consolidate each kept a private dedupKey, and the
	// copies drifted once credentials became literal/-env pairs -- validate went
	// on keying off the literal username, so every side using client-username-env
	// keyed as if it had no username at all. Two DIFFERENT connections then
	// collapsed to one key here while staying separate in the renderer, and the
	// binder-level checks reported conflicts that do not exist. Both now share
	// spec.Side.DedupKey.
	a := vSolace("Q1", spec.DestQueue, "alias-a")
	a.ClientUser, a.ClientUserEnv = "", "TEAM_A_USER"
	b := vSolace("Q2", spec.DestQueue, "alias-b")
	b.ClientUser, b.ClientUserEnv = "", "TEAM_B_USER"
	wfs := []spec.Workflow{
		wf("0.yaml", a, vMQ("M1", spec.DestQueue, false)),
		wf("1.yaml", b, vMQ("M2", spec.DestQueue, false)),
	}
	if e, _ := Run(Context{Workflows: wfs, Defaults: defsWithStores()}); hasErr(e, "conflicting key-alias") {
		t.Errorf("different -env usernames are different binders, so their key-aliases cannot conflict: %v", e)
	}

	// The same -env username on the same host IS one binder, so a differing
	// key-alias there is still a real conflict.
	c := vSolace("Q3", spec.DestQueue, "alias-c")
	c.ClientUser, c.ClientUserEnv = "", "TEAM_A_USER"
	same := []spec.Workflow{
		wf("0.yaml", a, vMQ("M1", spec.DestQueue, false)),
		wf("1.yaml", c, vMQ("M2", spec.DestQueue, false)),
	}
	if e, _ := Run(Context{Workflows: same, Defaults: defsWithStores()}); !hasErr(e, "conflicting key-alias") {
		t.Errorf("one binder with two key-aliases must still conflict, got %v", e)
	}
}

// TestCheckContainerRestartUnsafe covers what is left of the per-platform
// charset gate now that image and timezone have moved to top-level keys (their
// retirement is covered in validate_image_test.go, their charset in
// TestImageBlockRequired and TestTopLevelTimezoneUnsafe).
//
// restart is still concatenated unquoted into the quadlet unit and the compose
// YAML, so an embedded newline is rejected at the gate -- by each engine's
// restart vocabulary in the module's check (TestRestartIsEachEnginesOwnWord),
// which admits no character beyond its words. A realistic value (on-failure:N)
// must still pass.
func TestCheckContainerRestartUnsafe(t *testing.T) {
	dR := dockerOK()
	dR.Restart = "unless-stopped\nprivileged: true"
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: dR, CheckDocker: true}); !hasErr(e, "env.yaml: docker.restart: is not a compose restart word") {
		t.Errorf("want docker.restart rejection, got %v", e)
	}
	dOK := dockerOK()
	dOK.Restart = "on-failure:5"
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: dOK, CheckDocker: true}); len(e) != 0 {
		t.Errorf("a realistic restart policy should pass, got %v", e)
	}
}

// TestRestartIsEachEnginesOwnWord is CR-0025: docker's restart lands in the
// compose file and podman's in the quadlet as systemd's Restart=, and neither
// knows the other's words. The compose default unless-stopped written into a
// quadlet is ignored by systemd, so the connector was never restarted -- the
// module's check refuses it, naming the quadlet words, and podman defaults to
// always.
func TestRestartIsEachEnginesOwnWord(t *testing.T) {
	docker := func(v string) []Issue {
		d := dockerOK()
		d.Restart = v
		e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Docker: d, CheckDocker: true})
		return e
	}
	podman := func(v string) []Issue {
		p := podmanOK()
		p.Restart = v
		e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Podman: p, CheckPodman: true})
		return e
	}
	for _, v := range []string{"no", "always", "unless-stopped", "on-failure", "on-failure:5"} {
		if e := docker(v); hasErr(e, "docker.restart") {
			t.Errorf("docker restart %q is compose's, got %v", v, e)
		}
	}
	for _, v := range []string{"on-abnormal", "on-failure:0", "sometimes"} {
		if e := docker(v); len(e) != 1 || !e[0].Shared || !hasErr(e, "env.yaml: docker.restart: is not a compose restart word (the value is not shown)") {
			t.Errorf("docker restart %q must be refused, got %v", v, e)
		}
	}
	for _, v := range []string{"no", "always", "on-success", "on-failure", "on-abnormal", "on-abort", "on-watchdog"} {
		if e := podman(v); hasErr(e, "podman.restart") {
			t.Errorf("podman restart %q is systemd's, got %v", v, e)
		}
	}
	for _, v := range []string{"unless-stopped", "on-failure:5", "sometimes"} {
		if e := podman(v); len(e) != 1 || !e[0].Shared || !hasErr(e, "env.yaml: podman.restart: is not a quadlet restart word (the value is not shown)") || !hasErr(e, "always") {
			t.Errorf("podman restart %q must be refused, naming the quadlet words, got %v", v, e)
		}
	}
}

func TestCheckContainerHostPathsUnsafe(t *testing.T) {
	// Store files are bind-mount sources for docker, and libs.dir is one on
	// docker and podman: whitespace or a metacharacter would split or extend the
	// mount argument, so both are gated. A Windows-style path keeps validating -- '\'
	// and ':' cannot escape any of the three sinks.
	badStores := defsWithStores()
	badStores.TLS.Stores["ts"].Existing.PKCS12 = "t.jks\nprivileged: true"
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: badStores, Image: imageOK(), Docker: dockerOK(), CheckDocker: true}); !hasErr(e, "tls.stores.ts.existing.pkcs12") {
		t.Errorf("want unsafe truststore path rejection, got %v", e)
	}
	p := podmanOK()
	p.Libs = &spec.LibsMount{Dir: "/opt/my libs"}
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Podman: p, CheckPodman: true}); !hasErr(e, "podman.libs.dir") {
		t.Errorf("want unsafe libs.dir rejection, got %v", e)
	}
	winStores := defsWithStores()
	winStores.TLS.Stores["ts"].Existing.PKCS12 = `C:\certs\truststore.jks`
	winStores.TLS.Stores["ks"].Existing.PKCS12 = `C:\certs\keystore.jks`
	dWin := dockerOK()
	dWin.Libs = &spec.LibsMount{Dir: `C:\libs`}
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: winStores, Image: imageOK(), Docker: dWin, CheckDocker: true}); hasErr(e, "unsafe character") {
		t.Errorf("Windows-style host paths should validate, got %v", e)
	}
}

func TestCheckKubeSecretNames(t *testing.T) {
	// Every existing: Secret name is emitted verbatim as a secretRef, so the
	// module's check refuses one outside the Secret-name grammar before the
	// manifest is built. A created Secret's name is derived from
	// kubernetes.name, so it has no case here: TestDerivedNamesMustFitALabel
	// covers its length.
	for _, key := range []string{"kubernetes.secrets.credentials.existing", "kubernetes.secrets.imagePull.existing"} {
		k := kubeOK()
		if key == "kubernetes.secrets.credentials.existing" {
			k.Secrets.Credentials.Existing = "my secret\nfoo: bar"
		} else {
			k.Secrets.ImagePull.Existing = "my secret\nfoo: bar"
		}
		e, _ := Run(Context{Workflows: wfOK(), Defaults: defsWithStores(), Image: imageOK(), Kube: k, CheckKubernetes: true, Env: func(string) (string, bool) { return "v", true }})
		if len(e) != 1 || !e[0].Shared || !hasErr(e, "env.yaml: "+key+": must be at most 253 letters") {
			t.Errorf("%s: want the module's one error, got %v", key, e)
		}
	}
	// Created Secrets need no name at all, and produce no name error.
	e, _ := Run(Context{Workflows: wfOK(), Defaults: defsWithStores(), Image: imageOK(), Kube: kubeOK(), CheckKubernetes: true, Env: func(string) (string, bool) { return "v", true }})
	if len(e) != 0 {
		t.Errorf("valid secret names should pass, got %v", e)
	}
}

// TestCheckCredRejectsReservedPrefix pins the namespace reservation. An -env
// credential is mounted under the variable name it gives, sharing one namespace
// with the names derived for literals; rejecting the prefix here is what makes a
// derived name and an operator's name structurally unable to meet. The shared
// name rules accept a leading underscore, so this cannot be left to them.
func TestCheckCredRejectsReservedPrefix(t *testing.T) {
	run := func(envVar string) []Issue {
		d := &spec.Defaults{Security: spec.Security{Users: []spec.User{{Name: "ops", PasswordEnv: envVar}}}}
		e, _ := Run(Context{Workflows: wfOK(), Defaults: d, Env: func(string) (string, bool) { return "v", true }})
		return e
	}
	want := "is reserved for the mount names this tool derives for itself"
	if e := run(spec.GeneratedNamePrefix + "SECURITY_USER_OPS_PASSWORD"); !hasErr(e, want) {
		t.Errorf("an -env inside the reserved prefix must be rejected, got %v", e)
	}
	// The prefix is rejected wherever it starts the name, not only on an exact
	// derived-name match -- the whole namespace is reserved.
	if e := run(spec.GeneratedNamePrefix + "ANYTHING"); !hasErr(e, want) {
		t.Errorf("the whole prefix namespace must be reserved, got %v", e)
	}
	// A name that merely contains it, or starts with a bare underscore, is fine.
	for _, ok := range []string{"MY_GEN_PASSWORD", "_MY_PASSWORD", "SOL_PASSWORD"} {
		if e := run(ok); hasErr(e, want) {
			t.Errorf("%q is outside the reserved prefix and must be accepted, got %v", ok, e)
		}
	}
}

func TestCheckLibsNFSFields(t *testing.T) {
	// nfs.server/path land unquoted in the PersistentVolume manifest piped to
	// kubectl, so a newline (which would inject a sibling key) is rejected.
	kube := func(server, path string) *spec.Kubernetes {
		k := kubeOK()
		k.Libs = &spec.Libs{PVC: &spec.LibsPVC{
			Create: &spec.PVCCreate{Storage: "1Gi", NFS: spec.NFS{Server: server, Path: path}},
		}}
		return k
	}
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: kube("nfs1.corp\nreadOnly: false", "/libs"), CheckKubernetes: true}); !hasErr(e, "nfs.server") {
		t.Errorf("want nfs.server rejection, got %v", e)
	}
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: kube("nfs1.corp.example", "/libs\nreadOnly: false"), CheckKubernetes: true}); !hasErr(e, "nfs.path") {
		t.Errorf("want nfs.path rejection, got %v", e)
	}
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: kube("nfs1.corp.example", "/solace-libs"), CheckKubernetes: true}); hasErr(e, "nfs.") {
		t.Errorf("valid nfs server/path should pass, got %v", e)
	}
}

// TestKubeQuantitiesAndDownloadImage covers the kubernetes values the manifest
// writes unquoted (CR-0001): cpu and memory are the module's quantity checks,
// the libs claim size the tool's own quantity rule, and the download image the
// module's image grammar. Each injection would otherwise add keys to a
// document piped to kubectl apply; each valid spelling must still pass.
func TestKubeQuantitiesAndDownloadImage(t *testing.T) {
	const inject = "1Gi\n    securityContext:\n      privileged: true"
	run := func(k *spec.Kubernetes) []Issue {
		errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: k, CheckKubernetes: true})
		return errs
	}
	moduleFields := []struct {
		field string
		ok    []string
		set   func(k *spec.Kubernetes, v string)
	}{
		{"kubernetes.resources.cpu", []string{"1", "500m", "0.5", "1.5"}, func(k *spec.Kubernetes, v string) { k.Resources.CPU = v }},
		{"kubernetes.resources.memory", []string{"1", "512Mi", "1Gi", "2Ti", "100k", "1e3", "0.5Gi"}, func(k *spec.Kubernetes, v string) { k.Resources.Memory = v }},
	}
	for _, f := range moduleFields {
		for _, v := range f.ok {
			k := kubeOK()
			f.set(k, v)
			if errs := run(k); len(errs) != 0 {
				t.Errorf("%s %q is a valid quantity, got %v", f.field, v, errs)
			}
		}
		for _, v := range []string{inject, "1 Gi", "1GB", "-1", "+1", "Gi", "1Gi;", "${MEMORY}"} {
			k := kubeOK()
			f.set(k, v)
			if errs := run(k); len(errs) != 1 || !errs[0].Shared || !hasErr(errs, "env.yaml: "+f.field+": must be a number with an optional fraction") {
				t.Errorf("%s %q must be the module's one error, got %v", f.field, v, errs)
			}
		}
	}

	storage := func(v string) *spec.Kubernetes {
		k := kubeOK()
		k.Libs = &spec.Libs{PVC: &spec.LibsPVC{Create: &spec.PVCCreate{Storage: v, NFS: spec.NFS{Server: "nfs1", Path: "/libs"}}}}
		return k
	}
	for _, v := range []string{"1", "500m", "0.5", ".5", "1.", "512Mi", "1Gi", "2Ti", "100k", "1e3", "5E-1"} {
		if errs := run(storage(v)); hasErr(errs, "is not a Kubernetes quantity") {
			t.Errorf("libs.pvc.create.storage %q is a valid quantity, got %v", v, errs)
		}
	}
	for _, v := range []string{inject, "1 Gi", "1GB", "-1", "+1", "Gi", "1Gi;", "${MEMORY}"} {
		if errs := run(storage(v)); !hasErr(errs, "libs.pvc.create.storage "+strconv.Quote(v)+" is not a Kubernetes quantity") {
			t.Errorf("libs.pvc.create.storage %q must be refused as a quantity, got %v", v, errs)
		}
	}

	download := func(img envblock.ImageRef) *spec.Kubernetes {
		k := kubeOK()
		k.Libs = &spec.Libs{Download: &spec.LibsDownload{URLs: []string{"https://x/a.jar"}, Image: img}}
		return k
	}
	for _, img := range []envblock.ImageRef{
		{Name: "busybox", Tag: "1.37"},
		{Registry: "registry.local:5000", Name: "tools/busybox", Tag: "sha256:" + strings.Repeat("0", 64)},
	} {
		if errs := run(download(img)); len(errs) != 0 {
			t.Errorf("download image %+v is valid, got %v", img, errs)
		}
	}
	for _, c := range []struct {
		img  envblock.ImageRef
		want string
	}{
		{envblock.ImageRef{Name: "busybox", Tag: "1.37\n        securityContext:\n          privileged: true"}, "kubernetes.libs.download.image.tag: the tag must be"},
		{envblock.ImageRef{Name: "busybox 1.37", Tag: "1"}, "kubernetes.libs.download.image.name: the repository must be"},
		{envblock.ImageRef{Name: "busybox;id", Tag: "1"}, "kubernetes.libs.download.image.name: the repository must be"},
		{envblock.ImageRef{Registry: "reg $(evil)", Name: "busybox", Tag: "1"}, "kubernetes.libs.download.image.registry: the registry must be a host name"},
		{envblock.ImageRef{Name: "busybox"}, "kubernetes.libs.download.image.tag: needs a tag or a sha256 digest"},
	} {
		if errs := run(download(c.img)); len(errs) != 1 || !errs[0].Shared || !hasErr(errs, "env.yaml: "+c.want) {
			t.Errorf("download image %+v: want the module's one error %q, got %v", c.img, c.want, errs)
		}
	}
	// No image stated: the tool's default busybox is filled in before the check.
	if errs := run(download(envblock.ImageRef{})); len(errs) != 0 {
		t.Errorf("an unstated download image takes the default, got %v", errs)
	}
}

func TestPasswordConflictOnSameBinder(t *testing.T) {
	// Two files declaring the same connection tuple with different passwords
	// collapse into one binder, so only the first password would survive. That is
	// an auth mismatch, not a preference -- it is fatal.
	a := vMQ("Q1", spec.DestQueue, false)
	b := vMQ("Q2", spec.DestQueue, false)
	b.PasswordEnv = "OTHER_MQ_PASSWORD"
	wfs := []spec.Workflow{
		wf("0.yaml", vSolace("S1", spec.DestQueue, ""), a),
		wf("1.yaml", vSolace("S2", spec.DestQueue, ""), b),
	}
	e, _ := Run(Context{Workflows: wfs, Defaults: &spec.Defaults{}})
	if !hasErr(e, "conflicting password for the same binder") {
		t.Errorf("want password-conflict error, got %v", e)
	}
	// The same tuple with the same password is the normal shared-binder case.
	same := []spec.Workflow{
		wf("0.yaml", vSolace("S1", spec.DestQueue, ""), vMQ("Q1", spec.DestQueue, false)),
		wf("1.yaml", vSolace("S2", spec.DestQueue, ""), vMQ("Q2", spec.DestQueue, false)),
	}
	if e, _ := Run(Context{Workflows: same, Defaults: defsWithStores()}); hasErr(e, "conflicting password") {
		t.Errorf("identical passwords on one binder should pass, got %v", e)
	}
	// Distinct tuples (different queue-manager) are distinct binders, so their
	// passwords are free to differ.
	other := vMQ("Q2", spec.DestQueue, false)
	other.QueueManager = "QM2"
	other.PasswordEnv = "OTHER_MQ_PASSWORD"
	distinct := []spec.Workflow{
		wf("0.yaml", vSolace("S1", spec.DestQueue, ""), vMQ("Q1", spec.DestQueue, false)),
		wf("1.yaml", vSolace("S2", spec.DestQueue, ""), other),
	}
	if e, _ := Run(Context{Workflows: distinct, Defaults: defsWithStores()}); hasErr(e, "conflicting password") {
		t.Errorf("different binders may hold different passwords, got %v", e)
	}
}

// TestSecurityUserRoles pins checkSecurityUserRoles: an empty role and an
// unsafe-charset role are each rejected naming both indices, while a real
// authority name validates clean. Deliberately not an allowlist -- the
// connector owns the role vocabulary, so an unrecognized-but-well-formed name
// must pass rather than being second-guessed here.
func TestSecurityUserRoles(t *testing.T) {
	cases := []struct {
		name  string
		roles []string
		want  string // "" means expect no roles error
	}{
		{"admin is fine", []string{"admin"}, ""},
		{"unknown but well-formed role is not second-guessed", []string{"auditor"}, ""},
		{"several roles", []string{"admin", "auditor"}, ""},
		{"empty role", []string{""}, "security.users[0].roles[0] is empty"},
		{"whitespace-only role", []string{"   "}, "security.users[0].roles[0] is empty"},
		{"shell metacharacter", []string{"admin;rm"}, "contains an unsafe character"},
		{"embedded space", []string{"read only"}, "contains an unsafe character"},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			d := defsWithStores()
			d.Security.Users = []spec.User{{Name: "ops", Password: "p", Roles: c.roles}}
			errs, _ := Run(Context{Workflows: wfOK(), Defaults: d})
			if c.want == "" {
				if hasErr(errs, "roles") {
					t.Errorf("roles %v should validate clean, got %v", c.roles, errs)
				}
				return
			}
			if !hasErr(errs, c.want) {
				t.Errorf("roles %v: want error containing %q, got %v", c.roles, c.want, errs)
			}
		})
	}

	// Both texts are mirrored verbatim by the generator page's JS validator, so
	// pin them in full the way TestCommandGuardMessages does for the
	// deploy-command wording: the substring checks above would let the two
	// validators drift in the half they do not cover.
	dw := defsWithStores()
	dw.Security.Users = []spec.User{{Name: "ops", Password: "p", Roles: []string{"", "bad;role"}}}
	werrs, _ := Run(Context{Workflows: wfOK(), Defaults: dw})
	for _, want := range []string{
		`security.users[0].roles[0] is empty: give the role a name (for example "admin", which grants the read/write access needed to POST to /actuator/workflows) or drop the entry`,
		`security.users[0].roles[1] "bad;role" contains an unsafe character (` + UnsafeTokenReason + `); a role is an authority name passed to the connector verbatim`,
	} {
		if !hasErr(werrs, want) {
			t.Errorf("error wording drifted from the text the generator page mirrors:\n  want %s\n  got  %v", want, werrs)
		}
	}

	// No roles at all is the read-only default and must stay clean.
	d := defsWithStores()
	d.Security.Users = []spec.User{{Name: "ops", Password: "p"}}
	if errs, _ := Run(Context{Workflows: wfOK(), Defaults: d}); hasErr(errs, "roles") {
		t.Errorf("a user with no roles should validate clean, got %v", errs)
	}
}

// TestStatusUserReservedName pins checkStatusUser's name-collision rule: a
// configured security.users entry named spec.StatusUserName collides with the
// tool's own reserved read-only status account and is rejected, naming the
// index like the surrounding checks do. A differently-named user is fine.
func TestStatusUserReservedName(t *testing.T) {
	d := defsWithStores()
	d.Security.Users = []spec.User{{Name: "ops", Password: "p"}, {Name: spec.StatusUserName, Password: "p"}}
	errs, _ := Run(Context{Workflows: wfOK(), Defaults: d})
	n := 0
	for _, e := range errs {
		if strings.Contains(e.String(), spec.StatusUserName) && strings.Contains(e.String(), "reserved") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want exactly one reserved-name error, got %d in %v", n, errs)
	}
	if !hasErr(errs, "security.users[1].name") {
		t.Errorf("want the error to name the index, got %v", errs)
	}

	// A differently-named user does not collide.
	d2 := defsWithStores()
	d2.Security.Users = []spec.User{{Name: "ops", Password: "p"}}
	if e, _ := Run(Context{Workflows: wfOK(), Defaults: d2}); hasErr(e, "reserved") {
		t.Errorf("a differently-named user should not trip the reserved-name check, got %v", e)
	}
}

// TestStatusUserPasswordEnvCharset pins checkStatusUser's charset gate on
// spec.StatusUserPasswordEnvVar: absent or empty is fine (the tool generates a
// password), a value using only printable ASCII outside the excluded set is
// fine, and each excluded character -- whitespace, both quote styles,
// backslash, a ${...} placeholder character, a control character, and a
// non-ASCII byte -- is rejected. The error text never echoes the value.
func TestStatusUserPasswordEnvCharset(t *testing.T) {
	const secret = "s3cr3t-do-not-log-me"
	run := func(env func(string) (string, bool)) []Issue {
		errs, _ := Run(Context{Workflows: wfOK(), Defaults: defsWithStores(), Env: env})
		return errs
	}

	if e := run(nil); hasErr(e, spec.StatusUserPasswordEnvVar) {
		t.Errorf("nil Env should not trip the password check, got %v", e)
	}
	if e := run(func(string) (string, bool) { return "", false }); hasErr(e, spec.StatusUserPasswordEnvVar) {
		t.Errorf("unset env var should be fine, got %v", e)
	}
	if e := run(func(string) (string, bool) { return "", true }); hasErr(e, spec.StatusUserPasswordEnvVar) {
		t.Errorf("empty env var should be fine, got %v", e)
	}
	if e := run(func(string) (string, bool) { return secret, true }); hasErr(e, spec.StatusUserPasswordEnvVar) {
		t.Errorf("a good value should be fine, got %v", e)
	}

	bad := []struct {
		name string
		val  string
	}{
		{"space", secret + " x"},
		{"double quote", secret + `"`},
		{"single quote", secret + "'"},
		{"backslash", secret + `\`},
		{"dollar-brace", secret + "${x}"},
		{"control char", secret + "\x01"},
		{"non-ASCII byte", secret + "\xff"},
	}
	for _, c := range bad {
		e := run(func(string) (string, bool) { return c.val, true })
		if !hasErr(e, spec.StatusUserPasswordEnvVar) {
			t.Errorf("%s: want a password-charset error, got %v", c.name, e)
		}
		for _, issue := range e {
			if strings.Contains(issue.String(), secret) {
				t.Errorf("%s: error text must never echo the secret value, got %q", c.name, issue.String())
			}
		}
	}
}

func TestPasswordConflictSolaceSide(t *testing.T) {
	// The Solace branch keys on client-password rather than password.
	a := vSolace("Q1", spec.DestQueue, "")
	b := vSolace("Q2", spec.DestQueue, "")
	b.ClientPassEnv = "OTHER_SOLACE_PASSWORD"
	wfs := []spec.Workflow{
		wf("0.yaml", a, vMQ("M1", spec.DestQueue, false)),
		wf("1.yaml", b, vMQ("M2", spec.DestQueue, false)),
	}
	if e, _ := Run(Context{Workflows: wfs, Defaults: defsWithStores()}); !hasErr(e, "conflicting password for the same binder") {
		t.Errorf("want solace password-conflict error, got %v", e)
	}
}

// TestCheckSyslogRunsForEveryPlatform is why checkSyslog moved out of checkKube:
// syslog is a top-level key now, so a docker-only or podman-only run has to
// validate it too. Under the old placement it went unchecked everywhere it had
// just started applying.
func TestCheckSyslogRunsForEveryPlatform(t *testing.T) {
	bad := &spec.Syslog{Host: "h", Port: 514, Protocol: "xxx"}
	for _, c := range []struct {
		name string
		ctx  Context
	}{
		{"docker", Context{Docker: dockerOK(), CheckDocker: true}},
		{"podman", Context{Podman: podmanOK(), CheckPodman: true}},
		{"config only", Context{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := c.ctx
			ctx.Workflows = wfOK()
			ctx.Image = imageOK()
			ctx.Defaults = &spec.Defaults{Syslog: bad}
			errs, _ := Run(ctx)
			if !hasErr(errs, `must be "udp" or "tcp"`) {
				t.Errorf("syslog must be validated on %s too, got %v", c.name, errs)
			}
		})
	}
}

// ---- the credentials Secret is built only when something needs it ---------------

// credsName is the credentials Secret the tool derives for kubeOK.
const credsName = "c" + spec.CredentialsSecretSuffix

// credentialsDerived reports whether the config puts a credential in the
// application config, which is what makes the tool build the credentials
// Secret (spec.Kubernetes.CreatedNames, and so the derived-name check).
func credentialsDerived(t *testing.T, wfs []spec.Workflow, d *spec.Defaults) bool {
	t.Helper()
	for _, o := range kubeOK().CreatedNames(imageOK(), usesCredentials(resolvedOf(wfs, d), d)) {
		if o.Name == credsName {
			return true
		}
	}
	return false
}

// resolvedOf resolves each side's conn-ref as Run does before its rules.
func resolvedOf(wfs []spec.Workflow, d *spec.Defaults) []spec.Workflow {
	out := make([]spec.Workflow, len(wfs))
	for i, w := range wfs {
		out[i] = w
		out[i].Source, out[i].Target = d.Resolve(w.Source), d.Resolve(w.Target)
	}
	return out
}

// TestNoCredentialsNoError is the reason the credentials Secret is derived
// rather than mandatory: a config whose connections need no authentication
// builds no Secret and asks for no key, while one with an account builds it.
func TestNoCredentialsNoError(t *testing.T) {
	anon := spec.Side{System: spec.SystemSolace, Host: "tcp://b:55555", MsgVPN: "prod", DestKind: spec.DestQueue, Dest: "Q"}
	mq := spec.Side{System: spec.SystemMQ, ConnName: "h(1414)", QueueManager: "QM", Channel: "CH", DestKind: spec.DestQueue, Dest: "M"}
	errs, warns := Run(Context{
		Workflows: []spec.Workflow{wf("x.yaml", anon, mq)},
		Defaults:  &spec.Defaults{}, Image: imageOK(), Kube: kubeOK(), CheckKubernetes: true,
	})
	if len(errs) != 0 || hasErr(warns, "credentials") {
		t.Errorf("a config with no credentials needs no Secret: %v %v", errs, warns)
	}
	if credentialsDerived(t, []spec.Workflow{wf("x.yaml", anon, mq)}, &spec.Defaults{}) {
		t.Error("no account, so no credentials Secret is derived")
	}
	if !credentialsDerived(t, []spec.Workflow{wf("x.yaml", vSolacePlainTCP("Q", spec.DestQueue), mq)}, &spec.Defaults{}) {
		t.Error("a binder account derives the credentials Secret")
	}
	if n, created := kubeOK().CredentialsSecretName(); !created || n != credsName {
		t.Errorf("CredentialsSecretName() = %q, %v; want %q, true", n, created, credsName)
	}
}

// TestCredentialsFoundOutsideAWorkflowSide walks the positions that are easy to
// forget: a management account and the password of a store a connection
// selects mount through the same Secret as a binder credential does. A store
// nothing selects puts no password in the config, so it asks for nothing.
func TestCredentialsFoundOutsideAWorkflowSide(t *testing.T) {
	anon := spec.Side{System: spec.SystemSolace, Host: "tcp://b:55555", MsgVPN: "prod", DestKind: spec.DestQueue, Dest: "Q"}
	mq := spec.Side{System: spec.SystemMQ, ConnName: "h(1414)", QueueManager: "QM", Channel: "CH", DestKind: spec.DestQueue, Dest: "M"}
	mqTLS := mq
	mqTLS.TLS, mqTLS.Cipher, mqTLS.Truststore = true, "TLS_RSA_WITH_AES_256_CBC_SHA256", "ts"
	store := &spec.Defaults{TLS: spec.TLSConfig{Stores: map[string]*spec.Store{"ts": {Existing: &spec.StoreExisting{PKCS12: "t.p12"}, PasswordEnv: "TRUSTSTORE_PASSWORD"}}}}
	// A session with an account, reached only through leaderElection: no
	// workflow side uses it, so only the session can put it in the config.
	sess := anon
	sess.ClientUser, sess.ClientPassEnv = "mgmt", "MGMT_PASSWORD"
	viaConnRef := &spec.Defaults{
		Connections:    map[string]spec.Side{"mgmt": sess},
		LeaderElection: spec.LeaderElection{Present: true, Mode: spec.LeaderActiveStby, Queue: "q", ConnRef: "mgmt"},
	}
	unrendered := &spec.Defaults{LeaderElection: spec.LeaderElection{Present: true, Mode: spec.LeaderStandalone, Session: &sess}}

	for _, c := range []struct {
		name string
		wf   spec.Workflow
		defs *spec.Defaults
		want bool
	}{
		{"a management account", wf("x.yaml", anon, mq), &spec.Defaults{Security: spec.Security{Users: []spec.User{{Name: "ops", PasswordEnv: "OPS_PASSWORD"}}}}, true},
		{"a selected store's password", wf("x.yaml", anon, mqTLS), store, true},
		{"an unselected store's password", wf("x.yaml", anon, mq), store, false},
		{"a conn-ref leader session no workflow uses", wf("x.yaml", anon, mq), viaConnRef, true},
		{"a session standalone never renders", wf("x.yaml", anon, mq), unrendered, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := credentialsDerived(t, []spec.Workflow{c.wf}, c.defs); got != c.want {
				t.Errorf("%s: credentials Secret derived = %v, want %v", c.name, got, c.want)
			}
		})
	}
}

// TestLibsPVNameLengthIsCapped covers what namespacing the PersistentVolume
// name costs: the name is still a single DNS-1123 label, so a long namespace
// plus a long kubernetes.name (which the claim is named after) can exceed 63
// characters. Caught at the gate with both keys named, rather than by the
// API server part-way through an apply that has already created other objects.
func TestLibsPVNameLengthIsCapped(t *testing.T) {
	k := kubeOK()
	k.Name, k.Namespace = strings.Repeat("a", 30), strings.Repeat("n", 30)
	k.Libs = &spec.Libs{PVC: &spec.LibsPVC{Create: &spec.PVCCreate{
		Storage: "1Gi", NFS: spec.NFS{Server: "nfs1", Path: "/libs"},
	}}}
	errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: k, CheckKubernetes: true})
	if !hasErr(errs, "derives the PersistentVolume name") || !hasErr(errs, "shorten kubernetes.name or kubernetes.namespace") {
		t.Errorf("an over-long derived PV name must be refused, got %v", errs)
	}

	// A name that fits is not flagged, so the check cannot simply always fire.
	k.Name = "solmq"
	k.Namespace = "solconnector-tps-sit"
	errs, _ = Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: k, CheckKubernetes: true})
	if hasErr(errs, "exceeds the 63-char DNS-1123 limit") {
		t.Errorf("a name that fits must not be flagged, got %v", errs)
	}
}

// An MQ connection with tls: true and no cipher suite would not use TLS -- the
// IBM MQ client negotiates it only when one is set -- so validate warns, once,
// where the connection is written; never an error. cipher:, an
// ssl-cipher-suite or ssl-cipher-spec key of its own, or one from mq-defaults
// each count as a cipher suite.
func TestMQTLSWithoutCipherWarns(t *testing.T) {
	const msg = "mq: tls: true sets no cipher suite, and the IBM MQ client negotiates TLS only when one is set, so this connection would not use TLS"
	keyNode := func(k string) *yaml.Node {
		return &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Value: k}, {Kind: yaml.ScalarNode, Value: "ANY_TLS12"}}}
	}
	tlsMQ := func(edit func(*spec.Side)) spec.Side {
		s := vMQ("M", spec.DestQueue, true)
		if edit != nil {
			edit(&s)
		}
		return s
	}
	refSide := spec.Side{System: spec.SystemMQ, ConnRef: "core", DestKind: spec.DestQueue, Dest: "M"}
	conn := tlsMQ(func(s *spec.Side) { s.DestKind, s.Dest = "", "" })
	for _, c := range []struct {
		name  string
		side  spec.Side
		defs  *spec.Defaults
		where string // the warning's label and file; "" for none
		file  string
	}{
		{"inline side without cipher", tlsMQ(nil), &spec.Defaults{}, "target ", "x.yaml"},
		{"cipher:", tlsMQ(func(s *spec.Side) { s.Cipher = "TLS_X" }), &spec.Defaults{}, "", ""},
		{"ssl-cipher-spec of its own", tlsMQ(func(s *spec.Side) { s.Extra = keyNode("ssl-cipher-spec") }), &spec.Defaults{}, "", ""},
		{"sslCipherSuite from mq-defaults", tlsMQ(nil), &spec.Defaults{MQDefaults: keyNode("sslCipherSuite")}, "", ""},
		{"no tls", vMQ("M", spec.DestQueue, false), &spec.Defaults{}, "", ""},
		{"conn-ref: once, on the connection", refSide, &spec.Defaults{Connections: map[string]spec.Side{"core": conn}}, "connections.core ", "env.yaml"},
	} {
		t.Run(c.name, func(t *testing.T) {
			errs, warns := Run(Context{Workflows: []spec.Workflow{wf("x.yaml", vSolace("Q", spec.DestQueue, ""), c.side)}, Defaults: c.defs})
			if hasErr(errs, msg) {
				t.Errorf("a missing cipher suite must not be an error: %v", errs)
			}
			n := 0
			for _, w := range warns {
				if strings.Contains(w.Msg, msg) {
					n++
					if c.where == "" || !strings.HasPrefix(w.Msg, c.where+msg) || w.File != c.file {
						t.Errorf("warning %v, want it on %q in %s", w, c.where, c.file)
					}
				}
			}
			if want := map[bool]int{true: 1, false: 0}[c.where != ""]; n != want {
				t.Errorf("warned %d times, want %d: %v", n, want, warns)
			}
		})
	}
}

// kubernetes.placement.nodeSelector is held to the label syntax the API
// server enforces: a key is a name of at most 63 characters, optionally after
// a DNS subdomain prefix and '/'; a value is empty or such a name. Each bad
// key or value is its own error, naming it.
func TestCheckKubeNodeSelector(t *testing.T) {
	run := func(sel map[string]string) []Issue {
		return kubeWith(func(k *spec.Kubernetes) { k.Placement.NodeSelector = sel })
	}
	good := map[string]string{"kubernetes.io/os": "linux", "node-role.example.com/connector": "", "zone": "ap-southeast-1a", "Rack_2.b": "A-1"}
	if errs := run(good); len(errs) != 0 {
		t.Errorf("valid labels must pass: %v", errs)
	}
	long := strings.Repeat("a", 64)
	for _, c := range []struct{ key, val, want string }{
		{"bad key", "x", `kubernetes.placement.nodeSelector: "bad key" is not a Kubernetes label key`},
		{"-lead", "x", `"-lead" is not a Kubernetes label key`},
		{"a/b/c", "x", `"a/b/c" is not a Kubernetes label key`},
		{"Example.com/os", "x", `"Example.com/os" is not a Kubernetes label key`},
		{"/os", "x", `"/os" is not a Kubernetes label key`},
		{long, "x", `"` + long + `" is not a Kubernetes label key`},
		{"zone", "-a", `kubernetes.placement.nodeSelector.zone: "-a" is not a Kubernetes label value`},
		{"zone", "a b", `"a b" is not a Kubernetes label value`},
		{"zone", long, `"` + long + `" is not a Kubernetes label value`},
		{"zone", "${ZONE}", `"${ZONE}" is not a Kubernetes label value`},
	} {
		if errs := run(map[string]string{c.key: c.val}); !hasErr(errs, c.want) {
			t.Errorf("%q: %q: want %q, got %v", c.key, c.val, c.want, errs)
		}
	}
}

// kubeWith runs validate over a valid kubernetes section edited by edit,
// returning the errors.
func kubeWith(edit func(*spec.Kubernetes)) []Issue {
	k := kubeOK()
	edit(k)
	errs, _ := Run(Context{Workflows: wfOK(), Defaults: &spec.Defaults{}, Image: imageOK(), Kube: k, CheckKubernetes: true})
	return errs
}

// Each toleration is held to the rules the API server applies: a known
// operator and effect, a key unless operator: Exists, no value with Exists,
// label syntax for the key and value, and tolerationSeconds only with
// effect: NoExecute. An entry that states nothing would tolerate every taint,
// so it is refused outright.
func TestCheckKubeTolerations(t *testing.T) {
	secs := int64(60)
	ok := []spec.Toleration{
		{Key: "dedicated", Operator: "Equal", Value: "solace", Effect: "NoSchedule"},
		{Key: "example.com/gpu", Effect: "PreferNoSchedule"},
		{Operator: "Exists"},
		{Key: "node.kubernetes.io/unreachable", Operator: "Exists", Effect: "NoExecute", TolerationSeconds: &secs},
	}
	if errs := kubeWith(func(k *spec.Kubernetes) { k.Placement.Tolerations = ok }); len(errs) != 0 {
		t.Errorf("valid tolerations must pass: %v", errs)
	}
	for _, c := range []struct {
		tol  spec.Toleration
		want string
	}{
		{spec.Toleration{}, "kubernetes.placement.tolerations[0] is empty: Kubernetes reads a toleration with no fields as one that tolerates every taint"},
		{spec.Toleration{Value: "x"}, "kubernetes.placement.tolerations[0]: a toleration without a key matches every taint, which only operator: Exists can express"},
		{spec.Toleration{Key: "k", Operator: "Exists", Value: "x"}, `tolerations[0]: operator: Exists matches the key alone, so it takes no value; remove value: "x"`},
		{spec.Toleration{Key: "k", Operator: "equal"}, `tolerations[0].operator: "equal" is not one Kubernetes accepts`},
		{spec.Toleration{Key: "k", Effect: "NoScheduled"}, `tolerations[0].effect: "NoScheduled" is not one Kubernetes accepts`},
		{spec.Toleration{Key: "bad key"}, `tolerations[0].key: "bad key" is not a Kubernetes label key`},
		{spec.Toleration{Key: "k", Value: "-x"}, `tolerations[0].value: "-x" is not a Kubernetes label value`},
		{spec.Toleration{Key: "k", Effect: "NoSchedule", TolerationSeconds: &secs}, "tolerations[0]: tolerationSeconds bounds how long the pod stays on a node after a NoExecute taint appears, so it needs effect: NoExecute"},
	} {
		if errs := kubeWith(func(k *spec.Kubernetes) { k.Placement.Tolerations = []spec.Toleration{c.tol} }); !hasErr(errs, c.want) {
			t.Errorf("%+v: want %q, got %v", c.tol, c.want, errs)
		}
	}
	// The empty entry is reported alone: no rule after it piles on.
	if errs := kubeWith(func(k *spec.Kubernetes) { k.Placement.Tolerations = []spec.Toleration{{}} }); len(errs) != 1 {
		t.Errorf("an empty toleration is one error, got %v", errs)
	}
}

// spread takes none, preferred or required (the module's word). affinity is
// checked for its outline only -- a mapping of the three affinity kinds, plain
// keys, no anchors -- and may not carry a podAntiAffinity beside a spread.
func TestCheckKubeSpreadAndAffinity(t *testing.T) {
	node := func(src string) *yaml.Node {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
			t.Fatal(err)
		}
		return doc.Content[0]
	}
	valid := node("nodeAffinity:\n  requiredDuringSchedulingIgnoredDuringExecution:\n    nodeSelectorTerms:\n      - matchExpressions:\n          - key: kubernetes.io/arch\n            operator: In\n            values:\n              - amd64\npodAntiAffinity:\n  preferredDuringSchedulingIgnoredDuringExecution:\n    - weight: 1\n      podAffinityTerm:\n        topologyKey: kubernetes.io/hostname\n")
	for _, spread := range []string{"", spec.SpreadNone} {
		if errs := kubeWith(func(k *spec.Kubernetes) { k.Placement.Spread, k.Placement.Affinity = spread, *valid }); len(errs) != 0 {
			t.Errorf("spread %q with a valid affinity must pass: %v", spread, errs)
		}
	}
	if errs := kubeWith(func(k *spec.Kubernetes) { k.Placement.Affinity = *node("~\n") }); hasErr(errs, "affinity") {
		t.Errorf("affinity: with no value is unset, not an error: %v", errs)
	}
	for _, c := range []struct {
		name   string
		spread string
		aff    *yaml.Node
		want   string
		shared bool
	}{
		{"unknown spread", "always", nil, "env.yaml: kubernetes.placement.spread: is not one of none, preferred or required", true},
		{"not a mapping", "", node("- nodeAffinity\n"), "kubernetes.placement.affinity must be a mapping of nodeAffinity, podAffinity and podAntiAffinity", false},
		{"unknown kind", "", node("nodeAfinity:\n  x: y\n"), "kubernetes.placement.affinity.nodeAfinity is not an affinity kind", false},
		{"anti-affinity twice", spec.SpreadRequired, node("podAntiAffinity:\n  x: y\n"), "kubernetes.placement.affinity.podAntiAffinity and placement.spread: required both write the pod's anti-affinity", false},
		{"an alias", "", node("nodeAffinity: &a\n  x: y\npodAffinity: *a\n"), "kubernetes.placement.affinity uses a YAML anchor or alias", false},
		{"a key that is not plain", "", node("nodeAffinity:\n  \"a: b\": x\n"), `kubernetes.placement.affinity has the key "a: b", which is not a Kubernetes field name or label key`, false},
	} {
		edit := func(k *spec.Kubernetes) {
			k.Placement.Spread = c.spread
			if c.aff != nil {
				k.Placement.Affinity = *c.aff
			}
		}
		errs := kubeWith(edit)
		if len(errs) != 1 || errs[0].Shared != c.shared || !hasErr(errs, c.want) {
			t.Errorf("%s: want one error %q (Shared %v), got %v", c.name, c.want, c.shared, errs)
		}
	}
}

// TestSafeTokenCharset pins the one charset behind SafeToken: execguard's
// UnsafeChars plus '~', whitespace over all of Unicode, control characters
// including C1, invisible format characters and invalid UTF-8.
func TestSafeTokenCharset(t *testing.T) {
	for _, c := range []struct {
		name string
		s    string
		want bool
	}{
		{"plain name", "my-ns.1_a:b=c,d@e+f/g", true},
		{"empty", "", true},
		{"embedded tilde", "RUNNER~1", false},
		{"leading tilde", "~/x", false},
		{"shell metacharacter", "a;b", false},
		{"dollar", "a$b", false},
		{"backslash", `a\b`, false},
		{"space", "a b", false},
		{"unicode space", "a\u00a0b", false},
		{"next line", "a\u0085b", false},
		{"DEL", "a\x7fb", false},
		{"C1 control as UTF-8", "a\xc2\x9bb", false},
		{"invisible zero-width space", "a\u200bb", false},
		{"invalid UTF-8", "a\x9bb", false},
	} {
		if got := SafeToken(c.s); got != c.want {
			t.Errorf("%s: SafeToken(%q) = %v, want %v", c.name, c.s, got, c.want)
		}
	}
}

// TestSafeHostPathCharset pins the host-path gate against the same charset: it
// admits '~' (a Windows 8.3 short name) and '\' (a Windows-authored path), and
// refuses everything else SafeToken refuses.
func TestSafeHostPathCharset(t *testing.T) {
	for _, c := range []struct {
		name string
		s    string
		want bool
	}{
		{"unix path", "/opt/certs/truststore.jks", true},
		{"windows path", `C:\certs\truststore.jks`, true},
		{"short name tilde", `C:\Users\RUNNER~1\certs`, true},
		{"space", "/opt/my libs", false},
		{"shell metacharacter", "/opt/a;b", false},
		{"quote", `/opt/a"b`, false},
		{"C1 control as UTF-8", "/opt/a\xc2\x9bb", false},
		{"invisible zero-width space", "/opt/a\u200bb", false},
		{"invalid UTF-8", "/opt/a\x9bb", false},
	} {
		if got := safeHostPath(c.s); got != c.want {
			t.Errorf("%s: safeHostPath(%q) = %v, want %v", c.name, c.s, got, c.want)
		}
	}
}
