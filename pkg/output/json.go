package output

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/vishukamble/klarity/pkg/config"
	"github.com/vishukamble/klarity/pkg/diagnosis"
	"github.com/vishukamble/klarity/pkg/kube"
)

// ── JSON output types ────────────────────────────────────────────────────────

type jsonOutput struct {
	ScanTime     string            `json:"scan_time"`
	Environments []jsonEnvironment `json:"environments"`
	Summary      jsonSummary       `json:"summary"`
}

type jsonEnvironment struct {
	Name     string        `json:"name"`
	Tier     string        `json:"tier"`
	Clusters []jsonCluster `json:"clusters"`
}

type jsonCluster struct {
	Context     string                `json:"context"`
	Findings    map[string][]jsonItem `json:"findings"`
	TotalIssues int                   `json:"total_issues"`
	Coverage    *jsonCoverage         `json:"coverage,omitempty"`
}

// jsonCoverage tells automation whether "0 issues" can be trusted.
type jsonCoverage struct {
	Status            string               `json:"status"` // ok | partial | failed
	NamespacesScanned int                  `json:"namespaces_scanned"`
	Fatal             *kube.AccessProblem  `json:"fatal,omitempty"`
	Hint              string               `json:"hint,omitempty"`
	Denied            map[string][]string  `json:"denied,omitempty"`
	Problems          []kube.AccessProblem `json:"problems,omitempty"`
}

type jsonItem struct {
	Severity  string            `json:"severity"`
	Namespace string            `json:"namespace,omitempty"`
	Pod       string            `json:"pod,omitempty"`
	Container string            `json:"container,omitempty"`
	Summary   string            `json:"summary"`
	Detail    map[string]string `json:"detail,omitempty"`
}

type jsonSummary struct {
	TotalIssues     int            `json:"total_issues"`
	ByEnvironment   map[string]int `json:"by_environment"`
	ClustersOK      int            `json:"clusters_ok"`
	ClustersPartial int            `json:"clusters_partial"`
	ClustersFailed  int            `json:"clusters_failed"`
}

// categoryJSONKey maps Finding categories to JSON field names.
var categoryJSONKey = map[diagnosis.Category]string{
	diagnosis.CategoryNodeIssue:           "node_issues",
	diagnosis.CategoryOOMKilled:           "oom",
	diagnosis.CategoryImagePull:           "image_pull",
	diagnosis.CategoryCrashLoop:           "crashloop",
	diagnosis.CategoryPending:             "pending_pods",
	diagnosis.CategoryDeploymentRollout:   "deployments",
	diagnosis.CategoryRolloutRisk:         "rollout_risks",
	diagnosis.CategoryHPACeiling:          "hpa",
	diagnosis.CategoryNoEndpoints:         "services_no_endpoints",
	diagnosis.CategoryQuotaExhausted:      "quota",
	diagnosis.CategoryPVCPending:          "pvc_pending",
	diagnosis.CategoryJobFailed:           "jobs",
	diagnosis.CategoryCronJobSuspended:    "cronjobs",
	diagnosis.CategoryDaemonSetDegraded:   "daemonsets",
	diagnosis.CategoryStatefulSetDegraded: "statefulsets",
	diagnosis.CategoryWarningEvent:        "warning_events",
}

// RenderJSON writes findings in structured JSON format to w.
// It never calls lipgloss — safe to use when stdout is not a TTY.
func RenderJSON(findings []diagnosis.Finding, w io.Writer, cfg *config.Config, scanTime time.Time, access []kube.ClusterAccess) error {
	accessByCluster := indexAccess(access)
	// Index findings by (env, cluster).
	type clusterKey struct{ env, cluster string }
	byCluster := make(map[clusterKey][]diagnosis.Finding)
	envTotals := make(map[string]int)
	for _, f := range findings {
		k := clusterKey{f.EnvName, f.ClusterCtx}
		byCluster[k] = append(byCluster[k], f)
		envTotals[f.EnvName]++
	}

	out := jsonOutput{
		ScanTime: scanTime.UTC().Format(time.RFC3339),
		Summary: jsonSummary{
			TotalIssues:   len(findings),
			ByEnvironment: envTotals,
		},
	}

	for _, env := range cfg.Environments {
		jenv := jsonEnvironment{
			Name: env.Name,
			Tier: env.Tier,
		}
		for _, cl := range env.Clusters {
			k := clusterKey{env.Name, cl.Context}
			clusterFindings := byCluster[k]

			// Group by category.
			grouped := make(map[string][]jsonItem)
			for _, f := range clusterFindings {
				key := categoryJSONKey[f.Category]
				if key == "" {
					key = string(f.Category)
				}
				grouped[key] = append(grouped[key], jsonItem{
					Severity:  string(f.Severity),
					Namespace: f.Namespace,
					Pod:       f.PodName,
					Container: f.ContainerName,
					Summary:   f.OneLiner,
					Detail:    f.DetailFields,
				})
			}

			jc := jsonCluster{
				Context:     cl.Context,
				Findings:    grouped,
				TotalIssues: len(clusterFindings),
			}
			if a, ok := accessByCluster[accessKey{env.Name, cl.Context}]; ok {
				cov := &jsonCoverage{
					Status:            string(a.Status()),
					NamespacesScanned: a.NamespacesScanned,
					Fatal:             a.Fatal,
					Denied:            a.Denied,
					Problems:          a.Problems,
				}
				if a.Fatal != nil {
					cov.Hint = fatalHint(*a.Fatal)
				}
				jc.Coverage = cov
				switch a.Status() {
				case kube.AccessOK:
					out.Summary.ClustersOK++
				case kube.AccessPartial:
					out.Summary.ClustersPartial++
				case kube.AccessFailed:
					out.Summary.ClustersFailed++
				}
			}
			jenv.Clusters = append(jenv.Clusters, jc)
		}
		out.Environments = append(out.Environments, jenv)
	}

	// Ensure by_environment includes all envs (even those with 0 issues).
	for _, env := range cfg.Environments {
		if _, ok := out.Summary.ByEnvironment[env.Name]; !ok {
			out.Summary.ByEnvironment[env.Name] = 0
		}
	}

	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return fmt.Errorf("encoding findings as JSON: %w", err)
	}
	return nil
}
