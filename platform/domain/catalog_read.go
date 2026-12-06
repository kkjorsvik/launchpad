package domain

import "errors"

const (
	DefaultReleasePageLimit = 25
	MaxReleasePageLimit     = 100
)

var ErrInvalidReleasePage = errors.New("invalid release pagination")

// ReleaseListQuery uses a release identity as an immutable, scoped cursor.
// The repository resolves its ordering key within the selected service.
type ReleaseListQuery struct {
	Limit int
	After ReleaseID
}

func (q ReleaseListQuery) Validate() error {
	if q.Limit < 1 || q.Limit > MaxReleasePageLimit || len(q.After) > 200 {
		return ErrInvalidReleasePage
	}
	return nil
}

type ReleasePage struct {
	Items     []Release
	NextAfter *ReleaseID
}

// CatalogMetadata contains only records referenced by visible services.
type CatalogMetadata struct {
	Teams    []Team
	Projects []Project
}
