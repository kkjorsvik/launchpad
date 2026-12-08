package reporting

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/machineidentity"
)

func tokenFor(t *testing.T) (string, string) {
	t.Helper()
	const id = "mcred_01234567-89ab-cdef-0123-456789abcdef"
	token, _, err := machineidentity.Generate(id)
	if err != nil {
		t.Fatal(err)
	}
	return token, id
}
func invoke(ctx context.Context, url, token, input string, args ...string) (int, string, string) {
	var out, diagnostic bytes.Buffer
	lookup := func(key string) (string, bool) {
		switch key {
		case credentialEnv:
			return token, true
		case "LAUNCHPAD_API_URL":
			return url, true
		}
		return "", false
	}
	args = append([]string{"--allow-local-http"}, args...)
	code := Run(ctx, args, strings.NewReader(input), &out, &diagnostic, lookup)
	return code, out.String(), diagnostic.String()
}
func wantResult(t *testing.T, code int, out, diagnostic string, want int, token string) {
	t.Helper()
	if code != want || strings.Contains(out, token) || strings.Contains(diagnostic, token) || strings.Contains(out, strings.Split(token, ".")[2]) || strings.Contains(diagnostic, strings.Split(token, ".")[2]) {
		t.Fatalf("exit %d want %d or credential exposed", code, want)
	}
	if code == 0 {
		if !json.Valid([]byte(out)) || diagnostic != "" {
			t.Fatal("invalid success output")
		}
	} else {
		if out != "" || !json.Valid([]byte(diagnostic)) {
			t.Fatal("invalid failure output")
		}
	}
}

func TestIdentityAndTransport(t *testing.T) {
	token, id := tokenFor(t)
	var requests atomic.Int32
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/v1/machine/self" || r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("incorrect identity request")
			w.WriteHeader(400)
			return
		}
		fmt.Fprintf(w, `{"machine_identity_id":"machine-1","organization_id":"org","credential_id":%q,"authentication_method":"opaque-credential","source":{"system":"ci","instance":"test"},"extra":"ignored"}`, id)
	})
	srv := httptest.NewServer(h)
	defer srv.Close()
	code, out, diag := invoke(t.Context(), srv.URL, token, "", "identity")
	wantResult(t, code, out, diag, 0, token)
	if strings.Contains(out, "extra") {
		t.Fatal("unrecognized response field printed")
	}
	for _, u := range []string{"http://localhost:8080", "http://example.com", "https://example.com/path", "https://user:pass@example.com", "https://example.com?x=y", "https://example.com#frag"} {
		code, out, diag = invoke(t.Context(), u, token, "", "--retries=0", "identity")
		wantResult(t, code, out, diag, ExitUsage, token)
	}
	var stdout, stderr bytes.Buffer
	code = Run(t.Context(), []string{"--url", srv.URL, "identity"}, strings.NewReader(""), &stdout, &stderr, func(k string) (string, bool) { return token, k == credentialEnv })
	if code != ExitUsage || requests.Load() != 1 {
		t.Fatal("plaintext not explicitly permitted")
	}
	tlsSrv := httptest.NewTLSServer(h)
	defer tlsSrv.Close()
	code, out, diag = invoke(t.Context(), tlsSrv.URL, token, "", "--retries=0", "identity")
	wantResult(t, code, out, diag, ExitTemporary, token)
	// The production transport uses normal trust roots, never skips validation.
}
func TestRedirectAndRedaction(t *testing.T) {
	token, _ := tokenFor(t)
	var downstream atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { downstream.Add(1) }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	code, out, diag := invoke(t.Context(), server.URL, token, "", "identity")
	wantResult(t, code, out, diag, ExitInternal, token)
	if downstream.Load() != 0 {
		t.Fatal("redirect followed")
	}
	refl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		fmt.Fprintf(w, `{"error":%q}`, token)
	}))
	defer refl.Close()
	code, out, diag = invoke(t.Context(), refl.URL, token, "", "identity")
	wantResult(t, code, out, diag, ExitAuth, token)
	if diag != "{\"error\":\"api_error\"}\n" {
		t.Fatal("unsafe error mapping")
	}
	leak := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, `{"extra":%q}`, token) }))
	defer leak.Close()
	code, out, diag = invoke(t.Context(), leak.URL, token, "", "identity")
	wantResult(t, code, out, diag, ExitInternal, token)
	code, out, diag = invoke(t.Context(), leak.URL, token, fmt.Sprintf(`{"image_digest":%q}`, token), "release", "register", "--service", "svc", "--input", "-")
	wantResult(t, code, out, diag, ExitUsage, token)
	code, out, diag = invoke(t.Context(), leak.URL, token, "", "--credential", token, "identity")
	wantResult(t, code, out, diag, ExitUsage, token)
}

func TestObservationCommandsAndReplay(t *testing.T) {
	token, _ := tokenFor(t)
	var calls atomic.Int32
	var prior []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		n := calls.Add(1)
		if n == 1 {
			prior = append([]byte(nil), raw...)
			w.WriteHeader(503)
			fmt.Fprint(w, `{"error":"deployment_observations_unavailable"}`)
			return
		}
		if n == 2 && !bytes.Equal(raw, prior) {
			t.Error("retry body changed")
		}
		var request struct {
			Events []struct {
				EventID  string         `json:"event_id"`
				Sequence int32          `json:"sequence"`
				Kind     string         `json:"kind"`
				Data     map[string]any `json:"data"`
			} `json:"events"`
			Binding map[string]any `json:"binding"`
		}
		if json.Unmarshal(raw, &request) != nil || len(request.Events) != 1 || request.Binding["revision"] != float64(1) {
			t.Error("invalid event request")
			w.WriteHeader(400)
			return
		}
		e := request.Events[0]
		state := "in_progress"
		if e.Kind == "finished" {
			state, _ = e.Data["result"].(string)
		}
		outcome := "accepted"
		if n == 2 {
			outcome = "replayed"
		} else {
			w.WriteHeader(201)
		}
		fmt.Fprintf(w, `{"observation":{"id":"obs-1","derived":{"state":%q}},"events":[{"event_id":%q,"sequence":%d,"outcome":%q}]}`, state, e.EventID, e.Sequence, outcome)
	}))
	defer srv.Close()
	header := `{"schema":1,"binding":{"id":"binding-1","revision":1},"run":{"id":"run-1","reference":{"repository":"owner/repo","number":"42","url":"https://ci.example.test/repos/1/pipeline/42"}}}`
	for _, scenario := range []struct {
		command string
		extra   []string
		state   string
	}{
		{"start", nil, "in_progress"}, {"progress", []string{"--stage", "rollout"}, "in_progress"}, {"complete", nil, "succeeded"}, {"complete", []string{"--effect", "unchanged"}, "no_change"}, {"fail", []string{"--failure-code", "health"}, "failed"}, {"rollback", []string{"--failure-code", "health"}, "rolled_back"},
	} {
		args := []string{"observation", scenario.command, "--header", "-", "--event-id", "event-1", "--sequence", "1", "--occurred-at", "2026-12-02T10:00:00Z"}
		args = append(args, scenario.extra...)
		code, out, diag := invoke(t.Context(), srv.URL, token, header, args...)
		wantResult(t, code, out, diag, 0, token)
		var resp observationOutput
		if json.Unmarshal([]byte(out), &resp) != nil || resp.State != scenario.state || resp.ObservationID != "obs-1" {
			t.Fatal("unexpected derived state")
		}
		if scenario.command == "start" && !resp.Replayed {
			t.Fatal("missing replay marker")
		}
	}
	if calls.Load() != 7 {
		t.Fatal("unexpected retry count")
	}
	code, out, diag := invoke(t.Context(), srv.URL, token, `{"events":[]}`, "observation", "start", "--header", "-", "--event-id", "same", "--sequence", "1", "--occurred-at", "2026-12-02T10:00:00Z")
	wantResult(t, code, out, diag, ExitInvalid, token)
}

func TestReleaseDuplicateAndUncertainOutcome(t *testing.T) {
	token, _ := tokenFor(t)
	for _, scenario := range []struct {
		status, want int
		response     string
	}{
		{201, 0, `{"id":"rel-1","service_id":"svc"}`},
		{409, ExitConflict, `{"error":"conflict"}`},
		{503, ExitTemporary, `{"error":"machine_releases_unavailable"}`},
		{201, ExitTemporary, `{"id":"rel-1","service_id":"other"}`},
	} {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.URL.Path != "/v1/machine/services/svc/releases" || r.Method != "POST" {
				t.Error("incorrect release route")
			}
			w.WriteHeader(scenario.status)
			fmt.Fprint(w, scenario.response)
		}))
		code, out, diag := invoke(t.Context(), srv.URL, token, `{"image_digest":"synthetic"}`, "release", "register", "--service", "svc", "--input", "-")
		srv.Close()
		wantResult(t, code, out, diag, scenario.want, token)
		if calls.Load() != 1 {
			t.Fatal("unsafe release retry")
		}
	}
}

func TestCancellationTimeoutAndRateLimit(t *testing.T) {
	token, _ := tokenFor(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	}))
	defer srv.Close()
	code, out, diag := invoke(t.Context(), srv.URL, token, "", "--timeout=100ms", "--retries=1", "identity")
	wantResult(t, code, out, diag, ExitTemporary, token)
	if calls.Load() != 2 {
		t.Fatal("timeout retry not bounded")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	code, out, diag = invoke(ctx, srv.URL, token, "", "identity")
	wantResult(t, code, out, diag, ExitCanceled, token)
	rate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(429)
		fmt.Fprint(w, `{"error":"rate_limited"}`)
	}))
	defer rate.Close()
	code, out, diag = invoke(t.Context(), rate.URL, token, "", "identity")
	wantResult(t, code, out, diag, ExitTemporary, token)
}

func TestNetworkDisconnectRetry(t *testing.T) {
	token, id := tokenFor(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 || r.Method == "POST" {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				conn.Close()
			}
			return
		}
		fmt.Fprintf(w, `{"machine_identity_id":"machine-1","organization_id":"org","credential_id":%q,"authentication_method":"opaque-credential","source":{"system":"ci","instance":"test"}}`, id)
	}))
	defer srv.Close()
	code, out, diag := invoke(t.Context(), srv.URL, token, "", "identity")
	wantResult(t, code, out, diag, 0, token)
	if calls.Load() != 2 {
		t.Fatal("identity retry missing")
	}
	code, out, diag = invoke(t.Context(), srv.URL, token, `{}`, "release", "register", "--service", "svc", "--input", "-")
	wantResult(t, code, out, diag, ExitTemporary, token)
	if calls.Load() != 3 || !strings.Contains(diag, "release_outcome_unknown") {
		t.Fatal("ambiguous release retried")
	}
}

func TestReleaseRateLimitedBeforeWrite(t *testing.T) {
	token, _ := tokenFor(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(429)
			fmt.Fprint(w, `{"error":"rate_limited"}`)
			return
		}
		w.WriteHeader(201)
		fmt.Fprint(w, `{"id":"rel","service_id":"svc"}`)
	}))
	defer srv.Close()
	code, out, diag := invoke(t.Context(), srv.URL, token, `{}`, "release", "register", "--service", "svc", "--input", "-")
	wantResult(t, code, out, diag, 0, token)
	if calls.Load() != 2 {
		t.Fatal("pre-write rate limit not retried")
	}
}

func TestInputBoundsAndEscapedCredential(t *testing.T) {
	token, _ := tokenFor(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer srv.Close()
	for _, test := range []struct {
		input string
		args  []string
		exit  int
	}{
		{strings.Repeat(" ", releaseLimit+1), []string{"release", "register", "--service", "svc", "--input", "-"}, ExitInvalid},
		{strings.Repeat(" ", observationLimit+1), []string{"observation", "submit", "--input", "-"}, ExitInvalid},
		{`{}` + strings.Repeat(" ", legacyReleaseLimit), []string{"release", "register", "--service", "svc", "--input", "-"}, ExitInvalid},
		{`{} {}`, []string{"observation", "submit", "--input", "-"}, ExitInvalid},
		{fmt.Sprintf(`{"value":"\u%04x%s","value":"ignored"}`, token[0], token[1:]), []string{"observation", "submit", "--input", "-"}, ExitUsage},
	} {
		code, out, diag := invoke(t.Context(), srv.URL, token, test.input, test.args...)
		wantResult(t, code, out, diag, test.exit, token)
	}
	if calls.Load() != 0 {
		t.Fatal("invalid input sent")
	}
}

func TestVersionDoesNotReadCredentials(t *testing.T) {
	var out, diag bytes.Buffer
	lookup := func(string) (string, bool) { t.Fatal("version read the environment"); return "", false }
	if code := Run(t.Context(), []string{"version"}, strings.NewReader(""), &out, &diag, lookup); code != 0 || diag.Len() != 0 || !json.Valid(out.Bytes()) {
		t.Fatal("invalid version output")
	}
}
