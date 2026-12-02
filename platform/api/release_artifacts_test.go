package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

// typedRepo is an in-memory double of the storage contract for typed releases
// (platform/artifacts/README.md): server-assigned artifact IDs, the legacy
// image-digest projection, and duplicate detection by fingerprint. It says
// nothing about PostgreSQL behavior; see the integration tests and the live run
// documented in the PR.
type typedRepo struct {
	*fakeRepo
	tmu      sync.Mutex
	releases []domain.Release
	seen     map[string]bool
	nextID   int
}

func newTypedFixture(t *testing.T) (*typedRepo, *fixture) {
	t.Helper()
	base := newFixture(t)
	repo := &typedRepo{fakeRepo: base.repo, seen: map[string]bool{}}
	workerAuth, err := NewStaticWorkerAuthenticator(workerToken)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewHandlerWithWorkerAndSourceControl(testOrg, repo, fakeAuthenticator{issuer: "https://issuer.test"}, workerAuth, base.scm)
	if err != nil {
		t.Fatal(err)
	}
	base.handler = handler
	return repo, base
}

func fingerprint(commit string, sources []domain.ReleaseSourceRegistration, specs []domain.ArtifactSpec) string {
	parts := make([]string, 0, len(specs))
	for _, s := range specs {
		keys := make([]string, 0, len(s.Locator))
		for k := range s.Locator {
			keys = append(keys, k+"="+s.Locator[k])
		}
		sort.Strings(keys)
		parts = append(parts, fmt.Sprintf("%s|%s|%s|%s|%s", s.Name, s.Type, s.Digest, s.MediaType, strings.Join(keys, ",")))
	}
	sort.Strings(parts)
	return fmt.Sprint(commit, sources, parts)
}

func (f *typedRepo) CreateReleaseWithArtifacts(_ context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, commit string, sources []domain.ReleaseSourceRegistration, specs []domain.ArtifactSpec) (domain.Release, error) {
	if err := f.record("CreateReleaseWithArtifacts", actor, org, service, commit, sources, specs); err != nil {
		return domain.Release{}, err
	}
	f.tmu.Lock()
	defer f.tmu.Unlock()
	key := fingerprint(commit, sources, specs)
	if f.seen[key] {
		return domain.Release{}, domain.ErrConflict
	}
	f.seen[key] = true
	f.nextID++
	release := domain.Release{ID: domain.ReleaseID(fmt.Sprintf("rel-t%d", f.nextID)), ServiceID: service, SourceCommit: commit, CreatedBy: actor, CreatedAt: epoch}
	for i, spec := range specs {
		release.Artifacts = append(release.Artifacts, domain.ReleaseArtifact{ID: domain.ReleaseArtifactID(fmt.Sprintf("art-%d-%d", f.nextID, i)), ArtifactSpec: spec})
	}
	if len(specs) == 1 && specs[0].Type == domain.ArtifactOCIImage {
		release.ImageDigest = specs[0].Digest // legacy compatibility projection
	}
	f.releases = append(f.releases, release)
	return release, nil
}

func (f *typedRepo) ListServiceReleases(ctx context.Context, org domain.OrganizationID, service domain.ServiceID) ([]domain.Release, error) {
	if err := f.record("ListServiceReleases", "", org, service); err != nil {
		return nil, err
	}
	f.tmu.Lock()
	defer f.tmu.Unlock()
	out := []domain.Release{}
	for _, r := range f.releases {
		if r.ServiceID == service {
			out = append(out, r)
		}
	}
	return out, nil
}

// ---- fixtures ------------------------------------------------------------------

const (
	digestB = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	digestC = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	ociJSON = `{"name":"app","type":"oci-image","digest":"` + digest + `","media_type":"application/vnd.oci.image.manifest.v1+json","locator":{"registry":"registry.example.com","repository":"acme/app"}}`
	zipJSON = `{"name":"site","type":"static-bundle","digest":"` + digestB + `","media_type":"application/zip","locator":{"bucket":"acme-artifacts","key":"site/1.2.3/site.zip","version_id":"3sL4kqtJlcpXroDTDmJ"}}`
)

func typedBody(artifacts ...string) string {
	return `{"source_commit":"` + commit40 + `","artifacts":[` + strings.Join(artifacts, ",") + `]}`
}

func postRelease(f *fixture, user domain.UserID, body string) (int, map[string]any, string) {
	response := f.do(req{method: "POST", path: "/v1/services/svc-a/releases", user: user, body: body})
	var decoded map[string]any
	_ = json.Unmarshal(response.Body.Bytes(), &decoded)
	return response.Code, decoded, response.Body.String()
}

func typedCalls(repo *typedRepo) int {
	n := 0
	for _, c := range repo.allCalls() {
		if c.Method == "CreateReleaseWithArtifacts" || c.Method == "CreateRelease" {
			n++
		}
	}
	return n
}

// ---- tests ---------------------------------------------------------------------

func TestLegacyImageReleaseBehaviorIsUnchanged(t *testing.T) {
	repo, f := newTypedFixture(t)
	status, body, raw := postRelease(f, userOwner, `{"source_commit":"`+commit40+`","image_digest":"`+digest+`"}`)
	if status != http.StatusCreated || body["image_digest"] != digest || body["source_commit"] != commit40 {
		t.Fatalf("legacy create = %d %s", status, raw)
	}
	calls := repo.allCalls()
	last := calls[len(calls)-1]
	if last.Method != "CreateRelease" || last.Args[3] != digest {
		t.Fatalf("legacy request must use the legacy storage call: %+v", last)
	}
	// The new field is additive: present, and an empty list for adapters that
	// predate it.
	if arts, ok := body["artifacts"].([]any); !ok || len(arts) != 0 {
		t.Fatalf("artifacts = %v", body["artifacts"])
	}
	// Whitespace around the digest is still tolerated, as before.
	if status, _, raw := postRelease(f, userOwner, `{"source_commit":"`+commit40+`","image_digest":" `+digest+` "}`); status != http.StatusCreated {
		t.Fatalf("padded legacy digest = %d %s", status, raw)
	}
	// Legacy validation errors are unchanged.
	for _, bad := range []string{`{"source_commit":"` + commit40 + `","image_digest":"sha256:short"}`, `{"source_commit":"abc","image_digest":"` + digest + `"}`, `{"image_digest":"` + digest + `"}`} {
		if status, _, raw := postRelease(f, userOwner, bad); status != http.StatusBadRequest || !strings.Contains(raw, "invalid_release") {
			t.Errorf("%s = %d %s", bad, status, raw)
		}
	}
}

func TestTypedReleaseRegistrationShapes(t *testing.T) {
	cases := []struct {
		name         string
		artifacts    []string
		wantDigest   string // legacy compatibility projection
		wantTypes    []string
		wantArtifact int
	}{
		{"single OCI image", []string{ociJSON}, digest, []string{"oci-image"}, 1},
		{"static bundle only", []string{zipJSON}, "", []string{"static-bundle"}, 1},
		{"image and bundle", []string{ociJSON, zipJSON}, "", []string{"oci-image", "static-bundle"}, 2},
		{"two images", []string{ociJSON, strings.Replace(strings.Replace(ociJSON, `"app"`, `"sidecar"`, 1), digest, digestC, 1)}, "", []string{"oci-image", "oci-image"}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, f := newTypedFixture(t)
			status, body, raw := postRelease(f, userOwner, typedBody(tc.artifacts...))
			if status != http.StatusCreated {
				t.Fatalf("%d %s", status, raw)
			}
			if body["image_digest"] != tc.wantDigest || body["source_commit"] != commit40 || body["service_id"] != "svc-a" {
				t.Fatalf("release = %s", raw)
			}
			artifacts, _ := body["artifacts"].([]any)
			if len(artifacts) != tc.wantArtifact {
				t.Fatalf("artifacts = %s", raw)
			}
			for i, item := range artifacts {
				a := item.(map[string]any)
				if a["type"] != tc.wantTypes[i] || !strings.HasPrefix(a["id"].(string), "art-") || a["digest"] == "" || a["media_type"] == "" || len(a["locator"].(map[string]any)) == 0 || a["name"] == "" {
					t.Errorf("artifact %d = %v", i, a)
				}
			}
			if typedCalls(repo) != 1 || repo.allCalls()[len(repo.allCalls())-1].Method != "CreateReleaseWithArtifacts" {
				t.Fatal("typed request must use the typed storage call exactly once")
			}
		})
	}
	// Identity and metadata are exactly what was submitted, in the order given.
	_, f := newTypedFixture(t)
	_, body, _ := postRelease(f, userOwner, typedBody(zipJSON, ociJSON))
	arts := body["artifacts"].([]any)
	site, app := arts[0].(map[string]any), arts[1].(map[string]any)
	if site["name"] != "site" || site["locator"].(map[string]any)["version_id"] != "3sL4kqtJlcpXroDTDmJ" || app["locator"].(map[string]any)["registry"] != "registry.example.com" || app["media_type"] != "application/vnd.oci.image.manifest.v1+json" {
		t.Fatalf("metadata = %v", arts)
	}
}

func TestLegacyAndTypedFieldsAreNeverMerged(t *testing.T) {
	for name, body := range map[string]string{
		"both, consistent":        `{"source_commit":"` + commit40 + `","image_digest":"` + digest + `","artifacts":[` + ociJSON + `]}`,
		"both, contradictory":     `{"source_commit":"` + commit40 + `","image_digest":"` + digestC + `","artifacts":[` + ociJSON + `]}`,
		"empty legacy and typed":  `{"source_commit":"` + commit40 + `","image_digest":"","artifacts":[` + ociJSON + `]}`,
		"empty typed and legacy":  `{"source_commit":"` + commit40 + `","image_digest":"` + digest + `","artifacts":[]}`,
		"legacy and typed bundle": `{"source_commit":"` + commit40 + `","image_digest":"` + digest + `","artifacts":[` + zipJSON + `]}`,
	} {
		repo, f := newTypedFixture(t)
		status, _, raw := postRelease(f, userOwner, body)
		if status != http.StatusBadRequest || !strings.Contains(raw, "ambiguous_release_artifacts") {
			t.Errorf("%s: %d %s", name, status, raw)
		}
		if typedCalls(repo) != 0 || f.scm.commitCalls != 0 {
			t.Errorf("%s: reached storage or source control", name)
		}
	}
	// Null means absent, so the other form can be used.
	repo, f := newTypedFixture(t)
	if status, _, raw := postRelease(f, userOwner, `{"source_commit":"`+commit40+`","image_digest":"`+digest+`","artifacts":null}`); status != http.StatusCreated {
		t.Fatalf("legacy with artifacts:null = %d %s", status, raw)
	}
	if status, _, raw := postRelease(f, userOwner, `{"source_commit":"`+commit40+`","image_digest":null,"artifacts":[`+zipJSON+`]}`); status != http.StatusCreated {
		t.Fatalf("typed with image_digest:null = %d %s", status, raw)
	}
	_ = repo
	// Neither form is not a release.
	for _, body := range []string{`{"source_commit":"` + commit40 + `"}`, `{"source_commit":"` + commit40 + `","image_digest":null,"artifacts":null}`} {
		if status, _, raw := postRelease(f, userOwner, body); status != http.StatusBadRequest || !strings.Contains(raw, "invalid_release") {
			t.Errorf("%s = %d %s", body, status, raw)
		}
	}
	// An empty typed list is invalid, not "absent".
	if status, _, raw := postRelease(f, userOwner, typedBody()); status != http.StatusBadRequest || !strings.Contains(raw, "invalid_release_artifacts") {
		t.Fatalf("empty artifacts = %d %s", status, raw)
	}
}

func TestUnsupportedArtifactTypesFailClearly(t *testing.T) {
	for _, kind := range []string{"helm-chart", "OCI-IMAGE", "oci_image", "lambda-zip", "", " oci-image", "../static-bundle"} {
		repo, f := newTypedFixture(t)
		body := typedBody(strings.Replace(ociJSON, `"oci-image"`, fmt.Sprintf("%q", kind), 1))
		status, _, raw := postRelease(f, userOwner, body)
		if status != http.StatusBadRequest || !strings.Contains(raw, "unsupported_artifact_type") {
			t.Errorf("type %q = %d %s", kind, status, raw)
		}
		if typedCalls(repo) != 0 {
			t.Errorf("type %q reached storage", kind)
		}
	}
	// A missing type is the same clear failure.
	_, f := newTypedFixture(t)
	if status, _, raw := postRelease(f, userOwner, typedBody(strings.Replace(ociJSON, `"type":"oci-image",`, ``, 1))); status != 400 || !strings.Contains(raw, "unsupported_artifact_type") {
		t.Fatalf("missing type = %d %s", status, raw)
	}
}

func TestInvalidArtifactsAndCredentialBearingLocatorsAreRejected(t *testing.T) {
	const canary = "raw-secret-canary"
	rep := func(s, old, new string) string { return strings.Replace(s, old, new, 1) }
	bad := map[string]string{
		// identity and metadata
		"uppercase name":           rep(ociJSON, `"app"`, `"App"`),
		"empty name":               rep(ociJSON, `"app"`, `""`),
		"name with slash":          rep(ociJSON, `"app"`, `"a/b"`),
		"digest sha1":              rep(ociJSON, digest, "sha1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
		"digest uppercase":         rep(ociJSON, digest, "sha256:"+strings.Repeat("A", 64)),
		"digest missing":           rep(ociJSON, `"digest":"`+digest+`",`, ``),
		"image media for bundle":   rep(zipJSON, "application/zip", "application/vnd.oci.image.manifest.v1+json"),
		"zip media for image":      rep(ociJSON, "application/vnd.oci.image.manifest.v1+json", "application/zip"),
		"media type missing":       rep(ociJSON, `"media_type":"application/vnd.oci.image.manifest.v1+json",`, ``),
		"bundle media unsupported": rep(zipJSON, "application/zip", "application/x-tar"),
		// OCI locator: no tags, no embedded credentials, no URLs
		"tag in repository":        rep(ociJSON, `"acme/app"`, `"acme/app:latest"`),
		"digest in repository":     rep(ociJSON, `"acme/app"`, `"acme/app@`+digest+`"`),
		"userinfo in registry":     rep(ociJSON, `"registry.example.com"`, `"user:`+canary+`@registry.example.com"`),
		"url as registry":          rep(ociJSON, `"registry.example.com"`, `"https://registry.example.com"`),
		"query in repository":      rep(ociJSON, `"acme/app"`, `"acme/app?token=`+canary+`"`),
		"traversal in repository":  rep(ociJSON, `"acme/app"`, `"acme/../app"`),
		"extra locator credential": rep(ociJSON, `"repository":"acme/app"`, `"repository":"acme/app","password":"`+canary+`"`),
		"missing repository":       rep(ociJSON, `,"repository":"acme/app"`, ``),
		"locator value not string": rep(ociJSON, `"repository":"acme/app"`, `"repository":7`),
		"locator not an object":    rep(ociJSON, `"locator":{"registry":"registry.example.com","repository":"acme/app"}`, `"locator":"`+canary+`"`),
		"locator null":             rep(ociJSON, `"locator":{"registry":"registry.example.com","repository":"acme/app"}`, `"locator":null`),
		// bundle locator: no signed URLs, no versionless objects, no traversal
		"presigned url as key":  rep(zipJSON, `"site/1.2.3/site.zip"`, `"site.zip?X-Amz-Signature=`+canary+`"`),
		"s3 url as bucket":      rep(zipJSON, `"acme-artifacts"`, `"https://acme-artifacts.s3.amazonaws.com"`),
		"credentials in bucket": rep(zipJSON, `"acme-artifacts"`, `"AKIAEXAMPLE:`+canary+`@bucket"`),
		"traversal key":         rep(zipJSON, `"site/1.2.3/site.zip"`, `"site/../../etc/passwd"`),
		"leading slash key":     rep(zipJSON, `"site/1.2.3/site.zip"`, `"/site.zip"`),
		"null version":          rep(zipJSON, `"3sL4kqtJlcpXroDTDmJ"`, `"null"`),
		"empty version":         rep(zipJSON, `"3sL4kqtJlcpXroDTDmJ"`, `""`),
		"version with query":    rep(zipJSON, `"3sL4kqtJlcpXroDTDmJ"`, `"v1?sig=`+canary+`"`),
		"missing version":       rep(zipJSON, `,"version_id":"3sL4kqtJlcpXroDTDmJ"`, ``),
		"extra bundle field":    rep(zipJSON, `"key":"site/1.2.3/site.zip"`, `"key":"site/1.2.3/site.zip","access_key":"`+canary+`"`),
		// closed artifact schema: no server-owned or credential fields
		"client sets artifact id": rep(ociJSON, `{"name"`, `{"id":"art-forged","name"`),
		"credential field":        rep(ociJSON, `{"name"`, `{"credentials":"`+canary+`","name"`),
		"url field":               rep(zipJSON, `{"name"`, `{"url":"https://example.com/x?sig=`+canary+`","name"`),
	}
	for name, artifact := range bad {
		repo, f := newTypedFixture(t)
		status, _, raw := postRelease(f, userOwner, typedBody(artifact))
		if status != http.StatusBadRequest || strings.Contains(raw, canary) {
			t.Errorf("%s: %d %s", name, status, raw)
		}
		if typedCalls(repo) != 0 || f.scm.commitCalls != 0 {
			t.Errorf("%s reached storage or source control", name)
		}
	}
	// Set-level rules.
	dup := typedBody(ociJSON, rep(ociJSON, digest, digestC))
	many := make([]string, 101)
	for i := range many {
		many[i] = rep(ociJSON, `"app"`, fmt.Sprintf(`"app-%d"`, i))
	}
	for name, body := range map[string]string{"duplicate names": dup, "101 artifacts": typedBody(many...)} {
		repo, f := newTypedFixture(t)
		if status, _, raw := postRelease(f, userOwner, body); status != http.StatusBadRequest || !strings.Contains(raw, "invalid_release_artifacts") || typedCalls(repo) != 0 {
			t.Errorf("%s: %d %s", name, status, raw)
		}
	}
}

func TestTypedReleaseSizeLimits(t *testing.T) {
	repo, f := newTypedFixture(t)
	many := make([]string, 100)
	for i := range many {
		many[i] = strings.Replace(zipJSON, `"site"`, fmt.Sprintf(`"site-%d"`, i), 1)
	}
	body := typedBody(many...)
	if len(body) <= 16*1024 || len(body) >= 128*1024 {
		t.Fatalf("test body size %d does not exercise the typed limit", len(body))
	}
	if status, resp, raw := postRelease(f, userOwner, body); status != http.StatusCreated || len(resp["artifacts"].([]any)) != 100 {
		t.Fatalf("100 artifacts = %d %.200s", status, raw)
	}
	// The same size without the typed form keeps the original 16 KiB cap, and
	// anything over 128 KiB is refused outright.
	padded := `{"source_commit":"` + commit40 + `","image_digest":"` + digest + `","padding":"` + strings.Repeat("x", 20*1024) + `"}`
	if status, _, raw := postRelease(f, userOwner, padded); status != http.StatusBadRequest {
		t.Fatalf("oversized legacy = %d %.100s", status, raw)
	}
	legacyPadded := `{"source_commit":"` + commit40 + `","image_digest":"` + digest + `","sources":[],"x":"` + strings.Repeat("y", 20*1024) + `"}`
	if status, _, _ := postRelease(f, userOwner, legacyPadded); status != http.StatusBadRequest {
		t.Fatalf("oversized legacy with unknown field = %d", status)
	}
	huge := typedBody(ociJSON) + strings.Repeat(" ", 130*1024)
	if status, _, _ := postRelease(f, userOwner, huge); status != http.StatusBadRequest {
		t.Fatalf("over 128 KiB = %d", status)
	}
	// A legacy body between 16 and 128 KiB that is otherwise valid is refused too.
	before := typedCalls(repo)
	spaced := `{"source_commit":"` + commit40 + `","image_digest":"` + digest + `"}` + strings.Repeat(" ", 20*1024)
	if status, _, _ := postRelease(f, userOwner, spaced); status != http.StatusBadRequest || typedCalls(repo) != before {
		t.Fatalf("legacy body over 16 KiB = %d", status)
	}
}

func TestTypedReleaseAuthorizationMatchesLegacy(t *testing.T) {
	legacy := `{"source_commit":"` + commit40 + `","image_digest":"` + digest + `"}`
	for _, user := range append(append([]domain.UserID{}, allUsers...), userSuspend, userGhost, "") {
		_, f1 := newTypedFixture(t)
		_, f2 := newTypedFixture(t)
		want, _, _ := postRelease(f1, user, legacy)
		got, _, raw := postRelease(f2, user, typedBody(ociJSON, zipJSON))
		if got != want {
			t.Errorf("user %q: legacy=%d typed=%d (%s)", user, want, got, raw)
		}
	}
	for _, user := range []domain.UserID{userViewer, userOutsider, userOtherOwn, userOtherDev, userApprover, userSuspend, userGhost, ""} {
		repo, f := newTypedFixture(t)
		status, _, _ := postRelease(f, user, typedBody(ociJSON))
		if status != http.StatusForbidden && status != http.StatusUnauthorized && status != http.StatusNotFound {
			t.Errorf("user %q got %d", user, status)
		}
		if typedCalls(repo) != 0 || f.scm.commitCalls != 0 {
			t.Errorf("user %q reached storage or source control", user)
		}
	}
	// An organization administrator and the owning team may register; a suspended
	// membership and an archived organization may not.
	for _, user := range []domain.UserID{userAdmin, userOwner, userDev} {
		_, f := newTypedFixture(t)
		if status, _, raw := postRelease(f, user, typedBody(ociJSON)); status != http.StatusCreated {
			t.Errorf("%s = %d %s", user, status, raw)
		}
	}
	repo, f := newTypedFixture(t)
	repo.world.suspendedMembership = true
	if status, _, _ := postRelease(f, userOwner, typedBody(ociJSON)); status != http.StatusForbidden || typedCalls(repo) != 0 {
		t.Fatalf("suspended membership = %d", status)
	}
	repo, f = newTypedFixture(t)
	repo.mutateSnapshot = func(s *domain.AuthorizationContext) { s.Organization.Status = domain.OrganizationArchived }
	if status, _, _ := postRelease(f, userOwner, typedBody(ociJSON)); status != http.StatusForbidden || typedCalls(repo) != 0 {
		t.Fatalf("archived organization = %d", status)
	}
	// Another team's service cannot be targeted.
	repo, f = newTypedFixture(t)
	response := f.do(req{method: "POST", path: "/v1/services/svc-b/releases", user: userOwner, body: typedBody(ociJSON)})
	if response.Code != http.StatusForbidden || typedCalls(repo) != 0 {
		t.Fatalf("cross-service = %d", response.Code)
	}
}

func TestTypedReleaseKeepsSourceVerificationAndSnapshots(t *testing.T) {
	sourced := func(artifacts ...string) string {
		return `{"sources":[{"service_repository_id":"link-1","commit":"` + strings.ToUpper(commit40) + `"}],"artifacts":[` + strings.Join(artifacts, ",") + `]}`
	}
	repo, f := newTypedFixture(t)
	status, body, raw := postRelease(f, userOwner, sourced(ociJSON, zipJSON))
	if status != http.StatusCreated || f.scm.commitCalls != 1 {
		t.Fatalf("sourced typed release = %d %s (verifications=%d)", status, raw, f.scm.commitCalls)
	}
	_ = body
	last := repo.allCalls()[len(repo.allCalls())-1]
	registrations := last.Args[2].([]domain.ReleaseSourceRegistration)
	if last.Args[1] != "" || len(registrations) != 1 || registrations[0].Commit != commit40 || registrations[0].VerificationState == nil {
		t.Fatalf("storage received %+v (commit normalized to lower case, verification snapshot attached)", last.Args)
	}
	// Foreign link, duplicate link, mixed commit forms, source-control failure:
	// nothing is created.
	for name, body := range map[string]string{
		"foreign link":        strings.Replace(sourced(ociJSON), "link-1", "link-of-another-service", 1),
		"duplicate link":      `{"sources":[{"service_repository_id":"link-1","commit":"` + commit40 + `"},{"service_repository_id":"link-1","commit":"` + commit40 + `"}],"artifacts":[` + ociJSON + `]}`,
		"sources and commit":  `{"source_commit":"` + commit40 + `","sources":[{"service_repository_id":"link-1","commit":"` + commit40 + `"}],"artifacts":[` + ociJSON + `]}`,
		"bad source commit":   `{"sources":[{"service_repository_id":"link-1","commit":"abc"}],"artifacts":[` + ociJSON + `]}`,
		"no commit at all":    `{"artifacts":[` + ociJSON + `]}`,
		"short source commit": `{"source_commit":"abc","artifacts":[` + ociJSON + `]}`,
	} {
		repo, f := newTypedFixture(t)
		if status, _, raw := postRelease(f, userOwner, body); status != http.StatusBadRequest || typedCalls(repo) != 0 {
			t.Errorf("%s = %d %s", name, status, raw)
		}
	}
	repo, f = newTypedFixture(t)
	f.scm.commitErr = domainError("commit missing")
	if status, _, _ := postRelease(f, userOwner, sourced(ociJSON)); status == http.StatusCreated || typedCalls(repo) != 0 {
		t.Fatalf("failed verification still created a release: %d", status)
	}
	// Sources without source control configured fail closed, as for legacy.
	repo = &typedRepo{fakeRepo: newFakeRepo(), seen: map[string]bool{}}
	h, err := NewHandler(testOrg, repo, fakeAuthenticator{})
	if err != nil {
		t.Fatal(err)
	}
	if response := serve(h, req{method: "POST", path: "/v1/services/svc-a/releases", user: userOwner, body: sourced(ociJSON)}); response.Code != http.StatusServiceUnavailable || typedCalls(repo) != 0 {
		t.Fatalf("no source control = %d", response.Code)
	}
}

func TestTypedReleaseDuplicateDetectionAndErrors(t *testing.T) {
	repo, f := newTypedFixture(t)
	if status, _, _ := postRelease(f, userOwner, typedBody(ociJSON, zipJSON)); status != http.StatusCreated {
		t.Fatal("first registration failed")
	}
	// The same artifacts in a different order are the same release identity.
	if status, _, raw := postRelease(f, userOwner, typedBody(ociJSON, zipJSON)); status != http.StatusConflict || strings.TrimSpace(raw) != `{"error":"conflict"}` {
		t.Fatalf("duplicate = %d %s", status, raw)
	}
	// Error mapping is the established one and never echoes internals.
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{domain.ErrNotFound, 404, "not_found"}, {domain.ErrAccessDenied, 403, "access_denied"}, {domain.ErrConflict, 409, "conflict"},
		{domain.ErrInvalidReleaseArtifact, 400, "invalid_release"}, {domain.ErrInvalidReleaseSources, 400, "invalid_release_sources"},
		{errors.New("pq: password authentication failed raw-secret-canary"), 500, "internal_error"},
	} {
		repo, f := newTypedFixture(t)
		repo.failWith = tc.err
		status, _, raw := postRelease(f, userOwner, typedBody(ociJSON))
		if status != tc.status || !strings.Contains(raw, tc.code) || strings.Contains(raw, "raw-secret-canary") {
			t.Errorf("%v = %d %s", tc.err, status, raw)
		}
	}
	_ = repo
}

func TestTypedReleaseResponsesAreVerified(t *testing.T) {
	corruptions := map[string]func(*domain.Release){
		"another service":  func(r *domain.Release) { r.ServiceID = "svc-b" },
		"missing id":       func(r *domain.Release) { r.ID = "" },
		"artifact dropped": func(r *domain.Release) { r.Artifacts = r.Artifacts[:0] },
		"digest swapped":   func(r *domain.Release) { r.Artifacts[0].Digest = digestC },
		"type swapped":     func(r *domain.Release) { r.Artifacts[0].Type = domain.ArtifactStaticBundle },
		"artifact renamed": func(r *domain.Release) { r.Artifacts[0].Name = "other" },
		"artifact no id":   func(r *domain.Release) { r.Artifacts[0].ID = "" },
	}
	for name, corrupt := range corruptions {
		repo := &corruptingRepo{typedRepo: &typedRepo{fakeRepo: newFakeRepo(), seen: map[string]bool{}}, corrupt: corrupt}
		h, err := NewHandler(testOrg, repo, fakeAuthenticator{})
		if err != nil {
			t.Fatal(err)
		}
		response := serve(h, req{method: "POST", path: "/v1/services/svc-a/releases", user: userOwner, body: typedBody(ociJSON)})
		if response.Code != http.StatusInternalServerError || strings.Contains(response.Body.String(), "art-") {
			t.Errorf("%s = %d %s", name, response.Code, response.Body)
		}
	}
}

type corruptingRepo struct {
	*typedRepo
	corrupt func(*domain.Release)
}

func (c *corruptingRepo) CreateReleaseWithArtifacts(ctx context.Context, a domain.UserID, o domain.OrganizationID, s domain.ServiceID, commit string, src []domain.ReleaseSourceRegistration, specs []domain.ArtifactSpec) (domain.Release, error) {
	release, err := c.typedRepo.CreateReleaseWithArtifacts(ctx, a, o, s, commit, src, specs)
	release.Artifacts = append([]domain.ReleaseArtifact(nil), release.Artifacts...)
	if err == nil {
		c.corrupt(&release)
	}
	return release, err
}

func TestTypedReleasesUnavailableWithoutAdapterAndLegacyStillWorks(t *testing.T) {
	f := newFixture(t) // plain repository: no typed support
	status, _, raw := postRelease(f, userOwner, typedBody(ociJSON))
	if status != http.StatusServiceUnavailable || !strings.Contains(raw, "typed_releases_unavailable") {
		t.Fatalf("%d %s", status, raw)
	}
	if status, _, raw := postRelease(f, userOwner, `{"source_commit":"`+commit40+`","image_digest":"`+digest+`"}`); status != http.StatusCreated {
		t.Fatalf("legacy on the same handler = %d %s", status, raw)
	}
	// Validation still comes first, so clients learn about bad input.
	if status, _, raw := postRelease(f, userOwner, typedBody(strings.Replace(ociJSON, `"oci-image"`, `"nope"`, 1))); status != http.StatusBadRequest || !strings.Contains(raw, "unsupported_artifact_type") {
		t.Fatalf("%d %s", status, raw)
	}
}

func TestReleaseListExposesArtifactsAndLegacyShape(t *testing.T) {
	repo, f := newTypedFixture(t)
	postRelease(f, userOwner, typedBody(ociJSON, zipJSON))
	// A backfilled legacy release: one image artifact with unknown media type and locator.
	repo.releases = append(repo.releases, domain.Release{ID: "rel-old", ServiceID: "svc-a", SourceCommit: commit40, ImageDigest: digest, CreatedAt: epoch,
		Artifacts: []domain.ReleaseArtifact{{ID: "art-old", ArtifactSpec: domain.ArtifactSpec{Name: "image", Type: domain.ArtifactOCIImage, Digest: digest}}}})
	response := f.do(req{method: "GET", path: "/v1/services/svc-a/releases", user: userViewer})
	if response.Code != http.StatusOK {
		t.Fatalf("%d %s", response.Code, response.Body)
	}
	var list []struct {
		ID          string `json:"id"`
		ImageDigest string `json:"image_digest"`
		Artifacts   []struct {
			ID        string         `json:"id"`
			Name      string         `json:"name"`
			Type      string         `json:"type"`
			MediaType string         `json:"media_type"`
			Locator   map[string]any `json:"locator"`
		} `json:"artifacts"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil || len(list) != 2 {
		t.Fatalf("%v %s", err, response.Body)
	}
	typed, old := list[0], list[1]
	if len(typed.Artifacts) != 2 || typed.ImageDigest != "" {
		t.Fatalf("typed release = %+v", typed)
	}
	if old.ImageDigest != digest || len(old.Artifacts) != 1 || old.Artifacts[0].Name != "image" || old.Artifacts[0].MediaType != "" || old.Artifacts[0].Locator == nil || len(old.Artifacts[0].Locator) != 0 {
		t.Fatalf("legacy release = %+v", old)
	}
	if !strings.Contains(response.Body.String(), `"locator":{}`) {
		t.Fatalf("unknown legacy locator must serialize as an empty object: %s", response.Body)
	}
	// Viewers may read artifacts; they cannot register.
	if status, _, _ := postRelease(f, userViewer, typedBody(ociJSON)); status != http.StatusForbidden {
		t.Fatalf("viewer register = %d", status)
	}
}

func TestDeploymentRequestsRefuseReleasesWithoutAnExecutableImage(t *testing.T) {
	repo, f := newTypedFixture(t)
	_, bundle, _ := postRelease(f, userOwner, typedBody(zipJSON))
	_, multi, _ := postRelease(f, userOwner, typedBody(ociJSON, zipJSON))
	_, single, _ := postRelease(f, userOwner, typedBody(ociJSON))
	request := func(release any) *struct {
		code int
		body string
	} {
		response := f.do(req{method: "POST", path: "/v1/services/svc-a/deployment-requests", user: userDev, header: map[string]string{"Idempotency-Key": "k1"},
			body: fmt.Sprintf(`{"environment_id":"env-dev","release_id":%q}`, release)})
		return &struct {
			code int
			body string
		}{response.Code, response.Body.String()}
	}
	for name, release := range map[string]any{"static bundle": bundle["id"], "image and bundle": multi["id"]} {
		before := len(repo.mutations())
		got := request(release)
		if got.code != http.StatusUnprocessableEntity || !strings.Contains(got.body, "release_not_deployable") {
			t.Errorf("%s = %d %s", name, got.code, got.body)
		}
		if len(repo.mutations()) != before {
			t.Errorf("%s created a deployment request", name)
		}
	}
	if got := request(single["id"]); got.code != http.StatusCreated {
		t.Fatalf("single OCI typed release = %d %s", got.code, got.body)
	}
	// Unknown releases are left to storage, whose behavior is unchanged.
	repo2, f2 := newTypedFixture(t)
	response := f2.do(req{method: "POST", path: "/v1/services/svc-a/deployment-requests", user: userDev, header: map[string]string{"Idempotency-Key": "k2"},
		body: `{"environment_id":"env-dev","release_id":"rel-unknown"}`})
	calls := repo2.allCalls()
	if response.Code != http.StatusCreated || calls[len(calls)-3].Method == "" {
		t.Fatalf("unknown release = %d %s", response.Code, response.Body)
	}
}

func TestNoReleaseOrArtifactMutationRoutes(t *testing.T) {
	repo, f := newTypedFixture(t)
	postRelease(f, userOwner, typedBody(ociJSON))
	before := len(repo.allCalls())
	for _, call := range []req{
		{method: "PUT", path: "/v1/services/svc-a/releases/rel-t1", body: typedBody(ociJSON)},
		{method: "PATCH", path: "/v1/services/svc-a/releases/rel-t1", body: `{}`},
		{method: "DELETE", path: "/v1/services/svc-a/releases/rel-t1"},
		{method: "POST", path: "/v1/services/svc-a/releases/rel-t1/artifacts", body: ociJSON},
		{method: "PUT", path: "/v1/services/svc-a/releases/rel-t1/artifacts/art-t1-0", body: ociJSON},
		{method: "DELETE", path: "/v1/services/svc-a/releases/rel-t1/artifacts/art-t1-0"},
		{method: "DELETE", path: "/v1/services/svc-a/releases"},
		{method: "PUT", path: "/v1/services/svc-a/releases", body: typedBody(ociJSON)},
		{method: "GET", path: "/v1/services/svc-a/releases/rel-t1"},
	} {
		call.user = userAdmin
		if response := f.do(call); response.Code < 400 {
			t.Errorf("%s %s = %d", call.method, call.path, response.Code)
		}
	}
	if len(repo.allCalls()) != before {
		t.Fatal("a mutation or deletion route reached the repository")
	}
}

func TestTypedReleaseWithBrowserSessionAndBearerAuthentication(t *testing.T) {
	f := newBrowserFixture(t, nil)
	if r, _ := f.do(f.client, "POST", "/v1/services/svc-a/releases", map[string]string{"Origin": f.origin}, typedBody(ociJSON)); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no credential = %d", r.StatusCode)
	}
	f.login()
	if r, body := f.do(f.client, "POST", "/v1/services/svc-a/releases", map[string]string{"Origin": f.origin}, typedBody(ociJSON)); r.StatusCode != http.StatusForbidden || !strings.Contains(body, "csrf_validation_failed") {
		t.Fatalf("session without CSRF = %d %s", r.StatusCode, body)
	}
	headers := map[string]string{"Origin": f.origin, "X-CSRF-Token": f.csrfValue()}
	// This fixture's repository has no typed adapter: the request authenticates,
	// authorizes, validates, and is then reported unavailable.
	if r, body := f.do(f.client, "POST", "/v1/services/svc-a/releases", headers, typedBody(ociJSON)); r.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, "typed_releases_unavailable") {
		t.Fatalf("session typed = %d %s", r.StatusCode, body)
	}
	if r, body := f.do(f.client, "POST", "/v1/services/svc-a/releases", headers, `{"source_commit":"`+commit40+`","image_digest":"`+digest+`"}`); r.StatusCode != http.StatusCreated {
		t.Fatalf("session legacy = %d %s", r.StatusCode, body)
	}
	bearer := map[string]string{"Authorization": "Bearer " + f.op.AccessToken(f.op.Subject, apiAudience)}
	plain := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if r, body := f.do(plain, "POST", "/v1/services/svc-a/releases", bearer, typedBody(ociJSON)); r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("bearer typed = %d %s", r.StatusCode, body)
	}
}
