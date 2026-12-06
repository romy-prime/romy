//go:build windows

package runtimes

import (
	"os"
	"os/exec"
)

func prepareManagedProcess(_ *exec.Cmd)                 {}
func interruptManagedProcess(process *os.Process) error { return process.Signal(os.Interrupt) }
func killManagedProcess(process *os.Process) error      { return process.Kill() }
