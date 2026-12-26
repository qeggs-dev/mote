# HTTP 协议

Host 绑定 `127.0.0.1:0`，实际地址由内核分配并通过就绪消息交给 Starter，再由 Starter 通过环境变量交给 Client。所有响应带 `Cache-Control: no-store`、`X-Content-Type-Options: nosniff`，并回显 `X-Mote-Protocol: <host protocol>`。

## 版本模型

`GET /version` 的 200 JSON：

```json
{
  "version": "0.2.0-dev",
  "protocol": { "major": 0, "minor": 2, "patch": 0 }
}
```

- `version` 是给人看的可读版本号，不参与兼容判断。
- `protocol` 是给程序判断的三元组字典，三个字段都是非负整数，描述 HTTP API 版本，与二进制版本解耦。
- 兼容规则：`major` 必须相同；Host 的 `minor` 不得低于 Client 要求的 `minor`；`patch` 不参与兼容判断。
- 同一 `major` 内只承诺加法兼容：新增字段/端点可以，修改既有语义或删除必须提升 `major`。
- 版本三元组必须严格为 `MAJOR.MINOR.PATCH`；不符合视为畸形头。0.2.0 是加法扩展（config/session/chat 端点、`entries` 字段、schema v3），0.1.0 客户端仍被 0.2.0 Host 接受。

## 端点

| 方法与路径 | 鉴权 | 说明 |
|---|---|---|
| `GET /version` | 无 | 可读版本与协议三元组；也是就绪探针 |
| `GET /api/v1/status` | 是 | Host 状态：PID、启动时间、版本、协议、schema 版本、`locked`、**`workspace`**（基/候选路径；锁定时仍可用）、**`sandbox_mode`**（`pending` | `workspace` | `none`） |
| `POST /api/v1/shutdown` | 是 | 请求 Host 优雅关停，返回 202 与 `{"status":"shutting_down"}` |
| `GET /api/v1/config` | 是 | 脱敏配置：active 供应商的 `base_url`、`model`、`api_key_set`、`protocol`、`reasoning_effort`，全局 `system_prompt`、当前模型生效的 `context_limit_tokens` / `compact_after_tokens` / `keep_recent_messages` / `send_reasoning` / `streaming`、`password_set`、全局 `cli_language`；另返回全部脱敏供应商 `providers` 与 `active_provider_id` |
| `PUT /api/v1/config` | 是 | 兼容旧客户端的 active 供应商更新：写入 active 的 base_url/model/protocol/reasoning_effort/api_key/`provider_name` 与全局提示词/`cli_language`/上下文/回传/流式设置；`api_key` 为空保留原 key、`cli_language`/`provider_name` 省略保持；无供应商时用合法 base_url+model 创建 `default` 并激活 |
| `POST /api/v1/config/models` | 是 | 模型列表发现：body `{base_url, protocol?, api_key?}` → `{models:[…]}`（排序去重）。未填 key 时仅当 base_url（忽略尾斜杠）与协议匹配已保存配置才复用已存 key；错误码 `MODEL_LIST_FAILED` / `MODEL_LIST_TIMEOUT` / `MODEL_LIST_EMPTY`；key 永不出现在响应/错误中 |
| `GET /api/v1/providers` | 是 | 列出全部供应商（脱敏 `wire.LLMProvider`：id/name/protocol/base_url/model/api_key_set/reasoning_effort/active）与 `active_provider_id`；无 provider 时 `providers: []` |
| `POST /api/v1/providers` | 是 | 新增供应商，body `wire.ProviderRequest`（name/protocol/base_url/model/api_key/reasoning_effort/activate?）；返回 201 `{provider,providers,active_provider_id}`；首个供应商或 `activate:true` 成为 active；重名 409、非法 400 |
| `PUT /api/v1/providers/{id}` | 是 | 全量更新供应商非密钥字段 + 可选 `api_key`（空保留、`clear_api_key:true` 清空）；不改 active；返回 `{provider,providers,active_provider_id}`；未知 id 404 |
| `DELETE /api/v1/providers/{id}` | 是 | 删除供应商并返回新列表；删除 active 时自动激活剩余列表第一项，删空则 active 为空且清理 legacy 镜像 |
| `POST /api/v1/providers/{id}/activate` | 是 | 切换并持久化 active，返回 `{provider,providers,active_provider_id}` |
| `GET /api/v1/webui` | 是 | 读取当前 Host 实例内存中注册的 WebUI 浏览器登录链接：`{"available":true,"url":"http://127.0.0.1:<port>/?key=<browser-key>"}` 或 `{"available":false,"url":""}`；锁定时仍可用；`Cache-Control: no-store` |
| `PUT /api/v1/webui` | 是 | 注册/替换当前 WebUI 链接；body `{"url":"http://127.0.0.1:<port>/?key=<browser-key>"}`；严格校验（见「WebUI 链接注册」）；成功 200 返回 `{"available":true,"url":"…"}`，非法 URL 400 `BAD_REQUEST`；锁定时仍可用 |
| `DELETE /api/v1/webui` | 是 | compare-and-delete：body `{"url":"…"}` 必须与当前注册 URL 完全相等才清空，否则成功但保留当前链接（旧 WebUI 退出不会误删新注册）；body 非法 400；200 返回操作后的 `{"available","url"}`；锁定时仍可用 |
| `GET /api/v1/sessions` | 是 | 会话列表（`updated_at` 降序） |
| `POST /api/v1/sessions` | 是 | 创建会话；body 可选 `{"title":"..."}`；返回 201 |
| `GET /api/v1/sessions/{id}/messages` | 是 | 会话元数据 + 模型可见消息 `messages` + 完整日志 `entries`（`seq` 升序） |
| `POST /api/v1/sessions/{id}/messages` | 是 | 运行一轮 Agent（同步，非流式），返回最终回答与历史；即使该模型 streaming=true 也强制走原有非流式 Provider 路径 |
| `POST /api/v1/sessions/{id}/messages/stream` | 是 | 同一回合链路的 SSE 流式端点（`text/event-stream`，事件见下与 [streaming.md](streaming.md)）；成功以 `done` 事件返回完整 `wire.SendMessageResponse` |
| `POST /api/v1/sessions/{id}/steer` | 是 | 向进行中的回合插话（202 `{"accepted":true}`；没有活跃回合一 → 409 `CONFLICT`） |
| `GET /api/v1/sessions/{id}/approval` | 是 | 当前进行中回合的待审批请求：`{"pending":null}` 或 `{"pending":{id,tool,description,action,target,reason,workspace}}`；会话不存在 404 |
| `POST /api/v1/sessions/{id}/approval` | 是 | 决定：body `{"id":"apr-…","approve":true\|false}`；200 `{"ok":true,"id":"…","approve":…}`；无 pending/过期 id/gate 关闭 → 409 `CONFLICT`；缺 id 或缺 boolean approve → 400 |
| `GET /api/v1/sessions/{id}/export` | 是 | 导出完整 Session Log JSON（`wire.SessionExport`） |
| `PUT /api/v1/security/password` | 是 | 设置/修改/移除 Host 密码（需当前密码若已设置；响应只有 `password_set`） |
| `POST /api/v1/lock` | 是 | 锁定 Host 并加密数据库（需要已设置密码）；返回 `{"locked":true}` |
| `POST /api/v1/unlock` | 是 | 用密码解锁并解密数据库；body `{"password":"…"}`；错误 401 |

受保护请求必须同时带：

```http
Authorization: Bearer <MOTE_HOST_TOKEN>
X-Mote-Protocol: 0.2.0
```

- `Authorization` 缺失或令牌不对 → 401，`WWW-Authenticate: Bearer`，错误码 `UNAUTHORIZED`。
- `X-Mote-Protocol` 缺失或格式非法 → 400，错误码 `PROTOCOL_INCOMPATIBLE`。
- 三元组合法但与 Host 不兼容 → 426 Upgrade Required；响应头 `X-Mote-Protocol` 是 Host 当前协议，响应体错误码 `PROTOCOL_INCOMPATIBLE`。
- 未知路径或未知 session → 404，`NOT_FOUND`；不支持的方法 → 405，`METHOD_NOT_ALLOWED` 并带 `Allow`。
- 鉴权先于协议检查：没有有效令牌的请求不会得到协议细节。

### `GET /api/v1/status`

```json
{
  "status": "ok",
  "pid": 1234,
  "started_at": "2026-01-02T03:04:05Z",
  "version": "0.2.0-dev",
  "protocol": { "major": 0, "minor": 2, "patch": 0 },
  "schema_version": 4,
  "locked": false,
  "workspace": "C:\\work\\repo",
  "sandbox_mode": "workspace"
}
```

### 配置

`GET /api/v1/config`：

```json
{"base_url":"https://api.example.test/v1","model":"example-model","api_key_set":true,"protocol":"openai","reasoning_effort":"high","system_prompt":"","context_limit_tokens":128000,"compact_after_tokens":96000,"keep_recent_messages":100,"send_reasoning":false,"streaming":true,"password_set":false,"cli_language":"en"}
```

`PUT /api/v1/config` 请求体：

```json
{"base_url":"https://api.example.test/v1","model":"example-model","api_key":"sk-...","protocol":"openai","reasoning_effort":"high","system_prompt":"You are a focused pair programmer.","context_limit_tokens":200000,"compact_after_tokens":150000,"keep_recent_messages":50,"send_reasoning":false,"streaming":true,"cli_language":"ja"}
```

- `base_url` 与 `model` 必填；`base_url` 必须是带 host 的 http(s) URL。
- `api_key` 可选；为空/省略表示保留已保存的 key。响应从不包含 key，只有 `api_key_set`。
- `protocol` 可选：`openai`（默认）/`anthropic`/`gemini`；省略保持原值。`reasoning_effort` 可选 `low`/`medium`/`high` 或显式空串清除；`system_prompt` 空串恢复内置默认。两者省略/null 保持原值，校验失败返回 400 且不写入任何字段。
- `cli_language` 是 **Host 全局**（不属于某模型）的 CLI 默认界面语言：存于 settings 的 `cli.language`，默认 `en`，`GET /api/v1/config` 总会回显。取值为 12 个 locale code 之一：`zh-CN`、`zh-TW`、`en`、`ja`、`ko`、`es`、`fr`、`de`、`it`、`pt-BR`、`ru`、`vi`；校验大小写不敏感并规范化成 canonical 形式（如 `JA`→`ja`、`pt-br`→`pt-BR`）。`ConfigUpdateRequest` 用 `*string`：省略或 `null` 保持原值（旧客户端不覆盖）；显式空串/纯空白重置为默认 `en`；其它非法值返回 400 `BAD_REQUEST`，整次更新不写入任何字段。**仅 `cli_language` 非 nil 且其它字段（base_url/model/api_key/protocol/reasoning/system/context/streaming）全空时**，PUT 不需要 `base_url`/`model`（未配置模型也能设置语言）；只要带了非空 base_url 或 model 就仍按上面的必填规则校验。
- 上下文、推理回传与流式设置是**每模型**一份，存在 `settings` 的 `llm.model_context_profiles` JSON map 中；新值写入本次生效的 `model` 名下。`context_limit_tokens`（默认 128000，范围 1..4,000,000）、`compact_after_tokens`（默认 limit 的 75%=96000；`0` 表示自动 75%，必须 `<= context_limit_tokens`）、`keep_recent_messages`（默认 100，范围 0..1000）、`send_reasoning`（默认 false）、`streaming`（默认 **true**，per-model 布尔开关）。这些字段在 `ConfigUpdateRequest` 中是指针：省略或 JSON `null` 保留目标模型原值；旧客户端不发送它们不会清除 per-model 值。
- 上下文解析优先级：该模型显式字段 > 环境变量回退（仅未显式设置的 limit/threshold）> built-in 默认。`PUT` 在写任何设置前校验字段及合并后的 `compact_after_tokens <= context_limit_tokens`，非法返回 400 `BAD_REQUEST` 且不产生部分写入。`GET` 返回当前模型生效的合并值。详见 [context-compaction.md](context-compaction.md)；`send_reasoning` 的 Provider 支持与限制见 [llm.md](llm.md)。
- 配置存入 SQLite 的 `settings`；设置密码并锁定/正常退出后数据库整体加密，未设置密码则保持明文。未配置时对话返回 400 `CONFIG_REQUIRED`。
- 锁定状态：除 `GET /api/v1/status`、`POST /api/v1/unlock`、`POST /api/v1/lock`、`POST /api/v1/shutdown` 与 `GET/PUT/DELETE /api/v1/webui` 之外的受保护端点返回 423 `HOST_LOCKED`；`/api/v1/providers*` 同样受保护。
- 旧 `GET/PUT /api/v1/config` 字段继续兼容；多供应商时顶层 base_url/model/api_key_set/protocol/reasoning_effort 是 active provider 的镜像，`providers` 始终不含 API key（仅 `api_key_set`）。

### 多供应商配置

- Host 在 `settings` 中保存 `llm.providers`（profile 数组：id/name/protocol/base_url/model/api_key/reasoning_effort）与 `llm.active_provider_id`；旧 `llm.base_url/model/api_key/protocol/reasoning_effort` 仅保留为 active 镜像。读取时若没有 provider 而旧 base_url 或 model 非空，自动迁移为 id=`default`、name=`Default` 的供应商并激活；旧配置为空不创建。每次变更同步 mirror；无 active 时清空 mirror。
- `name` trim 后 1–80 字符、大小写不敏感唯一；`protocol` 为空默认 `openai`，合法 `openai|anthropic|gemini`；`base_url` 必填合法 http(s)；`model` 必填；`reasoning_effort` 合法 `""|low|medium|high`；非法参数 400、重名 409、未知 id 404。新供应商 id 由 Host 用 crypto/rand 生成 `p_<32 hex>`（`default` 保留给迁移）。
- `ProviderRequest`：`name/protocol/base_url/model/reasoning_effort/activate?`，`api_key` 可空；更新时空 `api_key` 保留原值、`clear_api_key:true` 清空、非空覆盖；任何响应/错误都不回显 key。新建时无 active 或 `activate:true` 才成为 active；PUT provider 忽略 `activate`；删除 active 自动选第一个剩余项，删除全部则 active 为空。
- 运行时 `buildAgent`/`readLLMConfig` 使用 active profile 的协议/base_url/model/api_key/reasoning_effort；`system_prompt`、per-model `llm.model_context_profiles`（按模型名，含 context limit/compact/keep_recent/send_reasoning/streaming）、全局 `cli_language`、安全密码保持原语义。并发读取/变更由 Host provider 锁串行化，legacy mirror 与 profile 在同一写路径更新。
- `PUT /api/v1/config` 新增可选指针字段 `provider_name`：带合法 base_url/model 时可重命名 active provider（空/超长 400、重名 409）；仅 `provider_name` 不可能绕过 base_url/model 校验（纯 `cli_language` 仍可不带 endpoint）。无 provider 时带 `provider_name` 可命名新建的 `default`。
- CLI/TUI 的 `/config ...` 与 WebUI 设置中心都覆盖供应商 CRUD/active 切换、全字段配置、模型列表、密码与锁定/解锁；命令语法见 [cli.md](cli.md#完整配置命令多供应商与-webui-对等)，WebUI 界面/代理见 [webui.md](webui.md)。

### 模型列表发现

`POST /api/v1/config/models` 用设置页填写的 Base URL / 协议 / API Key 拉取模型目录。请求（需 Bearer + `X-Mote-Protocol`；锁定 423）：

```json
{"base_url":"https://api.example.test/v1","protocol":"openai","api_key":"sk-..."}
```

- 字段校验：`base_url` 必填且必须是带 host 的 http(s) URL（允许 localhost/自建地址，不限制外网）；`protocol` 可省略（默认 `openai`，大小写不敏感）且只能是 `openai`/`anthropic`/`gemini`；`api_key` 可省略，但为空时只有**已保存 key 存在，且 `base_url`（仅忽略尾斜杠）与 `protocol` 都和已保存配置一致**才复用（Host 端读取已存 key，绝不回显或转发到别的 origin）；否则 400 `BAD_REQUEST`。请求里的 key 覆盖已存 key。
- **OpenAI 兼容**：`GET {base_url}/models`（只去尾斜杠，保留已有版本路径，如 `https://api.openai.com/v1` → `/v1/models`），`Authorization: Bearer <key>`；解析 `data[].id`。
- **Anthropic**：`GET {apiRoot}/models`，`x-api-key: <key>` + `anthropic-version: 2023-06-01`；`base_url` 可为裸 host（拼 `/v1/models`）、以 `/v1` 结尾、完整 `/v1/messages` 或 `/v1/models`（与 messages 端点共用同一 base URL 规范化）；`limit=1000` 并按 `has_more`/`last_id` 跟随 `after_id`（最多 20 页）；解析 `data[].id`。
- **Gemini**：`base_url` 按 generateContent 规则（裸 host 补 `/v1beta`；已有 `/v1beta` 或 `/v1` 保留）后 `GET {root}/models?pageSize=1000`；`x-goog-api-key: <key>` 只放请求头（不在 URL 查询里）；按 `nextPageToken` 跟随 `pageToken`（最多 20 页）；解析 `models[].name` 并去掉 `models/` 前缀。
- 响应：`200 {"models":["…"]}`——trim、去空、去重并按字符串升序排序（三协议一致，由 `internal/llm/modellist` 共享）；`models` 永不为 null；没有 key 字段。
- 错误（错误信封同错误响应章节）：请求校验失败 400 `BAD_REQUEST`；上游非 2xx/无效 JSON/网络失败 502 `MODEL_LIST_FAILED`；20s 超时 504 `MODEL_LIST_TIMEOUT`；空列表 502 `MODEL_LIST_EMPTY`。上游错误 body 最多保留 2KB 预览，key 被替换为 `[REDACTED]`；错误/响应/日志中都不出现 key；若模型名意外包含 key 同样替换为 `[REDACTED]`。模型目录请求不跟随重定向（避免自定义鉴权头被重放），3xx 按非 2xx 错误处理；响应体上限 4MiB。

### WebUI 链接注册

`GET/PUT/DELETE /api/v1/webui` 用于让同一 Host 实例中的 CLI `/web` 重新打印当前 WebUI 的浏览器登录链接（响应 `wire.WebUIResponse{available,url}`，请求 body `wire.WebUIURLRequest{url}`）。它和其他受保护端点一样需要 `Authorization: Bearer <MOTE_HOST_TOKEN>` 与兼容的 `X-Mote-Protocol`（缺失/错误 → 401/400/426）；支持 `GET`/`PUT`/`DELETE`，其他方法返回 405 `METHOD_NOT_ALLOWED` 与 `Allow: GET, PUT, DELETE`。

- **仅内存、按 Host 实例**：注册表只存在 Host 进程内存（互斥保护），不写 SQLite/settings、日志或配置响应；Host 启动时为空，重启/实例结束后自然丢失，多个 Host 实例互不影响。新的 `PUT` 直接替换当前链接；`DELETE` 只清除与 body 中 `url` 完全相等的当前链接（compare-and-delete），旧 WebUI 退出时不会误删后来注册的新链接；不匹配或重复删除都是成功的 no-op，响应报告当前状态。
- **GET**：未注册时 `200 {"available":false,"url":""}`；已注册时 `200 {"available":true,"url":"http://127.0.0.1:<port>/?key=<browser-key>"}`。响应沿用全局 `Cache-Control: no-store`。
- **PUT 严格校验**（失败 400 `BAD_REQUEST`，现有注册不变，错误不回显提交的 URL/key）：总长不超过 2048 字节；严格小写 `http://`；host 只能是 `127.0.0.1` 且必须带显式、规范十进制端口 1..65535；path 必须为 `/`；query 只能有且只有一个非空 `key` 参数（不超过 512 字节，解码后不含空白/控制字符）；拒绝 userinfo、opaque、fragment、反斜杠、空白/控制字符、编码路径及其他 query 参数。因此只接受内置 WebUI Client 打印的浏览器登录 URL 形状，不能注册任意 URL、HTTPS 或其他 host。
- **DELETE**：body `{"url":"…"}` 必填并同样校验，否则 400；URL 比较使用常数时间比较。
- **锁定时可用**：`/api/v1/webui` 在 `lockedRouteAllowed` 中，Host 锁定时 `GET/PUT/DELETE` 仍正常工作（WebUI 启动注册、CLI `/web` 查询不受锁定影响）；其他受保护路由仍返回 423，lock/unlock/密码流程不变。
- **安全边界**：响应包含浏览器登录 key，因此只通过受 Host bearer 保护的 Host API 暴露；任何持有 Host bearer 的进程本就可访问 Host 的全部能力，CLI `/web` 只打印该 URL，绝不打印 Host bearer。浏览器侧没有新增 `/api/ui/webui` 之类的代理路由，`/api/ui/*` 不透传注册表；key 不写入数据库。终端滚动记录/输出中会显示该 URL，用户应避免公开分享。
- **生命周期**：`clientweb.Run` 在监听成功并生成随机 key 后，先以 2 秒超时尽力 `PUT` 注册打印的完整 URL，再打印启动 banner；注册失败（如旧 Host 404/超时）被忽略，WebUI 正常启动。退出时用全新的 1 秒上下文尽力 `DELETE` 同一 URL（独立于已运行的 ctx），不阻塞正常关闭，也不会误删新注册。

### 审批（提权工具 / Workspace 沙盒同意）

阶段 15 起，workspace 模式下普通文件/搜索/shell 工具在 Workspace 内直接执行；越界普通工具**不再**调用审批，而是直接返回 `sandbox denied: ... outside workspace ...` 工具错误（提示对应 `*_elevated` 工具）。显式 `*_elevated` 工具（`read_file_elevated` 等 7 个）在 workspace 模式下每次调用先 `approval.Ask`（每回合一个 `approval.Gate`，绑在回合 context）；`none` 模式下直接执行不审批；`pending` 下先出现沙盒同意，批准后 elevated 还需第二次提权审批。Host 把 pending 暴露给同一 session 的 `GET /api/v1/sessions/{id}/approval`；`POST /api/v1/sessions/{id}/approval` 提交决定。协议/wire 字段没有变化，复用既有审批 UI。

请求对象（`wire.ApprovalRequest`，elevated 示例）：

```json
{"id":"apr-3-9f1c2a4b5d6e","tool":"read_file_elevated","description":"Read the external release notes with elevated access","action":"elevated_read","target":"D:\\outside\\notes.txt","reason":"Elevation requested: this operation will run WITHOUT the workspace sandbox (unsandboxed) and may access paths outside the workspace.","workspace":"D:\\work\\repo"}
```

- `GET` 无活跃回合或无 pending → `200 {"pending":null}`（不是 404；仅会话不存在才是 404）。`reason` 可省略；`workspace` 始终是 Host 的规范 Workspace 路径（只读字段）。
- `POST` 的 `approve` 必须显式给布尔值（Go 端用 `*bool`）；缺少 id 或 approve 返回 400 `BAD_REQUEST`。id 不匹配当前 pending → 409 且 pending **不被清除**；无 pending（从未有、已决定、回合结束/取消已清理）→ 409。成功只接受一次：第二次 POST 同一 id 也是 409。并发决定只有一个成功。
- 决定会解除 `POST /api/v1/sessions/{id}/messages` 的阻塞：批准 → 工具继续执行并把结果写入日志；拒绝 → 工具返回 `approval denied by user: ... <description> ... <target>` 的 `is_error=true` 结果，模型可以继续或改方案。客户端取消 SendMessage HTTP 请求 → 回合 ctx 取消 → 清 pending 并取消 Ask（返回 ctx 错误，不是正常结果）；回合结束时 gate 关闭。
- 子代理共享父回合 gate 但只有四个普通文件工具：`pending` 时子的首次文件调用可在**父会话**触发沙盒同意；进入 workspace 后子的越界普通文件操作直接 sandbox denied，**不弹审批也不能 elevated**。
- 错误码：沿用 `CONFLICT`（409，区分 no pending / stale id）。`GET/POST` 都走既有 Bearer + `X-Mote-Protocol` + 锁定 423 保护。
- **Workspace 沙盒同意**（阶段 12B）复用同一个 pending 协议：`sandbox_mode=pending` 时第一次文件/shell/搜索工具调用前会出现 `tool:"workspace"`、`action:"sandbox"`、`target`/`workspace`=候选路径的请求；`description` 说明候选路径与拒绝后为 no-sandbox，`reason` 给出未设置/无效原因及触发工具。`approve:true` 建立目录并进入 workspace 模式：触发者若是 `*_elevated`，同一调用还需第二次提权审批；若普通工具则按 workspace 规则继续（越界直接 denied）。`approve:false` 进入 `none`（no-sandbox）模式并让当前工具调用继续（普通与 elevated 都直接无边界执行，不再二次审批）。无 approver / gate 关闭 / ctx 取消保持 pending 并 fail closed。
- **后台任务池**（阶段 12B）不新增 HTTP 端点：`async_run`/`wait_task`/`task_status`/`task_list`/`cancel_task` 是普通模型工具，走 `POST .../messages` 的同一条回合链路；任务只在 Host 内存，重启/锁定即丢；关机取消全部。详见 [tasks.md](tasks.md)。
- 详细设计与客户端见 [workspace-approval.md](workspace-approval.md)。

### 插话、导出与锁定

- **插话**：`POST /api/v1/sessions/{id}/steer` 只在同一 session 的 `POST .../messages` 回合进行中接受（202）。消息不会立即写日志，而是在 Agent 下一个步骤边界作为 `user/message` 追加并进入下一轮模型上下文；若当前响应原本就要结束回合，Host 会再执行一步处理插话。无活跃回合、会话不符或队列满 → 409 `CONFLICT`。
- **导出**：`GET /api/v1/sessions/{id}/export` 返回 `{"format":"mote-session-log","version":1,"exported_at":"…Z","session":{…},"entries":[…]}`；`entries` 是完整 append-only log。不包含 API Key 或 Host bearer。
- **锁定/解锁/密码**：详见 [security.md](security.md)。`POST /api/v1/lock` 关闭 SQLite 连接、加密数据库文件并返回 `locked:true`；`POST /api/v1/unlock` 用密码解密并恢复，错密码 401 `UNAUTHORIZED`；`PUT /api/v1/security/password` 管理密码。密码只保存在 Host 进程内存，不写数据库/日志/响应。


### 会话与消息

`POST /api/v1/sessions` 返回 201：

```json
{"session":{"id":"ses_...","title":"New chat","created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-02T03:04:05Z"}}
```

`messages` 是**模型可见上下文投影**，使用 provider-neutral 结构（`internal/llm.Message`）；它不包含思维链、usage 或 tool/call 审计行：

```json
{"role":"assistant","content":"","tool_calls":[{"id":"call_1","name":"edit_file","arguments":"{\"description\":\"Update notes.txt greeting\",\"path\":\"notes.txt\",\"old_text\":\"a\",\"new_text\":\"b\"}"}]}
{"role":"tool","content":"Purpose: Update notes.txt greeting\nedited notes.txt (1 replacement)","tool_call_id":"call_1","name":"edit_file"}
```

`entries` 是完整的 append-only session log（schema v3 的 `session_log` 表），按 `seq` 升序，包含思维链与工具调用/结果：

```json
{"seq":1,"type":"user/message","time":"2026-01-02T03:04:05Z","data":{"text":"please edit notes.txt"}}
{"seq":2,"type":"assistant/message","time":"2026-01-02T03:04:06Z","data":{"content":"","reasoning":"I should use edit_file.","tool_calls":[{"id":"call_1","name":"edit_file","arguments":"{...}"}],"finish_reason":"tool_calls","usage":{"prompt_tokens":20,"completion_tokens":5,"total_tokens":25,"cache_hit_tokens":12},"duration_ms":1200}}
{"seq":3,"type":"tool/call","time":"2026-01-02T03:04:06Z","data":{"call_id":"call_1","name":"edit_file","arguments":"{...}"}}
{"seq":4,"type":"tool/result","time":"2026-01-02T03:04:07Z","data":{"call_id":"call_1","name":"edit_file","content":"edited notes.txt (1 replacement)"}}
{"seq":5,"type":"assistant/message","time":"2026-01-02T03:04:08Z","data":{"content":"final assistant text","finish_reason":"stop"}}
```

事件类型、只追加约束与审计 SQL 见 [session-log.md](session-log.md)。`assistant/message` 的 `reasoning` 始终保存在日志里；默认不会进入下一轮模型请求，只有该模型 `send_reasoning=true` 时才按协议回传（见 [llm.md](llm.md)）。自动上下文压缩会在 `entries` 中追加一条 `system/message`（`data.compaction:true`，含 `original_messages`、`original_tokens`、`trigger_tokens`、`strategy`、`usage`、`kept_messages`、`compaction_prompt`、`ack`、`ack_reasoning`、`continue_message`、`ack_usage` 等）：模型可见投影从最新边界重建为 **User 摘要 + 真实 assistant `Got It` ack + User `Continue the task.` + 安全保留的 recent tail**，然后接之后的消息。旧格式边界（无 `compaction_prompt`）保持只读兼容。阈值、环境变量与限制见 [context-compaction.md](context-compaction.md)。

`assistant/message.duration_ms` 是该步 provider 调用的耗时（毫秒，最小 1ms，旧日志可缺省）；`usage.cache_hit_tokens` 是 `prompt_tokens` 中命中 prompt cache 的部分（provider 未报告时省略；DeepSeek 取顶层 `prompt_cache_hit_tokens`，OpenAI 取 `prompt_tokens_details.cached_tokens`）。它们供 WebUI 底部统计栏聚合，不进入模型上下文。

每个工具调用必须在 `arguments` JSON 中带必填 `description`（目的说明）；校验通过后，Agent 在工具结果前加 `Purpose: <description>` 行。文件工具的参数说明与边界见 [tools.md](tools.md)，`subagent` 的独立 session、一跳限制与 usage 口径见 [subagent.md](subagent.md)。


`POST /api/v1/sessions/{id}/messages` 请求体：`{"text":"..."}`。成功返回 200：

```json
{
  "content": "final assistant text",
  "steps": 2,
  "tool_calls": 1,
  "compactions": 1,
  "usage": {"prompt_tokens": 30, "completion_tokens": 8, "total_tokens": 38, "cache_hit_tokens": 24},
  "messages": ["...model-visible projection after the turn..."],
  "entries": ["...full append-only session log, seq ascending..."]
}
```

- 文本为空 → 400 `BAD_REQUEST`；session 不存在 → 404 `NOT_FOUND`；未配置模型 → 400 `CONFIG_REQUIRED`。
- `compactions` 是加法可选字段（`omitempty`，零值省略，仍在 0.2.0 兼容范围内）：本轮成功落盘的自动压缩次数（一次压缩包含一次摘要 + 一次真实 ack，计 1）。`steps` 只计主 Provider 的任务 assistant 步数，不含摘要与 ack 握手调用；`usage` 累计所有主调用及成功压缩的摘要/ack 调用 token 用量。`messages` 是末尾的 model-visible 投影；若本轮发生过压缩，它从最新摘要边界开始（新格式为 User 摘要 -> assistant ack -> User `Continue the task.` -> retained tail -> 后续消息）。
- 旧端点 `POST .../messages` 是**同步、非流式**的：Provider 与工具调用全部完成后才返回 JSON，且总是使用原有非流式 Provider 路径（不受 `streaming` 设置影响），兼容旧客户端。
- 新增 `POST .../messages/stream` 为 SSE 流式端点：请求体相同，成功 `200 text/event-stream`，先一个 `: stream-open` 注释，随后 `event: step_started|step_completed|reasoning_delta|text_delta|tool_call_started|tool_call_delta|tool_call_completed|tool_result|compaction|done|error`；每条 data 是 JSON `wire.StreamEvent`（`type` 与 event 名一致）。`done` 的 `response` 是完整 `wire.SendMessageResponse`；`error` 的 `error` 是 `failure.Error`。请求校验与 session 404 在 SSE 头之前按普通 JSON HTTP 错误返回；流开始后错误作为终止 `error` 事件。`streaming=false` 的模型走流端点时仍以 `done` 返回，但只会有 step/done 事件、没有文本增量；只实现 `llm.Provider.Chat` 的自建 Provider 也会自动回退并以 `done` 结束。
- 流式端点与旧端点共用 `runTurn`（全局 `turnMu`、活跃回合注册、审批 gate、steer、ContextInjector、压缩、任务池与最终响应组装）。审批期间 SSE 保持打开，继续用原 `GET/POST .../approval`；客户端断开导致请求 ctx 取消、Agent 停止、gate 关闭与回合注销。详见 [streaming.md](streaming.md)。
- Host 以全局轮次互斥串行处理对话请求，避免同一时刻交错写入消息历史。
- 如果客户端断开，请求 context 被取消，Agent 停止在下一个检查点。

上下文预算的环境变量回退（不是 HTTP 字段）：`MOTE_CONTEXT_LIMIT_TOKENS` 与 `MOTE_COMPACT_AFTER_TOKENS`，只对没有显式配置该字段的模型生效；per-model 值优先。无效环境变量会让配置读取/修改与 `POST .../messages` 返回 400 `CONFIG_REQUIRED`，详见 [context-compaction.md](context-compaction.md)。

错误码：`CONFLICT`（409，无活跃回合/插话队列满/无 pending approval 或 id 过期）、`HOST_LOCKED`（423，Host 已锁定）。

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
- WebUI 浏览器登录链接（含随机 key）只存在 Host 内存，经 Bearer + 协议头保护的 `/api/v1/webui` 注册/查询/compare-and-delete；不写数据库、不出现在配置响应中，Host 退出即消失。浏览器侧不暴露该注册表，Host bearer 仍不离开服务端进程。

## WebUI 的浏览器 API

流式代理：`POST /api/ui/sessions/{id}/messages/stream`（cookie + `X-Mote-Web: 1` + 同源校验）把浏览器请求转发到 Host 的 SSE 端点并逐事件重新序列化（错误经 bearer 脱敏）；浏览器断开时取消上游请求。旧的 `POST /api/ui/sessions/{id}/messages` 保持同步 JSON 行为。详见 [streaming.md](streaming.md) 与 [webui.md](webui.md)。

WebUI Client 另有一组自有同源接口 `/api/ui/*`（cookie 鉴权，写请求要求 `X-Mote-Web: 1` 与同源检查），只用于浏览器与 WebUI Client 间交互，不代替本章的 Host bearer 协议。审批代理为 `GET /api/ui/sessions/{id}/approval` 与 `POST /api/ui/sessions/{id}/approval`（POST 需 `X-Mote-Web: 1` + 同源；透传 Host 的 pending/决定，409→409；`GET /api/ui/status` 也包含 `workspace`）。详见 [webui.md](webui.md) 与 [workspace-approval.md](workspace-approval.md)。

Host 的 `/api/v1/webui` 注册表不属于浏览器 API：`/api/ui/*` 不暴露也不代理它；CLI `/web` 直接通过受 Host bearer 保护的 Host API 读取链接。

模型列表发现代理：`POST /api/ui/config/models`（cookie + `X-Mote-Web: 1` + 同源校验）把 `{base_url, protocol, api_key?}` 转发给 Host `POST /api/v1/config/models`，返回 `{models:[…]}`；Host 错误码/状态原样映射（`MODEL_LIST_FAILED`/`MODEL_LIST_EMPTY`→502、`MODEL_LIST_TIMEOUT`→504、`BAD_REQUEST`→400），Host bearer 与提交的 API key 都会从错误消息和返回的模型名中脱敏。`GET/PUT /api/ui/config` 的字段包含 `cli_language` 与 `provider_name`（PUT 转发可选指针字段）。

供应商管理代理：`GET/POST /api/ui/providers`、`PUT/DELETE /api/ui/providers/{id}`、`POST /api/ui/providers/{id}/activate`（cookie 鉴权；写请求要求 `X-Mote-Web: 1` + 同源校验）一一转发到 Host `/api/v1/providers*`，透传 201/200/400/404/409/423 与错误信封；Host bearer 留在服务端，提交的 API key 从错误消息中再次脱敏。`GET /api/ui/config` 也透传 Host 返回的 `providers` 与 `active_provider_id`。详见 [webui.md](webui.md)。
