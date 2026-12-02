// Package machineidentity implements the opaque credential format. It does
// not authenticate HTTP requests or exchange federated tokens.
package machineidentity

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"regexp"
	"strings"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

var credentialIDPattern = regexp.MustCompile(`^mcred_[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

// Generate returns plaintext once and its fixed-size verifier. Callers must
// never log plaintext or include it in persistent metadata.
func Generate(id domain.MachineCredentialID) (string, [32]byte, error) {
	if !credentialIDPattern.MatchString(string(id)) {
		return "", [32]byte{}, domain.ErrInvalidMachineCredential
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", [32]byte{}, domain.ErrInvalidMachineCredential
	}
	defer clear(secret[:])
	token := "lpm1." + string(id) + "." + base64.RawURLEncoding.EncodeToString(secret[:])
	return token, sha256.Sum256([]byte(token)), nil
}

// ParseVerifier bounds and validates the token format before any storage read.
func ParseVerifier(token string) (domain.MachineCredentialID, [32]byte, error) {
	if len(token) != 91 {
		return "", [32]byte{}, domain.ErrAccessDenied
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != "lpm1" || !credentialIDPattern.MatchString(parts[1]) {
		return "", [32]byte{}, domain.ErrAccessDenied
	}
	secret, err := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	if err != nil || len(secret) != 32 {
		return "", [32]byte{}, domain.ErrAccessDenied
	}
	clear(secret)
	return domain.MachineCredentialID(parts[1]), sha256.Sum256([]byte(token)), nil
}

func Matches(expected []byte, actual [32]byte) bool {
	return subtle.ConstantTimeCompare(expected, actual[:]) == 1
}
