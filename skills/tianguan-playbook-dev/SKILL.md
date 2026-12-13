---
name: tianguan-playbook-dev
description: Design, validate, debug, and iterate tianguan workflow.json playbooks using DAG rules, Starlark nodes, tool/LLM/http nodes, test-node, triggers, permissions, and case-aware evidence archiving.
group: tianguan
required: tianguan-cli
---

# tianguan playbook development

Use this skill when creating or modifying a tianguan `workflow.json`. The goal is a deterministic, validated, node-by-node-debuggable playbook—not an untested monolithic script.

## Development loop

Always iterate in this order:

1. Draft or modify `workflow.json`.
2. Validate the whole file:

```bash
tianguan --output-format json workflow validate /path/to/workflow.json
```

3. Debug one node with representative inputs:

```bash
tianguan --output-format json workflow test-node /path/to/workflow.json NODE_ID --inputs '{"key":"value"}'
```

4. Fix the first error, then re-run `test-node`. Do not batch many untested changes.
5. Install/update it on the server:

```bash
tianguan --output-format json workflow create /path/to/workflow.json
```

6. Run end-to-end and inspect node-level state:

```bash
tianguan --output-format json workflow run WORKFLOW_ID --inputs '{"key":"value"}' --wait
tianguan --output-format json workflow run-status RUN_ID
```

## Minimal shape

```json
{
  "name": "my-playbook",
  "description": "what it does",
  "start": "first",
  "permission_mode": "acceptEdits",
  "nodes": [
    {"id":"first","type":"starlark","code":"outputs['value'] = str(inputs.get('value', ''))","timeout_s":10}
  ],
  "edges": [],
  "triggers": [{"type":"manual"}]
}
```

Workflow IDs come from `id` when present, otherwise `name`. Reserved IDs are `run`, `validate`, `test-node`, and `listeners`.

## DAG rules that commonly cause validation failures

- `start` must exist; node IDs must be unique; every edge endpoint must exist.
- Every edge needs a non-empty `mapping`. Pure control flow still needs an explicit key such as `_edge` produced by the upstream node.
- `branch` and `loop` nodes require `select_key`.
- A branch may have at most one default edge with empty `label`.
- A node with multiple non-mutually-exclusive inbound edges normally needs `"join": true`.
- Required node fields:
  - `starlark`: `code`
  - `tool`: `tool_name`
  - `llm`: `prompt`
  - `http_request`: `method`, `url`
  - `subworkflow`: `workflow_id`
- `python` and `logic` nodes are not implemented in the current runtime.

## Starlark contract

Inside a Starlark node:

- read-only input dict: `inputs`
- writable output dict: `outputs`
- `tool.run(name, **kwargs)` returns tool output or raises on failure
- `tool.run_safe(name, **kwargs)` returns an object with success/text/obj/error and does not raise
- `llm.ask(prompt, model=None)` returns text
- `json.encode/decode` and `time` helpers exist
- no direct file/network/os access; all IO belongs in permission-controlled tools

Example:

```python
text = str(inputs.get('message', ''))
outputs['message'] = text
outputs['severity'] = 'high' if 'critical' in text.lower() else 'info'
```

Values placed in `outputs` must be JSON-serializable. Downstream nodes receive only what edge `mapping` passes forward.

## References and templating

- Tool argument templates use `${input_key}`.
- LLM prompt templates use `{{input_key}}`.
- Missing runtime keys are errors; validate with realistic `test-node` inputs.

## Useful node patterns

### tool node

```json
{
  "id": "enrich",
  "type": "tool",
  "tool_name": "intel_lookup",
  "tool_args": {"type":"ip","value":"${ip}"},
  "output_key": "intel",
  "timeout_s": 30
}
```

### branch fan-out and join

Branch edges use `label` matching the selected value converted to text. Empty label is the default. Mutually exclusive branch edges may converge without `join`; non-exclusive multiple parents require `join: true`.

### case-aware tools

If run inputs include string `case_id`, tianguan propagates it to tools in that run and links the workflow run itself to the case. Do not manually thread `case_id` through every edge solely for tool context. Do still map it when node logic itself needs the value.

Useful tools in playbooks include `intel_lookup`, `ioc_correlate`, `alert_search`, `alerts_write`, `case_create`, `case_comment`, `case_link`, `host_list`, `ssh_exec`, and `ssh_run_script`. SSH tools are execute-permission high risk and should be narrow, explicit, and operator-approved.

## Triggers

```json
{"type":"manual"}
{"type":"webhook"}
{"type":"cron","schedule":"*/5 * * * *","inputs":{"key":"value"}}
{"type":"syslog","listen":"127.0.0.1:5514","protocol":"udp","format":"auto","max_parallel":5,"queue_size":500}
```

Syslog inputs include `raw`, `message`, `format`, severity metadata, `hostname`, `app_name`, `occurred_at`, `received_at`, `remote_addr`, `iocs`, and convenient first-IOC keys such as `ip`, `domain`, `hash`, `url` when present.

## Debugging playbook failures

- Validation error: fix schema/DAG/template problems before execution.
- `test-node` error: inspect `error`, stdout, outputs, and duration in JSON.
- Full-run failure: use `workflow run-status RUN_ID`; node runs contain inputs/outputs/stdout/error/duration.
- Permission failure: narrow workflow `permission_mode` or tool usage. Do not reflexively use bypass permissions.
- LLM nondeterminism: move parsing/normalization into Starlark and leave only judgment/summarization to LLM nodes.
- Missing input key: inspect edge mappings upstream; mappings are explicit and do not automatically forward every output.

See `references/workflow-schema.md` for a compact schema checklist and `references/starlark-recipes.md` for reusable snippets.
