package diagnosis

import (
	"strings"
	"testing"

	"github.com/vishukamble/klarity/pkg/kube"
)

func TestRolloutRiskClassifier(t *testing.T) {
	tests := []struct {
		name        string
		risks       []kube.DeploymentRisk
		wantCount   int
		wantInLine  string
		wantNotLine string
		wantCtrs    string
	}{
		{
			name:      "no risks",
			risks:     nil,
			wantCount: 0,
		},
		{
			name: "single container missing probe",
			risks: []kube.DeploymentRisk{{Namespace: "shop", DeploymentName: "api", Replicas: 3,
				ContainersWithoutReadiness: []string{"api"}}},
			wantCount:   1,
			wantInLine:  "no readiness probe — rollouts send traffic",
			wantNotLine: " on api",
			wantCtrs:    "api",
		},
		{
			name: "multiple containers listed by name",
			risks: []kube.DeploymentRisk{{Namespace: "shop", DeploymentName: "api", Replicas: 2,
				ContainersWithoutReadiness: []string{"api", "metrics"}}},
			wantCount:  1,
			wantInLine: "no readiness probe on api, metrics",
			wantCtrs:   "api, metrics",
		},
		{
			name: "empty container list is skipped",
			risks: []kube.DeploymentRisk{{Namespace: "shop", DeploymentName: "api", Replicas: 1,
				ContainersWithoutReadiness: nil}},
			wantCount: 0,
		},
		{
			name: "one finding per deployment",
			risks: []kube.DeploymentRisk{
				{Namespace: "a", DeploymentName: "x", Replicas: 1, ContainersWithoutReadiness: []string{"x"}},
				{Namespace: "b", DeploymentName: "y", Replicas: 1, ContainersWithoutReadiness: []string{"y"}},
			},
			wantCount: 2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := RolloutRiskClassifier{}.Classify(ScanResults{EnvName: "prod", ClusterCtx: "ctx", DeploymentRisks: tc.risks})
			if len(got) != tc.wantCount {
				t.Fatalf("got %d findings, want %d", len(got), tc.wantCount)
			}
			if tc.wantCount == 0 {
				return
			}
			f := got[0]
			if f.Category != CategoryRolloutRisk || f.Severity != SeverityInfo {
				t.Errorf("category/severity = %s/%s, want RolloutRisk/Info", f.Category, f.Severity)
			}
			if f.EnvName != "prod" || f.ClusterCtx != "ctx" {
				t.Errorf("env/cluster not propagated: %s/%s", f.EnvName, f.ClusterCtx)
			}
			if f.DetailFields["object_kind"] != "Deployment" || f.DetailFields["deployment"] == "" {
				t.Errorf("missing deployment detail fields: %v", f.DetailFields)
			}
			if tc.wantInLine != "" && !strings.Contains(f.OneLiner, tc.wantInLine) {
				t.Errorf("OneLiner %q missing %q", f.OneLiner, tc.wantInLine)
			}
			if tc.wantNotLine != "" && strings.Contains(f.OneLiner, tc.wantNotLine) {
				t.Errorf("OneLiner %q should not contain %q", f.OneLiner, tc.wantNotLine)
			}
			if tc.wantCtrs != "" && f.DetailFields["containers"] != tc.wantCtrs {
				t.Errorf("containers = %q, want %q", f.DetailFields["containers"], tc.wantCtrs)
			}
		})
	}
}
