package workflow

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"tianguan/internal/ids"
)

type Store struct{ db *sql.DB }

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func nowUTC() time.Time             { return time.Now().UTC().Truncate(time.Microsecond) }
func timeString(t time.Time) string { return t.UTC().Format(time.RFC3339) }
func parseTime(s string) time.Time  { t, _ := time.Parse(time.RFC3339, s); return t }

func (s *Store) CreateRun(workflowID, trigger string, inputs map[string]any) (*Execution, error) {
	if inputs == nil {
		inputs = map[string]any{}
	}
	data, err := json.Marshal(inputs)
	if err != nil {
		return nil, err
	}
	n := nowUTC()
	ex := &Execution{ID: ids.ULID(), WorkflowID: workflowID, Trigger: trigger, Status: RunQueued, Inputs: inputs, StartedAt: n}
	_, err = s.db.Exec(`INSERT INTO workflow_executions(id,workflow_id,trigger_type,status,inputs_json,started_at) VALUES (?,?,?,?,?,?)`,
		ex.ID, workflowID, trigger, string(RunQueued), string(data), timeString(n))
	if err != nil {
		return nil, err
	}
	return ex, nil
}

func (s *Store) SetRunStatus(id string, status RunStatus) error {
	_, err := s.db.Exec(`UPDATE workflow_executions SET status=? WHERE id=?`, string(status), id)
	return err
}

func (s *Store) FinishRun(id string, status RunStatus, result map[string]any, errText string) error {
	var resultJSON any
	if result != nil {
		data, err := json.Marshal(result)
		if err != nil {
			return err
		}
		resultJSON = string(data)
	}
	_, err := s.db.Exec(`UPDATE workflow_executions SET status=?,result_json=?,error=?,finished_at=? WHERE id=?`,
		string(status), resultJSON, nullable(errText), timeString(nowUTC()), id)
	return err
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Store) AddNodeRun(nr NodeRun) error {
	inputs, err := json.Marshal(nr.Inputs)
	if err != nil {
		return err
	}
	outputs, err := json.Marshal(nr.Outputs)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO workflow_node_runs(run_id,node_id,seq,status,inputs_json,outputs_json,stdout,error,duration_ms)
		VALUES (?,?,?,?,?,?,?,?,?)`, nr.RunID, nr.NodeID, nr.Seq, nr.Status, string(inputs), string(outputs), nullable(nr.Stdout), nullable(nr.Error), nr.DurationMS)
	return err
}

type scanner interface{ Scan(...any) error }

func scanExecution(row scanner) (*Execution, error) {
	var ex Execution
	var status, inputs, started string
	var result, errText, finished sql.NullString
	if err := row.Scan(&ex.ID, &ex.WorkflowID, &ex.Trigger, &status, &inputs, &result, &errText, &started, &finished); err != nil {
		return nil, err
	}
	ex.Status = RunStatus(status)
	_ = json.Unmarshal([]byte(inputs), &ex.Inputs)
	if result.Valid {
		_ = json.Unmarshal([]byte(result.String), &ex.Result)
	}
	ex.Error = errText.String
	ex.StartedAt = parseTime(started)
	if finished.Valid {
		t := parseTime(finished.String)
		ex.FinishedAt = &t
	}
	return &ex, nil
}

const executionColumns = `id,workflow_id,trigger_type,status,inputs_json,result_json,error,started_at,finished_at`

func (s *Store) GetRun(id string) (*Execution, error) {
	row := s.db.QueryRow(`SELECT `+executionColumns+` FROM workflow_executions WHERE id=?`, id)
	ex, err := scanExecution(row)
	if err != nil {
		return nil, err
	}
	nodes, err := s.NodeRuns(id)
	if err != nil {
		return nil, err
	}
	ex.Nodes = nodes
	return ex, nil
}

func (s *Store) NodeRuns(runID string) ([]NodeRun, error) {
	rows, err := s.db.Query(`SELECT run_id,node_id,seq,status,inputs_json,outputs_json,stdout,error,duration_ms
		FROM workflow_node_runs WHERE run_id=? ORDER BY seq`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NodeRun{}
	for rows.Next() {
		var nr NodeRun
		var inputs, outputs sql.NullString
		var stdout, errText sql.NullString
		if err := rows.Scan(&nr.RunID, &nr.NodeID, &nr.Seq, &nr.Status, &inputs, &outputs, &stdout, &errText, &nr.DurationMS); err != nil {
			return nil, err
		}
		if inputs.Valid {
			_ = json.Unmarshal([]byte(inputs.String), &nr.Inputs)
		}
		if outputs.Valid {
			_ = json.Unmarshal([]byte(outputs.String), &nr.Outputs)
		}
		nr.Stdout = stdout.String
		nr.Error = errText.String
		out = append(out, nr)
	}
	return out, rows.Err()
}

func (s *Store) ListRuns(workflowID string, limit, offset int) ([]Execution, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT `+executionColumns+` FROM workflow_executions WHERE workflow_id=? ORDER BY started_at DESC,id DESC LIMIT ? OFFSET ?`, workflowID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Execution{}
	for rows.Next() {
		ex, err := scanExecution(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *ex)
	}
	return out, rows.Err()
}

func (s *Store) DeleteRuns(workflowID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM workflow_node_runs WHERE run_id IN (SELECT id FROM workflow_executions WHERE workflow_id=?)`, workflowID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM workflow_executions WHERE workflow_id=?`, workflowID); err != nil {
		return err
	}
	return tx.Commit()
}

// FailInterrupted marks active runs failed after a restart because M4 execution
// is process-local and cannot resume goroutines safely.
func (s *Store) FailInterrupted(message string) (int64, error) {
	res, err := s.db.Exec(`UPDATE workflow_executions SET status=?,error=?,finished_at=? WHERE status IN (?,?)`,
		string(RunError), message, timeString(nowUTC()), string(RunQueued), string(RunRunning))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func IsNotFound(err error) bool { return errors.Is(err, sql.ErrNoRows) }
