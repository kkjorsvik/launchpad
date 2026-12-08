package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type ReportingDiagnosticsRepository interface {
	GetReportingDiagnostics(context.Context, domain.UserID, domain.OrganizationID, domain.MachineIdentityID, domain.ReportingDiagnosticsQuery) (domain.ReportingDiagnostics, error)
}

func parseReportingDiagnosticsQuery(raw string) (domain.ReportingDiagnosticsQuery, error) {
	params, err := url.ParseQuery(raw)
	q := domain.ReportingDiagnosticsQuery{Limit: domain.DefaultDiagnosticCredentialLimit}
	if err != nil || !validQuery(params, map[string]bool{"service_id": true, "environment_id": true, "limit": true, "after": true}) {
		return q, domain.ErrInvalidReportingDiagnostics
	}
	for _, key := range []string{"service_id", "environment_id"} {
		if !identifierPattern.MatchString(params.Get(key)) {
			return q, domain.ErrInvalidReportingDiagnostics
		}
	}
	q.ServiceID = domain.ServiceID(params.Get("service_id"))
	q.EnvironmentID = domain.EnvironmentID(params.Get("environment_id"))
	if params.Has("after") {
		if !identifierPattern.MatchString(params.Get("after")) {
			return q, domain.ErrInvalidReportingDiagnostics
		}
		q.After = domain.MachineCredentialID(params.Get("after"))
	}
	if params.Has("limit") {
		q.Limit, err = strconv.Atoi(params.Get("limit"))
		if err != nil {
			return q, domain.ErrInvalidReportingDiagnostics
		}
	}
	return q, q.Validate()
}

func (h *Handler) reportingDiagnostics(w http.ResponseWriter, r *http.Request) {
	p, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	id := domain.MachineIdentityID(r.PathValue("machineID"))
	if !identifierPattern.MatchString(string(id)) {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	q, err := parseReportingDiagnosticsQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	repo, ok := h.repository.(ReportingDiagnosticsRepository)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "reporting_diagnostics_unavailable")
		return
	}
	out, err := repo.GetReportingDiagnostics(r.Context(), p.UserID, h.organizationID, id, q)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidReportingDiagnostics) {
			writeError(w, http.StatusBadRequest, "invalid_query")
		} else {
			writeManagementError(w, err)
		}
		return
	}
	if out.Machine.ID != id || out.ServiceID != q.ServiceID || out.EnvironmentID != q.EnvironmentID {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, http.StatusOK, out)
}
