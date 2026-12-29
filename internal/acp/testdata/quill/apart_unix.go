//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// apart keeps a command from ending with what started it.
func apart(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
