# tianguan command reference

Automation form: `tianguan --output-format json <command>`.

## Authentication

```bash
tianguan config set client.server '"http://127.0.0.1:7717"'
tianguan admin set-api-token 'TOKEN'
tianguan --output-format json agent list
```

Precedence: `--server` > `TIANGUAN_SERVER` > `client.server` in config > `http://127.0.0.1:7717`. Token precedence: `--token` > `TIANGUAN_API_TOKEN` > local secret `api_token`.

## Fast paths

```bash
tianguan --output-format json intel lookup ip 1.2.3.4
tianguan --output-format json intel lookup domain example.com --refresh
tianguan --output-format json ioc correlate 1.2.3.4
tianguan --output-format json alert search --ioc 1.2.3.4 --limit 20
tianguan --output-format json alert get ALERT_ID
tianguan --output-format json alert stats
```

## Agent/session slow path

```bash
tianguan --output-format json exec --agent triage-analyst '研判这条告警: ...'
tianguan --output-format json exec --session SESSION_ID '继续分析 ...'
tianguan --output-format json exec --agent sentinel --wait=false '长任务 ...'
tianguan --output-format json task show TASK_ID
tianguan --output-format json session show SESSION_ID
```

## Workflow

```bash
tianguan --output-format json workflow list
tianguan --output-format json workflow show WORKFLOW_ID
tianguan --output-format json workflow run WORKFLOW_ID --inputs '{"case_id":"CASE"}' --wait
tianguan --output-format json workflow run-status RUN_ID
tianguan --output-format json workflow validate /path/to/workflow.json
tianguan --output-format json workflow test-node /path/to/workflow.json NODE_ID --inputs '{"key":"value"}'
```

## Case

```bash
tianguan --output-format json case create --title 'Incident title' --severity high --tags 'ioc,ssh'
tianguan --output-format json case comment CASE_ID --file report.md
tianguan --output-format json case link CASE_ID alert ALERT_ID
tianguan --output-format json case show CASE_ID
tianguan --output-format json case timeline CASE_ID
```

## SSH evidence collection

Only after explicit operator authorization:

```bash
tianguan --output-format json host list
tianguan --output-format json ssh exec web-01 'ps auxf' --timeout 20 --case CASE_ID
tianguan --output-format json ssh run-script web-01 --file collect.sh --case CASE_ID
tianguan --output-format json ssh audit --limit 20
```

The result contains `success`, `stdout`, `stderr`, `exit_code`, `duration_ms`, `timed_out`, and `audit_id`. Audit events expose only a SHA-256 command digest, never raw command text.

## Skills

```bash
tianguan --output-format json skill list
tianguan --output-format json skill show tianguan-cli
tianguan --output-format json skill status
tianguan --output-format json skill install /path/to/skill-or-repo-or.zip
tianguan --output-format json skill remove NAME
tianguan skill export-adapter --dir /path/to/export
```
