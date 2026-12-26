# 数据库

## 文件与作用域

- 默认数据库是当前工作目录下的 `mote.db`；`--db PATH` 可指定其他文件，相对路径按 Starter 的 cwd 解析并规范化为绝对路径。
- 同一 cwd 可以用 `--db` 启动多个不同数据库的实例；同一个数据库文件同一时刻只允许一个 Host。
- 实例的边界是数据库文件，不是 cwd。Key、设置、会话、日志等数据都保存在数据库内，同一 cwd 下不同数据库互不相通。
- 数据库实现在 `internal/store`；Starter 的预检在 `internal/preflight`，只做只读检查，不创建、不迁移、不拿锁。

## 独占

Host 打开数据库时使用 `locking_mode=EXCLUSIVE` 并在启动时开启一个立即写事务触碰元数据行以取得独占锁。连接在 Host 生命周期内保持打开，锁不会释放；Host 退出或被终止时由操作系统/SQLite 释放。

- 第二个 Host 的只读预检或打开尝试会得到 `DB_LOCKED`；它不会改变数据库，也不会启动任何 Client。
- 预检和 Host 真正取锁之间存在竞态，所以 Host 取锁后必须重新校验元数据与 schema。预检只是快速失败的快路径。
- 不依赖 PID 文件或副锁文件；没有额外的状态文件需要清理。

## 创建与版本校验

文件不存在或大小为 0 时，Host 在单个事务中初始化 schema 4。`meta` 表是 `WITHOUT ROWID` 的 `(key TEXT PRIMARY KEY, value TEXT NOT NULL)`，当前包含：

| key | 示例 | 含义 |
|---|---|---|
| `app_id` | `mote` | 应用标识，必须与 `PRAGMA application_id` 对应 |
| `schema_version` | `4` | 必须等于 `PRAGMA user_version` |
| `created_at` | `2026-12-24T00:24:41Z` | 创建时间（UTC RFC 3339） |

`PRAGMA application_id = 1836016741`（十六进制 `0x6d6f7465`，即 ASCII `mote`），`PRAGMA user_version = 4`。

### schema v3 核心表（v4 保留）

```sql
CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE sessions (
  id         TEXT PRIMARY KEY,
  title      TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
) WITHOUT ROWID;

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

- `settings`：`llm.providers`（阶段 42+，JSON 数组：多供应商 profile `{id,name,protocol,base_url,model,api_key,reasoning_effort}`）、`llm.active_provider_id`、`llm.base_url`、`llm.model`、`llm.api_key`、`llm.protocol`、`llm.reasoning_effort`（后五项为 active provider 的兼容镜像，读取旧单配置时自动迁移成 id=`default` 的 profile）、`system.prompt`、`llm.model_context_profiles`、`cli.language`、`workspace.sandbox`（阶段 12B，JSON `{mode:"workspace",root}` 或 `{mode:"none"}`：持久化的 Workspace 沙盒同意结果）。未设置 Host 密码时为明文；设置密码并锁定/正常退出后整个数据库文件加密（见 [security.md](security.md)）。
- `sessions.id` 形如 `ses_<24 hex>`；`session_log` 是完整的 append-only 会话日志（推理、工具调用/结果与模型可见消息都在其中），详见 [session-log.md](session-log.md)。
- 时间戳为 UTC RFC3339Nano 文本；`Store.AppendLog` 在同一事务中插入一行并更新 `sessions.updated_at`。`Store.UpdateSessionTitle`（`RenameSession` 为兼容别名）以同一 `nowStamp` 格式更新 `sessions.title` 与 `sessions.updated_at`：标题 trim 后须非空、单行无控制字符、≤120 rune，否则 `BAD_REQUEST`；不存在的 session 返回 `NOT_FOUND`。没有修改或删除单条日志的 API（数据库触发器拒绝 UPDATE）；删除整个 session 会级联删除其日志。
- 旧的 `messages` 表已由 schema v3 移除；模型上下文由 `ListModelMessages` 从日志投影得到。

### schema v4 新增表

v3→v4 只新增两张表与两个索引，不改旧表或旧行。

```sql
CREATE TABLE shell_logs (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  command     TEXT NOT NULL,
  cwd         TEXT NOT NULL,
  exit_code   INTEGER NOT NULL,
  timed_out   INTEGER NOT NULL CHECK (timed_out IN (0, 1)),
  truncated   INTEGER NOT NULL CHECK (truncated IN (0, 1)),
  stdout      BLOB NOT NULL,
  stderr      BLOB NOT NULL,
  duration_ms INTEGER NOT NULL,
  created_at  TEXT NOT NULL,
  task_id     TEXT
);
CREATE INDEX idx_shell_logs_created_at ON shell_logs(created_at);

CREATE TABLE memories (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  content    TEXT NOT NULL,
  tags       TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(tags)),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX idx_memories_updated_at ON memories(updated_at);
```

- `shell_logs`：每次 `shell` 工具实际启动的命令在返回前写入一行（成功、非零退出、超时、截断与取消都保存）。`stdout`/`stderr` 是 BLOB，内容为每次 shell 调用的输出原始字节按该调用 `encoding`（默认 `utf-8`）解码后的 UTF-8 文本字节（非法/截断序列替换为 U+FFFD；日志始终是有效 UTF-8 文本，SQL 中可用 `CAST(stdout AS TEXT)` 查看；默认 utf-8 时字节不变）。`timed_out` / `truncated` 是 0/1 整数；`truncated=1` 表示触发了**每流 4 MiB 的硬捕获上限**、日志本身可能不完整（返回预览被截断不算）。`task_id` 可空，留给以后的后台任务池。`created_at` 为 UTC RFC3339Nano，`duration_ms` 为命令耗时。只通过 `Store.SaveShellLog/GetShellLog/ListShellLogs` 访问，没有删除/修改 API，也不随 session 删除。详见 [tools.md](tools.md)。
- `memories`：`content` 原文，`tags` 为 JSON 字符串数组（`json_valid` CHECK），时间列为 UTC RFC3339Nano。只由 `memory_write` / `memory_search` / `memory_read` / `memory_list` 经 `Store.CreateMemory/GetMemory/SearchMemories/ListMemories` 访问（参数化 SQL，无任意 SQL 接口）；详见 [memory.md](memory.md)。

### 版本校验与迁移

| 情况 | 错误码 |
|---|---|
| 文件头不是 `SQLite format 3\0` 或打不开为 SQLite | `DB_NOT_SQLITE` |
| 是合法 SQLite 但 `application_id` 不是 mote | `DB_NOT_MOTE` |
| `meta.app_id`、`meta.schema_version` 缺失/不是数字/与 PRAGMA 不一致 | `DB_METADATA_MISMATCH` |
| `user_version` 大于二进制支持的 schema（`SchemaVersion = 4`） | `DB_SCHEMA_TOO_NEW` |
| `user_version` 低于仍可迁移的最老 schema（`MinSchemaVersion = 1`） | `DB_SCHEMA_TOO_OLD` |
| 无法读取或取独占（被另一实例占用） | `DB_LOCKED` / `DB_PERMISSION` |
| 文件损坏 | `DB_CORRUPT` |

schema 1 的数据库由新 Host 依次在各自事务中迁移到 2、3、4；schema 2 迁移到 3、4；schema 3 直接迁移到 4。v2→v3 把旧 `messages` 行转换为 `session_log` 事件（assistant 的 tool_calls 展开为显式 `tool/call` 行），按每个 session 重新从 1 编号；成功后删除旧表。v3→v4 创建 `shell_logs` 与 `memories` 及它们的索引（`internal/store/schema_v4.go`，函数 `applySchemaV4`）。每一步和 `meta.schema_version` / `PRAGMA user_version` 的更新在同一事务里，转换失败会回滚并保持迁移前版本。`Inspect` 对旧 schema 返回原版本号且不报错（允许 Host 之后迁移）；Starter 不迁移。应用版本（`mote <version>`）与 schema 版本互相独立。

## 写入与文件形态

- 当前使用 SQLite 默认的回滚日志模式（未启用 WAL）；正常关闭后只有一个数据库文件，无 `-wal`/`-shm` 常驻文件。
- 只有 Host 写数据库。预检不写、读路径不加写锁。
- `synchronous=NORMAL`、`foreign_keys=ON`、`busy_timeout=0`。Host 内部只有一个数据库连接（`MaxOpenConns=1`），数据库访问天然串行。
- 会话删除只删除 `sessions` 行并依靠外键级联清理 `session_log`；目前 HTTP API 未暴露删除。

## 删除全部数据

停止实例（Ctrl+C，或让最后一个 Client 正常退出）后，删除该 cwd 下的 `mote.db` 即可清空全部数据；当前不会生成其他数据文件；删除 `mote.db` 同时清空会话、设置、`shell_logs` 与 `memories`。不要在一个正在运行的实例上直接删除数据库文件：Windows 上会因仍被打开而失败，其他平台可能让运行中的 Host 继续写已删除的 inode。

## 安全边界（刻意选择）

未设置 Host 密码时，所有数据（包括 model API Key、完整日志、思维链、shell 的 stdout/stderr 与记忆）按原设计以明文保存在数据库文件中，不做静态加密。设置密码并锁定或带密码正常退出后，整个数据库文件为 AES-256-GCM 密文（`MOTEDB01` 信封）；解锁后运行的连接使用原路径明文文件，因此仍请依靠文件系统和用户账户权限保护数据库，不要提交数据库或把它放进共享目录。不要手动编辑/复制运行中的数据库；边界说明见 [security.md](security.md)。密码与临时 Host 令牌不写入数据库。

## 阶段 12B：任务池与沙盒设置

- **没有新表、没有 schema 迁移**（SchemaVersion 仍为 4）。任务池（`internal/tasks`）完全在 Host 内存中：任务 id、状态、结果、取消由 Go 结构保护；Host 重启/锁定即丢，关机会取消全部任务。
- `settings` 新 key `workspace.sandbox`：用户同意建立 Workspace 沙盒时写 `{"mode":"workspace","root":"<canonical root>"}`；拒绝时写 `{"mode":"none"}`；之后无显式 `--workspace` 启动（或解锁）时据此恢复。显式有效 `--workspace` 优先并写回 workspace 选择。`sandbox_mode=pending` 从不持久化。
- `shell_logs.task_id` 保持可空且暂不写入（后台 shell 通过 `shell_log_id` + `read_shell_log` 查看输出）。
