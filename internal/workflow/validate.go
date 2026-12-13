package workflow

import (
	"fmt"
	"net"
	"regexp"
	"sort"
	"strings"

	"github.com/robfig/cron/v3"
	"go.starlark.net/syntax"
)

var workflowNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// Validate checks the static workflow.json contract from SPEC §5.1. It returns
// all problems it can find rather than stopping at the first schema error.
func Validate(w *Workflow) []string {
	errs := []string{}
	if w == nil {
		return []string{"workflow is null"}
	}
	if w.Name == "" {
		errs = append(errs, "name is required")
	} else if !workflowNameRE.MatchString(w.Name) {
		errs = append(errs, "name must match ^[a-z][a-z0-9-]*$")
	}
	if w.ID != "" && !workflowNameRE.MatchString(w.ID) {
		errs = append(errs, "id must match ^[a-z][a-z0-9-]*$")
	}
	if isReservedWorkflowID(EffectiveID(w)) {
		errs = append(errs, fmt.Sprintf("workflow id %q is reserved by the HTTP API", EffectiveID(w)))
	}
	nodes := map[string]Node{}
	for _, node := range w.Nodes {
		if node.ID == "" {
			errs = append(errs, "node id is required")
			continue
		}
		if _, exists := nodes[node.ID]; exists {
			errs = append(errs, fmt.Sprintf("node %q is duplicated", node.ID))
			continue
		}
		nodes[node.ID] = node
		if err := validateNode(node); err != nil {
			errs = append(errs, err...)
		}
	}
	if w.Start == "" {
		errs = append(errs, "start is required")
	} else if _, ok := nodes[w.Start]; !ok {
		errs = append(errs, fmt.Sprintf("start node %q does not exist", w.Start))
	}

	incoming := map[string][]Edge{}
	outgoing := map[string][]Edge{}
	for i, edge := range w.Edges {
		if _, ok := nodes[edge.From]; !ok {
			errs = append(errs, fmt.Sprintf("edge %d from %q does not exist", i, edge.From))
		}
		if _, ok := nodes[edge.To]; !ok {
			errs = append(errs, fmt.Sprintf("edge %d to %q does not exist", i, edge.To))
		}
		if len(edge.Mapping) == 0 {
			errs = append(errs, fmt.Sprintf("edge %s -> %s mapping must be non-empty", edge.From, edge.To))
		}
		incoming[edge.To] = append(incoming[edge.To], edge)
		outgoing[edge.From] = append(outgoing[edge.From], edge)
	}
	for _, node := range w.Nodes {
		if node.Type != "branch" && node.Type != "loop" {
			continue
		}
		empty := 0
		for _, edge := range outgoing[node.ID] {
			if edge.Label == "" {
				empty++
			}
		}
		if empty > 1 {
			errs = append(errs, fmt.Sprintf("%s node %q has more than one empty-label edge", node.Type, node.ID))
		}
	}
	for _, node := range w.Nodes {
		inc := incoming[node.ID]
		if len(inc) <= 1 || node.Join {
			continue
		}
		if !mutuallyExclusive(inc, nodes) {
			errs = append(errs, fmt.Sprintf("node %q has multiple non-exclusive incoming edges and must set join=true", node.ID))
		}
	}
	if cycle := findCycle(w); cycle != "" {
		errs = append(errs, "workflow graph must be a DAG: "+cycle)
	}
	availableInputs := map[string]map[string]bool{}
	for to, edges := range incoming {
		keys := map[string]bool{}
		for _, edge := range edges {
			for _, downstream := range edge.Mapping {
				keys[downstream] = true
			}
			for key := range edge.Const {
				keys[key] = true
			}
		}
		availableInputs[to] = keys
	}
	for _, node := range w.Nodes {
		if node.ID == w.Start {
			continue // start inputs are caller-supplied and intentionally open
		}
		errs = append(errs, validateNodeTemplates(node, availableInputs[node.ID])...)
	}
	for i, trig := range w.Triggers {
		switch trig.Type {
		case "manual", "webhook":
		case "syslog":
			if err := validateSyslogTrigger(trig.Listen, trig.Protocol, trig.Format); err != nil {
				errs = append(errs, fmt.Sprintf("trigger %d syslog %v", i, err))
			}
		case "cron":
			if strings.TrimSpace(trig.Schedule) == "" {
				errs = append(errs, fmt.Sprintf("trigger %d cron schedule is required", i))
			} else if _, err := cron.ParseStandard(trig.Schedule); err != nil {
				errs = append(errs, fmt.Sprintf("trigger %d cron schedule %q is invalid: %v", i, trig.Schedule, err))
			}
		case "":
			errs = append(errs, fmt.Sprintf("trigger %d type is required", i))
		default:
			errs = append(errs, fmt.Sprintf("trigger %d has unknown type %q", i, trig.Type))
		}
	}
	return errs
}

func validateSyslogTrigger(listen, protocol, format string) error {
	if strings.TrimSpace(listen) == "" {
		return fmt.Errorf("listen is required")
	}
	if _, _, err := net.SplitHostPort(listen); err != nil {
		return fmt.Errorf("listen must be host:port: %v", err)
	}
	switch strings.ToLower(protocol) {
	case "", "udp", "tcp":
	default:
		return fmt.Errorf("protocol must be udp|tcp")
	}
	switch strings.ToLower(format) {
	case "", "auto", "raw", "rfc3164", "rfc5424":
	default:
		return fmt.Errorf("format must be auto|raw|rfc3164|rfc5424")
	}
	return nil
}

func validateNode(node Node) []string {
	errs := []string{}
	need := func(field, what string) {
		if field == "" {
			errs = append(errs, fmt.Sprintf("node %q type %s requires %s", node.ID, node.Type, what))
		}
	}
	switch node.Type {
	case "starlark":
		need(node.Code, "code")
		if node.Code != "" {
			if _, err := starlarkFileOptions().Parse(node.ID+".star", node.Code, 0); err != nil {
				errs = append(errs, fmt.Sprintf("node %q starlark compile: %v", node.ID, err))
			}
		}
	case "python":
		need(node.Code, "code")
	case "tool":
		need(node.ToolName, "tool_name")
	case "llm":
		need(node.Prompt, "prompt")
	case "http_request":
		need(node.Method, "method")
		need(node.URL, "url")
	case "subworkflow":
		need(node.WorkflowID, "workflow_id")
	case "branch", "loop":
		need(node.SelectKey, "select_key")
	case "logic":
		// P1 escape hatch; accepted in schema but not executable in M4.
	default:
		errs = append(errs, fmt.Sprintf("node %q has unknown type %q", node.ID, node.Type))
	}
	return errs
}

func mutuallyExclusive(edges []Edge, nodes map[string]Node) bool {
	if len(edges) <= 1 {
		return true
	}
	from := edges[0].From
	source, ok := nodes[from]
	if !ok || (source.Type != "branch" && source.Type != "loop") {
		return false
	}
	labels := map[string]bool{}
	for _, edge := range edges {
		if edge.From != from || labels[edge.Label] {
			return false
		}
		labels[edge.Label] = true
	}
	return true
}

func findCycle(w *Workflow) string {
	out := map[string][]string{}
	for _, edge := range w.Edges {
		out[edge.From] = append(out[edge.From], edge.To)
	}
	state := map[string]int{}
	stack := []string{}
	var cycle string
	var visit func(string) bool
	visit = func(id string) bool {
		if state[id] == 1 {
			cycle = strings.Join(append(stack, id), " -> ")
			return true
		}
		if state[id] == 2 {
			return false
		}
		state[id] = 1
		stack = append(stack, id)
		for _, next := range out[id] {
			if visit(next) {
				return true
			}
		}
		stack = stack[:len(stack)-1]
		state[id] = 2
		return false
	}
	ids := make([]string, 0, len(w.Nodes))
	for _, n := range w.Nodes {
		ids = append(ids, n.ID)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if visit(id) {
			return cycle
		}
	}
	return ""
}

func validateNodeTemplates(node Node, available map[string]bool) []string {
	errs := []string{}
	checkValue := func(v any, field string) {
		walkTemplateStrings(v, field, func(path, text string) {
			if strings.Contains(text, "${") && !strings.Contains(text, "}") {
				errs = append(errs, fmt.Sprintf("node %q %s has an unterminated ${} reference", node.ID, path))
			}
			if strings.Contains(text, "{{") && !strings.Contains(text, "}}") {
				errs = append(errs, fmt.Sprintf("node %q %s has an unterminated {{}} reference", node.ID, path))
			}
			refs := append(templateRefs(dollarRefRE, text), templateRefs(mustacheRE, text)...)
			for _, ref := range refs {
				root := strings.Split(ref, ".")[0]
				if !available[root] {
					errs = append(errs, fmt.Sprintf("node %q %s references missing input %q", node.ID, path, ref))
				}
			}
		})
	}
	checkValue(node.ToolArgs, "tool_args")
	checkValue(node.Prompt, "prompt")
	checkValue(node.URL, "url")
	checkValue(node.Headers, "headers")
	checkValue(node.Body, "body")
	checkValue(node.Inputs, "inputs")
	return errs
}

func templateRefs(re *regexp.Regexp, text string) []string {
	matches := re.FindAllStringSubmatch(text, -1)
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		if len(match) > 1 {
			out = append(out, strings.TrimSpace(match[1]))
		}
	}
	return out
}

func walkTemplateStrings(v any, path string, visit func(path, text string)) {
	switch x := v.(type) {
	case string:
		visit(path, x)
	case map[string]any:
		for key, item := range x {
			walkTemplateStrings(item, path+"."+key, visit)
		}
	case []any:
		for i, item := range x {
			walkTemplateStrings(item, fmt.Sprintf("%s[%d]", path, i), visit)
		}
	}
}

func isReservedWorkflowID(id string) bool {
	switch id {
	case "run", "validate", "test-node", "listeners":
		return true
	default:
		return false
	}
}

func EffectiveID(w *Workflow) string {
	if w.ID != "" {
		return w.ID
	}
	return w.Name
}

func starlarkFileOptions() *syntax.FileOptions {
	return syntax.LegacyFileOptions()
}
