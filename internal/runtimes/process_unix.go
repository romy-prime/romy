//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package runtimes

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func prepareManagedProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func interruptManagedProcess(process *os.Process) error {
	err := syscall.Kill(-process.Pid, syscall.SIGINT)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

func killManagedProcess(process *os.Process) error {
	err := syscall.Kill(-process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}
