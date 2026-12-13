package server

import (
	"tianguan/internal/host"
	"tianguan/internal/kase"
)

func (s *Server) installCaseSSHHooks() {
	if s.services.Cases != nil {
		s.services.Cases.Emit = func(ev kase.Event) {
			targets := map[string]bool{"case": true, "case:" + ev.CaseID: true}
			s.hub.publish(targets, "case.event", "case:"+ev.CaseID, map[string]any{
				"id": ev.ID, "case_id": ev.CaseID, "actor": ev.Actor, "action": ev.Action,
				"detail": ev.Detail, "created_at": ev.CreatedAt,
			})
		}
	}
	if s.services.SSHAudit != nil {
		s.services.SSHAudit.Emit = func(entry host.AuditEntry) {
			targets := map[string]bool{"ssh": true, "host:" + entry.Host: true}
			s.hub.publish(targets, "ssh.exec", "ssh", map[string]any{
				"audit_id": entry.ID, "host": entry.Host, "command_digest": entry.CommandDigest,
				"caller_kind": entry.CallerKind, "caller_id": entry.CallerID,
				"exit_code": entry.ExitCode, "duration_ms": entry.DurationMS, "created_at": entry.CreatedAt,
			})
		}
	}
}
