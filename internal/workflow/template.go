package workflow

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

var (
	dollarRefRE  = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_.-]*)\}`)
	mustacheRE   = regexp.MustCompile(`\{\{\s*([A-Za-z_][A-Za-z0-9_.-]*)\s*\}\}`)
	fullDollarRE = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_.-]*)\}$`)
)

// RenderTemplates recursively expands ${key} and {{key}} references against
// the node's input payload. A string consisting solely of ${key} preserves the
// referenced value's JSON type; embedded references are stringified.
func RenderTemplates(v any, inputs map[string]any) (any, error) {
	switch x := v.(type) {
	case string:
		return renderString(x, inputs)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			rendered, err := RenderTemplates(item, inputs)
			if err != nil {
				return nil, err
			}
			out[k] = rendered
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			rendered, err := RenderTemplates(item, inputs)
			if err != nil {
				return nil, err
			}
			out[i] = rendered
		}
		return out, nil
	default:
		return v, nil
	}
}

func renderString(s string, inputs map[string]any) (any, error) {
	if m := fullDollarRE.FindStringSubmatch(s); m != nil {
		value, ok := lookupRef(inputs, m[1])
		if !ok {
			return nil, fmt.Errorf("template reference ${%s} is missing", m[1])
		}
		return value, nil
	}
	var missing error
	s = dollarRefRE.ReplaceAllStringFunc(s, func(token string) string {
		if missing != nil {
			return token
		}
		key := token[2 : len(token)-1]
		value, ok := lookupRef(inputs, key)
		if !ok {
			missing = fmt.Errorf("template reference ${%s} is missing", key)
			return token
		}
		return stringifyTemplateValue(value)
	})
	if missing != nil {
		return nil, missing
	}
	s = mustacheRE.ReplaceAllStringFunc(s, func(token string) string {
		if missing != nil {
			return token
		}
		m := mustacheRE.FindStringSubmatch(token)
		value, ok := lookupRef(inputs, m[1])
		if !ok {
			missing = fmt.Errorf("template reference {{%s}} is missing", m[1])
			return token
		}
		return stringifyTemplateValue(value)
	})
	if missing != nil {
		return nil, missing
	}
	return s, nil
}

func lookupRef(inputs map[string]any, ref string) (any, bool) {
	parts := strings.Split(ref, ".")
	var cur any = inputs
	for _, part := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[part]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

func stringifyTemplateValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return "null"
	case fmt.Stringer:
		return x.String()
	default:
		data, err := json.Marshal(v)
		if err == nil {
			return string(data)
		}
		return fmt.Sprint(v)
	}
}
