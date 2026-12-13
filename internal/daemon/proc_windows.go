//go:build windows

package daemon

import (
	"os"
	"os/exec"
)

// Windows has no posix signals or setsid semantics. The child survives the
// parent because it never joins the parent's console lifecycle once started
// with its own stdio redirected; graceful stop degrades to Process.Kill.
// This is the documented weaker daemon experience on Windows.
func spawnDetached(argv0 string, args []string, logFile *os.File) (*exec.Cmd, error) {
	cmd := exec.Command(argv0, args...)
	cmd.Env = append(os.Environ(), EnvMarker+"=1")
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

func processAlive(pid int) bool {
	_, err := os.FindProcess(pid)
	return err == nil
}

func terminateProcess(pid int) error {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return proc.Kill()
}
