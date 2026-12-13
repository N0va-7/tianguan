package tool

import "fmt"

type Decision string

const (
	Allow Decision = "allow"
	Ask   Decision = "ask"
	Deny  Decision = "deny"
)

type PermissionMode string

const (
	ModeDefault           PermissionMode = "default"
	ModeDontAsk           PermissionMode = "dontAsk"
	ModeAcceptEdits       PermissionMode = "acceptEdits"
	ModeBypassPermissions PermissionMode = "bypassPermissions"
)

// PermissionChecker applies ordered CLI narrowing plus the built-in risk
// policy. M1 is headless: an ask decision cannot be interactive, so execution
// treats it as denied unless the mode or --allowed-tools pre-authorizes it.
type Rule struct {
	Action Decision `json:"action"`
	Glob   string   `json:"glob"`
}

type PermissionChecker struct {
	Mode       PermissionMode
	Allowed    []string
	Disallowed []string
	Rules      []Rule
	Headless   bool
}

func NewPermissionChecker(mode PermissionMode, allowed, disallowed []string, headless bool) (*PermissionChecker, error) {
	if mode == "" {
		mode = ModeDefault
	}
	switch mode {
	case ModeDefault, ModeDontAsk, ModeAcceptEdits, ModeBypassPermissions:
	default:
		return nil, fmt.Errorf("unknown permission mode %q", mode)
	}
	rules := make([]Rule, 0, len(disallowed)+len(allowed))
	for _, glob := range disallowed {
		rules = append(rules, Rule{Action: Deny, Glob: glob})
	}
	for _, glob := range allowed {
		rules = append(rules, Rule{Action: Allow, Glob: glob})
	}
	return &PermissionChecker{Mode: mode, Allowed: allowed, Disallowed: disallowed, Rules: rules, Headless: headless}, nil
}

func (p *PermissionChecker) Decision(info Info) Decision {
	for _, rule := range p.Rules {
		if MatchesAny([]string{rule.Glob}, info.Name) {
			return rule.Action
		}
	}
	if p.Mode == ModeBypassPermissions {
		return Allow
	}
	switch info.Permission {
	case "safe", "read", "":
		return Allow
	case "edit":
		if p.Mode == ModeAcceptEdits {
			return Allow
		}
		return Ask
	case "execute":
		return Ask
	default:
		return Ask
	}
}

// Permitted resolves a decision in the current execution context. In headless
// mode there is nobody to answer an ask prompt, so ask is a denial.
func (p *PermissionChecker) Permitted(info Info) (bool, string) {
	d := p.Decision(info)
	if d == Allow {
		return true, ""
	}
	if d == Ask && !p.Headless {
		// Interactive prompting arrives with the server/session UI in M3. The
		// checker is shaped for it now, but CLI exec remains non-interactive.
		return false, fmt.Sprintf("tool %s requires interactive approval", info.Name)
	}
	if d == Ask {
		return false, fmt.Sprintf("tool %s requires approval; pass --allowed-tools %s or use --permission-mode acceptEdits/bypassPermissions", info.Name, info.Name)
	}
	return false, fmt.Sprintf("tool %s denied by permission rules", info.Name)
}
