package adapter

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/portainer/d2k/internal/types"
)

func TestLegacyMigrationPreviewIsReadOnlyAndConfirmationBound(t *testing.T) {
	ctx := context.Background()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNamespace, UID: "namespace-uid", ResourceVersion: "1"}}
	cm := legacyNetworkFixture("backend")
	d := isolationDeployment("web", "", `["backend"]`)
	d.UID, d.ResourceVersion = "workload-uid", "1"
	zero := int32(0)
	d.Spec.Replicas = &zero
	d.Labels[types.LabelSwarmManagedBy] = types.LabelSwarmManagedByValue
	d.Spec.Template.Labels[types.LabelSwarmManagedBy] = types.LabelSwarmManagedByValue
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: testNamespace, UID: "service-uid", ResourceVersion: "1", Labels: map[string]string{types.LabelManagedBy: types.LabelManagedByValue, types.LabelSwarmService: "web"}},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer, Selector: map[string]string{"app": "web"}, Ports: []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromInt(8080), Protocol: corev1.ProtocolTCP}}},
	}
	a, client := newTestAdapter(t, ns, &cm, &d, svc)
	world, err := parseIsolationCIDRs("10.244.0.0/16", "10.96.0.0/12", "")
	if err != nil {
		t.Fatal(err)
	}
	a.isolation = &networkIsolationController{world: world}

	one, err := a.PlanLegacyNetworkIsolation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	two, err := a.PlanLegacyNetworkIsolation(ctx)
	if err != nil || one.Digest != two.Digest || len(one.Workloads) != 1 || len(one.Services) != 1 || len(one.Networks) != 1 {
		t.Fatalf("unstable or incomplete preview: %+v %+v %v", one, two, err)
	}
	if current, err := a.networkRecords(ctx); err != nil || len(current) != 0 {
		t.Fatalf("preview imported state: %v %v", current, err)
	}
	if err := a.ApplyLegacyNetworkIsolation(ctx, "wrong"); err == nil {
		t.Fatal("unconfirmed plan applied")
	}
	if err := a.ApplyLegacyNetworkIsolation(ctx, one.Digest); err != nil {
		t.Fatal(err)
	}
	next, err := client.AppsV1().Deployments(testNamespace).Get(ctx, "web", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	bound, err := client.CoreV1().Services(testNamespace).Get(ctx, "web", metav1.GetOptions{})
	if err != nil || !serviceBoundToDeployment(bound, next) {
		t.Fatalf("migration did not bind Service: %v", err)
	}
	ports, err := isolationPorts(*next)
	if err != nil || len(ports) != 1 || ports[0].Port.IntVal != 8080 {
		t.Fatalf("migration lost published target port: %v %v", ports, err)
	}
	if err := a.ApplyLegacyNetworkIsolation(ctx, one.Digest); err == nil {
		t.Fatal("stale confirmed plan replayed")
	}
	fresh, err := a.PlanLegacyNetworkIsolation(ctx)
	if err != nil || len(fresh.Workloads) != 0 || len(fresh.Services) != 0 {
		t.Fatalf("migration is not idempotent: %+v %v", fresh, err)
	}
	if err := a.ApplyLegacyNetworkIsolation(ctx, fresh.Digest); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().ConfigMaps(testNamespace).Get(ctx, cm.Name, metav1.GetOptions{}); err != nil {
		t.Fatal("legacy rollback data lost")
	}
}
