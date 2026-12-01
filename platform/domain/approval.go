package domain

// DeploymentApprovalPolicy controls whether a deployment request needs one
// approval and whether the requester may provide it. Unknown/empty policies deny.
type DeploymentApprovalPolicy string

const (
	ApprovalNotRequired             DeploymentApprovalPolicy = "not_required"
	ApprovalRequired                DeploymentApprovalPolicy = "required"
	ApprovalRequiredByDifferentUser DeploymentApprovalPolicy = "required_by_different_user"
)

// HasRequiredApproval reports whether a request has the single approval record
// required by its environment policy. Approval authorization must be checked
// separately before the record is created; this function validates only the
// request, policy, and decision fields.
func HasRequiredApproval(environment Environment, request DeploymentRequest, approvals []Approval) bool {
	if environment.ID == "" || request.ID == "" || request.ServiceID == "" ||
		request.ReleaseID == "" || request.EnvironmentID != environment.ID ||
		request.RequestedBy == "" || request.CreatedAt.IsZero() {
		return false
	}

	var matching *Approval
	for index := range approvals {
		if approvals[index].RequestID != request.ID {
			continue
		}
		if matching != nil {
			return false
		}
		matching = &approvals[index]
	}

	switch environment.ApprovalPolicy {
	case ApprovalNotRequired:
		return matching == nil
	case ApprovalRequired, ApprovalRequiredByDifferentUser:
		if matching == nil || matching.ID == "" || matching.DecidedBy == "" ||
			matching.DecidedAt.IsZero() || matching.DecidedAt.Before(request.CreatedAt) ||
			matching.Decision != ApprovalApproved {
			return false
		}
		if environment.ApprovalPolicy == ApprovalRequiredByDifferentUser &&
			matching.DecidedBy == request.RequestedBy {
			return false
		}
		return true
	default:
		return false
	}
}
