package reporting

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const prepTarget = `{"artifact":{"name":"image","type":"oci-image","media_type":"application/vnd.oci.image.manifest.v1+json","locator":{"registry":"registry.example.test","repository":"team/site"}},"service_repository_id":"link_example","header":{"schema":1,"source":{"system":"woodpecker","instance":"ci.example.test"},"kind":"deploy","target":{"service":{"id":"svc_example"},"environment":{"id":"env_example"}}}}`

func TestWoodpeckerPrepare(t *testing.T) {
	token, _ := tokenFor(t)
	env := map[string]string{"CI_COMMIT_SHA": strings.Repeat("a", 40), "CI_REPO": "owner/site", "CI_PIPELINE_NUMBER": "123", "CI_PIPELINE_RERUNS": "2", "CI_WORKFLOW_NAME": "release", "CI_PIPELINE_URL": "https://ci.example.test/repos/7/pipeline/123", credentialEnv: token}
	invokePrep := func(raw, dir string, extra ...string) (int, string, string) {
		t.Helper()
		var out, diag bytes.Buffer
		args := []string{"prepare", "woodpecker", "--target", "-", "--output", dir, "--digest", "sha256:" + strings.Repeat("b", 64)}
		args = append(args, extra...)
		code := Run(t.Context(), args, strings.NewReader(raw), &out, &diag, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		return code, out.String(), diag.String()
	}
	path := filepath.Join(t.TempDir(), "prepared")
	code, out, diag := invokePrep(prepTarget, path)
	wantResult(t, code, out, diag, ExitOK, token)
	read := func(name string) []byte {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(path, name))
		if err != nil {
			t.Fatal(err)
		}
		if containsCredential(raw, token) {
			t.Fatal("secret written")
		}
		return raw
	}
	gitops := strings.Repeat("c", 40)
	other := filepath.Join(t.TempDir(), "gitops")
	code, out, diag = invokePrep(prepTarget, other, "--expected-gitops-commit", gitops, "--source-commit", strings.Repeat("d", 40))
	wantResult(t, code, out, diag, ExitOK, token)
	raw, err := os.ReadFile(filepath.Join(other, "header.json"))
	if err != nil || !strings.Contains(string(raw), `"pipeline_trigger_commit":"`+env["CI_COMMIT_SHA"]+`"`) || !strings.Contains(string(raw), `"expected_gitops_commit":"`+gitops+`"`) {
		t.Fatal("missing gitops metadata", err)
	}
	registration, err := os.ReadFile(filepath.Join(other, "release.json"))
	if err != nil || strings.Contains(string(registration), gitops) || !strings.Contains(string(registration), strings.Repeat("d", 40)) {
		t.Fatal("source commit changed", err)
	}
	code, out, diag = invokePrep(prepTarget, other+"bad", "--expected-gitops-commit", "main")
	wantResult(t, code, out, diag, ExitInvalid, token)
	release := read("release.json")
	header := read("header.json")
	var h struct {
		Run struct {
			ID        string
			Attempt   int
			Reference struct{ Repository, Workflow, Number, URL string }
		}
	}
	if json.Unmarshal(header, &h) != nil {
		t.Fatal("invalid header")
	}
	expected := sha256.Sum256([]byte("owner/site:123:deploy"))
	if h.Run.ID != hex.EncodeToString(expected[:]) || h.Run.Attempt != 3 || h.Run.Reference.Repository != "owner/site" || h.Run.Reference.Number != "123" || h.Run.Reference.Workflow != "release" || h.Run.Reference.URL != env["CI_PIPELINE_URL"] {
		t.Fatal("incorrect stable run metadata")
	}
	if !bytes.Contains(release, []byte(`"service_repository_id":"link_example"`)) || !bytes.Contains(release, []byte(env["CI_COMMIT_SHA"])) {
		t.Fatal("source snapshot lost")
	}
	code, out, diag = invokePrep(prepTarget, path)
	wantResult(t, code, out, diag, ExitInvalid, token)
	if !bytes.Equal(read("header.json"), header) {
		t.Fatal("overwrote prior evidence")
	}
	badPath := filepath.Join(t.TempDir(), "bad")
	env["CI_PIPELINE_URL"] = "https://other.example.test/run/123"
	code, out, diag = invokePrep(prepTarget, badPath)
	wantResult(t, code, out, diag, ExitInvalid, token)
	if _, err := os.Stat(badPath); !os.IsNotExist(err) {
		t.Fatal("bad input wrote files")
	}
	code, out, diag = invokePrep(prepTarget, badPath, "--omit-url", "--attempt", "4")
	wantResult(t, code, out, diag, ExitOK, token)
	raw, _ = os.ReadFile(filepath.Join(badPath, "header.json"))
	if bytes.Contains(raw, []byte("other.example.test")) || !bytes.Contains(raw, []byte(`"attempt":4`)) {
		t.Fatal("override did not apply")
	}
	env["CI_PIPELINE_RERUNS"] = "2147483647"
	code, out, diag = invokePrep(prepTarget, filepath.Join(t.TempDir(), "overflow"), "--omit-url")
	wantResult(t, code, out, diag, ExitInvalid, token)
	delete(env, "CI_PIPELINE_RERUNS")
	env["CI_PIPELINE_URL"] = ""
	leaked := strings.Replace(prepTarget, `"schema":1`, `"schema":1,"extra":"`+token+`"`, 1)
	code, out, diag = invokePrep(leaked, filepath.Join(t.TempDir(), "leak"))
	wantResult(t, code, out, diag, ExitUsage, token)
	delete(env, credentialEnv)
	path = filepath.Join(t.TempDir(), "offline")
	code, out, diag = invokePrep(prepTarget, path)
	if code != 0 || diag != "" || out != "{\"prepared\":true}\n" {
		t.Fatalf("offline prep failed: %d", code)
	}
	raw = read("header.json")
	if !bytes.Contains(raw, []byte(`"attempt":1`)) {
		t.Fatal("legacy initial attempt incorrect")
	}
}

func TestWoodpeckerStaticBundlePreparation(t *testing.T) {
	target := strings.Replace(prepTarget, `{"name":"image","type":"oci-image","media_type":"application/vnd.oci.image.manifest.v1+json","locator":{"registry":"registry.example.test","repository":"team/site"}}`, `{"name":"site","type":"static-bundle","media_type":"application/zip","locator":{"bucket":"example-artifacts","key":"site.zip"}}`, 1)
	for _, tc := range []struct {
		version string
		want    int
	}{{"", ExitInvalid}, {"v1", ExitOK}, {"null", ExitInvalid}} {
		path := filepath.Join(t.TempDir(), "prepared")
		args := []string{"prepare", "woodpecker", "--target", "-", "--output", path, "--digest", "sha256:" + strings.Repeat("a", 64)}
		if tc.version != "" {
			args = append(args, "--object-version", tc.version)
		}
		lookup := func(key string) (string, bool) {
			v, ok := map[string]string{"CI_COMMIT_SHA": strings.Repeat("c", 40), "CI_REPO": "team/site", "CI_PIPELINE_NUMBER": "1"}[key]
			return v, ok
		}
		var out, diag bytes.Buffer
		if got := Run(t.Context(), args, strings.NewReader(target), &out, &diag, lookup); got != tc.want {
			t.Fatalf("version %q exit %d want %d", tc.version, got, tc.want)
		}
		if tc.want == ExitOK {
			raw, err := os.ReadFile(filepath.Join(path, "release.json"))
			if err != nil || !bytes.Contains(raw, []byte(`"version_id":"v1"`)) {
				t.Fatal("static bundle version not preserved", err)
			}
		}
	}
}

func TestGitHubActionsLinkedPreparation(t *testing.T) {
	token, _ := tokenFor(t)
	config := strings.Replace(prepTarget, `"system":"woodpecker","instance":"ci.example.test"`, `"system":"github-actions","instance":"github.com"`, 1)
	config = strings.Replace(config, `"service_repository_id":"link_example"`, `"service_repository_id":"link_example","service_repository_url":"https://github.com/owner/site"`, 1)
	env := map[string]string{"GITHUB_SHA": strings.Repeat("a", 40), "GITHUB_REPOSITORY": "owner/site", "GITHUB_REPOSITORY_ID": "7", "GITHUB_RUN_ID": "123", "GITHUB_RUN_NUMBER": "42", "GITHUB_JOB": "deploy", "GITHUB_RUN_ATTEMPT": "2", "GITHUB_WORKFLOW": ".github/workflows/release.yml", "GITHUB_SERVER_URL": "https://github.com", credentialEnv: token}
	type preparedRun struct {
		ID        string
		Attempt   int
		Reference struct{ Repository, Workflow, Number, URL string }
	}
	prepare := func(raw string, want int, extra ...string) preparedRun {
		t.Helper()
		output := filepath.Join(t.TempDir(), "prepared")
		args := append([]string{"prepare", "github-actions", "--target", "-", "--output", output, "--digest", "sha256:" + strings.Repeat("b", 64)}, extra...)
		var out, diag bytes.Buffer
		got := Run(t.Context(), args, strings.NewReader(raw), &out, &diag, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		wantResult(t, got, out.String(), diag.String(), want, token)
		if want != 0 {
			if _, err := os.Stat(output); !os.IsNotExist(err) {
				t.Fatal("invalid configuration wrote files")
			}
			return preparedRun{}
		}
		body, err := os.ReadFile(filepath.Join(output, "header.json"))
		if err != nil {
			t.Fatal(err)
		}
		var header struct {
			Run     preparedRun
			Release struct {
				Sources []struct {
					RepositoryURL string `json:"repository_url"`
					Commit        string
				}
			}
		}
		if json.Unmarshal(body, &header) != nil || len(header.Release.Sources) != 1 || header.Release.Sources[0].RepositoryURL != "https://github.com/owner/site" || header.Release.Sources[0].Commit != env["GITHUB_SHA"] {
			t.Fatal("structured source claim absent")
		}
		release, err := os.ReadFile(filepath.Join(output, "release.json"))
		if err != nil || bytes.Contains(release, []byte("repository_url")) || !bytes.Contains(release, []byte(`"service_repository_id":"link_example"`)) {
			t.Fatal("registration request contract changed")
		}
		return header.Run
	}
	a := prepare(config, 0)
	expected := sha256.Sum256([]byte("7:123:deploy"))
	if a.ID != hex.EncodeToString(expected[:]) || a.Attempt != 2 || a.Reference.URL != "https://github.com/owner/site/actions/runs/123" || a.Reference.Number != "42" || a.Reference.Workflow != "" {
		t.Fatal("native GitHub identity or metadata mismatch")
	}
	env["GITHUB_RUN_ATTEMPT"] = "3"
	b := prepare(config, 0)
	c := prepare(config, 0, "--job", "secondary")
	if b.ID != a.ID || b.Attempt != 3 || c.ID == a.ID || c.Attempt != 3 {
		t.Fatal("rerun or lane collapsed")
	}
	prepare(strings.Replace(config, `https://github.com/owner/site`, `https://user:password@github.com/owner/site`, 1), ExitInvalid)
	prepare(strings.Replace(config, `"service_repository_id":"link_example",`, "", 1), ExitInvalid)
	env["GITHUB_SERVER_URL"] = "https://unrelated.example.test"
	prepare(config, ExitInvalid)
	if r := prepare(config, 0, "--omit-url"); r.Reference.URL != "" {
		t.Fatal("URL opt-out ignored")
	}
}
