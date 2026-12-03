//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package reporting

import (
	"errors"
	"os"
	"syscall"
)

func readCredentialFile(path string) ([]byte, error) {
	// Nonblocking open prevents a substituted FIFO from hanging the reporter.
	// O_NOFOLLOW rejects a final symlink. Validate the opened descriptor, never
	// a separate pathname stat, to avoid a check/open race.
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New("credential file")
	}
	f := os.NewFile(uintptr(fd), "credential")
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || info.Size() > 256 {
		return nil, errors.New("credential file")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() {
		return nil, errors.New("credential file owner")
	}
	return readBounded(f, 256)
}
