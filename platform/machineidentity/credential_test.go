package machineidentity

import (
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestOpaqueCredential(t *testing.T) {
	id := domain.MachineCredentialID("mcred_00000000-0000-4000-8000-000000000000")
	token, digest, err := Generate(id)
	if err != nil {
		t.Fatal(err)
	}
	actualID, actual, err := ParseVerifier(token)
	if err != nil || actualID != id || !Matches(digest[:], actual) {
		t.Fatal("generated credential verification failed")
	}
	other, otherDigest, err := Generate(id)
	if err != nil || other == token || Matches(otherDigest[:], digest) {
		t.Fatal("credentials not independently generated")
	}
	for _, bad := range []string{"", token + "x", " " + token, strings.Replace(token, "lpm1.", "lpm2.", 1), strings.Repeat("x", 10000)} {
		if _, _, err := ParseVerifier(bad); err != domain.ErrAccessDenied {
			t.Fatal("invalid token accepted")
		}
	}
	if _, _, err := Generate("invalid"); err != domain.ErrInvalidMachineCredential {
		t.Fatal("invalid ID accepted")
	}
}
