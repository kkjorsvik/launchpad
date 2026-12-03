//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package reporting

import "errors"

// Fail closed on platforms without the supported POSIX ownership/mode check;
// environment injection remains available on all Go platforms.
func readCredentialFile(string) ([]byte, error) {
	return nil, errors.New("credential files unsupported")
}
