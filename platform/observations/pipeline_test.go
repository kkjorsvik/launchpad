package observations

import (
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestPipelineReferenceValidation(t *testing.T) {
	for _, s := range []domain.MachineSource{{System: "woodpecker", Instance: "ci.example.test"}, {System: "github-actions", Instance: "github.com"}} {
		valid := domain.ExternalPipelineReference{Repository: "owner/repo", Workflow: "release", Number: "42", Label: "Pipeline #42", URL: "https://" + s.Instance + "/owner/repo/runs/42"}
		if err := ValidatePipelineReference(s, valid); err != nil {
			t.Fatal(err)
		}
		for _, u := range []string{"http://" + s.Instance + "/run/42", "javascript:alert(1)", "https://" + s.Instance + ".other/run/42", "https://other@" + s.Instance + "/run/42", "https://" + s.Instance + "@other/run/42", "https://" + s.Instance + "/run?secret=example", "https://" + s.Instance + "/run#fragment", "https://" + s.Instance + "/a/%2e%2e/b", "https://" + s.Instance + "/../run", "https://" + s.Instance + "//run", "https://" + s.Instance + ":8443/run", "https://" + s.Instance + "/run\\bad", "https://" + s.Instance + "/"} {
			bad := valid
			bad.URL = u
			if ValidatePipelineReference(s, bad) == nil {
				t.Errorf("accepted invalid link %q", u)
			}
		}
		for _, mutate := range []func(*domain.ExternalPipelineReference){func(p *domain.ExternalPipelineReference) { p.Repository = "../repo" }, func(p *domain.ExternalPipelineReference) { p.Number = "0" }, func(p *domain.ExternalPipelineReference) { p.Label = "<script>" }, func(p *domain.ExternalPipelineReference) { p.Workflow = strings.Repeat("a", 129) }} {
			bad := valid
			mutate(&bad)
			if ValidatePipelineReference(s, bad) == nil {
				t.Fatal("invalid pipeline metadata accepted")
			}
		}
		valid.URL = ""
		if ValidatePipelineReference(s, valid) != nil {
			t.Fatal("URL must be optional")
		}
	}
}

func TestLegacyHeaderHashCompatibility(t *testing.T) {
	// Exact pre-increment JSON field order and names, including null/zero fields.
	old := []byte(`{"Source":{"System":"woodpecker","Instance":"ci.example.test"},"ExternalRunID":"run","Attempt":1,"Job":"","ServiceID":"svc","EnvironmentID":"env","Kind":"deploy","Release":{"ID":"","Sources":null,"Artifacts":null},"PreviousRelease":null,"Destination":{"Type":"","Locator":null},"Binding":null}`)
	var h domain.ObservationHeader
	if err := json.Unmarshal(old, &h); err != nil {
		t.Fatal(err)
	}
	if hash, err := Hash(h); err != nil || hash != sha256.Sum256(old) {
		t.Fatal("legacy header hash changed")
	}
	h.Pipeline = &domain.ExternalPipelineReference{Repository: "owner/repo", Number: "1"}
	if hash, err := Hash(h); err != nil || hash == sha256.Sum256(old) {
		t.Fatal("reference not covered by immutable hash")
	}
}
