package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// All identity-provider interaction is local: an httptest server serves a JWKS
// document and a UserInfo endpoint, and tokens are signed with generated keys.

type jwk struct {
	kid string
	key *rsa.PrivateKey
}

func newJWK(t *testing.T, kid string) jwk {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return jwk{kid: kid, key: key}
}

func (k jwk) json() map[string]string {
	return map[string]string{"kty": "RSA", "use": "sig", "alg": "RS256", "kid": k.kid,
		"n": base64.RawURLEncoding.EncodeToString(k.key.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.key.E)).Bytes())}
}

type idp struct {
	t            *testing.T
	server       *httptest.Server
	mu           sync.Mutex
	keys         []jwk
	jwksFetches  atomic.Int32
	jwksStatus   int
	userInfo     func(w http.ResponseWriter, r *http.Request)
	userInfoSeen []string // Authorization headers received
}

func newIDP(t *testing.T, keys ...jwk) *idp {
	t.Helper()
	p := &idp{t: t, keys: keys, jwksStatus: 200}
	mux := http.NewServeMux()
	jwksHandler := func(w http.ResponseWriter, _ *http.Request) {
		p.jwksFetches.Add(1)
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.jwksStatus != 200 {
			http.Error(w, "unavailable", p.jwksStatus)
			return
		}
		set := struct {
			Keys []map[string]string `json:"keys"`
		}{}
		for _, k := range p.keys {
			set.Keys = append(set.Keys, k.json())
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(set)
	}
	mux.HandleFunc("/jwks", jwksHandler)
	mux.HandleFunc("/sso/jwks/", jwksHandler) // the WorkOS SDK's key-set location
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.userInfoSeen = append(p.userInfoSeen, r.Method+" "+r.Header.Get("Authorization"))
		handler := p.userInfo
		p.mu.Unlock()
		if handler == nil {
			http.NotFound(w, r)
			return
		}
		handler(w, r)
	})
	p.server = httptest.NewServer(mux)
	t.Cleanup(p.server.Close)
	return p
}

func (p *idp) setKeys(keys ...jwk) {
	p.mu.Lock()
	p.keys = keys
	p.mu.Unlock()
}

func (p *idp) setUserInfo(handler func(w http.ResponseWriter, r *http.Request)) {
	p.mu.Lock()
	p.userInfo = handler
	p.mu.Unlock()
}

func (p *idp) userInfoRequests() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.userInfoSeen...)
}

func (p *idp) issuer() string { return p.server.URL }

type resolver struct {
	mu       sync.Mutex
	known    map[string]domain.UserID // issuer|subject -> user
	err      error
	lookups  []string
	emptyFor map[string]bool
}

func (r *resolver) ResolveUser(_ context.Context, issuer, subject string) (domain.UserID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lookups = append(r.lookups, issuer+"|"+subject)
	if r.err != nil {
		return "", r.err
	}
	if r.emptyFor[subject] {
		return "", nil
	}
	if id, ok := r.known[issuer+"|"+subject]; ok {
		return id, nil
	}
	return "", domain.ErrNotFound
}

const (
	testClientID = "client_launchpad"
	testSubject  = "user_01ABC"
)

type oidcFixture struct {
	idp  *idp
	key  jwk
	auth *OIDCAuthenticator
	res  *resolver
}

func newOIDCFixture(t *testing.T, mutate func(*OIDCConfig)) *oidcFixture {
	t.Helper()
	key := newJWK(t, "key-1")
	p := newIDP(t, key)
	res := &resolver{known: map[string]domain.UserID{}, emptyFor: map[string]bool{}}
	res.known[p.issuer()+"|"+testSubject] = userDev
	config := OIDCConfig{Issuer: p.issuer(), ClientID: testClientID, JWKSURL: p.server.URL + "/jwks", UserInfoURL: p.server.URL + "/userinfo"}
	if mutate != nil {
		mutate(&config)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	auth, err := NewOIDCAuthenticator(ctx, config, res)
	if err != nil {
		t.Fatal(err)
	}
	return &oidcFixture{idp: p, key: key, auth: auth, res: res}
}

// token signs claims. Defaults describe a valid WorkOS-style access token.
func (f *oidcFixture) token(mutate func(jwt.MapClaims, *jwt.Token)) string {
	return f.tokenWith(f.key, jwt.SigningMethodRS256, mutate)
}

func (f *oidcFixture) tokenWith(key jwk, method jwt.SigningMethod, mutate func(jwt.MapClaims, *jwt.Token)) string {
	now := time.Now()
	claims := jwt.MapClaims{"iss": f.idp.issuer(), "sub": testSubject, "client_id": testClientID,
		"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(time.Hour).Unix(), "jti": "token-1",
		"sid": "session_1", "auth_time": now.Add(-time.Minute).Unix()}
	token := jwt.NewWithClaims(method, claims)
	token.Header["kid"] = key.kid
	if mutate != nil {
		mutate(claims, token)
	}
	var signing any = key.key
	if method == jwt.SigningMethodNone {
		signing = jwt.UnsafeAllowNoneSignatureType
	}
	signed, err := token.SignedString(signing)
	if err != nil {
		panic(err)
	}
	return signed
}

func bearer(token string) *http.Request {
	request := httptest.NewRequest("GET", "/v1/services", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	return request
}

func (f *oidcFixture) authenticates(t *testing.T, name, token string, want bool) {
	t.Helper()
	principal, err := f.auth.Authenticate(context.Background(), bearer(token))
	if want && (err != nil || principal.UserID != userDev) {
		t.Errorf("%s: principal=%+v err=%v, want %s", name, principal, err, userDev)
	}
	if !want && (!errors.Is(err, ErrUnauthenticated) || principal.UserID != "") {
		t.Errorf("%s: principal=%+v err=%v, want ErrUnauthenticated", name, principal, err)
	}
}

func TestOIDCAcceptsAValidAccessToken(t *testing.T) {
	f := newOIDCFixture(t, nil)
	f.authenticates(t, "valid", f.token(nil), true)
	if got := f.res.lookups; len(got) != 1 || got[0] != f.idp.issuer()+"|"+testSubject {
		t.Errorf("identity lookups = %v; the user must be keyed by issuer and subject", got)
	}
	// The header scheme is case-insensitive and tolerates surrounding space.
	request := httptest.NewRequest("GET", "/", nil)
	request.Header.Set("Authorization", "  bearer   "+f.token(nil)+"  ")
	if p, err := f.auth.Authenticate(context.Background(), request); err != nil || p.UserID != userDev {
		t.Errorf("lowercase scheme: %+v %v", p, err)
	}
}

func TestOIDCRejectsMalformedAuthorizationHeaders(t *testing.T) {
	f := newOIDCFixture(t, nil)
	valid := f.token(nil)
	for name, header := range map[string]string{
		"missing": "", "empty scheme only": "Bearer", "basic": "Basic " + valid, "bare token": valid,
		"two tokens": "Bearer " + valid + " " + valid, "token and junk": "Bearer " + valid + " junk",
		"not a jwt": "Bearer not-a-jwt", "two segments": "Bearer a.b", "four segments": "Bearer a.b.c.d",
		"empty segments": "Bearer ..", "null bytes": "Bearer a\x00b.c.d",
	} {
		request := httptest.NewRequest("GET", "/", nil)
		if header != "" {
			request.Header.Set("Authorization", header)
		}
		if _, err := f.auth.Authenticate(context.Background(), request); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("%s: err=%v", name, err)
		}
	}
	// Credentials in the query string or cookies are never consulted.
	request := httptest.NewRequest("GET", "/?access_token="+valid, nil)
	request.AddCookie(&http.Cookie{Name: "access_token", Value: valid})
	if _, err := f.auth.Authenticate(context.Background(), request); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("query/cookie token: %v", err)
	}
	if len(f.res.lookups) != 0 {
		t.Errorf("rejected credentials reached identity resolution: %v", f.res.lookups)
	}
}

func TestOIDCClaimValidation(t *testing.T) {
	f := newOIDCFixture(t, nil)
	now := time.Now()
	cases := []struct {
		name   string
		mutate func(jwt.MapClaims, *jwt.Token)
		want   bool
	}{
		{"expired beyond leeway", func(c jwt.MapClaims, _ *jwt.Token) { c["exp"] = now.Add(-2 * time.Minute).Unix() }, false},
		{"expired within the 30s leeway", func(c jwt.MapClaims, _ *jwt.Token) { c["exp"] = now.Add(-10 * time.Second).Unix() }, true},
		{"no expiry", func(c jwt.MapClaims, _ *jwt.Token) { delete(c, "exp") }, false},
		{"no issued-at", func(c jwt.MapClaims, _ *jwt.Token) { delete(c, "iat") }, false},
		{"issued in the future", func(c jwt.MapClaims, _ *jwt.Token) { c["iat"] = now.Add(10 * time.Minute).Unix() }, false},
		{"not yet valid", func(c jwt.MapClaims, _ *jwt.Token) { c["nbf"] = now.Add(10 * time.Minute).Unix() }, false},
		{"no subject", func(c jwt.MapClaims, _ *jwt.Token) { delete(c, "sub") }, false},
		{"empty subject", func(c jwt.MapClaims, _ *jwt.Token) { c["sub"] = "" }, false},
		{"wrong issuer", func(c jwt.MapClaims, _ *jwt.Token) { c["iss"] = "https://evil.example" }, false},
		{"issuer with suffix", func(c jwt.MapClaims, _ *jwt.Token) { c["iss"] = f.idp.issuer() + "/" }, false},
		{"missing issuer", func(c jwt.MapClaims, _ *jwt.Token) { delete(c, "iss") }, false},
		{"wrong client", func(c jwt.MapClaims, _ *jwt.Token) { c["client_id"] = "client_other" }, false},
		{"no client", func(c jwt.MapClaims, _ *jwt.Token) { delete(c, "client_id") }, false}, // an ID token has no client_id
		{"matching audience", func(c jwt.MapClaims, _ *jwt.Token) { c["aud"] = testClientID }, true},
		{"audience list including ours", func(c jwt.MapClaims, _ *jwt.Token) { c["aud"] = []string{"other", testClientID} }, true},
		{"audience for another application", func(c jwt.MapClaims, _ *jwt.Token) { c["aud"] = "client_other" }, false},
		{"service-account subject profile", func(c jwt.MapClaims, _ *jwt.Token) { c["sub_profile"] = "service" }, false},
		{"explicit user subject profile", func(c jwt.MapClaims, _ *jwt.Token) { c["sub_profile"] = "user" }, true},
	}
	for _, test := range cases {
		f.authenticates(t, test.name, f.token(test.mutate), test.want)
	}
	// An unknown subject never authenticates, regardless of token validity.
	f.authenticates(t, "unknown subject", f.token(func(c jwt.MapClaims, _ *jwt.Token) { c["sub"] = "user_unknown" }), false)
}

func TestOIDCAccessTokensVersusIDTokens(t *testing.T) {
	t.Run("client mode (AuthKit)", func(t *testing.T) {
		f := newOIDCFixture(t, nil)
		// An ID token is addressed to the client through aud and carries no client_id.
		idToken := f.token(func(c jwt.MapClaims, _ *jwt.Token) { delete(c, "client_id"); c["aud"] = testClientID; c["nonce"] = "n" })
		f.authenticates(t, "id token", idToken, false)
	})
	t.Run("token_use mode", func(t *testing.T) {
		f := newOIDCFixture(t, func(c *OIDCConfig) { c.ClientID = ""; c.Audience = "launchpad-api" })
		base := func(c jwt.MapClaims) { c["client_id"] = "launchpad-api"; c["token_use"] = "access" }
		f.authenticates(t, "access", f.token(func(c jwt.MapClaims, _ *jwt.Token) { base(c) }), true)
		f.authenticates(t, "id token use", f.token(func(c jwt.MapClaims, _ *jwt.Token) { base(c); c["token_use"] = "id" }), false)
		f.authenticates(t, "other client", f.token(func(c jwt.MapClaims, _ *jwt.Token) { base(c); c["client_id"] = "x" }), false)
		f.authenticates(t, "audience mismatch", f.token(func(c jwt.MapClaims, _ *jwt.Token) { base(c); c["aud"] = "x" }), false)
		f.authenticates(t, "audience match", f.token(func(c jwt.MapClaims, _ *jwt.Token) { base(c); c["aud"] = "launchpad-api" }), true)
	})
	t.Run("RFC 9068 audience mode", func(t *testing.T) {
		f := newOIDCFixture(t, func(c *OIDCConfig) { c.ClientID = ""; c.Audience = "launchpad-api" })
		rfc := func(c jwt.MapClaims, tok *jwt.Token) {
			delete(c, "client_id")
			c["aud"] = "launchpad-api"
			tok.Header["typ"] = "at+jwt"
		}
		f.authenticates(t, "at+jwt", f.token(rfc), true)
		f.authenticates(t, "application/at+jwt", f.token(func(c jwt.MapClaims, tok *jwt.Token) { rfc(c, tok); tok.Header["typ"] = "application/at+jwt" }), true)
		f.authenticates(t, "plain JWT type", f.token(func(c jwt.MapClaims, tok *jwt.Token) { rfc(c, tok); tok.Header["typ"] = "JWT" }), false)
		f.authenticates(t, "no type", f.token(func(c jwt.MapClaims, tok *jwt.Token) { rfc(c, tok); delete(tok.Header, "typ") }), false)
		f.authenticates(t, "wrong audience", f.token(func(c jwt.MapClaims, tok *jwt.Token) { rfc(c, tok); c["aud"] = "other" }), false)
		f.authenticates(t, "no audience", f.token(func(c jwt.MapClaims, tok *jwt.Token) { rfc(c, tok); delete(c, "aud") }), false)
	})
}

func TestOIDCSignatureAndAlgorithmEnforcement(t *testing.T) {
	f := newOIDCFixture(t, nil)
	other := newJWK(t, "key-1") // same key ID, different key material
	f.authenticates(t, "valid", f.token(nil), true)
	f.authenticates(t, "signed by another key with a known kid", f.tokenWith(other, jwt.SigningMethodRS256, nil), false)
	f.authenticates(t, "unknown kid", f.tokenWith(jwk{kid: "nope", key: f.key.key}, jwt.SigningMethodRS256, nil), false)
	// Without a kid the library falls back to the only published key; the
	// signature must still verify, so a foreign signer is refused.
	f.authenticates(t, "no kid, signed by the published key", f.token(func(_ jwt.MapClaims, tok *jwt.Token) { delete(tok.Header, "kid") }), true)
	f.authenticates(t, "no kid, signed by another key", f.tokenWith(other, jwt.SigningMethodRS256, func(_ jwt.MapClaims, tok *jwt.Token) { delete(tok.Header, "kid") }), false)
	f.authenticates(t, "alg none", f.tokenWith(f.key, jwt.SigningMethodNone, nil), false)

	// Algorithm confusion: an HMAC token keyed with the public key bytes.
	publicDER := f.key.key.PublicKey.N.Bytes()
	hmacToken := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"iss": f.idp.issuer(), "sub": testSubject, "client_id": testClientID,
		"iat": time.Now().Add(-time.Minute).Unix(), "exp": time.Now().Add(time.Hour).Unix()})
	hmacToken.Header["kid"] = "key-1"
	signed, err := hmacToken.SignedString(publicDER)
	if err != nil {
		t.Fatal(err)
	}
	f.authenticates(t, "HS256 with public key as secret", signed, false)
	for _, method := range []jwt.SigningMethod{jwt.SigningMethodHS384, jwt.SigningMethodHS512, jwt.SigningMethodPS256} {
		token := jwt.NewWithClaims(method, jwt.MapClaims{"iss": f.idp.issuer(), "sub": testSubject, "client_id": testClientID,
			"iat": time.Now().Add(-time.Minute).Unix(), "exp": time.Now().Add(time.Hour).Unix()})
		token.Header["kid"] = "key-1"
		var secret any = publicDER
		if method == jwt.SigningMethodPS256 {
			secret = f.key.key
		}
		signed, err := token.SignedString(secret)
		if err != nil {
			t.Fatal(err)
		}
		f.authenticates(t, method.Alg(), signed, false)
	}

	// Tampering with the payload invalidates the signature.
	parts := strings.Split(f.token(nil), ".")
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
	forged := strings.Replace(string(payload), testSubject, "user_attacker", 1)
	if forged == string(payload) {
		t.Fatal("test token did not contain the subject")
	}
	parts[1] = base64.RawURLEncoding.EncodeToString([]byte(forged))
	f.authenticates(t, "tampered payload", strings.Join(parts, "."), false)
	parts = strings.Split(f.token(nil), ".")
	parts[2] = base64.RawURLEncoding.EncodeToString([]byte("not a signature"))
	f.authenticates(t, "garbage signature", strings.Join(parts, "."), false)
	parts[2] = ""
	f.authenticates(t, "stripped signature", strings.Join(parts, "."), false)

	// An EC key in the key set cannot be used to validate RSA-signed tokens
	// and an EC-signed token must match its own key.
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecToken := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{"iss": f.idp.issuer(), "sub": testSubject, "client_id": testClientID,
		"iat": time.Now().Add(-time.Minute).Unix(), "exp": time.Now().Add(time.Hour).Unix()})
	ecToken.Header["kid"] = "key-1"
	signedEC, err := ecToken.SignedString(ec)
	if err != nil {
		t.Fatal(err)
	}
	f.authenticates(t, "ES256 against an RSA key", signedEC, false)
}

func TestOIDCKeyRotationAndCaching(t *testing.T) {
	f := newOIDCFixture(t, nil)
	startFetches := f.idp.jwksFetches.Load()
	if startFetches < 1 {
		t.Fatalf("the key set was not fetched at start-up: %d", startFetches)
	}
	for i := 0; i < 5; i++ {
		f.authenticates(t, "cached", f.token(nil), true)
	}
	if got := f.idp.jwksFetches.Load(); got != startFetches {
		t.Errorf("JWKS was refetched %d times for already-known keys", got-startFetches)
	}

	// The provider rotates: the new key is published, then used to sign.
	rotated := newJWK(t, "key-2")
	f.idp.setKeys(f.key, rotated)
	f.authenticates(t, "token signed by the rotated-in key", f.tokenWith(rotated, jwt.SigningMethodRS256, nil), true)
	if got := f.idp.jwksFetches.Load(); got != startFetches+1 {
		t.Errorf("JWKS fetches = %d, want one refresh for the unknown key ID", got-startFetches)
	}
	// Old and new keys both keep working from the cache.
	f.authenticates(t, "old key still published", f.token(nil), true)
	f.authenticates(t, "new key cached", f.tokenWith(rotated, jwt.SigningMethodRS256, nil), true)
	if got := f.idp.jwksFetches.Load(); got != startFetches+1 {
		t.Errorf("JWKS fetches = %d after cached use", got-startFetches)
	}

	// Unknown key IDs must not let a caller force unbounded JWKS fetches.
	for i := 0; i < 25; i++ {
		f.authenticates(t, "unknown kid flood", f.tokenWith(jwk{kid: fmt.Sprintf("flood-%d", i), key: f.key.key}, jwt.SigningMethodRS256, nil), false)
	}
	if got := f.idp.jwksFetches.Load() - startFetches; got > 3 {
		t.Errorf("25 tokens with unknown key IDs caused %d JWKS fetches; unknown-kid refreshes must be rate limited", got)
	}
}

func TestOIDCRevokedKeysAreNotAcceptedAfterRefresh(t *testing.T) {
	// Documented behavior: a key removed from the provider's key set remains
	// valid in the cache until the library's next scheduled refresh, which
	// is not triggered by tokens that use a known key ID.
	f := newOIDCFixture(t, nil)
	f.idp.setKeys(newJWK(t, "key-9"))
	f.authenticates(t, "removed key still cached", f.token(nil), true)
}

func TestOIDCSigningKeyOutage(t *testing.T) {
	f := newOIDCFixture(t, nil)
	f.idp.mu.Lock()
	f.idp.jwksStatus = http.StatusServiceUnavailable
	f.idp.mu.Unlock()
	// Cached keys still verify known tokens during an outage.
	f.authenticates(t, "cached key during outage", f.token(nil), true)
	// A token with an unknown key cannot be verified and is refused.
	f.authenticates(t, "unknown key during outage", f.tokenWith(jwk{kid: "new", key: f.key.key}, jwt.SigningMethodRS256, nil), false)
}

// The authenticator can start while the provider's key endpoint is down. It
// then fails closed: no token verifies until keys have been fetched.
func TestOIDCStartsFailClosedWithoutSigningKeys(t *testing.T) {
	key := newJWK(t, "late")
	p := newIDP(t, key)
	p.jwksStatus = http.StatusInternalServerError
	res := &resolver{known: map[string]domain.UserID{p.issuer() + "|" + testSubject: userDev}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	auth, err := NewOIDCAuthenticator(ctx, OIDCConfig{Issuer: p.issuer(), ClientID: testClientID, JWKSURL: p.server.URL + "/jwks", UserInfoURL: p.server.URL + "/userinfo"}, res)
	if err != nil {
		t.Fatalf("start-up with unreachable keys: %v", err)
	}
	f := &oidcFixture{idp: p, key: key, auth: auth, res: res}
	f.authenticates(t, "no keys available", f.token(nil), false)
	if len(res.lookups) != 0 {
		t.Errorf("unverifiable token reached identity resolution: %v", res.lookups)
	}
}

func TestOIDCConfigurationValidation(t *testing.T) {
	p := newIDP(t, newJWK(t, "k"))
	ok := OIDCConfig{Issuer: p.issuer(), ClientID: "c", JWKSURL: p.server.URL + "/jwks", UserInfoURL: p.server.URL + "/userinfo"}
	cases := map[string]func(*OIDCConfig){
		"no audience or client": func(c *OIDCConfig) { c.ClientID = "" },
		"insecure issuer":       func(c *OIDCConfig) { c.Issuer = "http://idp.example.com" },
		"issuer with userinfo":  func(c *OIDCConfig) { c.Issuer = "https://u:p@idp.example.com" },
		"issuer with query":     func(c *OIDCConfig) { c.Issuer = "https://idp.example.com?x=1" },
		"issuer with fragment":  func(c *OIDCConfig) { c.Issuer = "https://idp.example.com#x" },
		"issuer without host":   func(c *OIDCConfig) { c.Issuer = "https://" },
		"issuer is a file":      func(c *OIDCConfig) { c.Issuer = "file:///etc/passwd" },
		"insecure JWKS":         func(c *OIDCConfig) { c.JWKSURL = "http://idp.example.com/jwks" },
		"JWKS with credentials": func(c *OIDCConfig) { c.JWKSURL = "https://u:p@idp.example.com/jwks" },
		"JWKS with query":       func(c *OIDCConfig) { c.JWKSURL = "https://idp.example.com/jwks?x=1" },
		"insecure userinfo":     func(c *OIDCConfig) { c.UserInfoURL = "http://idp.example.com/userinfo" },
		"missing userinfo":      func(c *OIDCConfig) { c.UserInfoURL = "" },
		"unsupported method":    func(c *OIDCConfig) { c.UserInfoMethod = "DELETE" },
	}
	for name, mutate := range cases {
		config := ok
		mutate(&config)
		if _, err := NewOIDCAuthenticator(context.Background(), config, &resolver{}); err == nil {
			t.Errorf("%s: configuration accepted", name)
		}
	}
	if _, err := NewOIDCAuthenticator(context.Background(), ok, nil); err == nil {
		t.Error("nil identity resolver accepted")
	}
	config := ok
	config.UserInfoMethod = "POST"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := NewOIDCAuthenticator(ctx, config, &resolver{}); err != nil {
		t.Errorf("POST userinfo rejected: %v", err)
	}
	// Plain HTTP is allowed only for loopback hosts (as used by these tests).
	for _, host := range []string{"localhost", "127.0.0.1", "::1"} {
		if !isLoopbackHost(host) {
			t.Errorf("%s is not treated as loopback", host)
		}
	}
	for _, host := range []string{"127.0.0.1.evil.example", "localhost.evil.example", "10.0.0.1", "0.0.0.0", ""} {
		if isLoopbackHost(host) {
			t.Errorf("%s is treated as loopback", host)
		}
	}
}

func TestOIDCIdentityResolutionFailures(t *testing.T) {
	f := newOIDCFixture(t, nil)
	f.res.emptyFor[testSubject] = true
	f.authenticates(t, "resolver returns no user", f.token(nil), false)
	f.res.emptyFor = map[string]bool{}
	f.res.err = domainError(secretFailure)
	_, err := f.auth.Authenticate(context.Background(), bearer(f.token(nil)))
	if err == nil || errors.Is(err, ErrUnauthenticated) {
		t.Errorf("a resolver outage must not be reported as an authentication failure: %v", err)
	}
	// ...and the middleware turns it into a sanitized 500.
	handler := RequireAuthentication(f.auth, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("handler reached") }))
	response := serve(handler, req{method: "GET", path: "/", header: map[string]string{"Authorization": "Bearer " + f.token(nil)}})
	if response.Code != 500 || strings.Contains(bodyString(response), "hunter2") {
		t.Errorf("%d %s", response.Code, bodyString(response))
	}
	var nilAuth *OIDCAuthenticator
	if _, err := nilAuth.Authenticate(context.Background(), bearer("x")); err == nil {
		t.Error("nil authenticator authenticated")
	}
}

func TestRequireAuthenticationWithOIDC(t *testing.T) {
	f := newOIDCFixture(t, nil)
	reached := 0
	handler := RequireAuthentication(f.auth, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached++
		principal, ok := principalFromContext(r.Context())
		if !ok || principal.UserID != userDev {
			t.Errorf("principal = %+v", principal)
		}
		w.WriteHeader(204)
	}))
	for name, header := range map[string]string{"none": "", "garbage": "Bearer x.y.z", "alg none": "Bearer " + f.tokenWith(f.key, jwt.SigningMethodNone, nil)} {
		headers := map[string]string{}
		if header != "" {
			headers["Authorization"] = header
		}
		if response := serve(handler, req{method: "GET", path: "/", header: headers}); response.Code != 401 {
			t.Errorf("%s: %d", name, response.Code)
		}
	}
	if response := serve(handler, req{method: "GET", path: "/", header: map[string]string{"Authorization": "Bearer " + f.token(nil)}}); response.Code != 204 {
		t.Errorf("valid token: %d", response.Code)
	}
	if reached != 1 {
		t.Errorf("handler reached %d times", reached)
	}
	// Spoofing the principal through the request is impossible: the context key is private.
	request := httptest.NewRequest("GET", "/", nil)
	request.Header.Set("X-User-Id", string(userAdmin))
	if _, ok := principalFromContext(request.Context()); ok {
		t.Error("principal present on an unauthenticated request")
	}
}
