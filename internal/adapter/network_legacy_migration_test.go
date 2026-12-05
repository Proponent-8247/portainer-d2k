package adapter

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/portainer/d2k/internal/types"
)

func legacyNetworkFixture(name string) corev1.ConfigMap {
	id := networkIDForName(name, testNamespace)
	return corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: legacyNetworkStateName(id), Namespace: testNamespace,
			Labels: map[string]string{legacyNetworkStateLabel: "true", types.LabelManagedBy: types.LabelManagedByValue},
		},
		Data: map[string]string{"name": name, "id": id, "driver": "overlay", "scope": "swarm", "internal": "true", "attachable": "false", "labels": `{"team":"backend"}`},
	}
}

func TestLegacyNetworkImportPreservesIdentityAndIsIdempotent(t *testing.T) {
	a, client := newTestAdapter(t)
	ctx := context.Background()
	cm := legacyNetworkFixture("backend")
	if _, err := client.CoreV1().ConfigMaps(testNamespace).Create(ctx, &cm, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := a.importLegacyNetworkRecords(ctx); err != nil {
			t.Fatal(err)
		}
	}
	records, err := a.networkRecords(ctx)
	if err != nil || len(records) != 1 {
		t.Fatalf("network records = %v, %v", records, err)
	}
	r := records[0]
	if !r.Internal || r.Attachable || r.summary(testNamespace).ID != cm.Data["id"] || r.Labels["team"] != "backend" {
		t.Fatalf("imported network = %+v", r)
	}
	if _, err := client.CoreV1().ConfigMaps(testNamespace).Get(ctx, cm.Name, metav1.GetOptions{}); err != nil {
		t.Fatalf("original recovery state lost: %v", err)
	}
}

func TestLegacyNetworkImportRefusesCorruptionAndConflicts(t *testing.T) {
	cm := legacyNetworkFixture("backend")
	for _, change := range []func(*corev1.ConfigMap){
		func(c *corev1.ConfigMap) { c.Labels[types.LabelManagedBy] = "other" },
		func(c *corev1.ConfigMap) { c.Data["id"] = "wrong" },
		func(c *corev1.ConfigMap) { delete(c.Data, "internal") },
		func(c *corev1.ConfigMap) { c.Data["driver"] = "macvlan" },
	} {
		bad := cm.DeepCopy()
		change(bad)
		if _, err := planLegacyNetworkImport(nil, []corev1.ConfigMap{*bad}, testNamespace); err == nil {
			t.Fatalf("accepted invalid legacy state: %+v", bad)
		}
	}
	if _, err := planLegacyNetworkImport(map[string]string{networkAnnotation("backend"): `{"name":"backend","driver":"bridge"}`}, []corev1.ConfigMap{cm}, testNamespace); err == nil {
		t.Fatal("overwrote conflicting namespace record")
	}
}
