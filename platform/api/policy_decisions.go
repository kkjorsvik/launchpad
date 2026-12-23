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

type promotionReader interface {
	PromotionAdvice(context.Context, domain.MachinePrincipal, domain.PromotionQuery) (domain.PromotionAdvisory, error)
}

func positiveID(raw string) (int64, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	return id, err == nil && id > 0 && strconv.FormatInt(id, 10) == raw
}

func (h *Handler) registerMachinePolicyRead(mux *http.ServeMux) {
	verifier, _ := h.repository.(MachineCredentialAuthenticator)
	repo, _ := h.repository.(machineDecisionReader)
	register := func(pattern string, read func(http.ResponseWriter, *http.Request, domain.MachinePrincipal)) {
		limiter := newObservationRateLimiter(60, 4096, time.Minute, time.Now)
		mux.Handle(pattern, RequireMachineAuthentication(h.organizationID, verifier, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			read(w, r, p)
		})))
	}
	register("GET /v1/machine/policy-decisions", func(w http.ResponseWriter, r *http.Request, p domain.MachinePrincipal) {
		v, err := url.ParseQuery(r.URL.RawQuery)
		id, valid := positiveID(v.Get("decision_id"))
		service, env := v.Get("service_id"), v.Get("environment_id")
		if err != nil || !validQuery(v, map[string]bool{"service_id": true, "environment_id": true, "decision_id": true}) || !identifierPattern.MatchString(service) || !identifierPattern.MatchString(env) || !valid {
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
	})
	register("GET /v1/machine/promotion-advisory", h.promotionAdvice)
}

func (h *Handler) promotionAdvice(w http.ResponseWriter, r *http.Request, p domain.MachinePrincipal) {
	v, err := url.ParseQuery(r.URL.RawQuery)
	id, okID := positiveID(v.Get("decision_id"))
	revision, okRevision := positiveID(v.Get("configuration_revision"))
	service, source, digest := v.Get("service_id"), v.Get("source_environment_id"), v.Get("digest")
	allowed := map[string]bool{"service_id": true, "source_environment_id": true, "decision_id": true, "configuration_revision": true, "digest": true}
	if err != nil || !validQuery(v, allowed) || !okID || !okRevision || !identifierPattern.MatchString(service) || !identifierPattern.MatchString(source) || domain.ValidateImageDigest(digest) != nil {
		writeError(w, 400, "invalid_advisory_query")
		return
	}
	repo, ok := h.repository.(promotionReader)
	if !ok {
		writeError(w, 503, "policy_history_unavailable")
		return
	}
	out, err := repo.PromotionAdvice(r.Context(), p, domain.PromotionQuery{Service: domain.ServiceID(service), Source: domain.EnvironmentID(source), DecisionID: id, ConfigurationRevision: revision, Digest: digest})
	if err != nil {
		writeObservationError(w, err)
		return
	}
	writeJSON(w, 200, out)
}
