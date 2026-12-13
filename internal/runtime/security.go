package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"tianguan/internal/alert"
	"tianguan/internal/intel"
	"tianguan/internal/tool"
)

func objectSchema(properties map[string]any, required []string) map[string]any {
	return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
}
func stringProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}
func boolProp(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}
func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

func stringArg(args map[string]any, key string) string {
	s, _ := args[key].(string)
	return strings.TrimSpace(s)
}
func boolArg(args map[string]any, key string) bool {
	b, _ := args[key].(bool)
	return b
}
func intArg(args map[string]any, key string, def int) int {
	switch v := args[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	default:
		return def
	}
}

func objectResult(obj any) *tool.Result {
	data, err := json.Marshal(obj)
	if err != nil {
		return tool.ErrorResult(err)
	}
	// Workflow/Starlark only accepts JSON-shaped values. Round-tripping typed
	// service responses keeps tool results uniform across agents and playbooks.
	var normalized any
	if err := json.Unmarshal(data, &normalized); err != nil {
		return tool.ErrorResult(err)
	}
	return tool.ObjectResult(string(data), normalized)
}

// registerSecurityTools registers alert/intel fast-path tools. They live in
// runtime rather than builtin because they need concrete runtime services;
// the tool.Context.Runtime indirection used for delegation is not needed here.
func (s *Services) registerSecurityTools() error {
	for _, t := range []tool.Tool{
		intelLookupTool{services: s}, iocCorrelateTool{services: s},
		alertSearchTool{services: s}, alertGetTool{services: s}, alertsWriteTool{services: s},
	} {
		if err := s.Tools.Register(t); err != nil {
			return err
		}
	}
	return nil
}

func (s *Services) LookupIntel(ctx context.Context, typ, value string, refresh bool, provider string) (*intel.LookupResponse, error) {
	if s.Intel == nil {
		return nil, fmt.Errorf("intel service is unavailable")
	}
	return s.Intel.Lookup(ctx, typ, value, refresh, provider)
}

func (s *Services) CorrelateIOC(ctx context.Context, value string) (map[string]any, error) {
	ioc, err := alert.DetectIOC(value)
	if err != nil {
		return nil, err
	}
	alerts, total, err := s.Alerts.List(ctx, alert.Filter{IOC: ioc.Value, Limit: 100})
	if err != nil {
		return nil, err
	}
	alertIDs := make([]string, 0, len(alerts))
	for _, item := range alerts {
		alertIDs = append(alertIDs, item.ID)
	}
	caseIDs, err := s.Alerts.CaseIDsForAlerts(ctx, alertIDs)
	if err != nil {
		return nil, err
	}
	cached, err := s.Intel.Cache.ForValue(ctx, ioc.Value)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ioc":         ioc,
		"alerts":      map[string]any{"items": alerts, "total": total},
		"intel_cache": cached,
		"cases":       caseIDs,
	}, nil
}

type intelLookupTool struct{ services *Services }

func (intelLookupTool) Info() tool.Info {
	return tool.Info{Name: "intel_lookup", Description: "Look up an ip/domain/hash/url IOC in configured threat-intel providers with local cache.", Category: "intel", Permission: "safe"}
}
func (intelLookupTool) Schema() map[string]any {
	return objectSchema(map[string]any{
		"type": stringProp("ioc type: ip|domain|hash|url"), "value": stringProp("IOC value"),
		"refresh": boolProp("bounce cache and query providers"), "provider": stringProp("optional provider filter: virustotal|threatbook"),
	}, []string{"type", "value"})
}
func (t intelLookupTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	res, err := t.services.LookupIntel(ctx, stringArg(args, "type"), stringArg(args, "value"), boolArg(args, "refresh"), stringArg(args, "provider"))
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	return objectResult(res), nil
}

type iocCorrelateTool struct{ services *Services }

func (iocCorrelateTool) Info() tool.Info {
	return tool.Info{Name: "ioc_correlate", Description: "Correlate one IOC across cached intelligence, alert sightings and linked cases.", Category: "intel", Permission: "safe"}
}
func (iocCorrelateTool) Schema() map[string]any {
	return objectSchema(map[string]any{"value": stringProp("IOC value; type is auto-detected")}, []string{"value"})
}
func (t iocCorrelateTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	res, err := t.services.CorrelateIOC(ctx, stringArg(args, "value"))
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	return objectResult(res), nil
}

type alertSearchTool struct{ services *Services }

func (alertSearchTool) Info() tool.Info {
	return tool.Info{Name: "alert_search", Description: "Search the local alert database without invoking an LLM.", Category: "alert", Permission: "safe"}
}
func (alertSearchTool) Schema() map[string]any {
	return objectSchema(map[string]any{
		"severity": stringProp("critical|high|medium|low|info"), "verdict": stringProp("malicious|suspicious|benign|unknown"),
		"ioc": stringProp("exact IOC value"), "case_id": stringProp("linked case id"), "unhandled": boolProp("only alerts without verdict"),
		"q": stringProp("substring search in title/raw"), "limit": intProp("maximum alerts, default 50"), "offset": intProp("result offset"),
	}, nil)
}
func (t alertSearchTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	items, total, err := t.services.Alerts.List(ctx, alert.Filter{
		Severity: stringArg(args, "severity"), Verdict: stringArg(args, "verdict"), IOC: stringArg(args, "ioc"), CaseID: stringArg(args, "case_id"),
		Unhandled: boolArg(args, "unhandled"), Query: stringArg(args, "q"), Limit: intArg(args, "limit", 50), Offset: intArg(args, "offset", 0),
	})
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	return objectResult(map[string]any{"items": items, "total": total}), nil
}

type alertGetTool struct{ services *Services }

func (alertGetTool) Info() tool.Info {
	return tool.Info{Name: "alert_get", Description: "Fetch one alert with extracted IOCs.", Category: "alert", Permission: "safe"}
}
func (alertGetTool) Schema() map[string]any {
	return objectSchema(map[string]any{"id": stringProp("alert id")}, []string{"id"})
}
func (t alertGetTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	item, err := t.services.Alerts.Get(ctx, stringArg(args, "id"))
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	return objectResult(item), nil
}

type alertsWriteTool struct{ services *Services }

func (alertsWriteTool) Info() tool.Info {
	return tool.Info{Name: "alerts_write", Description: "Write parsed alerts into the local alert store; primarily for workflow playbooks.", Category: "alert", Permission: "edit"}
}
func (alertsWriteTool) Schema() map[string]any {
	return objectSchema(map[string]any{
		"alerts": map[string]any{"type": "array", "description": "alert objects with raw plus optional source/title/severity/fields/verdict/confidence"},
	}, []string{"alerts"})
}
func (t alertsWriteTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	raw, ok := args["alerts"]
	if !ok {
		return nil, fmt.Errorf("missing required argument \"alerts\"")
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var inputs []alert.Input
	if err := json.Unmarshal(data, &inputs); err != nil {
		return tool.ErrorResult(fmt.Errorf("alerts must be an array of alert objects: %w", err)), nil
	}
	for i := range inputs {
		if inputs[i].WorkflowRunID == "" && tc != nil && tc.AgentName == "workflow" {
			inputs[i].WorkflowRunID = tc.SessionID
		}
		if inputs[i].CaseID == "" && tc != nil && tc.CaseID != nil {
			inputs[i].CaseID = *tc.CaseID
		}
		if inputs[i].CaseID != "" {
			resolvedCase, caseErr := t.services.Cases.Get(ctx, inputs[i].CaseID)
			if caseErr != nil {
				return tool.ErrorResult(fmt.Errorf("case_id %q: %w", inputs[i].CaseID, caseErr)), nil
			}
			inputs[i].CaseID = resolvedCase.ID
		}
	}
	written, err := t.services.Alerts.Write(ctx, inputs)
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	ids := make([]string, 0, len(written))
	linkErrors := []string{}
	for i, item := range written {
		ids = append(ids, item.ID)
		if i < len(inputs) && inputs[i].CaseID != "" {
			if _, _, err := t.services.Cases.Link(ctx, inputs[i].CaseID, "alert", item.ID, caseActor(tc)); err != nil {
				linkErrors = append(linkErrors, err.Error())
			}
		}
	}
	out := map[string]any{"count": len(written), "ids": ids, "items": written}
	if len(linkErrors) > 0 {
		out["link_errors"] = linkErrors
	}
	return objectResult(out), nil
}
