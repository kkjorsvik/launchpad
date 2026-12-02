package domain

import (
	"testing"
	"time"
)

func TestHasRequiredApproval(t *testing.T) {
	createdAt := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	decidedAt := createdAt.Add(time.Minute)
	baseRequest := DeploymentRequest{ID: "request-a", ServiceID: "service-a", EnvironmentID: "dev",
		ReleaseID: "release-a", RequestedBy: "user-a", CreatedAt: createdAt}
	baseApproval := Approval{ID: "approval-a", RequestID: "request-a", Decision: ApprovalApproved,
		DecidedBy: "user-b", DecidedAt: decidedAt}
	baseEnvironment := Environment{ID: "dev", OrganizationID: "org-a", ApprovalPolicy: ApprovalRequired}

	tests := []struct {
		name        string
		environment Environment
		request     DeploymentRequest
		approvals   []Approval
		want        bool
	}{
		{name: "required approval by another user satisfies policy", environment: baseEnvironment, request: baseRequest, approvals: []Approval{baseApproval}, want: true},
		{name: "required policy permits self approval when separately authorized", environment: baseEnvironment, request: baseRequest,
			approvals: []Approval{{ID: "approval-a", RequestID: "request-a", Decision: ApprovalApproved, DecidedBy: "user-a", DecidedAt: decidedAt}}, want: true},
		{name: "different user policy rejects self approval", environment: Environment{ID: "dev", ApprovalPolicy: ApprovalRequiredByDifferentUser}, request: baseRequest,
			approvals: []Approval{{ID: "approval-a", RequestID: "request-a", Decision: ApprovalApproved, DecidedBy: "user-a", DecidedAt: decidedAt}}},
		{name: "different user policy accepts another approver", environment: Environment{ID: "dev", ApprovalPolicy: ApprovalRequiredByDifferentUser}, request: baseRequest, approvals: []Approval{baseApproval}, want: true},
		{name: "not required accepts no approval", environment: Environment{ID: "dev", ApprovalPolicy: ApprovalNotRequired}, request: baseRequest, want: true},
		{name: "not required rejects a recorded approval", environment: Environment{ID: "dev", ApprovalPolicy: ApprovalNotRequired}, request: baseRequest, approvals: []Approval{baseApproval}},
		{name: "required policy rejects missing approval", environment: baseEnvironment, request: baseRequest},
		{name: "rejected approval does not satisfy policy", environment: baseEnvironment, request: baseRequest,
			approvals: []Approval{{ID: "approval-a", RequestID: "request-a", Decision: ApprovalRejected, DecidedBy: "user-b", DecidedAt: decidedAt}}},
		{name: "approval before request creation is rejected", environment: baseEnvironment, request: baseRequest,
			approvals: []Approval{{ID: "approval-a", RequestID: "request-a", Decision: ApprovalApproved, DecidedBy: "user-b", DecidedAt: createdAt.Add(-time.Second)}}},
		{name: "approval for another request is ignored", environment: baseEnvironment, request: baseRequest,
			approvals: []Approval{{ID: "approval-a", RequestID: "request-b", Decision: ApprovalApproved, DecidedBy: "user-b", DecidedAt: decidedAt}}},
		{name: "duplicate approvals fail closed", environment: baseEnvironment, request: baseRequest, approvals: []Approval{baseApproval, baseApproval}},
		{name: "missing approval ID is rejected", environment: baseEnvironment, request: baseRequest,
			approvals: []Approval{{RequestID: "request-a", Decision: ApprovalApproved, DecidedBy: "user-b", DecidedAt: decidedAt}}},
		{name: "missing approver is rejected", environment: baseEnvironment, request: baseRequest,
			approvals: []Approval{{ID: "approval-a", RequestID: "request-a", Decision: ApprovalApproved, DecidedAt: decidedAt}}},
		{name: "unknown decision is rejected", environment: baseEnvironment, request: baseRequest,
			approvals: []Approval{{ID: "approval-a", RequestID: "request-a", Decision: ApprovalDecision("maybe"), DecidedBy: "user-b", DecidedAt: decidedAt}}},
		{name: "request environment must match environment record", environment: baseEnvironment,
			request: DeploymentRequest{ID: "request-a", ServiceID: "service-a", EnvironmentID: "prod", ReleaseID: "release-a", RequestedBy: "user-a", CreatedAt: createdAt}, approvals: []Approval{baseApproval}},
		{name: "request needs a release", environment: baseEnvironment,
			request: DeploymentRequest{ID: "request-a", ServiceID: "service-a", EnvironmentID: "dev", RequestedBy: "user-a", CreatedAt: createdAt}, approvals: []Approval{baseApproval}},
		{name: "unknown policy fails closed", environment: Environment{ID: "dev", ApprovalPolicy: DeploymentApprovalPolicy("optional")}, request: baseRequest, approvals: []Approval{baseApproval}},
		{name: "missing environment identity fails closed", environment: Environment{ApprovalPolicy: ApprovalRequired}, request: baseRequest, approvals: []Approval{baseApproval}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := HasRequiredApproval(test.environment, test.request, test.approvals); got != test.want {
				t.Fatalf("HasRequiredApproval() = %t, want %t", got, test.want)
			}
		})
	}
}
