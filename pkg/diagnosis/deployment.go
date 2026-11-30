package diagnosis

import (
	"fmt"
)

// DeploymentRolloutClassifier reports Deployments whose rollout has failed or
// that have no ready replicas at all. Partial unavailability without a failed
// rollout is deliberately skipped: it is normal mid-rollout and the pod-level
// classifiers (CrashLoop, ImagePull, Pending, ...) already explain it.
//
// The highest-value case is ReplicaFailure: when quota or admission blocks pod
// creation there are no pods, so no other classifier can see the problem.
type DeploymentRolloutClassifier struct{}

func (DeploymentRolloutClassifier) Classify(results ScanResults) []Finding {
	var findings []Finding
	for _, d := range results.Deployments {
		if d.DesiredReplicas == 0 || d.Paused {
			continue
		}

		var subtype, oneLiner string
		severity := SeverityCritical
		switch {
		case d.ReplicaFailure != "":
			subtype = "replica_failure"
			oneLiner = "pods cannot be created: " + d.ReplicaFailure
		case d.ProgressDeadlineExceeded:
			subtype = "progress_deadline"
			oneLiner = fmt.Sprintf("rollout stuck — progress deadline exceeded (%d/%d updated, %d/%d ready)",
				d.UpdatedReplicas, d.DesiredReplicas, d.ReadyReplicas, d.DesiredReplicas)
			if d.ReadyReplicas > 0 {
				severity = SeverityWarning // old ReplicaSet still serving traffic
			}
		case d.ReadyReplicas == 0:
			subtype = "no_ready_replicas"
			oneLiner = fmt.Sprintf("0/%d replicas ready", d.DesiredReplicas)
		default:
			continue
		}

		findings = append(findings, Finding{
			Category:   CategoryDeploymentRollout,
			Severity:   severity,
			EnvName:    results.EnvName,
			ClusterCtx: results.ClusterCtx,
			Namespace:  d.Namespace,
			OneLiner:   oneLiner,
			DetailFields: map[string]string{
				"object_kind": "Deployment",
				"deployment":  d.DeploymentName,
				"subtype":     subtype,
				"desired":     fmt.Sprintf("%d", d.DesiredReplicas),
				"ready":       fmt.Sprintf("%d", d.ReadyReplicas),
				"updated":     fmt.Sprintf("%d", d.UpdatedReplicas),
			},
		})
	}
	return findings
}
