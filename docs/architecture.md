# 架构

## 角色

mote 只有一个可执行文件。`--role` 选择要加载的模块，默认 `starter`。

| 角色 | 职责 |
|---|---|
| Starter | 读参数、只读预检、生成令牌、拉起 Host 与 Client、监督并在结束时清理 |
| Host | 独占 SQLite 数据库；监听本机 HTTP；运行 Agent 循环、文件工具与 shell 工具；按 Workspace 边界发起用户审批；保存 append-only 会话日志 |
| CLI Client | 终端交互；配置、会话管理与自然语言对话 |
| WebUI Client | 内嵌页面的完整聊天客户端；会话、消息、工具活动与配置；同源 cookie 鉴权 |

一次运行中 Starter、Host 各一个；Client 可有零到多个。`mote --client cli,web` 会同时拉起两个内置 Client。

## 进程树与启动流程

```text
Starter (mote [flags])
  ├─ Host   (mote --role host --db <absolute path> [--workspace <dir>])
  └─ Client (mote --role client-cli | client-web)
```

1. Starter 解析参数并解析规范化数据库绝对路径。
2. Starter 做只读预检：不存在则允许新建；已存在则检查 SQLite 头、application_id、元数据与 schema 版本、是否能取得独占权。失败立即返回，不启动任何子进程。
3. Starter 生成 32 字节随机临时令牌（64 位十六进制）。
4. Starter 拉起 Host：传 `--role host`、`--db <path>`；顶层显式给了 `--workspace DIR` 时才传 `--workspace <绝对路径>`（未给不再自动注入 cwd，Host 进入 **pending 沙盒**，在首次工作区工具调用时征求用户同意）；令牌通过环境变量 `MOTE_HOST_TOKEN` 传入。
5. Host 打开并独占数据库（必要时把旧 schema 迁移到 v4），绑定 `127.0.0.1:0`，开始服务后在 stdout 打印一行就绪 JSON：

   ```json
   {"type":"ready","url":"http://127.0.0.1:PORT","pid":1234}
   ```

   此后 stdout 不再写业务内容；诊断走 stderr。
6. Starter 向该 URL 请求 `/version`，校验协议兼容性。
7. Starter 拉起每个选定的 Client，只传 `--role client-cli` 或 `--role client-web`，通过环境变量传 `MOTE_HOST_URL` 与 `MOTE_HOST_TOKEN`；CLI 的交互界面开关 `--cli-vim` 也经环境变量 `MOTE_CLI_VIM=1/0` 传递（见 `docs/cli.md`）。
8. 所有 Client 正常结束后，Starter 调用 `POST /api/v1/shutdown`，等 Host 优雅退出后关闭数据库；若 Client 失败或超时，Starter 终止剩余进程并返回结构化错误。

所有子进程继承 Starter 的 cwd。`--workspace DIR`（有效目录）直接建立 Workspace 沙盒；没有给或给的是无效路径时 Host 的 `sandbox_mode` 为 `pending`，候选路径是 cwd（或那个无效路径），首次文件/shell/搜索工具调用会通过现有 approval 协议询问是否创建 Workspace 沙盒：批准创建/规范化目录并启用 workspace 沙盒；拒绝则进入 **no-sandbox 模式**（`sandbox_mode: none`，普通与 elevated 文件/shell/搜索工具都不受 Workspace 边界约束、不再要求路径审批）。决定保存在 `settings.workspace.sandbox`，下次启动无显式 flag 时沿用（显式 `--workspace` 优先）。Host 在 `/api/v1/status` 的 `workspace` 与 `sandbox_mode`、CLI 启动摘要/`/status` 与 WebUI 状态条/警告条显示状态。Starter 创建子进程环境时会先删除继承的 `MOTE_*` 变量再写入本次实例的值，避免外部预置的旧令牌污染实例；shell 工具的子进程也使用 `childenv.Sanitized`，同样拿不到任何 `MOTE_*`/Host token。

### 就绪与退出

- Host 先启动 HTTP 监听循环再打印 ready 行；`/version` 同时充当就绪探针。
- 普通 Client 进程正常退出时不会影响兄弟 Client；全部 Client 都结束后 Starter 才关闭 Host。
- CLI 的 `/quit` / `/exit` 是全局退出命令：Client 会向 Host 发送 `POST /api/v1/shutdown`，Host 干净退出后 Starter 终止其余 Client 并以成功结束。
- Host 在仍有 Client 时以 0 退出（例如被客户端请求关闭）视为优雅关停，Starter 回收其他 Client 并返回成功；非零退出仍返回 `HOST_EXITED`。
- 任一 Client 以错误退出时，Starter 终止其余 Client、请求 Host 关停并返回 `CLIENT_FAILED`。
- 上下文被取消（终端 Ctrl+C / SIGINT）时，Starter 终止剩余 Client、请求 Host 关停并清理。
- Host 提前退出时 Starter 终止 Client 并返回 `HOST_EXITED`。
- `--client none` 时 Starter 只保持 Host 运行，直到上下文取消或 Host 退出。

## Agent 回路（Host 内）

Host 收到 `POST /api/v1/sessions/{id}/messages`（旧同步端点）或 `POST /api/v1/sessions/{id}/messages/stream`（SSE 流式端点）后，共用 `runTurn`：

1. 从 SQLite `settings` 的 `llm.providers` + `llm.active_provider_id` 读取 active 供应商 profile（`base_url`、`model`、`api_key`、`protocol`、`reasoning_effort`）；无 provider 且旧 `llm.*` 有配置时自动迁移为 `default`，legacy `llm.*` 保持 active 镜像；active 为空或 base_url/model 缺失时返回 `CONFIG_REQUIRED`。
2. 先注册本回合的 `activeTurn` 与审批 gate 并把 gate 放进回合 ctx，然后按配置用 `internal/llm/{openai,anthropic,gemini}` 创建 Provider（模型 `streaming` 默认 true 时使用 SSE 流式实现，false 或旧 `/messages` 端点强制非流式），注册 **26 个工具**：14 个普通工具（四个文件工具 + `shell` + `read_shell_log` + `glob` + `grep` + `memory_write` + `memory_search` + `memory_read` + `memory_list` + `subagent` + 仅绑定当前会话的 `title`）+ 7 个 elevated 工具（`list_dir_elevated` / `read_file_elevated` / `write_file_elevated` / `edit_file_elevated` / `glob_elevated` / `grep_elevated` / `shell_elevated`）+ 5 个任务控制工具（`async_run` / `wait_task` / `task_status` / `task_list` / `cancel_task`），并把 Host TaskPool 传给 `agent.Options.TaskPool`；读取当前模型的 per-model profile（`context_limit_tokens` / `compact_after_tokens` / `keep_recent_messages` / `send_reasoning` / `streaming`，默认 128000 / 上限 75% / 100 / false / true，未显式配置的 limit/threshold 可回退 `MOTE_CONTEXT_LIMIT_TOKENS` / `MOTE_COMPACT_AFTER_TOKENS`），再构造 `internal/agent.Agent`。同一次 `buildAgent` 也从 Host 启动时注册的 `contextRegistry` 构造一个共享的 `contextinject.Pipeline`（`agent.Options.ContextInjector`），交给父 Agent 和子代理使用；`contextPipeline` 绑定可注入时钟、动态沙盒环境、Host token/API key 脱敏与诊断观察钩子。
3. Agent 向 append-only `session_log` 追加 `user/message`，用 `ListModelMessagesWithReasoning` 加载可见投影（默认请求构造时仍按 `SendReasoning` 脱敏）。每次主 Provider 调用前检查上下文预算：达到阈值时先对旧前缀做无工具摘要，再将摘要作为 **User** 消息向主模型真实请求 `Got It` 确认，系统填入 User `Continue the task.`，并保存为含安全保留尾段的 Compaction 边界，然后继续工具循环。
4. 响应追加为 `assistant/message`（含 `content`、`reasoning`、`tool_calls`、`finish_reason`、`usage` 与该次 Provider 调用耗时 `duration_ms`；`usage.cache_hit_tokens` 记录缓存命中 token）。有工具调用时，为每个 call 追加 `tool/call`，执行（文件/搜索/日志/记忆工具、`shell`、`title` 或 `subagent`）后追加 `tool/result`，再把工具结果加入可见历史进入下一轮；未知工具、非法参数或工具错误会写回 `error: ...` 并标为 `is_error`。
5. 模型给出没有工具调用的回答后，返回最终文本、步数、工具调用次数、压缩次数、usage 与完整消息列表；其中 `messages` 是默认 reasoning-free 的模型可见投影（从最新压缩边界开始），`entries` 是完整 append-only 日志。`usage` 包括摘要与 ack 确认调用；`steps` 只计主任务 assistant 步数。

**上下文注入**：每个主循环步骤在预算检查前调用一次 `ContextInjector`（`internal/contextinject` 的 Pipeline）。它从已注册 Provider 收集 `agent-instructions`、`runtime-context`、`time-context`、`tool-guidance`、`memory-guidance`、`system-reminder`、`skill-catalog` 等块，清理/脱敏/排序/去重/裁剪后渲染为**一条** `<mote-context>` 包装的 system 消息，放在顶层系统提示之后、会话历史之前；没有块时省略。注入是 ephemeral 的：不写 `session_log`，不进入 `/messages`/`entries`/UI，不重复历史，也不进入摘要 transcript；但估算 token 计入上下文预算。压缩握手后的主请求仍是 `system prompt → 新注入 → User 摘要 → ack → Continue → kept tail`。Anthropic/Gemini adapter 把 system 消息提升为顶层 system 字段，OpenAI 兼容路径原样发送；三者都不影响 role 交替或工具配对。详见 [context-injection.md](context-injection.md)。

思维链始终存在 `assistant/message` 的日志数据里；默认不进入下一轮 Provider 请求。某模型的 `send_reasoning=true` 时才按协议回传（OpenAI `reasoning_content`；Anthropic 普通 assistant text block；Gemini `thought` part，见 [llm.md](llm.md)）。完整事件类型、审计查询和迁移细节见 [session-log.md](session-log.md)；压缩边界字段、握手、安全 tail、估算和失败语义见 [context-compaction.md](context-compaction.md)。

循环最多 16 步（Host 的 `defaultMaxSteps`）；`internal/agent` 自身默认 8 步。所有 Provider 调用与工具执行都传递 `context`，客户端断开时会取消。

**流式输出（阶段 14，默认开启）**：`internal/llm` 新增可选 `StreamingProvider.ChatStream` 与 `StreamEvent`（reasoning/text/tool 参数增量），OpenAI 兼容（`stream:true` + `stream_options.include_usage`，400 时无该字段重试；忽略 stream 的 JSON 响应也能降级）、Anthropic Messages（thinking/text/input_json_delta 与 message_start/message_delta usage）与 Gemini（`streamGenerateContent?alt=sse`，thought part → Reasoning、functionCall → ToolCalls、usageMetadata）全部实现；共享 SSE 读取器在 `internal/sse`。`agent.Options.Streaming`/`OnEvent` 与 `SendStream` 在原有工具循环上增发 `step_started/step_completed/reasoning_delta/text_delta/tool_call_started/tool_call_delta/tool_call_completed/tool_result/compaction` 事件；最终 `Response`/`Result`/日志与非流式一致，压缩摘要与 Got It ack 在 streaming 开启时也走 `ChatStream` 但静默（不向用户发摘要/内部推理 delta）。子代理继承设置但不向父流转发文本。Host 的 `POST /api/v1/sessions/{id}/messages/stream` 以 SSE 发 `wire.StreamEvent` 并以 `done`（完整 `wire.SendMessageResponse`）或 `error` 结束，与旧端点共用 `runTurn`（turnMu、activeTurn/gate、steer、审批、压缩、任务池、entries 收集）；旧端点永远同步 JSON 且强制非流式。WebUI 经同源代理 `/api/ui/sessions/{id}/messages/stream`（cookie、`X-Mote-Web:1`、同源校验、脱敏、断开取消）用 fetch ReadableStream 增量更新临时气泡并在 done 后按 entries 收敛；CLI TUI 以 live 区块显示增量、done 后清 live 再走原 markdown/折叠工具渲染，ANSI 行模式输出无 ESC 的增量文本。设置 `streaming` 与上下文设置同存 `llm.model_context_profiles`（per-model，默认 true，省略保留原值），WebUI 设置页有复选框与 12 语言文案，CLI 支持 `/config set streaming true|false`。详见 [streaming.md](streaming.md)。`defaultSystemPrompt` 现在只保留角色/工作方式；工具规则改由 `tool-guidance` 注入，自定义 `system_prompt` 原样使用、不再被追加 description 规则。

**统一任务池**（`internal/tasks`）：所有非控制工具调用都提交为任务（普通调用由 Agent 隐式等待并返回原 result/err，`async_run` 立即返回 task id、`wait_task` 取结果）。任务只在 Host 内存存活；有界并发（默认 8）/队列（64）/保留（256 条），取消/关机取消全部任务；后台任务保留创建时的 approval gate（原回合结束即 gate close，审批失败不绕过）。五个控制工具内联执行，`async_run` 拒绝把它们当 target。细节见 [tasks.md](tasks.md)。 每个工具调用必须带必填的 `description` 操作描述（非空、单行、最多 500 字符；英文参数说明，校验由 `internal/tool.RequireDescription` 统一提供）。Agent 会把有效描述以 `Purpose: <description>` 行放进工具结果（成功和工具错误都带），再进入会话日志与下一轮模型历史；UI 的折叠摘要直接展示该描述。详见 [tools.md](tools.md)。

### Workspace、审批、文件、搜索、shell 与记忆工具

**Workspace 沙盒状态**有三种：`pending`（未设置/无效 `--workspace` 且无持久决定，首次工作区工具调用前先征求同意）、`workspace`（显式有效 `--workspace` 或已同意建立）、`none`（用户拒绝建立沙盒：文件/shell/搜索工具不受边界约束、不做路径审批，CLI/WebUI 显著提示 **NO-SANDBOX**）。工具通过动态 `workspace.Accessor` 读取状态；pending 时工具自身也 fail closed。同意审批复用现有 `/approval` 协议（`Tool:"workspace"`, `Action:"sandbox"`, `Target` 为候选路径）。详见 [workspace-approval.md](workspace-approval.md)。 **阶段 15 两条路线**：Workspace 模式下，普通文件的 Workspace 内操作直接执行、不逐次审批；解析后的目标落在 Workspace 外（含 symlink 逃逸、shell cwd 越界或静态扫描命中）时**直接返回 `sandbox denied: ... outside workspace ...` 工具错误、不调用审批、不读写外部也不启动 shell**。需要越界时模型改调对应的 `*_elevated` 工具：每次调用经 `internal/approval` 每回合 gate 发起审批（`ApprovalRequest`：Tool 为 elevated 名、Action 为 `elevated_*`、Description/Target/Reason “Elevation requested … unsandboxed”/Workspace），阻塞在回合 ctx；批准后走共享实现、无 Workspace 边界、`shell_elevated` 不跑静态扫描，结果/日志/超时/取消语义相同；拒绝/取消/无 approver 失败关闭。`pending` 下 elevated 先走沙盒 consent（批准后仍需第二次提权审批；拒绝→none 后直接执行）；`none` 下普通与 elevated 都直接执行。Gate 保证每回合最多一个 pending、决定带唯一 id 且只接受一次；拒绝成为带 description/target 的普通工具错误，ctx 取消则中止回合。gate 经 context 传给 elevated 工具与 sandbox consent；**子代理仍只有四个普通文件工具、不能提权**，pending 时子的首次文件调用显示父会话的 sandbox consent，进入 workspace 后越界只得到 sandbox denied。

**阶段 29–37 OS 强制沙箱（workspace 模式，默认 fail-closed）**：`internal/workspace/osboundary*.go` 提供真实 OS 边界，`internal/host/os_sandbox.go` 的 `osSandboxTool` 包装普通文件/搜索工具。**Windows（阶段 37，取代 AppContainer 尝试）**：DSH 式 `WRITE_RESTRICTED` 受限令牌——按 Workspace 路径 SHA-256 派生写能力 SID，`CreateRestrictedToken(DISABLE_MAX_PRIVILEGE|WRITE_RESTRICTED)` restricting SIDs `[logonSID, Everyone, workspaceWriteSID]`，直接 Win32 DACL（`SetEntriesInAclW`+`SetFileSecurityW`）只给 Workspace 树该 SID 授权，token 降为 Low integrity 并给 Workspace 树加 Low no-write-up 标签；helper 与普通 `shell` 以受限 token 启动并保留既有 Job Object。**Windows 只强制写/删除，不强制读**（读仍由路径检查，模糊 shell 读外不受 OS 拒）；不修改祖先/卷根 ACL。**Linux** 用 Landlock，helper re-exec 在读取参数前自限（只允许 Workspace 读写+系统运行时只读），普通 shell 经 helper `syscall.Exec('/bin/sh')` 保留原进程组/超时语义（读写都强制）。OS 原语初始化失败时普通工具返回明确 `sandbox unavailable` 能力错误并 fail-closed，不静默降级到路径检查；`*_elevated` 与 `none` 语义不变。真实 smoke 状态/限制/精确命令见 [workspace-approval.md](workspace-approval.md) 阶段 29–37。

Host 以 Workspace 为 root 构造 `internal/tools/files.Toolkit`，提供四个普通文件工具 `list_dir`、`read_file`、`write_file`、`edit_file` 与四个 elevated 版 `list_dir_elevated`、`read_file_elevated`、`write_file_elevated`、`edit_file_elevated`（`NewWithAccess(access)` 动态读取模式）。`read_file` 新增 `offset`（1-based 行号）/`limit` 分片（返回 `[read_file chunk]` 头 + `---` + 原始行文本，`next_offset` 翻页），无分片时仍是 1 MiB 上限的原样全文；`write_file` 新增 `append` 原子追加，分片写入用同目录临时文件 + rename，并保留既有权限位；写入/编辑通过 Toolkit 互斥锁串行化，避免并发分片丢失。普通版 Workspace 内（含最终解析回内部的绝对/`..` 路径）直接执行；外部目标（含 symlink 逃逸）直接 `sandbox denied` 并提示对应 elevated 工具，不审批、不执行。elevated 版每次先 `approval.Ask`，批准后无边界执行同一实现并在审批后重新解析比对目标；拒绝/取消/无 approver 不执行；`none` 模式下两者均直接执行。

`internal/tools/shell` 提供 `shell` 与 `shell_elevated`（参数相同：必填 `description`、`command`，可选 `cwd`、`timeout_seconds`、`encoding`（缺省 `utf-8`））：Windows 用 Windows PowerShell 5.1（`powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand <base64 UTF-16LE wrapper>`；wrapper 设置 `[Console]::OutputEncoding`/`$OutputEncoding` 并以所选 .NET 编码的 `StreamWriter` 输出，用户命令以 base64 UTF-8 嵌入后解码执行，引号/换行/Unicode 不经过命令行解析；超长命令行在启动/审批前报错），Unix 用 `/bin/sh -c`，默认 30s/最大 300s；Go 在所有平台把捕获的 stdout/stderr 按 `encoding` 解码为 UTF-8（Windows 下 cmdlet 输出按所选编码写入；原生命令受控制台代码页/自身编码限制，详见 [tools.md](tools.md)），`shell_logs`/预览恒为 UTF-8；每流原始字节硬捕获上限 4 MiB、返回预览每流 64 KiB（按 UTF-8 rune 边界截断），超时/超限/取消杀进程树（Windows Job Object / Unix 进程组；`exit N`/`$LASTEXITCODE` 退出码语义见 [tools.md](tools.md)），环境去掉所有 `MOTE_*`。每次实际启动的命令（成功、非零退出、超时、截断、取消）都把分开的 stdout/stderr 完整捕获写入 schema v4 的 `shell_logs`，结果带 `shell_log_id` 与 `shell_log_view` 提示；`read_shell_log`（同包 `logtool.go`）按 id、stream、0-based 字节 offset/limit（默认 16384、最大 65536 每流）分页读回。普通 `shell` 在 workspace 模式下遇到 `cwd` 越界或命令文本静态命中外部路径（绝对路径、`..` 越界、`~`、环境变量——PowerShell 下为 `$env:*`/`$HOME` 等、flag 内嵌绝对路径、symlink 逃逸等）时**直接 sandbox denied、不启动进程**；扫描器 Windows 部分按 PowerShell 词法（反引号转义、单/双引号、`; | && || &` 与 `{}`/`()` 边界、`Set-Location`/`cd` 追踪、`$()` 子表达式递归、`$env:*`/`$HOME` finding）工作；`shell_elevated` 在 workspace 模式下每次先审批，批准后无边界、任意 cwd/命令、不跑外部扫描，复用同一捕获/存储/超时/取消/进程树/环境清理，结果多 `elevated: true`（`shell_logs` schema 未变）。`none` 模式两者都直接执行。**普通 shell 的扫描是路径级静态启发式，不是 OS 级沙箱**（不能抵抗故意混淆的 shell 表达式，详见 [workspace-approval.md](workspace-approval.md)）；elevated 则是用户显式批准的无沙箱路线。

`internal/tools/search` 提供 `glob`（文件名，`**`/`*`/`?`/`[abc]`，无 `/` 匹配 basename，workspace 相对路径排序）与 `grep`（Go RE2 内容搜索，`path:line:col: 摘要`，`include` glob、`case_sensitive`、默认 100/最大 1000 结果，跳过二进制/`>2 MiB` 文件/`>64 KiB` 行与 symlink，`.git`/`.hg`/`.svn`/`node_modules` 跳过），两者都只读、扫描上限 200000 文件并标注截断；普通 `glob`/`grep` 越界起点直接 `sandbox denied`（提示 elevated 对应工具），`glob_elevated`/`grep_elevated` 在 workspace 模式下先 `approval.Ask`（`Action:"elevated_search"`）再以同一实现无边界搜索（拒绝/取消/无 approver 失败关闭；`none` 直接执行）。`internal/tools/memory` 提供 `memory_write`/`memory_search`/`memory_read`/`memory_list`，经参数化 Store 方法读写同一 `mote.db` 的 `memories` 表（无任意 SQL）。**父 Agent** registry 共 26 个工具（14 个普通，含仅绑定当前会话的 `title` + 7 个 elevated + 5 个任务控制）；**子代理仍只有四个普通文件工具**（自动带新的分片参数），**不含 elevated**、也不含 shell/搜索/日志/记忆/委派/任务工具，因此不能提权；子代理的文件调用同样经共享 TaskPool 提交（嵌套调用不另占并发槽）。详见 [tools.md](tools.md)、[memory.md](memory.md) 与 [workspace-approval.md](workspace-approval.md)。

### 自动上下文压缩

`internal/agent` 默认以 128000 为上下文预算、96000 为压缩阈值、保留最近 100 条消息、`send_reasoning=false`。Host 从 per-model 设置读取并传给父 Agent 与子 Agent；未显式设置的 limit/threshold 才回退已有的 `MOTE_CONTEXT_LIMIT_TOKENS` / `MOTE_COMPACT_AFTER_TOKENS`（env 仍由 Starter 白名单透传）。达到阈值时先发无工具摘要请求总结旧前缀，再把摘要包装为 User 消息并真实调用主模型确认 `Got It`，成功后将 `[User 摘要, assistant ack, User Continue the task.] + 合法保留 tail` 持久化在一条 `system/message` Compaction 边界中；旧日志不删改，重载由 `ModelMessages` 等价重建。保留 tail 默认 100 条（配置 0..1000），会对齐完整工具调用/结果配对并跳过孤立 tool/开头 system，必要时少保留或摘要全部。失败、取消或空响应不改旧日志而返回错误；tail 本身仍超限返回明确错误。详见 [context-compaction.md](context-compaction.md)。

### SubAgent

`subagent` 工具（`internal/tools/subagent` + `internal/host/subagent_runtime.go`）按 `description`、`prompt`、可选 `name` 同步委派一个全新 session；子代理复用同一 Provider、Store、工作目录、文件工具、系统提示、per-model 上下文预算（包括 keep recent / send_reasoning）与同一个 contextinject Pipeline（runtime/time/instructions 照常，`tool-guidance` 按它的四个文件工具裁剪，`memory-guidance` 不出现，也没有 `title` 工具或提示），但只有文件工具，不能再委派。工具结果带 child session id 与最终报告；父子日志独立，子 usage 不计入父 `Result.Usage`。详见 [subagent.md](subagent.md)。

### WebUI Client

WebUI 在输入区下方用 `entries` 聚合显示当前会话的轮/步、平均 tok/s、输入与缓存命中率、总计与最近上下文 token 的统计栏（`#stats-bar`，本地化、亮暗主题一致）。

`internal/clientweb` 在回环地址上提供同源页面与 `/api/ui/*` 浏览器 API：cookie 由一次性 key 兑换；所有写请求要求 `X-Mote-Web: 1` 和同源检查；Host bearer 只留在 Client 进程。页面用 `entries` 渲染日志：思维链默认折叠为单行预览（换行折叠为空格，显示下一行开头；超宽省略），展开显示保留换行的多行原文；同一工具调用的参数与结果放进同一个默认折叠的卡片组（更单调、直角），展开可看原文。assistant 正文（历史与流式 live）通过 `app.js` 内的安全 Markdown→DOM 渲染器显示：GFM 表格、allowlist 重建的内联/块级 HTML（含安全 CSS 颜色/形状）、离线 KaTeX 0.19.1 的 MathML 公式；只用 createElement/createTextNode，拒绝 script/事件/危险 URL，不依赖 CDN。用户/reasoning/tool 文本仍为 `textContent`。设置弹窗用 4 个 ARIA 标签页（模型与连接 / 生成与上下文 / 外观 / 安全与锁定；←/→/Home/End 键盘切换）压缩长度，包含逐模型上下文与流式开关、全局 `cli_language`、Host 密码/锁定；模型与连接标签通过 `POST /api/ui/config/models` 代理 Host `POST /api/v1/config/models` 获取可选模型（三协议、key 安全复用/脱敏，见 [protocol.md](protocol.md#模型列表发现)）。另有会话列表/新建/切换、`Enter` 提交、`Shift+Enter` 换行、`Esc` 关闭配置或清空草稿、textarea 自动增高。发送回合进行中轮询 approval：有待审批时输入区被**审批卡片**替换（description、工具、action、target、reason、workspace 与「审批通过」「审批拒绝」按钮），通过同源 proxy 发决定，随后恢复输入区。状态条显示 Host `workspace`。

WebUI 设置中心「模型与连接」顶部是本机供应商管理区：显示全部 provider 与 active 标记，可切换 active、新增（名称/协议/Base URL/模型/API Key/思考强度，可同时激活）、通过当前供应商字段重命名/编辑、两次确认删除；删除 active 时 Host 自动选剩余第一项。供应商经同源 `/api/ui/providers*` 代理到 Host `/api/v1/providers*`；表单保存仍经 `PUT /api/ui/config`（含 `provider_name`）更新 active 与全局 settings，空 API Key 保留已存值，key 永不回显。CLI/TUI 通过 `/config provider ...` 与 `/config set ...` 提供对等操作；完整命令见 [cli.md](cli.md)。

WebUI Client 在回环监听与随机 key 就绪后，把完整浏览器登录链接通过 Host 的 `PUT /api/v1/webui` 尽力注册到当前 Host 的内存注册表（2 秒超时；失败如旧 Host 404 被忽略，不阻止启动和 banner）；退出时用独立 1 秒上下文 `DELETE` 同一 URL（compare-and-delete，避免旧 WebUI 误删新注册）。Host 的 `GET/PUT/DELETE /api/v1/webui` 受 Bearer + 协议头保护（锁定时也可用），只保存当前实例内存中的链接（不写 SQLite/日志），Host 启动为空、退出/重启清空。详见 [webui.md](webui.md)、[protocol.md](protocol.md) 与 [workspace-approval.md](workspace-approval.md)。

### CLI Client

CLI 的交互式 Markdown 走 goldmark GFM → HTML 字符串 → x/net/html 解析/安全 allowlist 清理 → ANSI SGR（含完整实用 SGR 字符格式与颜色/形状），渲染行同时保留链接显示列区间与目标元数据，用于 Ctrl+点击与 `/openlink` 打开系统默认程序。支持 TUI 鼠标滚轮（聊天、帮助命令表、斜杠候选、`/sessions` 翻页）、可复用抽象选择器框架（`/chos` 与 `/openlink` 共用列表导航、滚动、键盘与鼠标点击命中、布局）及跨平台外链启动（Windows `rundll32.exe` / macOS `open` / Linux `xdg-open`）。`/web`（NORMAL `:web`）通过 `apiclient.GetWebUI` 读取 Host 注册表并原样打印 `mote web: <URL>`（未运行 WebUI 时打印本地化提示），只输出浏览器登录 URL，绝不输出 Host bearer；详见 [cli.md](cli.md)。

### 配置与存储

- `settings` 表（key/value）：`llm.providers`（多供应商 profile 数组，含 id/name/protocol/base_url/model/api_key/reasoning_effort；旧 `llm.base_url/model/api_key/protocol/reasoning_effort` 保留为 active 镜像）、`llm.active_provider_id`、`system.prompt`、`llm.model_context_profiles`（per-model JSON：limit/threshold/keep_recent/send_reasoning/streaming）、全局 `cli.language`（CLI 默认界面语言，默认 en，12 locale canonical）、`workspace.sandbox`（持久化的沙盒同意结果 JSON：`{mode:"workspace",root}` 或 `{mode:"none"}`）。任务池是纯内存的，不写表；WebUI 链接注册表同样只存在 Host 内存，不写入 settings。API Key 不回显（`GET /api/v1/config` 只返回 `api_key_set`）；不设 Host 密码时数据库按设计明文保存，设置密码并锁定/正常退出后整个数据库文件用 AES-256-GCM 加密，见 [security.md](security.md)。Host 可按 `openai` / `anthropic` / `gemini` 协议构造 Provider，思考强度由 Provider 映射；`send_reasoning` 的协议行为见 [llm.md](llm.md)。
- `sessions` 与 append-only `session_log` 保存全部会话历史；schema v3 引入 session_log，schema v4 增加 `shell_logs`（完整 stdout/stderr）与 `memories`（跨 session 记忆），与前者共用 `mote.db`/连接/事务。日志事件、模型可见投影与审计查询见 [session-log.md](session-log.md)，schema 见 [database.md](database.md)，记忆见 [memory.md](memory.md)。
- 配置 API：`GET /api/v1/config`、`PUT /api/v1/config`（旧单供应商兼容；返回/支持 `providers` 与 `active_provider_id`、`provider_name`）、`GET/POST /api/v1/providers`、`PUT/DELETE /api/v1/providers/{id}`、`POST /api/v1/providers/{id}/activate`（多供应商 CRUD 与 active 切换；见 [protocol.md](protocol.md#多供应商配置)）；`POST /api/v1/config/models`（模型目录发现，使用 `internal/llm/{openai,anthropic,gemini}` 的 `ListModels` 与共享 `internal/llm/modellist` 的 HTTP/脱敏/排序 helper；见 [protocol.md](protocol.md#模型列表发现)）。

## 环境变量

| 名称 | 接收者 | 说明 |
|---|---|---|
| `MOTE_HOST_TOKEN` | Host、Client | 本次实例的临时 Bearer 令牌；只从环境读取，不写盘、不进日志 |
| `MOTE_HOST_URL` | Client | Host 的 `http://127.0.0.1:<port>`，Host 就绪后由 Starter 填入 |
| `MOTE_CONTEXT_LIMIT_TOKENS` | Host（由 Starter 白名单透传） | 可选上下文预算回退，正整数，≤4,000,000；仅对未显式设置该字段的模型生效；无效值使配置/对话请求返回 400 `CONFIG_REQUIRED` |
| `MOTE_*`（其他） | 任何 shell 工具的 `cmd`/`sh` 子进程 | 一律由 `childenv.Sanitized` 删除，绝不泄漏 Host bearer 等 |
| `MOTE_COMPACT_AFTER_TOKENS` | Host（由 Starter 白名单透传） | 可选压缩阈值回退，正整数；仅对未显式设置阈值的模型生效，同时设置 env 上限时不得超过它 |
| `MOTE_TASK_MAX_CONCURRENCY` | Host（由 Starter 白名单透传） | 任务池并发上限，默认 8，整数 1..128；无效值使 Host 启动返回 usage 错误 |
| `MOTE_TASK_MAX_QUEUED` | Host（由 Starter 白名单透传） | 任务池等待队列上限，默认 64，整数 1..4096 |

除这些变量（以及仅 CLI 使用的 `MOTE_CLI_VIM`）外，Starter 不把自身的其他 `MOTE_*` 环境泄漏给子进程；两个预算变量只传给 Host，不传给 Client。

## 通信边界

- Host ↔ Client 一律走本机 HTTP。
- Host 只监听 `127.0.0.1` 的随机端口。
- `/version` 免鉴权；其余 `/api/v1/*` 同时要求 Bearer 令牌与 `X-Mote-Protocol` 头。
- `/api/v1/webui`（GET/PUT/DELETE）注册并查询当前 WebUI 的浏览器登录链接（含浏览器 key）：只存在 Host 内存，锁定时也可用，浏览器 `/api/ui/*` 不暴露该注册表；客户端仍须通过 Bearer + 协议头访问。
- WebUI 浏览器只与 WebUI Client 的回环端口通信，Host 令牌不离开服务端进程。
- 当前未实现：向已经在运行的 Host 追加 Client、外部自定义 Client 命令、MCP 接入 Host。

## 模块与目录

```text
cmd/mote/            入口：信号上下文与退出码
internal/app/        --role 分发与参数解析
internal/starter/    预检、子进程启动、监督、环境分发
internal/host/       HTTP API、就绪握手、数据库所有权、Agent 装配
internal/clientcli/  CLI Client
internal/clientweb/  WebUI Client：浏览器 API、内嵌页面与 JS/CSS 资源
internal/apiclient/  Host HTTP 客户端
internal/store/      SQLite 所有权、元数据、schema v4、append-only session_log/设置/shell_logs/memories
internal/preflight/  Starter 的只读预检包装
internal/version/    可读版本与协议三元组
internal/failure/    错误码与 JSON 错误信封
internal/auth/       临时令牌生成、常数时间比较、Bearer 解析
internal/childenv/   子进程环境净化
internal/wire/       JSON 协议文档类型
internal/llm/         Provider 无关的消息/工具/请求/流事件类型、Provider 与可选 StreamingProvider 接口、ChatStream 回退
internal/sse/         共享 SSE 读取器（任意分块、CRLF、注释、多行 data）
internal/sessionlog/  会话日志事件结构、类型校验与 model-visible 投影
internal/contextinject/ 请求级上下文注入：Provider/Registry/Pipeline、内置 kinds、预算与脱敏
internal/llm/openai/  OpenAI 兼容 /chat/completions Provider（非流式 Chat + SSE ChatStream、stream_options 重试与 JSON 降级）
internal/llm/modellist/ 模型目录共享 helper：GET/鉴权头、重定向拒绝、超时/错误脱敏、排序去重
internal/tool/        Tool 与 Registry 接口
internal/approval/     每回合审批 gate、请求/决定、context Approver
internal/workspace/    Workspace 规范化、包含判定（Windows 大小写）、symlink 感知的路径解析与沙盒模式/Accessor
internal/tools/files/ 文件读取/分片、写入/追加、编辑工具（普通外部直拒；*_elevated 审批后无沙箱）
internal/tools/search/ glob / grep 搜索工具（只读、symlink 不跟随；普通外部直拒；*_elevated 审批后无沙箱）
internal/tools/shell/ shell / shell_elevated：普通静态外部路径扫描命中即拒、elevated 审批后无扫描，共用执行、超时/捕获/进程树清理、shell_logs 持久化与 read_shell_log
internal/tools/memory/ memory_write/search/read/list 有限记忆工具（参数化 SQLite）
internal/tools/subagent/ subagent 委派工具（schema、校验、回调）
internal/tools/title/    title 当前会话标题工具（Host 闭包绑定 session，不暴露 session id）
internal/tasks/        Host 级有界任务池（Submit/Wait/Cancel/Shutdown，内存任务表）
internal/tools/taskpool/  async_run / wait_task / task_status / task_list / cancel_task 控制工具
internal/agent/      带工具调用的 Agent 循环、上下文预算/自动压缩、ContextInjector 接入、流式事件（Options.Streaming/OnEvent、SendStream）与注册表
internal/mcp/        MCP stdio 客户端（库，尚未接入 Host）
```

Host 在成功绑定回环监听并写出 ready JSON 行后，会向 stderr 打印 ASCII MOTE 字符画与 `mote - a small local coding agent` 标语；Starter 的 `switchWriter` 在确认 Host 就绪后把启动期 stderr 缓冲刷到控制台。stdout 仍严格保持单行 ready JSON，不被字符画污染。
