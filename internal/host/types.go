package host

import "time"

type Auth struct {
	Kind                string `json:"kind"`
	SecretRef           string `json:"secret_ref,omitempty"`
	PassphraseSecretRef string `json:"passphrase_secret_ref,omitempty"`
}

type Host struct {
	Name    string   `json:"name"`
	Host    string   `json:"host"`
	Port    int      `json:"port"`
	User    string   `json:"user"`
	Auth    Auth     `json:"auth"`
	Group   string   `json:"group,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	Note    string   `json:"note,omitempty"`
	HostKey string   `json:"host_key,omitempty"`
}

type AuditEntry struct {
	ID            string    `json:"id"`
	Host          string    `json:"host"`
	CommandDigest string    `json:"command_digest"`
	CallerKind    string    `json:"caller_kind"`
	CallerID      string    `json:"caller_id"`
	ExitCode      *int      `json:"exit_code,omitempty"`
	DurationMS    int64     `json:"duration_ms"`
	CreatedAt     time.Time `json:"created_at"`
}

type Caller struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type ExecRequest struct {
	Host        string
	Command     string
	Script      string
	Interpreter string
	Timeout     time.Duration
	Caller      Caller
}

type ExecResult struct {
	AuditID       string `json:"audit_id"`
	Host          string `json:"host"`
	CommandDigest string `json:"command_digest"`
	ExitCode      *int   `json:"exit_code,omitempty"`
	Stdout        string `json:"stdout"`
	Stderr        string `json:"stderr"`
	DurationMS    int64  `json:"duration_ms"`
	Success       bool   `json:"success"`
	TimedOut      bool   `json:"timed_out,omitempty"`
	Error         string `json:"error,omitempty"`
}
