// Package workflow implements the workflow.json model, validation, DAG engine,
// execution persistence and manual/cron/webhook trigger runtime.
package workflow

import "time"

type Workflow struct {
	ID             string    `json:"id,omitempty"`
	Name           string    `json:"name"`
	Description    string    `json:"description,omitempty"`
	Start          string    `json:"start"`
	Nodes          []Node    `json:"nodes"`
	Edges          []Edge    `json:"edges"`
	Triggers       []Trigger `json:"triggers,omitempty"`
	PermissionMode string    `json:"permission_mode,omitempty"`
	Source         string    `json:"source,omitempty"`
	Markdown       string    `json:"markdown,omitempty"`
}

type Node struct {
	ID            string            `json:"id"`
	Type          string            `json:"type"`
	Code          string            `json:"code,omitempty"`
	Description   string            `json:"description,omitempty"`
	SelectKey     string            `json:"select_key,omitempty"`
	Join          bool              `json:"join,omitempty"`
	ToolName      string            `json:"tool_name,omitempty"`
	ToolArgs      map[string]any    `json:"tool_args,omitempty"`
	OutputKey     string            `json:"output_key,omitempty"`
	Prompt        string            `json:"prompt,omitempty"`
	Provider      string            `json:"provider,omitempty"`
	Model         string            `json:"model,omitempty"`
	Method        string            `json:"method,omitempty"`
	URL           string            `json:"url,omitempty"`
	Headers       map[string]any    `json:"headers,omitempty"`
	Body          any               `json:"body,omitempty"`
	ResponseKey   string            `json:"response_key,omitempty"`
	WorkflowID    string            `json:"workflow_id,omitempty"`
	InputsMapping map[string]string `json:"inputs_mapping,omitempty"`
	InputsConst   map[string]any    `json:"inputs_const,omitempty"`
	Inputs        map[string]any    `json:"inputs,omitempty"`
	TimeoutS      int               `json:"timeout_s,omitempty"`
}

type Edge struct {
	From    string            `json:"from"`
	To      string            `json:"to"`
	Order   int               `json:"order,omitempty"`
	Label   string            `json:"label,omitempty"`
	Mapping map[string]string `json:"mapping"`
	Const   map[string]any    `json:"const,omitempty"`
}

type Trigger struct {
	Type        string         `json:"type"`
	Schedule    string         `json:"schedule,omitempty"`
	Inputs      map[string]any `json:"inputs,omitempty"`
	MaxParallel int            `json:"max_parallel,omitempty"`
	QueueSize   int            `json:"queue_size,omitempty"`
	// Syslog fields are parsed now so configs round-trip, but listeners are M5.
	Listen   string `json:"listen,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Format   string `json:"format,omitempty"`
}

type RunStatus string

const (
	RunQueued    RunStatus = "queued"
	RunRunning   RunStatus = "running"
	RunSuccess   RunStatus = "done"
	RunError     RunStatus = "error"
	RunCancelled RunStatus = "cancelled"
)

type Execution struct {
	ID         string         `json:"id"`
	WorkflowID string         `json:"workflow_id"`
	Trigger    string         `json:"trigger_type"`
	Status     RunStatus      `json:"status"`
	Inputs     map[string]any `json:"inputs"`
	Result     map[string]any `json:"result,omitempty"`
	Error      string         `json:"error,omitempty"`
	StartedAt  time.Time      `json:"started_at"`
	FinishedAt *time.Time     `json:"finished_at,omitempty"`
	Nodes      []NodeRun      `json:"nodes,omitempty"`
}

type NodeRun struct {
	RunID      string         `json:"run_id"`
	NodeID     string         `json:"node_id"`
	Seq        int            `json:"seq"`
	Status     string         `json:"status"`
	Inputs     map[string]any `json:"inputs,omitempty"`
	Outputs    map[string]any `json:"outputs,omitempty"`
	Stdout     string         `json:"stdout,omitempty"`
	Error      string         `json:"error,omitempty"`
	DurationMS int64          `json:"duration_ms"`
}

type Info struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Source      string    `json:"source"`
	Nodes       int       `json:"nodes"`
	Triggers    []Trigger `json:"triggers,omitempty"`
	Valid       bool      `json:"valid"`
}

type TestNodeResult struct {
	Outputs    map[string]any `json:"outputs,omitempty"`
	Stdout     string         `json:"stdout,omitempty"`
	Error      string         `json:"error,omitempty"`
	DurationMS int64          `json:"duration_ms"`
}
