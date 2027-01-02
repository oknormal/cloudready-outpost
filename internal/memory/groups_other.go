//go:build !linux

package memory

import (
	"errors"
	"os"
	"os/exec"
)

// Hook is only needed on Linux.
func Hook() {}

// groups and folder are those of Linux. Here nothing makes one.
type groups struct{ dir string }

func open(string) (*groups, error) {
	return nil, errors.New("this system has none that ends a command and not the agent")
}

func (g *groups) close()                   {}
func (g *groups) gone() bool               { return false }
func (g *groups) limit(int64)              {}
func (g *groups) overAll() bool            { return false }
func (g *groups) has(int) bool             { return false }
func (g *groups) folder() (*folder, error) { return nil, nil }

type folder struct{}

func (f *folder) limit(int64)                      {}
func (f *folder) into(*exec.Cmd) (*os.File, error) { return nil, nil }
func (f *folder) remove()                          {}
func (f *folder) use() int64                       { return 0 }
func (f *folder) counts() counts                   { return counts{} }
func (f *folder) prefer([]process)                 {}
