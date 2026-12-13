package host

import (
	"context"
	"database/sql"
	"time"

	"tianguan/internal/ids"
)

func nowUTC() time.Time             { return time.Now().UTC().Truncate(time.Microsecond) }
func timeString(t time.Time) string { return t.UTC().Format(time.RFC3339) }
func parseTime(s string) time.Time  { t, _ := time.Parse(time.RFC3339, s); return t }

type AuditStore struct {
	db   *sql.DB
	Emit func(AuditEntry)
}

func NewAuditStore(db *sql.DB) *AuditStore { return &AuditStore{db: db} }

func (s *AuditStore) Record(ctx context.Context, entry AuditEntry) (*AuditEntry, error) {
	if entry.ID == "" {
		entry.ID = ids.ULID()
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = nowUTC()
	}
	var exit any
	if entry.ExitCode != nil {
		exit = *entry.ExitCode
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO ssh_audit(id,host,command_digest,caller_kind,caller_id,exit_code,duration_ms,created_at) VALUES (?,?,?,?,?,?,?,?)`, entry.ID, entry.Host, entry.CommandDigest, entry.CallerKind, entry.CallerID, exit, entry.DurationMS, timeString(entry.CreatedAt))
	if err != nil {
		return nil, err
	}
	if s.Emit != nil {
		s.Emit(entry)
	}
	return &entry, nil
}

func (s *AuditStore) List(ctx context.Context, limit int) ([]AuditEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,host,command_digest,caller_kind,caller_id,exit_code,duration_ms,created_at FROM ssh_audit ORDER BY created_at DESC,id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var entry AuditEntry
		var created string
		var exit sql.NullInt64
		if err := rows.Scan(&entry.ID, &entry.Host, &entry.CommandDigest, &entry.CallerKind, &entry.CallerID, &exit, &entry.DurationMS, &created); err != nil {
			return nil, err
		}
		if exit.Valid {
			v := int(exit.Int64)
			entry.ExitCode = &v
		}
		entry.CreatedAt = parseTime(created)
		out = append(out, entry)
	}
	return out, rows.Err()
}
