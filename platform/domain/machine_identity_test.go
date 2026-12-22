package domain

import (
	"strings"
	"testing"
)

func TestMachineIdentityName(t *testing.T) {
	for _, name := range []string{"CI release reporter", "homelab-build", "部署"} {
		if err := ValidateMachineIdentityName(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"", " ", " leading", "trailing ", "line\nbreak", strings.Repeat("a", 121), string([]byte{255})} {
		if ValidateMachineIdentityName(name) != ErrInvalidMachineIdentity {
			t.Fatal("invalid name accepted")
		}
	}
}

func TestMachineScope(t *testing.T) {
	env := EnvironmentID("env")
	empty := EnvironmentID("")
	for _, tc := range []struct {
		scope MachineScope
		valid bool
	}{
		{MachineScope{Capability: MachineCapabilityRegisterRelease, ServiceID: "svc"}, true},
		{MachineScope{Capability: MachineCapabilityReportDeployment, ServiceID: "svc", EnvironmentID: &env}, true},
		{MachineScope{Capability: MachineCapabilityReadPolicyDecision, ServiceID: "svc", EnvironmentID: &env}, true},
		{MachineScope{Capability: MachineCapabilityReadPolicyDecision, ServiceID: "svc"}, false},
		{MachineScope{Capability: MachineCapabilityReadPolicyDecision, EnvironmentID: &env}, false},
		{MachineScope{Capability: MachineCapabilityRegisterRelease, ServiceID: "svc", EnvironmentID: &env}, false},
		{MachineScope{Capability: MachineCapabilityReportDeployment, ServiceID: "svc"}, false},
		{MachineScope{Capability: MachineCapabilityReportDeployment, ServiceID: "svc", EnvironmentID: &empty}, false},
		{MachineScope{Capability: MachineCapabilityReportDeployment, EnvironmentID: &env}, false},
		{MachineScope{Capability: "organization.manage", ServiceID: "svc"}, false},
		{MachineScope{Capability: "deployment.request", ServiceID: "svc", EnvironmentID: &env}, false},
		{MachineScope{Capability: "deployment.approve", ServiceID: "svc", EnvironmentID: &env}, false},
		{MachineScope{Capability: "secrets.use", ServiceID: "svc", EnvironmentID: &env}, false},
	} {
		if (tc.scope.Validate() == nil) != tc.valid {
			t.Fatalf("scope validation: %+v", tc.scope)
		}
	}
}
