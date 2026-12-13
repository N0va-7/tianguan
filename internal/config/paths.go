// Package config resolves tianguan's filesystem layout and loads config.json.
package config

import (
	"os"
	"path/filepath"
)

// Home returns the tianguan home directory: $TIANGUAN_HOME or ~/.tianguan.
func Home() (string, error) {
	if h := os.Getenv("TIANGUAN_HOME"); h != "" {
		return filepath.Clean(h), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".tianguan"), nil
}

// Paths is the resolved filesystem layout under the tianguan home.
type Paths struct {
	Home      string
	Config    string
	Secrets   string
	Database  string
	Agents    string
	Skills    string
	Workflows string
	Hosts     string
	Run       string
	PidFile   string
	LogFile   string
	Outputs   string
}

// Resolve computes the full layout and ensures the directories exist.
func Resolve() (Paths, error) {
	home, err := Home()
	if err != nil {
		return Paths{}, err
	}
	p := Paths{
		Home:      home,
		Config:    filepath.Join(home, "config.json"),
		Secrets:   filepath.Join(home, "secrets", "secrets.json"),
		Database:  filepath.Join(home, "data", "tianguan.db"),
		Agents:    filepath.Join(home, "agents"),
		Skills:    filepath.Join(home, "skills"),
		Workflows: filepath.Join(home, "workflows"),
		Hosts:     filepath.Join(home, "hosts.json"),
		Run:       filepath.Join(home, "run"),
		Outputs:   filepath.Join(home, "workspace", "outputs"),
	}
	p.PidFile = filepath.Join(p.Run, "server.pid")
	p.LogFile = filepath.Join(p.Run, "server.log")
	return p, nil
}

// EnsureDirs creates the directory skeleton (not the files).
func (p Paths) EnsureDirs() error {
	for _, d := range []string{
		p.Home,
		filepath.Dir(p.Secrets),
		filepath.Dir(p.Database),
		p.Agents,
		p.Skills,
		p.Workflows,
		p.Run,
		p.Outputs,
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}
