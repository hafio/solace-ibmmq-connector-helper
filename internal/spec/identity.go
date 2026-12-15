package spec

import (
	"strconv"

	"github.com/hafio/go-deploy-utility/containerart/workload"
)

// The ownership values every artifact carries (decided 2026-11-14): the
// shared module writes them, with the instance, as its five ownership labels on
// every sink, and on Kubernetes adds the tool's version as an annotation.
const (
	ToolName         = "solmq-conn-util"
	OwnerSolution    = "accelerator"
	OwnerDevelopedBy = "apac-psg"
)

// Owner is the identity of one deployed instance: instance is the platform's
// name key (docker.name, podman.name or kubernetes.name), and version the
// tool's own version, which the module reads on Kubernetes only, as the
// deploy.solace.com/version annotation. Pass "" for docker and podman, and on
// Kubernetes to leave the annotation out.
func Owner(instance, version string) workload.Identity {
	return workload.Identity{
		Tool:        ToolName,
		Instance:    instance,
		Solution:    OwnerSolution,
		DevelopedBy: OwnerDevelopedBy,
		Version:     version,
	}
}

// LeaderLabels returns the tool's own labels for a leader-election mode, written
// after the module's ownership labels: le-mode always, and role: active only
// when it is knowable at render time -- standalone always is, and every
// active_active member is; active_standby's active side flips at runtime, so it
// never gets a static role label. An empty mode is standalone.
func LeaderLabels(mode string) []workload.Label {
	if mode == "" {
		mode = LeaderStandalone
	}
	labels := []workload.Label{{Key: LabelModeKey, Value: mode}}
	if mode == LeaderStandalone || mode == LeaderActiveActive {
		labels = append(labels, workload.Label{Key: LabelRoleKey, Value: LabelRoleActive})
	}
	return labels
}

// ContainerEnv returns the connector's environment after TZ, which the module
// writes from the timezone: JAVA_TOOL_OPTIONS and JDK_JAVA_OPTIONS, each only
// when it holds something (the MQ TLS flag, the operator's javaOptions or
// both, spec.JavaEnv), then, when sys is set, the three variables the logback
// config reads at run time, the app name being name. Every platform writes the
// same list in this order. Nil when there is nothing to set.
func ContainerEnv(name string, mqTLS bool, j *JavaOptions, sys *Syslog) []workload.EnvVar {
	var env []workload.EnvVar
	tool, jdk := JavaEnv(mqTLS, j)
	if tool != "" {
		env = append(env, workload.EnvVar{Name: "JAVA_TOOL_OPTIONS", Value: tool})
	}
	if jdk != "" {
		env = append(env, workload.EnvVar{Name: "JDK_JAVA_OPTIONS", Value: jdk})
	}
	if sys != nil {
		env = append(env,
			workload.EnvVar{Name: "LOGGING_SYSLOG_APPNAME", Value: name},
			workload.EnvVar{Name: "LOGGING_SYSLOG_HOST", Value: sys.Host},
			workload.EnvVar{Name: "LOGGING_SYSLOG_PORT", Value: strconv.Itoa(sys.Port)})
	}
	return env
}
