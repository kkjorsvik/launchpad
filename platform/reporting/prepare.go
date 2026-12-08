package reporting

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kkjorsvik/launchpad/platform/artifacts"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/observations"
)

type preparedArtifact struct {
	Name      string              `json:"name"`
	Type      domain.ArtifactType `json:"type"`
	MediaType string              `json:"media_type"`
	Locator   map[string]string   `json:"locator"`
	Digest    string              `json:"digest"`
}

// prepareWoodpecker creates only non-secret input files; it never sends an
// HTTP request, starts a subprocess, or executes a deployment.
func prepareWoodpecker(args []string, stdin io.Reader, lookup func(string) (string, bool)) (any, string, *failure) {
	invalid := func() (any, string, *failure) { return nil, "", fail("invalid_preparation", ExitInvalid) }
	if len(args) == 0 || args[0] != "woodpecker" {
		return nil, "", fail("invalid_arguments", ExitUsage)
	}
	f := flags("prepare woodpecker")
	target := f.String("target", "", "")
	output := f.String("output", "", "")
	digest := f.String("digest", "", "")
	job := f.String("job", "deploy", "")
	attemptFlag := f.Int("attempt", 0, "")
	objectVersion := f.String("object-version", "", "")
	omitURL := f.Bool("omit-url", false, "")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 || *target == "" || *output == "" || !identifier.MatchString(*job) || len(*job) > 80 || *attemptFlag < 0 {
		return nil, "", fail("invalid_arguments", ExitUsage)
	}
	env := func(key string) string { v, _ := lookup(key); return v }
	commit := env("CI_COMMIT_SHA")
	repo, number := env("CI_REPO"), env("CI_PIPELINE_NUMBER")
	if domain.ValidateReleaseSource(commit) != nil || domain.ValidateImageDigest(*digest) != nil {
		return invalid()
	}
	attempt := *attemptFlag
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
	if attempt < 1 || attempt > 2147483647 {
		return invalid()
	}
	raw, err := readInput(*target, stdin, observationLimit)
	if err != nil {
		return nil, "", err
	}
	var config struct {
		Artifact            preparedArtifact           `json:"artifact"`
		Header              map[string]json.RawMessage `json:"header"`
		ServiceRepositoryID string                     `json:"service_repository_id,omitempty"`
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
	if json.Unmarshal(config.Header["source"], &source) != nil || source.System != "woodpecker" {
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
	ref := domain.ExternalPipelineReference{Repository: repo, Number: number, Workflow: env("CI_WORKFLOW_NAME"), Label: "Pipeline #" + number}
	if !*omitURL {
		ref.URL = env("CI_PIPELINE_URL")
	}
	if observations.ValidatePipelineReference(registered, ref) != nil {
		return invalid()
	}
	// Retain the previous template's repository:number:job hash exactly.
	id := sha256.Sum256([]byte(repo + ":" + number + ":" + *job))
	config.Header["run"], _ = json.Marshal(map[string]any{"id": hex.EncodeToString(id[:]), "attempt": attempt, "reference": ref})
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
	if config.ServiceRepositoryID != "" {
		if !identifier.MatchString(config.ServiceRepositoryID) {
			return invalid()
		}
		release["sources"] = []map[string]string{{"service_repository_id": config.ServiceRepositoryID, "commit": commit}}
	} else {
		release["source_commit"] = commit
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
