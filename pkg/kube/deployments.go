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

// DeploymentRisk describes a Deployment that is healthy now but is configured
// so that a rollout can drop user traffic: a container that serves on a port
// has no readiness probe, so new pods join the Service as soon as the
// container starts, before the app can answer.
type DeploymentRisk struct {
	Namespace      string
	DeploymentName string
	Replicas       int32
	// Containers that declare a containerPort but have no readinessProbe.
	ContainersWithoutReadiness []string
}

// ListUnhealthyDeployments returns deployments in namespace whose ready
// replicas fall below their desired count, or whose rollout has failed.
func ListUnhealthyDeployments(ctx context.Context, cs kubernetes.Interface, namespace string) ([]DeploymentIssue, error) {
	issues, _, err := ScanDeployments(ctx, cs, namespace)
	return issues, err
}

// ScanDeployments lists deployments once and returns both unhealthy
// deployments and rollout risks (see DeploymentRisk).
func ScanDeployments(ctx context.Context, cs kubernetes.Interface, namespace string) ([]DeploymentIssue, []DeploymentRisk, error) {
	deps, err := cs.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("listing deployments in %q: %w", namespace, err)
	}

	var issues []DeploymentIssue
	var risks []DeploymentRisk
	for _, dep := range deps.Items {
		issue := deploymentIssue(dep)
		if issue.UnavailableReplicas > 0 || issue.ReadyReplicas < issue.DesiredReplicas ||
			issue.ProgressDeadlineExceeded || issue.ReplicaFailure != "" {
			issues = append(issues, issue)
		}
		if r, ok := deploymentRisk(dep); ok {
			risks = append(risks, r)
		}
	}
	return issues, risks, nil
}

// deploymentRisk reports serving containers (those declaring a containerPort)
// that lack a readiness probe. Containers without ports are workers or
// sidecars that receive no Service traffic and are skipped, as are
// deployments scaled to zero.
func deploymentRisk(dep appsv1.Deployment) (DeploymentRisk, bool) {
	replicas := int32(1)
	if dep.Spec.Replicas != nil {
		replicas = *dep.Spec.Replicas
	}
	if replicas == 0 {
		return DeploymentRisk{}, false
	}
	var missing []string
	for _, c := range dep.Spec.Template.Spec.Containers {
		if len(c.Ports) > 0 && c.ReadinessProbe == nil {
			missing = append(missing, c.Name)
		}
	}
	if len(missing) == 0 {
		return DeploymentRisk{}, false
	}
	return DeploymentRisk{
		Namespace:                  dep.Namespace,
		DeploymentName:             dep.Name,
		Replicas:                   replicas,
		ContainersWithoutReadiness: missing,
	}, true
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
