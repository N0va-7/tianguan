package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"tianguan/internal/tool"
)

type Engine struct {
	Store           *Store
	Tools           *tool.Registry
	WorkDir         string
	AskLLM          LLMCaller
	Resolve         func(id string) (*Workflow, error)
	Emit            func(workflowID, runID, typ string, data map[string]any)
	HTTPClient      *http.Client
	ToolOutputBytes int
	Runtime         any
}

type activation struct {
	inputs map[string]any
	edge   Edge
}

type nodeExecution struct {
	outputs map[string]any
	payload map[string]any
	stdout  string
}

func (e *Engine) Run(ctx context.Context, wf *Workflow, runID string, initial map[string]any) (map[string]any, error) {
	return e.runDepth(ctx, wf, runID, initial, 0)
}

func (e *Engine) runDepth(ctx context.Context, wf *Workflow, runID string, initial map[string]any, depth int) (map[string]any, error) {
	if depth > 4 {
		return nil, fmt.Errorf("subworkflow recursion depth exceeded")
	}
	if initial == nil {
		initial = map[string]any{}
	}
	order, err := topoOrder(wf)
	if err != nil {
		return nil, err
	}
	nodes := map[string]Node{}
	outgoing := map[string][]Edge{}
	for _, node := range wf.Nodes {
		nodes[node.ID] = node
	}
	for _, edge := range wf.Edges {
		outgoing[edge.From] = append(outgoing[edge.From], edge)
	}
	for id := range outgoing {
		sort.SliceStable(outgoing[id], func(i, j int) bool {
			if outgoing[id][i].Order == outgoing[id][j].Order {
				return outgoing[id][i].To < outgoing[id][j].To
			}
			return outgoing[id][i].Order < outgoing[id][j].Order
		})
	}

	incoming := map[string][]activation{}
	seq := 0
	terminals := []map[string]any{}
	for _, nodeID := range order {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		node := nodes[nodeID]
		acts := incoming[nodeID]
		if nodeID == wf.Start {
			acts = []activation{{inputs: deepCopyMap(initial)}}
		}
		if len(acts) == 0 {
			continue
		}
		if node.Join && nodeID != wf.Start {
			acts = []activation{{inputs: mergeActivations(acts)}}
		}
		for _, act := range acts {
			seq++
			runSeq := seq
			started := time.Now()
			e.emitNode(wf, runID, node.ID, runSeq, "running", 0, "")
			exec, err := e.executeNode(ctx, wf, node, act.inputs, runID, depth, stringMapValue(initial, "case_id"))
			duration := time.Since(started).Milliseconds()
			status := "success"
			errText := ""
			if err != nil {
				status = "error"
				errText = err.Error()
			}
			if e.Store != nil {
				nr := NodeRun{RunID: runID, NodeID: node.ID, Seq: runSeq, Status: status, Inputs: act.inputs, Stdout: execStdout(exec), Error: errText, DurationMS: duration}
				if exec != nil {
					nr.Outputs = exec.outputs
				}
				if storeErr := e.Store.AddNodeRun(nr); storeErr != nil && err == nil {
					err = fmt.Errorf("persist node run: %w", storeErr)
					errText = err.Error()
				}
			}
			e.emitNode(wf, runID, node.ID, runSeq, status, duration, errText)
			if err != nil {
				return nil, fmt.Errorf("node %s: %w", node.ID, err)
			}

			activated, err := propagate(node, exec.payload, outgoing[node.ID])
			if err != nil {
				return nil, fmt.Errorf("node %s outgoing edge: %w", node.ID, err)
			}
			if len(activated) == 0 {
				terminals = append(terminals, deepCopyMap(exec.payload))
				continue
			}
			for target, additions := range activated {
				incoming[target] = append(incoming[target], additions...)
			}
		}
	}
	if len(terminals) == 0 {
		return map[string]any{}, nil
	}
	if len(terminals) == 1 {
		return terminals[0], nil
	}
	return map[string]any{"terminals": terminals}, nil
}

func execStdout(exec *nodeExecution) string {
	if exec == nil {
		return ""
	}
	return exec.stdout
}

func stringMapValue(m map[string]any, key string) string {
	if value, ok := m[key].(string); ok {
		return value
	}
	return ""
}

func (e *Engine) executeNode(ctx context.Context, wf *Workflow, node Node, inputs map[string]any, runID string, depth int, caseID string) (*nodeExecution, error) {
	timeout := time.Duration(node.TimeoutS) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	nodeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	inputs = deepCopyMap(inputs)
	switch node.Type {
	case "starlark":
		res, err := ExecuteStarlark(nodeCtx, node.Code, inputs, e.callTool(wf, runID, caseID), e.AskLLM)
		if res == nil {
			res = &StarlarkResult{}
		}
		if err != nil {
			return &nodeExecution{outputs: res.Outputs, stdout: res.Stdout}, err
		}
		payload := mergeMaps(inputs, res.Outputs)
		return &nodeExecution{outputs: res.Outputs, payload: payload, stdout: res.Stdout}, nil
	case "tool":
		rendered, err := RenderTemplates(node.ToolArgs, inputs)
		if err != nil {
			return nil, err
		}
		args, _ := rendered.(map[string]any)
		res, err := e.callTool(wf, runID, caseID)(nodeCtx, node.ToolName, args)
		if err != nil {
			return nil, err
		}
		if !res.Success {
			return nil, fmt.Errorf("tool %s failed: %s", node.ToolName, res.Error)
		}
		key := node.OutputKey
		if key == "" {
			key = "result"
		}
		value := res.Obj
		if value == nil {
			value = res.Output
		}
		outputs := map[string]any{key: value}
		return &nodeExecution{outputs: outputs, payload: mergeMaps(inputs, outputs)}, nil
	case "llm":
		rendered, err := RenderTemplates(node.Prompt, inputs)
		if err != nil {
			return nil, err
		}
		prompt, _ := rendered.(string)
		if e.AskLLM == nil {
			return nil, fmt.Errorf("LLM provider is unavailable")
		}
		text, err := e.AskLLM(nodeCtx, prompt, node.Provider, node.Model)
		if err != nil {
			return nil, err
		}
		key := node.OutputKey
		if key == "" {
			key = "result"
		}
		outputs := map[string]any{key: text}
		return &nodeExecution{outputs: outputs, payload: mergeMaps(inputs, outputs)}, nil
	case "http_request":
		outputs, err := e.executeHTTP(nodeCtx, node, inputs)
		if err != nil {
			return nil, err
		}
		return &nodeExecution{outputs: outputs, payload: mergeMaps(inputs, outputs)}, nil
	case "branch":
		if _, ok := inputs[node.SelectKey]; !ok {
			return nil, fmt.Errorf("branch select_key %q is missing", node.SelectKey)
		}
		return &nodeExecution{outputs: map[string]any{}, payload: inputs}, nil
	case "loop":
		value, ok := inputs[node.SelectKey]
		if !ok {
			return nil, fmt.Errorf("loop select_key %q is missing", node.SelectKey)
		}
		items, ok := value.([]any)
		if !ok {
			return nil, fmt.Errorf("loop select_key %q must be an array", node.SelectKey)
		}
		return &nodeExecution{outputs: map[string]any{"_loop_count": len(items)}, payload: inputs}, nil
	case "subworkflow":
		childInputs, err := subworkflowInputs(node, inputs)
		if err != nil {
			return nil, err
		}
		if _, ok := childInputs["case_id"]; !ok && caseID != "" {
			childInputs["case_id"] = caseID
		}
		if e.Resolve == nil {
			return nil, fmt.Errorf("subworkflow resolver is unavailable")
		}
		child, err := e.Resolve(node.WorkflowID)
		if err != nil {
			return nil, err
		}
		if node.WorkflowID == EffectiveID(wf) {
			return nil, fmt.Errorf("recursive subworkflow %q is not allowed", node.WorkflowID)
		}
		childEngine := *e
		childEngine.Store = nil // nested execution is represented by the parent subworkflow node in M4
		childEngine.Emit = nil
		result, err := childEngine.runDepth(nodeCtx, child, runID, childInputs, depth+1)
		if err != nil {
			return nil, err
		}
		key := node.OutputKey
		if key == "" {
			key = "result"
		}
		outputs := map[string]any{key: result}
		return &nodeExecution{outputs: outputs, payload: mergeMaps(inputs, outputs)}, nil
	case "python":
		return nil, fmt.Errorf("python nodes are a P1 escape hatch and are not implemented in M4")
	case "logic":
		return nil, fmt.Errorf("logic nodes are a P1 escape hatch and are not implemented in M4")
	default:
		return nil, fmt.Errorf("unsupported node type %q", node.Type)
	}
}

func (e *Engine) callTool(wf *Workflow, runID string, caseID string) ToolCaller {
	return func(ctx context.Context, name string, args map[string]any) (*tool.Result, error) {
		if e.Tools == nil {
			return nil, fmt.Errorf("tool registry is unavailable")
		}
		t, ok := e.Tools.Get(name)
		if !ok {
			return nil, fmt.Errorf("unknown tool %q", name)
		}
		if err := tool.ValidateArgs(t.Schema(), args); err != nil {
			return nil, err
		}
		mode := tool.PermissionMode(wf.PermissionMode)
		if mode == "" {
			mode = tool.ModeAcceptEdits
		}
		perm, err := tool.NewPermissionChecker(mode, nil, nil, true)
		if err != nil {
			return nil, err
		}
		if ok, reason := perm.Permitted(t.Info()); !ok {
			return &tool.Result{Success: false, Error: reason}, nil
		}
		var runCaseID *string
		if caseID != "" {
			runCaseID = &caseID
		}
		toolCtx := &tool.Context{SessionID: runID, AgentName: "workflow", CaseID: runCaseID, WorkDir: e.WorkDir, Perm: perm, Runtime: e.Runtime}
		res, err := t.Execute(ctx, toolCtx, args)
		if err != nil {
			return nil, err
		}
		if res == nil {
			return nil, fmt.Errorf("tool %s returned nil result", name)
		}
		limit := e.ToolOutputBytes
		if limit <= 0 {
			limit = 51200
		}
		if text, ok := res.Output.(string); ok {
			res.Output = tool.Truncate(text, limit)
		}
		return res, nil
	}
}

func (e *Engine) executeHTTP(ctx context.Context, node Node, inputs map[string]any) (map[string]any, error) {
	renderedURL, err := RenderTemplates(node.URL, inputs)
	if err != nil {
		return nil, err
	}
	url, _ := renderedURL.(string)
	renderedBody, err := RenderTemplates(node.Body, inputs)
	if err != nil {
		return nil, err
	}
	var body io.Reader
	if renderedBody != nil {
		switch b := renderedBody.(type) {
		case string:
			body = strings.NewReader(b)
		default:
			data, err := json.Marshal(b)
			if err != nil {
				return nil, err
			}
			body = bytes.NewReader(data)
		}
	}
	method := strings.ToUpper(node.Method)
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	if renderedBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, raw := range node.Headers {
		rendered, err := RenderTemplates(raw, inputs)
		if err != nil {
			return nil, err
		}
		if s, ok := rendered.(string); ok {
			req.Header.Set(key, s)
		}
	}
	client := e.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	text := string(data)
	var decoded any
	if json.Unmarshal(data, &decoded) != nil {
		decoded = nil
	}
	key := node.ResponseKey
	if key == "" {
		key = "response"
	}
	headers := map[string]any{}
	for k, values := range resp.Header {
		if len(values) == 1 {
			headers[k] = values[0]
		} else {
			arr := make([]any, len(values))
			for i, v := range values {
				arr[i] = v
			}
			headers[k] = arr
		}
	}
	return map[string]any{key: map[string]any{
		"status_code": resp.StatusCode,
		"status":      resp.Status,
		"headers":     headers,
		"body":        text,
		"json":        decoded,
	}}, nil
}

func subworkflowInputs(node Node, inputs map[string]any) (map[string]any, error) {
	out := map[string]any{}
	for upstream, downstream := range node.InputsMapping {
		value, ok := lookupRef(inputs, upstream)
		if !ok {
			return nil, fmt.Errorf("subworkflow inputs_mapping reference %q is missing", upstream)
		}
		out[downstream] = value
	}
	for k, v := range node.InputsConst {
		out[k] = v
	}
	rendered, err := RenderTemplates(node.Inputs, inputs)
	if err != nil {
		return nil, err
	}
	if renderedMap, ok := rendered.(map[string]any); ok {
		for k, v := range renderedMap {
			out[k] = v
		}
	} else if rendered != nil {
		return nil, fmt.Errorf("subworkflow inputs must render to an object")
	}
	return out, nil
}

func propagate(node Node, payload map[string]any, edges []Edge) (map[string][]activation, error) {
	out := map[string][]activation{}
	add := func(edge Edge, edgePayload map[string]any) error {
		mapped, err := mapEdgePayload(edgePayload, edge)
		if err != nil {
			return err
		}
		out[edge.To] = append(out[edge.To], activation{inputs: mapped, edge: edge})
		return nil
	}
	if node.Type == "branch" {
		selected := labelValue(payload[node.SelectKey])
		matched := []Edge{}
		for _, edge := range edges {
			if edge.Label == selected {
				matched = append(matched, edge)
			}
		}
		if len(matched) == 0 {
			for _, edge := range edges {
				if edge.Label == "" {
					matched = append(matched, edge)
				}
			}
		}
		for _, edge := range matched {
			if err := add(edge, payload); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	if node.Type == "loop" {
		value, ok := payload[node.SelectKey]
		if !ok {
			return nil, fmt.Errorf("loop select_key %q is missing", node.SelectKey)
		}
		items, ok := value.([]any)
		if !ok {
			return nil, fmt.Errorf("loop select_key %q must be an array", node.SelectKey)
		}
		for i, item := range items {
			iterPayload := deepCopyMap(payload)
			iterPayload[node.SelectKey] = item
			iterPayload["_item"] = item
			iterPayload["_loop_index"] = int64(i)
			for _, edge := range edges {
				if err := add(edge, iterPayload); err != nil {
					return nil, err
				}
			}
		}
		return out, nil
	}
	for _, edge := range edges {
		if err := add(edge, payload); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func mapEdgePayload(payload map[string]any, edge Edge) (map[string]any, error) {
	out := map[string]any{}
	for upstream, downstream := range edge.Mapping {
		value, ok := lookupRef(payload, upstream)
		if !ok {
			return nil, fmt.Errorf("edge %s -> %s mapping key %q is missing", edge.From, edge.To, upstream)
		}
		out[downstream] = value
	}
	for key, value := range edge.Const {
		out[key] = value
	}
	return out, nil
}

func labelValue(v any) string {
	switch x := v.(type) {
	case bool:
		if x {
			return "true"
		}
		return "false"
	case string:
		return x
	case nil:
		return ""
	case float64:
		data, _ := json.Marshal(x)
		return string(data)
	case int64:
		return fmt.Sprint(x)
	default:
		return fmt.Sprint(x)
	}
}

func mergeActivations(acts []activation) map[string]any {
	sort.SliceStable(acts, func(i, j int) bool {
		if acts[i].edge.From == acts[j].edge.From {
			return acts[i].edge.Order < acts[j].edge.Order
		}
		return acts[i].edge.From < acts[j].edge.From
	})
	out := map[string]any{}
	for _, act := range acts {
		for k, v := range act.inputs {
			out[k] = v
		}
	}
	return out
}

func topoOrder(wf *Workflow) ([]string, error) {
	indegree := map[string]int{}
	out := map[string][]string{}
	for _, node := range wf.Nodes {
		indegree[node.ID] = 0
	}
	for _, edge := range wf.Edges {
		indegree[edge.To]++
		out[edge.From] = append(out[edge.From], edge.To)
	}
	queue := make([]string, 0, len(indegree))
	for id, degree := range indegree {
		if degree == 0 {
			queue = append(queue, id)
		}
	}
	// Put start first when possible; the rest is lexicographically deterministic.
	sort.Slice(queue, func(i, j int) bool {
		if queue[i] == wf.Start {
			return true
		}
		if queue[j] == wf.Start {
			return false
		}
		return queue[i] < queue[j]
	})
	order := []string{}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		order = append(order, id)
		next := out[id]
		sort.Strings(next)
		for _, to := range next {
			indegree[to]--
			if indegree[to] == 0 {
				queue = append(queue, to)
			}
		}
	}
	if len(order) != len(wf.Nodes) {
		return nil, fmt.Errorf("workflow graph has a cycle")
	}
	return order, nil
}

func deepCopyMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = deepCopyValue(v)
	}
	return out
}

func deepCopyValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return deepCopyMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = deepCopyValue(item)
		}
		return out
	default:
		return v
	}
}

func mergeMaps(base, overlay map[string]any) map[string]any {
	out := deepCopyMap(base)
	for k, v := range overlay {
		out[k] = v
	}
	return out
}

func (e *Engine) emitNode(wf *Workflow, runID, nodeID string, seq int, status string, duration int64, errText string) {
	if e.Emit == nil {
		return
	}
	data := map[string]any{"run_id": runID, "workflow_id": EffectiveID(wf), "node_id": nodeID, "seq": seq, "status": status, "duration_ms": duration}
	if errText != "" {
		data["error"] = errText
	}
	e.Emit(EffectiveID(wf), runID, "workflow.node", data)
}

// TestNode executes one node outside the trigger/execution history path. It is
// the playbook-development debugger exposed by POST /workflow/test-node.
func (e *Engine) TestNode(ctx context.Context, wf *Workflow, nodeID string, inputs map[string]any) (*TestNodeResult, error) {
	var node *Node
	for i := range wf.Nodes {
		if wf.Nodes[i].ID == nodeID {
			node = &wf.Nodes[i]
			break
		}
	}
	if node == nil {
		return nil, fmt.Errorf("node %q not found", nodeID)
	}
	if inputs == nil {
		inputs = map[string]any{}
	}
	started := time.Now()
	exec, err := e.executeNode(ctx, wf, *node, inputs, "test-node", 0, stringMapValue(inputs, "case_id"))
	res := &TestNodeResult{DurationMS: time.Since(started).Milliseconds()}
	if exec != nil {
		res.Outputs = exec.outputs
		res.Stdout = exec.stdout
	}
	if err != nil {
		res.Error = err.Error()
	}
	return res, nil
}
