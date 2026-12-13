// Package runtime assembles the embedded local runtime shared by CLI --local
// now and the HTTP server later.
package runtime

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"

	"tianguan/internal/agent"
	"tianguan/internal/config"
	"tianguan/internal/provider"
	"tianguan/internal/secrets"
	"tianguan/internal/session"
	"tianguan/internal/storage"
	"tianguan/internal/tool"
	"tianguan/internal/tool/builtin"
)

type Services struct {
	agentMu sync.RWMutex

	Paths   config.Paths
	Config  config.Config
	Workdir string
	DB      *sql.DB
	Secrets *secrets.Store
	Agents  *agent.Registry
	Tools   *tool.Registry
	Session *session.Store
	Runner  *session.Runner
}

func OpenLocal(workdir string) (*Services, error) {
	if workdir == "" {
		workdir = "."
	}
	absWorkdir, err := filepath.Abs(workdir)
	if err != nil {
		return nil, err
	}
	paths, err := config.Resolve()
	if err != nil {
		return nil, err
	}
	if err := paths.EnsureDirs(); err != nil {
		return nil, err
	}
	cfg, err := config.Load(paths.Config)
	if err != nil {
		return nil, err
	}
	secretStore, err := secrets.Open(paths.Secrets)
	if err != nil {
		return nil, err
	}
	db, err := storage.Open(paths.Database)
	if err != nil {
		return nil, err
	}
	if err := agent.InstallBuiltins(paths.Agents); err != nil {
		db.Close()
		return nil, err
	}
	agentRegistry, err := agent.Load(paths.Agents, absWorkdir)
	if err != nil {
		db.Close()
		return nil, err
	}
	toolRegistry := tool.NewRegistry()
	builtin.RegisterAll(toolRegistry)
	sessionStore := session.NewStore(db)

	s := &Services{
		Paths: paths, Config: cfg, Workdir: absWorkdir, DB: db, Secrets: secretStore,
		Agents: agentRegistry, Tools: toolRegistry, Session: sessionStore,
	}
	runner := session.NewRunner(sessionStore, agentRegistry, toolRegistry, s.ProviderFor)
	runner.Runtime = s
	runner.MaxSteps = cfg.Limits.MaxSteps
	runner.ToolOutputBytes = cfg.Limits.ToolOutputBytes
	s.Runner = runner
	return s, nil
}

func (s *Services) Close() error {
	if s.DB != nil {
		return s.DB.Close()
	}
	return nil
}

// ProviderFor resolves the effective model for an agent. Precedence:
// CLI override > agent YAML > default_model in config.json.
func (s *Services) ProviderFor(def *agent.Definition, override *agent.ModelRef) (provider.Provider, string, error) {
	ref := agent.ModelRef{}
	if s.Config.DefaultModel.Provider != "" || s.Config.DefaultModel.Model != "" {
		ref.Provider = s.Config.DefaultModel.Provider
		ref.Model = s.Config.DefaultModel.Model
	}
	if def.Model != nil {
		if def.Model.Provider != "" {
			ref.Provider = def.Model.Provider
		}
		if def.Model.Model != "" {
			ref.Model = def.Model.Model
		}
	}
	if override != nil {
		if override.Provider != "" {
			ref.Provider = override.Provider
		}
		if override.Model != "" {
			ref.Model = override.Model
		}
	}
	if ref.Provider == "" || ref.Model == "" {
		return nil, "", fmt.Errorf("no model configured; run: tianguan config set default_model.provider anthropic && tianguan config set default_model.model claude-sonnet-4-5")
	}
	pc, ok := s.Config.Providers[ref.Provider]
	if !ok {
		return nil, "", fmt.Errorf("provider %q is not configured in providers.%s", ref.Provider, ref.Provider)
	}
	prov, err := provider.FromConfig(ref.Provider, pc, s.Secrets)
	if err != nil {
		return nil, "", err
	}
	return prov, ref.Model, nil
}

// ReplaceAgents atomically swaps the runtime and runner registries. Registry
// values themselves are immutable, so snapshots are safe to read after return.
func (s *Services) ReplaceAgents(registry *agent.Registry) {
	s.agentMu.Lock()
	s.Agents = registry
	s.agentMu.Unlock()
	s.Runner.SetAgents(registry)
}

func (s *Services) AgentsSnapshot() *agent.Registry {
	s.agentMu.RLock()
	defer s.agentMu.RUnlock()
	return s.Agents
}
