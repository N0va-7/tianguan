//go:build !windows

package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testPaths(t *testing.T) Paths {
	t.Helper()
	return DefaultPaths(t.TempDir())
}

func TestProbeNoPidfile(t *testing.T) {
	st := Probe(testPaths(t), "")
	if st.Running || st.Pid != 0 {
		t.Fatalf("bad probe: %+v", st)
	}
	if st.Detail != "no pidfile" {
		t.Fatalf("detail: %+v", st)
	}
}

func TestStopWithoutPidfile(t *testing.T) {
	if err := Stop(testPaths(t)); err == nil || !strings.Contains(err.Error(), "no pidfile") {
		t.Fatalf("stop error: %v", err)
	}
}

func spawnSleep(t *testing.T, paths Paths) int {
	t.Helper()
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(paths.Pidfile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Pidfile, []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	go func() { _ = cmd.Wait() }()
	return cmd.Process.Pid
}

func TestProbeDetectsRunningAndStale(t *testing.T) {
	paths := testPaths(t)
	pid := spawnSleep(t, paths)
	defer func() {
		if processAlive(pid) {
			_ = terminateProcess(pid)
		}
	}()
	st := Probe(paths, "")
	if !st.Running || st.Pid != pid {
		t.Fatalf("running probe: %+v", st)
	}
	if err := terminateProcess(pid); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && processAlive(pid) {
		time.Sleep(50 * time.Millisecond)
	}
	st = Probe(paths, "")
	if st.Running {
		t.Fatalf("stale process still running: %+v", st)
	}
	if !strings.Contains(st.Detail, "stale") {
		t.Fatalf("stale detail missing: %+v", st)
	}
}

func TestStopTerminatesAndRemovesPidfile(t *testing.T) {
	paths := testPaths(t)
	pid := spawnSleep(t, paths)
	if err := Stop(paths); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if processAlive(pid) {
		t.Fatal("process still alive after stop")
	}
	if _, err := os.Stat(paths.Pidfile); !os.IsNotExist(err) {
		t.Fatal("pidfile not removed")
	}
}

func TestStopRemovesStalePidfile(t *testing.T) {
	paths := testPaths(t)
	pid := spawnSleep(t, paths)
	if err := terminateProcess(pid); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && processAlive(pid) {
		time.Sleep(50 * time.Millisecond)
	}
	err := Stop(paths)
	if err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("stale stop error: %v", err)
	}
	if _, statErr := os.Stat(paths.Pidfile); !os.IsNotExist(statErr) {
		t.Fatal("stale pidfile not removed")
	}
}

func TestTailLog(t *testing.T) {
	paths := testPaths(t)
	if err := os.MkdirAll(filepath.Dir(paths.Log), 0o700); err != nil {
		t.Fatal(err)
	}
	lines := []string{}
	for i := 1; i <= 10; i++ {
		lines = append(lines, "line"+strconv.Itoa(i))
	}
	if err := os.WriteFile(paths.Log, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tail, err := TailLog(paths, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(tail) != 3 || tail[0] != "line8" || tail[2] != "line10" {
		t.Fatalf("tail: %v", tail)
	}
	if _, err := TailLog(testPaths(t), 5); err == nil {
		t.Fatal("missing log accepted")
	}
}

func TestCorruptPidfile(t *testing.T) {
	paths := testPaths(t)
	if err := os.MkdirAll(filepath.Dir(paths.Pidfile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Pidfile, []byte("not-a-pid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := Probe(paths, "")
	if st.Running {
		t.Fatal("corrupt pidfile reported running")
	}
	if !strings.Contains(st.Detail, "corrupt") {
		t.Fatalf("corrupt detail missing: %+v", st)
	}
}
