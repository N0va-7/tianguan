# Detailed investigation checklist

## Inputs to capture

- Exact raw alert/log text
- IOC type/value
- First seen / occurred_at if available
- Hostname, user, process, source device, network direction if available
- Whether SSH evidence collection is authorized, and on which hosts
- Expected deliverable: quick answer, verdict JSON, case report, or playbook run

## Evidence matrix

| Evidence | Command | Notes |
|---|---|---|
| Vendor/local intel | `intel lookup TYPE VALUE` | Use `--refresh` sparingly |
| Historical alerts | `alert search --ioc VALUE` | Fast local query |
| Cross-store correlation | `ioc correlate VALUE` | Includes cache/alerts/case context |
| Deep verdict | `exec --agent triage-analyst` | Slow LLM path |
| Repeatable SOP | `workflow run ID --wait` | Use for established playbooks |
| Host evidence | `ssh exec` / `ssh run-script` | Only with explicit authorization |

## Report template

```markdown
## 结论
- verdict: malicious|suspicious|benign|unknown
- confidence: 0-1
- severity: critical|high|medium|low|info

## 证据
- 情报: <provider/verdict/score/cache state>
- 本地关联: <alert/case counts and IDs>
- 主机证据: <only if actually collected; include ssh audit IDs>

## 分析
<evidence-based reasoning, including contradictions and unknowns>

## 建议动作
1. <containment/action>
2. <verification/action>

## 未解决问题
- <explicit unknowns>
```

## Quality checks before final answer

1. Every factual claim maps to a command result or user-provided evidence.
2. All IDs mentioned in the report exist in JSON results.
3. Case links use valid kind values: `alert`, `session`, `workflow_run`, `ssh_audit`.
4. `unknown` is reported as unknown, not benign.
5. SSH actions are in scope, authorized, and audited.
