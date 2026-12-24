# 流式输出（streaming）

mote 支持从 LLM Provider 到 Agent、Host HTTP、WebUI 与 CLI 的全链路流式输出，并且**默认开启**；每个模型可以显式关闭，关闭后整条链路回到原有的非流式实现。旧的非流式 API、`llm.Provider.Chat` 接口和既有调用方保持不变。

## 开关（per-model，默认 true）

`streaming` 与 `context_limit_tokens` / `compact_after_tokens` / `keep_recent_messages` / `send_reasoning` 存在同一个 per-model map `settings.llm.model_context_profiles` 中，按模型名分别保存、互不影响。

- `GET /api/v1/config` 返回当前模型生效的 `streaming`（bool）。未显式配置的模型默认 **true**。
- `PUT /api/v1/config` 接受指针字段 `streaming: true|false`；省略或 `null` 保留目标模型原值，旧客户端不会清掉它。与模型切换同时提交时写入新模型名下。
- Host `buildAgent` 将 `budget.Streaming` 传给 `agent.Options.Streaming`；`buildSubagentTool` 构造的子 Agent 继承同一设置。
- WebUI 设置页有「流式输出」复选框（`#config-streaming`，默认勾选）与 12 语言帮助文案；CLI 可用 `/config set streaming true|false` 查看/修改。
- 没有该字段的旧 Host / 旧 fake 配置按**非流式**处理（客户端只在 `config.streaming === true` 时使用流式端点），保证旧行为兼容。生产 Host 的默认响应始终带 `streaming:true`（除非该模型被显式关闭）。
- 没有 `streaming` 的环境变量回退；关闭请使用每模型设置。

## Provider 层

`internal/llm/types.go` 新增可选扩展接口，原有 `Provider.Chat` 不变：

```go
type StreamingProvider interface {
    ChatStream(ctx context.Context, req Request, emit func(StreamEvent) error) (Response, error)
}
```

`StreamEvent.Type` 为 `reasoning_delta`、`text_delta` 或 `tool_call_delta`（带 `Index`、可选 `ID`/`Name` 与参数片段 `Delta`）。`ChatStream` 最终返回与非流式**同构**的 `llm.Response`：`Message.Content` / `Reasoning` / `ToolCalls` 正确拼接，`FinishReason` 与 `Usage`（含 cache 字段）与 `Chat` 一致。`llm.ChatStream(ctx, provider, req, emit)` 辅助函数（以及 Agent 自己的调用路径）对只实现了 `Chat` 的自建/测试 Provider 自动回退到非流式，不报错。

| Provider | 流式请求 | 解析的增量 |
|---|---|---|
| OpenAI 兼容 | `POST .../chat/completions`，`stream:true` + `stream_options:{"include_usage":true}` | `reasoning_content` / `reasoning`、`delta.content`、`delta.tool_calls[index/id/name/arguments]`、`finish_reason`、最终 usage chunk、`[DONE]` |
| Anthropic Messages | `POST .../v1/messages`，`stream:true` | `message_start` / `message_delta` usage、`text_delta`、`thinking_delta`、`tool_use` + `input_json_delta`、`stop_reason`、`message_stop`；`ping` 忽略 |
| Gemini | `POST .../models/{model}:streamGenerateContent?alt=sse` | `text`、`thought` parts、`functionCall`（整段 JSON）、`finishReason`、`usageMetadata` |

细节与容错：

- 共享的 SSE 读取器在 `internal/sse`：支持任意网络分块（包括一帧被拆成多块）、LF/CRLF、注释行、`event:`/`data:`/`id:` 字段与多行 `data:`；流结束前未以空行终止的最后一个事件也会被处理。
- 请求体不因非流式路径改变：`Chat` 仍发送 `stream:false`（Anthropic 省略 `stream` 字段），不附带 `stream_options`。
- OpenAI：不支持 `stream_options` 的服务器返回 400 且错误文本提及 `stream_options` 时，自动去掉该字段重试一次；某些兼容服务器忽略 `stream:true` 而直接返回 `application/json` 的普通响应时，`ChatStream` 也能解析成同样的 `Response`（没有增量事件），不会让测试/旧网关失败。
- 错误：非 2xx 走原有状态错误（限长、脱敏 API key）；SSE 中的 `error` 事件或 JSON 错误帧（`{"error":...}`）成为带 `openai:`/`anthropic:`/`gemini:` 前缀的错误；流在完成信号前中断返回 `stream ended unexpectedly` 类错误。OpenAI 需要 `[DONE]` 或 `finish_reason`；Anthropic 需要 `message_stop` 或 `stop_reason`；Gemini 的 SSE 没有终止帧，要求至少一个 candidate 且出现 `finishReason`（否则视为断流）。
- 取消：每次读/写前检查 `ctx`；`emit` 返回错误会立即停止读取并返回该错误。`http.NewRequestWithContext` 取消底层请求。
- 脱敏：API key 只出现在原有请求头（OpenAI `Authorization`、Anthropic `x-api-key`、Gemini `x-goog-api-key`），错误文本与流内错误消息中的 key 会被替换为 `[REDACTED]`；Gemini key 不进入 URL。
- 已知粒度限制：OpenAI 兼容与 Anthropic 能提供工具参数 JSON 的增量片段；Gemini 的 `functionCall` 在其协议中随单个 chunk 整段到达，因此以单个 `tool_call_delta`（完整 JSON 字符串）发出。所有 Provider 的最终工具调用列表仍以完整 `Response.Message.ToolCalls` 为准。

## Agent 层

`agent.Options` 新增 `Streaming bool` 与 `OnEvent func(Event)`；`Send`/`SendWithSteer` 签名与 `Result` 不变。新增 `SendStream(ctx, sessionID, text, steer, onEvent)` 可传入单次回调。`Streaming=false` 时只调用 `Chat`，不产生增量事件。

流式开启且 Provider 实现 `StreamingProvider` 时：

1. 每个主循环步骤发出 `step_started{step}`。
2. 主 Provider 的 reasoning/text/tool 增量映射为 `reasoning_delta`、`text_delta`、`tool_call_started`（每个工具索引一次）、`tool_call_delta`（参数片段，不转发空片段）。
3. 收到完整响应后发出 `step_completed{step, finish_reason}` 与每个调用的 `tool_call_completed{index, call_id, name, arguments}`；随后照常持久化 assistant 日志、执行工具并追加 `tool_call`/`tool_result` 并发出 `tool_result{..., content, is_error}`。
4. 触发自动缩时在摘要调用前发出 `compaction`（仅状态）。
5. 工具循环、steering（`SendWithSteer` 的队列）、审批 gate、task pool（含异步任务）、context injection、`send_reasoning`、最大步数与错误语义都走原有路径，没有复制第二套循环。

**压缩摘要与 ack 的内部调用**：流式开启时会走 `ChatStream`（静默回调，不转发任何 text/reasoning delta），因此满足“尽量全程流式”，但绝不把内部摘要/思考当成主响应增量发给客户端。摘要/ack 的 usage 仍照常累计进 `Result.Usage`，输出文本/工具调用/日志与之前完全一致。

**子代理**：子 Agent 继承 `Streaming` 设置，内部以流式调用 Provider，但不向父回合的事件流转发子代理文本；父只看到 `subagent` 工具结果。

取消时：`SendStream` 直接返回 ctx 错误（`agent: provider chat: context canceled` 等），已有日志保留；Host 负责关闭 gate、注销 turn；CLI/WebUI 清理临时 live 状态。

## Host HTTP 与 wire

### 新端点

`POST /api/v1/sessions/{id}/messages/stream`（Bearer + `X-Mote-Protocol` + 锁定保护与其他 Host 路由一致）。请求 body 与旧端点相同：`{"text":"..."}`。

- 响应：`200`，`Content-Type: text/event-stream; charset=utf-8`，`Cache-Control: no-store`，`X-Accel-Buffering: no`。流以一个 SSE 注释 `: stream-open` 开始，之后每帧形如

  ```text
  event: text_delta
  data: {"type":"text_delta","step":1,"delta":"Hel"}

  ```

  SSE 的 `event` 名等于 data JSON 的 `type` 字段；每个事件以空行结束并立即 flush。
- 请求校验（JSON 非法、`text` 为空）与会话不存在在写出任何 SSE 字节**之前**返回普通的 JSON HTTP 错误（400/404 等）。流开始后的失败一律作为终止的 `error` 事件（带与 JSON API 相同的 `failure.Error` 信封），不会再发 `done`。
- `wire.StreamEvent` 字段：`type`，`step`，`index`，`delta`，`call_id`，`name`，`arguments`，`content`，`is_error`，`finish_reason`，`response`（仅 done），`error`（仅 error）。
- 事件类型：`step_started`、`step_completed`、`reasoning_delta`、`text_delta`、`tool_call_started`、`tool_call_delta`、`tool_call_completed`、`tool_result`、`compaction`、`done`、`error`。
- `done` 事件：`{"type":"done","response":{...完整 wire.SendMessageResponse，同旧端点...}}`，包含 `content`、`steps`、`tool_calls`、`compactions`、`usage`、`messages`、`entries`。客户端应以该响应的 `entries` 做最终渲染。
- `error` 事件：`{"type":"error","error":{"code":"...","message":"..."}}`（定义在 `internal/wire/stream.go`）。

### 与旧端点共享回合管理

`sendMessage` 与 `sendMessageStream` 共用 `api.runTurn`：同样的 `turnMu` 全局串行、`registerTurn/unregisterTurn` 活跃回合注册、per-turn `approval.Gate`、steer 队列、`buildAgent` 与最终 messages/entries 收集。`POST /api/v1/sessions/{id}/steer`、`GET/POST .../approval`、任务池与错误映射都不变。

- **审批期间** SSE 连接保持打开；客户端继续通过原有 GET/POST approval 轮询/决定，批准后同一流继续出现后续 delta 和 done。
- **客户端断开**：HTTP 请求 context 取消 → Agent 的 ctx 取消 → Provider 读取停止 → 回合注销、gate 关闭、审批等待结束、未完成任务按原逻辑处理；处理器不写错误事件。
- **旧端点语义**：`POST /api/v1/sessions/{id}/messages` 永远是全量 JSON 响应，并且**强制走原有非流式 Provider 路径**（即使该模型 `streaming=true`）。这保留了旧客户端/旧测试的行为，不产生任何 SSE。需要增量时用 `.../messages/stream`。
- **流式端点 + streaming=false**：端点仍接受并最终返回正常的 `done`（完整响应），但 Provider 走非流式、不会出现 text/reasoning delta，只会有 step 事件和 done。客户端在配置关闭时则直接使用旧端点（WebUI/CLI 都是如此）。
- **流式端点 + 只实现 Chat 的 Provider（自建 provider）**：Agent 自动回退非流式，流上仍会出现 step 事件与 done；不会卡住。
- Host 全局 `turnMu` 意味着同一时间只有一个回合在运行（含流式），其他回合请求等待。

### apiclient

`internal/apiclient` 新增：

```go
func (c *Client) SendMessageStream(ctx context.Context, sessionID, text string, onEvent func(wire.StreamEvent) error) (wire.SendMessageResponse, error)
```

它 POST `.../messages/stream`，逐个解析 SSE 事件并调用 `onEvent`（可为 nil；返回错误会停止读取），`done` 时返回其中的完整响应；`error` 事件、非 2xx JSON 错误、未收到 done 的 EOF 都是 error（后者为 `HOST_UNREACHABLE` "host stream ended before done event"）。流式请求不使用 `http.Client.Timeout` 的总超时（保留 Transport），取消由 ctx 控制。

## WebUI

- 当 `state.config.streaming === true` 时，`handleSend` 调用 WebUI 同源代理 `POST /api/ui/sessions/{id}/messages/stream`（带 `X-Mote-Web: 1`、同源 `Origin`/`Sec-Fetch-Site` 校验、cookie 鉴权），用 `fetch` + `ReadableStream` + `TextDecoder` 增量解析 SSE。实现支持任意 chunk 切分和 `\r\n`。
- 发送期间维护 `state.live`：`content`、`reasoning`、`step`、`tools`。聊天区末尾出现一个 `article.msg.role-assistant.streaming[data-streaming=true]` 临时气泡：`stream-status`（第 N 步 / 压缩中）、可折叠的 `details.reasoning`（summary 为单行预览，展开为完整 reasoning）、`.live-content`（textContent 增量更新）、`.live-tools`（每个调用的运行中/完成/出错状态与参数摘要）。所有写入用 `textContent`/DOM API，无 XSS 风险。
- 现有审批轮询、发送中状态、steer、草稿回填都与流式共存：审批卡片显示期间 live 气泡保留，批准后流继续。`done` 到达后丢弃临时 live 节点，用 `response.entries` 完整重绘（不会重复显示答案）。SSE `error`、连接提前关闭、HTTP 错误、Abort 都会清掉 live 并恢复输入/显示本地化错误；锁定 Host 会 abort 正在进行的流。
- 当 `config.streaming !== true`（包括没有该字段的旧 Host/fake）时 `handleSend` 继续用旧的 `POST .../messages` 同步 JSON 路径。
- 设置页：`#config-streaming` checkbox（`name="streaming"`，默认 checked）与 `config.streaming` / `config.streaming_hint` 文案（12 语言）。保存时若与当前模型配置值不同（或同时改模型）则发送 `streaming`；省略未改字段的旧逻辑保留。`fillConfigForm` 使用 `cfg.streaming !== false`。
- 新增 i18n key：`config.streaming`、`config.streaming_hint`、`stream.step`、`stream.compacting`、`stream.tool_running`、`stream.tool_done`、`stream.tool_error`、`stream.disconnected`、`stream.cancelled`（12 语言）。
- WebUI 代理 `clientweb.handleSendMessageStream`：与旧 `handleSendMessage` 相同的同源写校验和 body 校验，然后写 SSE 头，通过 `apiclient.SendMessageStream` 转发 Host 的事件（重新序列化，error 消息经 `safeError` 脱敏 Host bearer），最后转发 done；错误在流开始后作为 error 事件；浏览器断开则 ctx 取消上游请求。代理路由是 `/api/ui/sessions/{id}/messages/stream`（`sessionResource` 允许的唯一两段 action）。

## CLI

- 启动读取 `GET /api/v1/config`，`repl.streaming` 默认 true、再用 `cfg.Streaming` 更新（旧 Host 缺字段时为 false → 原同步路径）。`/config set streaming true|false` 会更新它；`/config` show 打印 `streaming: true|false`。
- **TUI（默认 TTY 界面）**：`startChat` 在 `rc.streaming` 时调用 `apiclient.SendMessageStream`，事件经 `streamResult` channel 回到主事件循环，`vimUI.applyStreamEvent` 更新 `u.live`（content/reasoning/step/compacting/tools）。`renderFrame` 在已提交 transcript 之后追加 `renderLiveLines`：状态行（`✻ 流式输出 · 第 N 步` 或压缩）、`✻ 思考中…` 与最多最近 30 行 dim 思考、可见文本、`→ tool · 运行中/完成/出错` 行。live 不写入 `u.log`；`finishChat`/`interrupt` 会清空 `u.live`，done 之后沿用原有 `applyTurn` 的 markdown 渲染与折叠工具条目，不重复。Esc/Ctrl+C 仍走既有 `interrupt()`（取消 ctx → `SendMessageStream` 返回 ctx 错误 → 清理）。审批按键/轮询逻辑不变，审批卡片显示期间 live 保持但不更新。
- **ANSI 行模式（`--cli-mode=ansi` / 非 TTY 回退）**：`chatWithApproval` 在 streaming 时使用流式端点并把事件送入主循环的 `lineStreamPrinter`；文本增量直接写到输出（保留换行/制表，去掉所有控制字符含 ESC，保证无 ANSI Escape），思考以一行 `[thinking] ` 前缀后跟纯文本增量显示；工具调用/结果与统计行在结束后由 `renderTurnStreamed` 打印，已流式输出的 assistant 正文不重复。若流没有任何 text delta（Chat-only provider 回退），自动使用旧的 `renderTurn` 完整打印 done 内容。流错误先输出已到达文本再向 stderr 报错；ctx 取消按原路径退出。
- **streaming=false**：`sendTurnStreaming` 与 `chatWithApproval` 调用原 `SendMessage`；TUI `startChat` 调 `sendTurn`，无 live 状态、无 SSE 连接。

## 测试

不访问真实网络/真实 API key，全部使用 `httptest` / fake provider / fake SSE：

- `internal/llm/{openai,anthropic,gemini}/stream_test.go`：任意分块、注释/CRLF、reasoning、text、工具参数分片、usage/finish_reason、错误帧、脱敏、断流、取消、emit 错误；OpenAI `stream_options` 回退与 JSON 响应降级；非流式仍不发送 `stream`/`stream_options`。
- `internal/agent/streaming_test.go`：有序事件、无重复/丢失、与同内容非流式结果相等、Chat-only 回退、Streaming=false 只调 Chat、压缩用 `ChatStream` 但摘要/ack 的 reasoning/text 不泄给用户。
- `internal/host/stream_test.go`：SSE 端点 headers/事件/done 完整响应、旧端点强制非流与全量 JSON、默认 streaming、per-model 关闭/切模型互不影响/省略保留、Provider 错误成为 error 事件、客户端断开取消上游并注销 active turn。
- `internal/apiclient/stream_test.go`：非对称分块读取、done 返回、error 事件、非 2xx JSON、无 done 的 EOF、回调错误、取消。
- `internal/clientweb/stream_api_test.go`：代理鉴权/CSRF/空文本校验/转发/错误脱敏/config streaming 往返；`settings_runtime_test.go` Node DOM harness 新增流式增量文本与思考、工具运行中→完成、done 收敛无重复、error/断流清理、开关关闭走旧端点、审批卡片与 live 共存等场景（共 12 个场景）；fakehost 与 12 语言 i18n 同步更新。
- `internal/clientcli/stream_test.go`：ANSI/line-mode 无 ESC 增量与 `[thinking]`、无重复、工具与统计行、Chat-only done-only 回退、流错误保留已输出文本、streaming=false 旧端点；TUI `applyStreamEvent`/`renderLiveLines`/`finishChat`/`interrupt` 收敛、陈旧事件忽略、错误清理。
- 完整验证：`gofmt`，`go vet ./...`，`go test ./... -count=1`，`GOOS=linux GOARCH=amd64 go build ./...`，`git diff --check`。

## 限制与设计说明

- 流式是**单次 HTTP 连接内**的：没有断线重连/从 sequence 续传；断线即取消该回合（日志保留已落盘的部分），重新发送即可。`step_started` 等事件不带全局 seq，只用于展示。
- 增量事件不单独持久化；唯一事实源仍是 append-only `session_log`，客户端在 `done` 之后必须用 `entries` 收敛。
- Host 全局串行回合（`turnMu`）未变：流式期间其他发送/steer 会等待或走 steer。
- 工具参数增量只在 OpenAI 兼容与 Anthropic 中逐片到达；Gemini 为整段函数调用。UI 的实时工具状态主要依赖 `tool_call_started` / `tool_call_completed` / `tool_result`。
- 子代理不向父 UI 流式转发文本（只返回工具结果）。
- 旧的非流式端点不会使用 streaming，即使设置开启；只有 `.../messages/stream` 与据此实现的 WebUI/CLI 会走流式。
- 流式 Provider 的错误文本已脱敏，但模型生成的正文/工具调用仍应由客户端按不可信数据处理（WebUI 用 `textContent`，CLI live 只用纯文本并移除控制字符）。
