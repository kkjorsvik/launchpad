// Package version exposes build metadata common to the platform and reporting
// CLI. Release builds set the variables with Go's linker -X flags.
package version

import (
	"encoding/json"
	"io"
	"runtime"
)

var (
	Version  = "dev"
	Revision = "unknown"
)

type Info struct {
	Version   string `json:"version"`
	Revision  string `json:"revision"`
	GoVersion string `json:"go_version"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
}

func Current() Info {
	return Info{Version: Version, Revision: Revision, GoVersion: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH}
}

func Write(w io.Writer) error { return json.NewEncoder(w).Encode(Current()) }
