package worker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testToken = "worker-test-token-that-is-at-least-32-bytes"

func TestRunOnceValidatesThenRecordsCloudExecutionDisabled(t *testing.T) {
	claimCount := 0
	completeCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			t.Fatalf("unexpected authorization header: %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/internal/v1/jobs/claim":
			claimCount++
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(ClaimedJob{ID: "job_123", RequestID: "req_123", Attempt: 1,
				LeaseToken: strings.Repeat("a", 64), LeaseExpiresAt: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano),
				ServiceID: "svc_123", EnvironmentID: "env_123", ReleaseID: "rel_123",
				SourceCommit: strings.Repeat("b", 40), ImageDigest: "sha256:" + strings.Repeat("c", 64)})
		case "/internal/v1/jobs/job_123/complete":
			completeCount++
			var input map[string]string
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Fatalf("decode completion: %v", err)
			}
			if input["outcome"] != "failed" || input["outcome_code"] != "cloud_execution_disabled" {
				t.Fatalf("worker must report a truthful disabled outcome, got %#v", input)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"job_id":"job_123","status":"failed"}`))
		default:
			t.Errorf("unexpected request path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := NewClient(server.URL, testToken, "local-worker")
	if err != nil {
		t.Fatal(err)
	}
	result, err := RunOnce(context.Background(), client)
	if err != nil {
		t.Fatal(err)
	}
	if result.JobID != "job_123" || result.Status != "failed" || result.OutcomeCode != "cloud_execution_disabled" {
		t.Fatalf("unexpected result: %#v", result)
	}
	if claimCount != 1 || completeCount != 1 {
		t.Fatalf("expected one claim and one completion, got %d and %d", claimCount, completeCount)
	}
}

func TestRunOnceFailsInvalidReleaseMetadataWithoutSuccess(t *testing.T) {
	var outcomeCode string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/v1/jobs/claim" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(ClaimedJob{ID: "job_123", RequestID: "req_123", Attempt: 1,
				LeaseToken: strings.Repeat("a", 64), LeaseExpiresAt: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano),
				ServiceID: "svc_123", EnvironmentID: "env_123", ReleaseID: "rel_123",
				SourceCommit: "short", ImageDigest: "not-a-digest"})
			return
		}
		var input map[string]string
		_ = json.NewDecoder(r.Body).Decode(&input)
		outcomeCode = input["outcome_code"]
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"job_id":"job_123","status":"failed"}`))
	}))
	defer server.Close()
	client, err := NewClient(server.URL, testToken, "local-worker")
	if err != nil {
		t.Fatal(err)
	}
	result, err := RunOnce(context.Background(), client)
	if err == nil || result.Status != "failed" || outcomeCode != "invalid_release_metadata" {
		t.Fatalf("expected invalid metadata to be recorded as failed, result=%#v code=%q err=%v", result, outcomeCode, err)
	}
}

func TestRunOnceEmptyQueueDoesNotComplete(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, testToken, "local-worker")
	if err != nil {
		t.Fatal(err)
	}
	result, err := RunOnce(context.Background(), client)
	if err != nil || result.Status != "queue_empty" {
		t.Fatalf("expected empty queue result, got %#v, %v", result, err)
	}
}

func TestNewClientRejectsNonLoopbackAPI(t *testing.T) {
	if _, err := NewClient("https://example.com", testToken, "local-worker"); err == nil {
		t.Fatal("expected non-loopback API URL to be rejected")
	}
	if _, err := NewClient("http://localhost:8766", testToken, "local-worker"); err == nil {
		t.Fatal("expected a hostname to be rejected in favor of an explicit loopback IP")
	}
}

func TestClientDoesNotFollowAPIRedirects(t *testing.T) {
	redirectTargetHit := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectTargetHit = true
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/internal/v1/jobs/claim", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, testToken, "local-worker")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Claim(context.Background()); err == nil {
		t.Fatal("expected redirected claim to fail")
	}
	if redirectTargetHit {
		t.Fatal("worker followed API redirect and sent a request to another endpoint")
	}
}
