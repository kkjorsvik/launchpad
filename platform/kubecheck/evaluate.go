package kubecheck

import (
	"regexp"
	"strings"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

var imageRef = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(:[0-9]{1,5})?(/[a-z0-9]+([._-][a-z0-9]+)*)+@sha256:[a-f0-9]{64}$`)

// Bare sha256 and containerd:// hashes can be config or container IDs.
func Digest(id string) string {
	id = strings.TrimPrefix(id, "docker-pullable://")
	if len(id) > 512 || !imageRef.MatchString(id) {
		return ""
	}
	_, digest, _ := strings.Cut(id, "@")
	return digest
}

func owned(m metadata, kind string, parents map[string]string) bool {
	controllers := 0
	matched := false
	for _, ref := range m.OwnerReferences {
		if ref.Controller {
			controllers++
			matched = ref.APIVersion == "apps/v1" && ref.Kind == kind && ref.UID != "" && ref.Name != "" && parents[ref.UID] == ref.Name
		}
	}
	return controllers == 1 && matched
}

func evaluate(out *domain.RuntimeCheck, d deployment, sets []replicaSet, pods []pod) {
	m := d.Metadata
	out.Reason = "invalid_deployment"
	if m.Name != out.Deployment || m.Namespace != out.Namespace || m.UID == "" || m.Generation < 1 || m.DeletionTimestamp != nil || d.Spec.Replicas == nil {
		return
	}
	out.Desired = *d.Spec.Replicas
	for _, ctr := range d.Spec.Template.Spec.Containers {
		if ctr.Name == out.Container {
			if out.Declared != "" || ctr.Image == "" || len(ctr.Image) > 512 {
				return
			}
			out.Declared = ctr.Image
		}
	}
	if out.Declared == "" {
		out.Reason = "missing_container"
		return
	}
	roots := map[string]string{m.UID: m.Name}
	children := map[string]string{}
	for _, rs := range sets {
		r := rs.Metadata
		if r.Namespace == out.Namespace && owned(r, "Deployment", roots) && r.UID != "" {
			children[r.UID] = r.Name
		}
	}
	seen := map[string]bool{}
	digests := map[string]bool{}
	invalid := false
	for _, p := range pods {
		pm := p.Metadata
		if pm.Namespace != out.Namespace || !owned(pm, "ReplicaSet", children) {
			continue
		}
		if pm.DeletionTimestamp != nil {
			out.Terminating++
			continue
		}
		if p.Status.Phase == "Succeeded" || p.Status.Phase == "Failed" {
			continue
		}
		if pm.UID == "" || pm.Name == "" || len(pm.Name) > 253 || seen[pm.UID] {
			out.Reason = "ambiguous_pod"
			return
		}
		seen[pm.UID] = true
		out.Active++
		found := 0
		for _, ctr := range p.Status.ContainerStatuses {
			if ctr.Name != out.Container {
				continue
			}
			found++
			if found > 1 {
				invalid = true
				continue
			}
			if p.Status.Phase != "Running" || ctr.State.Running == nil || ctr.State.Terminated != nil || ctr.State.Waiting != nil {
				continue
			}
			out.Running++
			digest := Digest(ctr.ImageID)
			if digest == "" {
				invalid = true
				continue
			}
			out.Replicas = append(out.Replicas, domain.RuntimeReplica{Pod: pm.Name, ImageID: ctr.ImageID})
			digests[digest] = true
		}
		if found == 0 {
			invalid = true
		}
	}
	s := d.Status
	switch {
	case out.Desired <= 0 || out.Active == 0:
		out.Reason = "no_replicas"
	case invalid:
		out.Reason = "missing_or_unsupported_identity"
	case len(digests) > 1:
		out.Result = "rollout"
		out.Reason = "mixed_digests"
	case s.ObservedGeneration < m.Generation || out.Active != out.Desired || out.Running != out.Desired || s.Replicas != out.Desired || s.UpdatedReplicas != out.Desired || s.ReadyReplicas != out.Desired || s.AvailableReplicas != out.Desired:
		out.Result = "rollout"
		out.Reason = "replicas_transitioning"
	case digests[out.Expected]:
		out.Result = "confirmed"
		out.Reason = "all_running_match"
	default:
		out.Reason = "unresolved_digest"
	}
}
