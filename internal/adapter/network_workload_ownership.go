package adapter

import (
	"context"
	"maps"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/portainer/d2k/internal/types"
)

// Bind both the Service selector and metadata to an immutable workload
// identity. Labels are copied because Swarm reuses its base label map.
func (a *KubernetesDockerAdapter) bindIsolationService(svc *corev1.Service, d *appsv1.Deployment) {
	if a.isolation == nil {
		return
	}
	token := d.Labels[isolationMemberLabel]
	svc.Labels = maps.Clone(svc.Labels)
	if svc.Labels == nil {
		svc.Labels = map[string]string{}
	}
	svc.Labels[isolationMemberLabel] = token
	svc.Spec.Selector = maps.Clone(svc.Spec.Selector)
	if svc.Spec.Selector == nil {
		svc.Spec.Selector = map[string]string{}
	}
	svc.Spec.Selector[types.LabelManagedBy] = types.LabelManagedByValue
	svc.Spec.Selector[isolationMemberLabel] = token
	svc.OwnerReferences = []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: d.Name, UID: d.UID}}
}

func serviceBoundToDeployment(svc *corev1.Service, d *appsv1.Deployment) bool {
	token := d.Labels[isolationMemberLabel]
	if token == "" || d.UID == "" || svc.Labels[isolationMemberLabel] != token || svc.Spec.Selector[isolationMemberLabel] != token {
		return false
	}
	for _, ref := range svc.OwnerReferences {
		if ref.APIVersion == "apps/v1" && ref.Kind == "Deployment" && ref.Name == d.Name && ref.UID == d.UID {
			return true
		}
	}
	return false
}

func (a *KubernetesDockerAdapter) containerServiceMatches(ctx context.Context, name string, d *appsv1.Deployment) bool {
	svc := a.ownService(ctx, name, d.Name)
	return svc != nil && (a.isolation == nil || serviceBoundToDeployment(svc, d))
}

func (a *KubernetesDockerAdapter) deleteContainerService(ctx context.Context, name string, d *appsv1.Deployment) {
	svc := a.ownService(ctx, name, d.Name)
	if svc != nil && (a.isolation == nil || serviceBoundToDeployment(svc, d)) {
		_ = a.client.CoreV1().Services(a.namespace).Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &svc.UID, ResourceVersion: &svc.ResourceVersion}})
	}
}
