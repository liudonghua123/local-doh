# local-doh

本地 DoH/DoT/DNS 服务端（Go），支持 RFC 8484 与 Google JSON，按正则域名列表分流。

## 功能

- **DoH**：RFC 8484（`application/dns-message`）+ Google JSON（`application/dns-json`）
- **DoT**：DNS over TLS (:853)
- **UDP/TCP**：传统 53 端口监听
- **正则分流**：命中域名列表走指定上游组，未命中走默认上游
- **缓存**：内置 TTL 缓存（默认开启，4096 条，minTTL 5s）
- **证书**：自签名证书自动生成（`certs/dev.localhost.crt` / `.key`）
- **TUI**：bubbletea 仪表盘；`--no-tui` 用彩色日志

## 快速开始

```bash
go run . --gen-cert          # 生成自签名证书 (certs/dev.localhost.crt / dev.localhost.key)，生成后退出
go run .                     # 启动（TUI）；--no-tui 用彩色日志
```

不指定 `--gen-cert` 也没关系：正常启动时若证书缺失会自动生成（`tlsutil.Ensure`）。

监听：DoH :443 / DoT :853 / UDP+TCP :53

## Windows 信任证书

`certmgr.msc` → 受信任的根证书颁发机构 → 导入 `certs/dev.localhost.crt`，
或将证书加入浏览器信任库。导入后 `https://dev.localhost` 无告警。

## 配置

优先级：**CLI > 环境变量（`LOCAL_DOH_*`，如 `LOCAL_DOH_DOH_ADDR`）> 配置文件（`--config`）> 默认值**。

```bash
local-doh --config config.yaml --doh-addr :8443 --no-tui
```

参考 `config.example.yaml`。环境变量：`LOCAL_DOH_DOH_ADDR`、`LOCAL_DOH_DOT_ADDR`、`LOCAL_DOH_UDP_ADDR`、`LOCAL_DOH_LOG_LEVEL`、`LOCAL_DOH_NO_TUI`（1/true/yes）。

### CLI 标志

| 标志 | 说明 |
|---|---|
| `--config` | YAML 配置文件路径 |
| `--doh-addr` | DoH 监听地址（默认 `:443`） |
| `--dot-addr` | DoT 监听地址（默认 `:853`） |
| `--udp-addr` | UDP/TCP 监听地址（默认 `:53`，同时作用于两者） |
| `--log-level` | 日志级别：debug / info / warn / error |
| `--no-tui` | 禁用 TUI，改用彩色日志 |
| `--gen-cert` | 生成自签名证书后退出（已存在则跳过） |
| `--version` | 打印版本号后退出 |

## 路由与上游

默认路由：命中 `docs/domains.regex.txt`（253 条正则，对应 849 个域名）→ `udp://8.8.8.8:53`（组 `proxy`），
未命中 → `udp://114.114.114.114:53`。默认列表内置于 `internal/routing/patterns_default.go`；
配置文件中给出 `routes` 时会完全覆盖默认列表。

上游支持三种 scheme：

- `udp://host[:53]` — 普通 DNS
- `dot://host[:853]` — DNS over TLS
- `https://host/dns-query` — DoH 上游

## 端点

- `POST/GET /dns-query`（`application/dns-message`）— RFC 8484；`Accept: application/dns-json` 时返回 Google JSON
- `GET /resolve?name=x&type=A` — Google JSON（`application/dns-json`）
- `GET /` — 状态页

## TUI 快捷键

- `q` 或 `Ctrl+C` — 退出
- `c` — 清空统计（计数器归零并清空最近查询）

## 测试

```bash
go test ./...
```
