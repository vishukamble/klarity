package diagnosis

import (
	"fmt"
	"strings"
)

// RolloutRiskClassifier reports Deployments that are healthy now but will
// drop traffic on their next rollout: a container that serves on a port has
// no readiness probe, so each new pod joins the Service the moment its
// container starts — before the app can answer — and Kubernetes still reports
// the rollout as successful.
//
// Severity is Info: nothing is broken yet. The finding is about the next
// deploy, not the current state.
type RolloutRiskClassifier struct{}

func (RolloutRiskClassifier) Classify(results ScanResults) []Finding {
	var findings []Finding
	for _, r := range results.DeploymentRisks {
		if len(r.ContainersWithoutReadiness) == 0 {
			continue
		}
		containers := strings.Join(r.ContainersWithoutReadiness, ", ")
		subject := "no readiness probe"
		if len(r.ContainersWithoutReadiness) > 1 {
			subject = "no readiness probe on " + containers
		}
		findings = append(findings, Finding{
			Category:   CategoryRolloutRisk,
			Severity:   SeverityInfo,
			EnvName:    results.EnvName,
			ClusterCtx: results.ClusterCtx,
			Namespace:  r.Namespace,
			OneLiner:   subject + " — rollouts send traffic to pods before they are ready",
			DetailFields: map[string]string{
				"object_kind": "Deployment",
				"deployment":  r.DeploymentName,
				"subtype":     "no_readiness_probe",
				"containers":  containers,
				"replicas":    fmt.Sprintf("%d", r.Replicas),
			},
		})
	}
	return findings
}
