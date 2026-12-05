//go:build livek8s

package adapter

import (
	"context"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

type leaseReleaseRoundTripper func(*http.Request) (*http.Response, error)

func (f leaseReleaseRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// Force a leadership change after the release GET and before the DELETE
// reaches the real Kubernetes API server. The same Lease object survives,
// but its ResourceVersion changes. Also prove that ordinary release works.
func TestLiveLeaseHandoffPreservesSuccessor(t *testing.T) {
	a, _ := liveSlotTestAdapter(t, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	a.healthLeaseID = "manager-a"
	if err := a.acquireHealthManagerLease(ctx); err != nil {
		t.Fatalf("acquire first Lease: %v", err)
	}
	leases := a.client.CoordinationV1().Leases(a.namespace)
	before, err := leases.Get(ctx, healthManagerLeaseName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("read first Lease: %v", err)
	}

	cfg, err := clientcmd.BuildConfigFromFlags("", os.Getenv("KUBECONFIG"))
	if err != nil {
		t.Fatalf("load independent client config: %v", err)
	}
	path := "/apis/coordination.k8s.io/v1/namespaces/" + a.namespace + "/leases/" + healthManagerLeaseName
	var once sync.Once
	var hookErr error
	interleaved := false
	cfg.WrapTransport = func(base http.RoundTripper) http.RoundTripper {
		return leaseReleaseRoundTripper(func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodDelete && req.URL.Path == path {
				once.Do(func() {
					interleaved = true
					current, err := leases.Get(ctx, healthManagerLeaseName, metav1.GetOptions{})
					if err != nil {
						hookErr = err
						return
					}
					holder := "manager-b"
					now := metav1.NewMicroTime(time.Now())
					current.Spec.HolderIdentity = &holder
					current.Spec.RenewTime = &now
					_, hookErr = leases.Update(ctx, current, metav1.UpdateOptions{})
				})
				if hookErr != nil {
					return nil, hookErr
				}
			}
			return base.RoundTrip(req)
		})
	}
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatalf("create release client: %v", err)
	}
	stale := &KubernetesDockerAdapter{
		client:        client,
		namespace:     a.namespace,
		logger:        a.logger,
		healthLeaseID: a.healthLeaseID,
	}
	stale.releaseHealthManagerLease(ctx)
	if !interleaved || hookErr != nil {
		t.Fatalf("failed to inject real Lease takeover: interleaved=%v err=%v", interleaved, hookErr)
	}
	after, err := leases.Get(ctx, healthManagerLeaseName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("stale manager deleted successor Lease: %v", err)
	}
	if after.UID != before.UID || after.ResourceVersion == before.ResourceVersion ||
		after.Spec.HolderIdentity == nil || *after.Spec.HolderIdentity != "manager-b" {
		t.Fatalf("successor Lease identity was not preserved: %#v", after)
	}

	current := &KubernetesDockerAdapter{
		client:        a.client,
		namespace:     a.namespace,
		logger:        a.logger,
		healthLeaseID: "manager-b",
	}
	current.releaseHealthManagerLease(ctx)
	if _, err := leases.Get(ctx, healthManagerLeaseName, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("legitimate current manager release failed: %v", err)
	}
}
