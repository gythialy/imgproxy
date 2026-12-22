# Architecture

## Request flow

```
client ──> Caddy (TLS) ──> imgproxy
                           │
                           ├─ 1. parse target from path: /<scheme>/<host>/<path>
                           ├─ 2. look up cache by sha256(target + rule set hash)
                           ├─ 3. coalesce concurrent requests for the same key
                           ├─ 4. match rules, build origin request headers
                           ├─ 5. fetch, validate it is an image
                           └─ 6. store in cache, write response
```

## Rule matching

Rules are parsed from every `*.json` file in `rules_dirs`. Each enabled `sendHeader` entry with at least one header becomes one rule.

A rule matches when:

1. The target host is not in the rule's `excludeDomain` list (an excluded host never matches).
2. At least one of its patterns matches the full target URL. Patterns come from both `urlFilter` and `regex`, compiled as Go regular expressions. `urlFilter` is a substring in practice, because it is used as a regex pattern. `ignoreCase` prepends `(?i)`.
3. A rule with no pattern matches everything and is therefore ranked lowest.

Rules are sorted by specificity so the first match wins:

| Rank | Rule shape | Score |
|---|---|---|
| 1 | Exact host in `urlFilter` | `3000 + len(host)` |
| 2 | Non-host `urlFilter` or regex | `1000 + len(urlFilter)` |
| 3 | No pattern | `100` |

Ties keep the original file order, which is deterministic because files are sorted by path before parsing.

## Rule reload

The active rule set lives in an `atomic.Pointer`, so readers never block. A reload parses everything from scratch, validates it, and swaps the pointer. If every file fails to parse, the previous set is kept. Each set carries a hash of its file contents, which is part of the cache key, so a rule change makes old cache entries unreachable without deleting them.

Triggers: `fsnotify` events on the rule directories (debounced 300ms), `SIGHUP`, and the debounce timer as a fallback for filesystems that do not deliver inotify events.

## Caching

Entries are stored as `<sha256>.meta` (JSON) and `<sha256>.data` (bytes) under a two-character shard directory. The meta file records the original URL, content type, status, validators, store time and TTL.

- TTL: `cache.ttl` for successful responses, `cache.negative_ttl` for 4xx/5xx.
- Eviction: `Purge` runs at startup and hourly. It removes expired entries first, then evicts the oldest entries until the total is under `cache.max_size_bytes`.
- Writes are atomic (temp file plus rename), so a crash cannot leave a half-written entry.

## Request coalescing

The first request for a key installs a `flight` (a `done` channel plus a result struct) in a `sync.Map`. Later requests wait on the channel and share the result. The origin fetch uses a context detached from the caller with its own timeout, so a client disconnecting does not cancel the fetch for everyone else.

## Access log

One structured line per request on stdout:

```
msg=access method=GET host=img.example.com path=/img/https/cdn.example.com/a.jpg status=200 bytes=10432 dur_ms=231 cache=MISS rules=e8c906084685f601
```

Path is truncated to 512 bytes and query strings are never logged (they can carry signed URLs). Sampling and error-only modes are available. Rotation is delegated to the container log driver.

## Failure modes

| Situation | Response |
|---|---|
| Malformed path | 400 |
| No matching rule and `allow_unmatched: false` | 403 |
| Origin unreachable or timeout | 502 |
| Origin returns non-image content | 502 |
| Origin returns 404/403 | Passed through as-is and cached briefly |
