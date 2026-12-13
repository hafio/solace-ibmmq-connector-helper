package spec

import (
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestParseWorkflowSolaceAndMQ(t *testing.T) {
	data := []byte(`
enabled: false
source:
  solace:
    host: tcps://b:55443
    msg-vpn: prod
    client-username-env: EDGE_SOLACE_USER
    client-password-env: EDGE_SOLACE_PASS
    truststore: solace-ca
    keystore: solace-client
    key-alias: sc
    queue: Q.IN
    api-properties:
      REAPPLY_SUBSCRIPTIONS: true
target:
  mq:
    conn-name: h(1414)
    queue-manager: QM1
    channel: CH
    user-env: EDGE_MQ_USER
    password-env: EDGE_MQ_PASS
    tls: true
    cipher: TLS_X
    truststore: mq-ca
    keystore: mq-client
    key-alias: mc
    topic: T/1
    additional-properties:
      WMQ_SSL_PEER_NAME: "CN=x"
`)
	wf, err := ParseWorkflow(data, "dir/10-x.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if wf.File != "10-x.yaml" || wf.Enabled {
		t.Fatalf("file/enabled: %+v", wf)
	}
	if !wf.SourceSet || !wf.TargetSet {
		t.Fatal("source/target flags")
	}
	s := wf.Source
	if s.System != SystemSolace || s.DestKind != DestQueue || s.Dest != "Q.IN" || s.KeyAlias != "sc" || s.APIProps == nil ||
		s.Truststore != "solace-ca" || s.Keystore != "solace-client" {
		t.Fatalf("source: %+v (apiprops nil=%v)", s, s.APIProps == nil)
	}
	if s.Username().EnvVar != "EDGE_SOLACE_USER" || s.Secret().EnvVar != "EDGE_SOLACE_PASS" {
		t.Fatalf("source solace -env fields not parsed: %+v", s)
	}
	m := wf.Target
	if m.System != SystemMQ || m.DestKind != DestTopic || m.Dest != "T/1" || !m.TLS || m.Cipher != "TLS_X" || m.AddlProps == nil ||
		m.Truststore != "mq-ca" || m.Keystore != "mq-client" || m.KeyAlias != "mc" {
		t.Fatalf("target: %+v", m)
	}
	if m.Username().EnvVar != "EDGE_MQ_USER" || m.Secret().EnvVar != "EDGE_MQ_PASS" {
		t.Fatalf("target mq -env fields not parsed: %+v", m)
	}
}

func TestParseWorkflowConnRef(t *testing.T) {
	wf, err := ParseWorkflow([]byte("source:\n  mq:\n    conn-ref: my-mq\n    queue: A.IN\n"), "10.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s := wf.Source
	if s.System != SystemMQ || s.ConnRef != "my-mq" || s.DestKind != DestQueue || s.Dest != "A.IN" {
		t.Fatalf("conn-ref side: %+v", s)
	}
	if s.SetsConnFields() {
		t.Error("a bare conn-ref side must not report connection fields")
	}
}

func TestConnRefSideMayTuneBinding(t *testing.T) {
	// consumer:/producer: tune one binding, not the connection, so a conn-ref
	// side may set them: SetsConnFields ignores both, and Resolve carries them
	// onto the resolved side alongside the referenced tuple.
	wf, err := ParseWorkflow([]byte("source:\n  mq:\n    conn-ref: my-mq\n    queue: A.IN\n    consumer:\n      concurrency: 4\n"), "10.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s := wf.Source
	if s.Consumer == nil {
		t.Fatal("consumer block should parse on a conn-ref side")
	}
	if s.SetsConnFields() {
		t.Error("consumer/producer are per-binding, so they must not count as connection fields")
	}

	d := &Defaults{Connections: map[string]Side{"my-mq": {
		System: SystemMQ, ConnName: "h(1414)", QueueManager: "QM1", Channel: "CH",
		UserEnv: "MY_MQ_USER", PasswordEnv: "MY_MQ_PASS",
	}}}
	r := d.Resolve(s)
	if r.ConnName != "h(1414)" || r.QueueManager != "QM1" {
		t.Errorf("resolved side lost the referenced tuple: %+v", r)
	}
	if r.Consumer == nil {
		t.Error("resolved side must keep the referring side's consumer block")
	}
	if r.Dest != "A.IN" || r.DestKind != DestQueue {
		t.Errorf("resolved side lost its destination: %+v", r)
	}
}

func TestParseDefaultsConnectionsAndLeaderElection(t *testing.T) {
	d, err := ParseDefaults([]byte(`
connections:
  edge:
    solace:
      host: tcps://b:55443
      msg-vpn: prod
      client-username: u
      client-password-env: EDGE_SOLACE_PASS
      key-alias: sc
  qm:
    mq:
      conn-name: h(1414)
      queue-manager: QM1
      channel: C
      user: u
      password-env: QM_PASS
leaderElection:
  mode: active_standby
  queue: mgmt-q
  conn-ref: edge
  fail-over:
    max-attempts: 5
    back-off-multiplier: 1.5
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Connections) != 2 {
		t.Fatalf("connections = %v", d.Connections)
	}
	if e := d.Connections["edge"]; e.System != SystemSolace || e.Host != "tcps://b:55443" || e.KeyAlias != "sc" {
		t.Fatalf("edge connection: %+v", e)
	}
	if e := d.Connections["edge"]; e.Username().Literal != "u" || e.Secret().EnvVar != "EDGE_SOLACE_PASS" {
		t.Fatalf("edge connection credentials: username=%+v secret=%+v", e.Username(), e.Secret())
	}
	if q := d.Connections["qm"]; q.System != SystemMQ || q.QueueManager != "QM1" {
		t.Fatalf("qm connection: %+v", q)
	}
	if q := d.Connections["qm"]; q.Username().Literal != "u" || q.Secret().EnvVar != "QM_PASS" {
		t.Fatalf("qm connection credentials: username=%+v secret=%+v", q.Username(), q.Secret())
	}
	le := d.LeaderElection
	if !le.Present || le.Mode != LeaderActiveStby || le.Queue != "mgmt-q" || le.ConnRef != "edge" || le.FailOver == nil {
		t.Fatalf("leaderElection: %+v", le)
	}
}

// TestParseDefaultsLeaderSession covers the inline management session under its
// current key. session: shares the solace block shape with a workflow side --
// that is what makes session.* the same interface as solace.java.* -- so
// everything a connection can carry parses here, api-properties included.
func TestParseDefaultsLeaderSession(t *testing.T) {
	d, err := ParseDefaults([]byte(`
leaderElection:
  mode: active_standby
  queue: mgmt-q
  session:
    host: tcps://b:55443
    msg-vpn: prod
    client-username: u
    client-password-env: MGMT_PASS
    key-alias: sc
    api-properties:
      REAPPLY_SUBSCRIPTIONS: true
`))
	if err != nil {
		t.Fatal(err)
	}
	le := d.LeaderElection
	if le.Session == nil {
		t.Fatalf("leaderElection: %+v", le)
	}
	if le.Session.System != SystemSolace || le.Session.Host != "tcps://b:55443" || le.Session.KeyAlias != "sc" {
		t.Fatalf("session: %+v", *le.Session)
	}
	if le.Session.Secret().EnvVar != "MGMT_PASS" {
		t.Errorf("session credentials: %+v", le.Session.Secret())
	}
	if le.Session.APIProps == nil {
		t.Error("session api-properties must parse; consolidate renders them")
	}
}

// TestSideBindingFields pins the predicate validate uses to reject binding keys
// inside a management session. It is the complement of SetsConnFields, which
// deliberately ignores every key here.
func TestSideBindingFields(t *testing.T) {
	node := &yaml.Node{Kind: yaml.MappingNode}
	for _, c := range []struct {
		name string
		side Side
		want []string
	}{
		{"bare tuple", Side{System: SystemSolace, Host: "tcps://b", MsgVPN: "v"}, nil},
		{"queue", Side{DestKind: DestQueue, Dest: "Q"}, []string{DestQueue}},
		{"topic", Side{DestKind: DestTopic, Dest: "T"}, []string{DestTopic}},
		{"consumer", Side{Consumer: node}, []string{"consumer"}},
		{"producer", Side{Producer: node}, []string{"producer"}},
		{"consumer and producer", Side{Consumer: node, Producer: node}, []string{"consumer", "producer"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := c.side.BindingFields(); !slices.Equal(got, c.want) {
				t.Errorf("BindingFields() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestResolveConnRef(t *testing.T) {
	d := &Defaults{Connections: map[string]Side{
		"edge": {System: SystemSolace, Host: "tcps://b", MsgVPN: "v", ClientUser: "u", ClientPassEnv: "EDGE_PASS", KeyAlias: "sc"},
	}}
	r := d.Resolve(Side{System: SystemSolace, ConnRef: "edge", DestKind: DestQueue, Dest: "Q"})
	if r.Host != "tcps://b" || r.MsgVPN != "v" || r.KeyAlias != "sc" || r.Dest != "Q" || r.DestKind != DestQueue {
		t.Fatalf("resolved: %+v", r)
	}
	// Unknown ref is returned unchanged (validate flags it).
	u := d.Resolve(Side{System: SystemMQ, ConnRef: "nope", DestKind: DestQueue, Dest: "Q"})
	if u.ConnRef != "nope" || u.Host != "" {
		t.Fatalf("unknown ref: %+v", u)
	}
}

func TestParseWorkflowEnabledDefaultsTrue(t *testing.T) {
	wf, err := ParseWorkflow([]byte("source:\n  mq: {conn-name: h(1), queue-manager: QM, channel: C, user: u, password: p, queue: Q}\n"), "a.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !wf.Enabled {
		t.Error("enabled should default true")
	}
	if wf.TargetSet {
		t.Error("target should be unset")
	}
}

func TestParseWorkflowAmbiguousSystemAndDest(t *testing.T) {
	wf, err := ParseWorkflow([]byte("source:\n  solace: {host: x}\n  mq: {conn-name: y}\n"), "a.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if wf.Source.HasSystem() {
		t.Error("both systems -> no system")
	}
	wf2, err := ParseWorkflow([]byte("target:\n  solace:\n    host: x\n    queue: Q\n    topic: T\n"), "a.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if wf2.Target.DestKind != "" {
		t.Errorf("queue+topic should be ambiguous, got %q", wf2.Target.DestKind)
	}
}

func TestParseWorkflowSyntaxError(t *testing.T) {
	if _, err := ParseWorkflow([]byte("source: {bad: [unclosed\n"), "bad.yaml"); err == nil {
		t.Fatal("expected yaml error")
	}
}

// TestParseSecurityUserRoles pins roles parsing on security.users[]: absent
// (the connector's read-only default), one, and several, plus that a role is
// carried verbatim.
func TestParseSecurityUserRoles(t *testing.T) {
	d, err := ParseDefaults([]byte(`
security:
  users:
    - name: readonly
      password-env: RO_PASS
    - name: ops
      password-env: OPS_PASS
      roles:
        - admin
    - name: multi
      password-env: MULTI_PASS
      roles:
        - admin
        - auditor
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Security.Users) != 3 {
		t.Fatalf("users = %+v, want 3", d.Security.Users)
	}
	if got := d.Security.Users[0].Roles; len(got) != 0 {
		t.Errorf("readonly roles = %v, want none (an absent list is the read-only default)", got)
	}
	if got := d.Security.Users[1].Roles; len(got) != 1 || got[0] != "admin" {
		t.Errorf("ops roles = %v, want [admin]", got)
	}
	if got := d.Security.Users[2].Roles; len(got) != 2 || got[0] != "admin" || got[1] != "auditor" {
		t.Errorf("multi roles = %v, want [admin auditor] in order", got)
	}
}

func TestParseDefaultsFull(t *testing.T) {
	d, err := ParseDefaults([]byte(`
tls:
  stores:
    mq-ca:
      password-env: TRUSTSTORE_PASS
      existing:
        pkcs12: ./t.p12
    mq-client:
      password: keystore-literal-pw
      existing:
        pkcs12: ./k.p12
logging:
  level:
    root: INFO
management:
  port: 8090
  health-show-details: always
security:
  users:
  - name: hc
    password-env: HEALTHCHECK_PASS
leaderElection:
  mode: standalone
solaceDefaults:
  connect-retries: -1
mqDefaults:
  application-name: fleet
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := d.TLS.StoreNames(); len(got) != 2 || got[0] != "mq-ca" || got[1] != "mq-client" {
		t.Fatalf("stores = %v, want [mq-ca mq-client]", got)
	}
	if d.TLS.Store("mq-ca").Secret().EnvVar != "TRUSTSTORE_PASS" || d.TLS.Store("mq-ca").Path() != "./t.p12" {
		t.Errorf("mq-ca = %+v", d.TLS.Store("mq-ca"))
	}
	if d.TLS.Store("mq-client").Secret().Literal != "keystore-literal-pw" {
		t.Errorf("mq-client secret = %+v", d.TLS.Store("mq-client").Secret())
	}
	if d.Management != (Management{Port: 8090, HealthShowDetails: "always"}) {
		t.Errorf("management: %+v", d.Management)
	}
	if len(d.Security.Users) != 1 || d.Security.Users[0].Secret().EnvVar != "HEALTHCHECK_PASS" {
		t.Errorf("security: %+v", d.Security)
	}
	if !d.LeaderElection.Present || d.LeaderElection.Mode != LeaderStandalone {
		t.Errorf("leader: %+v", d.LeaderElection)
	}
	if d.LoggingLevel == nil || d.SolaceDefaults == nil || d.MQDefaults == nil {
		t.Error("logging/solaceDefaults/mqDefaults nodes not captured")
	}
}

func TestParseDefaultsEmpty(t *testing.T) {
	d, err := ParseDefaults([]byte(""))
	if err != nil {
		t.Fatal(err)
	}
	if d.Management != (Management{}) || len(d.Security.Users) != 0 || d.TLS.Stores != nil || d.LeaderElection.Present {
		t.Errorf("empty defaults should be zero-valued: %+v", d)
	}
}

func TestParseDefaultsError(t *testing.T) {
	if _, err := ParseDefaults([]byte("tls: [bad\n")); err == nil {
		t.Fatal("expected error")
	}
}

func TestCredEmptyBothKeyDescribe(t *testing.T) {
	tests := []struct {
		name      string
		c         Cred
		wantEmpty bool
		wantBoth  bool
		wantKey   string
		wantDesc  string
	}{
		{"unset", Cred{}, true, false, "", "nothing"},
		{"literal only", Cred{Literal: "s3cret"}, false, false, "L:s3cret", "a literal value"},
		{"env only", Cred{EnvVar: "EDGE_PASS"}, false, false, "E:EDGE_PASS", "the environment variable EDGE_PASS"},
		// Both set is an over-specification validate rejects, but Key/Describe must
		// still resolve deterministically (env wins) rather than panic.
		{"both set", Cred{Literal: "s3cret", EnvVar: "EDGE_PASS"}, false, true, "E:EDGE_PASS", "the environment variable EDGE_PASS"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.c.Empty(); got != tt.wantEmpty {
				t.Errorf("Empty() = %v want %v", got, tt.wantEmpty)
			}
			if got := tt.c.Both(); got != tt.wantBoth {
				t.Errorf("Both() = %v want %v", got, tt.wantBoth)
			}
			if got := tt.c.Key(); got != tt.wantKey {
				t.Errorf("Key() = %q want %q", got, tt.wantKey)
			}
			if got := tt.c.Describe(); got != tt.wantDesc {
				t.Errorf("Describe() = %q want %q", got, tt.wantDesc)
			}
		})
	}
}

func TestSideUsernameSecretBothSystems(t *testing.T) {
	solace := Side{
		System:        SystemSolace,
		ClientUser:    "sol-user",
		ClientPassEnv: "SOLACE_PASS",
		// MQ fields are set too, to prove dispatch is by System, not by whichever
		// pair happens to be non-empty.
		User:        "mq-user",
		PasswordEnv: "MQ_PASS",
	}
	if got := solace.Username(); got.Literal != "sol-user" {
		t.Errorf("solace Username() = %+v want literal sol-user", got)
	}
	if got := solace.Secret(); got.EnvVar != "SOLACE_PASS" {
		t.Errorf("solace Secret() = %+v want env SOLACE_PASS", got)
	}

	mq := Side{
		System:        SystemMQ,
		User:          "mq-user",
		PasswordEnv:   "MQ_PASS",
		ClientUser:    "sol-user",
		ClientPassEnv: "SOLACE_PASS",
	}
	if got := mq.Username(); got.Literal != "mq-user" {
		t.Errorf("mq Username() = %+v want literal mq-user", got)
	}
	if got := mq.Secret(); got.EnvVar != "MQ_PASS" {
		t.Errorf("mq Secret() = %+v want env MQ_PASS", got)
	}
}

func TestStoreSecretNilSafe(t *testing.T) {
	var nilStore *Store
	if got := nilStore.Secret(); !got.Empty() {
		t.Errorf("nil *Store Secret() = %+v want empty", got)
	}

	literal := &Store{Password: "lit-pw"}
	if got := literal.Secret(); got.Literal != "lit-pw" || got.EnvVar != "" {
		t.Errorf("literal store Secret() = %+v", got)
	}

	env := &Store{PasswordEnv: "STORE_PASS"}
	if got := env.Secret(); got.EnvVar != "STORE_PASS" {
		t.Errorf("env store Secret() = %+v want env STORE_PASS", got)
	}
}

func TestUserSecretLiteralAndEnv(t *testing.T) {
	literal := User{Name: "hc", Password: "lit-pw"}
	if got := literal.Secret(); got.Literal != "lit-pw" {
		t.Errorf("literal user Secret() = %+v", got)
	}
	env := User{Name: "hc", PasswordEnv: "HC_PASS"}
	if got := env.Secret(); got.EnvVar != "HC_PASS" {
		t.Errorf("env user Secret() = %+v want env HC_PASS", got)
	}
}

func TestBaseName(t *testing.T) {
	// One definition serves the store mount path, the Kubernetes stores-Secret
	// data key, and the libs download filename, so it must resolve a
	// Windows-authored path the same way wherever the CLI runs. The deploy copy
	// used to leave backslashes alone, which only stayed safe because validation
	// happened to reject them upstream.
	cases := []struct{ in, want string }{
		{"https://repo/a.jar", "a.jar"},
		{"a/b/c.jks", "c.jks"},
		{`a\b\c.jks`, "c.jks"},
		{`C:\certs\truststore.jks`, "truststore.jks"},
		{"noslash", "noslash"},
		{"", ""},
	}
	for _, c := range cases {
		if got := BaseName(c.in); got != c.want {
			t.Errorf("BaseName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestWorkflowFileLess covers the ordering workflow ids are assigned from: the
// order a directory listing shows (LC_ALL=C ls), byte by byte. The sort/reverse
// pairs also pin that the comparator is a strict order (never true both ways),
// which sort.Slice relies on.
func TestWorkflowFileLess(t *testing.T) {
	cases := []struct {
		a, b string
		want bool // want WorkflowFileLess(a, b); the reverse must be false
	}{
		{"10.yaml", "2.yaml", true},                    // a listing puts 10 first, so its id comes first
		{"workflow-10.yaml", "workflow-2.yaml", true},  // the same after a shared prefix
		{"1.yaml", "10.yaml", true},                    // a prefix of the other name sorts first
		{"workflow-02.yaml", "workflow-10.yaml", true}, // zero-padding keeps the numbers in step
		{"10.yaml", "10.yml", true},                    // equal stems fall through to the suffix
		{"B.yaml", "a.yaml", true},                     // bytes, not a locale: upper case first
	}
	for _, c := range cases {
		if got := WorkflowFileLess(c.a, c.b); got != c.want {
			t.Errorf("WorkflowFileLess(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
		if got := WorkflowFileLess(c.b, c.a); got == c.want {
			t.Errorf("WorkflowFileLess(%q, %q) = %v: not a strict order", c.b, c.a, got)
		}
	}
	// A name compared with itself is never less than itself -- the irreflexivity
	// sort.Slice needs to avoid an inconsistent comparator.
	if WorkflowFileLess("10.yaml", "10.yaml") {
		t.Error("WorkflowFileLess(x, x) must be false")
	}
}

// TestParseEnvTopLevelSyslog pins the live location: logging.syslog sits beside
// logging.level at the top level, and udp is filled in when protocol is unset.
func TestParseEnvTopLevelSyslog(t *testing.T) {
	e, err := ParseEnv([]byte(`
logging:
  level:
    root: INFO
  syslog:
    host: syslog.corp
    port: 514
`))
	if err != nil {
		t.Fatal(err)
	}
	if e.Syslog == nil {
		t.Fatal("top-level logging.syslog did not parse")
	}
	if e.Syslog.Host != "syslog.corp" || e.Syslog.Port != 514 {
		t.Errorf("syslog = %+v", e.Syslog)
	}
	if e.Syslog.Protocol != SyslogUDP {
		t.Errorf("protocol default = %q, want udp", e.Syslog.Protocol)
	}
	if e.LoggingLevel == nil {
		t.Error("logging.level must still parse alongside syslog")
	}

	// Absent block stays nil: presence is what turns syslog on.
	e2, err := ParseEnv([]byte("logging:\n  level:\n    root: INFO\n"))
	if err != nil {
		t.Fatal(err)
	}
	if e2.Syslog != nil {
		t.Error("an absent syslog block must stay nil")
	}
}
