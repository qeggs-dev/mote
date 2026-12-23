# 数据库

## 文件与作用域

- 默认数据库是当前工作目录下的 `mote.db`；`--db PATH` 可指定其他文件，相对路径按 Starter 的 cwd 解析并规范化为绝对路径。
- 同一 cwd 可以用 `--db` 启动多个不同数据库的实例；同一个数据库文件同一时刻只允许一个 Host。
- 实例的边界是数据库文件，不是 cwd。Key、设置、会话等数据都保存在数据库内，同一 cwd 下不同数据库互不相通。
- 数据库实现在 `internal/store`；Starter 的预检在 `internal/preflight`，只做只读检查，不创建、不迁移、不拿锁。

## 独占

Host 打开数据库时使用 `locking_mode=EXCLUSIVE` 并在启动时开启一个立即写事务触碰元数据行以取得独占锁。连接在 Host 生命周期内保持打开，锁不会释放；Host 退出或被终止时由操作系统/SQLite 释放。

- 第二个 Host 的只读预检或打开尝试会得到 `DB_LOCKED`；它不会改变数据库，也不会启动任何 Client。
- 预检和 Host 真正取锁之间存在竞态，所以 Host 取锁后必须重新校验元数据与 schema。预检只是快速失败的快路径。
- 不依赖 PID 文件或副锁文件；没有额外的状态文件需要清理。

## 创建与版本校验

文件不存在或大小为 0 时，Host 在单个事务中初始化 schema 2。`meta` 表是 `WITHOUT ROWID` 的 `(key TEXT PRIMARY KEY, value TEXT NOT NULL)`，当前包含：

| key | 示例 | 含义 |
|---|---|---|
| `app_id` | `mote` | 应用标识，必须与 `PRAGMA application_id` 对应 |
| `schema_version` | `2` | 必须等于 `PRAGMA user_version` |
| `created_at` | `2026-12-24T00:24:41Z` | 创建时间（UTC RFC 3339） |

`PRAGMA application_id = 1836016741`（十六进制 `0x6d6f7465`，即 ASCII `mote`），`PRAGMA user_version = 2`。

### schema v2 表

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

CREATE TABLE messages (
  seq          INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id   TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  role         TEXT NOT NULL,
  content      TEXT NOT NULL,
  tool_calls   TEXT NOT NULL,
  tool_call_id TEXT NOT NULL,
  name         TEXT NOT NULL,
  created_at   TEXT NOT NULL
);
CREATE INDEX idx_messages_session_seq ON messages(session_id, seq);
```

- `settings`：`llm.base_url`、`llm.model`、`llm.api_key`（明文，按用户设计）。
- `sessions.id` 形如 `ses_<24 hex>`；`messages.tool_calls` 是 `llm.ToolCall` 数组的 JSON 文本（无工具调用时存 `[]`）。
- 时间戳为 UTC RFC3339Nano 文本；`AppendMessage` 在同一事务中写入消息并更新 `sessions.updated_at`。

### 版本校验与迁移

| 情况 | 错误码 |
|---|---|
| 文件头不是 `SQLite format 3\0` 或打不开为 SQLite | `DB_NOT_SQLITE` |
| 是合法 SQLite 但 `application_id` 不是 mote | `DB_NOT_MOTE` |
| `meta.app_id`、`meta.schema_version` 缺失/不是数字/与 PRAGMA 不一致 | `DB_METADATA_MISMATCH` |
| `user_version` 大于二进制支持的 schema（`SchemaVersion = 2`） | `DB_SCHEMA_TOO_NEW` |
| `user_version` 低于仍可迁移的最老 schema（`MinSchemaVersion = 1`） | `DB_SCHEMA_TOO_OLD` |
| 无法读取或取独占（被另一实例占用） | `DB_LOCKED` / `DB_PERMISSION` |
| 文件损坏 | `DB_CORRUPT` |

schema 1 的旧数据库可由新 Host 在单个事务中迁移到 2（建上表/索引，更新 `meta.schema_version` 与 `user_version`）；迁移失败会回滚。`Inspect` 对 schema 1 返回 `SchemaVersion=1` 且不报错（允许 Host 之后迁移）；Starter 不迁移。应用版本（`mote <version>`）与 schema 版本互相独立：可读版本不同不构成启动失败。

## 写入与文件形态

- 当前使用 SQLite 默认的回滚日志模式（未启用 WAL）；正常关闭后只有一个数据库文件，无 `-wal`/`-shm` 常驻文件。
- 只有 Host 写数据库。预检不写、读路径不加写锁。
- `synchronous=NORMAL`、`foreign_keys=ON`、`busy_timeout=0`。Host 内部只有一个数据库连接（`MaxOpenConns=1`），数据库访问天然串行。
- 会话删除会先删除其消息（并依赖外键级联）；目前 HTTP API 未暴露删除。

## 删除全部数据

停止实例（Ctrl+C，或让最后一个 Client 正常退出）后，删除该 cwd 下的 `mote.db` 即可清空全部数据；当前不会生成其他数据文件。不要在一个正在运行的实例上直接删除数据库文件：Windows 上会因仍被打开而失败，其他平台可能让运行中的 Host 继续写已删除的 inode。

## 安全边界（刻意选择）

所有数据（包括 model API Key）按设计以明文保存在数据库文件中，不做静态加密。请依靠文件系统和用户账户权限保护数据库；不要提交数据库、不要把它放进共享目录。临时 Host 令牌不写入数据库。