//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package reporting

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestCredentialFileProtection(t *testing.T) {
	token, _ := tokenFor(t)
	root := t.TempDir()
	path := filepath.Join(root, "credential")
	if err := os.WriteFile(path, []byte(token+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	lookup := func(k string) (string, bool) { return path, k == credentialFileEnv }
	got, err := credentialFromEnvironment(lookup)
	if err != nil || got != token {
		t.Fatal("protected credential unavailable")
	}
	if e := os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e := credentialFromEnvironment(lookup); e == nil {
		t.Fatal("public credential accepted")
	}
	if e := os.Chmod(path, 0600); e != nil {
		t.Fatal(e)
	}
	link := filepath.Join(root, "link")
	if e := os.Symlink(path, link); e != nil {
		t.Fatal(e)
	}
	fifo := filepath.Join(root, "fifo")
	if e := syscall.Mkfifo(fifo, 0600); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{root, link, fifo, filepath.Join(root, "missing")} {
		if _, e := credentialFromEnvironment(func(k string) (string, bool) { return bad, k == credentialFileEnv }); e == nil {
			t.Fatal("unsafe credential file accepted")
		}
	}
	if _, e := credentialFromEnvironment(func(k string) (string, bool) {
		if k == credentialFileEnv {
			return path, true
		}
		return token, k == credentialEnv
	}); e == nil {
		t.Fatal("ambiguous credential sources accepted")
	}
	if e := os.WriteFile(path, make([]byte, 257), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := credentialFromEnvironment(lookup); e == nil {
		t.Fatal("oversized credential accepted")
	}
}
