package api

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type machineReleaseRepo struct {
	*fakeRepo
	*testMachineAuthenticator
	scopes  []domain.MachineScope
	allowed bool
	creates int
	err     error
}

func (f *machineReleaseRepo) CheckMachinePrincipalAuthorization(_ context.Context, p domain.MachinePrincipal, s domain.MachineScope) error {
	f.scopes = append(f.scopes, s)
	if !f.allowed || p != f.principal || s.ServiceID != "svc-a" || s.Capability != domain.MachineCapabilityRegisterRelease || s.EnvironmentID != nil {
		return domain.ErrAccessDenied
	}
	return nil
}
func (f *machineReleaseRepo) CreateMachineRelease(_ context.Context, p domain.MachinePrincipal, s domain.ServiceID, commit string, src []domain.ReleaseSourceRegistration, digest string, specs []domain.ArtifactSpec) (domain.Release, error) {
	f.creates++
	if len(src) != 1 || src[0].VerificationState == nil {
		return domain.Release{}, domain.ErrInvalidReleaseSources
	}
	return domain.Release{ID: "rel-new", ServiceID: s, ImageDigest: digest, CreatedByMachineID: &p.MachineIdentityID, CreatedByCredentialID: &p.CredentialID}, f.err
}
func TestMachineReleaseRoute(t *testing.T) {
	id, token := generatedMachineToken(t)
	p := domain.MachinePrincipal{OrganizationID: testOrg, MachineIdentityID: "machine-1", CredentialID: id, AuthenticationMethod: domain.MachineAuthenticationCredential, Source: domain.MachineSource{System: "ci", Instance: "test"}}
	repo := &machineReleaseRepo{fakeRepo: newFakeRepo(), testMachineAuthenticator: &testMachineAuthenticator{principal: p}}
	verifier := &fakeVerifier{}
	h, err := NewHandlerWithSourceControl(testOrg, repo, fakeAuthenticator{}, verifier)
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/machine/services/svc-a/releases"
	body := `{"sources":[{"service_repository_id":"link-1","commit":"` + strings.Repeat("a", 40) + `"}],"image_digest":"sha256:` + strings.Repeat("b", 64) + `"}`
	request := func(path, credential, body string, want int) {
		t.Helper()
		w := serve(h, req{method: "POST", path: path, body: body, header: map[string]string{"Authorization": "Bearer " + credential}})
		if w.Code != want || strings.Contains(w.Body.String(), token) {
			t.Fatalf("status=%d want=%d", w.Code, want)
		}
	}
	request(path, "user:u-admin", body, 401)
	request(path, token, body, 403)
	if verifier.commitCalls != 0 || repo.creates != 0 {
		t.Fatal("unauthorized side effects")
	}
	repo.allowed = true
	request(path, token, strings.Replace(body, `"sources":`, `"created_by":"usr-evil","sources":`, 1), 400)
	request(path, token, strings.Replace(body, "link-1", "link-other", 1), 400)
	if verifier.commitCalls != 0 || repo.creates != 0 {
		t.Fatal("malformed request verified")
	}
	request(path, token, body, 201)
	if verifier.commitCalls != 1 || repo.creates != 1 {
		t.Fatal("missing verified creation")
	}
	repo.err = errors.New(token)
	request(path, token, body, 500)
	repo.err = domain.ErrConflict
	request(path, token, body, 409)
	request("/v1/services/svc-a/releases", token, body, 401)
	request("/v1/machine/services/svc-b/releases", token, body, 403)
}

func TestMachineReleaseRateLimit(t *testing.T) {
	id, token := generatedMachineToken(t)
	p := domain.MachinePrincipal{OrganizationID: testOrg, MachineIdentityID: "machine-1", CredentialID: id, AuthenticationMethod: domain.MachineAuthenticationCredential, Source: domain.MachineSource{System: "ci", Instance: "test"}}
	repo := &machineReleaseRepo{fakeRepo: newFakeRepo(), testMachineAuthenticator: &testMachineAuthenticator{principal: p}, allowed: true}
	h, err := NewHandlerWithSourceControl(testOrg, repo, fakeAuthenticator{}, &fakeVerifier{})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 60; i++ {
		w := serve(h, req{method: "POST", path: "/v1/machine/services/svc-a/releases", body: "{}", header: map[string]string{"Authorization": "Bearer " + token}})
		if w.Code != 400 {
			t.Fatalf("request %d: %d", i, w.Code)
		}
	}
	w := serve(h, req{method: "POST", path: "/v1/machine/services/svc-a/releases", body: "{}", header: map[string]string{"Authorization": "Bearer " + token}})
	if w.Code != 429 || w.Header().Get("Retry-After") == "" || repo.creates != 0 {
		t.Fatal("missing bounded rate enforcement")
	}
}
