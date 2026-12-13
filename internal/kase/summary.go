package kase

import (
	"context"
	"database/sql"
)

func nullString(v sql.NullString) string { return v.String }

func (s *Store) linkSummary(ctx context.Context, kind, refID string) map[string]any {
	out := map[string]any{"id": refID}
	switch kind {
	case "alert":
		var title, severity, verdict, source, received sql.NullString
		err := s.db.QueryRowContext(ctx, `SELECT title,severity,verdict,source,received_at FROM alerts WHERE id=?`, refID).Scan(&title, &severity, &verdict, &source, &received)
		if err == nil {
			out["title"] = nullString(title)
			out["severity"] = nullString(severity)
			out["verdict"] = nullString(verdict)
			out["source"] = nullString(source)
			out["received_at"] = nullString(received)
		}
	case "session":
		var title, agent, status, updated sql.NullString
		err := s.db.QueryRowContext(ctx, `SELECT title,agent,status,updated_at FROM sessions WHERE id=?`, refID).Scan(&title, &agent, &status, &updated)
		if err == nil {
			out["title"] = nullString(title)
			out["agent"] = nullString(agent)
			out["status"] = nullString(status)
			out["updated_at"] = nullString(updated)
		}
	case "workflow_run":
		var workflowID, trigger, status, started sql.NullString
		var finished sql.NullString
		err := s.db.QueryRowContext(ctx, `SELECT workflow_id,trigger_type,status,started_at,finished_at FROM workflow_executions WHERE id=?`, refID).Scan(&workflowID, &trigger, &status, &started, &finished)
		if err == nil {
			out["workflow_id"] = nullString(workflowID)
			out["trigger_type"] = nullString(trigger)
			out["status"] = nullString(status)
			out["started_at"] = nullString(started)
			out["finished_at"] = nullString(finished)
		}
	case "ssh_audit":
		var host, digest, created sql.NullString
		var exit sql.NullInt64
		var duration sql.NullInt64
		err := s.db.QueryRowContext(ctx, `SELECT host,command_digest,exit_code,duration_ms,created_at FROM ssh_audit WHERE id=?`, refID).Scan(&host, &digest, &exit, &duration, &created)
		if err == nil {
			out["host"] = nullString(host)
			out["command_digest"] = nullString(digest)
			if exit.Valid {
				out["exit_code"] = exit.Int64
			}
			if duration.Valid {
				out["duration_ms"] = duration.Int64
			}
			out["created_at"] = nullString(created)
		}
	}
	return out
}
