# workflow.json compact schema checklist

Top level:

| field | meaning |
|---|---|
| `id` | optional stable workflow id; defaults to `name` |
| `name` | required display/id fallback |
| `description` | human/agent documentation |
| `start` | first node id |
| `permission_mode` | workflow tool permission mode; commonly `acceptEdits` |
| `nodes` | DAG nodes |
| `edges` | explicit dataflow edges |
| `triggers` | manual/webhook/cron/syslog |

Node fields by type:

| type | required/important fields |
|---|---|
| `starlark` | `code`; optional `join`, `output_key`, `timeout_s` |
| `tool` | `tool_name`, `tool_args`; optional `output_key`, `timeout_s` |
| `llm` | `prompt`; optional `model`, `output_key`, `timeout_s` |
| `http_request` | `method`, `url`; optional response mapping fields |
| `branch` | `select_key` |
| `loop` | `select_key` |
| `subworkflow` | `workflow_id` |

Edge fields:

```json
{"from":"upstream","to":"downstream","order":0,"label":"","mapping":{"downstream_key":"upstream_key"}}
```

- `order` controls deterministic activation order.
- `label` is meaningful for branch/loop fanout; empty label is default.
- `mapping` is mandatory and explicit.

Validation commands:

```bash
tianguan --output-format json workflow validate workflow.json
tianguan --output-format json workflow test-node workflow.json NODE --inputs '{}'
tianguan --output-format json workflow create workflow.json
```
