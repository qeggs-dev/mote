# LLM Provider 与推理回传

> 流式（streaming）接口、三个协议的 SSE 解析与容错见 [streaming.md](streaming.md)。`llm.Provider.Chat` 非流式接口保持不变；实现 `llm.StreamingProvider.ChatStream` 的 Provider 支持增量 reasoning/text/tool-call 事件并返回与非流式同构的 `Response`。Agent 在模型 `streaming=true`（默认）时优先使用该接口，Chat-only Provider 自动回退；`send_reasoning` 仍独立控制是否把历史 reasoning 回传到后续请求。

mote 的 Provider 抽象在 `internal/llm`，具体协议实现在 `internal/llm/openai`、`internal/llm/anthropic` 与 `internal/llm/gemini`。Provider 都接收同一份 `llm.Request`/`llm.Message`，Host 通过 `buildLLMProvider` 按配置协议选择。

**多供应商**：Host 可保存多个供应商 profile（`llm.providers` + `llm.active_provider_id`，字段含 name/protocol/base_url/model/api_key/reasoning_effort），旧单一配置自动迁移为 `default`。每次构建 Agent 时 `readLLMConfig` 读取当前 active profile，再由 `buildLLMProvider` 按该 profile 的 protocol 选择适配器；切换 active 只影响之后的新回合。`system_prompt`、按模型名的 `llm.model_context_profiles`（context/compact/keep_recent/send_reasoning/streaming）和全局 `cli_language` 仍为全局设置；`reasoning_effort` 随供应商 profile 保存。API Key 永不回显；供应商 CRUD/active 切换见 [protocol.md](protocol.md#多供应商配置)。

## 默认：不重放 reasoning

assistant 的 `Reasoning` 始终完整保存在 `sessionlog` 的 `assistant/message.reasoning` 字段里供审计和 UI 显示，但默认的模型可见投影与后续 Provider 请求不包含它：

- `sessionlog.ModelMessages(entries)` 丢弃 reasoning；`ModelMessagesWithReasoning(entries, true)` 才包含（助手事件、Compaction 的 ack reasoned message 与 `kept_messages` 中的 reasoning）。
- 真实 Store 的 `ListModelMessages` 使用默认投影；`ListModelMessagesWithReasoning` 是 opt-in 的推理包含版本。`GET /api/v1/sessions/{id}/messages` 与 WebUI/CLI 的展示数据仍使用 reasoning-free 投影；日志 `entries` 保留原文。
- Agent 内部在 Store 支持时加载 reasoning-inclusive 历史，以便以后开启开关或写入 `kept_messages`；但 `Agent.historyForProvider` 在 `SendReasoning=false` 时会把 `Reasoning` 全部清空后再构造 Provider 请求。
- `llm.Request.SendReasoning` 默认 `false`；即使调用方直接给 Provider 传入带 `Reasoning` 的 `llm.Message`，`false` 也保证不会序列化到 outbound 请求。

## `send_reasoning` 开关与 Host 接线

`send_reasoning` 与上下文选项是同一份 per-model 设置（默认 `false`，见 [context-compaction.md](context-compaction.md)）：

- `PUT /api/v1/config` 用 `send_reasoning: true|false` 写入当前（或同时改名后的新）模型；省略或 `null` 保留该模型原值；`GET /api/v1/config` 返回当前模型生效的布尔值。
- Host `buildAgent` 把 `budget.SendReasoning` 传给 `agent.Options.SendReasoning`；`buildSubagentTool` 为子代理构造的 Agent 也传入同一值，因此父子都继承。
- `Agent` 构造主任务请求与摘要 ack 请求时设置 `llm.Request.SendReasoning = a.sendReasoning`。摘要生成请求只接收纯文本 transcript，不携带 prior reasoning。
- Compaction 边界的 `ack_reasoning` 与 `kept_messages[*].reasoning` 会被持久化；`ModelMessagesWithReasoning` 可重放它们。开启后，旧消息摘要正文仍是 brief（不含 reasoning 原文），但 retained tail 和后续 assistant 步骤的 reasoning 会回传。

### OpenAI 兼容协议

`wireMessage` 增加 `reasoning_content`（`omitempty`）。当 `SendReasoning=true` 且 message 是 assistant 且 `Reasoning != ""` 时，请求中的该 assistant 消息带 `reasoning_content` 字段；其他角色、空 reasoning 或 `SendReasoning=false` 时字段完全省略。适配 DeepSeek 等返回 `reasoning_content` 的 OpenAI-compatible 服务；也兼容响应中的 `reasoning` 降级字段（响应解析既有行为）。

### Anthropic Messages

Anthropic 原生 extended-thinking 的历史 `thinking` block 必须携带原模型返回的 `signature` 才能合法回传，而 mote 的日志/消息模型没有持久化签名。为避免伪造无效的 unsigned thinking block，`SendReasoning=true` 时 Provider 把历史 reasoning 作为**普通 assistant `text` content block** 放在相同 assistant 消息的实际 text / tool_use blocks 之前（`type:"text"`，内容就是原 reasoning）；`SendReasoning=false` 时完全不添加。这样请求在 Messages API 结构上合法、模型能看到先前推理；它不是原生 thinking block 重放，也不会修改 `reasoning_effort` 对应的 thinking budget。对签名或原生 thinking 回放有严格要求的 Anthropic 端点/场景请保持 `send_reasoning=false`。

### Gemini generateContent

`wireTextPart` 增加 `thought`（`omitempty`）。`SendReasoning=true` 时，先前 reasoning 作为 model content 的 `parts` 中的一项 `{"text":"<reasoning>","thought":true}` 放在该 assistant 的 text/functionCall parts 之前；关闭时不发送。`thought:true` 是 Gemini 的 thought part 形式。mote 不持久化 `thoughtSignature` 等响应签名，因此要求精确签名的 Gemini 端点可能不接受带工具调用的 thought 回放或将其视为普通 thought；此模式下属于 best-effort，不支持时可关闭 `send_reasoning`。默认 false 的请求/响应行为不变（仍可解析 thought 响应为 `Message.Reasoning`，只是不回传）。

## 摘要与 Compaction

- `ModelMessages` 默认丢弃 reasoning；`ModelMessagesWithReasoning` 在 `Compaction=true` 的新格式边界上会把 `ack_reasoning` 作为 assistant ack 的 reasoning、把 `kept_messages` 内的 reasoning 一起投影。旧格式边界（无 `compaction_prompt`）的 `text` 为 system 摘要，不重放 reasoning。
- 摘要生成 transcript 不序列化 `Message.Reasoning`（只使用 content、tool_calls、tool result 与旧摘要）；历史 reasoning 不会 leak 进摘要记录之外的新请求。主模型在 `send_reasoning=true` 下看到摘要握手及 retained tail 后的请求时，会收到这些 Reasoning 字段的协议映射。
- default `false` 的现有“不重放 reasoning”测试保持；开关 `true` 的 payload 级测试覆盖 OpenAI `reasoning_content`、Anthropic 普通 assistant text block、Gemini `thought` part，以及 Agent 多轮/工具调用/toggle/compaction 重放（`internal/llm/*/send_reasoning_test.go`、`internal/agent/send_reasoning_test.go`、`internal/host/send_reasoning_test.go`）。

## 模型目录发现（ListModels）

三个 Provider 包都提供 `ListModels(ctx, Config) ([]string, error)`，由 Host `POST /api/v1/config/models` 按协议调用；共同 helper 在 `internal/llm/modellist`（GET、错误 body 2KB 截断并脱敏、响应 4MiB 上限、排序去重、拒绝重定向以免自定义鉴权头跨 origin 重放）。URL 规则与聊天端点保持一致：

- **OpenAI 兼容**：`{base_url}/models`（只去尾斜杠、保留 `/v1` 等已有版本路径），`Authorization: Bearer`。
- **Anthropic**：与 Messages 共用 `apiRoot`（裸 host / `/v1` / 完整 `/v1/messages` / `/v1/models` 都能归一），`GET {root}/models?limit=1000`，`x-api-key` + `anthropic-version: 2023-06-01`，按 `has_more`/`last_id` 分页。
- **Gemini**：与 generateContent 共用 `normalizeBaseURL`（裸 host 补 `/v1beta`，已有 `/v1beta` 或 `/v1` 保留），`GET {root}/models?pageSize=1000`，`x-goog-api-key` 头（不放 URL），按 `nextPageToken` 分页，解析 `models[].name` 去 `models/` 前缀。

模型 id 统一 trim、去空、去重、排序；若 id 中意外包含 API key 会替换为 `[REDACTED]`。错误只含重定向/超时/无效 JSON/HTTP 状态等非敏感信息；完整错误码与保存 key 复用规则见 [protocol.md](protocol.md#模型列表发现)。

## 已知限制

- 没有保存原始 reasoning 的协议签名（Anthropic `signature`、Gemini `thoughtSignature`），因此两家的原生 chain-of-thought 重放不是逐字节还原；明确取舍见上。
- `send_reasoning` 只影响后续 Provider 请求，不改变 WebUI/CLI 的 `messages` HTTP 投影与现有统计栏的 reasoning 显示；完整原文仍在 `entries`。
- 开启 reasoning 回传后，估算 token 预算会包含 reasoning 文本；可能需要更低阈值或更大的 `context_limit_tokens`。
