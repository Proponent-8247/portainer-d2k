package adapter

import (
	"context"
	"fmt"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
)

const (
	isolationLeaseName  = "d2k-network-isolation"
	isolationLeaseTime  = 20 * time.Second
	isolationLeaseRenew = 5 * time.Second
)

func isolationLeaseExpired(l *coordinationv1.Lease, now time.Time) bool {
	return l.Spec.RenewTime == nil || l.Spec.LeaseDurationSeconds == nil || *l.Spec.LeaseDurationSeconds <= 0 ||
		!l.Spec.RenewTime.Add(time.Duration(*l.Spec.LeaseDurationSeconds)*time.Second).After(now)
}

func (a *KubernetesDockerAdapter) acquireIsolationLease(ctx context.Context) error {
	api := a.client.CoordinationV1().Leases(a.namespace)
	id := a.isolation.leaseID
	duration := int32(isolationLeaseTime / time.Second)
	return retry.OnError(retry.DefaultRetry, func(err error) bool {
		return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err)
	}, func() error {
		now := metav1.NewMicroTime(time.Now())
		current, err := api.Get(ctx, isolationLeaseName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			_, err = api.Create(ctx, &coordinationv1.Lease{
				ObjectMeta: metav1.ObjectMeta{Name: isolationLeaseName, Namespace: a.namespace},
				Spec: coordinationv1.LeaseSpec{
					HolderIdentity: &id, LeaseDurationSeconds: &duration, AcquireTime: &now, RenewTime: &now,
				},
			}, metav1.CreateOptions{})
			return err
		}
		if err != nil {
			return err
		}
		if current.Spec.HolderIdentity != nil && *current.Spec.HolderIdentity != "" && !isolationLeaseExpired(current, now.Time) {
			return fmt.Errorf("network isolation already has an active controller")
		}
		next := current.DeepCopy()
		next.Spec.HolderIdentity = &id
		next.Spec.LeaseDurationSeconds = &duration
		next.Spec.AcquireTime, next.Spec.RenewTime = &now, &now
		_, err = api.Update(ctx, next, metav1.UpdateOptions{})
		return err
	})
}

// checkIsolationLease is used at every network-policy/catalog mutation. It
// cannot turn writes to separate Kubernetes objects into a transaction; a
// dedicated namespace must also prevent unrelated writers from adding grants.
func (a *KubernetesDockerAdapter) checkIsolationLease(ctx context.Context) error {
	if a.isolation == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !a.isolation.active.Load() {
		return fmt.Errorf("network isolation controller is not active")
	}
	leaseCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	l, err := a.client.CoordinationV1().Leases(a.namespace).Get(leaseCtx, isolationLeaseName, metav1.GetOptions{})
	if err != nil {
		// Client cancellation is not evidence that leadership was lost.
		if ctx.Err() == nil {
			a.isolation.active.Store(false)
		}
		return err
	}
	if l.Spec.HolderIdentity == nil || *l.Spec.HolderIdentity != a.isolation.leaseID || isolationLeaseExpired(l, time.Now()) {
		a.isolation.active.Store(false)
		return fmt.Errorf("network isolation leadership lost or expired")
	}
	if !a.isolation.active.Load() {
		return fmt.Errorf("network isolation controller stopped during ownership check")
	}
	return nil
}

func (a *KubernetesDockerAdapter) renewIsolationLease(ctx context.Context) error {
	api := a.client.CoordinationV1().Leases(a.namespace)
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if !a.isolation.active.Load() {
			return fmt.Errorf("network isolation controller is not active")
		}
		l, err := api.Get(ctx, isolationLeaseName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if l.Spec.HolderIdentity == nil || *l.Spec.HolderIdentity != a.isolation.leaseID || isolationLeaseExpired(l, time.Now()) {
			return fmt.Errorf("network isolation leadership lost or expired")
		}
		next := l.DeepCopy()
		now := metav1.NewMicroTime(time.Now())
		next.Spec.RenewTime = &now
		_, err = api.Update(ctx, next, metav1.UpdateOptions{})
		return err
	})
}

func (a *KubernetesDockerAdapter) releaseIsolationLease(ctx context.Context) {
	api := a.client.CoordinationV1().Leases(a.namespace)
	l, err := api.Get(ctx, isolationLeaseName, metav1.GetOptions{})
	if err != nil || l.Spec.HolderIdentity == nil || *l.Spec.HolderIdentity != a.isolation.leaseID {
		return
	}
	_ = api.Delete(ctx, l.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &l.UID, ResourceVersion: &l.ResourceVersion}})
}

func (a *KubernetesDockerAdapter) runIsolationLease(ctx context.Context, cancel context.CancelFunc) {
	ticker := time.NewTicker(isolationLeaseRenew)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		renewCtx, done := context.WithTimeout(ctx, 4*time.Second)
		err := a.renewIsolationLease(renewCtx)
		done()
		if err != nil {
			a.isolation.active.Store(false)
			cancel()
			return
		}
	}
}
