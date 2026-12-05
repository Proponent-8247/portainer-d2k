package adapter

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/portainer/d2k/internal/types"
)

func isolationDeployment(name, token, networks string) appsv1.Deployment {
	labels := map[string]string{types.LabelManagedBy: types.LabelManagedByValue, isolationMemberLabel: token}
	return appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace, Labels: labels, Annotations: map[string]string{types.AnnotationNetworks: networks}},
		Spec:       appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}}},
	}
}

func TestIsolationPolicyUsesStableIdentityAndInternalBoundary(t *testing.T) {
	world, err := parseIsolationCIDRs("10.244.0.0/16", "10.96.0.0/12", "192.168.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	records := []networkRecord{{Name: "private", Internal: true}, {Name: "public"}}
	a := isolationDeployment("a", "a-unique", `["private"]`)
	b := isolationDeployment("b", "b-unique", `["private","public"]`)
	c := isolationDeployment("c", "c-unique", `[]`)
	policies, err := compileIsolationPolicies(testNamespace, records, []appsv1.Deployment{a, b, c}, world)
	if err != nil {
		t.Fatal(err)
	}
	if len(policies) != 3 {
		t.Fatalf("policies = %v, want default deny and two membership policies", policies)
	}
	private := policies[isolationNetworkPolicyName(testNamespace, "private")]
	if len(private.Spec.Egress) != 2 {
		t.Fatal("internal network permits external traffic")
	}
	tokens := private.Spec.PodSelector.MatchExpressions[0].Values
	if len(tokens) != 2 || tokens[0] != "a-unique" || tokens[1] != "b-unique" {
		t.Fatalf("private selector: %v", tokens)
	}
	public := policies[isolationNetworkPolicyName(testNamespace, "public")]
	if len(public.Spec.Egress) != 3 || public.Spec.Egress[2].To[0].IPBlock == nil {
		t.Fatal("normal network lacks configured external egress")
	}
	b.Annotations[types.AnnotationNetworks] = `["public"]`
	after, err := compileIsolationPolicies(testNamespace, records, []appsv1.Deployment{a, b, c}, world)
	if err != nil {
		t.Fatal(err)
	}
	if got := after[isolationNetworkPolicyName(testNamespace, "private")].Spec.PodSelector.MatchExpressions[0].Values; len(got) != 1 || got[0] != "a-unique" {
		t.Fatalf("disconnect did not revoke old membership: %v", got)
	}
}

func TestIsolationPolicyRejectsUnsafeState(t *testing.T) {
	world, _ := parseIsolationCIDRs("10.244.0.0/16", "10.96.0.0/12", "")
	a := isolationDeployment("a", "same-token", `["bridge"]`)
	for _, b := range []appsv1.Deployment{
		isolationDeployment("b", "same-token", `["bridge"]`),
		isolationDeployment("b", "new-token", `null`),
		isolationDeployment("b", "new-token", `["missing"]`),
		isolationDeployment("b", "new-token", `["none","bridge"]`),
	} {
		if _, err := compileIsolationPolicies(testNamespace, nil, []appsv1.Deployment{a, b}, world); err == nil {
			t.Fatalf("accepted invalid membership: %+v", b)
		}
	}
	for _, pair := range [][2]string{{"", "10.96.0.0/12"}, {"0.0.0.0/0", "10.96.0.0/12"}, {"10.244.0.0/16", "fd00::/108"}} {
		if _, err := parseIsolationCIDRs(pair[0], pair[1], ""); err == nil {
			t.Fatalf("accepted unsafe CIDRs: %v", pair)
		}
	}
}
