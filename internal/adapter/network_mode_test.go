package adapter

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestIsolationModeCannotSilentlyFallBackToFlat(t *testing.T) {
	ctx := context.Background()
	a, client := newTestAdapter(t)
	if err := a.ValidateNetworkIsolationMode(ctx); err != nil {
		t.Fatal(err)
	}
	world, err := parseIsolationCIDRs("10.244.0.0/16", "10.96.0.0/12", "")
	if err != nil {
		t.Fatal(err)
	}
	a.isolation = &networkIsolationController{world: world}
	if err := a.InitializeNetworkIsolation(ctx); err != nil {
		t.Fatal(err)
	}
	a.StopNetworkIsolation()
	flat := NewWithClient(client, testNamespace)
	if err := flat.ValidateNetworkIsolationMode(ctx); err == nil {
		t.Fatal("empty isolated namespace silently fell back to flat mode")
	}
	records, err := flat.networkRecords(ctx)
	if err != nil || len(records) != 0 {
		t.Fatalf("mode marker parsed as network record: %v %v", records, err)
	}
}

func TestIsolationModeRejectsUnrecognizedMarker(t *testing.T) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNamespace, Annotations: map[string]string{isolationModeAnnotation: "unknown"}}}
	a, _ := newTestAdapter(t, ns)
	if err := a.ValidateNetworkIsolationMode(context.Background()); err == nil {
		t.Fatal("unknown persisted isolation mode accepted")
	}
	if _, err := parseNetworkRecords(ns.Annotations); err == nil {
		t.Fatal("unknown isolation mode silently skipped")
	}
}
