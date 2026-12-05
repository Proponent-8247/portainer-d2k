package adapter

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	appsv1 "k8s.io/api/apps/v1"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/portainer/d2k/internal/types"
)

const legacyNetworkStateLabel = types.LabelPrefix + "/network-state"
const legacyNetworkIDsAnnotation = types.LabelPrefix + "/network-ids"

// legacyNetworkStateName matches the published 1.2.x isolation fork.
func legacyNetworkStateName(id string) string {
	sum := sha256.Sum256([]byte(id))
	return fmt.Sprintf("d2k-network-%x", sum[:8])
}

func reservedNetworkName(name, namespace string) bool {
	switch name {
	case namespace, "bridge", "host", "none", "ingress", "default":
		return true
	}
	return false
}

// legacyNetworkRecord validates the old state without trusting arbitrary
// ConfigMaps or accepting an unknown internal/attachable setting.
func legacyNetworkRecord(cm corev1.ConfigMap, namespace string) (networkRecord, error) {
	var r networkRecord
	if cm.Labels[legacyNetworkStateLabel] != "true" || cm.Labels[types.LabelManagedBy] != types.LabelManagedByValue {
		return r, fmt.Errorf("legacy network ConfigMap %q is not owned by d2k", cm.Name)
	}
	r.Name, r.Driver = cm.Data["name"], cm.Data["driver"]
	if strings.TrimSpace(r.Name) == "" || reservedNetworkName(r.Name, namespace) {
		return r, fmt.Errorf("legacy network ConfigMap %q has invalid network name", cm.Name)
	}
	id := networkIDForName(r.Name, namespace)
	if cm.Data["id"] != id || cm.Name != legacyNetworkStateName(id) {
		return r, fmt.Errorf("legacy network ConfigMap %q has inconsistent network identity", cm.Name)
	}
	if r.Driver != "bridge" && r.Driver != "overlay" {
		return r, fmt.Errorf("legacy network %q has unsupported driver %q", r.Name, r.Driver)
	}
	if scope := cm.Data["scope"]; scope != "" && scope != r.summary(namespace).Scope {
		return r, fmt.Errorf("legacy network %q has inconsistent scope", r.Name)
	}
	var err error
	r.Internal, err = strconv.ParseBool(cm.Data["internal"])
	if err != nil {
		return r, fmt.Errorf("legacy network %q has invalid internal setting: %w", r.Name, err)
	}
	r.Attachable, err = strconv.ParseBool(cm.Data["attachable"])
	if err != nil {
		return r, fmt.Errorf("legacy network %q has invalid attachable setting: %w", r.Name, err)
	}
	r.Labels = map[string]string{}
	if raw := cm.Data["labels"]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &r.Labels); err != nil || r.Labels == nil {
			return r, fmt.Errorf("legacy network %q has malformed labels", r.Name)
		}
	}
	for k := range r.Labels {
		if strings.HasPrefix(k, types.LabelPrefix+"/") {
			delete(r.Labels, k)
		}
	}
	r.Labels[types.LabelManagedBy] = types.LabelManagedByValue
	r.Labels[types.LabelWorkloadName] = r.Name
	if r.Internal {
		r.Warnings = []string{"internal is not enforced: containers can reach outside the cluster"}
	}
	return r, nil
}

// planLegacyNetworkImport constructs one conditional namespace patch. Existing
// namespace records remain authoritative: conflicting records are never
// overwritten. The old ConfigMaps remain intact for rollback/inspection.
func planLegacyNetworkImport(annotations map[string]string, legacy []corev1.ConfigMap, namespace string) ([]patchOp, error) {
	current, err := parseNetworkRecords(annotations)
	if err != nil {
		return nil, err
	}
	byName := map[string]networkRecord{}
	for _, r := range current {
		byName[r.Name] = r
	}
	add := map[string]string{}
	for _, cm := range legacy {
		r, err := legacyNetworkRecord(cm, namespace)
		if err != nil {
			return nil, err
		}
		if old, exists := byName[r.Name]; exists {
			if old.summary(namespace).Driver != r.Driver || old.Internal != r.Internal || old.Attachable != r.Attachable || !maps.Equal(old.Labels, r.Labels) {
				return nil, fmt.Errorf("legacy network %q conflicts with the authoritative namespace record", r.Name)
			}
			continue
		}
		key := networkAnnotation(r.Name)
		if _, exists := add[key]; exists {
			return nil, fmt.Errorf("legacy network %q has colliding annotation identity", r.Name)
		}
		raw, err := json.Marshal(r)
		if err != nil {
			return nil, err
		}
		add[key] = string(raw)
		byName[r.Name] = r
	}
	if len(add) == 0 {
		return nil, nil
	}
	if annotations == nil {
		return []patchOp{{Op: "add", Path: "/metadata/annotations", Value: add}}, nil
	}
	ops := make([]patchOp, 0, len(add))
	for key, value := range add {
		ops = append(ops, patchOp{Op: "add", Path: "/metadata/annotations/" + jsonPointerEscape(key), Value: value})
	}
	return ops, nil
}

// importLegacyNetworkRecords is an explicitly invoked maintenance operation,
// not a second network store. Never delete source records during import.
func (a *KubernetesDockerAdapter) importLegacyNetworkRecords(ctx context.Context) error {
	cms, err := a.client.CoreV1().ConfigMaps(a.namespace).List(ctx, metav1.ListOptions{LabelSelector: legacyNetworkStateLabel + "=true"})
	if err != nil {
		return err
	}
	return a.patchNamespace(ctx, func(annotations map[string]string) ([]patchOp, error) {
		return planLegacyNetworkImport(annotations, cms.Items, a.namespace)
	})
}

// MigrateLegacyNetworkIsolation imports the catalog and converts stopped workload metadata.
// Run only while the old daemon is stopped. Legacy policy removal and activation
// are separate, operator-reviewed steps; no running workload is modified.
func (a *KubernetesDockerAdapter) MigrateLegacyNetworkIsolation(ctx context.Context) error {
	if a.isolation == nil {
		return fmt.Errorf("migration requires isolation configuration")
	}
	defer a.lockIsolation()()
	pods, err := a.client.CoreV1().Pods(a.namespace).List(ctx, metav1ListOptions())
	if err != nil {
		return err
	}
	for _, pod := range pods.Items {
		if pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed {
			return fmt.Errorf("stop managed Pod %q before migration", pod.Name)
		}
	}
	api := a.client.AppsV1().Deployments(a.namespace)
	deps, err := api.List(ctx, metav1ListOptions())
	if err != nil {
		return err
	}
	for _, d := range deps.Items {
		if d.Spec.Replicas == nil || *d.Spec.Replicas != 0 {
			return fmt.Errorf("scale managed Deployment %q to zero before migration", d.Name)
		}
	}
	if err := a.importLegacyNetworkRecords(ctx); err != nil {
		return err
	}
	catalog, err := a.isolationCatalog(ctx)
	if err != nil {
		return err
	}
	plans := make([]*appsv1.Deployment, 0, len(deps.Items))
	for _, d := range deps.Items {
		next := d.DeepCopy()
		swarm := d.Labels[types.LabelSwarmManagedBy] == types.LabelSwarmManagedByValue
		var names []string
		if raw, ok := d.Annotations[legacyNetworkIDsAnnotation]; ok {
			var refs []string
			if err := json.Unmarshal([]byte(raw), &refs); err != nil || refs == nil {
				return fmt.Errorf("invalid legacy membership on %q", d.Name)
			}
			names, err = resolveIsolationNetworks(catalog, a.namespace, refs, swarm)
			if err != nil {
				return err
			}
		} else if d.Annotations[types.AnnotationNetworks] != "" {
			names, err = strictIsolationMembership(d)
			if err != nil {
				return err
			}
		} else {
			return fmt.Errorf("workload %q has no migration-safe membership", d.Name)
		}
		if d.Labels[isolationMemberLabel] != "" {
			current, err := strictIsolationMembership(d)
			if err != nil || !slices.Equal(current, names) {
				return fmt.Errorf("conflicting migrated membership on %q", d.Name)
			}
			continue
		}
		// Ports must be derived from reviewed Service state, not guessed from
		// a legacy annotation. Refuse implicit publication during conversion.
		services, err := a.client.CoreV1().Services(a.namespace).List(ctx, metav1.ListOptions{LabelSelector: "app=" + d.Name})
		if err != nil {
			return err
		}
		for _, service := range services.Items {
			if service.Spec.Type == corev1.ServiceTypeLoadBalancer || service.Spec.Type == corev1.ServiceTypeNodePort {
				return fmt.Errorf("review published Service %q before migrating %q", service.Name, d.Name)
			}
		}
		if err := a.prepareIsolationDeployment(ctx, next, names, swarm, nil); err != nil {
			return err
		}
		plans = append(plans, next)
	}
	for _, d := range plans {
		if _, err := api.Update(ctx, d, metav1.UpdateOptions{}); err != nil {
			return err
		}
	}
	return nil
}
