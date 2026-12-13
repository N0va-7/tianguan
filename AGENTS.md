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


## Skill/adapter smoke tests

M7+ validation should export adapter skills into a disposable directory with `tianguan skill export-adapter --dir`, verify all three `SKILL.md` packages and references, then exercise the external-agent path against an isolated server: authenticate, run JSON fast paths (`intel lookup`, `alert search`, `ioc correlate`), optionally invoke `exec --agent triage-analyst`, and archive the result with `case create/comment`. Never install adapter test copies into the developer's global agent skill directory unless explicitly asked.


## Release process (M8+)

- CI: `.github/workflows/ci.yml` runs gofmt/vet/staticcheck(`honnef.co/go/tools/cmd/staticcheck@v0.8.2`)/test/race/build/doctor-smoke on ubuntu; release: push tag `v*` triggers goreleaser (`.github/workflows/release.yml`) producing darwin amd64/arm64, linux amd64/arm64, windows amd64 archives plus checksums.txt.
- Local release validation: `goreleaser check` needs a git remote; use `goreleaser release --snapshot --clean` for local artifact verification.
- install.sh end-to-end validation: `TIANGUAN_INSTALL_DIR=$(mktemp -d)/bin TIANGUAN_HOME=$(mktemp -d) sh install.sh`, then exercise `start/status/stop` on the downloaded binary.
- Go minimum is 1.26 (modernc.org/sqlite dependency chain); staticcheck must be v0.8.x — 2025.1 (v0.6.0) cannot parse go1.27 export data.
- In mainland-China networks use `GOPROXY=https://goproxy.cn,direct GOSUMDB=sum.golang.google.cn` for `go install`/`go mod tidy` of new modules; proxy.golang.org times out.
- Daemon gotcha: after `cmd.Process.Release()` the Pid field reads -1 in current Go — capture the pid into a local variable before Release. Zombie children keep answering signal 0; test harnesses must reap children (`cmd.Wait()` in a goroutine) instead of Release.
