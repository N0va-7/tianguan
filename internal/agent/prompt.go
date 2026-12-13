package agent

import (
	"fmt"
	"sort"
	"strings"
)

type DelegationTrigger struct {
	Domain  string
	Trigger string
}

// BuildSystemPrompt renders the static agent prompt plus runtime-discovered
// delegation candidates. This is intentionally deterministic: delegation
// tables are part of the model contract and must not flap with map iteration.
func BuildSystemPrompt(def *Definition, registry *Registry) string {
	prompt := def.PromptText
	if prompt == "" {
		prompt = def.Prompt
	}
	base := fmt.Sprintf("你是 %s(%s)。%s\n\n%s", def.Name, def.DisplayName, def.Description, prompt)
	if def.Mode != "primary" || registry == nil {
		return base
	}
	candidates := registry.Delegatable()
	if len(candidates) == 0 {
		return base
	}

	var b strings.Builder
	b.WriteString(strings.TrimRight(base, "\n"))
	b.WriteString(`

## 委派能力 Delegation

当任务匹配下表的领域或触发信号时，使用 ` + "`delegate_task`" + ` 委派给对应 subagent。不要假装已经委派；必须实际调用工具。

| Domain | Delegate To | Trigger |
|--------|-------------|---------|
`)
	for _, candidate := range candidates {
		triggers := candidate.Triggers()
		if len(triggers) == 0 {
			triggers = []DelegationTrigger{{Domain: candidate.Name, Trigger: candidate.Description}}
		}
		for _, trigger := range triggers {
			fmt.Fprintf(&b, "| %s | `%s` | %s |\n", cleanTableCell(trigger.Domain), candidate.Name, cleanTableCell(trigger.Trigger))
		}
	}
	b.WriteString(`
委派时遵守:
- ` + "`task`" + ` 必须是原子目标，包含明确交付物和成功标准。
- ` + "`context`" + ` 必须携带相关证据、约束、已知事实和禁止事项；subagent 看不到父会话历史。
- 告警研判、IOC 关联、攻击路径推断或需要正式 verdict 的请求，优先委派 ` + "`triage-analyst`" + `。
- 如果任务证据已经在用户请求中给出，直接委派；除非用户明确提到本地文件、代码或证据路径，不要先做本地文件搜索/命令探索。
- 对单个事实性问题或用户明确要求直接回答的问题，可以直接处理，不必强行委派。
- 委派结果返回后，核实其是否满足任务目标，再向用户汇总结论并注明关键不确定性。
`)
	return b.String()
}

func cleanTableCell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	return strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
}

// Delegatable returns deterministic delegation candidates. Primary agents are
// orchestration entry points and are never offered as child workers.
func (r *Registry) Delegatable() []*Definition {
	out := make([]*Definition, 0)
	for _, def := range r.defs {
		if def.Delegatable && def.Mode != "primary" {
			out = append(out, def)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Triggers extracts metadata.triggers without making the YAML schema closed to
// future metadata extensions.
func (d *Definition) Triggers() []DelegationTrigger {
	if d == nil || d.Metadata == nil {
		return nil
	}
	raw, ok := d.Metadata["triggers"]
	if !ok {
		return nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]DelegationTrigger, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		domain, _ := m["domain"].(string)
		trigger, _ := m["trigger"].(string)
		if domain != "" || trigger != "" {
			out = append(out, DelegationTrigger{Domain: domain, Trigger: trigger})
		}
	}
	return out
}
