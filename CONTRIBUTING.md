# Contributing to argos

Thanks for your interest in improving argos! Bug reports, feature requests
and pull requests are welcome.

## Reporting issues

* Search the [existing issues](https://github.com/timzifer/argos/issues) first.
* For bugs, include the operating system and version (on Linux also the
  desktop environment and screen locker), what you did on the machine, and
  the output of `go run ./examples/watch`.
* Report security problems privately, see [SECURITY.md](SECURITY.md).

## Development setup

You need Go (see `go.mod` for the minimum version) and, for linting,
[golangci-lint](https://golangci-lint.run) v2.

```sh
git clone https://github.com/timzifer/argos
cd argos
go test ./...                          # macOS, Windows
dbus-run-session -- go test ./...      # Linux, with a session bus
go test -race ./...                    # needs CGO_ENABLED=1
golangci-lint run ./...
```

argos itself builds with `CGO_ENABLED=0` on every platform; keep it that
way. CI vets and builds every supported target without cgo:

```sh
for t in darwin/arm64 linux/amd64 windows/amd64 freebsd/amd64; do
  CGO_ENABLED=0 GOOS=${t%/*} GOARCH=${t#*/} go vet ./... || break
done
```

## Project layout

| Path | Contents |
|---|---|
| `argos.go`, `watch.go` | public API: kinds, events, `Watch` |
| `internal/backend` | one backend per platform |
| `internal/backend/symbols.txt` | Objective-C selectors and classes used on macOS |
| `examples/watch` | prints every event until Ctrl-C |

`internal/backend/zsymbols_darwin.go` is generated from `symbols.txt` by
`go generate ./...` (`objcgen` of go-objc); commit both. CI fails if they
are out of date.

## Pull requests

* Keep changes focused; one topic per pull request.
* Add tests for new features and bug fixes. The tests post the system's
  notifications to argos itself; follow the existing tests in
  `internal/backend`.
* CI runs gofmt, `go mod tidy`, vet, tests with the race detector and
  golangci-lint on macOS, Windows and Linux, plus govulncheck.
* Update `README.md` and the package documentation when you change behavior.
* By contributing you agree that your contribution is licensed under the
  [Apache License 2.0](LICENSE).

Please follow the [Code of Conduct](CODE_OF_CONDUCT.md).
