package adapter

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/moby/moby/api/types/container"
	appsv1 "k8s.io/api/apps/v1"

	"github.com/portainer/d2k/internal/errdefs"
	"github.com/portainer/d2k/internal/types"
)

// validateDockerHealthConfig ports the former Docker monitor's input checks
// without imposing a custom controller on native standalone probes.
func validateDockerHealthConfig(h *container.HealthConfig) error {
	if h == nil {
		return nil
	}
	for _, field := range []struct {
		name  string
		value time.Duration
	}{
		{"Interval", h.Interval},
		{"Timeout", h.Timeout},
		{"StartPeriod", h.StartPeriod},
		{"StartInterval", h.StartInterval},
	} {
		if field.value != 0 && field.value < time.Millisecond {
			return errdefs.InvalidParameter(fmt.Errorf("healthcheck %s must be at least 1ms", field.name))
		}
		if field.value/time.Second > math.MaxInt32 {
			return errdefs.InvalidParameter(fmt.Errorf("healthcheck %s exceeds Kubernetes probe range", field.name))
		}
	}
	if h.Retries < 0 || int64(h.Retries) > math.MaxInt32 {
		return errdefs.InvalidParameter(fmt.Errorf("healthcheck Retries outside Kubernetes probe range"))
	}
	if len(h.Test) == 0 {
		return nil // image-inherited health remains a documented limitation
	}
	switch h.Test[0] {
	case "NONE":
		if len(h.Test) == 1 {
			return nil
		}
	case "CMD":
		if len(h.Test) > 1 && h.Test[1] != "" {
			return nil
		}
	case "CMD-SHELL":
		if len(h.Test) == 2 && h.Test[1] != "" {
			return nil
		}
	}
	return errdefs.InvalidParameter(fmt.Errorf("invalid healthcheck: expected NONE, CMD or CMD-SHELL with a command"))
}

func storeDockerHealthConfig(annotations map[string]string, h *container.HealthConfig) error {
	if h == nil {
		delete(annotations, types.AnnotationHealthcheck)
		return nil
	}
	if err := validateDockerHealthConfig(h); err != nil {
		return err
	}
	raw, err := json.Marshal(h)
	if err != nil {
		return err
	}
	total := len(types.AnnotationHealthcheck) + len(raw)
	for k, v := range annotations {
		if k != types.AnnotationHealthcheck {
			total += len(k) + len(v)
		}
	}
	if total > 256*1024 {
		return errdefs.InvalidParameter(fmt.Errorf("docker health configuration exceeds Kubernetes annotation size limit"))
	}
	annotations[types.AnnotationHealthcheck] = string(raw)
	return nil
}

func readDockerHealthConfig(d *appsv1.Deployment) (*container.HealthConfig, error) {
	return decodeDockerHealthConfig(d.Annotations, d.Name)
}

func decodeDockerHealthConfig(annotations map[string]string, name string) (*container.HealthConfig, error) {
	raw, exists := annotations[types.AnnotationHealthcheck]
	if !exists {
		return nil, nil
	}
	var h *container.HealthConfig
	if err := json.Unmarshal([]byte(raw), &h); err != nil || h == nil {
		return nil, errdefs.InvalidParameter(fmt.Errorf("invalid stored Docker health configuration for %q", name))
	}
	if err := validateDockerHealthConfig(h); err != nil {
		return nil, err
	}
	return h, nil
}

func validateStoredDockerHealth(d *appsv1.Deployment) error {
	_, err := readDockerHealthConfig(d)
	return err
}

// deploymentHealthConfig preserves precise requested values and the original
// command form. Old native-probe-only deployments retain their existing
// reverse-translation. This is configuration fidelity, not exact timing or
// probe result history.
func deploymentHealthConfig(d appsv1.Deployment) *container.HealthConfig {
	if h, err := readDockerHealthConfig(&d); err == nil && h != nil {
		return h
	}
	return healthConfig(healthProbeOf(d))
}
