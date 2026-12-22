# Development

## Requirements

- Go 1.25 or newer (`go version`)
- Optional: `golangci-lint` v2.16.0 and `gofumpt` v0.12.0, matching CI
- Optional: `actionlint` for workflow changes

## Setup

```bash
git clone https://github.com/gythialy/imgproxy
cd imgproxy
go mod download
mkdir -p rules.d cache
cp config.yaml config.local.yaml   # adjust paths, then run with -config config.local.yaml
```

`rules.d/` and `cache/` are gitignored. Put your own rule exports in `rules.d/`.

## Running

```bash
go run . -config config.yaml
curl -s localhost:8080/healthz
```

`/healthz` reports the loaded rule count and rule set hash, which is the quickest way to confirm a reload happened.

## Tests

```bash
gofmt -l .          # must print nothing
go vet ./...
go test -race ./...
```

The suite uses real `httptest` origin servers instead of mocks: a fake origin records the incoming `Referer` and returns 403 unless it matches, so header injection is verified end to end. Cache tests exercise the real on-disk store.

## Project layout

| File | Responsibility |
|---|---|
| `main.go` | Wiring: config, logger, rule store, cache, HTTP server, shutdown |
| `config.go` | YAML config with defaults |
| `rules.go` | Header Editor JSON parsing, rule matching and specificity |
| `watcher.go` | Atomic rule set store, `fsnotify` reload, `SIGHUP` |
| `cache.go` | On-disk cache, TTL and size-based eviction |
| `server.go` | HTTP handler, request coalescing, access log |
| `target.go` | Target URL parsing and RSSHub template expansion |

## Style

- Standard `gofmt` formatting; CI additionally runs `gofumpt`.
- Comments explain why, not what.
- Errors are wrapped with context at the boundary where they are handled.

## Release

There is no release automation yet. Docker images are published to `ghcr.io/gythialy/imgproxy` on every push to `main`, and tagged `latest`. Creating a GitHub Release with a `vX.Y.Z` tag produces semver image tags.
