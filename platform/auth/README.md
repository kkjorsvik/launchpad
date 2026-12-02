# Authentication: generic OIDC browser login

Launchpad can sign people in to the console through any standards-compliant
OpenID Connect provider (Keycloak, Authentik, and similar) using Authorization
Code Flow with PKCE (S256). WorkOS AuthKit remains supported and unchanged.

## Architecture

```
platform/auth/oidcclient      protocol only; no dependency on Launchpad's model
  metadata.go   discovery + endpoint policy
  client.go     authorization URL, code exchange, ID-token validation
  seal.go       AES-256-GCM cookie sealing (HKDF per purpose), replay guard
  oidctest/     deterministic MOCK provider used by tests
platform/api/oidc_browser.go  HTTP adapter: /auth/login, /callback, /session, /logout
platform/api/workos_auth.go   WorkOS adapter (unchanged behavior)
platform/cmd/launchpad-platform/oidc_browser.go   operator configuration -> wiring
```

Principles this implements:

- **Authentication establishes external identity only.** The result of a login
  is an (issuer, subject) pair, plus the provider-verified email when supplied.
  Launchpad resolves that pair through the existing `IdentityResolver` on every
  request, so users, memberships, status, and authorization are enforced
  exactly as for bearer tokens and WorkOS sessions. A successful login grants
  nothing by itself.
- **Identity is (issuer, subject).** Email is never used to find or link an
  account. A new subject with an existing user's email gets no access.
- **Trust configuration is operator-owned.** Endpoints come from environment
  configuration (discovery or explicit URLs), never from requests, users,
  organization administrators, or the database.
- **Human browser login is separate from machine auth.** Bearer-token API
  authentication is delegated unchanged to the existing verifier. ID tokens are
  never accepted as API credentials (they lack the RFC 9068 `at+jwt` type and
  the API audience; tested).
- **No passwords.** Launchpad stores no credentials for people.
- **One provider per deployment** in this increment.

Reused from the WorkOS implementation (shared functions, same behavior):
CSRF double-submit protection, console routes and CSP, return-path allow-list,
secure headers, cookie names, `/auth/session` probe. WorkOS-specific code (its
SDK, sealed WorkOS session, token refresh, logout URL) is not reused: the
WorkOS session format is owned by the WorkOS SDK.

## Configuration

Browser login is enabled by setting `LAUNCHPAD_OIDC_CLIENT_ID` with
`LAUNCHPAD_AUTH_PROVIDER=oidc`. If any browser variable is set without a client
ID, startup fails (no silent fallback). The existing `LAUNCHPAD_OIDC_ISSUER`,
`_AUDIENCE`, `_JWKS_URL`, `_USERINFO_URL` are still required (bearer tokens).

| Variable | Required | Meaning |
| --- | --- | --- |
| `LAUNCHPAD_OIDC_CLIENT_ID` | yes | OAuth client registered at the provider |
| `LAUNCHPAD_OIDC_CLIENT_SECRET` | no | Empty = public client (PKCE only, auth method `none`) |
| `LAUNCHPAD_OIDC_CLIENT_AUTH_METHOD` | no | `client_secret_basic` (default with a secret), `client_secret_post`, `none`. `private_key_jwt` is not supported |
| `LAUNCHPAD_OIDC_REDIRECT_URI` | yes | Exactly `<browser origin>/auth/callback` |
| `LAUNCHPAD_BROWSER_ORIGIN` | yes | Origin users type in the browser. HTTPS in production |
| `LAUNCHPAD_SESSION_SECRET` | yes | ≥ 32 bytes (`openssl rand -hex 32`). Seals cookies; rotating it signs everyone out |
| `LAUNCHPAD_OIDC_SCOPES` | no | Default `openid email`. Must include `openid`. `email` is needed for invitation acceptance |
| `LAUNCHPAD_OIDC_SESSION_TTL` | no | Absolute session lifetime, 5m to 24h, default 8h |
| `LAUNCHPAD_OIDC_LOGOUT_REDIRECT_URI` | no | Default `<origin>/`; must be same origin |
| `LAUNCHPAD_OIDC_AUTHORIZATION_URL`, `LAUNCHPAD_OIDC_TOKEN_URL` | no | Both or neither. Explicit endpoints; skips discovery |
| `LAUNCHPAD_OIDC_END_SESSION_URL` | no | Overrides the discovered end-session endpoint |
| `LAUNCHPAD_OIDC_EXTRA_ENDPOINT_HOSTS` | no | Comma-separated hosts allowed for discovered endpoints besides the issuer's host |
| `LAUNCHPAD_COOKIE_SECURE` | no | Default false in the app; the packaging defaults it to true |

### Endpoint security policy

Discovery fetches `<issuer>/.well-known/openid-configuration` (no redirects,
10 s, 1 MiB cap) and requires:

1. the document's `issuer` equals `LAUNCHPAD_OIDC_ISSUER` exactly;
2. every endpoint is HTTPS (plain HTTP only to a loopback host, for local tests),
   has no embedded credentials or fragment;
3. every discovered endpoint is on the **issuer's host**, or on a host the
   operator listed in `LAUNCHPAD_OIDC_EXTRA_ENDPOINT_HOSTS`;
4. `jwks_uri` equals the configured `LAUNCHPAD_OIDC_JWKS_URL`, so a single key
   set is trusted for ID tokens and access tokens;
5. if advertised, `response_types_supported` includes `code`,
   `code_challenge_methods_supported` includes `S256`, and the configured
   client-authentication method is in `token_endpoint_auth_methods_supported`;
6. if `authorization_response_iss_parameter_supported` is true, callbacks must
   carry a matching `iss` (RFC 9207).

Explicitly configured endpoints are operator-trusted but still must satisfy the
transport rules (2).

## Login and session lifecycle

1. `GET /auth/login[?return_to=]`: generates `state`, `nonce` (32 random bytes
   each) and a 64-character PKCE verifier; stores them in a sealed, HttpOnly,
   `SameSite=Lax` cookie scoped to `/auth/callback` (10 min); redirects to the
   provider with `response_type=code`, `code_challenge_method=S256`.
   `return_to` maps onto an allow-list (`/console/` or `/auth/session`);
   anything else becomes `/console/`.
2. Provider authenticates the person and redirects to `/auth/callback`.
3. `GET /auth/callback`: clears the flow cookie unconditionally; opens the flow
   (AEAD, age ≤ 10 min); consumes the flow in a single-use guard; checks `state`
   (constant time), a provider `error` (never reflected), `iss` if present, a
   single `code`; exchanges the code with the PKCE verifier and client
   authentication; validates the ID token; issues a **new** session and CSRF
   token; redirects to the allow-listed destination.
4. **ID-token validation:** signature against the configured JWKS (RS/PS/ES/EdDSA
   only; `none` and HMAC refused), exact `iss`, `aud` containing the client ID
   (with several audiences `azp` is required and must equal the client ID),
   `exp` and `iat` required (30 s leeway), `nonce` equals the flow's,
   non-empty `sub`, optional `at_hash` verified when present.
5. **Session:** a sealed cookie (`launchpad_session`, HttpOnly, `SameSite=Lax`,
   `Secure` when configured) holding only issuer, subject, email, verified
   flag and expiry. **No access, refresh, or ID token is stored or sent to the
   browser.** `launchpad_csrf` (readable, `SameSite=Strict`) carries the CSRF
   token; state-changing requests with the session cookie need a matching
   `Origin` and `X-CSRF-Token`.
6. **Every request** re-resolves (issuer, subject) to a Launchpad user, so
   suspension or membership changes apply immediately.
7. **Expiry:** absolute (default 8 h); there is no refresh. When it expires the
   user signs in again (usually silent at the provider while its own session
   lives). Not storing refresh tokens is deliberate: the cookie never carries a
   credential that could be replayed against the provider.
8. **Logout:** `POST /auth/logout` (CSRF protected) clears the cookies and
   returns a redirect: the provider's end-session endpoint with `client_id` and
   `post_logout_redirect_uri` (no `id_token_hint`, since ID tokens are not
   retained), or the logout redirect URI if the provider has none.

An explicit `Authorization` header always takes precedence over the cookie, so
a bad bearer credential never falls back to a session.

## Security properties (and where they are tested)

| Property | Test |
| --- | --- |
| state, nonce, PKCE S256, single-use code | `auth/oidcclient/client_test.go`, `api/oidc_browser_test.go` |
| issuer / audience / azp / exp / iat / sub / forged / unsigned / HMAC-confusion tokens | `TestIDTokenValidation`, `TestUnsignedAndSymmetricTokensAreRejected` |
| callback replay (including with a fresh valid code) | `TestCallbackReplayIsBlocked` |
| token-exchange failure vs provider outage (401 vs 503) | `TestTokenEndpointFailures`, `TestProviderUnavailableIsReportedAs503` |
| open redirect, reflected input | `TestOpenRedirectIsImpossible`, `TestCallbackRejections` |
| cookie attributes, session fixation, expiry, tampering, cross-purpose reuse | `TestBrowserLoginEndToEnd`, `TestSecureCookieAttributes`, `TestSessionExpiryAndTampering`, `TestSessionFixationAndRotation` |
| CSRF | `TestCSRFProtectionForBrowserSessions` |
| unknown / suspended users, suspended membership, no email linking | `TestUnknownAndSuspendedLaunchpadUsersGetNoAccess`, `TestSuspensionTakesEffectOnTheNextRequest`, `TestNoAutomaticAccountLinkingByEmail` |
| ID tokens are not API credentials | `TestBearerTokensStillWorkAndIDTokensAreNotAPICredentials` |
| no credentials in logs, bodies, headers, cookies | `TestCredentialsNeverAppearInLogsOrResponses` |
| discovery policy and startup fail-closed | `TestDiscovery`, `cmd/launchpad-platform/oidc_browser_test.go` |

**Mock versus real:** all of the above run against `oidctest`, a mock provider.
Real-provider interoperability is demonstrated separately against a disposable
Keycloak by `packaging/platform/scripts/oidc-interop-test.sh` (see the packaging
README). Authentik was not tested.

## Limitations and deferred work

- Single provider only. Multi-provider login needs a provider registry and a
  per-provider issuer allow-list; user identities are already keyed by
  (issuer, subject), so a future linking table (not email matching) can attach
  several identities to one user. **No schema change was made here.**
- No refresh or idle timeout; sessions end at a fixed time. Provider-side
  revocation is not observed before then (Launchpad-side suspension is).
- The replay guard is in memory (single API instance, which the deployment
  already requires). The provider's single-use authorization code is the second
  layer.
- Access-token (bearer) validation still requires RFC 9068 `at+jwt` tokens or
  the WorkOS/Cognito shapes. Keycloak's default access tokens use `typ: Bearer`
  and are not accepted by the bearer path; this increment adds browser login
  only and does not change bearer rules.
- `private_key_jwt`/`client_secret_jwt` client authentication, `prompt`/
  `max_age`/`acr` policy, back-channel logout, and MFA enforcement are not
  implemented.
- A provider using a private CA needs the CA in the process's trust store
  (Go honors `SSL_CERT_FILE`/`SSL_CERT_DIR`); the packaging does not yet mount one.
- The ID-token `email` claim is trusted only with `email_verified`; providers
  that omit it need the `email` scope and UserInfo (used once at login, when the
  UserInfo `sub` matches).
