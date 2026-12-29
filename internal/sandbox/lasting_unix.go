//go:build !windows

package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// lasting is a folder without links that the agent can't change, and whether it is one: it is only there for reading, or belongs to somebody else.
func lasting(dir string) (string, bool) {
	at, err := filepath.EvalSymlinks(dir)
	if err != nil || !filepath.IsAbs(dir) {
		return "", false
	}
	info, err := os.Stat(at)
	if err != nil || !info.IsDir() {
		return "", false
	}
	const write = 2
	no := syscall.Access(at, write)
	is, ok := info.Sys().(*syscall.Stat_t)
	return at, errors.Is(no, syscall.EROFS) || errors.Is(no, syscall.EACCES) && ok && int(is.Uid) != os.Getuid()
}
