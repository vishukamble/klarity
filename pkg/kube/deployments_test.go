package kube

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func int32p(v int32) *int32 { return &v }

func healthyDeployment(name, ns string, replicas int32) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Spec:       appsv1.DeploymentSpec{Replicas: int32p(replicas)},
		Status: appsv1.DeploymentStatus{
			Replicas:      replicas,
			ReadyReplicas: replicas,
		},
	}
}

func unhealthyDeployment(name, ns string, desired, ready, unavailable int32) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Spec:       appsv1.DeploymentSpec{Replicas: int32p(desired)},
		Status: appsv1.DeploymentStatus{
			Replicas:            desired,
			ReadyReplicas:       ready,
			UnavailableReplicas: unavailable,
		},
	}
}

func TestListUnhealthyDeployments_AllHealthy(t *testing.T) {
	cs := fake.NewSimpleClientset(healthyDeployment("api", "default", 3))
	issues, err := ListUnhealthyDeployments(context.Background(), cs, "default")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(issues) != 0 {
		t.Errorf("expected no issues, got %d", len(issues))
	}
}

func TestListUnhealthyDeployments_UnavailableReplicas(t *testing.T) {
	cs := fake.NewSimpleClientset(unhealthyDeployment("api", "default", 3, 2, 1))
	issues, err := ListUnhealthyDeployments(context.Background(), cs, "default")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(issues) != 1 {
		t.Fatalf("want 1 issue, got %d", len(issues))
	}
	if issues[0].UnavailableReplicas != 1 {
		t.Errorf("unavailable: want 1, got %d", issues[0].UnavailableReplicas)
	}
}

func TestListUnhealthyDeployments_ReadyLessThanDesired(t *testing.T) {
	cs := fake.NewSimpleClientset(unhealthyDeployment("worker", "default", 5, 3, 0))
	issues, err := ListUnhealthyDeployments(context.Background(), cs, "default")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(issues) != 1 {
		t.Fatalf("want 1 issue, got %d", len(issues))
	}
	if issues[0].DesiredReplicas != 5 || issues[0].ReadyReplicas != 3 {
		t.Errorf("replicas mismatch: desired=%d ready=%d", issues[0].DesiredReplicas, issues[0].ReadyReplicas)
	}
}

func TestListUnhealthyDeployments_NilReplicasDefaultsToOne(t *testing.T) {
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "dep", Namespace: "default"},
		Spec:       appsv1.DeploymentSpec{Replicas: nil}, // nil = default 1
		Status:     appsv1.DeploymentStatus{ReadyReplicas: 0},
	}
	cs := fake.NewSimpleClientset(dep)
	issues, err := ListUnhealthyDeployments(context.Background(), cs, "default")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(issues) != 1 || issues[0].DesiredReplicas != 1 {
		t.Errorf("expected 1 issue with desired=1, got %v", issues)
	}
}

func TestListUnhealthyDeployments_MixedHealthy(t *testing.T) {
	cs := fake.NewSimpleClientset(
		healthyDeployment("ok-api", "default", 2),
		unhealthyDeployment("bad-worker", "default", 3, 1, 2),
	)
	issues, err := ListUnhealthyDeployments(context.Background(), cs, "default")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(issues) != 1 || issues[0].DeploymentName != "bad-worker" {
		t.Errorf("expected only bad-worker, got %v", issues)
	}
}

func TestDeploymentIssue_RolloutConditions(t *testing.T) {
	tests := []struct {
		name         string
		conds        []appsv1.DeploymentCondition
		wantDeadline bool
		wantFailure  string
	}{
		{"no conditions", nil, false, ""},
		{
			"progress deadline exceeded",
			[]appsv1.DeploymentCondition{{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse,
				Reason: "ProgressDeadlineExceeded", Message: `ReplicaSet "api-7d" has timed out progressing.`}},
			true, "",
		},
		{
			"progressing true is fine",
			[]appsv1.DeploymentCondition{{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionTrue,
				Reason: "NewReplicaSetAvailable"}},
			false, "",
		},
		{
			"replica failure uses message",
			[]appsv1.DeploymentCondition{{Type: appsv1.DeploymentReplicaFailure, Status: corev1.ConditionTrue,
				Reason: "FailedCreate", Message: `pods "api-x" is forbidden: exceeded quota: compute`}},
			false, `pods "api-x" is forbidden: exceeded quota: compute`,
		},
		{
			"replica failure falls back to reason",
			[]appsv1.DeploymentCondition{{Type: appsv1.DeploymentReplicaFailure, Status: corev1.ConditionTrue,
				Reason: "FailedCreate"}},
			false, "FailedCreate",
		},
		{
			"replica failure false ignored",
			[]appsv1.DeploymentCondition{{Type: appsv1.DeploymentReplicaFailure, Status: corev1.ConditionFalse,
				Reason: "FailedCreate", Message: "old"}},
			false, "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dep := appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "ns"},
				Spec:       appsv1.DeploymentSpec{Replicas: int32p(3)},
				Status:     appsv1.DeploymentStatus{ReadyReplicas: 3, Conditions: tt.conds},
			}
			got := deploymentIssue(dep)
			if got.ProgressDeadlineExceeded != tt.wantDeadline {
				t.Errorf("ProgressDeadlineExceeded = %v, want %v", got.ProgressDeadlineExceeded, tt.wantDeadline)
			}
			if got.ReplicaFailure != tt.wantFailure {
				t.Errorf("ReplicaFailure = %q, want %q", got.ReplicaFailure, tt.wantFailure)
			}
		})
	}
}

// A fully-ready deployment whose latest rollout hit its deadline is still reported.
func TestListUnhealthyDeployments_StuckRolloutAllReady(t *testing.T) {
	dep := healthyDeployment("api", "default", 2)
	dep.Status.Conditions = []appsv1.DeploymentCondition{{Type: appsv1.DeploymentProgressing,
		Status: corev1.ConditionFalse, Reason: "ProgressDeadlineExceeded"}}
	issues, err := ListUnhealthyDeployments(context.Background(), fake.NewSimpleClientset(dep), "default")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || !issues[0].ProgressDeadlineExceeded {
		t.Fatalf("want stuck rollout reported, got %+v", issues)
	}
}

func withContainers(d *appsv1.Deployment, cs ...corev1.Container) *appsv1.Deployment {
	d.Spec.Template.Spec.Containers = cs
	return d
}

func servingContainer(name string, readiness bool) corev1.Container {
	c := corev1.Container{Name: name, Ports: []corev1.ContainerPort{{ContainerPort: 8080}}}
	if readiness {
		c.ReadinessProbe = &corev1.Probe{}
	}
	return c
}

func TestDeploymentRisk(t *testing.T) {
	tests := []struct {
		name    string
		dep     *appsv1.Deployment
		want    bool
		missing []string
	}{
		{"serving container without probe", withContainers(healthyDeployment("api", "ns", 3),
			servingContainer("api", false)), true, []string{"api"}},
		{"serving container with probe", withContainers(healthyDeployment("api", "ns", 3),
			servingContainer("api", true)), false, nil},
		{"worker without ports is skipped", withContainers(healthyDeployment("worker", "ns", 3),
			corev1.Container{Name: "worker"}), false, nil},
		{"only the serving container is reported", withContainers(healthyDeployment("api", "ns", 2),
			servingContainer("api", true), servingContainer("metrics", false), corev1.Container{Name: "log-shipper"}),
			true, []string{"metrics"}},
		{"scaled to zero is skipped", withContainers(healthyDeployment("api", "ns", 0),
			servingContainer("api", false)), false, nil},
		{"nil replicas defaults to one", func() *appsv1.Deployment {
			d := withContainers(healthyDeployment("api", "ns", 1), servingContainer("api", false))
			d.Spec.Replicas = nil
			return d
		}(), true, []string{"api"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, ok := deploymentRisk(*tc.dep)
			if ok != tc.want {
				t.Fatalf("ok = %v, want %v", ok, tc.want)
			}
			if !ok {
				return
			}
			if len(r.ContainersWithoutReadiness) != len(tc.missing) {
				t.Fatalf("missing = %v, want %v", r.ContainersWithoutReadiness, tc.missing)
			}
			for i := range tc.missing {
				if r.ContainersWithoutReadiness[i] != tc.missing[i] {
					t.Errorf("missing[%d] = %q, want %q", i, r.ContainersWithoutReadiness[i], tc.missing[i])
				}
			}
			if r.Replicas < 1 || r.DeploymentName == "" || r.Namespace != "ns" {
				t.Errorf("bad risk metadata: %+v", r)
			}
		})
	}
}

func TestScanDeployments_IssuesAndRisksFromOneList(t *testing.T) {
	cs := fake.NewSimpleClientset(
		withContainers(healthyDeployment("risky", "ns", 3), servingContainer("app", false)),
		withContainers(unhealthyDeployment("broken", "ns", 3, 1, 2), servingContainer("app", true)),
	)
	issues, risks, err := ScanDeployments(context.Background(), cs, "ns")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(issues) != 1 || issues[0].DeploymentName != "broken" {
		t.Errorf("issues = %+v, want only broken", issues)
	}
	if len(risks) != 1 || risks[0].DeploymentName != "risky" {
		t.Errorf("risks = %+v, want only risky", risks)
	}
	lists := 0
	for _, a := range cs.Actions() {
		if a.GetVerb() == "list" {
			lists++
		}
	}
	if lists != 1 {
		t.Errorf("want 1 list call, got %d", lists)
	}
}
