package runtime

import (
	"context"
	"fmt"

	"tianguan/internal/tool"
)

func (s *Services) registerSkillTools() error {
	for _, t := range []tool.Tool{skillListTool{services: s}, skillLoadTool{services: s}} {
		if err := s.Tools.Register(t); err != nil {
			return err
		}
	}
	return nil
}

type skillListTool struct{ services *Services }

func (skillListTool) Info() tool.Info {
	return tool.Info{Name: "skill_list", Description: "List installed and embedded skills with dependency health; does not load their instructions.", Category: "skill", Permission: "safe"}
}
func (skillListTool) Schema() map[string]any { return objectSchema(map[string]any{}, nil) }
func (t skillListTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	items, err := t.services.Skills.List()
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	return objectResult(map[string]any{"items": items, "total": len(items)}), nil
}

type skillLoadTool struct{ services *Services }

func (skillLoadTool) Info() tool.Info {
	return tool.Info{Name: "skill_load", Description: "Load a SKILL.md instruction body, or one of its reference/script files, into the current agent context.", Category: "skill", Permission: "safe"}
}
func (skillLoadTool) Schema() map[string]any {
	return objectSchema(map[string]any{
		"name": stringProp("skill name"), "reference": stringProp("optional exact reference/script path such as references/foo.md"),
	}, []string{"name"})
}
func (t skillLoadTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	name := stringArg(args, "name")
	if name == "" {
		return tool.ErrorResult(fmt.Errorf("name is required")), nil
	}
	item, err := t.services.Skills.Get(name)
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	out := map[string]any{
		"name": item.Name, "description": item.Description, "group": item.Group,
		"required": item.Required, "missing_required": item.MissingRequired,
		"source": item.Source, "references": item.References, "scripts": item.Scripts,
	}
	if ref := stringArg(args, "reference"); ref != "" {
		content, err := item.Reference(ref)
		if err != nil {
			return tool.ErrorResult(err), nil
		}
		out["reference"] = ref
		out["content"] = content
		return objectResult(out), nil
	}
	out["body"] = item.Body
	return objectResult(out), nil
}
