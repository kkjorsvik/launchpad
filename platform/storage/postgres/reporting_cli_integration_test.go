//go:build integration

package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/reporting"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

type reportingCLIVerifier struct{}

func (reportingCLIVerifier) VerifyRepository(context.Context, string, string) (sourcecontrol.RepositoryVerification, error) {
	return sourcecontrol.RepositoryVerification{}, sourcecontrol.ErrNotConfigured
}
func (reportingCLIVerifier) VerifyCommit(_ context.Context, url, commit string) error {
	if url != "https://github.com/example/catalog" || commit != strings.Repeat("a", 40) {
		return sourcecontrol.ErrCommitUnavailable
	}
	return nil
}
func TestReportingCLIEndToEnd(t *testing.T) {
	f := newLifecycleFixture(t)
	store, ctx, org := f.store, f.ctx, f.organization
	machine, err := store.CreateMachineIdentity(ctx, f.admin.ID, org, "ci reporter")
	if err != nil {
		t.Fatal(err)
	}
	source := domain.MachineSource{System: "woodpecker", Instance: "ci.example.test"}
	if _, err := store.RegisterMachineSource(ctx, f.admin.ID, org, machine.ID, source); err != nil {
		t.Fatal(err)
	}
	register, err := store.CreateMachineGrant(ctx, f.admin.ID, org, machine.ID, domain.MachineScope{Capability: domain.MachineCapabilityRegisterRelease, ServiceID: f.service.ID})
	if err != nil {
		t.Fatal(err)
	}
	observe, err := store.CreateMachineGrant(ctx, f.admin.ID, org, machine.ID, domain.MachineScope{Capability: domain.MachineCapabilityReportDeployment, ServiceID: f.service.ID, EnvironmentID: &f.required.ID})
	if err != nil {
		t.Fatal(err)
	}
	credential, token, err := store.IssueMachineCredential(ctx, f.admin.ID, org, machine.ID, []domain.MachineGrantID{register.ID, observe.ID}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	_, registerOnly, err := store.IssueMachineCredential(ctx, f.admin.ID, org, machine.ID, []domain.MachineGrantID{register.ID}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	_, observeOnly, err := store.IssueMachineCredential(ctx, f.admin.ID, org, machine.ID, []domain.MachineGrantID{observe.ID}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	auth := machineHTTPHumanAuth{admin: f.admin.ID, member: f.requester.ID}
	verifier := reportingCLIVerifier{}
	handler, err := api.NewHandlerWithSourceControl(org, store, auth, verifier)
	if err != nil {
		t.Fatal(err)
	}
	// The API sees ordinary real requests; one report response is deliberately
	// lost *after* the handler commits, to exercise exact CLI replay.
	var dropNext, dropRelease atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.URL.Path == "/v1/deployment-observations" && dropNext.CompareAndSwap(true, false)) || (strings.HasSuffix(r.URL.Path, "/releases") && dropRelease.CompareAndSwap(true, false)) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, r)
			if recorder.Code != 201 {
				t.Errorf("first delivery status=%d", recorder.Code)
			}
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				conn.Close()
			}
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	run := func(credential, input string, want int, args ...string) map[string]json.RawMessage {
		t.Helper()
		var out, diag bytes.Buffer
		lookup := func(k string) (string, bool) {
			switch k {
			case "LAUNCHPAD_MACHINE_CREDENTIAL":
				return credential, true
			case "LAUNCHPAD_API_URL":
				return server.URL, true
			case "CI_COMMIT_SHA":
				return strings.Repeat("a", 40), true
			case "CI_REPO":
				return "owner/site", true
			case "CI_PIPELINE_NUMBER":
				return "123", true
			case "CI_PIPELINE_RERUNS":
				return "1", true
			case "CI_WORKFLOW_NAME":
				return "release", true
			case "CI_PIPELINE_URL":
				return "https://ci.example.test/repos/7/pipeline/123", true
			}
			return "", false
		}
		code := reporting.Run(ctx, append([]string{"--allow-local-http"}, args...), strings.NewReader(input), &out, &diag, lookup)
		if code != want || strings.Contains(out.String(), credential) || strings.Contains(diag.String(), credential) {
			t.Fatalf("report CLI exit=%d want=%d", code, want)
		}
		if code != 0 {
			if out.Len() != 0 || !json.Valid(diag.Bytes()) {
				t.Fatal("invalid error output")
			}
			return nil
		}
		var result map[string]json.RawMessage
		if err := json.Unmarshal(out.Bytes(), &result); err != nil || diag.Len() != 0 {
			t.Fatal("invalid success output", err)
		}
		return result
	}
	value := func(m map[string]json.RawMessage, k string) string {
		t.Helper()
		var v string
		if json.Unmarshal(m[k], &v) != nil {
			t.Fatalf("missing %s", k)
		}
		return v
	}
	self := run(token, "", 0, "identity")
	if value(self, "machine_identity_id") != string(machine.ID) {
		t.Fatal("identity mismatch")
	}
	sources := fmt.Sprintf(`"sources":[{"service_repository_id":%q,"commit":%q}]`, f.link.ID, strings.Repeat("a", 40))
	image := fmt.Sprintf(`{"name":"image","type":"oci-image","digest":"sha256:%s","media_type":"application/vnd.oci.image.manifest.v1+json","locator":{"registry":"registry.example.com","repository":"team/app"}}`, strings.Repeat("c", 64))
	static := fmt.Sprintf(`{"name":"site","type":"static-bundle","digest":"sha256:%s","media_type":"application/zip","locator":{"bucket":"test-bucket","key":"site.zip","version_id":"v1"}}`, strings.Repeat("d", 64))
	release := func(artifacts string) string { return fmt.Sprintf(`{%s,"artifacts":[%s]}`, sources, artifacts) }
	args := []string{"release", "register", "--service", string(f.service.ID), "--input", "-"}
	run(observeOnly, release(image), reporting.ExitAuth, args...)
	run(token, release(image), 0, args...)
	run(token, release(static), 0, args...)
	registered := run(token, release(image+","+static), 0, args...)
	releaseID := value(registered, "id")
	run(token, release(image+","+static), reporting.ExitConflict, args...)
	// A lost release response must not be reported as success. Exact artifact
	// evidence still allows a later observation to correlate without read access.
	lostImage := strings.Replace(image, strings.Repeat("c", 64), strings.Repeat("e", 64), 1)
	dropRelease.Store(true)
	run(token, release(lostImage), reporting.ExitTemporary, args...)
	run(token, release(lostImage), reporting.ExitConflict, args...)
	stored, err := store.LoadRelease(ctx, domain.ReleaseID(releaseID))
	if err != nil || len(stored.Artifacts) != 2 || stored.CreatedByMachineID == nil || *stored.CreatedByMachineID != machine.ID {
		t.Fatal("release not persisted correctly", err)
	}
	binding, err := store.CreateDestinationBinding(ctx, f.admin.ID, org, f.service.ID, f.required.ID, bindingSettings())
	if err != nil {
		t.Fatal(err)
	}
	changed := bindingSettings()
	changed.Locator["service"] = "new-service"
	if _, err := store.ReviseDestinationBinding(ctx, f.admin.ID, org, binding.ID, 1, changed); err != nil {
		t.Fatal(err)
	}
	locator, _ := json.Marshal(bindingSettings().Locator)
	header := func(runID, env, kind string) string {
		return fmt.Sprintf(`{"schema":1,"source":{"system":"woodpecker","instance":"ci.example.test"},"run":{"id":%q,"attempt":1,"job":"deploy"},"kind":%q,"target":{"service":{"id":%q},"environment":{"id":%q}},"release":{"id":%q},"destination":{"type":"aws-ecs","locator":%s},"binding":{"id":%q,"revision":1}}`, runID, kind, f.service.ID, env, releaseID, locator, binding.ID)
	}
	at := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
	event := func(credential, head, command, eid, seq string, want int, extra ...string) map[string]json.RawMessage {
		t.Helper()
		return run(credential, head, want, append([]string{"observation", command, "--header", "-", "--event-id", eid, "--sequence", seq, "--occurred-at", at}, extra...)...)
	}
	byDigest := strings.Replace(header("digest-correlation", string(f.required.ID), "deploy"), fmt.Sprintf(`"release":{"id":%q}`, releaseID), fmt.Sprintf(`"release":{"artifacts":[{"name":"image","type":"oci-image","digest":"sha256:%s"}],"sources":[{"repository_url":%q,"commit":%q}]}`, strings.Repeat("e", 64), f.link.Repository.CanonicalURL, f.release.SourceCommit), 1)
	correlated := event(token, byDigest, "complete", "finish", "1", 0)
	digestRun, err := store.GetDeploymentObservation(ctx, f.admin.ID, org, domain.ObservationID(value(correlated, "observation_id")), 0)
	if err != nil || digestRun.Correlation.ReleaseID == nil || digestRun.Correlation.ReleaseMatch != domain.ObservationMatched {
		t.Fatal("digest-based correlation failed", err)
	}
	lostRelease, err := store.LoadRelease(ctx, *digestRun.Correlation.ReleaseID)
	if err != nil || lostRelease.ImageDigest != "sha256:"+strings.Repeat("e", 64) {
		t.Fatal("wrong release correlated", err)
	}
	// The offline preparation command produces real registration inputs and
	// an immutable Woodpecker reference consumed by the same machine API.
	preparedDir := filepath.Join(t.TempDir(), "prepared")
	target := fmt.Sprintf(`{"artifact":%s,"service_repository_id":%q,"header":{"schema":1,"source":{"system":"woodpecker","instance":"ci.example.test"},"kind":"deploy","target":{"service":{"id":%q},"environment":{"id":%q}},"destination":{"type":"aws-ecs","locator":%s},"binding":{"id":%q,"revision":1}}}`, image, f.link.ID, f.service.ID, f.required.ID, locator, binding.ID)
	preparedDigest := "sha256:" + strings.Repeat("f", 64)
	run(token, target, 0, "prepare", "woodpecker", "--target", "-", "--output", preparedDir, "--digest", preparedDigest)
	preparedRelease, err := os.ReadFile(filepath.Join(preparedDir, "release.json"))
	if err != nil {
		t.Fatal(err)
	}
	preparedHeader, err := os.ReadFile(filepath.Join(preparedDir, "header.json"))
	if err != nil {
		t.Fatal(err)
	}
	newRelease := run(token, string(preparedRelease), 0, args...)
	// As the wrapper does, use known artifact/source claims rather than the
	// registration response to form the immutable observation header.
	prepared := strings.TrimSuffix(strings.TrimSpace(string(preparedHeader)), "}") + fmt.Sprintf(`,"release":{"artifacts":[{"name":"image","type":"oci-image","digest":%q}],"sources":[{"commit":%q}]}}`, preparedDigest, strings.Repeat("a", 40))
	dropNext.Store(true)
	prepStart := event(token, prepared, "start", "start", "1", 0)
	if string(prepStart["replayed"]) != "true" {
		t.Fatal("prepared observation not replayed")
	}
	prepFinish := event(token, prepared, "complete", "finish", "2", 0)
	preparedRun, err := store.GetDeploymentObservation(ctx, f.admin.ID, org, domain.ObservationID(value(prepFinish, "observation_id")), 0)
	if err != nil || preparedRun.Reported.Pipeline == nil || preparedRun.Reported.Pipeline.URL != "https://ci.example.test/repos/7/pipeline/123" || preparedRun.Reported.Attempt != 2 || preparedRun.Correlation.ReleaseID == nil || string(*preparedRun.Correlation.ReleaseID) != value(newRelease, "id") {
		t.Fatal("Woodpecker reference or correlation not preserved", err)
	}
	successful := header("success", string(f.required.ID), "deploy")
	event(registerOnly, successful, "start", "start", "1", reporting.ExitAuth)
	event(token, header("bad", string(f.independent.ID), "deploy"), "start", "start", "1", reporting.ExitAuth)
	dropNext.Store(true)
	started := event(token, successful, "start", "start", "1", 0)
	if string(started["replayed"]) != "true" {
		t.Fatal("lost response was not replayed")
	}
	event(token, successful, "progress", "progress", "2", 0, "--stage", "rollout")
	finished := event(token, successful, "complete", "finish", "3", 0)
	if value(finished, "state") != "succeeded" {
		t.Fatal("success state")
	}
	if string(event(token, successful, "complete", "finish", "3", 0)["replayed"]) != "true" {
		t.Fatal("explicit replay")
	}
	event(token, successful, "fail", "finish", "3", reporting.ExitConflict, "--failure-code", "health")
	failed := header("failed", string(f.required.ID), "deploy")
	event(token, failed, "start", "start", "1", 0)
	if value(event(token, failed, "fail", "failed", "2", 0, "--failure-code", "health"), "state") != "failed" {
		t.Fatal("failure not reported")
	}
	rolled := header("rolled", string(f.required.ID), "deploy")
	// Advanced input retains exact structured JSON for an immutable batch.
	batch := strings.TrimSuffix(rolled, "}") + fmt.Sprintf(`,"events":[{"event_id":"start","sequence":1,"kind":"started","occurred_at":%q,"data":{}},{"event_id":"rollback","sequence":2,"kind":"finished","occurred_at":%q,"data":{"result":"rolled_back","destination_effect":"restored","failure":{"code":"health"},"rollback":{"attempted":true,"verified":true}}}]}`, at, at)
	rollback := run(token, batch, 0, "observation", "submit", "--input", "-")
	if value(rollback, "state") != "rolled_back" {
		t.Fatal("rollback not reported")
	}
	run(token, batch, 0, "observation", "submit", "--input", "-")
	obs, err := store.GetDeploymentObservation(ctx, f.admin.ID, org, domain.ObservationID(value(finished, "observation_id")), 0)
	if err != nil || len(obs.Events) != 3 || obs.Correlation.ReleaseID == nil || *obs.Correlation.ReleaseID != stored.ID || obs.Correlation.Binding == nil || obs.Correlation.Binding.Revision != 1 || obs.Correlation.BindingMatch != domain.ObservationMatched {
		t.Fatal("historical correlation not preserved", err)
	}
	if _, err := store.RevokeMachineCredential(ctx, f.admin.ID, org, machine.ID, credential.ID); err != nil {
		t.Fatal(err)
	}
	run(token, "", reporting.ExitAuth, "identity")
}
