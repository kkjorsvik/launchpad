package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type policyReader interface {
	VisiblePolicyDecisions(context.Context, domain.UserID, domain.OrganizationID, domain.PolicyQuery) (domain.PolicyPage, error)
}

func (h *Handler) policyDecisions(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFromContext(r.Context())
	if !ok || p.UserID == "" {
		writeError(w, 401, "authentication_required")
		return
	}
	v, err := url.ParseQuery(r.URL.RawQuery)
	limit, limitErr := observationLimit(v.Get("limit"), 25, 100)
	q := domain.PolicyQuery{Service: domain.ServiceID(v.Get("service_id")), Environment: domain.EnvironmentID(v.Get("environment_id")), Observation: domain.ObservationID(v.Get("observation_id")), Limit: limit}
	if err != nil || limitErr != nil || !validQuery(v, map[string]bool{"service_id": true, "environment_id": true, "observation_id": true, "limit": true, "after": true}) ||
		!identifierPattern.MatchString(string(q.Service)) || !identifierPattern.MatchString(string(q.Environment)) || q.Observation != "" && !identifierPattern.MatchString(string(q.Observation)) {
		writeError(w, 400, "invalid_policy_query")
		return
	}
	if v.Has("after") {
		q.After, err = strconv.ParseInt(v.Get("after"), 10, 64)
		if err != nil || q.After < 1 {
			writeError(w, 400, "invalid_policy_query")
			return
		}
	}
	repo, ok := h.repository.(policyReader)
	if !ok {
		writeError(w, 503, "policy_history_unavailable")
		return
	}
	result, err := repo.VisiblePolicyDecisions(r.Context(), p.UserID, h.organizationID, q)
	if err != nil {
		writeObservationError(w, err)
		return
	}
	writeJSON(w, 200, result)
}
