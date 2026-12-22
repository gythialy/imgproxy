# imgproxy

给防盗链图片补 `Referer` 的小型反向代理。规则直接复用 Header Editor 的导出 JSON，改动文件后自动热加载。

## 特性

- 规则源：Header Editor 导出的 `sendHeader` 条目（支持 `headerItems` 数组与 `headers` map 两种写法），只处理 `enable: true` 的条目。
- 匹配条件：`urlFilter` 子串、`regex`、`excludeDomain`、`ignoreCase`。
- 优先级：精确 host > `urlFilter` 长度 > `regex`，同级按文件内顺序。
- 热加载：`fsnotify` 监听规则目录，另有 `SIGHUP` 与定时轮询兜底；坏文件只报警不中断，保留上一份可用规则。
- 缓存：磁盘缓存，key 含规则集哈希，规则一变旧缓存自动失效；负缓存避免反复回源；总容量有上限，超限按写入时间从旧到新淘汰。
- 并发合并：同一 URL 的并发请求只回源一次（singleflight）。
- access log：只写 stdout，字段为 method/host/path/status/bytes/dur/cache/rules，查询串不落日志；滚动与大小交给 Docker log driver。
- 安全：未命中规则的 host 默认 403；只接受 `image/*` 响应；限制超时、大小与重定向次数。

## 快速开始

```bash
cp config.yaml.example config.yaml
mkdir -p rules.d
cp ~/Downloads/HE_*.json rules.d/
go run . -config config.yaml
```

请求形如：

```
http://localhost:8080/img/https/cdn.example.com/path/to.jpg
```

## 配置

见 `config.yaml`。关键项：

| 配置 | 说明 |
|---|---|
| `route_prefix` | 代理路径前缀，默认 `/img` |
| `rules_dirs` | 规则目录列表，所有 `*.json` 都会被读取 |
| `fetch.allow_unmatched` | 未命中规则时是否放行，默认 `false`（403） |
| `fetch.default_referer` | 放行时可用的兜底 referer，`${host}` 会替换为目标 host |
| `cache.ttl` | 图片缓存时长，默认 7 天 |
| `cache.negative_ttl` | 4xx/5xx 结果缓存时长 |
| `cache.max_size_bytes` | 缓存总容量上限，默认 2GiB，0 为不限 |
| `access_log.enabled` | 是否记录访问日志（stdout） |
| `access_log.sample` | 采样比例 0–1 |
| `access_log.only_errors` | 只记录 4xx/5xx |

访问日志本身不滚动，`docker-compose.yml` 已配置 `json-file` driver 的 `max-size: 10m` / `max-file: 3`，总量固定 30MB。

## 与 RSSHub 配合

在 RSSHub 环境变量中设置：

```
HOTLINK_TEMPLATE=https://img.example.com/img/${scheme}/${host}${pathname}${search}
```

`${search}` 保留原查询串（含签名参数）。如需只代理特定域名，打开 `ALLOW_USER_HOTLINK_TEMPLATE=true` 并使用 `image_hotlink_template` / `image_hotlink_domains` 参数。

## 部署

`docker-compose.yml` 与 `Caddyfile.snippet` 是参考配置；Caddy 只做 TLS 与转发。

## 开发

```bash
gofmt -l .
go vet ./...
go test ./...
```
