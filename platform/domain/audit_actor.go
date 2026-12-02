package domain

import "errors"

type AuditActorKind string

const (
	AuditActorHuman   AuditActorKind = "human"
	AuditActorMachine AuditActorKind = "machine"
	AuditActorSystem  AuditActorKind = "system"
)

var ErrInvalidAuditActor = errors.New("invalid audit actor")

// AuditActor distinguishes human, machine, and legacy/system attribution.
// A credential is optional for future federated machine actors.
type AuditActor struct {
	UserID       *UserID
	MachineID    *MachineIdentityID
	CredentialID *MachineCredentialID
}

func (a AuditActor) Kind() (AuditActorKind, error) {
	if a.UserID != nil {
		if *a.UserID == "" || a.MachineID != nil || a.CredentialID != nil {
			return "", ErrInvalidAuditActor
		}
		return AuditActorHuman, nil
	}
	if a.MachineID != nil {
		if *a.MachineID == "" || (a.CredentialID != nil && *a.CredentialID == "") {
			return "", ErrInvalidAuditActor
		}
		return AuditActorMachine, nil
	}
	if a.CredentialID != nil {
		return "", ErrInvalidAuditActor
	}
	return AuditActorSystem, nil
}
func (e AuditEvent) Actor() AuditActor {
	return AuditActor{UserID: e.ActorID, MachineID: e.MachineActorID, CredentialID: e.MachineCredentialActorID}
}
