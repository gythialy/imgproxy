# Deployment

The reference setup runs imgproxy next to RSSHub and behind an existing Caddy instance.

## Container

`docker-compose.yml` mounts three paths:

| Host | Container | Purpose |
|---|---|---|
| `./config.yaml` | `/etc/imgproxy/config.yaml` | Configuration (read-only) |
| `./rules.d` | `/etc/imgproxy/rules.d` | Rule exports (read-only, hot reloaded) |
| `./cache` | `/var/cache/imgproxy` | Persistent cache |

The container joins an external `caddy` network so Caddy can resolve it by name. Log growth is bounded by the `json-file` driver settings.

```bash
docker compose up -d --build
docker logs -f imgproxy
```

## Caddy

```caddyfile
img.example.com {
	encode gzip
	reverse_proxy imgproxy:8080
}
```

If Caddy also serves a plain HTTP listener for Cloudflare Tunnel, add the same host block there. A host present only in the TLS server returns 404 when reached through the tunnel:

```caddyfile
http://:8080 {
	@img host img.example.com
	handle @img {
		reverse_proxy imgproxy:8080
	}
}
```

Reload without downtime:

```bash
caddy validate --config /etc/caddy/Caddyfile
caddy reload --config /etc/caddy/Caddyfile
```

## RSSHub

```yaml
environment:
  HOTLINK_TEMPLATE: "https://img.example.com/img/${protocol}/${host}${pathname}${search}"
  ALLOW_USER_HOTLINK_TEMPLATE: "true"
```

In Compose, `$$` escapes a literal `$`:

```yaml
HOTLINK_TEMPLATE: "https://img.example.com/img/$${protocol}/$${host}$${pathname}$${search}"
```

Only `${protocol}`, `${host}`, `${hostname}`, `${pathname}`, `${search}`, `${href}` and a few others are valid. An unknown placeholder fails every route with `Invalid URL property: <name>`.

After changing the environment, recreate the RSSHub container, then check a feed:

```bash
docker exec rsshub curl -s http://127.0.0.1:1200/<route> | grep -o 'img.example.com[^"]*' | head
```

## DNS

For clients outside the LAN, add a proxied DNS record for the image host, and make sure the tunnel has an ingress entry for it:

```bash
cf tunnels config get <tunnel-id>          # read only
dig +short img.example.com @1.1.1.1
```

For LAN-only use, add a static record on the router instead. The wildcard certificate of the Caddy instance still covers the host.

## Verifying the chain

```bash
curl -s https://img.example.com/healthz            # via the public edge
curl -sk --resolve img.example.com:443:127.0.0.1 \
  https://img.example.com/healthz                  # bypass DNS
```

If the second works but the first returns 404, the tunnel or the plain HTTP Caddy listener is missing the host block. If the first fails to resolve, it is DNS.
