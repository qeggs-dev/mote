# 错误与退出码

## 错误信封

进程失败时向 stderr 写一行 JSON；HTTP 错误响应体使用同一形状：

```json
{"error":{"code":"DB_SCHEMA_TOO_NEW","message":"database schema 999 is newer than this binary supports (2)"}}
```

`code` 是稳定契约，上游应按它分支；`message` 仅用于人读和排障，可能调整。任意未知错误统一归入 `INTERNAL`。

## 进程退出码

| 退出码 | 含义 |
|---|---|
| 0 | 正常完成 / 正常关闭 / `--help` / `--version` |
| 1 | 预检失败、Host/Client 启动失败、运行错误 |
| 2 | 命令行用法错误（`USAGE`、`CLIENT_UNKNOWN`） |

## 错误码

| 错误码 | 触发场景 |
|---|---|
| `USAGE` | 未知参数、多余位置参数、非法角色、非法 CLI 子命令 |
| `INTERNAL` | 未归类的内部错误、非法 Host 响应、Provider 或 Agent 运行失败 |
| `ENV_MISSING` | 缺少 `MOTE_HOST_TOKEN` / `MOTE_HOST_URL` 等必需环境 |
| `CONFIG_REQUIRED` | 尚未配置 LLM `base_url` / `model` 就发送对话（HTTP 400） |
| `DB_PATH_INVALID` | 路径为空、是目录或无法解析 |
| `DB_PARENT_MISSING` | 数据库父目录不存在或不是目录 |
| `DB_PERMISSION` | 无权限读取/创建/打开数据库 |
| `DB_NOT_SQLITE` | 文件不是 SQLite |
| `DB_NOT_MOTE` | 合法 SQLite 但不是 mote 数据库 |
| `DB_LOCKED` | 数据库被另一个实例独占 |
| `DB_SCHEMA_TOO_NEW` | 数据库 schema 比当前二进制新（禁止降级打开） |
| `DB_SCHEMA_TOO_OLD` | 数据库 schema 低于可迁移下限 |
| `DB_METADATA_MISMATCH` | 元数据缺失或各版本记录互相矛盾 |
| `DB_CORRUPT` | 数据库损坏 |
| `CLIENT_UNKNOWN` | `--client` 中有未知客户端名 |
| `CLIENT_NOT_FOUND` | 无法启动 Client 可执行文件 |
| `CLIENT_FAILED` | Client 非零退出或启动失败后的汇总错误 |
| `PROTOCOL_INCOMPATIBLE` | 协议三元组不合法或 Host/Client 不兼容 |
| `HOST_START_FAILED` | Host 无法启动、就绪消息无效或 `/version` 不通 |
| `HOST_TIMEOUT` | Host 未在启动超时内报告就绪 |
| `HOST_EXITED` | Host 在预期之前退出或带错误退出 |
| `HOST_SHUTDOWN_FAILED` | 请求 Host 关停失败或未在超时内退出 |
| `HOST_UNREACHABLE` | HTTP 客户端无法连接 Host |
| `UNAUTHORIZED` | Bearer 令牌缺失或错误（HTTP 401） |
| `FORBIDDEN` | WebUI 浏览器 API 写请求缺少 `X-Mote-Web` 或 Origin/Sec-Fetch-Site 非同源（HTTP 403） |
| `BAD_REQUEST` | 非法 JSON、缺少必填字段、空消息、无效 LLM base URL（HTTP 400） |
| `NOT_FOUND` | 未知 HTTP 路径或 session |
| `METHOD_NOT_ALLOWED` | HTTP 方法不支持（带 `Allow` 头） |
| `CONFLICT` | 插话时该 session 没有活跃的 Agent 回合或队列已满（HTTP 409） |
| `HOST_LOCKED` | Host 已锁定，除 status/unlock/lock/shutdown 之外的受保护端点被拒绝（HTTP 423） |

## HTTP 状态映射

- 400：`BAD_REQUEST`（非法 JSON/空文本/配置无效）、`CONFIG_REQUIRED`（未配置模型）、缺失/非法 `X-Mote-Protocol`。
- 401：Bearer 令牌缺失/错误（Host 也为无 cookie 的 WebUI 浏览器 API 返回该错误）；解锁密码错误也返回 401 `UNAUTHORIZED`。
- 403（WebUI 浏览器 API）：缺少 `X-Mote-Web` 或写请求非同源。
- 404：未知路径、session 不存在。
- 405：方法不支持。
- 409：`CONFLICT`（无活跃回合可插话 / 插话队列满）。
- 423：`HOST_LOCKED`（Host 已锁定）。
- 426：协议三元组合法但不兼容；响应头 `X-Mote-Protocol` 为 Host 当前协议。
- 500：`INTERNAL`，例如 Provider 网络错误、Agent 超步数。

## 快速失败的语义

Starter 的只读预检在启动任何子进程前完成，直接以上述错误码结束进程。预检通过后 Host 取锁时仍可能因竞态失败，此时 Host 的 stderr 错误信封会被 Starter 解析并原样返回，因此上游只需处理同一套错误格式。