package alert

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"tianguan/internal/ids"
)

var ErrNotFound = errors.New("alert not found")

type Store struct {
	db *sql.DB
	// Emit is called synchronously after a successful commit for every new alert.
	// The server installs the SSE bus hook; tests and embedded use may leave nil.
	Emit func(Alert)
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func nowUTC() time.Time             { return time.Now().UTC().Truncate(time.Microsecond) }
func timeString(t time.Time) string { return t.UTC().Format(time.RFC3339) }
func parseTime(s string) time.Time  { t, _ := time.Parse(time.RFC3339, s); return t }

func nullableString(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func (s *Store) Write(ctx context.Context, inputs []Input) ([]Alert, error) {
	if len(inputs) == 0 {
		return nil, fmt.Errorf("alerts must be non-empty")
	}
	if len(inputs) > 500 {
		return nil, fmt.Errorf("at most 500 alerts per write")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	written := make([]Alert, 0, len(inputs))
	for i, input := range inputs {
		a, iocs, err := normalizeInput(input)
		if err != nil {
			return nil, fmt.Errorf("alerts[%d]: %w", i, err)
		}
		fieldsJSON, err := json.Marshal(a.Fields)
		if err != nil {
			return nil, err
		}
		var occurred any
		if a.OccurredAt != nil {
			occurred = timeString(*a.OccurredAt)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO alerts(id,source,occurred_at,received_at,severity,title,raw,fields_json,verdict,confidence,workflow_run_id,case_id,created_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, a.ID, a.Source, occurred, timeString(a.ReceivedAt), nullableString(a.Severity), a.Title, a.Raw, string(fieldsJSON), nullableString(a.Verdict), a.Confidence, nullableString(a.WorkflowRunID), nullableString(a.CaseID), timeString(a.CreatedAt))
		if err != nil {
			return nil, err
		}
		for _, ioc := range iocs {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO alert_iocs(alert_id,type,value) VALUES (?,?,?)`, a.ID, ioc.Type, ioc.Value); err != nil {
				return nil, err
			}
		}
		a.IOCs = iocs
		written = append(written, a)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if s.Emit != nil {
		for _, a := range written {
			s.Emit(a)
		}
	}
	return written, nil
}

func normalizeInput(input Input) (Alert, []IOC, error) {
	raw := strings.TrimSpace(input.Raw)
	if raw == "" {
		return Alert{}, nil, fmt.Errorf("raw is required")
	}
	now := nowUTC()
	a := Alert{
		ID: ids.ULID(), Source: strings.TrimSpace(input.Source), ReceivedAt: now,
		Severity: strings.ToLower(strings.TrimSpace(input.Severity)), Title: strings.TrimSpace(input.Title),
		Raw: raw, Fields: input.Fields, Verdict: strings.ToLower(strings.TrimSpace(input.Verdict)), Confidence: input.Confidence,
		WorkflowRunID: strings.TrimSpace(input.WorkflowRunID), CaseID: strings.TrimSpace(input.CaseID), CreatedAt: now,
	}
	if a.Source == "" {
		a.Source = "manual"
	}
	if a.Fields == nil {
		a.Fields = map[string]any{}
	}
	if a.Title == "" {
		a.Title = raw
		if len([]rune(a.Title)) > 120 {
			a.Title = string([]rune(a.Title)[:120])
		}
	}
	if input.OccurredAt != "" {
		if t, err := time.Parse(time.RFC3339, input.OccurredAt); err == nil {
			tt := t.UTC()
			a.OccurredAt = &tt
		} else {
			return Alert{}, nil, fmt.Errorf("occurred_at must be RFC3339")
		}
	}
	if a.Severity != "" {
		switch a.Severity {
		case "critical", "high", "medium", "low", "info":
		default:
			return Alert{}, nil, fmt.Errorf("severity must be critical|high|medium|low|info")
		}
	}
	if a.Verdict != "" {
		switch a.Verdict {
		case "malicious", "suspicious", "benign", "unknown":
		default:
			return Alert{}, nil, fmt.Errorf("verdict must be malicious|suspicious|benign|unknown")
		}
	}
	seen := map[string]bool{}
	iocs := []IOC{}
	add := func(ioc IOC) {
		norm, err := NormalizeIOC(ioc.Type, ioc.Value)
		if err != nil {
			return
		}
		key := norm.Type + "\x00" + norm.Value
		if !seen[key] {
			seen[key] = true
			iocs = append(iocs, norm)
		}
	}
	for _, ioc := range ExtractIOCs(raw, a.Fields) {
		add(ioc)
	}
	for _, ioc := range input.IOCs {
		add(ioc)
	}
	return a, iocs, nil
}

func scanAlert(row interface{ Scan(...any) error }) (*Alert, error) {
	var a Alert
	var occurred, severity, verdict, workflowRunID, caseID sql.NullString
	var received, created, fields string
	var confidence sql.NullFloat64
	if err := row.Scan(&a.ID, &a.Source, &occurred, &received, &severity, &a.Title, &a.Raw, &fields, &verdict, &confidence, &workflowRunID, &caseID, &created); err != nil {
		return nil, err
	}
	a.ReceivedAt = parseTime(received)
	a.CreatedAt = parseTime(created)
	if occurred.Valid {
		t := parseTime(occurred.String)
		a.OccurredAt = &t
	}
	a.Severity = severity.String
	a.Verdict = verdict.String
	a.WorkflowRunID = workflowRunID.String
	a.CaseID = caseID.String
	if confidence.Valid {
		v := confidence.Float64
		a.Confidence = &v
	}
	a.Fields = map[string]any{}
	_ = json.Unmarshal([]byte(fields), &a.Fields)
	return &a, nil
}

const alertColumns = `id,source,occurred_at,received_at,severity,title,raw,fields_json,verdict,confidence,workflow_run_id,case_id,created_at`

func (s *Store) loadIOCs(ctx context.Context, ids []string) (map[string][]IOC, error) {
	out := map[string][]IOC{}
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT alert_id,type,value FROM alert_iocs WHERE alert_id IN (`+placeholders+`) ORDER BY type,value`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var ioc IOC
		if err := rows.Scan(&id, &ioc.Type, &ioc.Value); err != nil {
			return nil, err
		}
		out[id] = append(out[id], ioc)
	}
	return out, rows.Err()
}

func (s *Store) Get(ctx context.Context, id string) (*Alert, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+alertColumns+` FROM alerts WHERE id=?`, id)
	a, err := scanAlert(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	iocs, err := s.loadIOCs(ctx, []string{a.ID})
	if err != nil {
		return nil, err
	}
	a.IOCs = iocs[a.ID]
	return a, nil
}

func filterWhere(f Filter) (string, []any) {
	where := []string{}
	args := []any{}
	if f.Severity != "" {
		where = append(where, "severity=?")
		args = append(args, strings.ToLower(f.Severity))
	}
	if f.Verdict != "" {
		where = append(where, "verdict=?")
		args = append(args, strings.ToLower(f.Verdict))
	}
	if f.IOC != "" {
		where = append(where, "EXISTS (SELECT 1 FROM alert_iocs ai WHERE ai.alert_id=alerts.id AND ai.value=?)")
		args = append(args, strings.TrimSpace(f.IOC))
	}
	if f.CaseID != "" {
		where = append(where, "case_id=?")
		args = append(args, f.CaseID)
	}
	if f.Unhandled {
		where = append(where, "verdict IS NULL")
	}
	if f.Query != "" {
		where = append(where, "(title LIKE ? ESCAPE '\\' OR raw LIKE ? ESCAPE '\\')")
		escaped := strings.ReplaceAll(f.Query, "\\", "\\\\")
		escaped = strings.ReplaceAll(escaped, "%", "\\%")
		escaped = strings.ReplaceAll(escaped, "_", "\\_")
		like := "%" + escaped + "%"
		args = append(args, like, like)
	}
	if len(where) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(where, " AND "), args
}

func (s *Store) List(ctx context.Context, f Filter) ([]Alert, int, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	where, args := filterWhere(f)
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM alerts`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	queryArgs := append(append([]any{}, args...), limit, f.Offset)
	rows, err := s.db.QueryContext(ctx, `SELECT `+alertColumns+` FROM alerts`+where+` ORDER BY received_at DESC,id DESC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Alert{}
	ids := []string{}
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			return nil, 0, err
		}
		ids = append(ids, a.ID)
		out = append(out, *a)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	iocs, err := s.loadIOCs(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	for i := range out {
		out[i].IOCs = iocs[out[i].ID]
	}
	return out, total, nil
}

func (s *Store) Stats(ctx context.Context) (*Stats, error) {
	stats := &Stats{BySeverity: map[string]int{}, ByVerdict: map[string]int{}, BySource: map[string]int{}}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN verdict IS NULL THEN 1 ELSE 0 END),0) FROM alerts`).Scan(&stats.Total, &stats.Unhandled); err != nil {
		return nil, err
	}
	groups := []struct {
		column string
		dst    map[string]int
	}{{"severity", stats.BySeverity}, {"verdict", stats.ByVerdict}, {"source", stats.BySource}}
	for _, group := range groups {
		rows, err := s.db.QueryContext(ctx, `SELECT COALESCE(`+group.column+`,'<null>'),COUNT(*) FROM alerts GROUP BY `+group.column)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var key string
			var count int
			if err := rows.Scan(&key, &count); err != nil {
				rows.Close()
				return nil, err
			}
			group.dst[key] = count
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return stats, nil
}

func (s *Store) CaseIDsForAlerts(ctx context.Context, alertIDs []string) ([]string, error) {
	if len(alertIDs) == 0 {
		return []string{}, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(alertIDs)), ",")
	args := make([]any, len(alertIDs))
	for i, id := range alertIDs {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT case_id FROM (
		SELECT case_id FROM alerts WHERE id IN (`+placeholders+`) AND case_id IS NOT NULL AND case_id != ''
		UNION
		SELECT case_id FROM case_links WHERE kind='alert' AND ref_id IN (`+placeholders+`)
	) ORDER BY case_id`, append(append([]any{}, args...), args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
