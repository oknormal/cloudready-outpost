//go:build !windows

package keep

import (
	"path/filepath"
	"syscall"
)

const nonblock = syscall.O_NONBLOCK

// followed is a path without links, of a file or folder that is there.
func Followed(path string) (string, error) { return filepath.EvalSymlinks(path) }
