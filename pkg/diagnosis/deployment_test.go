package diagnosis

import (
	"strings"
	"testing"

	"github.com/vishukamble/klarity/pkg/kube"
)

func TestDeploymentRolloutClassifier(t *testing.T) {
	tests := []struct {
		name        string
		dep         kube.DeploymentIssue
		wantFinding bool
		wantSev     Severity
		wantSubtype string
		wantInMsg   string
	}{
		{
			name: "replica failure (quota) is critical even with pods ready",
			dep: kube.DeploymentIssue{DeploymentName: "api", DesiredReplicas: 3, ReadyReplicas: 2,
				ReplicaFailure: "exceeded quota: compute"},
			wantFinding: true, wantSev: SeverityCritical, wantSubtype: "replica_failure", wantInMsg: "exceeded quota",
		},
		{
			name: "replica failure beats progress deadline",
			dep: kube.DeploymentIssue{DeploymentName: "api", DesiredReplicas: 3,
				ReplicaFailure: "denied by webhook", ProgressDeadlineExceeded: true},
			wantFinding: true, wantSev: SeverityCritical, wantSubtype: "replica_failure", wantInMsg: "webhook",
		},
		{
			name: "stuck rollout with old pods serving is warning",
			dep: kube.DeploymentIssue{DeploymentName: "api", DesiredReplicas: 4, ReadyReplicas: 4, UpdatedReplicas: 1,
				ProgressDeadlineExceeded: true},
			wantFinding: true, wantSev: SeverityWarning, wantSubtype: "progress_deadline", wantInMsg: "1/4 updated, 4/4 ready",
		},
		{
			name:        "stuck rollout with nothing ready is critical",
			dep:         kube.DeploymentIssue{DeploymentName: "api", DesiredReplicas: 2, ProgressDeadlineExceeded: true},
			wantFinding: true, wantSev: SeverityCritical, wantSubtype: "progress_deadline", wantInMsg: "0/2 ready",
		},
		{
			name:        "zero ready replicas",
			dep:         kube.DeploymentIssue{DeploymentName: "api", DesiredReplicas: 3, UnavailableReplicas: 3},
			wantFinding: true, wantSev: SeverityCritical, wantSubtype: "no_ready_replicas", wantInMsg: "0/3 replicas ready",
		},
		{
			name: "partial unavailability mid-rollout is skipped",
			dep:  kube.DeploymentIssue{DeploymentName: "api", DesiredReplicas: 3, ReadyReplicas: 2, UnavailableReplicas: 1},
		},
		{
			name: "scaled to zero is skipped",
			dep:  kube.DeploymentIssue{DeploymentName: "api", DesiredReplicas: 0, ProgressDeadlineExceeded: true},
		},
		{
			name: "paused is skipped",
			dep:  kube.DeploymentIssue{DeploymentName: "api", DesiredReplicas: 2, Paused: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.dep.Namespace = "shop"
			fs := DeploymentRolloutClassifier{}.Classify(ScanResults{
				EnvName: "prod", ClusterCtx: "aks-1", Deployments: []kube.DeploymentIssue{tt.dep},
			})
			if !tt.wantFinding {
				if len(fs) != 0 {
					t.Fatalf("want no findings, got %+v", fs)
				}
				return
			}
			if len(fs) != 1 {
				t.Fatalf("want 1 finding, got %d", len(fs))
			}
			f := fs[0]
			if f.Category != CategoryDeploymentRollout || f.Severity != tt.wantSev {
				t.Errorf("category/severity = %s/%s, want %s/%s", f.Category, f.Severity, CategoryDeploymentRollout, tt.wantSev)
			}
			if f.DetailFields["subtype"] != tt.wantSubtype {
				t.Errorf("subtype = %q, want %q", f.DetailFields["subtype"], tt.wantSubtype)
			}
			if !strings.Contains(f.OneLiner, tt.wantInMsg) {
				t.Errorf("OneLiner %q missing %q", f.OneLiner, tt.wantInMsg)
			}
			if f.DetailFields["object_kind"] != "Deployment" || f.DetailFields["deployment"] != "api" {
				t.Errorf("detail fields = %v", f.DetailFields)
			}
			if f.EnvName != "prod" || f.ClusterCtx != "aks-1" || f.Namespace != "shop" || f.PodName != "" {
				t.Errorf("identity fields wrong: %+v", f)
			}
		})
	}
}

func TestDeploymentRolloutClassifier_Empty(t *testing.T) {
	if fs := (DeploymentRolloutClassifier{}).Classify(ScanResults{}); len(fs) != 0 {
		t.Errorf("want no findings, got %d", len(fs))
	}
}
