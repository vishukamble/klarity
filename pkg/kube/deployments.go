package kube

import (
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// DeploymentIssue describes an unhealthy deployment and its rollout state.
type DeploymentIssue struct {
	Namespace           string
	DeploymentName      string
	DesiredReplicas     int32
	ReadyReplicas       int32
	UpdatedReplicas     int32
	UnavailableReplicas int32

	// Rollout signals from status.conditions.
	ProgressDeadlineExceeded bool   // Progressing=False, reason=ProgressDeadlineExceeded
	ProgressMessage          string // message on the Progressing condition
	ReplicaFailure           string // message when ReplicaFailure=True (e.g. quota denied pod creation)
	Paused                   bool
}

// ListUnhealthyDeployments returns deployments in namespace whose ready
// replicas fall below their desired count, or whose rollout has failed.
func ListUnhealthyDeployments(ctx context.Context, cs kubernetes.Interface, namespace string) ([]DeploymentIssue, error) {
	deps, err := cs.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("listing deployments in %q: %w", namespace, err)
	}

	var issues []DeploymentIssue
	for _, dep := range deps.Items {
		issue := deploymentIssue(dep)
		if issue.UnavailableReplicas > 0 || issue.ReadyReplicas < issue.DesiredReplicas ||
			issue.ProgressDeadlineExceeded || issue.ReplicaFailure != "" {
			issues = append(issues, issue)
		}
	}
	return issues, nil
}

func deploymentIssue(dep appsv1.Deployment) DeploymentIssue {
	desired := int32(1)
	if dep.Spec.Replicas != nil {
		desired = *dep.Spec.Replicas
	}
	issue := DeploymentIssue{
		Namespace:           dep.Namespace,
		DeploymentName:      dep.Name,
		DesiredReplicas:     desired,
		ReadyReplicas:       dep.Status.ReadyReplicas,
		UpdatedReplicas:     dep.Status.UpdatedReplicas,
		UnavailableReplicas: dep.Status.UnavailableReplicas,
		Paused:              dep.Spec.Paused,
	}
	for _, c := range dep.Status.Conditions {
		switch c.Type {
		case appsv1.DeploymentProgressing:
			if c.Status == corev1.ConditionFalse && c.Reason == "ProgressDeadlineExceeded" {
				issue.ProgressDeadlineExceeded = true
				issue.ProgressMessage = c.Message
			}
		case appsv1.DeploymentReplicaFailure:
			if c.Status == corev1.ConditionTrue {
				issue.ReplicaFailure = c.Message
				if issue.ReplicaFailure == "" {
					issue.ReplicaFailure = c.Reason
				}
			}
		}
	}
	return issue
}
