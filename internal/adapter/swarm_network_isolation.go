package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/portainer/d2k/internal/errdefs"
	"github.com/portainer/d2k/internal/types"
)

func swarmNetworkRefs(spec swarmServiceSpec) []string {
	attachments := spec.TaskTemplate.Networks
	if attachments == nil {
		attachments = spec.Networks
	}
	if attachments == nil {
		return nil
	}
	refs := make([]string, 0, len(attachments))
	for _, a := range attachments {
		refs = append(refs, a.Target)
	}
	return refs
}

func swarmIsolationPorts(spec swarmServiceSpec) ([]isolationPort, error) {
	ports := []isolationPort{}
	for _, p := range spec.EndpointSpec.Ports {
		if p.PublishedPort == 0 {
			continue
		}
		if p.TargetPort < 1 || p.TargetPort > 65535 || p.PublishedPort < 1 || p.PublishedPort > 65535 {
			return nil, errdefs.InvalidParameter(fmt.Errorf("invalid published port"))
		}
		protocol := corev1.Protocol(strings.ToUpper(p.Protocol))
		if protocol == "" {
			protocol = corev1.ProtocolTCP
		}
		if protocol != corev1.ProtocolTCP && protocol != corev1.ProtocolUDP {
			return nil, errdefs.InvalidParameter(fmt.Errorf("unsupported publication protocol %q", p.Protocol))
		}
		ports = append(ports, isolationPort{Protocol: protocol, Port: int32(p.TargetPort)})
	}
	return ports, nil
}

func (a *KubernetesDockerAdapter) swarmIsolationSelector(name, token string) map[string]string {
	result := map[string]string{"app": name}
	if a.isolation != nil {
		result[types.LabelManagedBy] = types.LabelManagedByValue
		result[isolationMemberLabel] = token
	}
	return result
}

func (a *KubernetesDockerAdapter) swarmIsolationNetworkView(d appsv1.Deployment) []map[string]any {
	if a.isolation == nil {
		return []map[string]any{{"Target": networkIDForName(d.Name, a.namespace), "Aliases": []string{d.Name}}}
	}
	names, err := strictIsolationMembership(d)
	result := []map[string]any{}
	if err != nil {
		return result
	}
	for _, name := range names {
		result = append(result, map[string]any{"Target": networkIDForName(name, a.namespace), "Aliases": []string{d.Name}})
	}
	return result
}

func (a *KubernetesDockerAdapter) updateSwarmIsolation(ctx context.Context, d *appsv1.Deployment, spec swarmServiceSpec) error {
	if spec.EndpointSpec.Mode == "dnsrr" {
		return errdefs.InvalidParameter(fmt.Errorf("dnsrr cannot be isolated"))
	}
	if spec.EndpointSpec.Ports != nil {
		ports, err := swarmIsolationPorts(spec)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(ports)
		if err != nil {
			return err
		}
		if string(raw) != d.Annotations[isolationPublishedAnnotation] {
			return errdefs.Conflict(fmt.Errorf("changing published ports requires service recreation in isolation mode"))
		}
	}
	refs := swarmNetworkRefs(spec)
	if refs == nil {
		return nil
	}
	catalog, err := a.isolationCatalog(ctx)
	if err != nil {
		return err
	}
	names, err := resolveIsolationNetworks(catalog, a.namespace, refs, true)
	if err != nil {
		return err
	}
	if err := a.revokeIsolationMembership(ctx, *d, names); err != nil {
		return err
	}
	raw, err := json.Marshal(names)
	if err != nil {
		return err
	}
	d.Annotations[types.AnnotationNetworks] = string(raw)
	return nil
}
