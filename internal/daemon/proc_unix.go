//go:build !windows

package daemon

import (
	"os"
	"os/exec"
	"syscall"
)

func spawnDetached(argv0 string, args []string, logFile *os.File) (*exec.Cmd, error) {
	cmd := exec.Command(argv0, args...)
	cmd.Env = append(os.Environ(), EnvMarker+"=1")
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

func processAlive(pid int) bool {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return proc.Signal(syscall.Signal(0)) == nil
}

func terminateProcess(pid int) error {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return proc.Signal(syscall.SIGTERM)
}
