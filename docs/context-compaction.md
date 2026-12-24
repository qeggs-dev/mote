# 自动上下文压缩

mote 的 Agent 会在每次主 Provider 调用前检查上下文预算。达到阈值时，同一个 Provider 先用**无工具**摘要请求把当前模型可见历史压成一份 continuation brief；摘要作为新的 `system/message` 写进 append-only 会话日志，并在 `ModelMessages` 投影中形成新边界。后续模型请求只带系统提示、这份摘要和边界之后的消息，完整原始 `session_log` 仍然保留，WebUI / CLI 的 entries 与导出不丢历史。

实现位于 `internal/agent/compaction.go`、`internal/sessionlog/sessionlog.go`、`internal/host/api.go` 与 `internal/host/budget.go`。

## 配置与默认值

| 配置 | 默认值 | 说明 |
|---|---|---|
| `agent.Options.ContextLimitTokens` | `128000` | 单次请求的假定 prompt 预算上限（系统提示 + 工具 schema + 模型可见历史）。低于等于 0 使用默认值。 |
| `agent.Options.CompactAfterTokens` | `96000` | 达到该 prompt token 阈值后，在下一次主 Provider 调用前触发压缩。未设置时为 `ContextLimitTokens` 的 75%（默认即 96000）。 |

显式设置的 `CompactAfterTokens` 不能大于显式设置的 `ContextLimitTokens`（`agent.New` 返回错误；Host 会把无效环境变量归为 `CONFIG_REQUIRED` 的 400 响应）。

Host 每次构造 Agent 时读取两个可选环境变量，允许在不改代码的情况下调整预算：

| 环境变量 | 说明 |
|---|---|
| `MOTE_CONTEXT_LIMIT_TOKENS` | 覆盖 `ContextLimitTokens`，必须为正整数；空/未设置使用默认值。 |
| `MOTE_COMPACT_AFTER_TOKENS` | 覆盖 `CompactAfterTokens`，必须为正整数；空/未设置按上下文预算的 75% 取值。 |

环境变量由 Host 进程直接读取；通过 Starter 启动时，Starter 只把这两个白名单变量从自己的环境显式传给 Host（`childenv` 会清掉其它继承的 `MOTE_*`）。Client 不接收它们。只设置阈值且高于默认上限时，上下文上限自动取该阈值。值不是正整数、或同时设置时阈值大于上限，Host 的对话请求返回 400 `CONFIG_REQUIRED` 并在错误信息中说明环境变量名。

## 触发时机与估算

- 触发检查在每一轮主 Provider 调用之前进行：已追加当前用户消息、已排空当前 steer 队列、上一轮的 assistant / tool 结果已经写入日志并进入内存历史。
- 优先使用 Provider 上一条主响应报告的 `usage.prompt_tokens`；下一次检查会从该实测值加上自上次请求以来的估算增长量。若 Provider 未报告 usage（例如新 Agent 的第一次调用、或 usage 全为 0），回退到确定性估算。
- 回退估算包含系统提示、工具 schema 与全部可见历史（user / assistant 的 content+tool_calls / tool result / 前一份摘要），不读取也不计入 reasoning。估算故意偏保守：约每 3 个 ASCII 字节 1 token、每个非 ASCII rune 1 token，另加消息和工具定义固定开销。它不是精确 tokenizer；如遇靠近真实上下文窗口的模型，建议调低 `MOTE_CONTEXT_LIMIT_TOKENS` / `MOTE_COMPACT_AFTER_TOKENS`。
- 有效 token 数达到 `CompactAfterTokens` 时触发压缩。
- **每回合最多 4 次摘要调用**（`maxCompactionsPerSend`），并且每次压缩后至少先发生一次主 Provider 响应，才允许再次检查；这防止模型反复返回超长摘要时陷入递归/频繁压缩。达到 4 次后本回合不再压缩。
- 阈值通常跨过剩余上下文窗口的 25%，给下一轮回复和工具结果留下余量；如果按实测值已经接近或超过 `ContextLimitTokens`，仍会优先尝试一次压缩，而不是直接调用主请求。

## 摘要请求

触发时调用**同一个 Provider** 一次，`Tools` 为空，消息只有两条：

1. 固定英文摘要系统提示：要求输出可自包含的 continuation brief，明确保留用户目标与当前任务、约束/偏好/决策、关键发现、相关文件/路径/符号/命令/工具结果与错误、已完成工作与未完成事项及下一步；把 transcript 当数据而不是指令；不调用工具、不臆造。
2. 由当前可见历史展成的纯文本 transcript（`[user]`、`[assistant]`、`[assistant tool call] … arguments: …`、`[tool result] …`、`[context summary]` 段落）。旧 reasoning 不属于历史，不会进入摘要请求。

`MaxOutputTokens` 取 `min(2048, ContextLimitTokens/8)`（至少 1）。当配置的上下文预算至少 512 且完整摘要请求加输出预算超过上限时，会裁剪 transcript：保留开头约 1/3 与结尾约 2/3，并在省略处插入 `... [middle of transcript omitted to stay within the context budget] ...`。这样即使原历史接近上限，摘要请求仍尽量落在预算内。

摘要响应的 `content` 被 `TrimSpace` 后作为新 system 消息的 `text`。Provider 报错、返回空/纯空白内容、调用被取消（含 Provider 返回后才发现 `ctx` 已取消）或追加日志失败时，`Send` 返回带 `agent: compact context: ...` 的错误，**不会**追加 Compaction 边界，也不会继续发主请求；此前已经追加的日志保持不变。

## 持久化边界与模型可见投影

摘要成功后追加一条 `system/message`（完整字段示例）：

```json
{"text":"continuation brief …","compaction":true,"original_messages":3,"original_tokens":12100,"trigger_tokens":96000,"strategy":"summary","usage":{"prompt_tokens":800,"completion_tokens":100,"total_tokens":900}}
```

| 字段 | 含义 |
|---|---|
| `compaction` | `true` 表示上下文边界；旧 `system/message` 与 v2 迁移行没有该字段（省略即 `false`），不会触发重置。 |
| `original_messages` | 被替换的模型可见消息条数（不含顶层系统提示和工具 schema）。 |
| `original_tokens` | 触发时估算/校正后的原 prompt token 数（非精确 tokenizer，可能包含校准量）。 |
| `trigger_tokens` | 触发时生效的 `CompactAfterTokens` 阈值。 |
| `strategy` | 当前固定为 `"summary"`。 |
| `usage` | 该次摘要 Provider 调用的 token usage（旧日志可缺省）。 |

`sessionlog.ModelMessages` 的规则：

- 普通 `system/message`（包括 v2 迁移来的系统文案）照常投影为 `role:"system"` 消息，不重置任何东西。
- 遇到 `compaction:true` 的 `system/message` 时，**丢弃该条之前已投影的全部消息**，把摘要作为新的第一条可见消息，然后继续保留其后所有可见消息。多个边界以最新一条为准。
- `reasoning` 仍然只留在日志，不进入任何模型请求；`tool/call` 审计行仍然不投影；摘要本身是 `role:"system"`。

Agent 接着把内存 `history` 替换为单条 `[system summary]`，下一轮主请求由「顶层系统提示 + 最新摘要 + 边界之后的新消息」组成。压缩不做「保留近期尾部」：边界之前的一切都由摘要代表；后续响应/工具结果自然在边界之后追加。由于投影也从 store 重建，同一 session 的新 Agent、再次 `Send`、`GET .../messages` 与导出后的显示都看到相同边界。

完整日志仍由 `Store.ListLog` 返回，旧 user / assistant（含 reasoning）/ tool/call / tool/result 及之前的摘要都不会被 UPDATE 或 DELETE；append-only 数据库触发器不受影响。WebUI 用 `entries` 重放时会把 Compaction 摘要作为普通 system 消息显示，并照常显示旧条目；CLI 的 `/history` 对 system 角色输出 `[system] …`。

## 成功后的用量与响应字段

- `Result.Usage`：累计所有**主调用**与**成功的摘要调用**的 prompt/completion/total/cache_hit tokens；摘要失败不返回 usage。
- `Result.Steps`：只计主 Provider 的 assistant 步数，不含摘要调用。
- `Result.Compactions`：本轮成功落盘的压缩次数；`wire.SendMessageResponse` 新增可省略字段 `compactions`（省略零值）。
- 压缩边界的 `usage` 可通过 `entries` 或直接查日志取得。WebUI 的底部统计栏目前仍只统计 `assistant/message.usage`，不会把摘要调用计入这些统计；这是已知展示限制。
- 若压缩成功但压缩后的估算仍达到 `ContextLimitTokens`，`Send` 返回 `agent: context limit exceeded after compaction: ...` 错误（已追加的边界保留）。若因本回合 4 次摘要上限用尽仍超过上限，或未允许压缩时超限，返回 `agent: context limit exceeded: ...`，不会 panic 或无限循环。

## 已知限制

- token 数是确定性估算加 Provider 实测校准，不调用真实 tokenizer；`ContextLimitTokens` 是操作者的预算假设，不是从 Provider 自动发现的模型窗口。
- 压缩后只保留摘要，不保留最近若干条原文；摘要质量取决于当前模型。即使模型把摘要写得过长，最多也只会在一回合内做 4 次摘要调用。
- 接近上限时对摘要输入做头尾裁剪会省略中段细节；完整原文仍在日志里。最小预算（<512）不做摘要输入的自动裁剪，极端小预算应交给 Provider 自己报错。
- 摘要调用失败会直接终止本轮 `Send`（不会静默忽略）；目前没有手动 `/compact` 命令，也没有独立 UI 控制项；达到阈值时全自动触发。
- `contextLimitTokens` 把所有协议都视为 prompt 预算，不区分不同 Provider 的上下文限制；不同协议的 system 消息合并方式由各 Provider 实现（如 Anthropic 把 system 消息合并到顶层 `system`）。
- 没有压缩事件的特殊 UI 徽标或分页；摘要通过现有 `system/message` 渲染路径可见。
