package workflow

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	starlarkjson "go.starlark.net/lib/json"
	starlarktime "go.starlark.net/lib/time"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"

	"tianguan/internal/tool"
)

type ToolCaller func(ctx context.Context, name string, args map[string]any) (*tool.Result, error)
type LLMCaller func(ctx context.Context, prompt, provider, model string) (string, error)

type StarlarkResult struct {
	Outputs map[string]any
	Stdout  string
}

// ExecuteStarlark runs one node in a fresh Starlark thread. The only IO escapes
// are explicit tool/llm callbacks supplied by the workflow engine.
func ExecuteStarlark(ctx context.Context, code string, inputs map[string]any, callTool ToolCaller, askLLM LLMCaller) (*StarlarkResult, error) {
	inputValue, err := ToStarlark(inputs)
	if err != nil {
		return nil, err
	}
	inputValue.Freeze()
	outputs := &starlark.Dict{}
	var printMu sync.Mutex
	printLines := []string{}
	printBytes := 0
	const maxStdoutBytes = 64 * 1024
	stdoutTruncated := false
	thread := &starlark.Thread{Name: "workflow-node"}
	thread.SetMaxExecutionSteps(5_000_000)
	thread.Print = func(_ *starlark.Thread, msg string) {
		printMu.Lock()
		if printBytes < maxStdoutBytes {
			remaining := maxStdoutBytes - printBytes
			if len(msg) > remaining {
				msg = msg[:remaining]
				stdoutTruncated = true
			}
			printLines = append(printLines, msg)
			printBytes += len(msg)
		} else {
			stdoutTruncated = true
		}
		printMu.Unlock()
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			thread.Cancel(ctx.Err().Error())
		case <-done:
		}
	}()
	defer close(done)

	predeclared := starlark.StringDict{
		"inputs":  inputValue,
		"outputs": outputs,
		"tool":    toolModule(ctx, callTool),
		"llm":     llmModule(ctx, askLLM),
		"json":    starlarkjson.Module,
		"time":    workflowTimeModule(),
	}
	_, err = starlark.ExecFileOptions(starlarkFileOptions(), thread, "node.star", code, predeclared)
	printMu.Lock()
	stdout := strings.Join(printLines, "\n")
	if stdoutTruncated {
		stdout += "\n[stdout truncated]"
	}
	printMu.Unlock()
	if err != nil {
		return &StarlarkResult{Stdout: stdout}, err
	}
	converted, err := FromStarlark(outputs)
	if err != nil {
		return &StarlarkResult{Stdout: stdout}, err
	}
	out, _ := converted.(map[string]any)
	return &StarlarkResult{Outputs: out, Stdout: stdout}, nil
}

func toolModule(ctx context.Context, caller ToolCaller) *starlarkstruct.Module {
	call := func(safe bool) func(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		return func(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
			if len(args) != 1 {
				return nil, fmt.Errorf("%s: got %d positional arguments, want tool name only", b.Name(), len(args))
			}
			nameValue, ok := args[0].(starlark.String)
			if !ok {
				return nil, fmt.Errorf("%s: tool name must be a string", b.Name())
			}
			toolArgs, err := kwargsToMap(kwargs)
			if err != nil {
				return nil, err
			}
			if caller == nil {
				return nil, fmt.Errorf("tool execution is unavailable")
			}
			res, err := caller(ctx, string(nameValue), toolArgs)
			if err == nil && res == nil {
				err = fmt.Errorf("tool %s returned nil result", string(nameValue))
			}
			if safe {
				out := &starlark.Dict{}
				if err != nil {
					_ = out.SetKey(starlark.String("success"), starlark.False)
					_ = out.SetKey(starlark.String("text"), starlark.String(""))
					_ = out.SetKey(starlark.String("obj"), starlark.None)
					_ = out.SetKey(starlark.String("error"), starlark.String(err.Error()))
					return out, nil
				}
				_ = out.SetKey(starlark.String("success"), starlark.Bool(res.Success))
				text, _ := res.Output.(string)
				_ = out.SetKey(starlark.String("text"), starlark.String(text))
				obj, convErr := ToStarlark(res.Obj)
				if convErr != nil {
					obj = starlark.None
				}
				_ = out.SetKey(starlark.String("obj"), obj)
				_ = out.SetKey(starlark.String("error"), starlark.String(res.Error))
				return out, nil
			}
			if err != nil {
				return nil, err
			}
			if !res.Success {
				return nil, fmt.Errorf("tool %s failed: %s", string(nameValue), res.Error)
			}
			if res.Obj != nil {
				return ToStarlark(res.Obj)
			}
			return ToStarlark(res.Output)
		}
	}
	return &starlarkstruct.Module{Name: "tool", Members: starlark.StringDict{
		"run":      starlark.NewBuiltin("tool.run", call(false)),
		"run_safe": starlark.NewBuiltin("tool.run_safe", call(true)),
	}}
}

func llmModule(ctx context.Context, caller LLMCaller) *starlarkstruct.Module {
	ask := starlark.NewBuiltin("llm.ask", func(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		if len(args) != 1 {
			return nil, fmt.Errorf("llm.ask: got %d positional arguments, want prompt only", len(args))
		}
		promptValue, ok := args[0].(starlark.String)
		if !ok {
			return nil, fmt.Errorf("llm.ask: prompt must be a string")
		}
		model := ""
		provider := ""
		for _, kw := range kwargs {
			key, ok := kw[0].(starlark.String)
			if !ok {
				return nil, fmt.Errorf("llm.ask: keyword names must be strings")
			}
			switch string(key) {
			case "model":
				if kw[1] != starlark.None {
					s, ok := kw[1].(starlark.String)
					if !ok {
						return nil, fmt.Errorf("llm.ask: model must be a string or None")
					}
					model = string(s)
				}
			case "provider":
				if kw[1] != starlark.None {
					s, ok := kw[1].(starlark.String)
					if !ok {
						return nil, fmt.Errorf("llm.ask: provider must be a string or None")
					}
					provider = string(s)
				}
			default:
				return nil, fmt.Errorf("llm.ask: unexpected keyword %s", key)
			}
		}
		if caller == nil {
			return nil, fmt.Errorf("llm execution is unavailable")
		}
		text, err := caller(ctx, string(promptValue), provider, model)
		if err != nil {
			return nil, err
		}
		return starlark.String(text), nil
	})
	return &starlarkstruct.Module{Name: "llm", Members: starlark.StringDict{"ask": ask}}
}

// workflowTimeModule exposes the standard Starlark time module plus the small
// aliases promised by SPEC §5.2: time.parse(...) and time.format(t, layout).
func workflowTimeModule() *starlarkstruct.Module {
	members := starlark.StringDict{}
	for k, v := range starlarktime.Module.Members {
		members[k] = v
	}
	if parse, ok := members["parse_time"]; ok {
		members["parse"] = parse
	}
	members["format"] = starlark.NewBuiltin("time.format", func(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		if len(args) != 2 {
			return nil, fmt.Errorf("time.format: got %d positional arguments, want time and layout", len(args))
		}
		t, ok := args[0].(starlarktime.Time)
		if !ok {
			return nil, fmt.Errorf("time.format: first argument must be a time value")
		}
		layout, ok := args[1].(starlark.String)
		if !ok {
			return nil, fmt.Errorf("time.format: layout must be a string")
		}
		return starlark.String(timeTime(t).Format(string(layout))), nil
	})
	return &starlarkstruct.Module{Name: "time", Members: members}
}

func timeTime(v starlarktime.Time) time.Time { return time.Time(v) }

func kwargsToMap(kwargs []starlark.Tuple) (map[string]any, error) {
	out := map[string]any{}
	for _, kw := range kwargs {
		if len(kw) != 2 {
			return nil, fmt.Errorf("invalid keyword argument")
		}
		key, ok := kw[0].(starlark.String)
		if !ok {
			return nil, fmt.Errorf("keyword names must be strings")
		}
		value, err := FromStarlark(kw[1])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		out[string(key)] = value
	}
	return out, nil
}

// ToStarlark converts ordinary JSON-shaped Go values into Starlark values.
func ToStarlark(v any) (starlark.Value, error) {
	return toStarlark(v, 0)
}

func toStarlark(v any, depth int) (starlark.Value, error) {
	if depth > 64 {
		return nil, fmt.Errorf("value is too deeply nested")
	}
	switch x := v.(type) {
	case nil:
		return starlark.None, nil
	case bool:
		return starlark.Bool(x), nil
	case string:
		return starlark.String(x), nil
	case int:
		return starlark.MakeInt(x), nil
	case int32:
		return starlark.MakeInt64(int64(x)), nil
	case int64:
		return starlark.MakeInt64(x), nil
	case float64:
		return starlark.Float(x), nil
	case float32:
		return starlark.Float(float64(x)), nil
	case []any:
		items := make([]starlark.Value, len(x))
		for i, item := range x {
			converted, err := toStarlark(item, depth+1)
			if err != nil {
				return nil, err
			}
			items[i] = converted
		}
		return starlark.NewList(items), nil
	case map[string]any:
		dict := &starlark.Dict{}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		// Map order is irrelevant semantically, but deterministic insertion helps diagnostics.
		sort.Strings(keys)
		for _, key := range keys {
			converted, err := toStarlark(x[key], depth+1)
			if err != nil {
				return nil, err
			}
			if err := dict.SetKey(starlark.String(key), converted); err != nil {
				return nil, err
			}
		}
		return dict, nil
	default:
		return nil, fmt.Errorf("unsupported value type %T", v)
	}
}

// FromStarlark converts JSON-shaped Starlark values back to Go values.
func FromStarlark(v starlark.Value) (any, error) {
	return fromStarlark(v, 0)
}

func fromStarlark(v starlark.Value, depth int) (any, error) {
	if depth > 64 {
		return nil, fmt.Errorf("value is too deeply nested")
	}
	switch x := v.(type) {
	case starlark.NoneType:
		return nil, nil
	case starlark.Bool:
		return bool(x), nil
	case starlark.String:
		return string(x), nil
	case starlark.Int:
		if i, ok := x.Int64(); ok {
			return i, nil
		}
		return nil, fmt.Errorf("integer does not fit int64")
	case starlark.Float:
		return float64(x), nil
	case *starlark.List:
		out := make([]any, 0, x.Len())
		for i := 0; i < x.Len(); i++ {
			converted, err := fromStarlark(x.Index(i), depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, converted)
		}
		return out, nil
	case starlark.Tuple:
		out := make([]any, 0, x.Len())
		for i := 0; i < x.Len(); i++ {
			converted, err := fromStarlark(x.Index(i), depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, converted)
		}
		return out, nil
	case *starlark.Dict:
		out := map[string]any{}
		for _, item := range x.Items() {
			key, ok := item[0].(starlark.String)
			if !ok {
				return nil, fmt.Errorf("dict key %s is not a string", item[0])
			}
			converted, err := fromStarlark(item[1], depth+1)
			if err != nil {
				return nil, err
			}
			out[string(key)] = converted
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported starlark value type %s", v.Type())
	}
}
