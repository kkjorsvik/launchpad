package version

import (
	"bytes"
	"encoding/json"
	"runtime"
	"testing"
)

func TestVersionMetadata(t *testing.T) {
	var out bytes.Buffer
	if err := Write(&out); err != nil {
		t.Fatal(err)
	}
	var info Info
	if err := json.Unmarshal(out.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Version != Version || info.Revision != Revision || info.GoVersion != runtime.Version() || info.OS != runtime.GOOS || info.Arch != runtime.GOARCH || info.Version == "" || info.Revision == "" {
		t.Fatal("incorrect version metadata")
	}
}
