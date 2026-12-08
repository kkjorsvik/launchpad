package domain

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

type ServiceSummarySort string

const (
	SummarySortID               ServiceSummarySort = "id"
	SummarySortNameAsc          ServiceSummarySort = "name_asc"
	SummarySortNameDesc         ServiceSummarySort = "name_desc"
	SummarySortOwnerAsc         ServiceSummarySort = "owner_asc"
	SummarySortOwnerDesc        ServiceSummarySort = "owner_desc"
	SummarySortLastReceivedAsc  ServiceSummarySort = "last_received_asc"
	SummarySortLastReceivedDesc ServiceSummarySort = "last_received_desc"
	SummarySortFailedAsc        ServiceSummarySort = "failed_asc"
	SummarySortFailedDesc       ServiceSummarySort = "failed_desc"
	SummaryProjectNone          ProjectID          = "none"
)

func (q ServiceSummaryQuery) EffectiveSort() ServiceSummarySort {
	if q.Sort == "" {
		return SummarySortID
	}
	return q.Sort
}
func (q ServiceSummaryQuery) NeedsReceipts() bool {
	return q.Reporting != "" || q.EffectiveSort() == SummarySortLastReceivedAsc || q.EffectiveSort() == SummarySortLastReceivedDesc
}
func (q ServiceSummaryQuery) NeedsFailedCounts() bool {
	return q.EffectiveSort() == SummarySortFailedAsc || q.EffectiveSort() == SummarySortFailedDesc
}
func (q ServiceSummaryQuery) legacyCursor() bool {
	return q.EffectiveSort() == SummarySortID && q.Search == "" && q.TeamID == "" && q.ProjectID == "" && q.EnvironmentID == "" && q.Reporting == ""
}
func (q ServiceSummaryQuery) validateCatalogOptions() error {
	switch q.EffectiveSort() {
	case SummarySortID, SummarySortNameAsc, SummarySortNameDesc, SummarySortOwnerAsc, SummarySortOwnerDesc, SummarySortLastReceivedAsc, SummarySortLastReceivedDesc, SummarySortFailedAsc, SummarySortFailedDesc:
	default:
		return ErrInvalidOperationalSummary
	}
	if q.Reporting != "" && q.Reporting != "ever" && q.Reporting != "never" {
		return ErrInvalidOperationalSummary
	}
	if len(q.Search) > 200 || !utf8.ValidString(q.Search) || strings.TrimSpace(q.Search) != q.Search {
		return ErrInvalidOperationalSummary
	}
	for _, r := range q.Search {
		if unicode.IsControl(r) {
			return ErrInvalidOperationalSummary
		}
	}
	if q.After != "" {
		if _, err := q.CursorAnchor(); err != nil {
			return err
		}
	}
	return nil
}

// Fingerprint binds the pagination anchor to the normalized query, not to a
// secret or authorization token. The store independently scopes the anchor
// and every selected row. Changing the page limit is permitted.
func (q ServiceSummaryQuery) cursorFingerprint() string {
	value, _ := json.Marshal([]string{string(q.Range), string(q.EffectiveSort()), strings.ToLower(q.Search), string(q.TeamID), string(q.ProjectID), string(q.EnvironmentID), q.Reporting, string(q.ServiceID)})
	hash := sha256.Sum256(value)
	return hex.EncodeToString(hash[:])
}

// Existing ID-ordered requests with no added filters keep the original bare
// service ID cursor. Filtered/sorted requests use a versioned opaque anchor.
func (q ServiceSummaryQuery) EncodeCursor(id ServiceID) ServiceID {
	if q.legacyCursor() {
		return id
	}
	return ServiceID("v1." + q.cursorFingerprint() + "." + base64.RawURLEncoding.EncodeToString([]byte(id)))
}
func (q ServiceSummaryQuery) CursorAnchor() (ServiceID, error) {
	if q.After == "" {
		return "", nil
	}
	if q.legacyCursor() {
		return q.After, nil
	}
	parts := strings.Split(string(q.After), ".")
	if len(parts) != 3 || parts[0] != "v1" || parts[1] != q.cursorFingerprint() {
		return "", ErrInvalidOperationalSummary
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(raw) == 0 || len(raw) > 200 || !utf8.Valid(raw) {
		return "", ErrInvalidOperationalSummary
	}
	return ServiceID(raw), nil
}

// ServiceCapabilities is the current human authorization projection only.
// Each mutation must still authorize independently and validate its target.
type ServiceCapabilities struct {
	Rename                             bool `json:"rename"`
	AssociateEnvironment               bool `json:"associate_environment"`
	ManageRepositoryAssociations       bool `json:"manage_repository_associations"`
	ManageRepositoryProviderConnection bool `json:"manage_repository_provider_connection"`
	RegisterRelease                    bool `json:"register_release"`
	ManageTrustedDestinations          bool `json:"manage_trusted_destinations"`
}

func ProjectServiceCapabilities(snapshot AuthorizationContext, id ServiceID) ServiceCapabilities {
	if Authorize(snapshot, AuthorizationRequest{Capability: CapabilityViewService, ServiceID: id}) != nil {
		return ServiceCapabilities{}
	}
	manage := Authorize(snapshot, AuthorizationRequest{Capability: CapabilityManageService, ServiceID: id}) == nil
	configure := Authorize(snapshot, AuthorizationRequest{Capability: CapabilityConfigureEnv}) == nil
	admin := Authorize(snapshot, AuthorizationRequest{Capability: CapabilityManageOrganization}) == nil
	return ServiceCapabilities{Rename: manage, AssociateEnvironment: manage && configure, ManageRepositoryAssociations: manage, ManageRepositoryProviderConnection: admin, RegisterRelease: manage, ManageTrustedDestinations: admin}
}
