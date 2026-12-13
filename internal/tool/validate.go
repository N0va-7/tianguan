package tool

import (
	"fmt"
	"math"
	"sort"
)

// ValidateArgs validates the small JSON-Schema subset used by builtin tools:
// type, required, properties and additionalProperties. Provider adapters send
// the complete schema to the LLM; this check is the server-side guard before
// execution and intentionally rejects malformed input early.
func ValidateArgs(schema map[string]any, args map[string]any) error {
	if schema == nil {
		return nil
	}
	if typ, _ := schema["type"].(string); typ == "object" || typ == "" {
		required, _ := schema["required"].([]string)
		if len(required) == 0 {
			if raw, ok := schema["required"].([]any); ok {
				required = make([]string, 0, len(raw))
				for _, v := range raw {
					if s, ok := v.(string); ok {
						required = append(required, s)
					}
				}
			}
		}
		for _, key := range required {
			if _, ok := args[key]; !ok {
				return fmt.Errorf("missing required argument %q", key)
			}
		}
		properties, _ := schema["properties"].(map[string]any)
		if addl, ok := schema["additionalProperties"].(bool); ok && !addl {
			for key := range args {
				if _, ok := properties[key]; !ok {
					return fmt.Errorf("unknown argument %q", key)
				}
			}
		}
		keys := make([]string, 0, len(args))
		for key := range args {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			prop, ok := properties[key].(map[string]any)
			if !ok {
				continue
			}
			if err := validateType(key, prop, args[key]); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateType(name string, schema map[string]any, value any) error {
	typ, _ := schema["type"].(string)
	switch typ {
	case "string":
		if _, ok := value.(string); !ok {
			return fmt.Errorf("argument %q must be a string", name)
		}
	case "integer":
		switch v := value.(type) {
		case float64:
			if math.Trunc(v) != v {
				return fmt.Errorf("argument %q must be an integer", name)
			}
		case int, int32, int64:
		default:
			return fmt.Errorf("argument %q must be an integer", name)
		}
	case "number":
		switch value.(type) {
		case float64, float32, int, int32, int64:
		default:
			return fmt.Errorf("argument %q must be a number", name)
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("argument %q must be a boolean", name)
		}
	case "array":
		if _, ok := value.([]any); !ok {
			return fmt.Errorf("argument %q must be an array", name)
		}
	case "object":
		if _, ok := value.(map[string]any); !ok {
			return fmt.Errorf("argument %q must be an object", name)
		}
	}
	return nil
}
