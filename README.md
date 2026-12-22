# imgproxy

A small reverse proxy that adds the missing `Referer` header to hotlink-protected images. Rules are read directly from Header Editor exports and hot-reload when the files change.

## Features

- Rule source: `sendHeader` entries from Header Editor exports, in both the `headerItems` array and the `headers` map form. Only `enable: true` entries are used.
- Match conditions: `urlFilter` substring, `regex`, `excludeDomain`, `ignoreCase`.
- Priority: exact host, then longer `urlFilter`, then `regex`; ties keep file order.
- Hot reload: `fsnotify` watches the rule directories, with `SIGHUP` and a periodic poll as fallbacks. A broken file logs a warning and keeps the previous working rule set.
- Cache: on-disk, keyed by the rule set hash so a rule change invalidates old entries automatically. Negative results are cached briefly, and total size is capped with oldest-first eviction.
- Request coalescing: concurrent requests for the same URL hit the origin once.
- Access log: stdout only, with method, host, path, status, bytes, duration, cache state and rule hash. Query strings never reach the log; rotation and size limits belong to the Docker log driver.
- Safety: hosts without a matching rule get 403, only image responses are accepted, and timeouts, response size and redirect count are bounded.

## Quick start

```bash
cp config.yaml config.local.yaml   # optional: keep local paths out of the tracked file
mkdir -p rules.d
cp ~/Downloads/HE_*.json rules.d/
go run . -config config.local.yaml
```

Then request an image through the proxy:

```
http://localhost:8080/img/https/cdn.example.com/path/to.jpg
```

The path is `/<scheme>/<host>/<path>` of the original URL. Keep the query string as part of the original URL if it carries a signature.

## Configuration

See `config.yaml`. The important keys:

| Key | Description |
|---|---|
| `route_prefix` | Proxy path prefix, default `/img` |
| `rules_dirs` | Directories scanned for `*.json` rule files |
| `fetch.allow_unmatched` | Forward requests that match no rule, default `false` (403) |
| `fetch.default_referer` | Fallback referer when forwarding unmatched hosts, `${host}` is expanded |
| `cache.ttl` | Image cache lifetime, default 7 days |
| `cache.negative_ttl` | Lifetime for cached 4xx/5xx results |
| `cache.max_size_bytes` | Total cache cap, default 2GiB, `0` disables the cap |
| `access_log.enabled` | Enable the access log on stdout |
| `access_log.sample` | Sampling ratio, 0 to 1 |
| `access_log.only_errors` | Log only 4xx/5xx responses |

The proxy does not rotate its own logs. `docker-compose.yml` sets the `json-file` driver to `max-size: 10m` and `max-file: 3`, bounding the total at 30MB.

## Rule format

Any JSON file with a `sendHeader` array works, so you can export from Header Editor and drop the file in:

```json
{
  "sendHeader": [
    {
      "enable": true,
      "condition": { "urlFilter": "cdn.example.com", "ignoreCase": false },
      "headers": { "referer": "https://origin.example.org/" }
    },
    {
      "enable": true,
      "condition": { "regex": ".*?img\\.example\\.net.*", "excludeDomain": ["internal.example"] },
      "headerItems": [{ "name": "referer", "value": "https://example.net/", "operation": "set" }]
    }
  ]
}
```

Only `set` operations are applied. `host` and `content-length` headers are ignored because the proxy controls them.

## RSSHub integration

Set the RSSHub environment variables:

```
HOTLINK_TEMPLATE=https://img.example.com/img/${protocol}/${host}${pathname}${search}
ALLOW_USER_HOTLINK_TEMPLATE=true
```

`${search}` keeps the original query string, which often carries signature parameters. RSSHub only accepts `${protocol}`, not `${scheme}`; a wrong placeholder makes every route fail with `Invalid URL property`.

To rewrite only specific domains per feed, use the `image_hotlink_template` and `image_hotlink_domains` query parameters instead of the global template.

## Deployment

`docker-compose.yml` and `Caddyfile.snippet` are reference configurations. Caddy terminates TLS and forwards traffic; all Referer logic lives in this proxy.

```bash
docker compose up -d --build
```

## Documentation

| Document | Contents |
|---|---|
| [docs/development.md](docs/development.md) | Local setup, tests, project layout |
| [docs/architecture.md](docs/architecture.md) | Request flow, caching and rule matching design |
| [docs/deployment.md](docs/deployment.md) | Docker, Caddy and RSSHub wiring |

## License

[MIT](LICENSE)
