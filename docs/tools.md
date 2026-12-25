# 工具：文件、搜索、shell 日志、记忆与子代理

Workspace 沙盒有三种状态：`workspace`（显式有效 `--workspace DIR` 或用户同意建立，规范化为绝对且解析 symlink 的目录）、`pending`（未设置/无效且未持久同意，第一次文件/shell/搜索工具调用前先询问）、`none`（用户拒绝后进入 **no-sandbox 模式**：无边界、无路径审批）。父 Agent 的 registry 注册 **26 个工具**：14 个普通工具（含 `title`）+ 7 个 elevated 提权工具 + 5 个任务控制工具（下表）——

| 工具 | 必需参数 | 可选参数 | 行为 |
|---|---|---|---|
| `list_dir` | `description` | `path`（相对 root，缺省 `.`） | 按名称排序列出目录条目；目录名带 `/` |
| `read_file` | `description`、`path` | `offset`、`limit`（1-based 行号分片） | 无分片时原样返回全文（超过 1 MiB 报错）；给 `offset`/`limit` 时返回带元数据头的原始行分片，见下文 |
| `write_file` | `description`、`path`、`content` | `append`（bool，缺省 false） | 缺省覆盖；`append:true` 原子追加（可多次调用拼大文件）；父目录自动创建；保留权限位 |
| `edit_file` | `description`、`path`、`old_text`、`new_text` | `replace_all`（默认 false） | 精确字面替换；0 次报错；多次且未设 `replace_all` 报错且不修改；原子写回 |
| `glob` | `description`、`pattern` | `path`、`limit`（默认 200，最大 2000） | 按文件名 glob 查找，返回排序的 Workspace 相对路径；见下文 |
| `grep` | `description`、`pattern`（Go RE2） | `path`、`include`、`limit`（默认 100，最大 1000）、`case_sensitive`（默认 true） | 搜内容，返回 `path:line:col: 摘要`；跳过二进制/超大文件/超长行；见下文 |
| `shell` | `description`、`command` | `cwd`、`timeout_seconds`（1..300，缺省 30）、`encoding`（缺省 `utf-8`） | 在 Workspace 运行命令（Windows 用 Windows PowerShell 5.1，Unix 用 `/bin/sh -c`）；stdout/stderr 分开捕获，按 `encoding` 解码为 UTF-8 后自动存入 SQLite `shell_logs`；输出预览有界，可用 `read_shell_log` 分页读完整日志 |
| `read_shell_log` | `description`、`id` | `stream`（`stdout`/`stderr`/`both`，默认 `both`）、`offset`（0-based 字节）、`limit`（1..65536，默认 16384，每流） | 按 `shell_log_id` 查询 SQLite 中保存的完整 stdout/stderr；返回元数据 + 分页文本 |
| `memory_write` | `description`、`content` | `tags`（字符串数组，或逗号分隔字符串） | 写入持久记忆到同一个 `mote.db`，返回 `memory_id` |
| `memory_search` | `description`、`query` | `limit`（默认 10，最大 50） | 参数化 LIKE 关键词搜索；返回 id、tags、更新时间与有界摘要 |
| `memory_read` | `description`、`id` | — | 返回一条记忆的完整内容、tags 与时间 |
| `memory_list` | `description` | `limit`（默认 20，最大 50） | 按最新在前列出 id、tags、时间与摘要 |
| `subagent` | `description`、`prompt` | `name` | 委派独立子 session 同步执行；见 [subagent.md](subagent.md) |
| `title` | `description`、`title` | — | 修改当前会话标题（仅当前 Host 绑定的 session；见下文） |
| `async_run` | `description`、`tool`、`arguments` | — | 把任一正常工具作为后台任务提交，立刻返回 `task_id`；不能以任务控制工具为 target；见 [tasks.md](tasks.md) |
| `wait_task` | `description`、`task_id` | `timeout_seconds`（1..600，默认 30） | 阻塞等待后台任务完成并返回目标结果/错误；超时返回仍 running；见 [tasks.md](tasks.md) |
| `task_status` | `description`、`task_id` | — | 非阻塞任务状态与有界摘要 |
| `task_list` | `description` | `session_id`、`limit`（默认 20，最大 100） | 列出 Host 内存中保留的任务（最新在前） |
| `cancel_task` | `description`、`task_id` | — | 取消 queued/running 任务；终态为 no-op |

### title：修改当前会话标题

`title` 是父 Agent registry 的 26 个工具之一（普通工具，不需要沙盒审批；不新增 schema 或 `session_log` 事件类型）。schema `additionalProperties:false`，`required` 为 `description`、`title`：

| 参数 | 必填 | 规则 |
|---|---|---|
| `description` | 是 | 沿用统一规则：trim 后非空、单行无控制字符、最多 500 字符 |
| `title` | 是 | 字符串；先拒绝任何 Unicode 控制字符（含首尾换行/制表），再 `TrimSpace` 后非空、按 rune 计最多 120 字符 |

- 先对原始输入逐个 rune 检查：换行 `\n`、回车 `\r`、制表符 `\t`、NUL 等任何 Unicode 控制字符都**严格拒绝**（包括标题首尾的换行/制表，不做折叠或规范化）。通过后再 `TrimSpace` 去掉首尾普通空白（含 Unicode 空白），要求非空；`title` 恰好 120 个 rune 可以接受，121 个拒绝。
- 明确英文校验错误（均作为普通工具 error，由 Agent 变成带 `Purpose:` 的 `is_error` tool 结果，数据库不变）：缺省/`null` → `title is required and must be a non-empty string`；JSON 非字符串 → `title must be a string`；trim 后为空 → `title must not be empty`；控制字符 → `title must be a single line without control characters`；超长 → `title must be at most 120 characters`；顶层参数不是对象 → `invalid arguments: ...`。`description` 校验先于标题。
- **只能改当前会话**：Host 在 `buildAgent` 里用 `title.New(a.store, sessionID)` 把本回合的 session id 闭包绑定到工具，schema 没有 `session_id` 参数；模型即使传入同名额外字段也会被忽略，不能指定其他 session。子代理只注册四个普通文件工具，不暴露 `title`；其 `tool-guidance` 也不出现标题引导。
- 也支持 `async_run(tool:"title", arguments:{"description":"…","title":"…"})` 与 `wait_task`：任务使用的是发起回合 registry 中绑定该 session 的同一个工具；后台提交用 `context.WithoutCancel` 保留上下文值，并且闭包不依赖 HTTP 请求或回合是否仍存活，因此排队到原回合结束之后执行的标题任务仍只改**发起它的**会话。
- Store 层 `UpdateSessionTitle(ctx, id, title)`（`RenameSession` 保留为同一校验的兼容别名）重复执行相同的 trim / 非空 / 单行 / 120 rune 校验：空或非法返回 `BAD_REQUEST`，session 不存在返回 `NOT_FOUND`；成功同时更新 `sessions.title` 与 `sessions.updated_at`（UTC RFC3339Nano，沿用 `nowStamp`，与 `CreateSession` / `AppendLog` 一致）。
- 成功结果文本为 `Session title updated to: <规范化后的标题>`（Agent 在上方加 `Purpose:` 行）。`GET /api/v1/sessions` 与 Host `GET /api/ui/sessions` 直接读取 Store，新标题与更新后的排序立即生效；WebUI 在发送完成（流式 `done` 与非流式响应）后自动刷新侧栏，无需 reload，CLI `/sessions` 下次读取也会显示新标题。

### elevated 提权路线（无沙箱、审批后功能相同）

以下 7 个工具是普通工具的**显式提权对应物**：参数 schema（必填/可选字段、类型、`additionalProperties:false`、`description` 必填）与普通版一致，英文说明强调 approval/unsandboxed；成功后与普通版共用同一实现，结果格式、错误、原子写、分片读写、glob/grep 跳过与 limit、shell 的日志/预览/编码/超时/进程树终止/ctx 取消和环境清理完全相同，只是**没有 Workspace 边界，也不跑 shell 静态扫描**。

| elevated 工具 | 对应普通工具 | 行为 |
|---|---|---|
| `list_dir_elevated` | `list_dir` | 批准后无边界列任意目录 |
| `read_file_elevated` | `read_file` | 批准后无边界读取任意文件（原文/分片参数与输出相同） |
| `write_file_elevated` | `write_file` | 批准后无边界覆盖/append 任意文件（原子写、权限位、父目录创建相同） |
| `edit_file_elevated` | `edit_file` | 批准后无边界精确替换任意文件 |
| `glob_elevated` | `glob` | 批准后以任意外部起点做文件名搜索，输出相对 Workspace 的路径 |
| `grep_elevated` | `grep` | 批准后以任意外部起点搜内容，跳过/限制规则相同 |
| `shell_elevated` | `shell` | 批准后无边界、任意 cwd、任意命令运行，不跑外部扫描；输出/日志/编码/超时/取消与 `shell` 相同，结果多一行 `elevated: true` |

**子代理**的 registry 仍然只有四个普通文件工具（`list_dir`、`read_file`、`write_file`、`edit_file`，自动带有新的分片参数），**不提供任何 elevated 工具**，也不含 `shell`、`glob`/`grep`、`read_shell_log`、`memory_*`、`subagent` 与 `title`；因此子代理被 Workspace 沙盒限制（越界只会得到 sandbox denied，无法提权），也不能修改任何会话标题。父 Agent 的完整工具集在 `internal/host/api.go` 的 `buildAgent` 组装；搜索在 `internal/tools/search`，记忆在 `internal/tools/memory`，`read_shell_log` 在 `internal/tools/shell/logtool.go`，`title` 在 `internal/tools/title`。

所有工具的名字、英文描述与 JSON Schema 都由 `Definition()` 暴露给模型；所有 schema 都是 `additionalProperties:false`。参数 JSON 的字段名与上表一致（`old_text`、`new_text`、`replace_all`、`case_sensitive`、`timeout_seconds`、`encoding` 等为 snake_case）。

工具使用规则（`description` 必填、workspace 普通沙盒/直接拒绝 vs `*_elevated` 审批后无沙箱、`async_run`/`wait_task`、`read_shell_log`、`subagent`、`title` 等）现在由每次请求的上下文注入 `tool-guidance` 提供，并只描述本次真正提供的工具（父 Agent 提供 `title` 时会提示在会话主题清楚后设置简洁、有辨识度的标题；子代理仅四个普通文件工具时不会看到 `async_run`/memory、`title` 或 elevated 提示，只看到普通工具的 sandbox denied 规则）；记忆工具的使用提示在 `memory-guidance`。`defaultSystemPrompt` 只保留角色/工作方式，自定义 `system_prompt` 也原样使用。注入的契约、优先级与安全边界见 [context-injection.md](context-injection.md)。

## 必填操作描述（`description`）

每个工具调用都必须带非空的 `description` 字符串，用来说明**这次调用要做什么/为什么需要它**（用户规则 R-005）。所有 26 个工具（含 7 个 elevated 与 `title`）的 schema 都把 `description` 列入 `required`，并在 `Execute` 的任何副作用之前用 `internal/tool.RequireDescription` 校验：`strings.TrimSpace` 后非空；不得含任何 Unicode 控制字符（换行、制表符、NUL 等）；按 rune 计最多 500 字符。失败返回英文错误（`description is required` / `description must be a single line without control characters` / `description must be at most 500 characters`）。

Agent 对带有效 `description` 的工具调用，在模型可见的工具结果前加一行 `Purpose: <description>`（成功和工具执行错误都带；description 无效/缺失时只有 error）。该行进入下一轮模型历史与 append-only 会话日志的 `tool/result.content`。UI 折叠摘要直接展示该描述。

## Workspace 边界与审批（阶段 15 两条路线）

> **阶段 29–37 提示**：普通 workspace 工具写/删除越界由 OS 原语强制（Windows 为 WRITE_RESTRICTED 受限令牌 + Low integrity：只强制写/删除；Linux 为 Landlock：读写白名单），本节的路径/扫描规则仅作更早诊断；OS 原语不可用时默认 fail-closed 并返回 `sandbox unavailable`（详见 [workspace-approval.md](workspace-approval.md) 阶段 29–37）。
>
> **阶段 12B 基础**：`--workspace` 缺省/无效进入 `pending`；首次工作区工具调用通过 approval 协议询问是否建立沙盒（`Tool:"workspace"`, `Action:"sandbox"`）：批准→`workspace`（可创建候选目录），拒绝→`none`（no-sandbox）。`pending` 时工具自身 fail closed。**阶段 15 更新**：workspace 模式下普通工具越界不再审批放行，而是直接拒绝；需要访问外部时显式调用 `*_elevated` 工具，先审批再以无沙箱模式执行。详见 [workspace-approval.md](workspace-approval.md)。

- 文件、搜索与 shell 工具都接受相对路径和绝对路径；用 `internal/workspace.Resolve` 解析（最长已存在前缀 `EvalSymlinks`，缺失尾部拼回）。**普通工具的目标在 Workspace 内**（包括绝对路径、`../root/inside` 回绕、指向内部的 symlink）→ 直接执行、不询问。
- **普通工具的目标在 Workspace 外**（含 symlink 指向外面、shell cwd 越界或静态扫描命中）→ **不调用 `approval.Ask`**，直接返回 Go error（Agent 标记 `is_error=true`），形如 `sandbox denied: ... outside workspace ...; use read_file_elevated ...`；不读/写外部文件、不启动 shell。错误包含对应 elevated 工具名，模型据此改走提权路线。
- **elevated 工具**在 workspace 模式下每次调用先 `approval.Ask`：`Tool` 为 `read_file_elevated` / `write_file_elevated` / `edit_file_elevated` / `list_dir_elevated` / `glob_elevated` / `grep_elevated` / `shell_elevated`，`Action` 为 `elevated_read` / `elevated_write` / `elevated_edit` / `elevated_list` / `elevated_search` / `elevated_shell`，`Target` 为解析后的绝对路径（shell 是完整命令），`Description` 是必填描述，`Reason` 以 “Elevation requested … unsandboxed … outside the workspace” 说明请求提权，`Workspace` 是根。**即使目标在 Workspace 内，elevated 也会先问**（选择 elevated 本身就是提权请求）。批准后**重新解析并比对目标**（审批期间目标改变会拒绝）再执行共享的无边界实现；拒绝/取消/无 approver 则不执行并返回明确错误（`ErrDenied`/`ErrUnavailable`/ctx error）。`shell_elevated` 不跑外部扫描。
- `glob` / `grep` 的普通版 `path` 起点在 Workspace 外时直接 sandbox denied；`glob_elevated`/`grep_elevated` 审批后可搜索外部起点（`Action:"elevated_search"`）。搜索遍历过程中**不跟随任何 symlink**（文件或目录），因此 include/path 都不能借 symlink 逃出普通搜索起点；elevated 批准后的外部起点本身会被遍历。
- `write_file` / `edit_file`（及其 elevated 版）不允许把 Workspace 根目录本身作为目标。写入使用同目录临时文件 + rename，并保留既有权限位；新文件 0644；`write_file_elevated` 与普通版共享原子追加和 `writeMu` 串行化。
- **`pending` 下的 elevated**：先走现有沙盒 consent（批准→进入 workspace，然后同一调用**仍需第二次** elevated 审批；拒绝→进入 none，同一调用直接无沙箱执行、无需第二次审批）；无 approver/ctx 取消在 consent 阶段即失败关闭。
- **`none` 模式**：普通与 elevated 工具都无边界、无路径审批、无 shell 静态扫描；elevated 直接执行不调用 `approval.Ask`。
- **OS 强制边界（阶段 29–37，默认 fail-closed）**：路径解析与 shell 静态扫描只作为早诊断，不是安全边界。workspace 模式下普通文件/搜索工具经 `internal/host/os_sandbox.go` 的 `osSandboxTool` 走 OS 沙箱 helper。**Windows（阶段 37 新后端）**：`WRITE_RESTRICTED` 受限令牌 + 每 Workspace 写能力 SID + Low integrity token 与 Workspace Low no-write-up 标签；helper 与 shell 以受限 token 启动，只强制写/删除，**不强制读**——Workspace 外读仍靠路径检查，混淆 shell 的越界读在 Windows 上不受 OS 阻止；不修改祖先/卷根 ACL。**Linux**：Landlock 文件系统读写白名单，helper 自限后执行同一 files/search 实现，普通 shell 经 helper `syscall.Exec`（读写都被 OS 限制）。若 OS 原语不可用（嵌套受限环境/旧内核/无 logon SID/ACL 权限不足），普通工具返回 `sandbox unavailable: OS-level workspace isolation ... Ordinary workspace tools fail closed and will NOT fall back to path checks ... call <tool>_elevated ... no-sandbox`，**不静默退回路径检查**；用户显式选择 no-sandbox 或 elevated 审批后才可无边界。被批准的 `shell_elevated` 有意绕过一切边界与扫描。详见 [workspace-approval.md](workspace-approval.md) 阶段 29–37。

## read_file：无分片与行分片

参数：`path`（必填）；`offset`（可选，**1-based 行号**）；`limit`（可选，行数 1..1000）。**两个都不给时保持旧行为**：返回全文原样字节（不加行号、不转换 CRLF），超过 `MaxReadSize = 1 MiB` 报错并提示改用 `offset`/`limit` 分片。给任意一个即进入**分片模式**：`offset` 缺省 1，`limit` 缺省 `DefaultReadChunkLines = 200`。

分片模式的输出是**两行头部 + 原始文本**：

```text
[read_file chunk] path="notes.txt" offset=3 limit=2 lines=3-4 total_lines=10 bytes=12 next_offset=5 byte_limit_hit=false
---
line3
line4
```

- `---\n` 分隔行之后的全部字节就是所选行的**原始内容**（包含原本的 `\n` / `\r\n` 行尾，最后一行无换行时不补换行）。没有行号或其它装饰。
- 头部字段：`offset`、`limit`、实际返回的 `lines=<first>-<last>`（空文件是 `0-0`）、`total_lines`、`bytes`、`next_offset`（数字，或 `none` 表示到文件尾）、`byte_limit_hit`。
- 行按 `\n` 切分：以 `\n` 结尾的最后一行不会额外产生空行；末尾没有换行符的剩余文本算最后一行；空文件 `total_lines=0`。`offset=1` 读空文件返回空块（`lines=0-0`）；**`offset` 超过总行数是明确错误**（`offset N is beyond the end of "file" (M lines)`），`offset<1` 报错。
- 每个分片原始字节上限 `MaxReadChunkBytes = 1 MiB`：若下一行会超过上限（且当前分片已至少有一行），提前结束分片并置 `byte_limit_hit=true`、把该行行号写入 `next_offset`。单行本身超过 1 MiB 时无法用 `read_file` 返回，报错说明行号与字节数。
- 大文件（>1 MiB）用 `offset`/`limit` 可读；按 `next_offset` 翻页直到 `none`。读取是流式的（不会整文件进内存），并且仍只读一次文件内容，不修改文件。
- **与 `edit_file` 的兼容**：`edit_file` 的 `old_text` 是原始文件字面量，因此从分片结果复制 `old_text` 时**只取 `---` 分隔行之后的原始文本，不要把 `[read_file chunk] ...` 头部或 `---` 行算进去**。分片没有加任何前缀/行号，所以分隔行后的 raw 文本可直接用于 `old_text`。无分片读取的返回值本身就是 raw 全文。

## write_file：覆盖与 append 分片

- 无 `append` 或 `append:false`：旧行为，用 `content` 原子覆盖目标（缺省新建，权限 0644；已有文件保留权限位）。
- `append:true`：把 `content` 原子追加到已有文件末尾（不存在则新建 0644，已有则保留权限位）；缺失父目录会创建。成功文本：`Appended N bytes to "path" (total M bytes).`。可以多次调用把大内容分片拼起来（也允许 `content:""` 的空追加）。
- 实现：同目录临时文件 ← 复制现有内容 → 写入追加内容 → `Sync` → rename 覆盖；读改写整段由 `Toolkit.writeMu` 串行化，`write_file`（覆盖/追加）与 `edit_file` 都持有该锁。因此同一 Host 进程内并发调用不会出现丢失分片或半写结构；数据库独占锁保证正常只有一个 Host 写同一数据库。
- 追加与覆盖都沿用相同的 `resolveAccess` 审批与审批后重新解析校验；`write_file` 仍不能把 Workspace 根目录当文件目标。

## glob：按文件名搜索

参数（`additionalProperties:false`）：`description`（必填）、`pattern`（必填）、`path`（可选起点，缺省 `.`）、`limit`（可选，默认 200，范围 1..2000）。

- `pattern` 支持 `*`（单段内任意字符）、`?`（单段一个字符）、`[abc]` 字符类、`**`（跨任意多级目录，如 `**/*.go`、`internal/**/*.go`）。**不含 `/` 的模式匹配任意深度的 basename**（`*.go` 等价于递归找所有 `.go`）。匹配区分大小写，路径使用 `/`。
- 有 `/` 的模式相对于搜索起点 `path` 匹配。`path` 可以是目录或单个常规文件。
- 结果：文件（不列目录）的 **Workspace 相对路径**（`/` 分隔）按字典序排序，每行一个。首行给出匹配数/是否截断；示例：
  ```text
  3 match(es) for pattern "**/*.go" under ".".
  internal/a.go
  internal/b.go
  main.go
  ```
  到达 `limit` 时只返回前 `limit` 条并写 `truncated=true` 与 `[truncated: showing first N of M match(es); ...]`；扫描到 `MaxScanFiles = 200000` 个文件仍未结束时写 `[truncated: stopped scanning after 200000 files]`。无匹配明确返回 `No files match pattern "..." under "...".`
- 遍历跳过目录名 `.git`、`.hg`、`.svn`、`node_modules`（除非该目录就是显式 `path` 起点）；不跟随 symlink，跳过不可读条目并注明数量。
- 普通 `glob` 的外部 `path` **直接返回 sandbox denied**（不调用审批，错误提示用 `glob_elevated`）；`glob_elevated` 在 workspace 模式下先 `approval.Ask`（`Action:"elevated_search"`），批准后无边界搜索；无 approver 返回 `approval.ErrUnavailable`，拒绝返回 `ErrDenied`。

## grep：按内容搜索

参数（`additionalProperties:false`）：`description`（必填）、`pattern`（必填，Go `regexp`/RE2 正则；不支持 lookaround/反向引用）、`path`（可选起点，缺省 `.`）、`include`（可选，相对 `path` 的 glob，同 glob 语法；无 `/` 匹配 basename，如 `*.go`）、`limit`（可选，默认 100，范围 1..1000）、`case_sensitive`（可选布尔，默认 true；false 时编译为 `(?i)...`）。

- 结果每行 `path:line:col: 摘要`：`path` 是 Workspace 相对路径，`line` 是 1-based 行号，`col` 是该行第一个匹配起点的 **1-based 字节列**；每行只报告第一个匹配。按路径（字典序）再按行号排序。无匹配明确返回 `No matches ...`。
- 首行形如 `grep "needle" under "." (include="*.go", case_sensitive=true): 2 match(es), truncated=false`。到达 `limit` 后写 `truncated=true` 并附 `[truncated: reached limit N; more matches may exist ...]`。
- `include` 在打开任何文件前过滤候选相对路径，不会越出搜索起点（保证不越界读取）；以 `/` 开头的非法 include 会报错。无效正则返回 `invalid regular expression "..." : ...`。
- **跳过**：`.git`/`.hg`/`.svn`/`node_modules` 目录、所有 symlink、前 8000 字节含 NUL 的二进制文件、大于 `2 MiB` 的文件、长度超过 `64 KiB` 的行（按处理后的行字节计）。这些都只在尾部 `[note: ...]` 中给出计数，不会报错中断。
- 匹配行的摘要最多约 `400 字节`（长行围绕匹配位置开窗，前后用 `…` 标示）；完整行不一定全部返回。
- 普通 `grep` 的 `path` 越界直接 sandbox denied（提示用 `grep_elevated`）；`grep_elevated` 在 workspace 模式下先审批（`Action:"elevated_search"`）再以无边界实现搜索。`path` 为单个文件时只搜该文件。
- 目录遍历使用与 `glob` 同一个 walker：最多扫描 `MaxScanFiles` 个文件并在结果中标注截断/不可读条目。

## shell / shell_elevated：执行与自动保存日志

参数（`additionalProperties:false`，英文参数说明；两者参数一致）：`description`（必填）、`command`（必填、非空、无 NUL）、`cwd`（可选，相对 Workspace 或绝对路径；必须是已存在目录）、`timeout_seconds`（可选整数 1..300，缺省 30）、`encoding`（可选字符串，缺省 `utf-8`；支持的别名与语义见下文「Windows PowerShell 后端、encoding 与 timeout_seconds」）。

- **普通 `shell`（workspace 模式）**：cwd 必须在 Workspace 内且静态扫描无 finding，否则 **直接 sandbox denied、不启动进程**，错误提示改用 `shell_elevated`。Workspace 内正常命令无审批。
- **`shell_elevated`（提权无沙箱）**：workspace 模式下每次调用先 `approval.Ask`（`Tool:"shell_elevated"`, `Action:"elevated_shell"`, `Target`=完整命令，`Reason` 以 “Elevation requested … unsandboxed …” 说明）；批准后可以任意 cwd、任意命令、不跑外部扫描，但复用完全相同的捕获/预览/编码/日志/超时/进程树终止/ctx 取消/`MOTE_*` 清理实现。结果多一行 `encoding: <规范名>`，并在 `timed_out` 后多一行 `elevated: true`（普通 shell 无 elevated 行）。`shell_logs` 表结构未变，`read_shell_log` 不单列 elevated 标记（结果中的 `elevated: true` 与 `shell_log_id` 可关联）。`none` 模式下 `shell_elevated` 直接执行、不审批；`pending` 下先同意沙盒（批准→workspace 后仍需 elevated 审批；拒绝→none 后直接执行）。

- Windows：Windows PowerShell 5.1（系统自带 `powershell.exe`）实际 argv 为 `powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand <base64 UTF-16LE wrapper>`；wrapper 内把用户命令按 base64 UTF-8 解码后得到 PowerShell 脚本执行（引号、换行、Unicode 不经过 Windows 命令行解析），并先在用户脚本前设置所选编码。Unix：`/bin/sh -c <command>`，行为不变。stdin 为 null。子进程环境经 `childenv.Sanitized` 删除**所有 `MOTE_*`**（含 `MOTE_HOST_TOKEN`），PATH 等保留。
- 超时/ctx 取消杀整个进程树：Unix 进程组 SIGKILL，Windows Job Object（`KILL_ON_JOB_CLOSE` + `TerminateJobObject`）。
- **捕获与预览是两层上限**：每流硬捕获上限 `DefaultMaxCaptureBytes = 4 MiB`（`Tool.maxOutputBytes` 测试可覆盖），**捕获到的全部原始字节**（两个流分开，按 `encoding` 解码成 UTF-8 后）保存到 `shell_logs`；返回给模型的预览每流默认 `DefaultPreviewBytes = 64 KiB`（按解码后的 UTF-8 字节计，截断时回退到 rune 边界）。超过原始字节捕获上限时终止命令、置 `truncated=true` 并保存已捕获的 4 MiB 原始字节解码后的文本（因此日志本身可能不完整，文档与 `read_shell_log` 都以 `truncated` 明确标注）。预览被截断不影响完整捕获落库。
- **每次实际启动的 shell 执行都会自动保存日志**：成功、非零退出、超时、输出截断，以及调用方 `ctx` 取消（取消时仍先用脱离取消的 5 秒上下文保存已捕获的 stdout/stderr，然后把 `ctx.Err()` 返回给 Agent）。参数错误、审批拒绝/取消、进程无法启动不会产生日志。Host 通过 `shell.NewWithAccess(workspaceAccessor{a: a}, a.store)` 注入动态沙盒状态与 `*store.Store`，并用 `shellTool.Elevated()` 注册共享同一 access/log sink 的 `shell_elevated`；独立单测用的 `shell.New(root)` 不持久化（保持旧输出形状，无 `shell_log_id` 行）。`shell_elevated` 的结果与普通 shell 相同（同样带 `encoding` 行），只在 `timed_out` 后多 `elevated: true`。
- 正常结果文本（未超时/未截断捕获时）：

  ```text
  exit_code: 0
  duration_ms: 12
  timed_out: false
  encoding: utf-8
  shell_log_id: 7
  shell_log_view: use read_shell_log(id=7, stream="stdout"|"stderr"|"both", offset=0, limit=16384) to page the stored streams (captured bytes: stdout=6, stderr=0)
  stdout:
  hello
  stderr:
  (empty)
  ```

  结果保留 `exit_code` / `duration_ms` / `timed_out` / `encoding` / `stdout:` / `stderr:` 字段；`encoding` 行是本次 stdout/stderr 解码使用的规范编码名（缺省 `encoding: utf-8`）。超时是正常结果（`timed_out: true`、`exit_code: -1`）；输出超过捕获上限是正常结果（`timed_out: false`、`exit_code: -1`、`note: ...`）；非零退出也是正常结果。只有启动失败、参数错误、普通 shell 的 `sandbox denied`、elevated 审批拒绝/取消/不可用才返回 Go error。
- 预览截断标记：`[stdout preview truncated: showing first 65536 of 123456 captured bytes; use read_shell_log(id=7, stream="stdout", offset=65536) to read more]`；捕获上限标记：`[stdout truncated at 4194304 bytes: per-stream capture limit reached]`。预览提示里的字节数是解码后的 UTF-8 字节数，捕获上限仍按原始字节计。
- 保存失败（磁盘/DB 错误）不会吞掉命令输出：结果改带 `shell_log_id: unavailable` 与 `shell_log_error: ...`，命令输出仍正常返回；此时不会有可查询的日志。
- 日志的 `created_at` 是 UTC RFC3339Nano；`duration_ms` 是命令实际耗时。`task_id` 列可空保留；阶段 12B 的任务池是纯内存的，不写 `shell_logs.task_id`（后台 shell 仍通过返回的 `shell_log_id` + `read_shell_log` 查看输出）。
- 普通 `shell` 的静态外部路径扫描在 workspace 模式命中时直接 `sandbox denied`（不审批、不启动进程），错误提示改用 `shell_elevated`；`shell_elevated` 在 workspace 模式下每次审批后完全无沙箱、不运行扫描。`none` 模式下两者都直接执行。扫描是启发式，不是沙箱；详见 [workspace-approval.md](workspace-approval.md)。
- SQLite 中可直接查完整日志：`SELECT id, command, cwd, exit_code, timed_out, truncated, length(stdout), length(stderr), CAST(stdout AS TEXT) FROM shell_logs ORDER BY id DESC;`；`stdout`/`stderr` 为按 `encoding` 解码后的 UTF-8 文本字节（BLOB）；完整 schema 见 [database.md](database.md)（该文旧句「原始字节」现应理解为解码后的 UTF-8 字节）。

### Windows PowerShell 后端、encoding 与 timeout_seconds

- **Windows 执行后端**（Windows PowerShell 5.1，系统自带 `powershell.exe`；不是 PowerShell 7 `pwsh`）：实际 argv 为 `powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand <base64 UTF-16LE wrapper>`。wrapper 是 ASCII PowerShell 脚本，经 `-EncodedCommand`（UTF-16LE base64）传入；用户命令先按 UTF-8 base64 嵌入 wrapper，再在 PowerShell 内解码成脚本文本执行——因此引号、换行、中文/任意 Unicode 不经过 Windows 命令行转义，也不会被 `-EncodedCommand` 的引号规则截断。总命令行受 CreateProcessW 32767 UTF-16 字符上限约束：包装后约为命令长度的 3.5 倍，超长命令在启动/审批之前返回清晰英文错误 `command is too long for the Windows PowerShell -EncodedCommand transport...`；请把长逻辑放进 Workspace 脚本文件再调用。stdin 为 null（`cmd.Stdin=nil`），非交互；wrapper 设置 `$ProgressPreference='SilentlyContinue'`、`$ErrorActionPreference='Continue'`。
- **退出码**：wrapper 先清空 `$global:LASTEXITCODE`；`exit N` 立即以 N 退出进程并保留已 AutoFlush 的输出；否则退出码取 `$LASTEXITCODE`（最后原生命令退出码，且不会被后续 cmdlet 覆盖）；没有原生命令时，若最后管道失败（`$?` 为 false，例如 cmdlet 报错）返回 1，否则 0。终止性错误（`throw`）与语法错误由 wrapper 捕获，向 stderr 写普通文本 `PowerShell error: ...` 并返回 1（不再输出 CLIXML 包装）；非终止 cmdlet 错误仍由 PowerShell 写 stderr，Windows PowerShell 重定向 stderr 时可能是 `#< CLIXML ...` 文本（`$ErrorActionPreference` 保持 Continue）。
- **PowerShell 语法**：Windows 上 `command` 是 PowerShell 脚本（`Write-Output`、`Get-Content`、`Get-ChildItem`、`Set-Location`，`;` 分隔语句；`cmd.exe` 的 `&`、`%VAR%`、`exit /b` 等语法不适用；PowerShell 5.1 不支持 `&&`/`||`，请用 `;` 或 `if ($?) {...}`）。Unix 仍是 `/bin/sh -c`。执行策略用 `-ExecutionPolicy Bypass`（仅当前进程生效）；命令以字符串 ScriptBlock 执行，不读取 profile（`-NoProfile`）、不进入交互式提示（`-NonInteractive`）。
- **进程树/超时**：`timeout_seconds` 仍是可选整数 1..300，默认 30，未改名、未改边界（也没有新增环境覆盖）。PowerShell 后端的超时/ctx 取消仍经 Windows Job Object（`KILL_ON_JOB_CLOSE` + `TerminateJobObject`）杀掉 `powershell.exe` 及嵌套子进程（测试用嵌套 `powershell.exe` 写 marker 验证 timeout 与 cancel 都杀整棵树）；超时正常返回 `timed_out: true`、`exit_code: -1` 与已捕获的部分输出（`encoding` 行的值仍是所选规范编码）。Unix 仍是新进程组 SIGKILL。
- **encoding（仅 stdout/stderr 的文本解码）**：可选 string，缺省 `utf-8`；定义「子进程写入 stdout/stderr 的字节按哪种编码解释」。Go 在所有平台把捕获的字节解码成 UTF-8 后再写 `shell_logs` 并生成 preview（UTF-8）；`encoding` 不作用于 stdin、不改变命令字符串，也不改变退出码。`shell_logs`/`read_shell_log` 存的因此总是 UTF-8（`truncated` 仍是原始字节捕获超限）。结果总带 `encoding: <规范名>` 一行（例如 `gbk`、`utf-16le`、`iso-8859-1`），缺省为 `encoding: utf-8`。大小写、`-`/`_`/空格不敏感；非法/不支持的名字在 cwd 解析、审批或进程启动之前返回清晰英文错误（`unsupported encoding "..."; supported encodings: ...`），`shell_elevated` 也不会先弹审批。
- **支持的编码与别名**（规范名 → 别名）：

  | 规范名 | 接受的大小写/别名 |
  |---|---|
  | `utf-8`（默认） | `utf8`、`utf_8`、`UTF-8` |
  | `utf-16le` | `utf16le`、`utf-16`、`utf16`、`unicode`、`ucs-2` |
  | `utf-16be` | `utf16be`、`ucs-2be` |
  | `utf-32le` | `utf32le`、`utf-32`、`ucs-4` |
  | `utf-32be` | `utf32be`、`ucs-4be` |
  | `us-ascii` | `ascii`、`cp20127` |
  | `iso-8859-1` | `latin1`、`latin`、`iso88591`、`cp28591` |
  | `iso-8859-2` / `iso-8859-15` | `latin2` / `latin9`、`cp28592` / `cp28605` |
  | `windows-1250`…`windows-1258` | `cp1250`…`cp1258`（含 `windows-1252`/`cp1252`） |
  | `koi8-r` | `koi8r`、`cp20866` |
  | `gbk` | `gb2312`、`cp936`、`936`（GB2312 是 GBK 超集） |
  | `gb18030` | `cp54936` |
  | `big5` | `cp950`、`950`、`ms950` |
  | `shift_jis` | `sjis`、`shiftjis`、`cp932`、`932`、`windows-31j` |
  | `euc-jp` | `eucjp`、`cp51932` |
  | `euc-kr` | `euckr`、`cp949`、`949`、`cp51949`（x/text 的 EUC-KR 即 CP949） |

  也接受 `UTF-8`/`Shift_JIS` 等大小写与下划线组合；未列名字返回错误并列出全部规范名。UTF-16/UTF-32 的 SetOut 写入不带 BOM；解码时若字节流以 BOM 开头，BOM 优先决定字节序（否则 UTF-16/UTF-32 默认小端）。非法/被截断的多字节序列用 U+FFFD 替换；预览截断按 UTF-8 rune 边界回退，不会切半个字符。默认 `utf-8` 在 Go 侧是恒等变换，Unix `/bin/sh` 输出逐字节不变。
- **Windows 包装脚本如何应用 encoding**：在执行用户脚本前，wrapper 创建对应 .NET `System.Text.Encoding`（UTF-8 用无 BOM 的 `UTF8Encoding($false)`；UTF-16BE/UTF-32 等用无 BOM 的 `UnicodeEncoding`/`UTF32Encoding`；GBK 用 `GetEncoding(936)` 等 code page），设置 `[Console]::OutputEncoding`、`$OutputEncoding`，并用 `[Console]::SetOut`/`SetError` 把 Console 输出换成同编码且 `AutoFlush=true` 的 `StreamWriter`。这样 `Write-Output`/cmdlet 输出与 `[Console]::Error.WriteLine` 在所有支持编码下都以所选编码写入被 Go 捕获的管道。
  - **本机实测的 PowerShell/native 差异（诚实限制）**：`[Console]::OutputEncoding = ...` 通过 `SetConsoleOutputCP` 只接受部分 code page。UTF-8、GBK/936、GB18030/54936、Big5/950、Shift_JIS/932、EUC-KR/949、windows-125x、ISO-8859-x、ASCII 等可设置，`cmd.exe /c echo ...` 这类按控制台输出代码页输出的原生命令会随所选编码输出并被正确解码；UTF-16BE、UTF-32LE/BE、EUC-JP 的 code page 会被 Windows 拒绝（wrapper 静默忽略该失败并继续用 StreamWriter，所以 **PowerShell cmdlet 输出仍正确**），但原生命令自行决定输出字节——它们不会因此变成 UTF-16/UTF-32/EUC-JP。UTF-16LE 下 `cmd.exe` 的原生 echo 在本机实测仍是 GBK/OEM 字节而非 UTF-16LE。因此：**使用 UTF-16/UTF-32/EUC-JP 等编码时，原生命令需自己以该编码输出（例如工具自带 `--encoding`），否则请用 `gbk`/`utf-8` 等控制台代码页。** Unix 下只做 Go 侧解码，`/bin/sh` 与其运行的程序须自行输出所选编码；默认 UTF-8 不受影响。
- **测试**：`internal/tools/shell/encoding_test.go` 覆盖别名/规范化、解码往返（含 BOM 优先级）、非法 encoding 不启动命令/不触发审批、`shell_logs` 存 UTF-8、preview 不切 rune；Windows 上实跑 PowerShell 输出 UTF-8/UTF-16LE/UTF-16BE/UTF-32LE/UTF-32BE/GBK/GB2312/GB18030/Big5/Shift_JIS/EUC-JP/EUC-KR/ISO-8859-1/Windows-1252/Windows-1251/ASCII 中英文与 stderr；`internal/tools/shell/powershell_test.go`（Windows）覆盖 argv/wrapper、多行/引号/Unicode 命令、退出码语义、`-EncodedCommand` 长度拒绝、`timeout_seconds` 与 ctx 取消杀嵌套 PowerShell 子树。`internal/contextinject` 的 `DefaultShell("windows")` 也同步为 PowerShell 描述。

### read_shell_log：按 id 分页读日志

参数（`additionalProperties:false`）：`description`（必填）、`id`（必填正整数，`shell_log_id`）、`stream`（`stdout` | `stderr` | `both`，缺省 `both`）、`offset`（可选整数 ≥0，**0-based 字节偏移**，缺省 0）、`limit`（可选整数 1..65536，**每个选中流**最多返回的字节数，缺省 `16384`）。

- `offset`/`limit` 对选中的流**各自独立**应用：`both` 时每流各取 `limit` 字节。`has_more` 表示选中流中是否还有未读字节；`next_stdout_offset` / `next_stderr_offset` 给出对应流下一页要用的 offset（没有则为 `none`）。`offset` 等于或超过流长度时返回 0 字节、`has_more: false`，并写 `(no bytes at offset ...; stdout is N bytes)`，不是错误。
- 返回：一段元数据头（`shell_log_id`、`command`、`cwd`、`exit_code`、`timed_out`、`truncated`、`duration_ms`、`created_at`、`stdout_bytes`、`stderr_bytes`、`stream`、`offset`、`limit`、`has_more`、next offsets）加空白行，然后 `stdout (offset X, N of M bytes):` / `stderr (...)` 及其对应文本（空流写 `(empty)`）。文本按字节切片，可能不是完整 UTF-8 rune。
- 大日志不会一次全部交给模型：默认页每流 16 KiB、最大 64 KiB（`both` 最多 128 KiB），需按 `has_more`/next offset 翻页。
- 不存在的 id 返回清晰错误 `shell log 999 not found`；`id` 缺失/<=0、`stream` 非法、`offset<0`、`limit` 越界都有明确报错；参数校验先于任何 DB 访问。

## 记忆工具（有限接口）

`memory_write` / `memory_search` / `memory_read` / `memory_list` 让模型把跨 session、跨重启的笔记写入**同一个 `mote.db`** 的 `memories` 表并用结构化参数读取；模型**不能执行任意 SQL**——没有任何接受 SQL 的参数，查询全部用参数绑定（`LIKE ... ESCAPE '!'`，对 `%`、`_`、`!` 做字面转义）。完整语义、限制、schema 与示例见 [memory.md](memory.md)。

## 后台任务工具

`async_run` / `wait_task` / `task_status` / `task_list` / `cancel_task` 的完整语义、schema、示例、并发/取消/审批约束与内存上限见 [tasks.md](tasks.md)。要点：所有非控制工具调用都经 Host TaskPool 提交为任务（普通调用隐式等待）；`async_run` 立刻返回 `task_id` 且后台任务在原 SendMessage 返回后继续运行；`wait_task` 返回目标的结果/错误（幂等），失败时是 `is_error` 工具错误；任务只在 Host 内存，重启/锁定即丢，关机取消全部；需要审批的后台任务须在原回合内用 `wait_task` 保持 gate 打开。`async_run` 的 targets 来自完整父工具列表，**包含全部 `*_elevated` 工具**（例如 `async_run(tool:"shell_elevated", arguments:{...})` 会按 elevated 审批规则走同一 gate，没有额外白名单）。

## 失败语义

- 文件不存在、是目录、参数缺少/类型错误、读文件超限、普通工具的路径越界（`sandbox denied: ... outside workspace ...`，含 symlink 逃逸/外部 cwd/静态扫描命中；错误给出对应 `*_elevated` 工具名）、elevated 审批拒绝/取消/不可用（`approval denied by user` / ctx error / `approval unavailable`）、`old_text` 匹配 0 次或多次（无 `replace_all`）、`description` 缺失/含控制字符/超长、无效正则/glob、`limit`/`offset` 越界、`shell log id` 不存在、`memory id` 不存在等都以 Go error 返回给 `Agent.executeTool`。
- Agent 会把这类错误转成 `tool` 消息的 `error: ...`（有有效 description 时前面带 `Purpose: ...`）交给模型，让模型有机会修正（例如先 `read_file` 再重试 `edit_file`，或调整 `read_file` 的 offset）。
- `read_file` 不自动转换行尾；在 Windows 上读到的 CRLF 文本需要按原文匹配。分片返回的原始行同样保留 CRLF。

## 示例

模型会发出类似调用（所有工具调用都必须带 `description`）：

```json
{"name":"edit_file","arguments":"{\"description\":\"Update greeting.txt to say hello to the user\",\"path\":\"greeting.txt\",\"old_text\":\"hello world\",\"new_text\":\"hello mote\"}"}
```

成功后的工具结果开头是：

```text
Purpose: Update greeting.txt to say hello to the user
Replaced 1 occurrence(s) in "greeting.txt".
```

普通工具越界被拒绝后改走提权路线的模型调用示例：

```json
{"name":"read_file","arguments":"{\"description\":\"Read the external release notes\",\"path\":\"../release-notes.txt\"}"}
```

```text
Purpose: Read the external release notes
error: sandbox denied: path "../release-notes.txt" resolves to ".../release-notes.txt", outside workspace ".../workspace"; ordinary file tools cannot access it. Use read_file_elevated to request user approval to run this operation unsandboxed.
```

模型随后调用提权工具（同样必须带 `description`）：

```json
{"name":"read_file_elevated","arguments":"{\"description\":\"Read the external release notes with user-approved elevated access\",\"path\":\"../release-notes.txt\"}"}
```

workspace 模式下这会先经过现有审批 UI/CLI（`tool=read_file_elevated`, `action=elevated_read`, `target=<解析后的绝对路径>`, `reason=Elevation requested ... unsandboxed ...`）；批准后才读取文件，拒绝/无 approver 不执行。`none` 模式下 elevated 直接执行不弹审批。

`internal/e2e` 的 `TestAgentEditsWorkspaceFileThroughCLI` 用真实二进制验证：CLI 配置 OpenAI 兼容端点 → 假 Provider 返回带 `description` 的 `edit_file` 工具调用 → Host 修改工作目录里的 `greeting.txt` → 第二轮 Provider 返回最终回答；会话日志保留 5 行事件（user / assistant / tool.call / tool.result / assistant），模型可见 `messages` 为 4 条，工具结果含 Purpose 行。`internal/host/tools_expansion_test.go` 用假 Provider 走真实 Host 回合，覆盖 `glob` → `grep` → `read_file` 分片 → `write_file` append → `shell` → `read_shell_log` → `memory_write`/`memory_search`/`memory_read`/`memory_list` 及跨 session 回忆。

旧的「没有 shell 工具 / 没有审批面板」说明已过时：普通工具的 Workspace 内直接执行、越界直接 `sandbox denied`，以及 `*_elevated` 工具的逐次提权审批（复用 Host API、WebUI 审批卡片、CLI 审批输入）见 [workspace-approval.md](workspace-approval.md)。自动上下文压缩的阈值、持久边界与已知限制见 [context-compaction.md](context-compaction.md)；数据库 schema 见 [database.md](database.md)。
