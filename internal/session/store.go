// Package session persists sessions/messages/parts and runs the agent loop.
package session

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"tianguan/internal/ids"
	"tianguan/internal/provider"
)

type Status string

const (
	StatusIdle    Status = "idle"
	StatusBusy    Status = "busy"
	StatusRetry   Status = "retry"
	StatusAborted Status = "aborted"
)

type Session struct {
	ID        string              `json:"id"`
	Title     string              `json:"title"`
	Agent     string              `json:"agent"`
	CaseID    *string             `json:"case_id,omitempty"`
	WorkDir   string              `json:"workdir"`
	Status    Status              `json:"status"`
	Usage     provider.TokenUsage `json:"usage"`
	CreatedAt time.Time           `json:"created_at"`
	UpdatedAt time.Time           `json:"updated_at"`
}

type StoredMessage struct {
	ID        string          `json:"id"`
	SessionID string          `json:"session_id"`
	Role      string          `json:"role"`
	Seq       int             `json:"seq"`
	Parts     []provider.Part `json:"parts"`
	CreatedAt time.Time       `json:"created_at"`
}

type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func nowUTC() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }

func timeString(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

func (s *Store) Create(agentName, title, workdir string, caseID *string) (*Session, error) {
	id := ids.ULID()
	now := nowUTC()
	if title == "" {
		title = "session " + id[len(id)-6:]
	}
	var caseValue any
	if caseID != nil {
		caseValue = *caseID
	}
	usage := `{"input_tokens":0,"output_tokens":0,"cost_usd":0}`
	_, err := s.db.Exec(`INSERT INTO sessions(id,title,agent,case_id,workdir,status,usage_json,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?)`, id, title, agentName, caseValue, workdir, string(StatusIdle), usage, timeString(now), timeString(now))
	if err != nil {
		return nil, err
	}
	return &Session{ID: id, Title: title, Agent: agentName, CaseID: caseID, WorkDir: workdir, Status: StatusIdle, CreatedAt: now, UpdatedAt: now}, nil
}

func (s *Store) Get(id string) (*Session, error) {
	row := s.db.QueryRow(`SELECT id,title,agent,case_id,workdir,status,usage_json,created_at,updated_at FROM sessions WHERE id = ?`, id)
	return scanSession(row)
}

type scanner interface{ Scan(dest ...any) error }

func scanSession(row scanner) (*Session, error) {
	var sess Session
	var caseID sql.NullString
	var usageJSON, created, updated string
	if err := row.Scan(&sess.ID, &sess.Title, &sess.Agent, &caseID, &sess.WorkDir, &sess.Status, &usageJSON, &created, &updated); err != nil {
		return nil, err
	}
	if caseID.Valid {
		sess.CaseID = &caseID.String
	}
	_ = json.Unmarshal([]byte(usageJSON), &sess.Usage)
	sess.CreatedAt = parseTime(created)
	sess.UpdatedAt = parseTime(updated)
	return &sess, nil
}

func (s *Store) Count(caseID *string) (int, error) {
	if caseID != nil {
		var n int
		err := s.db.QueryRow(`SELECT COUNT(1) FROM sessions WHERE case_id = ?`, *caseID).Scan(&n)
		return n, err
	}
	var n int
	err := s.db.QueryRow(`SELECT COUNT(1) FROM sessions`).Scan(&n)
	return n, err
}

// Delete removes a session and all of its messages/parts. SQLite foreign keys in
// the V1 schema are not declared cascading, so deletion is explicit.
func (s *Store) Delete(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM parts WHERE message_id IN (SELECT id FROM messages WHERE session_id = ?)`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM messages WHERE session_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM sessions WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return tx.Commit()
}

func (s *Store) ListFiltered(limit, offset int, caseID *string) ([]Session, error) {
	if limit <= 0 {
		limit = 50
	}
	query := `SELECT id,title,agent,case_id,workdir,status,usage_json,created_at,updated_at
		FROM sessions`
	args := []any{}
	if caseID != nil {
		query += ` WHERE case_id = ?`
		args = append(args, *caseID)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sess)
	}
	return out, rows.Err()
}

func (s *Store) LatestForWorkdir(workdir string) (*Session, error) {
	row := s.db.QueryRow(`SELECT id,title,agent,case_id,workdir,status,usage_json,created_at,updated_at
		FROM sessions WHERE workdir = ? ORDER BY created_at DESC, id DESC LIMIT 1`, workdir)
	sess, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("no session found for %s", workdir)
	}
	return sess, err
}

func (s *Store) List(limit, offset int) ([]Session, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT id,title,agent,case_id,workdir,status,usage_json,created_at,updated_at
		FROM sessions ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sess)
	}
	return out, rows.Err()
}

func (s *Store) SetStatus(id string, status Status, usage provider.TokenUsage) error {
	usageJSON, _ := json.Marshal(usage)
	_, err := s.db.Exec(`UPDATE sessions SET status = ?, usage_json = ?, updated_at = ? WHERE id = ?`,
		string(status), string(usageJSON), timeString(nowUTC()), id)
	return err
}

func (s *Store) SetTitle(id, title string) error {
	_, err := s.db.Exec(`UPDATE sessions SET title = ?, updated_at = ? WHERE id = ?`, title, timeString(nowUTC()), id)
	return err
}

func (s *Store) AppendMessage(sessionID, role string, parts []provider.Part) (*StoredMessage, error) {
	var seq int
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) + 1 FROM messages WHERE session_id = ?`, sessionID).Scan(&seq); err != nil {
		return nil, err
	}
	msgID := ids.ULID()
	now := timeString(nowUTC())
	_, err := s.db.Exec(`INSERT INTO messages(id,session_id,role,seq,created_at) VALUES (?,?,?,?,?)`, msgID, sessionID, role, seq, now)
	if err != nil {
		return nil, err
	}
	for i, part := range parts {
		content, err := encodePart(part)
		if err != nil {
			return nil, err
		}
		_, err = s.db.Exec(`INSERT INTO parts(id,message_id,seq,type,content_json,created_at) VALUES (?,?,?,?,?,?)`,
			ids.ULID(), msgID, i+1, part.Type, content, now)
		if err != nil {
			return nil, err
		}
	}
	return &StoredMessage{ID: msgID, SessionID: sessionID, Role: role, Seq: seq, Parts: parts, CreatedAt: parseTime(now)}, nil
}

func (s *Store) Messages(sessionID string) ([]StoredMessage, error) {
	rows, err := s.db.Query(`SELECT id,role,seq,created_at FROM messages WHERE session_id = ? ORDER BY seq`, sessionID)
	if err != nil {
		return nil, err
	}
	out := []StoredMessage{}
	for rows.Next() {
		var msg StoredMessage
		var created string
		if err := rows.Scan(&msg.ID, &msg.Role, &msg.Seq, &created); err != nil {
			rows.Close()
			return nil, err
		}
		msg.SessionID = sessionID
		msg.CreatedAt = parseTime(created)
		out = append(out, msg)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// sqlite is opened with a single connection in this project; parts must be
	// loaded only after the messages result set is closed to avoid self-deadlock.
	for i := range out {
		parts, err := s.parts(out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Parts = parts
	}
	return out, nil
}

func (s *Store) parts(messageID string) ([]provider.Part, error) {
	rows, err := s.db.Query(`SELECT type,content_json FROM parts WHERE message_id = ? ORDER BY seq`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []provider.Part{}
	for rows.Next() {
		var typ, content string
		if err := rows.Scan(&typ, &content); err != nil {
			return nil, err
		}
		part, err := decodePart(typ, content)
		if err != nil {
			return nil, err
		}
		out = append(out, part)
	}
	return out, rows.Err()
}

type partWire struct {
	Type    string         `json:"type"`
	Text    string         `json:"text,omitempty"`
	CallID  string         `json:"call_id,omitempty"`
	Tool    string         `json:"tool,omitempty"`
	Args    map[string]any `json:"args,omitempty"`
	Success bool           `json:"success,omitempty"`
	Output  any            `json:"output,omitempty"`
	Error   string         `json:"error,omitempty"`
}

func encodePart(p provider.Part) (string, error) {
	w := partWire{Type: p.Type, Text: p.Text}
	if p.ToolCall != nil {
		w.CallID = p.ToolCall.ID
		w.Tool = p.ToolCall.Name
		w.Args = p.ToolCall.Args
	}
	if p.ToolResult != nil {
		w.CallID = p.ToolResult.CallID
		w.Success = p.ToolResult.Success
		w.Output = p.ToolResult.Output
		w.Error = p.ToolResult.Error
	}
	data, err := json.Marshal(w)
	return string(data), err
}

func decodePart(typ, content string) (provider.Part, error) {
	var w partWire
	if err := json.Unmarshal([]byte(content), &w); err != nil {
		return provider.Part{}, err
	}
	p := provider.Part{Type: typ, Text: w.Text}
	switch typ {
	case "tool_call":
		p.ToolCall = &provider.ToolCall{ID: w.CallID, Name: w.Tool, Args: w.Args}
	case "tool_result":
		p.ToolResult = &provider.ToolResult{CallID: w.CallID, Success: w.Success, Output: w.Output, Error: w.Error}
	}
	return p, nil
}
