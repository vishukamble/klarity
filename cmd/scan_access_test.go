package cmd

import (
	"context"
	"errors"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/vishukamble/klarity/pkg/config"
	"github.com/vishukamble/klarity/pkg/kube"
)

func scanTestConfig() *config.Config {
	cfg := config.DefaultConfig()
	cfg.Settings.LogTailLines = 0
	return cfg
}

func nsObj(name string) *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
}

func forbid(cs *fake.Clientset, verb, resource string) {
	cs.PrependReactor(verb, resource, func(a k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: resource}, "", errors.New("rbac"))
	})
}

var testEnv = config.Environment{Name: "prod", Tier: config.TierCritical}

func TestScanCluster_FullAccessIsOK(t *testing.T) {
	cs := fake.NewSimpleClientset(nsObj("app"))
	cl := config.Cluster{Context: "c1", Namespaces: config.NamespaceFilter{Mode: config.NamespaceModeAll}}

	_, acc := scanCluster(context.Background(), scanTestConfig(), testEnv, cl, cs, buildClassifiers(), nil, nil)
	if acc.Status() != kube.AccessOK {
		t.Fatalf("status = %q (%+v), want ok", acc.Status(), acc)
	}
	if acc.NamespacesScanned != 1 {
		t.Errorf("NamespacesScanned = %d, want 1", acc.NamespacesScanned)
	}
}

func TestScanCluster_PartialRBAC(t *testing.T) {
	cs := fake.NewSimpleClientset(nsObj("app"), nsObj("web"))
	forbid(cs, "list", "cronjobs")
	forbid(cs, "list", "nodes")
	cl := config.Cluster{Context: "c1", Namespaces: config.NamespaceFilter{Mode: config.NamespaceModeAll}}

	_, acc := scanCluster(context.Background(), scanTestConfig(), testEnv, cl, cs, buildClassifiers(), nil, nil)
	if acc.Status() != kube.AccessPartial {
		t.Fatalf("status = %q, want partial", acc.Status())
	}
	if got := acc.Denied[kube.ResCronJobs]; len(got) != 2 {
		t.Errorf("denied cronjobs = %v, want both namespaces", got)
	}
	if got := acc.Denied[kube.ResNodes]; len(got) != 1 || got[0] != "" {
		t.Errorf("denied nodes = %v, want cluster-scoped entry", got)
	}
	if len(acc.Problems) != 0 {
		t.Errorf("forbidden errors leaked into Problems: %+v", acc.Problems)
	}
}

func TestScanCluster_AuthFailureStopsEarly(t *testing.T) {
	cs := fake.NewSimpleClientset(nsObj("app"))
	cs.PrependReactor("get", "version", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewUnauthorized("token expired")
	})
	listCalls := 0
	cs.PrependReactor("list", "*", func(k8stesting.Action) (bool, runtime.Object, error) {
		listCalls++
		return false, nil, nil
	})
	cl := config.Cluster{Context: "c1", Namespaces: config.NamespaceFilter{Mode: config.NamespaceModeInclude, Include: []string{"app"}}}

	findings, acc := scanCluster(context.Background(), scanTestConfig(), testEnv, cl, cs, buildClassifiers(), nil, nil)
	if acc.Status() != kube.AccessFailed || acc.Fatal.Kind != kube.ErrKindAuth {
		t.Fatalf("status=%q fatal=%+v, want failed/auth", acc.Status(), acc.Fatal)
	}
	if len(findings) != 0 {
		t.Errorf("findings on failed cluster: %d", len(findings))
	}
	if listCalls != 0 {
		t.Errorf("made %d list calls after auth failure, want 0", listCalls)
	}
}

func TestScanCluster_CannotListNamespaces(t *testing.T) {
	cs := fake.NewSimpleClientset()
	forbid(cs, "list", "namespaces")
	cl := config.Cluster{Context: "c1", Namespaces: config.NamespaceFilter{Mode: config.NamespaceModeAll}}

	_, acc := scanCluster(context.Background(), scanTestConfig(), testEnv, cl, cs, buildClassifiers(), nil, nil)
	if acc.Status() != kube.AccessFailed || acc.Fatal.Resource != kube.ResNamespaces || acc.Fatal.Kind != kube.ErrKindForbidden {
		t.Fatalf("want failed on namespaces/forbidden, got %+v", acc.Fatal)
	}
}

// Namespace-scoped users: include mode needs no namespace list permission.
func TestScanCluster_IncludeModeWithoutNamespaceListAccess(t *testing.T) {
	cs := fake.NewSimpleClientset()
	forbid(cs, "list", "namespaces")
	forbid(cs, "list", "nodes")
	cl := config.Cluster{Context: "c1", Namespaces: config.NamespaceFilter{Mode: config.NamespaceModeInclude, Include: []string{"team-a"}}}

	_, acc := scanCluster(context.Background(), scanTestConfig(), testEnv, cl, cs, buildClassifiers(), nil, nil)
	if acc.Status() != kube.AccessPartial {
		t.Fatalf("status = %q, want partial (nodes only)", acc.Status())
	}
	if res := acc.DeniedResources(); len(res) != 1 || res[0] != kube.ResNodes {
		t.Errorf("denied = %v, want only nodes", res)
	}
}

func TestScanCluster_DeploymentRolloutFinding(t *testing.T) {
	replicas := int32(2)
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "shop"},
		Spec:       appsv1.DeploymentSpec{Replicas: &replicas},
		Status: appsv1.DeploymentStatus{Conditions: []appsv1.DeploymentCondition{{
			Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse, Reason: "ProgressDeadlineExceeded",
		}}},
	}
	cs := fake.NewSimpleClientset(nsObj("shop"), dep)
	cl := config.Cluster{Context: "c1", Namespaces: config.NamespaceFilter{Mode: config.NamespaceModeAll}}

	findings, _ := scanCluster(context.Background(), scanTestConfig(), testEnv, cl, cs, buildClassifiers(), nil, nil)
	found := false
	for _, f := range findings {
		if f.Category == "DeploymentRollout" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a DeploymentRollout finding, got %+v", findings)
	}
}
