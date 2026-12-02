package githubapp

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

const apiBase = "https://api.github.com"

type Client struct {
	appID      string
	privateKey *rsa.PrivateKey
	http       *http.Client
	mu         sync.Mutex
	tokens     map[string]installationToken
}

type installationToken struct {
	value     string
	expiresAt time.Time
}

func New(appID, privateKeyPath string) (*Client, error) {
	appID = strings.TrimSpace(appID)
	privateKeyPath = strings.TrimSpace(privateKeyPath)
	if appID == "" || privateKeyPath == "" {
		return nil, sourcecontrol.ErrNotConfigured
	}
	pemBytes, err := os.ReadFile(privateKeyPath)
	if err != nil {
		return nil, errors.New("read GitHub App private key file")
	}
	return NewWithPrivateKey(appID, pemBytes)
}

// NewWithPrivateKey constructs a client from already-authorized in-memory key
// material. It performs no file, environment, or network access.
func NewWithPrivateKey(appID string, pemBytes []byte) (*Client, error) {
	if strings.TrimSpace(appID) == "" {
		return nil, sourcecontrol.ErrNotConfigured
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("GitHub App private key is not valid PEM")
	}
	var privateKey *rsa.PrivateKey
	if parsed, parseErr := x509.ParsePKCS1PrivateKey(block.Bytes); parseErr == nil {
		privateKey = parsed
	} else {
		parsedKey, parseErr := x509.ParsePKCS8PrivateKey(block.Bytes)
		if parseErr != nil {
			return nil, errors.New("GitHub App private key could not be parsed")
		}
		var ok bool
		privateKey, ok = parsedKey.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("GitHub App private key must use RSA")
		}
	}
	if privateKey.N.BitLen() < 2048 {
		return nil, errors.New("GitHub App RSA private key must be at least 2048 bits")
	}
	return &Client{appID: appID, privateKey: privateKey, tokens: make(map[string]installationToken), http: &http.Client{
		Timeout: 12 * time.Second,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if request.URL.Scheme != "https" || request.URL.Host != "api.github.com" || len(via) >= 2 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}}, nil
}

func (client *Client) VerifyRepository(ctx context.Context, repositoryURL, sourcePath string) (sourcecontrol.RepositoryVerification, error) {
	owner, repository, err := parseRepositoryURL(repositoryURL)
	if err != nil {
		return sourcecontrol.RepositoryVerification{}, err
	}
	token, err := client.installationToken(ctx, owner, repository)
	if err != nil {
		return sourcecontrol.RepositoryVerification{}, err
	}
	var result struct {
		ID            int64  `json:"id"`
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
	}
	endpoint := apiBase + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repository)
	if err := client.getJSON(ctx, endpoint, token, &result); err != nil {
		if errors.Is(err, errNotFound) || errors.Is(err, errForbidden) {
			return sourcecontrol.RepositoryVerification{}, sourcecontrol.ErrRepositoryUnavailable
		}
		return sourcecontrol.RepositoryVerification{}, err
	}
	if result.ID <= 0 || result.DefaultBranch == "" || !strings.EqualFold(result.FullName, owner+"/"+repository) {
		return sourcecontrol.RepositoryVerification{}, sourcecontrol.ErrProviderUnavailable
	}
	sourcePath = strings.TrimSpace(sourcePath)
	if sourcePath != "" && sourcePath != "." {
		if err := client.verifyDirectory(ctx, owner, repository, result.DefaultBranch, sourcePath, token); err != nil {
			return sourcecontrol.RepositoryVerification{}, err
		}
	}
	return sourcecontrol.RepositoryVerification{Provider: "github", ExternalID: strconv.FormatInt(result.ID, 10),
		DefaultBranch: result.DefaultBranch, VerifiedAt: time.Now().UTC()}, nil
}

func (client *Client) VerifyCommit(ctx context.Context, repositoryURL, commit string) error {
	owner, repository, err := parseRepositoryURL(repositoryURL)
	if err != nil {
		return err
	}
	token, err := client.installationToken(ctx, owner, repository)
	if err != nil {
		return err
	}
	var result struct {
		SHA string `json:"sha"`
	}
	endpoint := apiBase + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repository) + "/commits/" + url.PathEscape(commit)
	if err := client.getJSON(ctx, endpoint, token, &result); err != nil {
		if errors.Is(err, errNotFound) || errors.Is(err, errForbidden) {
			return sourcecontrol.ErrCommitUnavailable
		}
		return err
	}
	if !strings.EqualFold(result.SHA, commit) {
		return sourcecontrol.ErrCommitUnavailable
	}
	return nil
}

func (client *Client) verifyDirectory(ctx context.Context, owner, repository, branch, sourcePath, token string) error {
	parts := strings.Split(sourcePath, "/")
	endpoint := apiBase + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repository) + "/contents"
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return sourcecontrol.ErrSourcePathUnavailable
		}
		endpoint += "/" + url.PathEscape(part)
	}
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return sourcecontrol.ErrSourcePathUnavailable
	}
	query := parsed.Query()
	query.Set("ref", branch)
	parsed.RawQuery = query.Encode()
	// The contents API returns a JSON array of entries for a directory and a
	// single object (with its own "type") for a file, symlink or submodule.
	var raw json.RawMessage
	if err := client.getJSON(ctx, parsed.String(), token, &raw); err != nil {
		if errors.Is(err, errNotFound) || errors.Is(err, errForbidden) {
			return sourcecontrol.ErrSourcePathUnavailable
		}
		return err
	}
	if trimmed := bytes.TrimSpace(raw); len(trimmed) > 0 && trimmed[0] == '[' {
		return nil
	}
	var result struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return sourcecontrol.ErrProviderUnavailable
	}
	if result.Type != "dir" {
		return sourcecontrol.ErrSourcePathUnavailable
	}
	return nil
}

func (client *Client) installationToken(ctx context.Context, owner, repository string) (string, error) {
	cacheKey := strings.ToLower(owner + "/" + repository)
	client.mu.Lock()
	cached, ok := client.tokens[cacheKey]
	client.mu.Unlock()
	if ok && time.Now().Add(5*time.Minute).Before(cached.expiresAt) {
		return cached.value, nil
	}
	appJWT, err := client.appJWT()
	if err != nil {
		return "", sourcecontrol.ErrProviderUnavailable
	}
	var installations []struct {
		ID      int64 `json:"id"`
		Account struct {
			Login string `json:"login"`
		} `json:"account"`
	}
	for page := 1; page <= 20; page++ {
		endpoint := apiBase + "/app/installations?per_page=100&page=" + strconv.Itoa(page)
		current := make([]struct {
			ID      int64 `json:"id"`
			Account struct {
				Login string `json:"login"`
			} `json:"account"`
		}, 0)
		if err := client.getJSON(ctx, endpoint, appJWT, &current); err != nil {
			return "", err
		}
		installations = append(installations, current...)
		if len(current) < 100 {
			break
		}
	}
	var installationID int64
	for _, installation := range installations {
		if strings.EqualFold(installation.Account.Login, owner) {
			installationID = installation.ID
			break
		}
	}
	if installationID == 0 {
		return "", sourcecontrol.ErrRepositoryUnavailable
	}
	requestBody, _ := json.Marshal(struct {
		Repositories []string          `json:"repositories"`
		Permissions  map[string]string `json:"permissions"`
	}{Repositories: []string{repository}, Permissions: map[string]string{"metadata": "read", "contents": "read"}})
	endpoint := apiBase + "/app/installations/" + strconv.FormatInt(installationID, 10) + "/access_tokens"
	var tokenResponse struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := client.requestJSON(ctx, http.MethodPost, endpoint, appJWT, requestBody, &tokenResponse); err != nil {
		return "", err
	}
	if tokenResponse.Token == "" || tokenResponse.ExpiresAt.IsZero() {
		return "", sourcecontrol.ErrProviderUnavailable
	}
	client.mu.Lock()
	client.tokens[cacheKey] = installationToken{value: tokenResponse.Token, expiresAt: tokenResponse.ExpiresAt}
	client.mu.Unlock()
	return tokenResponse.Token, nil
}

func (client *Client) appJWT() (string, error) {
	now := time.Now().UTC().Unix()
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iat": now - 60, "exp": now + 540, "iss": client.appID})
	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(unsigned))
	signature, err := rsa.SignPKCS1v15(rand.Reader, client.privateKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign GitHub App request: %w", err)
	}
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

var (
	errNotFound  = errors.New("GitHub resource not found")
	errForbidden = errors.New("GitHub denied access")
)

func (client *Client) getJSON(ctx context.Context, endpoint, bearer string, target any) error {
	return client.requestJSON(ctx, http.MethodGet, endpoint, bearer, nil, target)
}

func (client *Client) requestJSON(ctx context.Context, method, endpoint, bearer string, body []byte, target any) error {
	request, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return sourcecontrol.ErrProviderUnavailable
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	request.Header.Set("Authorization", "Bearer "+bearer)
	if method != http.MethodGet {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.http.Do(request)
	if err != nil {
		return sourcecontrol.ErrProviderUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return errNotFound
	}
	if response.StatusCode == http.StatusForbidden {
		// GitHub reports exhausted primary and secondary rate limits as 403.
		// That is a transient provider condition, not proof that the repository
		// is inaccessible to the installation.
		if rateLimited(response.Header) {
			return sourcecontrol.ErrProviderUnavailable
		}
		return errForbidden
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return sourcecontrol.ErrProviderUnavailable
	}
	limited := io.LimitReader(response.Body, 2<<20)
	if err := json.NewDecoder(limited).Decode(target); err != nil {
		return sourcecontrol.ErrProviderUnavailable
	}
	return nil
}

func rateLimited(header http.Header) bool {
	return header.Get("X-RateLimit-Remaining") == "0" || header.Get("Retry-After") != ""
}

func parseRepositoryURL(value string) (string, string, error) {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Scheme != "https" || !strings.EqualFold(parsed.Hostname(), "github.com") ||
		(parsed.Port() != "" && parsed.Port() != "443") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", "", sourcecontrol.ErrUnsupportedRepository
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) != 2 {
		return "", "", sourcecontrol.ErrUnsupportedRepository
	}
	owner, repository := parts[0], strings.TrimSuffix(parts[1], ".git")
	if owner == "" || repository == "" || strings.ContainsAny(owner+repository, "\\%") ||
		owner == "." || owner == ".." || repository == "." || repository == ".." {
		return "", "", sourcecontrol.ErrUnsupportedRepository
	}
	return owner, repository, nil
}
