---
name: tianguan-cli
description: Use the tianguan command line safely and machine-readably for authentication, threat-intel lookup, alert search, agent execution, workflow execution, cases, SSH evidence collection, tasks, and events.
group: tianguan
---

# tianguan CLI adapter

Use this skill whenever you need to operate a running tianguan server. tianguan is machine-first: treat its stdout as the integration boundary, not prose.

## Non-negotiable output discipline

1. For read/query commands, always pass `--output-format json` and parse **stdout as one JSON document**.
2. Human-readable text is unstable. Never scrape tables, ANSI output, or stderr prose as data.
3. stderr is for diagnostics only. A nonzero exit means the command failed even if stdout is non-empty.
4. Do not print, log, or forward API tokens, secret values, SSH private keys, or passwords.
5. Prefer fast non-LLM commands before invoking agent reasoning.

Exit codes:

| code | meaning | handling |
|---:|---|---|
| 0 | success | parse stdout |
| 1 | business/execution failure | inspect stderr and JSON payload if present; do not blind-retry |
| 2 | CLI usage error | fix flags/arguments |
| 3 | authentication failed | configure or replace the API token |
| 4 | server unreachable | check server URL and whether `tianguan serve` is running |

## First-time connection

1. Choose the server URL. Persist it in this CLI home when it is not the default:

```bash
tianguan config set client.server '"http://127.0.0.1:7717"'
```

`--server URL` and `TIANGUAN_SERVER` override this persisted value. The default is `http://127.0.0.1:7717`.

2. Store an API token without echoing it in later commands:

```bash
tianguan admin set-api-token 'TOKEN_PROVIDED_BY_THE_OPERATOR'
```

`TIANGUAN_API_TOKEN` or `--token` can override the stored token for one process/command. On a brand-new server, the operator can bootstrap once with `tianguan admin bootstrap USERNAME PASSWORD`; that command prints a newly generated token, so treat its output as sensitive.

3. Verify authentication with an authenticated cheap read:

```bash
tianguan --output-format json agent list
```

Exit 0 means the server and token work. Exit 3 means authentication failed. Exit 4 means the server is unreachable.

## Command map

Always put `--output-format json` immediately after `tianguan` in automation.

| Need | Command |
|---|---|
| Service self-check | `tianguan doctor` |
| List agents | `tianguan --output-format json agent list` |
| Show agent | `tianguan --output-format json agent show NAME` |
| Threat-intel lookup | `tianguan --output-format json intel lookup ip\|domain\|hash\|url VALUE` |
| Refresh intel | add `--refresh` to `intel lookup` |
| IOC correlation | `tianguan --output-format json ioc correlate VALUE` |
| Alert search | `tianguan --output-format json alert search --ioc VALUE` |
| Alert filters | `--severity high --verdict malicious --unhandled --q TEXT --limit N` |
| Alert detail | `tianguan --output-format json alert get ALERT_ID` |
| Alert stats | `tianguan --output-format json alert stats` |
| Run internal agent | `tianguan --output-format json exec --agent triage-analyst 'PROMPT'` |
| Continue session | add `--session SESSION_ID` |
| Async agent task | add `--wait=false`, then poll `tianguan --output-format json task show TASK_ID` |
| Workflow list/run | `tianguan --output-format json workflow list`; `tianguan --output-format json workflow run ID --inputs '{"key":"value"}' --wait` |
| Workflow status | `tianguan --output-format json workflow run-status RUN_ID` |
| Case create | `tianguan --output-format json case create --title 'TITLE' --severity high` |
| Case comment | `tianguan --output-format json case comment CASE_ID --markdown 'markdown'` |
| Case detail/timeline | `tianguan --output-format json case show CASE_ID`; `tianguan --output-format json case timeline CASE_ID` |
| Link object to case | `tianguan --output-format json case link CASE_ID alert\|session\|workflow_run\|ssh_audit REF_ID` |
| Host inventory | `tianguan --output-format json host list`; `tianguan --output-format json host show NAME` |
| SSH command | `tianguan --output-format json ssh exec HOST 'command' --timeout 30 [--case CASE_ID]` |
| SSH script | `tianguan --output-format json ssh run-script HOST --file script.sh [--case CASE_ID]` |
| SSH audit | `tianguan --output-format json ssh audit --limit 20` |
| Skill inspection | `tianguan --output-format json skill list`; `tianguan --output-format json skill show NAME` |

Case arguments accept either the full ULID or the display ID printed as `C-XXXXXXXXXX`.

## Agent execution JSON

Synchronous `exec` returns a single object shaped like:

```json
{"success":true,"result":"final text","session_id":"...","steps":3,"usage":{"input_tokens":0,"output_tokens":0}}
```

Use `--output-format stream-json` only when incremental events are required. It emits newline-delimited JSON event envelopes; consume line by line and treat the final line with `"type":"result"` as authoritative. Do not concatenate intermediate `session.delta` events instead of reading the final result.

For long-running work prefer:

```bash
tianguan --output-format json exec --agent sentinel 'PROMPT' --wait=false
tianguan --output-format json task show TASK_ID
```

Poll with backoff. Do not launch duplicate tasks merely because the first one is still running.

## Permissions and high-risk tools

`bash`, file writes/edits, and especially `ssh_exec`/`ssh_run_script` are permission-controlled. In headless agent execution, explicitly narrow authorization instead of bypassing everything, for example:

```bash
tianguan --output-format json exec --agent incident-responder \
  --allowed-tools 'host_list,host_get,ssh_exec,case_comment' \
  'Collect only the requested evidence ...'
```

Never execute SSH commands against a host unless the user/operator has explicitly authorized that host and scope. Prefer read-only evidence collection.

## Failure handling

- On exit 3, stop and ask for a valid token; repeated attempts will not help.
- On exit 4, verify server URL and service state.
- On HTTP/business errors, use the error message to correct input; do not retry mutation-heavy operations in a loop.
- If a command returns `success:false` inside JSON, treat it as a failed operation even if the process exit code is 0.
- If output is truncated, use the IDs it contains to query the narrower detail endpoint rather than rerunning broad scraping commands.

See `references/commands.md` for exact command forms and `references/json-protocol.md` for parsing rules.
