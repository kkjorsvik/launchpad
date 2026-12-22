package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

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

type machineDecisionReader interface {
	MachinePolicyDecision(context.Context, domain.MachinePrincipal, domain.ServiceID, domain.EnvironmentID, int64) (domain.RecordedDecision, error)
}

func (h *Handler) registerMachinePolicyRead(mux *http.ServeMux) {
	verifier, _ := h.repository.(MachineCredentialAuthenticator)
	repo, _ := h.repository.(machineDecisionReader)
	limiter := newObservationRateLimiter(60, 4096, time.Minute, time.Now)
	mux.Handle("GET /v1/machine/policy-decisions", RequireMachineAuthentication(h.organizationID, verifier, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := MachinePrincipalFromContext(r.Context())
		if !ok {
			writeError(w, 401, "machine_authentication_required")
			return
		}
		if ok, retry := limiter.allow(p); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeError(w, 429, "rate_limited")
			return
		}
		v, err := url.ParseQuery(r.URL.RawQuery)
		id, idErr := strconv.ParseInt(v.Get("decision_id"), 10, 64)
		service, env := v.Get("service_id"), v.Get("environment_id")
		if err != nil || !validQuery(v, map[string]bool{"service_id": true, "environment_id": true, "decision_id": true}) || !identifierPattern.MatchString(service) || !identifierPattern.MatchString(env) || idErr != nil || id < 1 || strconv.FormatInt(id, 10) != v.Get("decision_id") {
			writeError(w, 400, "invalid_policy_query")
			return
		}
		if repo == nil {
			writeError(w, 503, "policy_history_unavailable")
			return
		}
		d, err := repo.MachinePolicyDecision(r.Context(), p, domain.ServiceID(service), domain.EnvironmentID(env), id)
		if err != nil {
			writeObservationError(w, err)
			return
		}
		writeJSON(w, 200, d)
	})))
}
