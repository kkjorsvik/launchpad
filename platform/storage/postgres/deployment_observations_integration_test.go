//go:build integration

package postgres

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/machineidentity"
	"github.com/kkjorsvik/launchpad/platform/observations"
)

func observationFixture(t *testing.T) (*lifecycleFixture, domain.MachinePrincipal, domain.ObservationHeader) {
	t.Helper()
	f := newLifecycleFixture(t)
	s := f.store
	ctx := f.ctx
	m, err := s.CreateMachineIdentity(ctx, f.admin.ID, f.organization, "reporter")
	if err != nil {
		t.Fatal(err)
	}
	source := domain.MachineSource{System: "github-actions", Instance: "github.com"}
	if _, err := s.RegisterMachineSource(ctx, f.admin.ID, f.organization, m.ID, source); err != nil {
		t.Fatal(err)
	}
	g, err := s.CreateMachineGrant(ctx, f.admin.ID, f.organization, m.ID, domain.MachineScope{Capability: domain.MachineCapabilityReportDeployment, ServiceID: f.service.ID, EnvironmentID: &f.required.ID})
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := s.IssueMachineCredential(ctx, f.admin.ID, f.organization, m.ID, []domain.MachineGrantID{g.ID}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.AuthenticateMachineCredential(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	h := domain.ObservationHeader{Source: source, ExternalRunID: "run-1", Attempt: 1, ServiceID: f.service.ID, EnvironmentID: f.required.ID, Kind: domain.ObservationDeploy,
		Release:     domain.ObservedRelease{Artifacts: []domain.ObservedArtifact{{Name: "image", Type: domain.ArtifactOCIImage, Digest: f.release.ImageDigest}}, Sources: []domain.ObservedSource{{RepositoryURL: f.link.Repository.CanonicalURL, Commit: f.release.SourceCommit}}},
		Destination: domain.ObservedDestination{Type: domain.DestinationECS, Locator: bindingSettings().Locator}}
	return f, p, h
}
func observedEvent(id string, seq int32, kind domain.ObservationEventKind, at time.Time, data domain.ObservationEventData) domain.ObservationEventInput {
	return domain.ObservationEventInput{EventID: id, Sequence: seq, Kind: kind, OccurredAt: at, Data: data}
}
func TestObservationIngestLifecycle(t *testing.T) {
	f, p, h := observationFixture(t)
	s := f.store
	ctx := f.ctx
	binding, err := s.CreateDestinationBinding(ctx, f.admin.ID, f.organization, f.service.ID, f.required.ID, bindingSettings())
	if err != nil {
		t.Fatal(err)
	}
	h.Binding = &domain.ObservationBindingReference{ID: binding.ID, Revision: 1}
	changed := bindingSettings()
	changed.Locator["service"] = "new-service"
	if _, err := s.ReviseDestinationBinding(ctx, f.admin.ID, f.organization, binding.ID, 1, changed); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Hour)
	finished := observedEvent("finished", 3, domain.ObservationFinished, at, domain.ObservationEventData{Result: domain.ObservationSucceeded, Effect: domain.EffectChanged})
	r, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{finished})
	if err != nil {
		t.Fatal(err)
	}
	if r.Run.Derived.State != domain.ObservationSucceeded || r.Run.Correlation.ReleaseID == nil || *r.Run.Correlation.ReleaseID != f.release.ID || r.Run.Correlation.ReleaseMatch != domain.ObservationMatched || len(r.Run.Correlation.ArtifactIDs) != 1 || r.Run.Correlation.Binding == nil || r.Run.Correlation.Binding.Revision != 1 || r.Run.Correlation.BindingMatch != domain.ObservationMatched || r.Run.Verified.Performed || r.Run.AuthorizationAssessment != "not_evaluated" {
		t.Fatalf("run=%+v", r.Run)
	}
	replay, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{finished})
	if err != nil || len(replay.ReplayedEventIDs) != 1 || len(replay.AcceptedEventIDs) != 0 || replay.Run.ID != r.Run.ID || !replay.Run.Events[0].ReceivedAt.Equal(r.Run.Events[0].ReceivedAt) {
		t.Fatalf("replay=%+v err=%v", replay, err)
	}
	conflict := finished
	conflict.Data.Result = domain.ObservationFailed
	conflict.Data.Effect = domain.EffectUnknown
	conflict.Data.FailureCode = "health"
	if _, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{conflict}); !errors.Is(err, domain.ErrObservationEventConflict) {
		t.Fatalf("event conflict=%v", err)
	}
	conflict.EventID = "other"
	if _, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{conflict}); !errors.Is(err, domain.ErrObservationSequenceConflict) {
		t.Fatalf("sequence conflict=%v", err)
	}
	start := observedEvent("start", 1, domain.ObservationStarted, at.Add(-time.Minute), domain.ObservationEventData{})
	progress := observedEvent("progress", 2, domain.ObservationProgress, at, domain.ObservationEventData{Stage: "rollout"})
	if _, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{start, conflict}); !errors.Is(err, domain.ErrObservationSequenceConflict) {
		t.Fatalf("batch conflict=%v", err)
	}
	current, err := s.GetDeploymentObservation(ctx, f.admin.ID, f.organization, r.Run.ID, 0)
	if err != nil || len(current.Events) != 1 {
		t.Fatal("partial conflict batch persisted")
	}
	updated, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{progress, start})
	if err != nil || len(updated.Run.Events) != 3 || updated.Run.Derived.State != domain.ObservationSucceeded {
		t.Fatalf("late events=%+v err=%v", updated, err)
	}
	conflict.Sequence = 4
	disputed, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{conflict})
	if err != nil || disputed.Run.Derived.State != domain.ObservationDisputed || disputed.Run.Derived.Terminal.EventID != "finished" {
		t.Fatalf("dispute=%+v err=%v", disputed, err)
	}
	badHeader := h
	badHeader.Binding = &domain.ObservationBindingReference{ID: binding.ID, Revision: 2}
	if _, err := s.IngestDeploymentObservation(ctx, p, badHeader, []domain.ObservationEventInput{finished}); !errors.Is(err, domain.ErrObservationIdentityConflict) {
		t.Fatalf("header conflict=%v", err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE deployment_observations SET release_match='unmatched' WHERE id=$1`, r.Run.ID); err == nil {
		t.Fatal("run mutable")
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM deployment_observation_events WHERE run_id=$1`, r.Run.ID); err == nil {
		t.Fatal("events deletable")
	}
	if _, err := s.pool.Exec(ctx, `UPDATE deployment_observation_events SET sequence=50 WHERE run_id=$1`, r.Run.ID); err == nil {
		t.Fatal("events mutable")
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE target_id=$1 AND actor_kind='machine' AND machine_actor_id=$2 AND machine_credential_actor_id=$3`, r.Run.ID, p.MachineIdentityID, p.CredentialID).Scan(&count); err != nil || count != 3 {
		t.Fatalf("audit count=%d err=%v", count, err)
	}
	if _, err := s.GetDeploymentObservation(ctx, f.requester.ID, f.organization, r.Run.ID, 0); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("unauthorized read=%v", err)
	}
	foreign := p
	foreign.OrganizationID = "other"
	if _, err := s.IngestDeploymentObservation(ctx, foreign, h, []domain.ObservationEventInput{finished}); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("foreign ingest=%v", err)
	}
	wrongScope := h
	wrongScope.EnvironmentID = f.independent.ID
	if _, err := s.IngestDeploymentObservation(ctx, p, wrongScope, []domain.ObservationEventInput{finished}); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("wrong environment=%v", err)
	}
	wrongSource := h
	wrongSource.Source.Instance = "other"
	if _, err := s.IngestDeploymentObservation(ctx, p, wrongSource, []domain.ObservationEventInput{finished}); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("wrong source=%v", err)
	}
	if _, err := s.DisableMachineIdentity(ctx, f.admin.ID, f.organization, p.MachineIdentityID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{finished}); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("disabled replay=%v", err)
	}
}

func TestObservationUnmatchedAndConcurrentIngest(t *testing.T) {
	f, p, h := observationFixture(t)
	s := f.store
	ctx := f.ctx
	h.Release = domain.ObservedRelease{Artifacts: []domain.ObservedArtifact{{Name: "image", Type: domain.ArtifactOCIImage, Digest: "sha256:" + strings.Repeat("c", 64)}}}
	at := time.Now().UTC()
	e := observedEvent("begin", 1, domain.ObservationStarted, at, domain.ObservationEventData{})
	var wg sync.WaitGroup
	results := make(chan domain.ObservationIngestResult, 2)
	errs := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			r, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{e})
			results <- r
			errs <- err
		})
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var id domain.ObservationID
	accepted, replayed := 0, 0
	for r := range results {
		if id != "" && id != r.Run.ID {
			t.Fatal("duplicate run")
		}
		id = r.Run.ID
		accepted += len(r.AcceptedEventIDs)
		replayed += len(r.ReplayedEventIDs)
		if r.Run.Correlation.ReleaseMatch != domain.ObservationUnmatched || r.Run.Correlation.BindingMatch != domain.ObservationNoBinding || r.Run.Correlation.ReleaseID != nil {
			t.Fatalf("unexpected match=%+v", r.Run.Correlation)
		}
	}
	if accepted != 1 || replayed != 1 {
		t.Fatalf("accepted=%d replayed=%d", accepted, replayed)
	}
	list, err := s.ListDeploymentObservations(ctx, f.admin.ID, f.organization, f.service.ID, f.required.ID, 10, 0)
	if err != nil || len(list) != 1 || list[0].ID != id {
		t.Fatalf("observation list failed: %v", err)
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM releases WHERE organization_id=$1`, f.organization).Scan(&count); err != nil || count != 1 {
		t.Fatal("auto-registered release")
	}
	if _, err := s.pool.Exec(ctx, `CREATE FUNCTION fail_observation_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='deployment_observation.run.finished' THEN RAISE EXCEPTION 'audit canary'; END IF; RETURN NEW; END; $$; CREATE TRIGGER fail_observation_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_observation_audit()`); err != nil {
		t.Fatal(err)
	}
	beforeReport, err := s.GetMachineIdentity(ctx, f.admin.ID, f.organization, p.MachineIdentityID)
	if err != nil || beforeReport.LastReportedAt == nil {
		t.Fatal("missing accepted report diagnostic", err)
	}
	terminal := observedEvent("failed", 2, domain.ObservationFinished, at, domain.ObservationEventData{Result: domain.ObservationFailed, Effect: domain.EffectUnknown, FailureCode: "rollback_failed", Rollback: &domain.ObservationRollbackClaim{Attempted: true}})
	if _, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{terminal}); err == nil || strings.Contains(err.Error(), "audit canary") {
		t.Fatalf("unsafe audit failure=%v", err)
	}
	r, err := s.GetDeploymentObservation(ctx, f.admin.ID, f.organization, id, time.Nanosecond)
	if err != nil || len(r.Events) != 1 || r.Derived.State != domain.ObservationInProgress || !r.Derived.Stale {
		t.Fatalf("rollback or stale=%+v err=%v", r, err)
	}
	afterReport, err := s.GetMachineIdentity(ctx, f.admin.ID, f.organization, p.MachineIdentityID)
	if err != nil || afterReport.LastReportedAt == nil || !afterReport.LastReportedAt.Equal(*beforeReport.LastReportedAt) {
		t.Fatal("failed audit advanced diagnostics", err)
	}
	h.ExternalRunID = "new-run"
	if _, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{terminal}); err == nil {
		t.Fatal("initial terminal without audit accepted")
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM deployment_observations WHERE organization_id=$1`, f.organization).Scan(&count); err != nil || count != 1 {
		t.Fatal("partial run persisted")
	}
}

func TestObservationTypedCorrelationAndRollback(t *testing.T) {
	f, p, h := observationFixture(t)
	s := f.store
	ctx := f.ctx
	digest := "sha256:" + strings.Repeat("d", 64)
	typed, err := s.CreateReleaseWithArtifacts(ctx, f.admin.ID, f.organization, f.service.ID, "", []domain.ReleaseSourceRegistration{{ServiceRepositoryID: f.link.ID, Commit: f.release.SourceCommit}}, []domain.ArtifactSpec{{Name: "site", Type: domain.ArtifactStaticBundle, Digest: digest, MediaType: "application/zip", Locator: map[string]string{"bucket": "test-bucket", "key": "site.zip", "version_id": "v1"}}})
	if err != nil {
		t.Fatal(err)
	}
	h.Release = domain.ObservedRelease{ID: typed.ID, Artifacts: []domain.ObservedArtifact{{Name: "site", Type: domain.ArtifactStaticBundle, Digest: digest}}, Sources: h.Release.Sources}
	settings := s3BindingSettings()
	settings.Enabled = false
	binding, err := s.CreateDestinationBinding(ctx, f.admin.ID, f.organization, f.service.ID, f.required.ID, settings)
	if err != nil {
		t.Fatal(err)
	}
	h.Destination = domain.ObservedDestination{Type: domain.DestinationS3, Locator: settings.Locator}
	at := time.Now().UTC()
	started := observedEvent("start", 1, domain.ObservationStarted, at, domain.ObservationEventData{})
	r, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{started})
	if err != nil || r.Run.Correlation.ReleaseID == nil || *r.Run.Correlation.ReleaseID != typed.ID || r.Run.Correlation.ReleaseMatch != domain.ObservationMatched || !r.Run.Correlation.BindingDisabled || r.Run.Correlation.BindingMatch != domain.ObservationMatched {
		t.Fatalf("typed correlation=%+v err=%v", r.Run.Correlation, err)
	}
	replacement := bindingSettings()
	if _, err := s.ReviseDestinationBinding(ctx, f.admin.ID, f.organization, binding.ID, 1, replacement); err != nil {
		t.Fatal(err)
	}
	previous := domain.ObservedRelease{ID: f.release.ID}
	result := observedEvent("rollback", 2, domain.ObservationFinished, at, domain.ObservationEventData{Result: domain.ObservationRolledBack, Effect: domain.EffectRestored, FailureCode: "health", Rollback: &domain.ObservationRollbackClaim{Attempted: true, Verified: true}, ResultingRelease: &previous})
	rolled, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{result})
	if err != nil || rolled.Run.Derived.State != domain.ObservationRolledBack || rolled.Run.Correlation.Binding.Revision != 1 || rolled.Run.Derived.Terminal == nil || !rolled.Run.Derived.Terminal.BindingChanged || rolled.Run.Verified.Performed {
		t.Fatalf("rollback=%+v err=%v", rolled.Run, err)
	}
	h.ExternalRunID = "different-run"
	h.Kind = domain.ObservationRollback
	// An implicit binding at first receipt is the current revision, but a
	// mismatched reported destination remains independent.
	manual, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{started})
	if err != nil || manual.Run.Correlation.Binding.Revision != 2 || manual.Run.Correlation.BindingMatch != domain.ObservationMismatch {
		t.Fatalf("manual rollback=%+v err=%v", manual.Run.Correlation, err)
	}
	h.ExternalRunID = "bad-release"
	h.Release.Artifacts[0].Digest = "sha256:" + strings.Repeat("e", 64)
	if _, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{started}); !errors.Is(err, domain.ErrObservationReleaseMismatch) {
		t.Fatalf("explicit release mismatch=%v", err)
	}
	h.ExternalRunID = "bad-binding"
	h.Release.Artifacts[0].Digest = digest
	h.Binding = &domain.ObservationBindingReference{ID: binding.ID, Revision: 999}
	if _, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{started}); !errors.Is(err, domain.ErrInvalidObservation) {
		t.Fatalf("unknown explicit revision=%v", err)
	}
	const foreign domain.OrganizationID = "org_other"
	if _, err := s.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES ($1,'other','Other','active',now())`, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at) VALUES ('foreign-admin',$1,$2,'admin','active',now())`, foreign, f.admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetDeploymentObservation(ctx, f.admin.ID, foreign, r.Run.ID, 0); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign admin read=%v", err)
	}
}

func TestConcurrentObservationSequenceConflict(t *testing.T) {
	f, p, h := observationFixture(t)
	s := f.store
	ctx := f.ctx
	at := time.Now().UTC()
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, id := range []string{"one", "two"} {
		wg.Go(func() {
			_, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{observedEvent(id, 1, domain.ObservationStarted, at, domain.ObservationEventData{})})
			results <- err
		})
	}
	wg.Wait()
	close(results)
	success, conflict := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, domain.ErrObservationSequenceConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("concurrent success=%d conflict=%d", success, conflict)
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM deployment_observation_events`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("events=%d err=%v", count, err)
	}
}

func TestObservationMigrationCompatibility(t *testing.T) {
	ctx := t.Context()
	s := integrationStore(t)
	applyMigrationsThrough(t, s, 17)
	const org domain.OrganizationID = "org_upgrade"
	admin, err := s.BootstrapOrganization(ctx, org, "upgrade", "Upgrade", "issuer", "admin")
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.CreateTeam(ctx, admin.ID, org, "team", "Team")
	if err != nil {
		t.Fatal(err)
	}
	env, err := s.CreateEnvironment(ctx, admin.ID, org, "dev", "Dev", domain.ApprovalNotRequired)
	if err != nil {
		t.Fatal(err)
	}
	service, err := s.CreateService(ctx, admin.ID, org, team.ID, nil, []domain.EnvironmentID{env.ID}, "service", "Service")
	if err != nil {
		t.Fatal(err)
	}
	// This fixture is intentionally on schema 17; seed the existing human release
	// directly rather than calling the current (schema 19) writer.
	release := domain.Release{ID: "legacy-release"}
	if _, err := s.pool.Exec(ctx, `INSERT INTO releases(id,organization_id,service_id,source_commit,image_digest,created_by,created_at) VALUES($1,$2,$3,$4,$5,$6,now())`, release.ID, org, service.ID, strings.Repeat("a", 40), "sha256:"+strings.Repeat("b", 64), admin.ID); err != nil {
		t.Fatal(err)
	}
	binding, err := s.CreateDestinationBinding(ctx, admin.ID, org, service.ID, env.ID, bindingSettings())
	if err != nil {
		t.Fatal(err)
	}
	// Seed the historical schema directly, rather than querying new columns
	// through the current-version repository before applying migrations.
	token, verifier, err := machineidentity.Generate("mcred_01234567-89ab-cdef-0123-456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO machine_identities(id,organization_id,name,status,created_by,updated_by,created_at,updated_at,source_system,source_instance) VALUES ('machine_old',$1,'old reporter','active',$2,$2,now(),now(),'ci','test')`, []any{org, admin.ID}},
		{`INSERT INTO machine_grants(id,organization_id,machine_identity_id,capability,service_id,environment_id,granted_by,granted_at) VALUES ('grant_old',$1,'machine_old','deployment.observation.report',$2,$3,$4,now())`, []any{org, service.ID, env.ID, admin.ID}},
		{`INSERT INTO machine_credentials(id,organization_id,machine_identity_id,verifier,scope_count,created_by,created_at,expires_at) VALUES ('mcred_01234567-89ab-cdef-0123-456789abcdef',$1,'machine_old',$2,1,$3,now(),now()+interval '1 hour')`, []any{org, verifier[:], admin.ID}},
		{`INSERT INTO machine_credential_grants(organization_id,machine_identity_id,credential_id,grant_id) VALUES ($1,'machine_old','mcred_01234567-89ab-cdef-0123-456789abcdef','grant_old')`, []any{org}},
	} {
		if _, err := tx.Exec(ctx, statement.sql, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	receipt := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	header := domain.ObservationHeader{Source: domain.MachineSource{System: "ci", Instance: "test"}, ExternalRunID: "old-run", Attempt: 1, ServiceID: service.ID, EnvironmentID: env.ID, Kind: domain.ObservationDeploy, Release: domain.ObservedRelease{ID: release.ID}, Destination: domain.ObservedDestination{Type: domain.DestinationECS, Locator: bindingSettings().Locator}}
	header, err = observations.CanonicalHeader(header)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := observations.Hash(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO deployment_observations(id,organization_id,source_system,source_instance,external_run_id,external_attempt,external_job,service_id,environment_id,reporter_identity_id,first_received_at,reported_header,header_hash,release_id,release_match,artifact_ids,source_mismatch,binding_match,binding_disabled) VALUES ('old-run',$1,'ci','test','old-run',1,'',$2,$3,'machine_old',$4,$5,$6,$7,'reference_only','[]',false,'no_binding',false)`, org, service.ID, env.ID, receipt, header, hash[:], release.ID); err != nil {
		t.Fatal(err)
	}
	event := observedEvent("start", 1, domain.ObservationStarted, receipt, domain.ObservationEventData{})
	eventHash, err := observations.Hash(event)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO deployment_observation_events(organization_id,run_id,event_id,sequence,kind,occurred_at,received_at,ingest_sequence,payload,payload_hash,reporter_identity_id,credential_id,binding_changed) VALUES ($1,'old-run','start',1,'started',$2,$2,1,$3,$4,'machine_old','mcred_01234567-89ab-cdef-0123-456789abcdef',false)`, org, receipt, event, eventHash[:]); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	m, err := s.GetMachineIdentity(ctx, admin.ID, org, "machine_old")
	if err != nil || m.LastReportedAt == nil || !m.LastReportedAt.Equal(receipt) {
		t.Fatal("historical receipt not backfilled", err)
	}
	run, err := s.GetVisibleDeploymentObservation(ctx, admin.ID, org, "old-run")
	if err != nil || len(run.Events) != 1 || !run.Events[0].ReceivedAt.Equal(receipt) {
		t.Fatal("historical event changed", err)
	}
	if r, err := s.LoadRelease(ctx, release.ID); err != nil || r.CreatedBy != admin.ID || r.CreatedByMachineID != nil || r.CreatedByCredentialID != nil {
		t.Fatal("human release attribution changed", err)
	}
	if _, err := s.GetDestinationBindingRevision(ctx, admin.ID, org, binding.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateMachineCredential(ctx, token); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM deployment_observations`).Scan(&count); err != nil || count != 1 {
		t.Fatal("migration changed runs")
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
}
