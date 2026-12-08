package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type OperationalSummaryRepository interface {
	DashboardSummary(context.Context, domain.UserID, domain.OrganizationID, domain.SummaryRange) (domain.DashboardSummary, error)
	ServiceOperationalSummaries(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceSummaryQuery) (domain.ServiceSummaryPage, error)
}

func parseOperationalQuery(raw string, services bool) (domain.ServiceSummaryQuery, error) {
	q, err := url.ParseQuery(raw)
	out := domain.ServiceSummaryQuery{Range: domain.Range7Days, Limit: domain.DefaultSummaryLimit}
	allowed := map[string]bool{"range": true}
	if services {
		allowed["limit"] = true
		allowed["after"] = true
		allowed["service_id"] = true
		for _, key := range []string{"search", "team_id", "project_id", "environment_id", "reporting", "sort"} {
			allowed[key] = true
		}
	}
	if err != nil || !validQuery(q, allowed) {
		return out, domain.ErrInvalidOperationalSummary
	}
	if q.Has("range") {
		out.Range = domain.SummaryRange(q.Get("range"))
	}
	if q.Has("limit") {
		out.Limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil {
			return out, domain.ErrInvalidOperationalSummary
		}
	}
	for _, k := range []string{"service_id", "team_id", "project_id", "environment_id"} {
		if q.Has(k) && !identifierPattern.MatchString(q.Get(k)) {
			return out, domain.ErrInvalidOperationalSummary
		}
	}
	out.After = domain.ServiceID(q.Get("after"))
	out.ServiceID = domain.ServiceID(q.Get("service_id"))
	out.Search = strings.TrimSpace(q.Get("search"))
	if q.Has("search") && out.Search == "" {
		return out, domain.ErrInvalidOperationalSummary
	}
	out.TeamID = domain.TeamID(q.Get("team_id"))
	out.ProjectID = domain.ProjectID(q.Get("project_id"))
	out.EnvironmentID = domain.EnvironmentID(q.Get("environment_id"))
	out.Reporting = q.Get("reporting")
	out.Sort = domain.ServiceSummarySort(q.Get("sort"))
	if out.After != "" {
		anchor, e := out.CursorAnchor()
		if e != nil || !identifierPattern.MatchString(string(anchor)) {
			return out, domain.ErrInvalidOperationalSummary
		}
	}
	return out, out.Validate()
}
func (h *Handler) operationalSummaryRepository(w http.ResponseWriter, r *http.Request) (OperationalSummaryRepository, Principal, bool) {
	p, ok := principalFromContext(r.Context())
	if !ok || p.UserID == "" {
		writeError(w, http.StatusUnauthorized, "authentication_required")
		return nil, Principal{}, false
	}
	repo, ok := h.repository.(OperationalSummaryRepository)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "operational_summary_unavailable")
		return nil, Principal{}, false
	}
	return repo, p, true
}
func (h *Handler) dashboardSummary(w http.ResponseWriter, r *http.Request) {
	q, err := parseOperationalQuery(r.URL.RawQuery, false)
	if err != nil {
		writeOperationalSummaryError(w, err)
		return
	}
	repo, p, ok := h.operationalSummaryRepository(w, r)
	if !ok {
		return
	}
	result, err := repo.DashboardSummary(r.Context(), p.UserID, h.organizationID, q.Range)
	if err != nil {
		writeOperationalSummaryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
func (h *Handler) serviceOperationalSummaries(w http.ResponseWriter, r *http.Request) {
	q, err := parseOperationalQuery(r.URL.RawQuery, true)
	if err != nil {
		writeOperationalSummaryError(w, err)
		return
	}
	repo, p, ok := h.operationalSummaryRepository(w, r)
	if !ok {
		return
	}
	result, err := repo.ServiceOperationalSummaries(r.Context(), p.UserID, h.organizationID, q)
	if err != nil {
		writeOperationalSummaryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
func writeOperationalSummaryError(w http.ResponseWriter, err error) {
	if errors.Is(err, domain.ErrInvalidOperationalSummary) {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	writeManagementError(w, err)
}
