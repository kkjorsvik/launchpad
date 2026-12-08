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
	raw, _ := os.ReadFile(filepath.Join(badPath, "header.json"))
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
