# JSON and stream-json protocol

## Ordinary JSON

Use `--output-format json`. stdout is exactly one JSON document, normally pretty-printed. stderr is diagnostic text and is not part of the document.

Recommended shell-free integration: spawn the command with an argument array, capture stdout/stderr separately, check exit code first, then JSON-parse stdout.

## stream-json

`stream-json` is newline-delimited JSON. Each line is independent. Event lines use envelopes with fields like `type`, `ts`, `channel`, `data`, and `seq`. The final authoritative execution line has:

```json
{"type":"result","data":{"success":true,"result":"..."}}
```

Intermediate `session.delta` lines are partial model output. They are useful for display, but do not treat them as the final answer. `tool.call` and `tool.result` lines report actual internal tool activity.

## Failure rules

- Exit 3: authentication failure.
- Exit 4: server unreachable.
- Exit 2: command construction error.
- Exit 1: operation failure.
- Some APIs represent an executed but unsuccessful remote operation as JSON with `success:false`; inspect payload fields rather than relying only on process status.

Never retry indefinitely. At most retry idempotent reads after correcting transient connectivity, with backoff.
