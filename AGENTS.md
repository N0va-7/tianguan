# tianguan agent notes

## Verification

Run these before considering code changes complete:

```sh
go test ./...
go test -race ./...
go vet ./...
go build -o bin/tianguan ./cmd/tianguan
```

The binary is ignored by git. For CLI smoke tests, isolate local state with a temporary home:

```sh
export TIANGUAN_HOME="$(mktemp -d)"
./bin/tianguan doctor
```

Never print or commit secret values. `tianguan secret list` must only show secret names.

## Workflow smoke tests

M4+ workflow validation should exercise the embedded `sample-playbook` through an isolated server home: `test-node`, manual run, webhook trigger, cron trigger, and SSE `workflow:*` events. Do not print API tokens while validating.


## Alert/intel/syslog smoke tests

M5+ validation should use an isolated `TIANGUAN_HOME` plus a local mock HTTP server for VirusTotal/ThreatBook `base_url`; do not require real vendor keys. Exercise the built-in `alert-triage` syslog UDP path, then verify `alert list`, `intel lookup --refresh`, `ioc correlate`, and `alert stats` through the remote CLI. Never print API tokens while validating.

## Case/SSH smoke tests

M6+ validation should use an isolated `TIANGUAN_HOME` and an in-process or otherwise disposable SSH server; do not require a real external host. Exercise case CRUD/comment/link/timeline, host inventory validation, `ssh exec` and `ssh run-script`, then verify `ssh audit` and `ssh.exec` events contain only command digests, never raw command text or secret values.
