# 会话日志（APPEND_ONLY Session Log）

从 schema v3 开始，mote 把每个会话的完整历史保存为一条只追加的会话日志（表 `session_log`），而不是可变的 messages 记录。日志里既有模型可见的上下文，也有思维链和工具调用审计信息；**只有模型可见的投影会发送给 Provider**，其余内容留给 UI 展示或直接查数据库。

## 表结构

```sql
CREATE TABLE session_log (
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  seq        INTEGER NOT NULL,
  type       TEXT NOT NULL CHECK (type IN ('system/message','user/message','assistant/message','tool/call','tool/result')),
  time       TEXT NOT NULL,
  data       TEXT NOT NULL CHECK (json_valid(data)),
  PRIMARY KEY (session_id, seq)
) WITHOUT ROWID;

CREATE INDEX idx_session_log_session_type_seq ON session_log(session_id, type, seq);

CREATE TRIGGER session_log_append_only
BEFORE UPDATE ON session_log
BEGIN
  SELECT RAISE(ABORT, 'session_log is append-only');
END;
```

- `seq` 在每个 session 内从 1 开始单调递增；`time` 是 UTC RFC3339Nano 文本；`data` 是类型相关的 JSON 对象。
- 日志只能通过 `Store.AppendLog` 追加新行，没有修改/删除单条日志的 API；数据库触发器直接拒绝 `UPDATE session_log`。删除整个 session 时由外键级联清理该 session 的日志（会话内历史不可改）。
- 每次追加在同一事务里更新 `sessions.updated_at`。

## 事件类型

| type | data |
|---|---|
| `system/message` | `{"text":"..."}`（普通系统消息 / v2 迁移）；自动压缩时带 `compaction:true`、摘要握手、保留 tail 及用量元数据（见下） |
| `user/message` | `{"text":"用户输入"}` |
| `assistant/message` | `{"content":"...","reasoning":"...","tool_calls":[{"id","name","arguments"}],"finish_reason":"...","usage":{...},"duration_ms":1200}`；各项按需出现 |
| `tool/call` | `{"call_id":"call_1","name":"edit_file","arguments":"{...}"}` |
| `tool/result` | `{"call_id":"call_1","name":"edit_file","content":"...","is_error":false}` |

一轮 Send 的追加顺序：`user/message` → `assistant/message` → 对每个 tool call 依次追加 `tool/call`、执行工具、追加 `tool/result` → 下一轮 `assistant/message`，直到某个 assistant 没有 tool_calls。模型调用失败、被取消或超过步数时，已经追加的行保留；不会回滚或改写。

- `assistant/message` 的 `reasoning` 来自 OpenAI 兼容响应的 `reasoning_content`（没有时回退到 `reasoning` 字段），各协议响应解析出的思考文本也会保存，原样供审计；默认不进入模型请求，只有该模型 `send_reasoning=true` 才回传（见 [llm.md](llm.md)）。
- `assistant/message.usage` 保存 provider 的 token 计数（`prompt_tokens`/`completion_tokens`/`total_tokens`）；当 provider 报告缓存命中时还有 `cache_hit_tokens`（`prompt_tokens` 的一部分；DeepSeek 顶层 `prompt_cache_hit_tokens` 优先，否则 OpenAI `prompt_tokens_details.cached_tokens`）。`duration_ms` 是这一步模型调用的实际耗时（毫秒，最小 1ms）。旧日志或 v2→v3 迁移行没有这两个字段；WebUI 的底部统计栏在它们缺失时省略 tok/s 或缓存命中，并继续显示其它可算的指标。
- `tool/call` 是显式的调用记录（方便按行审计，也与 assistant 上的 `tool_calls` 对应）；`tool/result` 记录工具实际返回或错误文本及 `is_error`。
- 每个工具调用都必须带必填 `description` 操作描述（写在 `tool/call.data.arguments` 的原始 JSON 中，英文参数说明）；有效描述的 `tool/result.content` 以 `Purpose: <description>` 行开头，因此 UI 折叠摘要和审计查询都能直接读出这次操作用途。

## 模型可见上下文（Model-Messages 投影）

`Store.ListModelMessages` 与 `Store.ListModelMessagesWithReasoning` 都**在 SQL 里只选择** `system/message`、`user/message`、`assistant/message`、`tool/result` 四种行（tool/call 行不会加载），再经 `sessionlog.ModelMessages` / `ModelMessagesWithReasoning(entries, includeReasoning)` 投影为 Provider 的聊天消息：

- `user/message` → `llm.Message{role:"user",content:text}`
- 普通 `system/message`（包括 v2 迁移）→ `llm.Message{role:"system",content:text}`，不触发重置。
- `assistant/message` → `llm.Message{role:"assistant",content,tool_calls}`；默认 `ModelMessages` **不复制 `reasoning`**，也不带 usage/finish_reason。只有显式 `ModelMessagesWithReasoning(...,true)`（Agent 的 `SendReasoning` 路径使用）才复制 reasoning。
- `tool/result` → `llm.Message{role:"tool", content, tool_call_id:call_id, name}`
- `tool/call`、未知的未来事件 → 不进入模型上下文
- 新版 Compaction 边界（`compaction:true` 且 `compaction_prompt` 非空）→ 丢弃此前全部投影，再按 `[User 摘要消息, Assistant 实际 ack, User Continue the task.] + kept_messages` 重建；之后继续投影后续事件，多个边界取最新。详见下节。
- 旧版 Compaction 边界（无 `compaction_prompt`）保持只读兼容：丢弃此前投影，以 `RoleSystem(text)` + `kept_messages` 重建。

**请求级上下文注入不在这个投影里。** Agent 每次主 Provider 调用前，会通过 `internal/contextinject` 把 `agent-instructions` / `runtime-context` / `time-context` / `tool-guidance` / `memory-guidance` / `system-reminder` / `skill-catalog` 等块渲染为**一条额外的 `RoleSystem` 消息**（`<mote-context>` 包装），放在顶层系统提示之后、上述持久化投影之前发给 Provider（见 [context-injection.md](context-injection.md)）。它全部是 ephemeral：不写 `session_log`、不新增事件类型或 schema 版本、不进入 `messages` 或 `entries`，因此 WebUI/CLI/导出/重载都不会看到或重复它；`messages` 是持久化投影，不等于 Provider 实际请求的逐字镜像（真实请求 = 顶层系统提示 + 本次注入 + `messages`）。Compaction 握手仍是持久 `system/message` 边界。

因此默认 `ListModelMessages` 不含思维链；`POST /api/v1/sessions` 的 `messages` 与 `GET .../messages` 也使用这个 reasoning-free 投影，而 `entries` 才是完整日志。Agent 内部为了 `send_reasoning` 与 `kept_messages` 会加载 reasoning-inclusive 版本，但对 Provider 的请求只在该模型 `send_reasoning=true` 时携带 Reasoning（见 [llm.md](llm.md)）。`ModelMessages` 的默认行为保持旧测试的“不重放 reasoning”。

## 自动压缩边界（Compaction）

Agent 达到上下文阈值时，会先用同一 Provider 的一次无工具摘要请求总结旧前缀，然后真实调用主模型确认 User 摘要（通常回复 `Got It`），成功后由系统填入 User `Continue the task.`。整个握手和保留尾段追加为一条 `system/message` 边界。它**不是**可变摘要或覆盖旧行：完整旧日志继续保留，只在 `ModelMessages` 投影中建立新的起点。

```json
{"text":"continuation brief …","compaction":true,"original_messages":5,"original_tokens":12100,"trigger_tokens":96000,"strategy":"summary","usage":{"prompt_tokens":800,"completion_tokens":100,"total_tokens":900},"kept_messages":[{"role":"assistant","content":"…","tool_calls":[{"id":"c1","name":"read_file","arguments":"{}"}]},{"role":"tool","content":"…","tool_call_id":"c1","name":"read_file"}],"compaction_prompt":"The earlier conversation was compacted … If you understand this summary, reply with \"Got It\" …","ack":"Got It","ack_reasoning":"…","continue_message":"Continue the task.","ack_usage":{"prompt_tokens":20,"completion_tokens":5,"total_tokens":25}}
```

- `compaction:true` 是重置标志；普通 `system/message` 没有该字段。`text` 是摘要生成调用的原始 content（审计/UI 中此事件仍按 system 渲染）。
- `original_messages` 是被摘要的旧消息条数（不含 kept tail）；`original_tokens` 是触发时的估算/校正 prompt token 数；`trigger_tokens` 是生效阈值；`strategy` 当前为 `summary`；`usage` 是摘要生成调用用量；`ack_usage` 是真实确认调用用量。
- `kept_messages` 是合法的近期模型可见消息后缀（默认最多 100 条，工具调用/结果成对，可因安全边界多保留若干条，也含保留的 reasoning 字段）；`compaction_prompt` 是发给主模型的实际 User 摘要消息全文（含 `Got It` 指示）；`ack` 是真实 assistant 回复；`ack_reasoning` 是 ack 的 reasoning；`continue_message` 固定为 `Continue the task.`。
- 新格式 `ModelMessages` 重建为 `RoleUser(compaction_prompt)` → `RoleAssistant(ack)` → `RoleUser(continue_message)` → `kept_messages` → 边界后的普通事件；旧格式（无 `compaction_prompt`）仍为 `RoleSystem(text)` + `kept_messages`。多个边界取最新一个。
- Agent 下一轮请求由顶层系统提示 + 上述 User/assistant 握手 + kept tail + 之后的新消息组成；`send_reasoning=true` 时 ack/kept/后续 assistant 的 reasoning 按 [llm.md](llm.md) 回传，否则仍不重放。
- 摘要、ack 失败/空响应/取消不会追加边界或 Continue；详见 [context-compaction.md](context-compaction.md)（按模型阈值/默认值、环境变量、尾段安全规则、握手、失败语义、用量与限制）。

## HTTP 响应

`GET /api/v1/sessions/{id}/messages` 与 `POST /api/v1/sessions/{id}/messages` 都返回：

- `messages`：默认 reasoning-free 的 model-visible 投影（user / assistant / tool；新压缩后是 User 摘要 → assistant ack → User `Continue the task.` → kept tail → 后续；旧压缩边界则保留 legacy system 摘要）
- `entries`：完整 `session_log`，按 `seq` 升序；每项为 `{"seq","type","time","data"}`

CLI 继续使用 `messages`；WebUI 用 `entries` 渲染折叠的思维链和「工具调用 + 结果」组。

## 审计查询

直接查询 SQLite（Host 退出后或用只读连接）即可还原全过程：

```sql
-- 按顺序看某个会话的全部行
SELECT seq, type, time, data FROM session_log WHERE session_id = :session ORDER BY seq;

-- 只看思维链（默认不进入模型上下文；仅该模型 send_reasoning=true 时回传）
SELECT seq, json_extract(data, '$.reasoning') AS reasoning
  FROM session_log
 WHERE session_id = :session AND type = 'assistant/message' AND json_extract(data, '$.reasoning') IS NOT NULL
 ORDER BY seq;

-- 把 tool/call 与 tool/result 按 call_id 对上，并保留未完成调用/孤儿结果
SELECT json_extract(data, '$.call_id') AS call_id,
       MAX(CASE WHEN type = 'tool/call'   THEN seq END)  AS call_seq,
       MAX(CASE WHEN type = 'tool/call'   THEN data END) AS call_data,
       MAX(CASE WHEN type = 'tool/result' THEN seq END)  AS result_seq,
       MAX(CASE WHEN type = 'tool/result' THEN data END) AS result_data,
       MAX(CASE WHEN type = 'tool/result' THEN json_extract(data, '$.is_error') END) AS is_error
  FROM session_log
 WHERE session_id = :session AND type IN ('tool/call', 'tool/result')
 GROUP BY json_extract(data, '$.call_id')
 ORDER BY COALESCE(call_seq, result_seq);
```

## shell 日志与记忆（schema v4，独立于 session_log）

- **shell 完整输出不在 session_log 里重复保存**：`tool/call` 记录原始参数，`tool/result.content` 记录模型实际看到的文本（包括 `Purpose` 行、`shell_log_id`、元数据与有界预览）。完整 stdout/stderr 字节保存在 schema v4 的 `shell_logs` 表中，由结果里的 `shell_log_id` 关联；可用 `read_shell_log` 按 id 分页读取，或在 Host 退出后直接查 SQLite。会话日志依旧是 append-only 审计主线；删除 session 不会删除 `shell_logs`（日志按执行保留）。
- **记忆不写进 session_log 的正文**：模型调用 `memory_write` / `memory_search` / `memory_read` / `memory_list` 的 `tool/call` 与 `tool/result` 照常进入日志（用于审计），但 `memories` 表本身是独立、跨 session、跨重启的持久数据，不随 session 删除；它也不会自动进入模型上下文，只有工具结果返回的摘要/内容才进入当轮上下文。表结构与有限接口见 [memory.md](memory.md)。
- 两者都位于同一个 `mote.db`（schema v4），与 `session_log` 共用连接与事务边界；详见 [database.md](database.md) 与 [tools.md](tools.md)。

## 迁移（v2 → v3）

旧 `messages` 行按 session 和原 seq 顺序转换并重新编号：`user`→`user/message`；`system`→`system/message`；`assistant`→`assistant/message`，其 `tool_calls` 再展开为 `tool/call` 行；`tool`→`tool/result`；保留原 `created_at` 为 `time`。迁移成功后删除旧 `messages` 表。转换失败时整个 schema 迁移事务回滚，数据库保持 schema v2。v1 数据库依次迁移 v2→v3。

## 边界

- 这是「会话内 append-only」；没有修改/删除单条日志的操作。删除整个 session 会级联删除其日志（当前 HTTP API 未暴露删除会话）。
- 审计内容按原样写入数据库（包括工具参数、工具结果和思维链）；未设置 Host 密码时数据库为明文；设置密码并锁定/正常退出后整个数据库文件加密，见 [security.md](security.md)。

## 导出

`GET /api/v1/sessions/{id}/export` 返回 `{"format":"mote-session-log","version":1,"exported_at":"…Z","session":{…},"entries":[…]}`，`entries` 就是该会话完整 append-only 日志。WebUI 顶栏「导出会话日志」会下载 `mote-session-<id>.json`。导出不包含 Host bearer、API Key 或密码；其余审计边界同 [database.md](database.md)。
- 日志行不会自动裁剪/压缩：自动压缩只改变模型可见投影的起点；完整 entries 仍会随 session 增长。目前没有分页 API，直接查询数据库（或用 `GET .../export`）及后续扩展分页是预期的演进方向。