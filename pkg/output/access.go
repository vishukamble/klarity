package output

import (
	"fmt"
	"strings"

	"github.com/vishukamble/klarity/pkg/kube"
)

// Coverage rendering. Everything here returns plain text (no ANSI) so it can
// be reused by the table renderer, JSON-adjacent paths, and Slack.

type accessKey struct{ env, cluster string }

func indexAccess(access []kube.ClusterAccess) map[accessKey]kube.ClusterAccess {
	m := make(map[accessKey]kube.ClusterAccess, len(access))
	for _, a := range access {
		m[accessKey{a.EnvName, a.ClusterCtx}] = a
	}
	return m
}

// fatalHint explains why a cluster could not be scanned and what to do.
func fatalHint(p kube.AccessProblem) string {
	switch {
	case p.Kind == kube.ErrKindAuth:
		return "credentials rejected or expired — re-authenticate (az login · aws sso login · gcloud auth login · kubelogin) and retry"
	case p.Kind == kube.ErrKindUnreachable:
		return "API server unreachable — check VPN, network, or cluster status"
	case p.Kind == kube.ErrKindTLS:
		return "TLS verification failed — the CA in your kubeconfig may be stale"
	case p.Kind == kube.ErrKindTimeout:
		return "API requests timed out — check network or raise settings.api_timeout_seconds"
	case p.Kind == kube.ErrKindForbidden && p.Resource == kube.ResNamespaces:
		return "not allowed to list namespaces — set namespaces.mode: include with explicit namespaces for this cluster"
	case p.Resource == "kubeconfig":
		return "kubeconfig context could not be loaded — " + firstLine(p.Message, 140)
	default:
		return firstLine(p.Message, 160)
	}
}

// CoverageLines returns the plain-text coverage notes for one cluster, or nil
// when the cluster was fully scanned.
func CoverageLines(a kube.ClusterAccess) []string {
	switch a.Status() {
	case kube.AccessFailed:
		return []string{"Not scanned: " + fatalHint(*a.Fatal)}
	case kube.AccessOK:
		return nil
	}

	var lines []string
	if len(a.Denied) > 0 {
		var parts []string
		for _, res := range a.DeniedResources() {
			nss := a.Denied[res]
			if len(nss) == 1 && nss[0] == "" {
				parts = append(parts, res) // cluster-scoped
				continue
			}
			parts = append(parts, fmt.Sprintf("%s (%d/%d ns)", res, len(nss), a.NamespacesScanned))
		}
		lines = append(lines, "No RBAC access to "+strings.Join(parts, ", ")+" — run 'klarity rbac' for the minimal read-only role")
	}
	for _, p := range a.Problems {
		label := string(p.Kind)
		if p.Kind == kube.ErrKindNotServed {
			label = "API not served"
		}
		line := fmt.Sprintf("%s: %s", label, p.Resource)
		if p.Count > 1 {
			line += fmt.Sprintf(" ×%d", p.Count)
		}
		if p.Kind != kube.ErrKindNotServed {
			line += " — " + firstLine(p.Message, 120)
		}
		lines = append(lines, line)
	}
	return lines
}

// CoverageGapLines returns one summary line per cluster that was not fully
// scanned ("env/context — <first note>"). Used by Slack.
func CoverageGapLines(access []kube.ClusterAccess) []string {
	var out []string
	for _, a := range access {
		lines := CoverageLines(a)
		if len(lines) == 0 {
			continue
		}
		out = append(out, fmt.Sprintf("%s/%s — %s", a.EnvName, a.ClusterCtx, lines[0]))
	}
	return out
}

// coverageCounts tallies clusters by status.
func coverageCounts(access []kube.ClusterAccess) (ok, partial, failed int) {
	for _, a := range access {
		switch a.Status() {
		case kube.AccessOK:
			ok++
		case kube.AccessPartial:
			partial++
		case kube.AccessFailed:
			failed++
		}
	}
	return
}

func firstLine(s string, max int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "…"
	}
	return s
}
