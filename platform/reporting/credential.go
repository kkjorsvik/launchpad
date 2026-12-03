package reporting

import (
	"strings"

	"github.com/kkjorsvik/launchpad/platform/machineidentity"
)

const credentialEnv = "LAUNCHPAD_MACHINE_CREDENTIAL"
const credentialFileEnv = "LAUNCHPAD_MACHINE_CREDENTIAL_FILE"

func credentialFromEnvironment(lookup func(string) (string, bool)) (string, *failure) {
	token, hasToken := lookup(credentialEnv)
	path, hasFile := lookup(credentialFileEnv)
	if hasToken == hasFile {
		return "", fail("credential_source_required", ExitUsage)
	}
	if hasFile {
		data, err := readCredentialFile(path)
		if err != nil {
			return "", fail("credential_file_unavailable", ExitAuth)
		}
		token = strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
		clear(data)
	}
	if _, _, err := machineidentity.ParseVerifier(token); err != nil {
		return "", fail("invalid_machine_credential", ExitAuth)
	}
	return token, nil
}
