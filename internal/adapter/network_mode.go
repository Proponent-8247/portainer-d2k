package adapter

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/portainer/d2k/internal/types"
)

const (
	isolationModeAnnotation = types.AnnotationNetworkPrefix + "isolation-mode"
	isolationModeValue      = "v2"
)

// Persist the mode before installing policies or migrating workload metadata.
// Flat-mode startup cannot silently interpret isolated workloads as ordinary
// upstream objects, including an isolated namespace with no current workloads.
func isolationModePatch(annotations map[string]string) ([]patchOp, error) {
	if value, exists := annotations[isolationModeAnnotation]; exists {
		if value != isolationModeValue {
			return nil, fmt.Errorf("unsupported persisted network isolation mode %q", value)
		}
		return nil, nil
	}
	if annotations == nil {
		return []patchOp{{Op: "add", Path: "/metadata/annotations", Value: map[string]string{isolationModeAnnotation: isolationModeValue}}}, nil
	}
	return []patchOp{{Op: "add", Path: "/metadata/annotations/" + jsonPointerEscape(isolationModeAnnotation), Value: isolationModeValue}}, nil
}

func (a *KubernetesDockerAdapter) ensureIsolationMode(ctx context.Context) error {
	return a.patchNamespace(ctx, isolationModePatch)
}

// ValidateNetworkIsolationMode is a read-only startup interlock. An operator
// must explicitly retire policies and restore metadata before starting in
// flat mode. It uses only base RBAC, so ordinary upstream installs do not
// need NetworkPolicy or Lease permissions to validate the interlock.
func (a *KubernetesDockerAdapter) ValidateNetworkIsolationMode(ctx context.Context) error {
	ns, err := a.client.CoreV1().Namespaces().Get(ctx, a.namespace, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if value, found := ns.Annotations[isolationModeAnnotation]; found {
		if value != isolationModeValue {
			return fmt.Errorf("unsupported persisted network isolation mode %q", value)
		}
		if a.isolation == nil {
			return fmt.Errorf("namespace is marked for network isolation; complete offline retirement before serving flat mode")
		}
	}
	if a.isolation != nil {
		return nil
	}
	deps, err := a.client.AppsV1().Deployments(a.namespace).List(ctx, metav1ListOptions())
	if err != nil {
		return err
	}
	for _, d := range deps.Items {
		if d.Labels[isolationMemberLabel] != "" || d.Spec.Template.Labels[isolationMemberLabel] != "" {
			return fmt.Errorf("workload %q retains isolation identity; migrate or retire isolation first", d.Name)
		}
	}
	pods, err := a.client.CoreV1().Pods(a.namespace).List(ctx, metav1ListOptions())
	if err != nil {
		return err
	}
	for _, p := range pods.Items {
		if p.Labels[isolationMemberLabel] != "" && p.DeletionTimestamp == nil {
			return fmt.Errorf("pod %q retains isolation identity; retire isolation first", p.Name)
		}
	}
	cms, err := a.client.CoreV1().ConfigMaps(a.namespace).List(ctx, metav1.ListOptions{LabelSelector: legacyNetworkStateLabel + "=true"})
	if err != nil {
		return err
	}
	if len(cms.Items) != 0 {
		return fmt.Errorf("legacy network-isolation state remains; migrate or retire it explicitly before serving flat mode")
	}
	return nil
}
