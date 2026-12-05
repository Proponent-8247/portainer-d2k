package adapter

import (
	"context"
	"encoding/json"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/portainer/d2k/internal/types"
)

func TestNetworkRecordRejectsInvalidState(t *testing.T) {
	for _, value := range []string{"{", "null", `{"name":"other"}`} {
		if _, err := parseNetworkRecords(map[string]string{networkAnnotation("net"): value}); err == nil {
			t.Fatalf("accepted invalid record %q", value)
		}
	}
	if _, err := parseNetworkRecords(map[string]string{"unrelated": "{"}); err != nil {
		t.Fatal(err)
	}
}

func TestNetworkRecordPreservesRequestedOptionsAndReservedLabels(t *testing.T) {
	a, client := newTestAdapter(t)
	ctx := context.Background()
	name := "isolated"
	_, warnings, err := a.CreateNetwork(ctx, CreateNetworkOptions{
		Name: name, Driver: "overlay", Internal: true, Attachable: true,
		Labels: map[string]string{types.LabelManagedBy: "foreign", types.LabelPrefix + "/net-bad": "true", "team": "app"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) == 0 {
		t.Fatal("flat mode must still warn about unimplemented isolation")
	}
	ns, err := client.CoreV1().Namespaces().Get(ctx, testNamespace, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var r networkRecord
	if err := json.Unmarshal([]byte(ns.Annotations[networkAnnotation(name)]), &r); err != nil {
		t.Fatal(err)
	}
	if !r.Internal || !r.Attachable || r.Labels[types.LabelManagedBy] != types.LabelManagedByValue || r.Labels["team"] != "app" || r.Labels[types.LabelPrefix+"/net-bad"] != "" {
		t.Fatalf("record: %+v", r)
	}
	summary := r.summary(testNamespace)
	if summary.Internal || summary.Attachable {
		t.Fatal("flat mode must not claim isolation or attachment restrictions")
	}
}
