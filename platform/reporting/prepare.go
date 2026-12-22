package reporting

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/kkjorsvik/launchpad/platform/artifacts"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/observations"
)

var positiveDecimal = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)

type preparedArtifact struct {
	Name      string              `json:"name"`
	Type      domain.ArtifactType `json:"type"`
	MediaType string              `json:"media_type"`
	Locator   map[string]string   `json:"locator"`
	Digest    string              `json:"digest"`
}

// prepareIntegration creates only non-secret input files; it never sends an
// HTTP request, starts a subprocess, or executes a deployment.
func prepareIntegration(args []string, stdin io.Reader, lookup func(string) (string, bool)) (any, string, *failure) {
	invalid := func() (any, string, *failure) { return nil, "", fail("invalid_preparation", ExitInvalid) }
	if len(args) == 0 || (args[0] != "woodpecker" && args[0] != "github-actions") {
		return nil, "", fail("invalid_arguments", ExitUsage)
	}
	system := args[0]
	f := flags("prepare " + system)
	target := f.String("target", "", "")
	output := f.String("output", "", "")
	sourceCommit := f.String("source-commit", "", "")
	expected := f.String("expected-gitops-commit", "", "")
	digest := f.String("digest", "", "")
	job := f.String("job", "", "")
	attemptFlag := f.Int("attempt", 0, "")
	objectVersion := f.String("object-version", "", "")
	omitURL := f.Bool("omit-url", false, "")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 || *target == "" || *output == "" || *attemptFlag < 0 {
		return nil, "", fail("invalid_arguments", ExitUsage)
	}
	env := func(key string) string { v, _ := lookup(key); return v }
	trigger := env("CI_COMMIT_SHA")
	commit := trigger
	repo, number := env("CI_REPO"), env("CI_PIPELINE_NUMBER")
	attempt := *attemptFlag
	ref := domain.ExternalPipelineReference{Repository: repo, Number: number, Workflow: env("CI_WORKFLOW_NAME"), Label: "Pipeline #" + number}
	key := repo + ":" + number
	if system == "woodpecker" {
		if *job == "" {
			*job = "deploy"
		}
		if attempt == 0 {
			attempt = 1
			if reruns := env("CI_PIPELINE_RERUNS"); reruns != "" {
				n, err := strconv.ParseUint(reruns, 10, 31)
				if err != nil || n >= 2147483647 || strconv.FormatUint(n, 10) != reruns {
					return invalid()
				}
				attempt = int(n) + 1
			}
		}
		if !*omitURL {
			ref.URL = env("CI_PIPELINE_URL")
		}
	} else {
		commit = env("GITHUB_SHA")
		repo, number = env("GITHUB_REPOSITORY"), env("GITHUB_RUN_NUMBER")
		repoID, runID := env("GITHUB_REPOSITORY_ID"), env("GITHUB_RUN_ID")
		if !positiveDecimal.MatchString(repoID) || !positiveDecimal.MatchString(runID) {
			return invalid()
		}
		key = repoID + ":" + runID
		if *job == "" {
			*job = env("GITHUB_JOB")
		}
		if attempt == 0 {
			n, err := strconv.ParseUint(env("GITHUB_RUN_ATTEMPT"), 10, 31)
			if err != nil || n == 0 || strconv.FormatUint(n, 10) != env("GITHUB_RUN_ATTEMPT") {
				return invalid()
			}
			attempt = int(n)
		}
		ref = domain.ExternalPipelineReference{Repository: repo, Number: number, Workflow: env("GITHUB_WORKFLOW"), Label: "Run #" + number}
		// GitHub defaults an unnamed workflow to a dot-prefixed YAML path,
		// which is outside the bounded optional display alphabet. Omit the
		// optional workflow in that case rather than losing the whole report.
		if !*omitURL {
			server := env("GITHUB_SERVER_URL")
			origin, err := url.Parse(server)
			if err != nil || origin.Scheme != "https" || origin.Hostname() == "" || origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" || origin.Opaque != "" || strings.ContainsAny(server, "?#%\\") {
				return invalid()
			}
			ref.URL = server + "/" + repo + "/actions/runs/" + runID
		}
	}
	if *sourceCommit != "" {
		if *expected == "" {
			return invalid()
		}
		commit = *sourceCommit
	}
	if domain.ValidateReleaseSource(commit) != nil || domain.ValidateImageDigest(*digest) != nil || !identifier.MatchString(*job) || len(*job) > 80 || attempt < 1 || attempt > 2147483647 {
		return invalid()
	}
	raw, err := readInput(*target, stdin, observationLimit)
	if err != nil {
		return nil, "", err
	}
	var config struct {
		Artifact             preparedArtifact           `json:"artifact"`
		Header               map[string]json.RawMessage `json:"header"`
		ServiceRepositoryID  string                     `json:"service_repository_id,omitempty"`
		ServiceRepositoryURL string                     `json:"service_repository_url,omitempty"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&config) != nil || dec.Decode(new(any)) != io.EOF || config.Header == nil || config.Artifact.Locator == nil {
		return invalid()
	}
	for _, key := range []string{"run", "release", "events"} {
		if _, exists := config.Header[key]; exists {
			return invalid()
		}
	}
	var source struct {
		System   string `json:"system"`
		Instance string `json:"instance"`
	}
	if json.Unmarshal(config.Header["source"], &source) != nil || source.System != system {
		return invalid()
	}
	registered := domain.MachineSource{System: source.System, Instance: source.Instance}
	if registered.Validate() != nil {
		return invalid()
	}
	var targetRef struct {
		Service struct {
			ID string `json:"id"`
		} `json:"service"`
	}
	if json.Unmarshal(config.Header["target"], &targetRef) != nil || !identifier.MatchString(targetRef.Service.ID) || targetRef.Service.ID == "." || targetRef.Service.ID == ".." {
		return invalid()
	}
	// Workflow is optional. Names outside the display alphabet (including
	// an unnamed GitHub workflow's dot-prefixed path) are omitted, not rewritten.
	if ref.Workflow != "" {
		candidate := ref
		candidate.Workflow = ""
		if observations.ValidatePipelineReference(registered, ref) != nil && observations.ValidatePipelineReference(registered, candidate) == nil {
			ref = candidate
		}
	}
	if observations.ValidatePipelineReference(registered, ref) != nil {
		return invalid()
	}
	// Retain the earlier examples' repository/run/job hash exactly.
	id := sha256.Sum256([]byte(key + ":" + *job))
	run := map[string]any{"id": hex.EncodeToString(id[:]), "attempt": attempt, "reference": ref}
	if *expected != "" {
		if !observations.ValidGitOpsCommit(*expected) {
			return invalid()
		}
		run["expected_gitops_commit"] = *expected
		if system == "woodpecker" && trigger != "" {
			if !observations.ValidGitOpsCommit(trigger) {
				return invalid()
			}
			run["pipeline_trigger_commit"] = trigger
		}
	}
	config.Header["run"], _ = json.Marshal(run)
	a := config.Artifact
	a.Digest = *digest
	if a.Type == domain.ArtifactStaticBundle {
		if *objectVersion == "" {
			return invalid()
		}
		a.Locator["version_id"] = *objectVersion
	} else if *objectVersion != "" {
		return invalid()
	}
	if artifacts.Validate([]domain.ArtifactSpec{{Name: a.Name, Type: a.Type, Digest: a.Digest, MediaType: a.MediaType, Locator: a.Locator}}) != nil {
		return invalid()
	}
	release := map[string]any{"artifacts": []preparedArtifact{a}}
	commit = strings.ToLower(commit)
	if config.ServiceRepositoryURL != "" && (config.ServiceRepositoryID == "" || observations.ValidateSourceRepositoryURL(config.ServiceRepositoryURL) != nil) {
		return invalid()
	}
	if config.ServiceRepositoryID != "" {
		if !identifier.MatchString(config.ServiceRepositoryID) {
			return invalid()
		}
		release["sources"] = []map[string]string{{"service_repository_id": config.ServiceRepositoryID, "commit": commit}}
	} else {
		release["source_commit"] = commit
	}
	if config.ServiceRepositoryURL != "" {
		// Report the reviewed repository locator alongside the commit. This is
		// a claim, not a catalog or verification result. No release ID inferred.
		config.Header["release"], _ = json.Marshal(map[string]any{
			"artifacts": []map[string]string{{"name": a.Name, "type": string(a.Type), "digest": a.Digest}},
			"sources":   []map[string]string{{"repository_url": config.ServiceRepositoryURL, "commit": commit}},
		})
	}
	headerJSON, e := json.Marshal(config.Header)
	if e != nil {
		return invalid()
	}
	releaseJSON, e := json.Marshal(release)
	if e != nil {
		return invalid()
	}
	// Offline preparation can run without a credential. If supplied, validate and
	// redact the same way as submission, including protected-file credentials.
	credential := ""
	_, hasToken := lookup(credentialEnv)
	_, hasFile := lookup(credentialFileEnv)
	if hasToken || hasFile {
		credential, err = credentialFromEnvironment(lookup)
		if err != nil {
			return nil, "", err
		}
		if containsCredential(raw, credential) || containsCredential(headerJSON, credential) || containsCredential(releaseJSON, credential) || strings.Contains(*output, credential) || strings.Contains(*output, strings.Split(credential, ".")[2]) {
			return nil, credential, fail("credential_in_request", ExitUsage)
		}
	}
	if e = os.Mkdir(*output, 0700); e != nil {
		return nil, credential, fail("output_unavailable", ExitInvalid)
	}
	// Exclusive writes to a newly created private directory; never overwrite
	// evidence from a previous attempt.
	for _, file := range []struct {
		name string
		body []byte
	}{{"release.json", releaseJSON}, {"header.json", headerJSON}} {
		out, e := os.OpenFile(filepath.Join(*output, file.name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return nil, credential, fail("output_unavailable", ExitInvalid)
		}
		_, e = out.Write(append(file.body, '\n'))
		closeErr := out.Close()
		if e != nil || closeErr != nil {
			return nil, credential, fail("output_unavailable", ExitInvalid)
		}
	}
	return map[string]bool{"prepared": true}, credential, nil
}
