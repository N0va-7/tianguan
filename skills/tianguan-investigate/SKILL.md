---
name: tianguan-investigate
description: Investigate suspicious IPs, domains, hashes, URLs, alerts, and incident evidence through tianguan using the correct fast-path/slow-path SOP, verdict contract, case archiving, and SSH authorization boundaries.
group: tianguan
required: tianguan-cli
---

# tianguan investigation SOP

Use this skill when the user asks you to check, triage, correlate, investigate, or archive security evidence through tianguan. Follow `tianguan-cli` for command syntax and JSON discipline.

## Decision order: fast path first

1. **Normalize the indicator or evidence.** Identify IOC type: `ip`, `domain`, `hash`, or `url`. Preserve the original alert text exactly when available.
2. **Query local/cached knowledge before invoking an LLM.** Run the relevant fast paths:
   - `tianguan --output-format json intel lookup TYPE VALUE`
   - `tianguan --output-format json alert search --ioc VALUE`
   - `tianguan --output-format json ioc correlate VALUE`
3. **Use a slow path only when correlation or fast-path evidence is insufficient.**
   - Alert verdict / triage: `tianguan --output-format json exec --agent triage-analyst '...'`
   - Broader orchestration: `--agent sentinel`
   - Existing incident playbook: `tianguan --output-format json workflow run WORKFLOW_ID --inputs '{...}' --wait`
4. **Archive durable conclusions** in a case instead of leaving them only in chat.

Never jump directly to LLM analysis when a direct intel/alert query can answer the question.

## Standard investigation flow

### 1. Enrich the IOC

```bash
tianguan --output-format json intel lookup ip 1.2.3.4
```

Parse the JSON result. Important fields normally include the merged verdict/score and per-provider results. Use `--refresh` only when the user asks for fresh provider data or cache staleness matters; refresh can consume vendor quota.

### 2. Correlate local history

```bash
tianguan --output-format json alert search --ioc 1.2.3.4 --limit 20
tianguan --output-format json ioc correlate 1.2.3.4
```

Use alert IDs from the results for detail queries:

```bash
tianguan --output-format json alert get ALERT_ID
```

Do not infer history that is absent from the JSON. If there are no hits, say there were no local hits.

### 3. Deep triage when needed

Provide the internal agent with concrete evidence: raw alert, IOCs, intel summary, local hit count, time range, affected host/user, and constraints. Example:

```bash
tianguan --output-format json exec --agent triage-analyst '请研判这条告警。
原始告警: <exact raw alert>
IOC: 1.2.3.4
本地关联: alert search total=2
情报摘要: merged verdict=malicious, score=80
约束: 不要假设未提供的进程链或主机证据;输出 F12 verdict JSON。'
```

The expected verdict object is:

```json
{
  "verdict": "malicious|suspicious|benign|unknown",
  "confidence": 0.0,
  "severity": "critical|high|medium|low|info",
  "reasoning": "evidence-based explanation",
  "iocs": [{"type":"ip","value":"1.2.3.4"}],
  "recommended_actions": ["..."]
}
```

Treat this as a contract, but still verify the fields exist before using them. If the model returns prose instead, extract only explicitly supported facts and mark schema conformance as failed; do not fabricate missing fields.

### 4. Trigger an incident workflow when appropriate

Use a workflow when a repeatable SOP exists, especially for multi-step enrichment, evidence collection, or reporting:

```bash
tianguan --output-format json workflow list
tianguan --output-format json workflow run WORKFLOW_ID --inputs '{"ip":"1.2.3.4","case_id":"CASE_ID"}' --wait
tianguan --output-format json workflow run-status RUN_ID
```

If inputs include `case_id`, tianguan propagates that case context to tools in the run and links the workflow run to the case.

## SSH evidence collection boundary

SSH is high risk. You may use `ssh exec` or `ssh run-script` only when all are true:

1. The user/operator explicitly authorizes SSH evidence collection.
2. The target host is named or unambiguously implied.
3. The command/script scope is read-only or the user explicitly authorizes mutation.
4. You can explain why each command is needed.

Prefer narrow commands such as process listing, specific log path inspection, or file hashes. Do not run credential harvesting, broad home-directory crawling, destructive commands, or persistence/network configuration changes. Link evidence to the case with `--case CASE_ID` and inspect `audit_id` in the JSON result.

## Case archiving

Create a case when the investigation is more than a one-off lookup:

```bash
tianguan --output-format json case create --title 'Suspicious IP 1.2.3.4' --severity high --tags 'ioc,investigation'
```

Parse `.case.id` (full ULID) or `.case.display_id` from the response. Link evidence and archive the final report:

```bash
tianguan --output-format json case link CASE_ID alert ALERT_ID
tianguan --output-format json case comment CASE_ID --markdown '## 结论\n...'
tianguan --output-format json case timeline CASE_ID
```

A good case comment includes: scope, evidence actually observed, verdict, confidence, reasoning, affected assets if known, recommended actions, and explicit unknowns. Never claim that a tool, SSH command, workflow, or correlation was executed unless its JSON result proves it.

## Prohibitions

- Do not parse human-readable text output when JSON mode is available.
- Do not expose API tokens or secret values.
- Do not blindly retry authentication failures, provider quota failures, or mutation-heavy operations.
- Do not invent IOCs, URLs, hostnames, process chains, or vendor verdicts.
- Do not use SSH merely because it exists; explicit authorization is required.
- Do not treat `unknown` intel as proof of benignness.

See `references/sop.md` for a detailed checklist and report template.
