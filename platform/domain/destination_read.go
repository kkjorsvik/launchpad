package domain

import (
	"errors"
	"time"
)

const (
	DefaultDestinationPageLimit     = 25
	MaxDestinationPageLimit         = 100
	MaxDestinationRevisionPageLimit = 200
)

var ErrInvalidDestinationPagination = errors.New("invalid destination pagination")

// ServiceDestination is a read-only, deliberately reduced projection of one
// revision, with no connection, actor or raw infrastructure configuration.
type ServiceDestination struct {
	ID                DestinationBindingID
	OrganizationID    OrganizationID
	ServiceID         ServiceID
	EnvironmentID     EnvironmentID
	Revision          int64
	DestinationType   DestinationType
	Enabled           bool
	Display           map[string]string
	RevisionCreatedAt time.Time
}

// DestinationDisplay selects only workload-level display fields. Unknown
// types expose no locator fields; never pass through the original map.
func DestinationDisplay(typ DestinationType, locator map[string]string) map[string]string {
	var keys []string
	switch typ {
	case DestinationECS:
		keys = []string{"region", "service"}
	case DestinationKubernetes:
		keys = []string{"namespace", "workload_kind", "workload_name"}
	case DestinationS3:
		keys = []string{"region", "prefix"}
	}
	out := make(map[string]string)
	for _, key := range keys {
		if value, ok := locator[key]; ok {
			out[key] = value
		}
	}
	return out
}

func ProjectServiceDestination(b DestinationBinding) ServiceDestination {
	r := b.Current
	return ServiceDestination{ID: b.ID, OrganizationID: b.OrganizationID, ServiceID: b.ServiceID,
		EnvironmentID: b.EnvironmentID, Revision: r.Revision, DestinationType: r.DestinationType, Enabled: r.Enabled,
		Display: DestinationDisplay(r.DestinationType, r.Locator), RevisionCreatedAt: r.CreatedAt}
}

type DestinationBindingListQuery struct {
	ServiceID     ServiceID
	EnvironmentID EnvironmentID
	Enabled       *bool
	Limit         int
	After         DestinationBindingID
}

func (q DestinationBindingListQuery) Validate() error {
	if q.Limit < 1 || q.Limit > MaxDestinationPageLimit || len(q.After) > 200 || len(q.ServiceID) > 200 || len(q.EnvironmentID) > 200 {
		return ErrInvalidDestinationPagination
	}
	return nil
}

type DestinationBindingPage struct {
	Items     []DestinationBinding
	NextAfter *DestinationBindingID
}

type DestinationRevisionPage struct {
	Revisions         []DestinationBindingRevision
	NextAfterRevision *int64
}
