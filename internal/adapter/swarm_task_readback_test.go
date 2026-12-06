package adapter

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/portainer/d2k/internal/types"
)

func TestSwarmHealthPendingAndHistoricalTaskReadback(t *testing.T) {
	ctx := context.Background()
	a := newHealthcheckTestAdapter()
	a.swarmHealthController = true
	if err := a.acquireHealthManagerLease(ctx); err != nil {
		t.Fatal(err)
	}
	dep := testSwarmDeployment("web", 3)
	dep.UID = "12345678-1234-1234-1234-123456789abc"
	dep.Spec.Template.Spec.ReadinessGates = []corev1.PodReadinessGate{{ConditionType: corev1.PodConditionType(types.HealthReadinessGate)}}
	if _, err := a.client.AppsV1().Deployments(a.namespace).Create(ctx, &dep, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	state := newSwarmHealthLifecycleState(dep)
	first := state.ensureSlot(1)
	now := time.Now().Add(-time.Minute)
	first.Pending = &swarmHealthReplacementIntent{
		FailedTaskID:      "OLDTASK",
		ReplacementTaskID: "NEWTASK",
		DeleteCommittedAt: now.UnixNano(),
	}
	first.TaskHistory = []swarmHealthTaskRecord{{
		ID: "OLDTASK", ServiceID: serviceSwarmID(dep), Slot: 1,
		State: "failed", Error: "container unhealthy", CreatedAt: now.Format(time.RFC3339Nano), UpdatedAt: now.Format(time.RFC3339Nano),
	}}
	if _, err := a.saveSwarmHealthLifecycleState(ctx, dep, state, nil); err != nil {
		t.Fatal(err)
	}

	tasks, err := a.SwarmListTasks(ctx, serviceSwarmID(dep), "")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, task := range tasks {
		id, ok := task["ID"].(string)
		if !ok || id == "" || seen[id] {
			t.Fatalf("invalid or duplicate task identity: %v", tasks)
		}
		seen[id] = true
		if id == "OLDTASK" && task["DesiredState"] != "shutdown" {
			t.Fatalf("historical task is not shutdown: %v", task)
		}
	}
	if len(tasks) != 4 || !seen["NEWTASK"] || !seen["OLDTASK"] {
		t.Fatalf("expected three desired tasks and one historical task: %v", tasks)
	}
	for _, id := range []string{"OLDTASK", "NEWTASK"} {
		task, err := a.SwarmInspectTask(ctx, id)
		if err != nil || task["ID"] != id {
			t.Fatalf("inspect %q: %v, %v", id, task, err)
		}
	}
}

func TestSwarmSyntheticTasksHaveDistinctIDs(t *testing.T) {
	ctx := context.Background()
	a := newHealthcheckTestAdapter()
	dep := testSwarmDeployment("web", 2)
	dep.UID = "12345678-1234-1234-1234-123456789abc"
	if _, err := a.client.AppsV1().Deployments(a.namespace).Create(ctx, &dep, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	tasks, err := a.SwarmListTasks(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 2 || tasks[0]["ID"] == tasks[1]["ID"] {
		t.Fatalf("synthetic slots must have distinct IDs: %v", tasks)
	}
}
