# 记忆：共享 SQLite 的有限工具接口

mote 的记忆系统**直接复用 `mote.db` 中同一连接、同一事务边界**：schema v4 新增 `memories` 表，模型通过四个有限的结构化工具读写，而不是拿到数据库句柄或任意 SQL。记忆跨 session、跨 Host 重启持久化（数据与设置、会话日志在同一个数据库文件中；加密/锁定语义也相同）。

实现：`internal/store/memories.go`（Store 方法）、`internal/store/schema_v4.go`（表）、`internal/tools/memory`（工具）；Host 在 `buildAgent` 中用 `memory.New(a.store).Tools()` 把四个工具注册给父 Agent（子代理仍只有四个文件工具）。

Host 在提供 `memory_*` 工具时，还会通过请求级上下文注入的 `memory-guidance` 块给模型简洁的使用提示（何时读写、先搜后写、不要存密钥、记忆不会自动进入上下文）。`memories` 表本身不自动注入；只有工具结果会进入当轮上下文。见 [context-injection.md](context-injection.md)。

## 表结构（schema v4）

```sql
CREATE TABLE memories (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  content    TEXT NOT NULL,
  tags       TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(tags)),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX idx_memories_updated_at ON memories(updated_at);
```

- `content` 是原文（允许换行与制表符；不允许 NUL）；写入时上限 64 KiB。
- `tags` 是 JSON 字符串数组（工具层规范化：trim、去空、去重；最多 16 个，每个 ≤64 rune，不得含控制字符）。
- 时间是 UTC RFC3339Nano；创建时 `created_at = updated_at`。当前没有更新/删除记忆的工具；Store 仅有 `CreateMemory` / `GetMemory` / `SearchMemories` / `ListMemories`。
- 记忆不随任何 session 删除而删除，也没有会话外键；它们属于整个数据库（即该 Workspace 的该实例）。

## 工具（均为 `required: description`、`additionalProperties:false`）

| 工具 | 参数 | 返回 |
|---|---|---|
| `memory_write` | `description`（必填）、`content`（必填）、`tags`（可选） | `memory_id: <id>` + 保存摘要（字节数、tags） |
| `memory_search` | `description`（必填）、`query`（必填）、`limit`（可选，默认 10，1..50） | 每条：`- id: N | tags: ... | updated_at: ...` + 一行摘要；无结果 / 截断标记 |
| `memory_read` | `description`（必填）、`id`（必填正整数） | `memory_id`、`created_at`、`updated_at`、`tags` 与 `content:` 后的完整内容 |
| `memory_list` | `description`（必填）、`limit`（可选，默认 20，1..50） | 与搜索相同的结果行（不含完整 content），最新在前；无记忆时 `No memories stored.` |

### memory_write

- `content` 必填，`strings.TrimSpace` 后必须非空；原样保存（不做规范化）；最大 `65536` 字节；含 NUL 字节报错。`content` 缺失或类型错误报错。
- `tags` 可为 JSON 字符串数组，也可为**一个逗号分隔字符串**（英文逗号、全角逗号 `，`、分号均可作分隔）；元素 trim、去空、精确去重；超过 `16` 个标签、任一标签超过 `64` 字符或含控制字符报错。未给或全空保存为 `[]`。
- 成功输出示例：`memory_id: 3` 下一行 `Saved memory 3 (52 bytes; tags: go, testing).`。模型用返回的 id 调 `memory_read`。

### memory_search

- `query` 必填，trim 后非空，最大 1024 字节。按空白切分为多个词，**每个词都必须命中**（AND）：命中 `content` 或 `tags` 的 JSON 文本。
- SQL 始终是固定模板加参数绑定：`(content LIKE ? ESCAPE '!' OR tags LIKE ? ESCAPE '!') AND ... ORDER BY id DESC LIMIT ?`。`%`、`_`、`!` 先按字面量转义（`!→!!`、`%→!%`、`_→!_`），因此 `100%` 只匹配字面 `100%`，`_` 不会变成通配符。**没有任何路径拼接模型输入进 SQL**；没有 SQL 参数或执行任意语句的工具。SQLite 的 `LIKE` 对 ASCII 大小写不敏感（非 ASCII 仍精确匹配）。
- 返回按 `id DESC`（最新写入在前），`limit` 默认 10、最大 50。实际取 `limit+1` 条判断是否截断（截断时附 `[truncated: reached limit N; refine the query or raise limit (max 50)]`）。
- 每条结果是 `- id: <id> | tags: a, b | updated_at: <time>` 加下一行摘要：空白折叠成单空格，最多 240 rune，超出加 `…`；**不含完整 content**，需要全文用 `memory_read`。
- 无结果：`No memories matched query "..." (limit N).`

### memory_read

- `id` 必填、正整数；不存在的 id 返回 `memory 999 not found`。输出包含 `memory_id`、`created_at`、`updated_at`、`tags`（无标签写 `(none)`）和 `content:` 后完整内容（最多 64 KiB，写入时的上限保证读取有界）。末尾若原文没有换行会补一个结果换行；原文本身不变。
- 不提供“按 id 删除/更新”的工具（本轮不需要；记忆是追加式记录）。

### memory_list

- 最新在前列出最多 `limit`（默认 20，最大 50）条：`- id: ... | tags: ... | updated_at: ...` + 有界摘要。取 `limit+1` 检测截断并标注。空库返回 `No memories stored.`。

## 持久化与并发

- 四张工具共享 Host 的 `*store.Store`（`MaxOpenConns=1` 的同一 SQLite 连接）；写入校验全部在调用 `CreateMemory` 前完成，Store 操作走参数化 SQL / prepare 风格绑定。
- 数据在同一个 `mote.db`：关闭并重新打开 Store（Host 重启）后 id、内容、tags、时间保持不变，自增 id 继续递增；任意 session 写入的记忆可被其他 session 的 `memory_search`/`memory_read` 找到（`internal/host/tools_expansion_test.go` 覆盖跨 session；`internal/store/store_v4_test.go` 与 `internal/tools/memory/memory_test.go` 覆盖重启后读取）。
- 密码锁定/加密、独占锁、预检版本范围等与数据库整体一致（见 [security.md](security.md) 与 [database.md](database.md)）；没有单独的“记忆文件”或额外状态。
- 记忆与 append-only `session_log` 是不同表：会话删除不会删除记忆；日志只记录模型调用 `memory_*` 的 tool call/result（包括最终返回给模型的内容与 `Purpose` 行）。

## 安全边界

- 模型能做的只有：写一条有界文本+标签、按字面关键词搜索（有界结果）、按 id 读全文、按最新列出摘要。**没有任意 SQL、没有文件路径、没有删除/更新/批量导入**；搜索结果与列表的 content 摘要都有 240 rune 上限，不会一次返回超长内容。
- SQL 注入类输入（例如 `'; DROP TABLE memories; --`）会被当作普通查询词做参数绑定匹配，不会改变表结构；`store_v4_test.go` 与 `memory_test.go` 有对应断言。
- 和数据库中的其它数据一样：未设置 Host 密码时 `memories` 在 `mote.db` 中明文保存；需要静态保护请使用 Host 锁定/密码功能并依靠文件系统权限（见 [security.md](security.md)）。不要提交数据库或放入共享目录。

## 测试覆盖

- `internal/store/store_v4_test.go`：schema v3→v4 迁移与回滚、列/索引、写入-检索-读取-列表、大小写、多词 AND、字面 `%`/`_`/`!`、SQL 样式输入、limit、关闭重开后持久化、空 tags、时间戳格式。
- `internal/tools/memory/memory_test.go`：四个工具 schema（必填 description、additionalProperties:false、无 SQL 参数）、description 校验与无副作用、tags 数组/字符串、写入校验/上限、摘要长度上限、搜索截断与无结果、read 全文/缺 id、list 最新在前/截断、SQL 注入数据安全、重开 Store 后仍可读、nil store 报错。
- `internal/host/tools_expansion_test.go`：假 OpenAI 端点驱动真实 Host 回合调用 `memory_write`/`memory_search`/`memory_read`/`memory_list`，并在第二个 session 里召回同一记忆。
