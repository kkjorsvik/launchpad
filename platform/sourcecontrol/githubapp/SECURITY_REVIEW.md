# GitHub App verifier: security and reliability review

Scope: `client.go` in this package, reviewed with the tests in this directory.
All tests use a local `httptest` server and locally generated keys; nothing
contacts GitHub. Findings marked **fixed** have a regression test.

## Defects found and fixed

| # | Finding | Impact | Fix |
| --- | --- | --- | --- |
| 1 | `verifyDirectory` decoded the contents response into an object. GitHub returns a JSON **array** for a directory (an object only for a file, symlink or submodule). | Every real directory failed as `ErrProviderUnavailable`; source-directory verification could only succeed for a response shape GitHub does not send for directories. | Accept an array as a directory; still accept an object whose `type` is `dir`. `TestSourceDirectoryAcceptsDirectoryListing`. |
| 2 | A 403 caused by an exhausted primary or secondary rate limit was reported as `ErrRepositoryUnavailable`, `ErrCommitUnavailable` or `ErrSourcePathUnavailable`. | Users are told their repository, commit or directory is inaccessible (HTTP 422) when the provider is only throttling; the API's 502 path is never taken. | A 403 with `X-RateLimit-Remaining: 0` or `Retry-After` now returns `ErrProviderUnavailable`. `TestRateLimitIsNotReportedAsMissingRepository`. |
| 3 | `parseRepositoryURL` accepted `.` and `..` as owner or repository (for example `https://github.com/../repo`, also via `%2e%2e`). | The segments reach `/repos/...` paths and the token request body. Not exploitable for host redirection (the API base is a constant), but it lets user input form dot segments in provider paths. | Reject `.` and `..`. `TestParseRepositoryURLRejectsDotSegments`. |

Finding 1 follows GitHub's documented contents API behavior; it was not
confirmed against live GitHub because these tests must not contact it. It is
worth a manual check with a real App before relying on directory verification.

## Reviewed and found sound (covered by tests)

- **URL trust.** Only `https://github.com[:443]/owner/repo[.git]` is accepted. The API host is a package constant, so a user URL chooses only owner and repository name. Userinfo, other hosts, look-alike hosts, ports, queries, fragments and extra segments are rejected before any request.
- **Redirects.** Only `https://api.github.com`, at most one hop. Off-host, `http://`, scheme-relative and longer chains are not followed and the credential is never sent elsewhere.
- **Credential exposure.** Errors are fixed sentinel values. Provider bodies, tokens, app JWTs, key paths and key material never appear in errors, and the package writes nothing to the standard logger. App JWT goes only to `/app/...`; installation tokens only to repository endpoints.
- **Token scope.** Each installation token is requested for one repository with read-only `metadata` and `contents`, and cached per lower-cased `owner/repo`; tokens are not shared across repositories.
- **JWT.** RS256, `iss` is the App ID, `iat` is backdated 60 s, lifetime is 600 s in total (`exp` = now + 540 s), below GitHub's 10-minute cap.
- **Bounded I/O.** 12 s client timeout; response bodies are read through a 2 MiB limit (oversized responses fail). Context cancellation and deadlines are honoured.
- **Concurrency.** The cache is mutex-protected; tests run under `-race` with concurrent cold and warm access.

## Remaining limitations and follow-ups (not changed here)

1. **No single-flight on token minting.** Concurrent cold requests each list installations and mint a token. Safe, but wasteful and rate-limit-prone. Bounded by the number of concurrent callers.
2. **Cache never evicts.** Entries are replaced when stale but never removed; growth is bounded by distinct repositories verified. A restart clears it.
3. **Installation lookup stops after 20 pages (2,000 installations)**; later installations are treated as "repository unavailable". It is also repeated for every token mint.
4. **Token endpoint failures are coarse.** A 404/403/422 when minting a token (for example the installation does not include the repository) is returned as a raw internal error or `ErrProviderUnavailable`, not `ErrRepositoryUnavailable`. The API maps it to 502. Changing this alters the contract and deserves a decision.
5. **Cancellation cause is lost.** `context.Canceled` and `DeadlineExceeded` become `ErrProviderUnavailable`.
6. **Unexported sentinels can escape.** A 403/404 from the installation list or token endpoints returns `errForbidden`/`errNotFound` directly. Tests pin this.
7. **No GitHub Enterprise Server support**: `apiBase` and the redirect check are fixed to `api.github.com`.
8. **`VerifyCommit` does not itself require a 40/64-hex input.** It stays safe because it accepts only an exact, case-insensitive match with the SHA GitHub returns (abbreviations, branches, tags and `HEAD` are rejected), and callers validate the format first (`domain.ValidateReleaseSource`). Failures for malformed input are indistinguishable from provider errors in some cases.
9. **A trailing `?` or `//` after the host** is accepted by `parseRepositoryURL`; the API layer's `canonicalRepositoryURL` rejects the former. Harmless but inconsistent.
10. **Rate limiting is only classified, not retried**; there is no backoff or `Retry-After` handling.
11. The pinned `X-GitHub-Api-Version` value is not validated against GitHub.
