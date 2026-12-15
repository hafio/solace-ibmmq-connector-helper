package spec

import (
	"reflect"
	"testing"

	"github.com/hafio/go-deploy-utility/containerart/workload"
)

// TestOwner pins the identity every artifact carries: the tool, the decided
// solution and team, the instance as given, and the version only when given.
func TestOwner(t *testing.T) {
	want := workload.Identity{Tool: "solmq-conn-util", Instance: "solmq", Solution: "accelerator", DevelopedBy: "apac-psg"}
	if got := Owner("solmq", ""); got != want {
		t.Errorf("Owner(solmq, \"\") = %+v, want %+v", got, want)
	}
	want.Version = "v1.2.3"
	if got := Owner("solmq", "v1.2.3"); got != want {
		t.Errorf("Owner(solmq, v1.2.3) = %+v, want %+v", got, want)
	}
}

// TestLeaderLabels pins the tool's own labels per leader-election mode: role
// active only where it is knowable at render time, and an empty mode read as
// standalone.
func TestLeaderLabels(t *testing.T) {
	mode := func(m string) workload.Label { return workload.Label{Key: LabelModeKey, Value: m} }
	role := workload.Label{Key: LabelRoleKey, Value: LabelRoleActive}
	for _, c := range []struct {
		mode string
		want []workload.Label
	}{
		{"", []workload.Label{mode(LeaderStandalone), role}},
		{LeaderStandalone, []workload.Label{mode(LeaderStandalone), role}},
		{LeaderActiveActive, []workload.Label{mode(LeaderActiveActive), role}},
		{LeaderActiveStby, []workload.Label{mode(LeaderActiveStby)}},
	} {
		if got := LeaderLabels(c.mode); !reflect.DeepEqual(got, c.want) {
			t.Errorf("LeaderLabels(%q) = %+v, want %+v", c.mode, got, c.want)
		}
	}
}

// TestContainerEnv pins the connector's environment after TZ: each JVM options
// variable only when it holds something, the TLS flag before the operator's
// options, and the three syslog variables only with a syslog block.
func TestContainerEnv(t *testing.T) {
	if got := ContainerEnv("c", false, nil, nil); got != nil {
		t.Errorf("ContainerEnv with nothing to set = %+v, want nil", got)
	}
	got := ContainerEnv("c", true, &JavaOptions{Tool: "-Xms512m", JDK: "-Dregion=apac"}, &Syslog{Host: "syslog.corp", Port: 514})
	want := []workload.EnvVar{
		{Name: "JAVA_TOOL_OPTIONS", Value: MQTLSJavaToolOption + " -Xms512m"},
		{Name: "JDK_JAVA_OPTIONS", Value: "-Dregion=apac"},
		{Name: "LOGGING_SYSLOG_APPNAME", Value: "c"},
		{Name: "LOGGING_SYSLOG_HOST", Value: "syslog.corp"},
		{Name: "LOGGING_SYSLOG_PORT", Value: "514"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ContainerEnv with everything = %+v, want %+v", got, want)
	}
	if got := ContainerEnv("c", false, &JavaOptions{JDK: "-Da=b"}, nil); !reflect.DeepEqual(got, []workload.EnvVar{{Name: "JDK_JAVA_OPTIONS", Value: "-Da=b"}}) {
		t.Errorf("ContainerEnv with jdk options alone = %+v", got)
	}
}
