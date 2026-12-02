//go:build integration

package postgres

import (
	"errors"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"strings"
	"testing"
)

func TestTypedReleaseArtifacts(t *testing.T) {
	f := newLifecycleFixture(t)
	s := f.store
	ctx := f.ctx
	legacy, err := s.LoadRelease(ctx, f.release.ID)
	if err != nil || len(legacy.Artifacts) != 1 || legacy.Artifacts[0].Digest != legacy.ImageDigest || legacy.Artifacts[0].MediaType != "" {
		t.Fatalf("legacy=%+v err=%v", legacy, err)
	}
	site := domain.ArtifactSpec{Name: "site", Type: domain.ArtifactStaticBundle, Digest: "sha256:" + strings.Repeat("c", 64), MediaType: "application/zip", Locator: map[string]string{"bucket": "test-bucket", "key": "build/site.zip", "version_id": "v1"}}
	image := domain.ArtifactSpec{Name: "image", Type: domain.ArtifactOCIImage, Digest: "sha256:" + strings.Repeat("d", 64), MediaType: "application/vnd.oci.image.manifest.v1+json", Locator: map[string]string{"registry": "registry.example", "repository": "team/service"}}
	registrations := []domain.ReleaseSourceRegistration{{ServiceRepositoryID: f.link.ID, Commit: strings.Repeat("a", 40)}}
	create := func(actor domain.UserID, specs []domain.ArtifactSpec) (domain.Release, error) {
		return s.CreateReleaseWithArtifacts(ctx, actor, f.organization, f.service.ID, "", registrations, specs)
	}
	if _, err := create(f.noGrantUser.ID, []domain.ArtifactSpec{site}); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("unauthorized: %v", err)
	}
	r, err := create(f.admin.ID, []domain.ArtifactSpec{site, image})
	if err != nil {
		t.Fatal(err)
	}
	if r.ImageDigest != "" || len(r.Artifacts) != 2 || len(r.Sources) != 1 {
		t.Fatalf("mixed release: %+v", r)
	}
	if _, err := create(f.admin.ID, []domain.ArtifactSpec{image, site}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("reordered duplicate: %v", err)
	}
	standalone, err := create(f.admin.ID, []domain.ArtifactSpec{site})
	if err != nil || standalone.ImageDigest != "" {
		t.Fatalf("static release: %+v %v", standalone, err)
	}
	single, err := create(f.admin.ID, []domain.ArtifactSpec{image})
	if err != nil || single.ImageDigest != image.Digest {
		t.Fatalf("image projection: %+v %v", single, err)
	}
	if _, err := s.CreateRelease(ctx, f.admin.ID, f.organization, f.service.ID, "", registrations, image.Digest); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("legacy duplicate: %v", err)
	}
	loaded, err := s.LoadRelease(ctx, r.ID)
	if err != nil || len(loaded.Artifacts) != 2 || loaded.Artifacts[0].ID != r.Artifacts[0].ID {
		t.Fatalf("load: %+v %v", loaded, err)
	}
	list, err := s.ListServiceReleases(ctx, f.organization, f.service.ID)
	if err != nil || len(list) != 4 {
		t.Fatalf("list: %v %v", list, err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE release_artifacts SET digest=$2 WHERE id=$1`, r.Artifacts[0].ID, site.Digest); err == nil {
		t.Fatal("artifact mutable")
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM release_artifacts WHERE id=$1`, r.Artifacts[0].ID); err == nil {
		t.Fatal("artifact deletable")
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO release_artifacts SELECT 'extra',organization_id,service_id,release_id,'extra',artifact_type,digest,media_type,locator FROM release_artifacts WHERE id=$1`, r.Artifacts[0].ID); err == nil {
		t.Fatal("artifact set expandable")
	}
	if _, err := s.pool.Exec(ctx, `UPDATE releases SET image_digest=$2 WHERE id=$1`, r.ID, image.Digest); err == nil {
		t.Fatal("release mutable")
	}
	if other, err := loadReleaseArtifacts(ctx, s.pool, "other", f.service.ID, r.ID); err != nil || len(other) != 0 {
		t.Fatal("cross-org artifact read")
	}
	if _, err := s.pool.Exec(ctx, `CREATE FUNCTION fail_artifact_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='release.create' THEN RAISE EXCEPTION 'audit failure'; END IF; RETURN NEW; END; $$; CREATE TRIGGER fail_artifact_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_artifact_audit()`); err != nil {
		t.Fatal(err)
	}
	site.Name = "changed"
	if _, err := create(f.admin.ID, []domain.ArtifactSpec{site}); err == nil {
		t.Fatal("audit rollback failed")
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM release_artifacts WHERE organization_id=$1`, f.organization).Scan(&count); err != nil || count != 5 {
		t.Fatalf("artifact count=%d err=%v", count, err)
	}
}

func TestArtifactMigrationBackfill(t *testing.T) {
	ctx := t.Context()
	s := integrationStore(t)
	applyMigrationsThrough(t, s, 13)
	// Seed the pre-artifact schema directly; the old data did not record media
	// type or locator, and those fields must not be fabricated.
	admin, err := s.BootstrapOrganization(ctx, "org_upgrade", "upgrade", "Upgrade", "issuer", "admin")
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.CreateTeam(ctx, admin.ID, "org_upgrade", "team", "Team")
	if err != nil {
		t.Fatal(err)
	}
	service, err := s.CreateService(ctx, admin.ID, "org_upgrade", team.ID, nil, nil, "service", "Service")
	if err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + strings.Repeat("b", 64)
	if _, err := s.pool.Exec(ctx, `INSERT INTO releases(id,organization_id,service_id,source_commit,image_digest,created_by,created_at) VALUES ('old','org_upgrade',$1,$2,$3,$4,now())`, service.ID, strings.Repeat("a", 40), digest, admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	r, err := s.LoadRelease(ctx, "old")
	if err != nil || r.ImageDigest != digest || len(r.Artifacts) != 1 || r.Artifacts[0].Digest != digest || r.Artifacts[0].Type != domain.ArtifactOCIImage || r.Artifacts[0].MediaType != "" || len(r.Artifacts[0].Locator) != 0 {
		t.Fatalf("backfill=%+v err=%v", r, err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
}
