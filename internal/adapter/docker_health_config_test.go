package adapter

import (
	"context"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/portainer/d2k/internal/errdefs"
	"github.com/portainer/d2k/internal/types"
)

func TestDockerHealthConfigPreservesNativeAndOriginalSettings(t *testing.T) {
	a, client := newTestAdapter(t)
	ctx := context.Background()
	h := &container.HealthConfig{Test: []string{"CMD", "/bin/sh", "-c", "true"}, Interval: 1500 * time.Millisecond, Timeout: 2 * time.Second, Retries: 2, StartInterval: 500 * time.Millisecond}
	if _, _, err := a.CreateContainer(ctx, RunOptions{Name: "health", Image: "busybox", DockerHealthcheck: h}); err != nil {
		t.Fatal(err)
	}
	d, err := client.AppsV1().Deployments(testNamespace).Get(ctx, "health", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p := d.Spec.Template.Spec.Containers[0]
	if p.ReadinessProbe == nil || p.LivenessProbe != nil {
		t.Fatal("standalone health must be native readiness, not liveness")
	}
	got := deploymentHealthConfig(*d)
	if !reflect.DeepEqual(got, h) {
		t.Fatalf("health config = %+v, want %+v", got, h)
	}
}

func TestDockerHealthRejectsInvalidBeforeCreate(t *testing.T) {
	a, client := newTestAdapter(t)
	ctx := context.Background()
	for _, h := range []*container.HealthConfig{
		{Test: []string{"CMD"}, Interval: time.Second},
		{Test: []string{"CMD", "true"}, Retries: -1},
		{Test: []string{"CMD", "true"}, StartPeriod: -time.Second},
		{Test: []string{"CMD", "true"}, Interval: time.Duration(int64(math.MaxInt32)+1) * time.Second},
	} {
		if _, _, err := a.CreateContainer(ctx, RunOptions{Name: "bad", Image: "busybox", DockerHealthcheck: h}); !errdefs.IsInvalidParameter(err) {
			t.Fatalf("create accepted invalid health config: %v", err)
		}
	}
	deps, err := client.AppsV1().Deployments(testNamespace).List(ctx, metav1.ListOptions{})
	if err != nil || len(deps.Items) != 0 {
		t.Fatalf("invalid health created workloads: %v, %v", deps, err)
	}
}

func TestDockerHealthRejectsMalformedStoredConfig(t *testing.T) {
	for _, raw := range []string{"{", "null", `{"Retries":-1}`} {
		d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{types.AnnotationHealthcheck: raw}}}
		if err := validateStoredDockerHealth(d); err == nil {
			t.Fatalf("accepted malformed health config %q", raw)
		}
	}
}
