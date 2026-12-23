# HTTP 协议

Host 绑定 `127.0.0.1:0`，实际地址由内核分配并通过就绪消息交给 Starter，再由 Starter 通过环境变量交给 Client。所有响应带 `Cache-Control: no-store`、`X-Content-Type-Options: nosniff`，并回显 `X-Mote-Protocol: <host protocol>`。

## 版本模型

`GET /version` 的 200 JSON：

```json
{
  "version": "0.1.0-dev",
  "protocol": { "major": 0, "minor": 1, "patch": 0 }
}
```

- `version` 是给人看的可读版本号，不参与兼容判断。
- `protocol` 是给程序判断的三元组字典，三个字段都是非负整数，描述 HTTP API 版本，与二进制版本解耦。
- 兼容规则：`major` 必须相同；Host 的 `minor` 不得低于 Client 要求的 `minor`；`patch` 不参与兼容判断。
- 同一 `major` 内只承诺加法兼容：新增字段/端点可以，修改既有语义或删除必须提升 `major`。
- 版本三元组必须严格为 `MAJOR.MINOR.PATCH`；不符合视为畸形头。

## 端点

| 方法与路径 | 鉴权 | 说明 |
|---|---|---|
| `GET /version` | 无 | 可读版本与协议三元组；也是就绪探针 |
| `GET /api/v1/status` | 是 | Host 状态：PID、启动时间、版本、协议、schema 版本 |
| `POST /api/v1/shutdown` | 是 | 请求 Host 优雅关停，返回 202 与 `{"status":"shutting_down"}` |

受保护请求必须同时带：

```http
Authorization: Bearer <MOTE_HOST_TOKEN>
X-Mote-Protocol: 0.1.0
```

- `Authorization` 缺失或令牌不对 → 401，`WWW-Authenticate: Bearer`，错误码 `UNAUTHORIZED`。
- `X-Mote-Protocol` 缺失或格式非法 → 400，错误码 `PROTOCOL_INCOMPATIBLE`。
- 三元组合法但与 Host 不兼容 → 426 Upgrade Required；响应头 `X-Mote-Protocol` 是 Host 当前协议，响应体错误码 `PROTOCOL_INCOMPATIBLE`。
- 未知路径 → 404，`NOT_FOUND`；不支持的方法 → 405，`METHOD_NOT_ALLOWED` 并带 `Allow`。
- 鉴权先于协议检查：没有有效令牌的请求不会得到协议细节。

### `GET /api/v1/status` 响应示例

```json
{
  "status": "ok",
  "pid": 1234,
  "started_at": "2026-01-02T03:04:05Z",
  "version": "0.1.0-dev",
  "protocol": { "major": 0, "minor": 1, "patch": 0 },
  "schema_version": 1
}
```

`started_at` 是 UTC 的 RFC 3339 时间。`schema_version` 是 Host 当前持有的 SQLite schema 版本。

## 错误响应

HTTP 错误响应体与 stderr 使用同一个错误信封（见 [errors.md](errors.md)）：

```json
{"error":{"code":"UNAUTHORIZED","message":"missing or invalid bearer token"}}
```

上游应按 `code` 判断，不要依赖 `message` 的措辞。

## 就绪握手（stdio，不是 HTTP）

Host 启动并开始提供 HTTP 服务后，在 stdout 输出恰好一行 JSON：

```json
{"type":"ready","url":"http://127.0.0.1:43210","pid":1234}
```

此后 stdout 不再有业务内容；诊断写 stderr。Starter 读到 ready 行后会请求 `/version` 并校验兼容性，再拉起 Client。Host 启动失败时，错误 JSON 信封写到 stderr，退出非零；若失败发生在 ready 之前，Starter 捕获并原样返回该错误。

## 本地边界

- Host 只监听 IPv4 回环地址 `127.0.0.1`。Starter 会拒绝非回环/无端口的 ready URL。
- 临时令牌只通过环境变量传给子进程，不进命令行参数、不写数据库、不出现在状态响应中。
- WebUI 浏览器拿不到 Host 令牌；浏览器与 WebUI Client 之间使用独立的随机会话 key（首次访问后换成 HttpOnly、SameSite=Strict 的 Cookie）。