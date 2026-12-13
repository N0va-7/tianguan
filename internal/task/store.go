// Package task persists asynchronous session/workflow executions.
package task

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"tianguan/internal/ids"
)

type Status string

const (
	StatusQueued    Status = "queued"
	StatusRunning   Status = "running"
	StatusDone      Status = "done"
	StatusError     Status = "error"
	StatusCancelled Status = "cancelled"
)

type Task struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	Status    Status          `json:"status"`
	Payload   json.RawMessage `json:"payload"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     string          `json:"error,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

type Store struct{ db *sql.DB }

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func now() time.Time           { return time.Now().UTC().Truncate(time.Microsecond) }
func ts(t time.Time) string    { return t.UTC().Format(time.RFC3339) }
func parse(s string) time.Time { t, _ := time.Parse(time.RFC3339, s); return t }

func (s *Store) Create(kind string, payload any) (*Task, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	n := now()
	t := &Task{ID: ids.ULID(), Kind: kind, Status: StatusQueued, Payload: data, CreatedAt: n, UpdatedAt: n}
	_, err = s.db.Exec(`INSERT INTO tasks(id,kind,status,payload_json,created_at,updated_at) VALUES (?,?,?,?,?,?)`,
		t.ID, t.Kind, string(t.Status), string(data), ts(n), ts(n))
	if err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Store) Finish(id string, status Status, result any, errText string) error {
	// The V1 tasks table intentionally has only result_json. Preserve that schema:
	// failures are represented as {"error": "..."} inside result_json.
	if result == nil && errText != "" {
		result = map[string]any{"error": errText}
	}
	var resultJSON any
	if result != nil {
		data, err := json.Marshal(result)
		if err != nil {
			return err
		}
		resultJSON = string(data)
	}
	_, err := s.db.Exec(`UPDATE tasks SET status=?,result_json=?,updated_at=? WHERE id=?`,
		string(status), resultJSON, ts(now()), id)
	return err
}

// FailInterrupted marks queued/running tasks as error after a process restart.
// V1 executes session prompt tasks in memory, so their goroutines cannot survive
// a serve restart; leaving them apparently active would make clients poll forever.
func (s *Store) FailInterrupted(message string) (int64, error) {
	resultJSON, err := json.Marshal(map[string]any{"error": message})
	if err != nil {
		return 0, err
	}
	res, err := s.db.Exec(`UPDATE tasks SET status=?,result_json=?,updated_at=? WHERE status IN (?,?)`,
		string(StatusError), string(resultJSON), ts(now()), string(StatusQueued), string(StatusRunning))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) SetStatus(id string, status Status) error {
	_, err := s.db.Exec(`UPDATE tasks SET status=?,updated_at=? WHERE id=?`, string(status), ts(now()), id)
	return err
}

func scanTask(row interface{ Scan(...any) error }) (*Task, error) {
	var t Task
	var status, payload, created, updated string
	var result sql.NullString
	if err := row.Scan(&t.ID, &t.Kind, &status, &payload, &result, &created, &updated); err != nil {
		return nil, err
	}
	t.Status = Status(status)
	t.Payload = json.RawMessage(payload)
	if result.Valid {
		t.Result = json.RawMessage(result.String)
		var shaped struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(t.Result, &shaped) == nil {
			t.Error = shaped.Error
		}
	}
	t.CreatedAt = parse(created)
	t.UpdatedAt = parse(updated)
	return &t, nil
}

func (s *Store) Get(id string) (*Task, error) {
	row := s.db.QueryRow(`SELECT id,kind,status,payload_json,result_json,created_at,updated_at FROM tasks WHERE id=?`, id)
	t, err := scanTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, sql.ErrNoRows
	}
	return t, err
}

func (s *Store) List(limit, offset int) ([]Task, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT id,kind,status,payload_json,result_json,created_at,updated_at FROM tasks ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}
