# 数据库

## 文件与作用域

- 默认数据库是当前工作目录下的 `mote.db`；`--db PATH` 可指定其他文件，相对路径按 Starter 的 cwd 解析并规范化为绝对路径。
- 同一 cwd 可以用 `--db` 启动多个不同数据库的实例；同一个数据库文件同一时刻只允许一个 Host。
- 实例的边界是数据库文件，不是 cwd。Key、设置、会话等数据将来都保存在数据库内，同一 cwd 下不同数据库互不相通。
- 数据库实现在 `internal/store`；Starter 的预检在 `internal/preflight`，只做只读检查，不创建、不迁移、不拿锁。

## 独占

Host 打开数据库时使用 `locking_mode=EXCLUSIVE` 并在启动时开启一个立即写事务触碰元数据行以取得独占锁。连接在 Host 生命周期内保持打开，锁不会释放；Host 退出或被终止时由操作系统/SQLite 释放。

- 第二个 Host 的只读预检或打开尝试会得到 `DB_LOCKED`；它不会改变数据库，也不会启动任何 Client。
- 预检和 Host 真正取锁之间存在竞态，所以 Host 取锁后必须重新校验元数据与 schema。预检只是快速失败的快路径。
- 不依赖 PID 文件或副锁文件；没有额外的状态文件需要清理。

## 创建与版本校验

文件不存在或大小为 0 时，Host 在单个事务中初始化 schema 1：创建 `meta` 表，写入应用标识与 schema 号，并设置 `PRAGMA application_id = 1836016741`（十六进制 `0x6d6f7465`，即 ASCII `mote`）与 `PRAGMA user_version = 1`。

`meta` 表是 `WITHOUT ROWID` 的 `(key TEXT PRIMARY KEY, value TEXT NOT NULL)`，当前包含：

| key | 示例 | 含义 |
|---|---|---|
| `app_id` | `mote` | 应用标识，必须与 `PRAGMA application_id` 对应 |
| `schema_version` | `1` | 必须等于 `PRAGMA user_version` |
| `created_at` | `2026-12-24T00:24:41Z` | 创建时间（UTC RFC 3339） |

已存在、非空文件的检查顺序与错误码：

| 情况 | 错误码 |
|---|---|
| 文件头不是 `SQLite format 3\0` 或打不开为 SQLite | `DB_NOT_SQLITE` |
| 是合法 SQLite 但 `application_id` 不是 mote | `DB_NOT_MOTE` |
| `meta.app_id`、`meta.schema_version` 缺失/不是数字/与 PRAGMA 不一致 | `DB_METADATA_MISMATCH` |
| `user_version` 大于二进制支持的 schema（`SchemaVersion`） | `DB_SCHEMA_TOO_NEW` |
| `user_version` 低于仍可迁移的最老 schema（`MinSchemaVersion`） | `DB_SCHEMA_TOO_OLD` |
| 无法读取或取独占（被另一实例占用） | `DB_LOCKED` / `DB_PERMISSION` |
| 文件损坏 | `DB_CORRUPT` |

应用版本（`mote <version>`）和 SQLite schema 版本互相独立：可读版本不同**不**构成启动失败；只有 schema 元数据决定能否打开。只有 Host 会创建数据库或迁移；当前 `SchemaVersion = MinSchemaVersion = 1`，尚无旧 schema 迁移链。

## 写入与文件形态

- 当前使用 SQLite 默认的回滚日志模式（未启用 WAL）；正常关闭后只有一个数据库文件，无 `-wal`/`-shm` 常驻文件。
- 只有 Host 写数据库。当前只在初始化时写入 schema 1；预检不写、读路径不加写锁。
- `synchronous=NORMAL`、`foreign_keys=ON`、`busy_timeout=0`。Host 内部只有一个数据库连接（`MaxOpenConns=1`），数据库访问天然串行。

## 删除全部数据

停止实例（Ctrl+C，或让最后一个 Client 正常退出）后，删除该 cwd 下的 `mote.db` 即可清空全部数据；当前不会生成其他数据文件。不要在一个正在运行的实例上直接删除数据库文件：Windows 上会因仍被打开而失败，其他平台可能让运行中的 Host 继续写已删除的 inode。

## 安全边界（刻意选择）

所有数据（包括将来接入的 Key）按设计以明文保存在数据库文件中，不做静态加密。请依靠文件系统和用户账户权限保护数据库；不要提交数据库、不要把它放进共享目录。临时 Host 令牌不写入数据库。