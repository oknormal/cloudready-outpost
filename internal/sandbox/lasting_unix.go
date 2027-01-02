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

// counted notes that a command got into its box, see Commands. Only the size of the file counts, and a file gets longer without room on the disk.
func counted(dir string) error {
	f, err := os.OpenFile(filepath.Join(dir, "used"), os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	return f.Truncate(info.Size() + 1)
}
