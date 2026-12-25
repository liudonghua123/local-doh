# local-doh 设计文档

日期：2026-12-25
状态：已批准

## 目标

用 Go 实现一个本地 DNS 服务端，监听 DoH (HTTPS 443)、DoT (TLS 853)、普通 UDP/TCP 53，
支持 RFC 8484 与 Google JSON 两种 DoH 格式，根据正则域名列表将查询分流到不同上游，
使用自签名证书服务 `dev.localhost`，提供彩色日志与 TUI 仪表盘。

## 非目标

- 不做 DNS 拦截/广告过滤（列表命中 = 走指定上游，不是屏蔽）
- 不做持久化缓存（仅内存）
- 不做多用户/鉴权
- 不内置规则热重载（重启生效即可，后续可扩展）

## 架构

```
客户端 (浏览器/系统/路由器)
   │ DoH (443) / DoT (853) / UDP+TCP 53
   ▼
local-doh 服务端
   ├─ DoH handler: RFC 8484 (application/dns-message) + Google JSON (application/dns-json)
   ├─ DoT handler (RFC 7858)
   ├─ UDP/TCP 53 handler
   ├─ 路由器: 域名正则匹配 → 选上游
   ├─ 缓存: 按 TTL 内存缓存
   └─ 统计: QPS/命中率/缓存命中 (供 TUI)
   ▼
Upstream 接口 (三种实现)
   ├─ DoH upstream  (https://dns.google/dns-query ...)
   ├─ DoT upstream  (8.8.8.8:853 ...)
   └─ UDP upstream  (114.114.114.114:53 ...)
```

核心接口（可扩展点）：

```go
type Upstream interface {
    Query(ctx context.Context, msg *dns.Msg) (*dns.Msg, error)
}
```

新协议只需实现该接口并按 scheme（`udp://`、`dot://`、`https://`）注册工厂。

## 路由语义

- 查询域名命中正则列表 → 使用该规则组指定的上游（默认组 `proxy` → `8.8.8.8`）
- 未命中 → 默认上游（默认 `114.114.114.114` UDP）
- 规则组可自定义任意协议上游；默认组也可改为任意 DoH/DoT/UDP 上游

## 配置

YAML 配置文件，优先级：**CLI 参数 > 环境变量 > 配置文件 > 内置默认值**。

```yaml
listen:
  doh: ":443"        # CLI --doh-addr / env LOCAL_DOH_DOH_ADDR
  dot: ":853"        # CLI --dot-addr / env LOCAL_DOH_DOT_ADDR
  udp: ":53"         # CLI --udp-addr / env LOCAL_DOH_UDP_ADDR
  tcp: ":53"         # TCP 与 UDP 各自独立监听，默认同端口 :53（标准 DNS 做法）
tls:
  cert: "certs/dev.localhost.crt"   # 已存在则复用，不存在自动生成
  key:  "certs/dev.localhost.key"
  hosts: ["dev.localhost", "localhost", "127.0.0.1", "::1"]
cache:
  enabled: true
  size: 4096
  min-ttl: 5        # 秒
upstreams:
  default: "udp://114.114.114.114:53"
  groups:
    proxy: "https://dns.google/dns-query"   # 命中列表走这个组
routes:
  - name: "proxy"
    patterns: ["accounts\\.google\\.com.*", "(^|\\.)wikipedia\\.org$", "..."]
```

CLI 参数：`--config`、`--doh-addr`、`--dot-addr`、`--udp-addr`、`--log-level`、
`--no-tui`、`--gen-cert`（仅生成证书后退出）。
环境变量：`LOCAL_DOH_` 前缀。

## 自签名证书

- 首次启动或 `--gen-cert` 时生成 ECDSA P-256 证书，SAN 含
  `dev.localhost / localhost / 127.0.0.1 / ::1`，有效期 825 天，写入 `certs/`
- 已存在则直接加载，不覆盖
- README 写明 Windows 信任导入步骤（受信任的根证书颁发机构）

## 域名列表整理

`docs/domains.txt`（849 条 `DNS Name: xxx`）整理为去重后的正则模式列表：

- `xx.wikipedia.org` / `*.xx.wikipedia.org` 等海量同域条目 → `(^|\.)wikipedia\.org$` 一条
- `accounts.google.com.<cc>` 数十个 → `accounts\.google\.com\.[a-z]{2,}(\.[a-z]{2})?$`
- 前缀通配 `*.foo` → `(^|\.)foo$`；其余逐条转义为字面正则
- 整理结果内置于 `internal/routing/patterns_default.go`，并输出 `docs/domains.regex.txt`

主要覆盖范围：Google 全家、Wikipedia/Wikimedia、Docker Hub、Hugging Face/hf.co、
Claude/Anthropic、ChatGPT/Perplexity、GitHub、jsdelivr 等。

日志显示：命中规则组绿色 `[proxy]`，未命中灰色 `[default]`，错误红色。

## DoH 协议细节

- `GET/POST /dns-query`（RFC 8484），Content-Type `application/dns-message`，
  GET 时 `?dns=` 为 base64url（无 padding）
- Google JSON：`GET /resolve` 与 `/dns-query` 按 Accept 协商，`application/dns-json`，
  响应字段 `Status/Answer[]/Question[]/TTL` 等，与 `https://dns.google/resolve` 对齐
- 不支持的 Content-Type → 415；无效报文 → 400
- 同时服务 `/`（简单状态页，便于浏览器访问 dev.localhost 验证证书）

## TUI 仪表盘

- Bubble Tea + Lipgloss
- 主视图：各监听器状态、QPS、命中/未命中比例条、缓存命中率、最近 20 条查询（彩色）
- `--no-tui` 或非 TTY 环境自动退回纯彩色文本日志
- 快捷键：`q` 退出、`c` 清空统计

## 错误处理

- 上游超时 2s → SERVFAIL（DNS）/ 502（DoH）
- 无效 DoH 请求 → 400；不支持 Content-Type → 415
- 配置文件不存在：使用内置默认值并在日志提示
- 缓存：按响应 TTL 缓存，`min-ttl` 下限；关闭时直通

## 测试

- 路由：正则匹配表驱动测试（含大小写、尾点、多级子域）
- DoH handler：httptest 验证 RFC 8484 与 JSON 两种格式、错误码
- 缓存：TTL 过期、min-ttl 生效
- 上游：mock Upstream 验证转发与超时
- 集成：启动真实监听器，用 dns.Client / HTTP 客户端做端到端冒烟
