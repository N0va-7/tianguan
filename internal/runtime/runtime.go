// Package runtime assembles the embedded local runtime shared by CLI --local
// now and the HTTP server later.
package runtime

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"tianguan/internal/agent"
	"tianguan/internal/alert"
	"tianguan/internal/config"
	hostpkg "tianguan/internal/host"
	"tianguan/internal/ingest"
	"tianguan/internal/intel"
	"tianguan/internal/kase"
	"tianguan/internal/provider"
	"tianguan/internal/secrets"
	"tianguan/internal/session"
	"tianguan/internal/skill"
	"tianguan/internal/storage"
	"tianguan/internal/tool"
	"tianguan/internal/tool/builtin"
	"tianguan/internal/workflow"
)

type Services struct {
	agentMu sync.RWMutex

	Paths             config.Paths
	Config            config.Config
	Workdir           string
	DB                *sql.DB
	Secrets           *secrets.Store
	Agents            *agent.Registry
	Tools             *tool.Registry
	Session           *session.Store
	Runner            *session.Runner
	Workflows         *workflow.Registry
	WorkflowStore     *workflow.Store
	WorkflowEngine    *workflow.Engine
	WorkflowService   *workflow.Service
	WorkflowScheduler *workflow.Scheduler
	Alerts            *alert.Store
	Intel             *intel.Service
	IntelWarnings     []string
	SyslogManager     *ingest.SyslogManager
	Skills            *skill.Registry
	Cases             *kase.Store
	Hosts             *hostpkg.Inventory
	SSH               *hostpkg.Executor
	SSHAudit          *hostpkg.AuditStore
	workflowMu        sync.RWMutex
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
	if err := skill.InstallBuiltins(paths.Skills); err != nil {
		db.Close()
		return nil, err
	}
	if err := workflow.InstallBuiltins(paths.Workflows); err != nil {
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
	workflowRegistry, err := workflow.Load(paths.Workflows, absWorkdir)
	if err != nil {
		db.Close()
		return nil, err
	}
	workflowStore := workflow.NewStore(db)
	alertStore := alert.NewStore(db)
	caseStore := kase.NewStore(db)
	hostInventory, err := hostpkg.OpenInventory(paths.Hosts)
	if err != nil {
		db.Close()
		return nil, err
	}
	sshAudit := hostpkg.NewAuditStore(db)
	sshExecutor := hostpkg.NewExecutor(hostInventory, secretStore, sshAudit, time.Duration(cfg.SSH.DialTimeoutS)*time.Second, cfg.SSH.GlobalConcurrency, cfg.Limits.ToolOutputBytes)
	intelProviders, intelWarnings := intel.BuildProviders(cfg.Intel, secretStore, nil)
	intelService := intel.NewService(intel.NewCacheStore(db), intelProviders, time.Duration(cfg.Intel.CacheTTLHours)*time.Hour)

	s := &Services{
		Paths: paths, Config: cfg, Workdir: absWorkdir, DB: db, Secrets: secretStore,
		Agents: agentRegistry, Tools: toolRegistry, Session: sessionStore,
		Workflows: workflowRegistry, WorkflowStore: workflowStore,
		Alerts: alertStore, Intel: intelService, IntelWarnings: intelWarnings,
		Cases: caseStore, Hosts: hostInventory, SSH: sshExecutor, SSHAudit: sshAudit,
		Skills: skill.NewRegistry(paths.Skills, projectCwd()),
	}
	if err := s.registerSecurityTools(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.registerCaseTools(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.registerSSHTools(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.registerSkillTools(); err != nil {
		db.Close()
		return nil, err
	}
	runner := session.NewRunner(sessionStore, agentRegistry, toolRegistry, s.ProviderFor)
	runner.Runtime = s
	runner.MaxSteps = cfg.Limits.MaxSteps
	runner.ToolOutputBytes = cfg.Limits.ToolOutputBytes
	s.Runner = runner
	engine := &workflow.Engine{
		Store: workflowStore, Tools: toolRegistry, WorkDir: absWorkdir,
		AskLLM: s.AskLLM, ToolOutputBytes: cfg.Limits.ToolOutputBytes, Runtime: s,
	}
	engine.Resolve = func(id string) (*workflow.Workflow, error) {
		wf, ok := s.WorkflowsSnapshot().Get(id)
		if !ok {
			return nil, fmt.Errorf("workflow %q not found", id)
		}
		return wf, nil
	}
	s.WorkflowEngine = engine
	s.WorkflowService = workflow.NewService(workflowStore, engine, nil)
	s.WorkflowService.LinkCase = func(runID, caseID string) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _, _ = caseStore.Link(ctx, caseID, "workflow_run", runID, "workflow:"+runID)
	}
	s.SyslogManager = ingest.NewSyslogManager(s.WorkflowService)
	s.WorkflowScheduler = workflow.NewScheduler(s.WorkflowService)
	return s, nil
}

func (s *Services) Close() error {
	if s.WorkflowScheduler != nil {
		s.WorkflowScheduler.Close()
	}
	if s.SyslogManager != nil {
		s.SyslogManager.Close()
	}
	if s.WorkflowService != nil {
		s.WorkflowService.Close()
	}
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

// AskLLM is the small non-agent LLM entry point used by workflow llm nodes and
// by llm.ask inside Starlark. It intentionally does not expose tools.
func (s *Services) AskLLM(ctx context.Context, prompt, providerName, modelName string) (string, error) {
	override := &agent.ModelRef{Provider: providerName, Model: modelName}
	prov, model, err := s.ProviderFor(&agent.Definition{Name: "workflow"}, override)
	if err != nil {
		return "", err
	}
	resp, err := prov.Chat(ctx, &provider.ChatRequest{
		Model: model, MaxTokens: 4096,
		Messages: []provider.Message{{Role: "user", Parts: []provider.Part{{Type: "text", Text: prompt}}}},
	})
	if err != nil {
		return "", err
	}
	return resp.Message.Text(), nil
}

// ReplaceWorkflows atomically swaps workflow definitions and reloads cron triggers.
func (s *Services) ReplaceWorkflows(registry *workflow.Registry) {
	s.workflowMu.Lock()
	s.Workflows = registry
	s.workflowMu.Unlock()
	if s.WorkflowScheduler != nil {
		s.WorkflowScheduler.Reload(registry.SnapshotMap())
	}
	if s.SyslogManager != nil {
		s.SyslogManager.Reload(registry.SnapshotMap())
	}
}

func (s *Services) WorkflowsSnapshot() *workflow.Registry {
	s.workflowMu.RLock()
	defer s.workflowMu.RUnlock()
	return s.Workflows
}

func projectCwd() string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return cwd
}
