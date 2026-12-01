package domain

import "errors"

var (
	ErrNotFound          = errors.New("record not found")
	ErrConflict          = errors.New("record conflicts with existing state")
	ErrLastAdmin         = errors.New("organization must retain an active administrator")
	ErrLastTeamOwner     = errors.New("team must retain an active owner")
	ErrInvalidInvitation = errors.New("invitation is invalid or unavailable")
)
