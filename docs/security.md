# 安全设置、Host 锁定与数据库加密

WebUI 的「设置」弹窗或 Host API 可以设置一个可选的 Host 密码。**不设置密码时，数据库不加密**，行为与之前相同（仅依赖文件系统/用户账户权限与独占锁）。设置密码后，它同时用于：

1. **锁定 Host**：`POST /api/v1/lock` 成功返回 `{"locked":true}`。锁定状态下除 `GET /api/v1/status`、`POST /api/v1/unlock`、`POST /api/v1/lock` 和 `POST /api/v1/shutdown` 之外的受保护 API 返回 HTTP 423，`error.code = "HOST_LOCKED"`。`GET /api/v1/status` 返回 `locked:true`、`schema_version:0`。
2. **解锁 Host**：`POST /api/v1/unlock`，Body `{"password":"…"}`（仍需 Host bearer 令牌与协议头）。密码错误返回 HTTP 401 `UNAUTHORIZED`，且不解密、不改写文件。解锁成功后返回 `{"locked":false}`，Host 恢复所有 API。
3. **数据库加密**：锁定 Host 时，Host 关闭 SQLite 连接，然后用密码派生的密钥加密整个数据库文件（文件魔数 `MOTEDB01`）。如果 Host 在解锁状态且设置了密码时正常退出（包括 `POST /api/v1/shutdown` / 取消 ctx），也会先关闭连接并加密文件。下次启动发现加密文件时，Host 直接进入锁定状态（只提供 `/version`、认证后的 `/status`/`/unlock`/`/shutdown`），输入密码解锁后才打开 SQLite 与恢复数据。**不设置密码**时退出不加密、也不进入锁定态。
   - 加密信封：`[8 字节 magic][16 字节随机 salt][12 字节随机 nonce][AES-256-GCM ciphertext+tag]`；密钥由 PBKDF2-HMAC-SHA256（120,000 次迭代，32 字节）派生。salt/nonce 每次加密重新随机生成。明文先经校验必须是 SQLite 数据库，密文原子替换原文件（同目录临时文件 + rename）。
   - 密码只保存在 Host 进程内存中（解锁期间）；锁定后清除内存中的密码，解锁必须重新输入。密码不写入数据库、日志、API 响应或页面 localStorage。加密文件无法用错误密码恢复；忘记密码即不可恢复。
   - **边界（请明确）**：这是整文件静态加密，不是 SQLite 页级透明加密。Host 已解锁并运行时，SQLite 连接需要可读写的明文数据库文件（与之前一样位于原数据库路径）；因此运行中的明文文件仍在磁盘上。锁定时、以及带密码正常退出后文件为密文。进程被强杀或崩溃且当时处于解锁状态时，不会自动加密。密码保护用于 at-rest 锁定/正常退出；不防御同一账户下可读取进程内存或运行中文件的攻击者，也不替代操作系统账户与文件权限保护。
   - 数据库 sidecar（如 WAL/SHM）使用默认 SQLite 模式，正常退出并加密时由关闭的连接收尾；不要在 Host 运行时复制该数据库。备份方式：锁定 Host 后复制原数据库文件（密文）与记忆中的密码。
4. **密码管理**：`PUT /api/v1/security/password`，Body `{"current_password":"…","new_password":"…"}`（Host 令牌 + 协议头）。首次设置 current 可空；已设置后修改/移除必须提供正确 current，否则 401。`new_password:""` 移除密码。密码更新不会重置当前内存/连接状态；新的锁定/下一次正常退出会使用新密码。锁定状态下该 API 返回 423。
   - 密码长度最多 512 字节，不 trim 首尾空格（按输入字节用于 PBKDF2）。API 响应只有 `{"password_set":bool}`，`GET /api/v1/config` 的 `password_set` 表示当前是否启用密码。

## 设置中心（API 与 WebUI 对应）

`GET /api/v1/config` / `PUT /api/v1/config` 与 WebUI `GET/PUT /api/ui/config` 扩展了（旧的 base_url/model/api_key 调用仍兼容）：

| 字段 | 说明 |
|---|---|
| `protocol` | `openai`（OpenAI 兼容 Chat Completions，默认）/`anthropic`（Messages）/`gemini`（Google Gemini generateContent） |
| `reasoning_effort` | `""`（默认，不发送）/`low`/`medium`/`high`。OpenAI 兼容：`reasoning_effort`；Anthropic：启用 thinking budget；Gemini：`thinkingConfig.thinkingBudget`（详见各 provider） |
| `system_prompt` | 自定义初始系统提示词；空=内置默认。非空会替换角色/工作区描述，但 Host 追加「每次工具调用必须带 description」的规则，避免破坏工具契约。最多 20000 字符 |
| `context_limit_tokens` | 当前模型的上下文预算；默认 128000，范围 1..4,000,000；按模型保存（`llm.model_context_profiles`） |
| `compact_after_tokens` | 当前模型自动压缩阈值；默认上限 75%（96000），`0` 表示自动 75%，必须 `<= context_limit_tokens` |
| `keep_recent_messages` | 压缩后保留的安全 tail 条数；默认 100，范围 0..1000 |
| `send_reasoning` | 是否回传此前 assistant reasoning（默认 false；Provider 协议限制见 [llm.md](llm.md)） |
| `password_set` | 只读布尔：当前 Host 进程是否持有一个已设的密码 |

`PUT` 的 `reasoning_effort` / `system_prompt` 是可选 JSON 字段：省略或 null 保持原值；显式 `""` 清除。`protocol` 省略/空保持原值。三项 context 数字与 `send_reasoning` 是每模型独立的可选字段：省略或 null 保留该模型原值；同时改 model 时新值写到新模型名下；不发送这些字段的旧客户端不会清掉它们。所有校验通过后才写入。

## 相关 API（新增）

- `POST /api/v1/sessions/{id}/steer` Body `{"text":"…"}`：仅当该会话有一个通过 `POST .../messages` 启动、尚未结束的 Agent 回合时接受，返回 202 `{"accepted":true}`。没有活跃回合（已结束或其它会话）返回 409 `CONFLICT`。文本在**下一个步骤边界**被 Agent 追加为 `user/message` 进入日志与模型可见历史（例如当前模型响应结束后/工具执行完成后；如果响应本来要结束回合，也会再跑一步处理插话）。队列容量 32，满时 409。
- `GET /api/v1/sessions/{id}/export`：返回 `wire.SessionExport` JSON 文档：
  ```json
  {"format":"mote-session-log","version":1,"exported_at":"2026-12-24T…Z","session":{"id":"…","title":"…",…},"entries":[…]}
  ```
  `entries` 与 `GET .../messages` 的 entries 相同（完整 append-only 日志，含 reasoning/tool calls/steer user messages）。WebUI「导出日志」按钮通过 `GET /api/ui/sessions/{id}/export` 获取后下载 `mote-session-<id>.json`。导出不包含 Host bearer、API Key 或明文密码。
