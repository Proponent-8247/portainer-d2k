package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	dockcontainer "github.com/moby/moby/api/types/container"
	"github.com/rs/zerolog/log"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilexec "k8s.io/client-go/util/exec"

	"github.com/portainer/d2k/internal/types"
)

const (
	healthManagerReconcileInterval = time.Second
	dockerDefaultStartInterval     = 5 * time.Second
	dockerHealthMaxLogEntries      = 5
	dockerHealthMaxOutputBytes     = 4096
	dockerDefaultSwarmRestartDelay = 5 * time.Second
	dockerHealthExecSetupTimeout   = 30 * time.Second
)

type healthCommandExecFunc func(
	ctx context.Context,
	podName string,
	containerName string,
	command []string,
	stdout io.Writer,
	stderr io.Writer,
) error

type healthMonitorRegistration struct {
	cancel      context.CancelFunc
	token       uint64
	podUID      string
	containerID string
}

type healthMonitorOwner struct {
	key         string
	token       uint64
	containerID string
}

type dockerHealthState struct {
	Health       dockcontainer.Health
	StartedAt    time.Time
	UpdatedAt    time.Time
	MonitorKey   string
	MonitorToken uint64
	ContainerID  string
}

type dockerHealthMonitorSpec struct {
	Key                 string
	PodUID              string
	PodName             string
	ContainerName       string
	ContainerID         string
	DeploymentName      string
	StartedAt           time.Time
	Healthcheck         dockcontainer.HealthConfig
	Swarm               bool
	Slot                int
	ActivationNotBefore time.Time
}

type swarmHealthRestartPolicy struct {
	Condition   string        `json:"condition"`
	Delay       time.Duration `json:"delay"`
	MaxAttempts int64         `json:"maxAttempts"`
	Window      time.Duration `json:"window"`
}

func defaultSwarmHealthRestartPolicy() swarmHealthRestartPolicy {
	return swarmHealthRestartPolicy{
		Condition: "any",
		Delay:     dockerDefaultSwarmRestartDelay,
	}
}

func decodeSwarmHealthRestartPolicyStrict(raw string) (swarmHealthRestartPolicy, error) {
	policy := defaultSwarmHealthRestartPolicy()
	if raw == "" {
		return policy, nil
	}
	if err := json.Unmarshal([]byte(raw), &policy); err != nil {
		return swarmHealthRestartPolicy{}, fmt.Errorf("%w: invalid Swarm restart policy: %v", errCorruptSwarmHealthState, err)
	}
	switch policy.Condition {
	case "", "any":
		policy.Condition = "any"
	case "on-failure", "none":
	default:
		return swarmHealthRestartPolicy{}, fmt.Errorf("%w: invalid Swarm restart condition %q", errCorruptSwarmHealthState, policy.Condition)
	}
	if policy.Delay < 0 || policy.MaxAttempts < 0 || policy.Window < 0 {
		return swarmHealthRestartPolicy{}, fmt.Errorf("%w: invalid negative Swarm restart-policy value", errCorruptSwarmHealthState)
	}
	return policy, nil
}

func decodeSwarmHealthRestartPolicy(raw string) swarmHealthRestartPolicy {
	policy, err := decodeSwarmHealthRestartPolicyStrict(raw)
	if err != nil {
		return swarmHealthRestartPolicy{Condition: "none"}
	}
	return policy
}

// StartHealthManager starts d2k's Docker-compatible health monitor. Health
// management is single-active per namespace; a Kubernetes Lease prevents
// multiple d2k processes from running duplicate probes/replacements.
func (a *KubernetesDockerAdapter) StartHealthManager(parent context.Context) error {
	a.healthLifecycleMu.Lock()
	defer a.healthLifecycleMu.Unlock()
	a.healthMu.Lock()
	if a.healthCancel != nil {
		a.healthMu.Unlock()
		return nil
	}
	a.healthMu.Unlock()

	// A new start gets a new fencing identity, even on the same adapter.
	a.healthLeaseID = newHealthManagerIdentity()
	leaseCtx, cancelLease := context.WithTimeout(parent, 5*time.Second)
	defer cancelLease()
	if err := a.acquireHealthManagerLease(leaseCtx); err != nil {
		return err
	}

	a.healthMu.Lock()
	ctx, cancel := context.WithCancel(parent)
	a.healthCancel = cancel
	if a.healthStates == nil {
		a.healthStates = map[string]*dockerHealthState{}
	}
	if a.healthMonitors == nil {
		a.healthMonitors = map[string]*healthMonitorRegistration{}
	}
	if a.healthCurrent == nil {
		a.healthCurrent = map[string]healthMonitorOwner{}
	}
	a.healthMu.Unlock()

	a.healthLoopDone = make(chan struct{})
	a.healthLeaseDone = make(chan struct{})
	go func() {
		defer close(a.healthLeaseDone)
		a.runHealthManagerLease(ctx, cancel)
	}()
	go func() {
		defer close(a.healthLoopDone)
		a.runHealthManager(ctx)
	}()
	return nil
}

func (a *KubernetesDockerAdapter) StopHealthManager() {
	a.healthLifecycleMu.Lock()
	defer a.healthLifecycleMu.Unlock()
	a.healthMu.Lock()
	cancel := a.healthCancel
	a.healthMu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-a.healthLoopDone
	<-a.healthLeaseDone
	a.healthWorkers.Wait()
	a.healthMu.Lock()
	a.healthCancel = nil
	a.healthStates = nil
	a.healthMonitors = nil
	a.healthCurrent = nil
	a.healthMu.Unlock()
	ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	a.releaseHealthManagerLease(ctx)
}

func (a *KubernetesDockerAdapter) runHealthManager(ctx context.Context) {
	ticker := time.NewTicker(healthManagerReconcileInterval)
	defer ticker.Stop()

	for {
		if err := a.reconcileSwarmHealthLifecycle(ctx); err != nil {
			log.Warn().Err(err).Msg("Swarm health lifecycle reconciliation failed")
		}
		if err := a.reconcileHealthMonitors(ctx); err != nil {
			log.Warn().Err(err).Msg("health monitor reconciliation failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *KubernetesDockerAdapter) reconcileHealthMonitors(ctx context.Context) error {
	deployments, err := a.client.AppsV1().Deployments(a.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: types.LabelManagedBy + "=" + types.LabelManagedByValue,
	})
	if err != nil {
		return fmt.Errorf("unable to list healthchecked deployments: %w", err)
	}

	desiredMonitors := map[string]struct{}{}
	desiredPods := map[string]struct{}{}

	for _, deployment := range deployments.Items {
		if deployment.Labels[types.LabelSwarmManagedBy] != types.LabelSwarmManagedByValue || !swarmHealthGateEnabled(deployment.Spec.Template.Spec) {
			continue
		}
		hc, err := readDockerHealthConfig(&deployment)
		if err != nil || !healthcheckEnabled(hc) {
			continue
		}
		if deployment.Spec.Replicas != nil && *deployment.Spec.Replicas == 0 {
			continue
		}

		workloadName := deployment.Name
		pods, err := a.ownedSwarmPods(ctx, deployment)
		if err != nil {
			return fmt.Errorf("unable to list pods for healthchecked deployment %q: %w", deployment.Name, err)
		}

		var lifecycle *swarmHealthLifecycleState
		isSwarm := deployment.Labels[types.LabelSwarmManagedBy] == types.LabelSwarmManagedByValue
		if isSwarm {
			if _, policyErr := decodeSwarmHealthRestartPolicyStrict(deployment.Annotations[types.AnnotationSwarmRestartPolicy]); policyErr != nil {
				for _, pod := range pods.Items {
					if pod.Status.Phase == corev1.PodRunning {
						_ = a.setPodHealthConditionForUID(ctx, pod.Name, string(pod.UID), corev1.ConditionFalse, "HealthMetadataInvalid", policyErr.Error())
					}
				}
				continue
			}
			var lifecycleErr error
			lifecycle, _, lifecycleErr = a.loadSwarmHealthLifecycleState(ctx, deployment)
			if lifecycleErr != nil {
				for _, pod := range pods.Items {
					if pod.Status.Phase == corev1.PodRunning {
						_ = a.setPodHealthConditionForUID(ctx, pod.Name, string(pod.UID), corev1.ConditionFalse, "HealthStateInvalid", lifecycleErr.Error())
					}
				}
				continue
			}
		}

		for _, pod := range pods.Items {
			if pod.Status.Phase != corev1.PodRunning {
				continue
			}
			status, ok := containerStatusByName(pod, workloadName)
			if !ok || status.State.Running == nil || status.ContainerID == "" {
				continue
			}

			slotNumber := 0
			activationNotBefore := time.Time{}
			if isSwarm {
				slotNumber = parseSwarmSlotLabel(pod)
				if slotNumber <= 0 {
					// Slot assignment is the durable identity boundary for Swarm
					// health management. Do not start an unfenced task monitor.
					continue
				}
				if lifecycle != nil {
					if slot := lifecycle.Slots[slotKey(slotNumber)]; slot != nil && slot.ActivationNotBefore > 0 {
						activationNotBefore = time.Unix(0, slot.ActivationNotBefore)
					}
				}
			}

			key := string(pod.UID) + "/" + status.ContainerID
			desiredMonitors[key] = struct{}{}
			desiredPods[string(pod.UID)] = struct{}{}

			hcCopy := *hc
			hcCopy.Test = append([]string{}, hc.Test...)
			spec := dockerHealthMonitorSpec{
				Key:                 key,
				PodUID:              string(pod.UID),
				PodName:             pod.Name,
				ContainerName:       workloadName,
				ContainerID:         status.ContainerID,
				DeploymentName:      deployment.Name,
				StartedAt:           status.State.Running.StartedAt.Time,
				Healthcheck:         hcCopy,
				Swarm:               isSwarm,
				Slot:                slotNumber,
				ActivationNotBefore: activationNotBefore,
			}
			a.ensureHealthMonitor(ctx, spec)
		}
	}

	a.healthMu.Lock()
	for key, registration := range a.healthMonitors {
		if _, keep := desiredMonitors[key]; keep {
			continue
		}
		if registration != nil && registration.cancel != nil {
			registration.cancel()
		}
		// Ownership-aware deferred teardown removes the registration. Keeping it
		// here prevents a transient desired-set gap from launching an overlapping
		// monitor before the cancelled goroutine has actually exited.
	}
	for podUID := range a.healthStates {
		if _, keep := desiredPods[podUID]; keep {
			continue
		}
		if owner, ok := a.healthCurrent[podUID]; !ok || a.healthMonitors[owner.key] == nil {
			delete(a.healthStates, podUID)
			delete(a.healthCurrent, podUID)
		}
	}
	a.healthMu.Unlock()

	return nil
}

func (a *KubernetesDockerAdapter) ensureHealthMonitor(parent context.Context, spec dockerHealthMonitorSpec) {
	a.healthMu.Lock()
	if _, exists := a.healthMonitors[spec.Key]; exists {
		a.healthMu.Unlock()
		return
	}

	a.healthNextToken++
	token := a.healthNextToken
	if previous, ok := a.healthCurrent[spec.PodUID]; ok && previous.key != spec.Key {
		if registration := a.healthMonitors[previous.key]; registration != nil && registration.cancel != nil {
			registration.cancel()
		}
	}

	ctx, cancel := context.WithCancel(parent)
	a.healthMonitors[spec.Key] = &healthMonitorRegistration{
		cancel:      cancel,
		token:       token,
		podUID:      spec.PodUID,
		containerID: spec.ContainerID,
	}
	a.healthCurrent[spec.PodUID] = healthMonitorOwner{
		key:         spec.Key,
		token:       token,
		containerID: spec.ContainerID,
	}

	state := &dockerHealthState{
		Health: dockcontainer.Health{
			Status:        dockcontainer.Starting,
			FailingStreak: 0,
			Log:           []*dockcontainer.HealthcheckResult{},
		},
		StartedAt:    spec.StartedAt,
		UpdatedAt:    time.Now(),
		MonitorKey:   spec.Key,
		MonitorToken: token,
		ContainerID:  spec.ContainerID,
	}
	a.healthStates[spec.PodUID] = cloneDockerHealthState(state)
	a.healthMu.Unlock()

	a.healthWorkers.Add(1)
	go func() {
		defer a.healthWorkers.Done()
		defer a.releaseHealthMonitorRegistration(spec.Key, spec.PodUID, token)
		a.monitorDockerHealth(ctx, spec, token, state)
	}()
}

func (a *KubernetesDockerAdapter) releaseHealthMonitorRegistration(key, podUID string, token uint64) {
	a.healthMu.Lock()
	defer a.healthMu.Unlock()
	if current := a.healthMonitors[key]; current != nil && current.token == token {
		delete(a.healthMonitors, key)
	}
	if owner, ok := a.healthCurrent[podUID]; ok && owner.key == key && owner.token == token {
		delete(a.healthCurrent, podUID)
	}
}

func (a *KubernetesDockerAdapter) monitorOwns(spec dockerHealthMonitorSpec, token uint64) bool {
	a.healthMu.RLock()
	defer a.healthMu.RUnlock()
	registration := a.healthMonitors[spec.Key]
	owner, ok := a.healthCurrent[spec.PodUID]
	return registration != nil &&
		registration.token == token &&
		registration.containerID == spec.ContainerID &&
		ok &&
		owner.key == spec.Key &&
		owner.token == token &&
		owner.containerID == spec.ContainerID
}

func (a *KubernetesDockerAdapter) monitorDockerHealth(
	ctx context.Context,
	spec dockerHealthMonitorSpec,
	token uint64,
	state *dockerHealthState,
) {
	if spec.Swarm {
		_ = a.setPodHealthConditionForMonitor(ctx, spec, token, corev1.ConditionFalse, "HealthStarting", "Docker healthcheck is starting")
	}

	for {
		wait := nextDockerHealthInterval(&spec.Healthcheck, state.Health.Status, spec.StartedAt, time.Now())
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}

		if err := a.verifyHealthMonitorRuntime(ctx, spec, token); err != nil {
			return
		}
		result := a.runDockerHealthCommand(ctx, spec)
		if ctx.Err() != nil || !a.monitorOwns(spec, token) {
			return
		}

		applyDockerHealthResult(state, &spec.Healthcheck, result)
		if !a.storeDockerHealthState(spec, token, state) {
			return
		}

		if spec.Swarm {
			switch state.Health.Status {
			case dockcontainer.Healthy:
				if !spec.ActivationNotBefore.IsZero() && time.Now().Before(spec.ActivationNotBefore) {
					_ = a.setPodHealthConditionForMonitor(ctx, spec, token, corev1.ConditionFalse, "RestartDelay", "Swarm restart delay has not elapsed")
				} else {
					_ = a.setPodHealthConditionForMonitor(ctx, spec, token, corev1.ConditionTrue, "HealthHealthy", "Docker healthcheck is healthy")
				}
			case dockcontainer.Unhealthy:
				_ = a.setPodHealthConditionForMonitor(ctx, spec, token, corev1.ConditionFalse, "HealthUnhealthy", "Docker healthcheck is unhealthy")
				// Replacement is owned by the durable lifecycle reconciler. Stop
				// probing this failed task but keep its final health state until
				// the Pod disappears or this monitor is cancelled.
				<-ctx.Done()
				return
			default:
				_ = a.setPodHealthConditionForMonitor(ctx, spec, token, corev1.ConditionFalse, "HealthStarting", "Docker healthcheck is starting")
			}
		}
	}
}

func nextDockerHealthInterval(hc *dockcontainer.HealthConfig, status dockcontainer.HealthStatus, startedAt, now time.Time) time.Duration {
	interval := hc.Interval
	if interval == 0 {
		interval = defaultHealthInterval
	}
	startPeriod := hc.StartPeriod
	if startPeriod <= 0 || now.Sub(startedAt) >= startPeriod || status != dockcontainer.Starting {
		return interval
	}
	startInterval := hc.StartInterval
	if startInterval == 0 {
		startInterval = dockerDefaultStartInterval
	}
	// Moby chooses the start interval at the end of the preceding probe and
	// does not clamp the timer to the exact start-period boundary.
	return startInterval
}

func applyDockerHealthResult(state *dockerHealthState, hc *dockcontainer.HealthConfig, result *dockcontainer.HealthcheckResult) {
	if len(state.Health.Log) >= dockerHealthMaxLogEntries {
		copy(state.Health.Log, state.Health.Log[len(state.Health.Log)+1-dockerHealthMaxLogEntries:])
		state.Health.Log = state.Health.Log[:dockerHealthMaxLogEntries-1]
	}
	state.Health.Log = append(state.Health.Log, result)

	if result.ExitCode == 0 {
		state.Health.FailingStreak = 0
		state.Health.Status = dockcontainer.Healthy
		state.UpdatedAt = result.End
		return
	}

	increment := true
	if state.Health.Status == dockcontainer.Starting && hc.StartPeriod > 0 {
		if result.Start.Sub(state.StartedAt) < hc.StartPeriod {
			increment = false
		}
	}
	if increment {
		state.Health.FailingStreak++
		retries := hc.Retries
		if retries <= 0 {
			retries = defaultHealthRetries
		}
		if state.Health.FailingStreak >= retries {
			state.Health.Status = dockcontainer.Unhealthy
		}
	}
	state.UpdatedAt = result.End
}

func (a *KubernetesDockerAdapter) runDockerHealthCommand(ctx context.Context, spec dockerHealthMonitorSpec) *dockcontainer.HealthcheckResult {
	return a.runDockerHealthCommandWithSetupBudget(ctx, spec, dockerHealthExecSetupTimeout)
}

func (a *KubernetesDockerAdapter) runDockerHealthCommandWithSetupBudget(
	ctx context.Context,
	spec dockerHealthMonitorSpec,
	setupBudget time.Duration,
) *dockcontainer.HealthcheckResult {
	start := time.Now()
	result := &dockcontainer.HealthcheckResult{Start: start}

	command, disabled, _, err := dockerHealthCommand(spec.Healthcheck.Test)
	if err != nil || disabled || len(command) == 0 {
		result.End = time.Now()
		result.ExitCode = -1
		if err != nil {
			result.Output = err.Error()
		} else {
			result.Output = "healthcheck command is unavailable"
		}
		return result
	}

	probeTimeout := spec.Healthcheck.Timeout
	if probeTimeout == 0 {
		probeTimeout = defaultHealthTimeout
	}

	// Kubernetes remote exec does not expose Moby's process-start notification.
	// Give exec establishment its own 30s budget before the configured command
	// timeout. This avoids charging normal API/kubelet setup latency entirely
	// against Docker's probe timeout, while remaining bounded if setup wedges.
	totalBudget := setupBudget + probeTimeout
	probeCtx, cancel := context.WithTimeout(ctx, totalBudget)
	defer cancel()

	output := &healthOutputBuffer{limit: dockerHealthMaxOutputBytes}
	if a.healthExec != nil {
		err = a.healthExec(probeCtx, spec.PodName, spec.ContainerName, command, output, output)
	} else {
		err = a.execInPod(probeCtx, spec.PodName, spec.ContainerName, command, nil, output, output, false)
	}
	result.End = time.Now()
	result.Output = output.String()

	if err == nil {
		result.ExitCode = 0
		return result
	}

	if errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
		result.ExitCode = -1
		if result.Output != "" {
			result.Output = fmt.Sprintf("Health check exceeded timeout (%v): %s", probeTimeout, result.Output)
		} else {
			result.Output = fmt.Sprintf("Health check exceeded timeout (%v)", probeTimeout)
		}
		return result
	}

	result.ExitCode = -1
	var exitErr utilexec.ExitError
	if errors.As(err, &exitErr) {
		result.ExitCode = exitErr.ExitStatus()
	}
	if result.Output == "" {
		result.Output = err.Error()
	}
	return result
}

type healthOutputBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *healthOutputBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit > b.buf.Len() {
		remaining := b.limit - b.buf.Len()
		keep := len(p)
		if keep > remaining {
			keep = remaining
		}
		if keep > 0 {
			_, _ = b.buf.Write(p[:keep])
		}
		if keep < len(p) {
			b.truncated = true
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	return len(p), nil
}

func (b *healthOutputBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.buf.String()
	if b.truncated {
		out += "..."
	}
	return out
}

func (a *KubernetesDockerAdapter) storeDockerHealthState(
	spec dockerHealthMonitorSpec,
	token uint64,
	state *dockerHealthState,
) bool {
	a.healthMu.Lock()
	defer a.healthMu.Unlock()
	registration := a.healthMonitors[spec.Key]
	owner, ok := a.healthCurrent[spec.PodUID]
	if registration == nil || registration.token != token ||
		!ok || owner.key != spec.Key || owner.token != token || owner.containerID != spec.ContainerID {
		return false
	}
	if a.healthStates == nil {
		a.healthStates = map[string]*dockerHealthState{}
	}
	a.healthStates[spec.PodUID] = cloneDockerHealthState(state)
	return true
}

func (a *KubernetesDockerAdapter) healthStateForPod(pod corev1.Pod) *dockcontainer.Health {
	target := swarmTargetContainerName(pod)
	if target == "" {
		return nil
	}
	status, ok := containerStatusByName(pod, target)
	if !ok || status.ContainerID == "" {
		return nil
	}

	a.healthMu.RLock()
	state := a.healthStates[string(pod.UID)]
	cloned := cloneDockerHealthState(state)
	a.healthMu.RUnlock()
	if cloned == nil || cloned.ContainerID != status.ContainerID {
		return nil
	}
	return &cloned.Health
}

func cloneDockerHealthState(state *dockerHealthState) *dockerHealthState {
	if state == nil {
		return nil
	}
	copyState := *state
	copyState.Health.Log = make([]*dockcontainer.HealthcheckResult, 0, len(state.Health.Log))
	for _, entry := range state.Health.Log {
		if entry == nil {
			copyState.Health.Log = append(copyState.Health.Log, nil)
			continue
		}
		entryCopy := *entry
		copyState.Health.Log = append(copyState.Health.Log, &entryCopy)
	}
	return &copyState
}

func containerStatusByName(pod corev1.Pod, name string) (*corev1.ContainerStatus, bool) {
	for i := range pod.Status.ContainerStatuses {
		if pod.Status.ContainerStatuses[i].Name == name {
			return &pod.Status.ContainerStatuses[i], true
		}
	}
	return nil, false
}

func podHealthConditionReady(pod corev1.Pod) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodConditionType(types.HealthReadinessGate) {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

func (a *KubernetesDockerAdapter) verifyHealthMonitorRuntime(ctx context.Context, spec dockerHealthMonitorSpec, token uint64) error {
	if err := a.checkHealthLease(ctx); err != nil {
		return err
	}
	pod, err := a.client.CoreV1().Pods(a.namespace).Get(ctx, spec.PodName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	return a.validateHealthMonitorPod(pod, spec, token)
}

func (a *KubernetesDockerAdapter) validateHealthMonitorPod(pod *corev1.Pod, spec dockerHealthMonitorSpec, token uint64) error {
	if !a.monitorOwns(spec, token) || string(pod.UID) != spec.PodUID || pod.DeletionTimestamp != nil {
		return context.Canceled
	}
	cs, ok := containerStatusByName(*pod, spec.ContainerName)
	if !ok || cs.ContainerID != spec.ContainerID || cs.State.Running == nil {
		return context.Canceled
	}
	return nil
}

func (a *KubernetesDockerAdapter) setPodHealthConditionForMonitor(
	ctx context.Context,
	spec dockerHealthMonitorSpec,
	token uint64,
	status corev1.ConditionStatus,
	reason string,
	message string,
) error {
	return a.updatePodHealthCondition(ctx, spec.PodName, spec.PodUID, status, reason, message, func(pod *corev1.Pod) error {
		return a.validateHealthMonitorPod(pod, spec, token)
	})
}

func (a *KubernetesDockerAdapter) setPodHealthCondition(
	ctx context.Context,
	podName string,
	status corev1.ConditionStatus,
	reason string,
	message string,
) error {
	return a.setPodHealthConditionForUID(ctx, podName, "", status, reason, message)
}

// setPodHealthConditionForUID fences Pod status mutation against name reuse.
// UpdateStatus carries the fetched ResourceVersion, so an intervening
// replacement returns a conflict; retries re-check the expected UID.
func (a *KubernetesDockerAdapter) setPodHealthConditionForUID(
	ctx context.Context,
	podName, expectedUID string,
	status corev1.ConditionStatus,
	reason string,
	message string,
) error {
	return a.updatePodHealthCondition(ctx, podName, expectedUID, status, reason, message, nil)
}

// updatePodHealthCondition repeats identity and leadership checks on every
// resourceVersion conflict. A prior successful GET is not a mutation fence.
func (a *KubernetesDockerAdapter) updatePodHealthCondition(
	ctx context.Context,
	podName, expectedUID string,
	status corev1.ConditionStatus,
	reason, message string,
	validate func(*corev1.Pod) error,
) error {
	for attempt := 0; attempt < 5; attempt++ {
		if err := a.checkHealthLease(ctx); err != nil {
			return err
		}
		pod, err := a.client.CoreV1().Pods(a.namespace).Get(ctx, podName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if expectedUID != "" && string(pod.UID) != expectedUID {
			return fmt.Errorf("health readiness update rejected for Pod %q: expected UID %q, got %q", podName, expectedUID, pod.UID)
		}

		if validate != nil {
			if err := validate(pod); err != nil {
				return err
			}
		}
		now := metav1.Now()
		found := false
		changed := false
		for i := range pod.Status.Conditions {
			condition := &pod.Status.Conditions[i]
			if condition.Type != corev1.PodConditionType(types.HealthReadinessGate) {
				continue
			}
			found = true
			if condition.Status != status || condition.Reason != reason || condition.Message != message {
				if condition.Status != status {
					condition.LastTransitionTime = now
				}
				condition.Status = status
				condition.Reason = reason
				condition.Message = message
				condition.LastProbeTime = now
				changed = true
			}
			break
		}
		if !found {
			pod.Status.Conditions = append(pod.Status.Conditions, corev1.PodCondition{
				Type:               corev1.PodConditionType(types.HealthReadinessGate),
				Status:             status,
				LastProbeTime:      now,
				LastTransitionTime: now,
				Reason:             reason,
				Message:            message,
			})
			changed = true
		}
		if !changed {
			return nil
		}

		if err := a.checkHealthLease(ctx); err != nil {
			return err
		}
		if validate != nil {
			if err := validate(pod); err != nil {
				return err
			}
		}
		if _, err := a.client.CoreV1().Pods(a.namespace).UpdateStatus(ctx, pod, metav1.UpdateOptions{}); err != nil {
			if apierrors.IsConflict(err) {
				continue
			}
			return err
		}
		return nil
	}
	return fmt.Errorf("unable to update health readiness condition for pod %q after conflicts", podName)
}

func deploymentHealthEnabled(deployment appsv1.Deployment) bool {
	hc, err := readDockerHealthConfig(&deployment)
	return err == nil && healthcheckEnabled(hc)
}

// HealthManagerDone closes when the controller loop exits, including lease loss.
func (a *KubernetesDockerAdapter) HealthManagerDone() <-chan struct{} {
	a.healthLifecycleMu.Lock()
	defer a.healthLifecycleMu.Unlock()
	return a.healthLoopDone
}

// setPodHealthConditionForRuntime is the reconciler counterpart to the monitor
// token check: a different target container in the same Pod is a new runtime.
func (a *KubernetesDockerAdapter) setPodHealthConditionForRuntime(ctx context.Context, pod corev1.Pod, containerName, expectedID string, status corev1.ConditionStatus, reason, message string) error {
	return a.updatePodHealthCondition(ctx, pod.Name, string(pod.UID), status, reason, message, func(current *corev1.Pod) error {
		cs, ok := containerStatusByName(*current, containerName)
		if current.DeletionTimestamp != nil || !ok || expectedID == "" || cs.ContainerID != expectedID || cs.State.Running == nil {
			return context.Canceled
		}
		return nil
	})
}
