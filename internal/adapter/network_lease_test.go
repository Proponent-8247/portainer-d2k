package adapter

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestNetworkIsolationLeaseFencesSecondController(t *testing.T) {
	ctx := context.Background()
	a, client := newTestAdapter(t)
	world, err := parseIsolationCIDRs("10.244.0.0/16", "10.96.0.0/12", "")
	if err != nil {
		t.Fatal(err)
	}
	a.isolation = &networkIsolationController{world: world}
	if err := a.InitializeNetworkIsolation(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.StopNetworkIsolation()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := a.CheckNetworkIsolation(cancelled); err == nil {
		t.Fatal("cancelled request unexpectedly accepted")
	}
	if err := a.CheckNetworkIsolation(ctx); err != nil {
		t.Fatalf("client cancellation stopped controller: %v", err)
	}
	b := NewWithClient(client, testNamespace)
	b.isolation = &networkIsolationController{world: world}
	if err := b.InitializeNetworkIsolation(ctx); err == nil {
		b.StopNetworkIsolation()
		t.Fatal("second controller acquired active Lease")
	}
	l, err := client.CoordinationV1().Leases(testNamespace).Get(ctx, isolationLeaseName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	successor := "replacement"
	l.Spec.HolderIdentity = &successor
	if _, err := client.CoordinationV1().Leases(testNamespace).Update(ctx, l, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := a.CheckNetworkIsolation(ctx); err == nil {
		t.Fatal("API guard accepted stale leadership")
	}
	if _, _, err := a.CreateNetwork(ctx, CreateNetworkOptions{Name: "must-not-write"}); err == nil {
		t.Fatal("stale controller accepted catalog mutation")
	}
	records, err := a.networkRecords(ctx)
	if err != nil || len(records) != 0 {
		t.Fatalf("stale controller mutated records: %v %v", records, err)
	}
	a.StopNetworkIsolation()
	l, err = client.CoordinationV1().Leases(testNamespace).Get(ctx, isolationLeaseName, metav1.GetOptions{})
	if err != nil || l.Spec.HolderIdentity == nil || *l.Spec.HolderIdentity != successor {
		t.Fatalf("old controller removed successor Lease: %v", err)
	}
}
