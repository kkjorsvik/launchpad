package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func userInfoJSON(body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
}

func (f *oidcFixture) external(token string) (domain.VerifiedExternalIdentity, error) {
	return f.auth.AuthenticateExternal(context.Background(), bearer(token))
}

func TestExternalIdentityComesFromVerifiedUserInfo(t *testing.T) {
	f := newOIDCFixture(t, nil)
	f.idp.setUserInfo(userInfoJSON(`{"sub":"` + testSubject + `","email":"dev@example.com","email_verified":true}`))
	token := f.token(nil)
	identity, err := f.external(token)
	if err != nil {
		t.Fatal(err)
	}
	if identity.Issuer != f.idp.issuer() || identity.Subject != testSubject || identity.Email != "dev@example.com" {
		t.Errorf("identity = %+v", identity)
	}
	// The access token is forwarded to the UserInfo endpoint, and only there.
	seen := f.idp.userInfoRequests()
	if len(seen) != 1 || seen[0] != "GET Bearer "+token {
		t.Errorf("userinfo requests = %v", seen)
	}
}

func TestExternalIdentityRejectsUnverifiedOrInconsistentUserInfo(t *testing.T) {
	cases := map[string]string{
		"email not verified":       `{"sub":"` + testSubject + `","email":"a@example.com","email_verified":false}`,
		"verified flag missing":    `{"sub":"` + testSubject + `","email":"a@example.com"}`,
		"verified as string false": `{"sub":"` + testSubject + `","email":"a@example.com","email_verified":"false"}`,
		"verified as number":       `{"sub":"` + testSubject + `","email":"a@example.com","email_verified":1}`,
		"verified null":            `{"sub":"` + testSubject + `","email":"a@example.com","email_verified":null}`,
		"subject mismatch":         `{"sub":"someone-else","email":"a@example.com","email_verified":true}`,
		"subject missing":          `{"email":"a@example.com","email_verified":true}`,
		"email missing":            `{"sub":"` + testSubject + `","email_verified":true}`,
		"email with display name":  `{"sub":"` + testSubject + `","email":"Eve <a@example.com>","email_verified":true}`,
		"email not an address":     `{"sub":"` + testSubject + `","email":"not-an-email","email_verified":true}`,
		"not json":                 `<html>`,
		"json array":               `[]`,
		"empty":                    ``,
	}
	for name, body := range cases {
		f := newOIDCFixture(t, nil)
		f.idp.setUserInfo(userInfoJSON(body))
		identity, err := f.external(f.token(nil))
		if !errors.Is(err, ErrUnauthenticated) || identity != (domain.VerifiedExternalIdentity{}) {
			t.Errorf("%s: identity=%+v err=%v", name, identity, err)
		}
	}
	// A string "true" is accepted: some providers encode booleans as strings.
	f := newOIDCFixture(t, nil)
	f.idp.setUserInfo(userInfoJSON(`{"sub":"` + testSubject + `","email":" a@example.com ","email_verified":"TRUE"}`))
	if identity, err := f.external(f.token(nil)); err != nil || identity.Email != "a@example.com" {
		t.Errorf("string true: %+v %v", identity, err)
	}
}

func TestExternalIdentityRequiresAValidAccessTokenFirst(t *testing.T) {
	f := newOIDCFixture(t, nil)
	f.idp.setUserInfo(userInfoJSON(`{"sub":"` + testSubject + `","email":"a@example.com","email_verified":true}`))
	for name, token := range map[string]string{
		"expired":      f.token(func(c jwt.MapClaims, _ *jwt.Token) { c["exp"] = time.Now().Add(-time.Hour).Unix() }),
		"wrong issuer": f.token(func(c jwt.MapClaims, _ *jwt.Token) { c["iss"] = "https://evil.example" }),
		"alg none":     f.tokenWith(f.key, jwt.SigningMethodNone, nil),
		"garbage":      "a.b.c",
	} {
		if _, err := f.external(token); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if seen := f.idp.userInfoRequests(); len(seen) != 0 {
		t.Errorf("an unverified token was sent to the UserInfo endpoint: %v", seen)
	}
}

func TestExternalIdentityUserInfoTransportFailures(t *testing.T) {
	t.Run("rejection by the provider", func(t *testing.T) {
		for _, status := range []int{401, 403, 404, 429, 500, 302} {
			f := newOIDCFixture(t, nil)
			code := status
			f.idp.setUserInfo(func(w http.ResponseWriter, r *http.Request) {
				if code == 302 {
					w.Header().Set("Location", "http://127.0.0.1:1/steal")
				}
				w.WriteHeader(code)
			})
			if _, err := f.external(f.token(nil)); !errors.Is(err, ErrUnauthenticated) {
				t.Errorf("status %d: %v", status, err)
			}
		}
	})
	t.Run("oversized response", func(t *testing.T) {
		f := newOIDCFixture(t, nil)
		f.idp.setUserInfo(userInfoJSON(`{"sub":"` + testSubject + `","email":"a@example.com","email_verified":true,"pad":"` + strings.Repeat("a", 20*1024) + `"}`))
		if _, err := f.external(f.token(nil)); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("%v", err)
		}
	})
	t.Run("provider unreachable", func(t *testing.T) {
		f := newOIDCFixture(t, nil)
		f.idp.server.Close()
		_, err := f.external(f.token(nil))
		if err == nil || errors.Is(err, ErrUnauthenticated) {
			t.Errorf("an outage must be distinguishable from a rejected credential: %v", err)
		}
	})
	t.Run("POST variant", func(t *testing.T) {
		f := newOIDCFixture(t, func(c *OIDCConfig) { c.UserInfoMethod = "POST" })
		f.idp.setUserInfo(userInfoJSON(`{"sub":"` + testSubject + `","email":"a@example.com","email_verified":true}`))
		token := f.token(nil)
		if _, err := f.external(token); err != nil {
			t.Fatal(err)
		}
		if seen := f.idp.userInfoRequests(); len(seen) != 1 || !strings.HasPrefix(seen[0], "POST ") {
			t.Errorf("requests = %v", seen)
		}
	})
}

func TestRequireExternalAuthenticationFailureModes(t *testing.T) {
	f := newOIDCFixture(t, nil)
	reached := 0
	handler := RequireExternalAuthentication(f.auth, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached++
		identity, ok := externalIdentityFromContext(r.Context())
		if !ok || identity.Email != "a@example.com" {
			t.Errorf("identity = %+v", identity)
		}
		w.WriteHeader(204)
	}))
	token := f.token(nil)
	call := func(token string) int {
		headers := map[string]string{}
		if token != "" {
			headers["Authorization"] = "Bearer " + token
		}
		return serve(handler, req{method: "POST", path: "/", header: headers}).Code
	}
	if call("") != 401 || call("junk") != 401 {
		t.Error("unauthenticated callers must receive 401")
	}
	f.idp.setUserInfo(userInfoJSON(`{"sub":"x","email":"a@example.com","email_verified":true}`))
	if got := call(token); got != 401 {
		t.Errorf("subject mismatch: %d", got)
	}
	f.idp.setUserInfo(userInfoJSON(`{"sub":"` + testSubject + `","email":"a@example.com","email_verified":true}`))
	if got := call(token); got != 204 {
		t.Errorf("valid: %d", got)
	}
	f.idp.server.Close()
	if got := call(token); got != 503 {
		t.Errorf("outage: %d", got)
	}
	if reached != 1 {
		t.Errorf("handler reached %d times", reached)
	}

	// Middleware-level behavior independent of OIDC.
	if got := serve(RequireExternalAuthentication(nil, http.NotFoundHandler()), req{method: "GET", path: "/"}).Code; got != 503 {
		t.Errorf("nil authenticator: %d", got)
	}
	empty := externalStub{identity: domain.VerifiedExternalIdentity{Issuer: "i", Subject: "s"}}
	if got := serve(RequireExternalAuthentication(empty, http.NotFoundHandler()), req{method: "GET", path: "/"}).Code; got != 401 {
		t.Errorf("identity without an email: %d", got)
	}
	if got := serve(RequireAuthentication(nil, http.NotFoundHandler()), req{method: "GET", path: "/"}).Code; got != 503 {
		t.Errorf("nil authenticator: %d", got)
	}
	if got := serve(RequireAuthentication(emptyPrincipalAuth{}, http.NotFoundHandler()), req{method: "GET", path: "/"}).Code; got != 401 {
		t.Errorf("empty principal: %d", got)
	}
}

type externalStub struct {
	identity domain.VerifiedExternalIdentity
}

func (s externalStub) AuthenticateExternal(context.Context, *http.Request) (domain.VerifiedExternalIdentity, error) {
	return s.identity, nil
}

// Invitation acceptance works only with a verified external identity; the
// identity is taken from the verified token, never from the request body.
func TestInvitationAcceptanceBoundary(t *testing.T) {
	f := newFixture(t)
	// With no external authenticator configured the route fails closed.
	if got := f.do(req{method: "POST", path: "/v1/invitations/accept", body: `{"token":"t"}`, user: userAdmin}).Code; got != http.StatusServiceUnavailable && got != http.StatusUnauthorized && got != http.StatusNotFound {
		t.Errorf("status %d", got)
	}
	if got := f.repo.mutations(); len(got) != 0 {
		t.Errorf("acceptance reached storage: %+v", got)
	}

	o := newOIDCFixture(t, nil)
	o.idp.setUserInfo(userInfoJSON(`{"sub":"` + testSubject + `","email":"invitee@example.com","email_verified":true}`))
	repo := newFakeRepo()
	handler, err := NewHandler(testOrg, repo, externalAuthenticatorAdapter{fakeAuthenticator{}, o.auth})
	if err != nil {
		t.Fatal(err)
	}
	token := o.token(nil)
	accept := func(body string, credential string) int {
		headers := map[string]string{}
		if credential != "" {
			headers["Authorization"] = "Bearer " + credential
		}
		return serve(handler, req{method: "POST", path: "/v1/invitations/accept", body: body, header: headers}).Code
	}
	if got := accept(`{"token":"inv"}`, ""); got != 401 {
		t.Errorf("no credential: %d", got)
	}
	if got := accept(`{"token":"inv"}`, "user:u-admin"); got != 401 {
		t.Errorf("platform credential: %d", got)
	}
	for name, body := range map[string]string{"empty": `{}`, "empty token": `{"token":""}`, "email override": `{"token":"inv","email":"victim@example.com"}`,
		"identity override": `{"token":"inv","subject":"u-admin"}`, "trailing": `{"token":"inv"}{}`} {
		if got := accept(body, token); got != 400 {
			t.Errorf("%s: %d", name, got)
		}
	}
	if got := accept(`{"token":"inv"}`, token); got != 200 {
		t.Fatalf("valid acceptance: %d", got)
	}
	calls := repo.mutations()
	if len(calls) != 1 || calls[0].Method != "AcceptInvitation" {
		t.Fatalf("calls = %+v", calls)
	}
	identity := calls[0].Args[0].(domain.VerifiedExternalIdentity)
	if identity.Subject != testSubject || identity.Email != "invitee@example.com" || identity.Issuer != o.idp.issuer() {
		t.Errorf("accepted identity = %+v", identity)
	}
	// An invitation that storage reports as unusable is a plain 400, revealing nothing more.
	repo.failWith = domain.ErrInvalidInvitation
	response := serve(handler, req{method: "POST", path: "/v1/invitations/accept", body: `{"token":"inv"}`, header: map[string]string{"Authorization": "Bearer " + token}})
	if response.Code != 400 || !strings.Contains(bodyString(response), "invalid_invitation") {
		t.Errorf("%d %s", response.Code, bodyString(response))
	}
}

// externalAuthenticatorAdapter lets one handler use a platform authenticator
// for /v1 routes and an OIDC authenticator for invitation acceptance.
type externalAuthenticatorAdapter struct {
	Authenticator
	external ExternalAuthenticator
}

func (a externalAuthenticatorAdapter) AuthenticateExternal(ctx context.Context, r *http.Request) (domain.VerifiedExternalIdentity, error) {
	return a.external.AuthenticateExternal(ctx, r)
}
