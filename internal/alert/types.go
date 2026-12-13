// Package alert implements the local alert store and IOC extraction used by
// the fast alert/intel paths. These paths intentionally bypass the LLM.
package alert

import "time"

type IOC struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type Alert struct {
	ID            string         `json:"id"`
	Source        string         `json:"source"`
	OccurredAt    *time.Time     `json:"occurred_at,omitempty"`
	ReceivedAt    time.Time      `json:"received_at"`
	Severity      string         `json:"severity,omitempty"`
	Title         string         `json:"title"`
	Raw           string         `json:"raw"`
	Fields        map[string]any `json:"fields,omitempty"`
	Verdict       string         `json:"verdict,omitempty"`
	Confidence    *float64       `json:"confidence,omitempty"`
	WorkflowRunID string         `json:"workflow_run_id,omitempty"`
	CaseID        string         `json:"case_id,omitempty"`
	CreatedAt     time.Time      `json:"created_at"`
	IOCs          []IOC          `json:"iocs,omitempty"`
}

type Input struct {
	Source        string         `json:"source"`
	OccurredAt    string         `json:"occurred_at,omitempty"`
	Severity      string         `json:"severity,omitempty"`
	Title         string         `json:"title,omitempty"`
	Raw           string         `json:"raw"`
	Fields        map[string]any `json:"fields,omitempty"`
	Verdict       string         `json:"verdict,omitempty"`
	Confidence    *float64       `json:"confidence,omitempty"`
	WorkflowRunID string         `json:"workflow_run_id,omitempty"`
	CaseID        string         `json:"case_id,omitempty"`
	IOCs          []IOC          `json:"iocs,omitempty"`
}

type Filter struct {
	Severity  string `json:"severity,omitempty"`
	Verdict   string `json:"verdict,omitempty"`
	IOC       string `json:"ioc,omitempty"`
	CaseID    string `json:"case_id,omitempty"`
	Unhandled bool   `json:"unhandled,omitempty"`
	Query     string `json:"q,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	Offset    int    `json:"offset,omitempty"`
}

type Stats struct {
	Total      int            `json:"total"`
	Unhandled  int            `json:"unhandled"`
	BySeverity map[string]int `json:"by_severity"`
	ByVerdict  map[string]int `json:"by_verdict"`
	BySource   map[string]int `json:"by_source"`
}
