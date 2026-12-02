package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var ErrAPIURLMustBeLoopback = errors.New("worker API URL must use a loopback address")

// Client can only send the worker credential to the local Launchpad API.
type Client struct {
	baseURL    *url.URL
	token      string
	workerID   string
	httpClient *http.Client
}

func NewClient(apiURL, token, workerID string) (*Client, error) {
	parsed, err := url.Parse(strings.TrimSpace(apiURL))
	if err != nil || parsed == nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return nil, ErrAPIURLMustBeLoopback
	}
	host := parsed.Hostname()
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return nil, ErrAPIURLMustBeLoopback
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	token = strings.TrimSpace(token)
	if len([]byte(token)) < 32 {
		return nil, errors.New("worker token must contain at least 32 bytes")
	}
	if !validWorkerID(workerID) {
		return nil, errors.New("worker ID must use letters, numbers, dot, underscore, or hyphen")
	}
	return &Client{baseURL: parsed, token: token, workerID: workerID,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}}, nil
}

type ClaimedJob struct {
	ID             string                 `json:"id"`
	RequestID      string                 `json:"request_id"`
	Attempt        uint32                 `json:"attempt"`
	LeaseToken     string                 `json:"lease_token"`
	LeaseExpiresAt string                 `json:"lease_expires_at"`
	ServiceID      string                 `json:"service_id"`
	EnvironmentID  string                 `json:"environment_id"`
	ReleaseID      string                 `json:"release_id"`
	SourceCommit   string                 `json:"source_commit"`
	Sources        []ClaimedReleaseSource `json:"sources"`
	ImageDigest    string                 `json:"image_digest"`
}

type ClaimedReleaseSource struct {
	ServiceRepositoryID string `json:"service_repository_id"`
	RepositoryID        string `json:"repository_id"`
	RepositoryURL       string `json:"repository_url"`
	SourcePath          string `json:"source_path"`
	Commit              string `json:"commit"`
}

func (client *Client) Claim(ctx context.Context) (*ClaimedJob, error) {
	var job ClaimedJob
	status, err := client.post(ctx, "/internal/v1/jobs/claim", map[string]string{"worker_id": client.workerID}, &job)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNoContent {
		return nil, nil
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("claim job: API returned HTTP %d", status)
	}
	return &job, nil
}

func (client *Client) CompleteFailed(ctx context.Context, job ClaimedJob, outcomeCode string) (string, error) {
	var response struct {
		JobID  string `json:"job_id"`
		Status string `json:"status"`
	}
	path := "/internal/v1/jobs/" + url.PathEscape(job.ID) + "/complete"
	status, err := client.post(ctx, path, map[string]string{
		"worker_id": client.workerID, "lease_token": job.LeaseToken,
		"outcome": "failed", "outcome_code": outcomeCode,
	}, &response)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("complete job: API returned HTTP %d", status)
	}
	if response.JobID != job.ID || response.Status != "failed" {
		return "", errors.New("worker API returned an unexpected job completion")
	}
	return response.Status, nil
}

func (client *Client) post(ctx context.Context, path string, input any, output any) (int, error) {
	body, err := json.Marshal(input)
	if err != nil {
		return 0, fmt.Errorf("encode worker request: %w", err)
	}
	endpoint := *client.baseURL
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + path
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("create worker request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+client.token)
	request.Header.Set("Content-Type", "application/json")
	response, err := client.httpClient.Do(request)
	if err != nil {
		return 0, fmt.Errorf("call local Launchpad API: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNoContent {
		return response.StatusCode, nil
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 32*1024))
	if err != nil {
		return 0, fmt.Errorf("read worker API response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return response.StatusCode, nil
	}
	if output != nil {
		if err := json.Unmarshal(data, output); err != nil {
			return 0, fmt.Errorf("decode worker API response: %w", err)
		}
	}
	return response.StatusCode, nil
}

func validWorkerID(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if !(char >= 'a' && char <= 'z') && !(char >= 'A' && char <= 'Z') && !(char >= '0' && char <= '9') && char != '.' && char != '_' && char != '-' {
			return false
		}
	}
	return true
}
