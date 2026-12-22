package main

import (
	"strings"
	"testing"
	"time"
)

func TestOptions(t *testing.T) {
	for _, bad := range []string{"", "history extra", "enable", "disable", "disable --expected-revision -1", "disable --expected-revision 0 --argo 1h", "enable --expected-revision 0 --argo 0s", "enable --expected-revision 0 --argo 1.5s", "enable --expected-revision 0 --kubernetes 24h1s", "enable --expected-revision 0 --kubernetes 10"} {
		if _, ok := parse(strings.Fields(bad)); ok {
			t.Errorf("accepted %q", bad)
		}
	}
	o, ok := parse(strings.Fields("enable --expected-revision 0"))
	if !ok || o.argo != 30*time.Minute || o.kube != 30*time.Minute {
		t.Fatal(o)
	}
	o, ok = parse(strings.Fields("enable --expected-revision 42 --argo 1s --kubernetes 24h"))
	if !ok || o.expected != 42 || o.argo != time.Second || o.kube != 24*time.Hour {
		t.Fatal(o)
	}
}
