# 自动上下文压缩

mote 的 Agent 在每次主 Provider 调用前检查上下文预算。达到阈值时，它先用**同一个 Provider** 对将被替换的旧消息生成 continuation brief，再把摘要作为 **User 消息**连同「如果理解请回复 Got It」的指令交给主模型，真实调用并收到确认（通常为 `Got It`）后，由系统填入一条 User 消息 `Continue the task.`。随后继续当前工具循环；同时安全保留最近的消息尾段。完整原始 `session_log` 仍为 append-only，旧条目和审计不会删除。

实现位于 `internal/agent/compaction.go`、`internal/sessionlog/sessionlog.go`、`internal/host/context_settings.go`、`internal/host/api.go` 与 `internal/host/budget.go`。

## 按模型设置的上下文选项

设置以模型名为 key 存入 `settings` 表的 `llm.model_context_profiles`（JSON map）；每个模型一份，互不影响。Host 在 `GET /api/v1/config` 返回**当前模型生效值**；`PUT /api/v1/config` 中提供的新值写到生效的新 `model`（若同时改 model，就是 `in.Model`）名下，省略或 JSON `null` 保留该模型原值。旧 CLI 不会发送这些字段，因此不会清掉它们。

| API 字段 | Agent 选项 | 默认 | 校验 / 语义 |
|---|---|---|---|
| `context_limit_tokens` | `ContextLimitTokens` | `128000` | 正整数，上限 `4,000,000`；单次请求的假定 prompt 预算（顶层系统提示 + 工具 schema + 模型可见历史 + 请求级上下文注入）。 |
| `compact_after_tokens` | `CompactAfterTokens` | `96000`（未指定时为上限的 75%） | 非负整数且 `<= context_limit_tokens`；显式 `0`（或 WebUI 留空提交的 `0`）表示按上限的 75% 自动取值，并覆盖 env 回退。 |
| `keep_recent_messages` | `KeepRecentMessages` | `100` | 整数 `0..1000`；压缩后保留的最近模型可见消息条数（安全边界可能多保留若干条，见下）。 |
| `send_reasoning` | `SendReasoning` | `false` | bool；是否把此前 assistant 的 reasoning 回传给后续模型请求，见 [llm.md](llm.md)。 |
| `streaming` | `Streaming` | `true` | bool；模型流式输出总开关。摘要/ack 内部调用在 true 时也走 `ChatStream` 但静默（不向用户发内部 delta），false 时走原 `Chat`；见 [streaming.md](streaming.md)。 |

解析优先级（逐字段）：**per-model 显式值 > 环境变量回退 > built-in 默认**。

- `streaming` 没有 env 回退；默认 true。
- 环境变量回退只对未显式配置的 limit/threshold 生效：`MOTE_CONTEXT_LIMIT_TOKENS`（正整数，≤4,000,000）和 `MOTE_COMPACT_AFTER_TOKENS`（正整数，≤ limit）。仅给 env 上限时阈值是它的 75%；仅给 env 阈值且高于默认上限时，上限兼容地抬到该阈值。`keep_recent_messages` 与 `send_reasoning` 没有 env 回退。
- 例如模型没有显式 limit/threshold 且 env 设置 `MOTE_CONTEXT_LIMIT_TOKENS=30000`、`MOTE_COMPACT_AFTER_TOKENS=20000`，生效值为 `30000 / 20000 / 100 / false`；该模型显式 `compact_after_tokens=0` 时，阈值变为 `limit * 75%`，不再用 env 阈值。
- `PUT /api/v1/config` 对提供字段做完整校验，并在任何 setting 写入前验证合并后的有效组合（`compact_after_tokens <= limit`）；非法字段或冲突返回 400 `BAD_REQUEST` 且不改任何设置。环境变量自身非法时，配置读取/修改/对话请求返回 400 `CONFIG_REQUIRED`。
- env 回退仍由 Starter 原样白名单透传给 Host（`MOTE_CONTEXT_LIMIT_TOKENS`、`MOTE_COMPACT_AFTER_TOKENS`）。子代理共享父当次 `buildAgent` 得到的同一组预算（limit / threshold / keep_recent / send_reasoning / streaming）。

## 触发时机、估算与上限

- 检查发生在每个主循环步骤、主 Provider 调用之前：当前用户消息/steer、上一轮 assistant 与 tool 结果已经写入日志并进入内存历史之后；同一位置先通过 `ContextInjector` 收集本次请求的上下文注入并计入估算（见 [context-injection.md](context-injection.md)）。
- 优先使用上一条主响应的 `usage.prompt_tokens`，加上自该请求以来的估算增长；新 Agent 第一轮或 Provider 没报 usage 时使用确定性回退估算。估算包含系统提示、请求级上下文注入（每次收集的注入消息原样计入 `estimateRequestTokens`）、工具 schema、可见消息的 content/tool_calls/tool result 以及会被回传的 reasoning（只有 `send_reasoning=true` 时 reasoning 才在请求中）；不读取日志里的 reasoning 字段到摘要正文。
- 回退估算偏保守：约每 3 个 ASCII 字节 1 token，每个非 ASCII rune 1 token，另加消息和工具定义固定开销。它不是精确 tokenizer；`context_limit_tokens` 是操作者预算假设而非 Provider 自动发现的窗口。
- 有效 token 数 `>= compact_after_tokens`，且存在可被替换的旧消息时，触发一次压缩。**每回合最多 4 次成功压缩**（`maxCompactionsPerSend`），每次压缩后须至少经过一次主 Provider 响应才允许再次检查；这防止模型返回超长摘要时循环。
- 若可见历史长度 `<= keep_recent_messages`：没有「更旧」的消息可以摘要，不发起摘要/握手调用；低于 limit 就正常继续（超过阈值也不额外记录），达到或超过 limit 则返回明确上下文超限错误。
- 若压缩后估算仍 `>= context_limit_tokens`：返回 `agent: context limit exceeded after compaction: ... (kept N recent messages)` 错误（已追加的边界保留）。该错误覆盖「保留的 tail 本身导致超限」；不会无限重试，可调小 `keep_recent_messages`、调大 limit 或换用更大上下文模型。

## 压缩流程（摘要 User + Got It 握手）

一次触发包含两类真实模型调用，均由当前配置的同一 Provider 完成（不递归进入 Agent 主循环）。模型 `streaming=true` 时这两个内部调用也使用 `ChatStream`，但 Agent 传入静默回调，不会把摘要/ack 的 thinking 或 text 作为主响应 delta 发给用户；`Result.Usage`、日志边界字段和非流式完全一致。

1. **切分旧历史与保留尾段**：`splitMessagesForCompaction(history, keep_recent_messages)` 选择最近尾段；细节见下节。
2. **摘要调用**：`Tools` 为空，消息为固定的英文摘要 system 提示 + 仅由**将被替换的旧消息**展成的纯文本 transcript。提示要求保留用户目标、约束/偏好/决策、关键发现、文件/路径/符号/命令/工具结果与错误、已完成事项和未完成事项/下一步；不臆造、不调用工具、只返回 brief。transcript 不含保留尾段，也不含 reasoning 文本（`[assistant tool call]` 和 `[tool result]` 会保留）。`MaxOutputTokens = min(2048, ContextLimitTokens/8)`（至少 1）。预算 ≥ 512 且摘要请求加输出超限时，transcript 保留开头约 1/3 和结尾约 2/3，中段替换为 `... [middle of transcript omitted to stay within the context budget] ...`，尽量让摘要调用自身落在预算内。
3. **User 摘要消息 + 真实确认调用**：把摘要包装成一条 User 消息（persisted 为 `compaction_prompt`）：

   ```text
   The earlier conversation was compacted into the summary below so the work can continue.

   <summary>

   If you understand this summary, reply with "Got It" and nothing else. Do not call tools yet; wait for the continuation.
   ```

   然后真实调用主模型（无 tools；若配置了顶层系统提示，先放入该 system 提示，再放这条 User 摘要；**不带**请求级上下文注入——摘要与 ack 是内部维护调用）。expected 回复为 `Got It`（可带句号）；实际回复 `TrimSpace` 后存入 `ack`，不强制精确匹配，但空/纯空白视为失败。该调用不是工具调用，也不发工具 schema。其 usage 单独写入 `ack_usage`。
4. **系统填充 Continue User**：确认成功后，系统追加（在投影中填充，不单独写入普通 `user/message`）精确内容 `Continue the task.`（含句号）。
5. **持久化边界并继续**：追加 `system/message` 的 Compaction 边界（字段见下节），把内存历史替换为：

   ```text
   [user compaction_prompt] -> [assistant ack] -> [user "Continue the task."] -> kept tail...
   ```

   随后继续当前步骤，下一次主 Provider 请求在 history 前放顶层 system 提示，并带正常工具 schema。若主模型继续发起工具调用，照常执行；后续新增的 assistant/tool 消息追加在 tail 之后。

顺序说明：握手三件套始终在 retained tail 之前（与「summary user -> assistant ack -> Continue user -> tail」一致）。tail 的起点由下面的安全边界保证为 User 或 Assistant，且所有 tool_calls 都带齐对应 tool results；因此不会出现孤立 RoleTool，摘要 User、ack Assistant、Continue user 之后接 tail 的结构对所有 Provider 合法（多个连续 user 会由 Anthropic/Gemini 适配层合并）。`Continue the task.` 放在 tail 前而不是 tail 后，避免在 tail 结束于 tool result 时插入一个 user 破坏工具回合结构；它之后的 tail/工具回合自然续接当前任务。

压缩后的主请求仍在顶层系统提示之后、摘要 User 之前放入一份**新收集的**请求级上下文注入（`[systemPrompt, 注入 system, user 摘要, assistant ack, user Continue, tail…]`）。注入不进入 `kept_messages`、不写日志、不进摘要 transcript，所以重载或多次压缩不会重复堆积旧的时间/指令文本；由于估算包含注入，注入过大也会触发或加剧压缩。

摘要失败、空响应或取消时不会进入确认调用；确认失败、为空或取消时也不会追加边界或 Continue。所有这类错误返回 `agent: compact context: ...`，旧日志原样保留。

### 保留最近尾段（`keep_recent_messages`）

尾段必须是模型可见历史的**连续合法后缀**，不能拆开工具调用/结果配对：

- 默认保留最近 `100` 条，合法配置 `0..1000`；`0` 表示不保留任何原文（仅摘要握手）。
- 初始 cut = `len(history) - keep`。若 cut 落在 `RoleTool` 上，向后回退（向前扩大 tail）到拥有该 `ToolCallID` 的 assistant 消息；包含 tool_call 的 assistant 会连同其全部匹配 tool results 一起进入 tail。tail 长度因此可能略大于 keep。
- 若 cut 落在普通 system 备注上，跳过该备注到下一个安全起点；没有 owning assistant 的孤立 tool result 会从 tail 开头跳过（留在被摘要的旧前缀）。
- 若回退会让 cut 变成 0（没有旧消息可摘要），则退化为摘要全部历史、tail 为空；若能找到更后的合法后缀，则少保留几条到该边界。若完全无合法后缀也摘要全部，不写悬空的工具配对。
- 若 `len(history) <= keep`，直接视为无旧消息可压缩（不调用模型摘要）。
- 最后再做 `validToolTail`：tail 内每个 assistant tool_call 都有匹配 tool result，且无孤立 tool result；不满足则枚举后续安全后缀，最坏情况 tail 为空。持久化的 `kept_messages` 就是这份合法后缀，因此新 Agent 重放与内存历史完全一致。

## 持久化边界与模型可见投影

成功的压缩追加一条 `system/message`（字段示例）：

```json
{"text":"raw continuation brief","compaction":true,"original_messages":5,"original_tokens":12100,"trigger_tokens":96000,"strategy":"summary","usage":{"prompt_tokens":800,"completion_tokens":100,"total_tokens":900},"kept_messages":[{"role":"assistant","content":"…","tool_calls":[{"id":"c1","name":"read_file","arguments":"{}"}]},{"role":"tool","content":"…","tool_call_id":"c1","name":"read_file"}],"compaction_prompt":"The earlier conversation was compacted … Got It …","ack":"Got It","ack_reasoning":"…","continue_message":"Continue the task.","ack_usage":{"prompt_tokens":20,"completion_tokens":5,"total_tokens":25}}
```

| 字段 | 含义 |
|---|---|
| `text` | 摘要生成调用的原始 `content`（用于审计/UI 的 system 边界显示）。新写入的模型投影不使用它作为 system 消息。 |
| `compaction` | `true` 才表示上下文边界；旧 `system/message` 和 v2 迁移行没有该字段，不重置。 |
| `original_messages` | 被摘要的旧消息条数（不含 `kept_messages`、顶层 system 提示和工具 schema）。 |
| `original_tokens` | 触发时估算/校正后的原 prompt token 数。 |
| `trigger_tokens` | 触发时生效的阈值。 |
| `strategy` | 固定 `"summary"`。 |
| `usage` | 摘要 Provider 调用的 usage。 |
| `kept_messages` | 安全后缀的 `llm.Message` 原样副本（可含工具配对和 reasoning，见 [llm.md](llm.md)）；旧边界可缺省（legacy 摘要后无 tail）。 |
| `compaction_prompt` | 实际发给主模型确认的 User 摘要消息全文（含 Got It 指令）。只要它非空，重放走新握手投影。 |
| `ack` | 主模型对 `compaction_prompt` 的真实 assistant 回复（通常 `Got It`）。 |
| `ack_reasoning` | 确认回复携带的 reasoning（默认不重放，只有 `send_reasoning=true` 时进入投影）。 |
| `continue_message` | 系统填充的 User 消息，新边界固定为 `Continue the task.`；重放缺失时也默认该常量。 |
| `ack_usage` | 确认真实 Provider 调用的 usage。 |

`sessionlog.ModelMessages` / `ModelMessagesWithReasoning` 的规则：

- 普通 `system/message`（含 v2 迁移）照常投影为 system，不重置。
- 普通 assistant 的 reasoning 默认仍丢弃（见 [llm.md](llm.md)）。
- 新格式 `compaction:true` 且 `compaction_prompt` 非空：丢弃边界之前的投影，依次产出 `RoleUser(compaction_prompt)` → `RoleAssistant(ack)`（ack 非空时）→ `RoleUser(continue_message)` → `kept_messages`，然后继续投影边界之后的普通日志事件。多个边界取最新一个。
- 旧格式 `compaction:true` 但没有 `compaction_prompt`（旧版本写下的压缩日志）：保持只读兼容——依然以 `RoleSystem(text)` 开头，可带 `kept_messages`，再投影之后的消息；不会被重新解释为新握手。

新 Agent 从 store 重载时，`ListModelMessagesWithReasoning` 解码同一事件得到完全相同的 `[summary user, ack assistant, Continue user] + kept tail + 后续` 序列；Agent 用自己的 `SendReasoning` 脱敏后再发 Provider。完整 `ListLog` 保留旧 user / assistant（含 reasoning）/ tool/call / tool/result 与所有 Compaction 事件，不 UPDATE/DELETE；append-only 触发器不受影响。WebUI 从 `entries` 重放时，Compaction 事件仍通过现有 `system/message` 渲染（显示原始摘要及旧条目）——这只是审计显示，模型投影的角色由上面的规则决定。

## 用量与结果字段

- `Result.Usage`：累计本轮所有主调用 + 成功压缩的摘要调用 + 确认调用（ack）的 usage。失败/取消在摘要或 ack 中途时 `Send` 返回错误，尚未计入失败压缩内部 usage；之前的已完成主调用 usage 仍保留。
- `Result.Steps`：只计主 Provider 的任务 assistant 步数，**不含**摘要调用和 ack 确认调用。
- `Result.Compactions`：本轮成功落盘的压缩边界次数（一次压缩 = 一次摘要 + 一次真实 ack + Continue 填充，计 1）；wire 的 `SendMessageResponse.compactions`（`omitempty`）与其一致。
- 摘要与 ack 的 usage 分别在边界的 `usage` / `ack_usage`；WebUI 底部统计栏目前只聚合 `assistant/message.usage`，不统计边界元数据里的摘要/ack usage，这是已知展示限制。
- `agent: context limit exceeded ...` 仍可用于 tail 过大或无旧消息可压缩；`context limit exceeded after compaction` 的错误包括保留条数。

## 已知限制

- token 数为估算 + Provider usage 校准，非真实 tokenizer；`context_limit_tokens` 是操作者假定预算。
- 摘要质量取决于模型；模型可能在 ack 中返回非 `Got It` 的非空文本（我们保存实际值不强制校验），也可能把摘要写得过长；一回合最多 4 次成功压缩。
- 摘要输入接近上限时的头尾裁剪可能省略中段细节；完整原文仍在日志中。最小预算 <512 不做自动裁剪，极端小预算由 Provider 报错。
- 额外保留完整工具调用组可能使 tail 超过配置条数；若 tail 与摘要握手之和本身达到 limit，返回明确错误而不反复压缩。
- 目前没有手动 `/compact` 命令或独立压缩徽标；达到阈值自动触发。WebUI/CLI 的 entries 中 Compaction 边界仍是 system 渲染，模型投影是 User 摘要握手；`GET .../messages` 默认投影不含 reasoning（`send_reasoning` 只影响 Provider 请求，见 [llm.md](llm.md)）。
- `send_reasoning=true` 时估算也会计入被回传的 reasoning。Provider 的 reasoning 支持范围和协议差异见 [llm.md](llm.md)。