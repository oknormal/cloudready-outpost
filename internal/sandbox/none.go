//go:build !linux && !darwin && !windows

package sandbox

import (
	"context"
	"errors"
	"os/exec"
)

// There is no sandbox here.
func New(Config) (Box, error) { return nil, ErrNone }

func Problems(context.Context) []Problem {
	return []Problem{{What: "This system has no sandbox"}}
}

func (b *box) Limits() Limits { return Limits{} }
func (b *box) Self() string   { return "" }

func kill(cmd *exec.Cmd)                     { cmd.Process.Kill() }
func hidden(*exec.Cmd)                       {}
func runInside(string, []string) error       { return errors.New("unknown") }
func (in *inside) enter(payload) error       { return ErrNone }
func (in *inside) lend(string, string) error { return ErrNone }

type lender struct{}

func (*lender) end()                   {}
func (b *box) keep(string, lent) error { return ErrNone }

func (p payload) exec() error { return ErrNone } // Only for Linux
