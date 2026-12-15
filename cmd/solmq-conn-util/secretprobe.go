package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/hafio/go-deploy-utility/kube"
	gdurunner "github.com/hafio/go-deploy-utility/runner"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/gen"
	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/spec"
)

// probeOperatorSecrets checks, before a kubernetes deploy applies anything,
// that every Secret the operator manages and the pod mounts -- each one a
// store names (existing.secret) and an existing credentials Secret -- is in
// the namespace and holds the keys the pod reads from it. validate cannot
// know: the Secret lives only in the cluster. Without this a missing key would
// leave the pod waiting in ContainerCreating while deploy reported success.
//
// A missing Secret or key is an error. A Secret the deploying identity may not
// read is a warning: the apply may still be allowed, and the pod will say so
// at start if something is missing. Any other failure to read it is a warning
// too, naming what kubectl said; the preflight probe has already shown the
// cluster is reachable.
func probeOperatorSecrets(kc *kube.Client, k *spec.Kubernetes, probes []gen.SecretProbe) (errs []error, warns []string) {
	ns := k.Namespace
	for _, p := range probes {
		_, err := kc.CheckSecretKeys(bg(), ns, p.Name, p.Keys...)
		switch {
		case err == nil:
		case errors.Is(err, gdurunner.ErrNotFound):
			errs = append(errs, fmt.Errorf("the Secret %s, which %s names, does not exist in namespace %s or lacks a key the pod reads (%v); create it, or add the key(s) %s, before deploying -- the pod would wait for it in ContainerCreating", p.Name, p.Field, ns, err, strings.Join(p.Keys, ", ")))
		case errors.Is(err, gdurunner.ErrRefused):
			warns = append(warns, fmt.Sprintf("cannot read the Secret %s (which %s names) to check its keys: the deploying identity may not get Secrets in %s; the pod will report a missing key at start", p.Name, p.Field, ns))
		default:
			warns = append(warns, fmt.Sprintf("could not check the Secret %s (which %s names): %s", p.Name, p.Field, firstLine(err.Error())))
		}
	}
	return errs, warns
}

// firstLine is s up to its first newline, for a one-line message.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
