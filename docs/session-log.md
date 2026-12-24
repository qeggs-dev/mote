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
| `system/message` | `{"text":"..."}`（普通系统消息 / v2 迁移）；自动压缩时带 `compaction:true` 及原 token/策略等元数据（见下） |
| `user/message` | `{"text":"用户输入"}` |
| `assistant/message` | `{"content":"...","reasoning":"...","tool_calls":[{"id","name","arguments"}],"finish_reason":"...","usage":{...},"duration_ms":1200}`；各项按需出现 |
| `tool/call` | `{"call_id":"call_1","name":"edit_file","arguments":"{...}"}` |
| `tool/result` | `{"call_id":"call_1","name":"edit_file","content":"...","is_error":false}` |

一轮 Send 的追加顺序：`user/message` → `assistant/message` → 对每个 tool call 依次追加 `tool/call`、执行工具、追加 `tool/result` → 下一轮 `assistant/message`，直到某个 assistant 没有 tool_calls。模型调用失败、被取消或超过步数时，已经追加的行保留；不会回滚或改写。

- `assistant/message` 的 `reasoning` 来自 OpenAI 兼容响应的 `reasoning_content`（没有时回退到 `reasoning` 字段），原样保存供审计。
- `assistant/message.usage` 保存 provider 的 token 计数（`prompt_tokens`/`completion_tokens`/`total_tokens`）；当 provider 报告缓存命中时还有 `cache_hit_tokens`（`prompt_tokens` 的一部分；DeepSeek 顶层 `prompt_cache_hit_tokens` 优先，否则 OpenAI `prompt_tokens_details.cached_tokens`）。`duration_ms` 是这一步模型调用的实际耗时（毫秒，最小 1ms）。旧日志或 v2→v3 迁移行没有这两个字段；WebUI 的底部统计栏在它们缺失时省略 tok/s 或缓存命中，并继续显示其它可算的指标。
- `tool/call` 是显式的调用记录（方便按行审计，也与 assistant 上的 `tool_calls` 对应）；`tool/result` 记录工具实际返回或错误文本及 `is_error`。
- 每个工具调用都必须带必填 `description` 操作描述（写在 `tool/call.data.arguments` 的原始 JSON 中，英文参数说明）；有效描述的 `tool/result.content` 以 `Purpose: <description>` 行开头，因此 UI 折叠摘要和审计查询都能直接读出这次操作用途。

## 模型可见上下文（Model-Messages 投影）

`Store.ListModelMessages` **在 SQL 里只选择** `system/message`、`user/message`、`assistant/message`、`tool/result` 四种行（不读也没有加载 reasoning 或 tool/call 行），再经 `sessionlog.ModelMessages` 投影为 Provider 的聊天消息：

- `user/message` → `llm.Message{role:"user",content:text}`
- `system/message` → `llm.Message{role:"system",content:text}`；若 `compaction:true`，先丢弃此前已投影的全部消息，再从该摘要重建可见上下文（最新边界胜出）。旧的无 `compaction` 系统文案与 v2 迁移不触发重置。
- `assistant/message` → `llm.Message{role:"assistant",content, tool_calls}`；**不复制 `reasoning`**，也不带 usage/finish_reason
- `tool/result` → `llm.Message{role:"tool", content, tool_call_id:call_id, name}`
- `tool/call`、未知的未来事件 → 不进入模型上下文

因此 Provider 请求中的历史不包含思维链；`POST .../messages` 返回的 `messages` 也是这个 model-visible 投影，而 `entries` 才是完整日志。

## 自动压缩边界（Compaction）

Agent 达到上下文阈值时，会用同一 Provider 发一次无工具摘要请求，并把摘要结果追加为 `system/message`。它**不是**可变摘要或覆盖旧行：完整旧日志继续保留，只在 `ModelMessages` 投影中建立新的起点。

```json
{"text":"continuation brief …","compaction":true,"original_messages":3,"original_tokens":12100,"trigger_tokens":96000,"strategy":"summary","usage":{"prompt_tokens":800,"completion_tokens":100,"total_tokens":900}}
```

- `compaction:true` 是唯一的重置标志；普通 `system/message` 没有该字段。
- `original_messages` 是被替换的模型可见消息条数；`original_tokens` 是触发时的估算/校正 prompt token 数；`trigger_tokens` 是生效阈值；`strategy` 当前为 `summary`；`usage` 是该次摘要调用的 token 用量。
- `sessionlog.ModelMessages` 遇到边界时丢弃该条之前的全部投影，保留摘要及之后的全部可见消息；多个边界取最新一个。
- Agent 下一轮请求由顶层系统提示 + 摘要 + 边界之后的新消息组成，reasoning 仍不重放。
- 摘要调用失败、取消或空响应不会追加边界；详见 [context-compaction.md](context-compaction.md)（触发阈值、默认值、环境变量、失败语义、用量与已知限制）。

## HTTP 响应

`GET /api/v1/sessions/{id}/messages` 与 `POST /api/v1/sessions/{id}/messages` 都返回：

- `messages`：model-visible 上下文（user / assistant / tool；无 reasoning）
- `entries`：完整 `session_log`，按 `seq` 升序；每项为 `{"seq","type","time","data"}`

CLI 继续使用 `messages`；WebUI 用 `entries` 渲染折叠的思维链和「工具调用 + 结果」组。

## 审计查询

直接查询 SQLite（Host 退出后或用只读连接）即可还原全过程：

```sql
-- 按顺序看某个会话的全部行
SELECT seq, type, time, data FROM session_log WHERE session_id = :session ORDER BY seq;

-- 只看思维链（不会进入模型上下文）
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

## 迁移（v2 → v3）

旧 `messages` 行按 session 和原 seq 顺序转换并重新编号：`user`→`user/message`；`system`→`system/message`；`assistant`→`assistant/message`，其 `tool_calls` 再展开为 `tool/call` 行；`tool`→`tool/result`；保留原 `created_at` 为 `time`。迁移成功后删除旧 `messages` 表。转换失败时整个 schema 迁移事务回滚，数据库保持 schema v2。v1 数据库依次迁移 v2→v3。

## 边界

- 这是「会话内 append-only」；没有修改/删除单条日志的操作。删除整个 session 会级联删除其日志（当前 HTTP API 未暴露删除会话）。
- 审计内容按原样写入数据库（包括工具参数、工具结果和思维链）；未设置 Host 密码时数据库为明文；设置密码并锁定/正常退出后整个数据库文件加密，见 [security.md](security.md)。

## 导出

`GET /api/v1/sessions/{id}/export` 返回 `{"format":"mote-session-log","version":1,"exported_at":"…Z","session":{…},"entries":[…]}`，`entries` 就是该会话完整 append-only 日志。WebUI 顶栏「导出会话日志」会下载 `mote-session-<id>.json`。导出不包含 Host bearer、API Key 或密码；其余审计边界同 [database.md](database.md)。
- 日志行不会自动裁剪/压缩：自动压缩只改变模型可见投影的起点；完整 entries 仍会随 session 增长。目前没有分页 API，直接查询数据库（或用 `GET .../export`）及后续扩展分页是预期的演进方向。
