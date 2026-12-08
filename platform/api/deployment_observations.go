package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type ObservationRepository interface {
	ReportDeploymentObservation(context.Context, domain.MachinePrincipal, domain.ObservationTarget, domain.ObservationHeader, []domain.ObservationEventInput) (domain.ObservationIngestResult, error)
	GetVisibleDeploymentObservation(context.Context, domain.UserID, domain.OrganizationID, domain.ObservationID) (domain.ObservationRun, error)
	ListVisibleDeploymentObservations(context.Context, domain.UserID, domain.OrganizationID, domain.ObservationListQuery) (domain.ObservationPage, error)
}

func (h *Handler) registerObservationRoutes(mux *http.ServeMux, human Authenticator) {
	verifier, _ := h.repository.(MachineCredentialAuthenticator)
	repo, _ := h.repository.(ObservationRepository)
	limiter := newObservationRateLimiter(observationReportsPerMinute, observationRateKeys, time.Minute, time.Now)
	mux.Handle("POST /v1/deployment-observations", RequireMachineAuthentication(h.organizationID, verifier, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := MachinePrincipalFromContext(r.Context())
		if ok, retry := limiter.allow(p); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeError(w, 429, "rate_limited")
			return
		}
		if repo == nil {
			writeError(w, 503, "deployment_observations_unavailable")
			return
		}
		var input observationReportDTO
		if !decodeJSONBodyLimit(w, r, &input, 64*1024) {
			return
		}
		if input.Schema != 1 {
			writeError(w, 422, "unsupported_schema")
			return
		}
		target, header, events, err := input.toDomain()
		if err != nil {
			writeObservationError(w, err)
			return
		}
		result, err := repo.ReportDeploymentObservation(r.Context(), p, target, header, events)
		if err != nil {
			writeObservationError(w, err)
			return
		}
		if result.Run.OrganizationID != h.organizationID || result.Run.ReporterID != p.MachineIdentityID {
			writeError(w, 500, "internal_error")
			return
		}
		type eventOutcome struct {
			EventID  string   `json:"event_id"`
			Sequence int32    `json:"sequence"`
			Outcome  string   `json:"outcome"`
			Flags    []string `json:"flags"`
		}
		accepted := map[string]bool{}
		for _, id := range result.AcceptedEventIDs {
			accepted[id] = true
		}
		stored := make(map[string]domain.ObservationEvent, len(result.Run.Events))
		for _, e := range result.Run.Events {
			stored[e.EventID] = e
		}
		outcomes := make([]eventOutcome, 0, len(events))
		for _, e := range events {
			flags := observationEventFlags(stored[e.EventID])
			outcome := "replayed"
			if accepted[e.EventID] {
				outcome = "accepted"
				if len(flags) > 0 {
					outcome = "accepted_flagged"
				}
				delete(accepted, e.EventID)
			}
			outcomes = append(outcomes, eventOutcome{e.EventID, e.Sequence, outcome, flags})
		}
		status := http.StatusCreated
		if len(result.AcceptedEventIDs) == 0 {
			status = http.StatusOK
			w.Header().Set("Idempotent-Replay", "true")
		}
		writeJSON(w, status, struct {
			Observation observationResponse `json:"observation"`
			Events      []eventOutcome      `json:"events"`
		}{formatObservation(result.Run), outcomes})
	})))
	mux.Handle("GET /v1/deployment-observations", RequireAuthentication(human, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if repo == nil {
			writeError(w, 503, "deployment_observations_unavailable")
			return
		}
		q, err := parseObservationQuery(r.URL.RawQuery)
		if err != nil {
			writeError(w, 400, "invalid_observation_query")
			return
		}
		p, _ := principalFromContext(r.Context())
		page, err := repo.ListVisibleDeploymentObservations(r.Context(), p.UserID, h.organizationID, q)
		if err != nil {
			writeObservationError(w, err)
			return
		}
		items := make([]observationResponse, 0, len(page.Items))
		for _, run := range page.Items {
			if run.OrganizationID != h.organizationID {
				writeError(w, 500, "internal_error")
				return
			}
			items = append(items, formatObservation(run))
		}
		var next *string
		if page.Next != nil {
			raw, _ := json.Marshal(page.Next)
			v := base64.RawURLEncoding.EncodeToString(raw)
			next = &v
		}
		writeJSON(w, 200, struct {
			Items []observationResponse `json:"items"`
			Next  *string               `json:"next_after"`
		}{items, next})
	})))
	read := func(events bool) http.Handler {
		return RequireAuthentication(human, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if repo == nil {
				writeError(w, 503, "deployment_observations_unavailable")
				return
			}
			id := domain.ObservationID(r.PathValue("observationID"))
			if !identifierPattern.MatchString(string(id)) {
				writeError(w, 404, "not_found")
				return
			}
			p, _ := principalFromContext(r.Context())
			run, err := repo.GetVisibleDeploymentObservation(r.Context(), p.UserID, h.organizationID, id)
			if err != nil {
				writeObservationError(w, err)
				return
			}
			if run.OrganizationID != h.organizationID || run.ID != id {
				writeError(w, 500, "internal_error")
				return
			}
			if !events {
				if r.URL.RawQuery != "" {
					writeError(w, 400, "invalid_observation_query")
					return
				}
				writeJSON(w, 200, formatObservation(run))
				return
			}
			q, err := url.ParseQuery(r.URL.RawQuery)
			if err != nil || !validQuery(q, map[string]bool{"limit": true, "after": true}) {
				writeError(w, 400, "invalid_observation_query")
				return
			}
			limit, err := observationLimit(q.Get("limit"), 100, 200)
			if err != nil {
				writeError(w, 400, "invalid_observation_query")
				return
			}
			start := 0
			if after := q.Get("after"); after != "" {
				found := false
				for i, e := range run.Events {
					if e.EventID == after {
						start = i + 1
						found = true
						break
					}
				}
				if !found {
					writeError(w, 400, "invalid_observation_query")
					return
				}
			}
			items := make([]observationEventResponse, 0)
			end := min(start+limit, len(run.Events))
			for _, e := range run.Events[start:end] {
				items = append(items, formatObservationEvent(e))
			}
			var next *string
			if end < len(run.Events) {
				v := run.Events[end-1].EventID
				next = &v
			}
			writeJSON(w, 200, struct {
				Items []observationEventResponse `json:"items"`
				Next  *string                    `json:"next_after"`
			}{items, next})
		}))
	}
	mux.Handle("GET /v1/deployment-observations/{observationID}", read(false))
	mux.Handle("GET /v1/deployment-observations/{observationID}/events", read(true))
}

func writeObservationError(w http.ResponseWriter, err error) {
	status, code := 500, "internal_error"
	switch {
	case errors.Is(err, domain.ErrAccessDenied):
		status, code = 403, "access_denied"
	case errors.Is(err, domain.ErrNotFound):
		status, code = 404, "not_found"
	case errors.Is(err, domain.ErrObservationIdentityConflict):
		status, code = 409, "run_identity_conflict"
	case errors.Is(err, domain.ErrObservationEventConflict):
		status, code = 409, "event_conflict"
	case errors.Is(err, domain.ErrObservationSequenceConflict):
		status, code = 409, "sequence_conflict"
	case errors.Is(err, domain.ErrConflict):
		status, code = 409, "conflict"
	case errors.Is(err, domain.ErrObservationReleaseMismatch):
		status, code = 422, "release_mismatch"
	case errors.Is(err, domain.ErrInvalidObservation):
		status, code = 422, "invalid_observation"
	case errors.Is(err, domain.ErrObservationLimit):
		status, code = 422, "observation_limit_exceeded"
	}
	writeError(w, status, code)
}
func validQuery(q url.Values, allowed map[string]bool) bool {
	for k, v := range q {
		if !allowed[k] || len(v) != 1 || v[0] == "" || len(v[0]) > 512 {
			return false
		}
	}
	return true
}
func observationLimit(s string, def, max int) (int, error) {
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > max {
		return 0, domain.ErrInvalidObservation
	}
	return n, nil
}
func parseObservationQuery(raw string) (domain.ObservationListQuery, error) {
	var out domain.ObservationListQuery
	q, err := url.ParseQuery(raw)
	if err != nil || !validQuery(q, map[string]bool{"limit": true, "after": true, "service_id": true, "environment_id": true, "destination_type": true, "binding_id": true, "state": true, "kind": true, "source_system": true, "release_id": true, "stale": true, "since": true, "until": true, "release_match": true}) {
		return out, domain.ErrInvalidObservation
	}
	for _, key := range []string{"service_id", "environment_id", "binding_id", "source_system", "release_id"} {
		if v := q.Get(key); v != "" && !identifierPattern.MatchString(v) {
			return out, domain.ErrInvalidObservation
		}
	}
	out.ServiceID = domain.ServiceID(q.Get("service_id"))
	out.EnvironmentID = domain.EnvironmentID(q.Get("environment_id"))
	out.DestinationType = domain.DestinationType(q.Get("destination_type"))
	out.BindingID = domain.DestinationBindingID(q.Get("binding_id"))
	out.State = domain.ObservationResult(q.Get("state"))
	out.Kind = domain.ObservationKind(q.Get("kind"))
	out.SourceSystem = q.Get("source_system")
	out.ReleaseID = domain.ReleaseID(q.Get("release_id"))
	out.ReleaseMatch = domain.ObservationMatch(q.Get("release_match"))
	out.Limit, err = observationLimit(q.Get("limit"), 25, 100)
	if err != nil {
		return out, err
	}
	if v := q.Get("stale"); v != "" {
		if v != "true" && v != "false" {
			return out, domain.ErrInvalidObservation
		}
		b := v == "true"
		out.Stale = &b
	}
	if v := q.Get("since"); v != "" {
		t, e := time.Parse(time.RFC3339Nano, v)
		if e != nil {
			return out, domain.ErrInvalidObservation
		}
		out.Since = &t
	}
	if v := q.Get("until"); v != "" {
		t, e := time.Parse(time.RFC3339Nano, v)
		if e != nil {
			return out, domain.ErrInvalidObservation
		}
		out.Until = &t
	}
	if v := q.Get("after"); v != "" {
		b, e := base64.RawURLEncoding.DecodeString(v)
		var c domain.ObservationCursor
		if e != nil || json.Unmarshal(b, &c) != nil || !identifierPattern.MatchString(string(c.ID)) {
			return out, domain.ErrInvalidObservation
		}
		out.After = &c
	}
	return out, out.Validate()
}
