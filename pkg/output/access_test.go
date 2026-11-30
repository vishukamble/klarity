package output

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vishukamble/klarity/pkg/kube"
)

func failedAccess(env, ctx string, kind kube.ErrorKind, resource string) kube.ClusterAccess {
	return kube.ClusterAccess{EnvName: env, ClusterCtx: ctx,
		Fatal: &kube.AccessProblem{Kind: kind, Resource: resource, Message: "boom\nsecond line"}}
}

func TestCoverageLines(t *testing.T) {
	tests := []struct {
		name   string
		access kube.ClusterAccess
		want   []string // substrings, one per expected line
	}{
		{"ok", kube.ClusterAccess{}, nil},
		{"auth", failedAccess("p", "c", kube.ErrKindAuth, "server"), []string{"credentials rejected"}},
		{"unreachable", failedAccess("p", "c", kube.ErrKindUnreachable, "server"), []string{"unreachable"}},
		{"tls", failedAccess("p", "c", kube.ErrKindTLS, "server"), []string{"TLS verification"}},
		{"timeout", failedAccess("p", "c", kube.ErrKindTimeout, "server"), []string{"api_timeout_seconds"}},
		{"ns forbidden", failedAccess("p", "c", kube.ErrKindForbidden, kube.ResNamespaces), []string{"namespaces.mode: include"}},
		{"kubeconfig", failedAccess("p", "c", kube.ErrKindOther, "kubeconfig"), []string{"kubeconfig context could not be loaded — boom"}},
		{
			"denied + problem",
			kube.ClusterAccess{
				NamespacesScanned: 4,
				Denied:            map[string][]string{kube.ResCronJobs: {"a", "b"}, kube.ResNodes: {""}},
				Problems:          []kube.AccessProblem{{Kind: kube.ErrKindNotServed, Resource: kube.ResHPAs, Count: 3}},
			},
			[]string{"cronjobs (2/4 ns), nodes — run 'klarity rbac'", "API not served: horizontalpodautoscalers ×3"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CoverageLines(tt.access)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d lines %q, want %d", len(got), got, len(tt.want))
			}
			for i, sub := range tt.want {
				if !strings.Contains(got[i], sub) {
					t.Errorf("line %d = %q, missing %q", i, got[i], sub)
				}
				if strings.Contains(got[i], "\n") || strings.Contains(got[i], "\x1b[") {
					t.Errorf("line %d contains newline or ANSI: %q", i, got[i])
				}
			}
		})
	}
}

func TestCoverageGapLines_SkipsOK(t *testing.T) {
	lines := CoverageGapLines([]kube.ClusterAccess{
		{EnvName: "dev", ClusterCtx: "kind"},
		failedAccess("prod", "aks-eu", kube.ErrKindAuth, "server"),
	})
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "prod/aks-eu — Not scanned") {
		t.Errorf("gap lines = %q", lines)
	}
}

func TestRenderReport_PartialCoverage(t *testing.T) {
	cfg := makeConfig(prodEnv("prod-us"))
	access := []kube.ClusterAccess{{EnvName: "prod", ClusterCtx: "prod-us", NamespacesScanned: 3,
		Denied: map[string][]string{kube.ResJobs: {"a"}}}}
	var buf bytes.Buffer
	RenderReport(&buf, nil, cfg, time.Now(), access)
	out := buf.String()
	for _, want := range []string{"No RBAC access to jobs (1/3 ns)", "in the resources klarity could read", "1/1 scanned, 1 partial"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestRenderReport_FailedClusterCountedInBanner(t *testing.T) {
	cfg := makeConfig(prodEnv("a", "b"))
	access := []kube.ClusterAccess{
		{EnvName: "prod", ClusterCtx: "a"},
		failedAccess("prod", "b", kube.ErrKindUnreachable, "server"),
	}
	var buf bytes.Buffer
	RenderReport(&buf, nil, cfg, time.Now(), access)
	if !strings.Contains(buf.String(), "1/2 scanned") {
		t.Errorf("banner should show 1/2 scanned:\n%s", buf.String())
	}
}

func TestRenderJSON_Coverage(t *testing.T) {
	cfg := makeConfig(prodEnv("a", "b", "c"))
	access := []kube.ClusterAccess{
		{EnvName: "prod", ClusterCtx: "a", NamespacesScanned: 2},
		{EnvName: "prod", ClusterCtx: "b", Denied: map[string][]string{kube.ResPods: {"x"}}},
		failedAccess("prod", "c", kube.ErrKindAuth, "server"),
	}
	var buf bytes.Buffer
	if err := RenderJSON(nil, &buf, cfg, time.Now(), access); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Environments []struct {
			Clusters []struct {
				Context  string `json:"context"`
				Coverage *struct {
					Status string              `json:"status"`
					Hint   string              `json:"hint"`
					Denied map[string][]string `json:"denied"`
				} `json:"coverage"`
			} `json:"clusters"`
		} `json:"environments"`
		Summary struct {
			OK      int `json:"clusters_ok"`
			Partial int `json:"clusters_partial"`
			Failed  int `json:"clusters_failed"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Summary.OK != 1 || out.Summary.Partial != 1 || out.Summary.Failed != 1 {
		t.Errorf("summary = %+v", out.Summary)
	}
	cls := out.Environments[0].Clusters
	want := map[string]string{"a": "ok", "b": "partial", "c": "failed"}
	for _, c := range cls {
		if c.Coverage == nil || c.Coverage.Status != want[c.Context] {
			t.Errorf("cluster %s coverage = %+v, want %s", c.Context, c.Coverage, want[c.Context])
		}
	}
	if cls[2].Coverage.Hint == "" {
		t.Error("failed cluster has no hint")
	}
	if strings.Contains(buf.String(), "\x1b[") {
		t.Error("JSON contains ANSI codes")
	}
}

func TestRenderJSON_NoAccessOmitsCoverage(t *testing.T) {
	cfg := makeConfig(prodEnv("a"))
	var buf bytes.Buffer
	if err := RenderJSON(nil, &buf, cfg, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), `"coverage"`) {
		t.Error("coverage emitted without access data")
	}
}

func TestRenderRBAC(t *testing.T) {
	var buf bytes.Buffer
	RenderRBAC(&buf, "klarity-reader", RBACSubject{Kind: "Group", Name: "sre"})
	out := buf.String()

	for _, p := range kube.RequiredPermissions {
		for _, r := range p.Resources {
			if !strings.Contains(out, r) {
				t.Errorf("RBAC output missing resource %q", r)
			}
		}
	}
	for _, verb := range []string{"create", "update", "patch", "delete", "watch", "*"} {
		if strings.Contains(out, "verbs: ["+verb) || strings.Contains(out, ", "+verb+"]") {
			t.Errorf("RBAC output grants forbidden verb %q", verb)
		}
	}
	for _, want := range []string{"kind: ClusterRole\n", "kind: ClusterRoleBinding", "name: sre", "kind: Group"} {
		if !strings.Contains(out, want) {
			t.Errorf("RBAC output missing %q", want)
		}
	}
}

func TestRenderRBAC_Subjects(t *testing.T) {
	var buf bytes.Buffer
	RenderRBAC(&buf, "r", RBACSubject{Kind: "ServiceAccount", Namespace: "ops", Name: "klarity"})
	if !strings.Contains(buf.String(), "namespace: ops") || strings.Contains(buf.String(), "REPLACE-ME") {
		t.Errorf("service account subject wrong:\n%s", buf.String())
	}
	buf.Reset()
	RenderRBAC(&buf, "r", RBACSubject{})
	if !strings.Contains(buf.String(), "REPLACE-ME") {
		t.Error("placeholder subject missing")
	}
}
