// Package daemon manages the tianguan server as a background process:
// spawn detached, pidfile lifecycle, liveness probes, and graceful stop.
package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// EnvMarker is set in the spawned child so operators can tell a daemonized
	// serve process apart from a foreground one.
	EnvMarker   = "TIANGUAN_DAEMON"
	readyTimout = 15 * time.Second
	stopTimeout = 12 * time.Second
)

type Paths struct {
	Pidfile string
	Log     string
}

func DefaultPaths(home string) Paths {
	return Paths{
		Pidfile: filepath.Join(home, "run", "server.pid"),
		Log:     filepath.Join(home, "run", "server.log"),
	}
}

type Status struct {
	Running   bool   `json:"running"`
	Pid       int    `json:"pid,omitempty"`
	Healthy   bool   `json:"healthy"`
	HealthURL string `json:"health_url,omitempty"`
	Pidfile   string `json:"pidfile"`
	Log       string `json:"log"`
	Detail    string `json:"detail,omitempty"`
}

// Spawn detaches a fresh `tianguan serve` process. argv0 is the current
// executable path; extraArgs are forwarded after `serve`.
func Spawn(paths Paths, argv0 string, extraArgs []string, healthURL string) (*Status, error) {
	if st := Probe(paths, healthURL); st.Running {
		return st, fmt.Errorf("server already running (pid %d)", st.Pid)
	}
	if err := os.MkdirAll(filepath.Dir(paths.Pidfile), 0o700); err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(paths.Log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer logFile.Close()

	args := append([]string{"serve"}, extraArgs...)
	cmd, err := spawnDetached(argv0, args, logFile)
	if err != nil {
		return nil, err
	}
	pid := cmd.Process.Pid
	if err := os.WriteFile(paths.Pidfile, []byte(strconv.Itoa(pid)+"\n"), 0o600); err != nil {
		_ = cmd.Process.Kill()
		return nil, fmt.Errorf("write pidfile: %w", err)
	}
	_ = cmd.Process.Release()

	deadline := time.Now().Add(readyTimout)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return nil, fmt.Errorf("server process %d exited during startup; see %s", pid, paths.Log)
		}
		if probeHealth(healthURL) {
			st := Probe(paths, healthURL)
			return st, nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	st := Probe(paths, healthURL)
	if st.Running {
		return st, fmt.Errorf("server pid %d alive but %s not healthy yet; see %s", st.Pid, healthURL, paths.Log)
	}
	return nil, fmt.Errorf("server did not become healthy within %s; see %s", readyTimout, paths.Log)
}

// Stop sends SIGTERM (or the platform equivalent) and waits briefly for exit.
func Stop(paths Paths) error {
	pid, err := readPidfile(paths.Pidfile)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("no pidfile at %s; server is not running or was not started by tianguan start", paths.Pidfile)
	}
	if err != nil {
		return err
	}
	if !processAlive(pid) {
		_ = os.Remove(paths.Pidfile)
		return fmt.Errorf("stale pidfile removed (pid %d was not running)", pid)
	}
	if err := terminateProcess(pid); err != nil {
		return fmt.Errorf("terminate pid %d: %w", pid, err)
	}
	deadline := time.Now().Add(stopTimeout)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			_ = os.Remove(paths.Pidfile)
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("pid %d did not exit within %s after SIGTERM; investigate before using kill -9", pid, stopTimeout)
}

// Probe reports pidfile/process/health state without changing anything.
func Probe(paths Paths, healthURL string) *Status {
	st := &Status{Pidfile: paths.Pidfile, Log: paths.Log, HealthURL: healthURL}
	pid, err := readPidfile(paths.Pidfile)
	if err == nil {
		st.Pid = pid
		st.Running = processAlive(pid)
		if !st.Running {
			st.Detail = "pidfile exists but process is not running (stale)"
		}
	} else if errors.Is(err, os.ErrNotExist) {
		st.Detail = "no pidfile"
	} else {
		st.Detail = err.Error()
	}
	if healthURL != "" {
		st.Healthy = probeHealth(healthURL)
	}
	return st
}

// TailLog returns the last n lines of the server log.
func TailLog(paths Paths, n int) ([]string, error) {
	data, err := os.ReadFile(paths.Log)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no log file at %s", paths.Log)
	}
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines, nil
}

// FollowLog streams appended log data to w until stop is closed. Simple
// polling is intentional: this is an operator convenience, not a hot path.
func FollowLog(paths Paths, w io.Writer, offset int64, stop <-chan struct{}) error {
	for {
		select {
		case <-stop:
			return nil
		default:
		}
		info, err := os.Stat(paths.Log)
		if err == nil && info.Size() > offset {
			file, err := os.Open(paths.Log)
			if err == nil {
				_, _ = file.Seek(offset, io.SeekStart)
				n, _ := io.Copy(w, file)
				offset += n
				_ = file.Close()
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func readPidfile(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0, fmt.Errorf("corrupt pidfile %s", path)
	}
	return pid, nil
}

func probeHealth(healthURL string) bool {
	if healthURL == "" {
		return false
	}
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Get(healthURL)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var body struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return resp.StatusCode == http.StatusOK
	}
	return body.OK
}
