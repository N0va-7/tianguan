package runtime

import (
	"context"
	"encoding/json"
	"fmt"

	"tianguan/internal/kase"
	"tianguan/internal/tool"
)

func caseActor(tc *tool.Context) string {
	if tc == nil {
		return "user:local"
	}
	if tc.AgentName == "workflow" {
		return "workflow:" + tc.SessionID
	}
	if tc.AgentName != "" {
		return "agent:" + tc.AgentName
	}
	return "user:local"
}

func stringSliceArg(args map[string]any, key string) []string {
	out := []string{}
	switch v := args[key].(type) {
	case []string:
		out = append(out, v...)
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func caseIDForCall(args map[string]any, tc *tool.Context) string {
	if id := stringArg(args, "case_id"); id != "" {
		return id
	}
	if tc != nil && tc.CaseID != nil {
		return *tc.CaseID
	}
	return ""
}

func parseCaseLinksArg(args map[string]any) ([]kase.Link, error) {
	raw, ok := args["links"]
	if !ok || raw == nil {
		return nil, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var links []kase.Link
	if err := json.Unmarshal(data, &links); err != nil {
		return nil, fmt.Errorf("links must be an array of {kind,ref_id}: %w", err)
	}
	return links, nil
}

func (s *Services) registerCaseTools() error {
	for _, t := range []tool.Tool{
		caseCreateTool{services: s}, caseUpdateTool{services: s}, caseSearchTool{services: s}, caseCommentTool{services: s}, caseLinkTool{services: s},
	} {
		if err := s.Tools.Register(t); err != nil {
			return err
		}
	}
	return nil
}

type caseCreateTool struct{ services *Services }

func (caseCreateTool) Info() tool.Info {
	return tool.Info{Name: "case_create", Description: "Create an investigation case and optionally link alerts/sessions/workflow runs/ssh audit entries.", Category: "case", Permission: "edit"}
}
func (caseCreateTool) Schema() map[string]any {
	return objectSchema(map[string]any{
		"title": stringProp("case title"), "severity": stringProp("critical|high|medium|low|info"), "summary": stringProp("markdown summary"),
		"tags":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"links": map[string]any{"type": "array", "description": "objects with kind alert|session|workflow_run|ssh_audit and ref_id"},
	}, []string{"title"})
}
func (t caseCreateTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	links, err := parseCaseLinksArg(args)
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	details, err := t.services.Cases.Create(ctx, kase.Input{Title: stringArg(args, "title"), Severity: stringArg(args, "severity"), Summary: stringArg(args, "summary"), Tags: stringSliceArg(args, "tags"), Links: links}, caseActor(tc))
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	return objectResult(details), nil
}

type caseUpdateTool struct{ services *Services }

func (caseUpdateTool) Info() tool.Info {
	return tool.Info{Name: "case_update", Description: "Update case title/status/severity/summary/tags.", Category: "case", Permission: "edit"}
}
func (caseUpdateTool) Schema() map[string]any {
	return objectSchema(map[string]any{
		"case_id": stringProp("case id; optional when the session is already case-linked"), "title": stringProp("new title"),
		"status": stringProp("open|investigating|resolved|false_positive"), "severity": stringProp("critical|high|medium|low|info"),
		"summary": stringProp("new markdown summary"), "tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	}, nil)
}
func (t caseUpdateTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	caseID := caseIDForCall(args, tc)
	if caseID == "" {
		return tool.ErrorResult(fmt.Errorf("case_id is required")), nil
	}
	patch := kase.Patch{}
	if value, ok := args["title"].(string); ok {
		patch.Title = &value
	}
	if value, ok := args["status"].(string); ok {
		patch.Status = &value
	}
	if value, ok := args["severity"].(string); ok {
		patch.Severity = &value
	}
	if value, ok := args["summary"].(string); ok {
		patch.Summary = &value
	}
	if _, ok := args["tags"]; ok {
		tags := stringSliceArg(args, "tags")
		patch.Tags = &tags
	}
	updated, err := t.services.Cases.Update(ctx, caseID, patch, caseActor(tc))
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	return objectResult(updated), nil
}

type caseSearchTool struct{ services *Services }

func (caseSearchTool) Info() tool.Info {
	return tool.Info{Name: "case_search", Description: "Search investigation cases without invoking an LLM.", Category: "case", Permission: "safe"}
}
func (caseSearchTool) Schema() map[string]any {
	return objectSchema(map[string]any{
		"status": stringProp("open|investigating|resolved|false_positive"), "severity": stringProp("critical|high|medium|low|info"),
		"q": stringProp("substring search in title/summary"), "limit": intProp("maximum cases, default 50"), "offset": intProp("result offset"),
	}, nil)
}
func (t caseSearchTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	items, total, err := t.services.Cases.List(ctx, kase.Filter{Status: stringArg(args, "status"), Severity: stringArg(args, "severity"), Query: stringArg(args, "q"), Limit: intArg(args, "limit", 50), Offset: intArg(args, "offset", 0)})
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	return objectResult(map[string]any{"items": items, "total": total}), nil
}

type caseCommentTool struct{ services *Services }

func (caseCommentTool) Info() tool.Info {
	return tool.Info{Name: "case_comment", Description: "Append a markdown comment/report to a case timeline.", Category: "case", Permission: "edit"}
}
func (caseCommentTool) Schema() map[string]any {
	return objectSchema(map[string]any{
		"case_id": stringProp("case id; optional when the session is already case-linked"), "markdown": stringProp("markdown comment or report"),
	}, []string{"markdown"})
}
func (t caseCommentTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	caseID := caseIDForCall(args, tc)
	if caseID == "" {
		return tool.ErrorResult(fmt.Errorf("case_id is required")), nil
	}
	event, err := t.services.Cases.Comment(ctx, caseID, stringArg(args, "markdown"), caseActor(tc))
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	return objectResult(event), nil
}

type caseLinkTool struct{ services *Services }

func (caseLinkTool) Info() tool.Info {
	return tool.Info{Name: "case_link", Description: "Idempotently link an alert, session, workflow run or ssh audit entry to a case.", Category: "case", Permission: "edit"}
}
func (caseLinkTool) Schema() map[string]any {
	return objectSchema(map[string]any{
		"case_id": stringProp("case id; optional when the session is already case-linked"), "kind": stringProp("alert|session|workflow_run|ssh_audit"), "ref_id": stringProp("linked object id"),
	}, []string{"kind", "ref_id"})
}
func (t caseLinkTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	caseID := caseIDForCall(args, tc)
	if caseID == "" {
		return tool.ErrorResult(fmt.Errorf("case_id is required")), nil
	}
	link, created, err := t.services.Cases.Link(ctx, caseID, stringArg(args, "kind"), stringArg(args, "ref_id"), caseActor(tc))
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	return objectResult(map[string]any{"linked": true, "created": created, "link": link}), nil
}
