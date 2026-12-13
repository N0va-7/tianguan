package server

import (
	"tianguan/internal/alert"
	"tianguan/internal/intel"
)

func (s *Server) installSecurityEventHooks() {
	if s.services.Alerts != nil {
		s.services.Alerts.Emit = func(a alert.Alert) {
			s.hub.PublishChannel("alert", "alert.new", map[string]any{
				"alert_id": a.ID, "source": a.Source, "severity": a.Severity, "title": a.Title,
				"verdict": a.Verdict, "received_at": a.ReceivedAt, "ioc_count": len(a.IOCs),
				"workflow_run_id": a.WorkflowRunID, "case_id": a.CaseID,
			})
		}
	}
	if s.services.Intel != nil {
		s.services.Intel.Emit = func(res *intel.LookupResponse) {
			providers := make([]string, 0, len(res.Results))
			for _, item := range res.Results {
				providers = append(providers, item.Provider)
			}
			s.hub.PublishChannel("intel", "intel.lookup", map[string]any{
				"ioc": res.IOC, "merged": res.Merged, "providers": providers, "result_count": len(res.Results),
			})
		}
	}
}
