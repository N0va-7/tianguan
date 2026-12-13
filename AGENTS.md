# tianguan agent notes

## Verification

Run these before considering code changes complete:

```sh
go test ./...
go vet ./...
go build -o bin/tianguan ./cmd/tianguan
```

The binary is ignored by git. For CLI smoke tests, isolate local state with a temporary home:

```sh
export TIANGUAN_HOME="$(mktemp -d)"
./bin/tianguan doctor
```

Never print or commit secret values. `tianguan secret list` must only show secret names.
