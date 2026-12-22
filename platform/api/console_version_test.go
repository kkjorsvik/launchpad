package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/version"
)

func TestConsoleFooterVersion(t *testing.T) {
	mux := http.NewServeMux()
	registerConsoleRoutes(mux)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/console/", nil))
	want := "Launchpad platform " + version.Current().Version + " · Local control plane"
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), want) {
		t.Fatalf("console response status %d, missing footer %q", response.Code, want)
	}
	if response.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("console response lost its content security policy")
	}
}

func TestConsoleIndexVersionLabel(t *testing.T) {
	index := "<footer>Launchpad platform<!-- launchpad-build-version --> · Local control plane</footer>"
	for _, tc := range []struct{ version, want string }{
		{"v0.4.0", "Launchpad platform v0.4.0 · Local control plane"},
		{"dev", "Launchpad platform dev · Local control plane"},
		{"", "Launchpad platform · Local control plane"},
		{"<b>", "Launchpad platform &lt;b&gt; · Local control plane"},
	} {
		if got := consoleIndex(index, tc.version); got != "<footer>"+tc.want+"</footer>" {
			t.Errorf("footer for version %q = %q, want %q", tc.version, got, tc.want)
		}
	}
}
