package domain

import (
	"testing"
	"time"
)

func TestMachineCredentialSettings(t *testing.T) {
	now := time.Now()
	if ValidateMachineCredentialSettings([]MachineGrantID{"grant"}, now, now.Add(time.Hour)) != nil {
		t.Fatal("valid settings rejected")
	}
	for _, grants := range [][]MachineGrantID{nil, {"a", "a"}, {""}, make([]MachineGrantID, 65)} {
		if ValidateMachineCredentialSettings(grants, now, now.Add(time.Hour)) == nil {
			t.Fatal("invalid scope accepted")
		}
	}
	for _, expires := range []time.Time{now, now.Add(-time.Hour), now.Add(MaxMachineCredentialLifetime + time.Second)} {
		if ValidateMachineCredentialSettings([]MachineGrantID{"grant"}, now, expires) == nil {
			t.Fatal("invalid expiry accepted")
		}
	}
	for _, source := range []MachineSource{{"github-actions", "github.com"}, {"woodpecker", "home-ci"}} {
		if source.Validate() != nil {
			t.Fatal("valid source rejected")
		}
	}
	for _, source := range []MachineSource{{"", "home"}, {"ci", "https://home"}, {"ci", "home:443"}, {"ci", "../home"}, {"CI", "home"}} {
		if source.Validate() == nil {
			t.Fatal("invalid source accepted")
		}
	}
}

func TestAuditActorKinds(t *testing.T) {
	u := UserID("user")
	m := MachineIdentityID("machine")
	c := MachineCredentialID("credential")
	for _, tc := range []struct {
		actor AuditActor
		kind  AuditActorKind
		valid bool
	}{
		{AuditActor{}, AuditActorSystem, true}, {AuditActor{UserID: &u}, AuditActorHuman, true}, {AuditActor{MachineID: &m}, AuditActorMachine, true}, {AuditActor{MachineID: &m, CredentialID: &c}, AuditActorMachine, true}, {AuditActor{UserID: &u, MachineID: &m}, "", false}, {AuditActor{CredentialID: &c}, "", false}, {AuditActor{UserID: &u, CredentialID: &c}, "", false},
	} {
		kind, err := tc.actor.Kind()
		if (err == nil) != tc.valid || kind != tc.kind {
			t.Fatalf("actor kind=%s err=%v", kind, err)
		}
	}
}
