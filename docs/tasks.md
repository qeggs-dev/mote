# 后台任务池：`async_run` / `wait_task` / 任务管理

所有 Agent 工具调用都经过 Host 级 **TaskPool**（`internal/tasks`）。普通工具调用由 Agent 隐式提交为任务并等待结果（对模型而言与直接调用完全一致，保留原有 `Purpose:` 前缀、错误文本与 ctx 取消语义）；`async_run` 把**任意正常注册的工具**作为后台任务提交并立即返回 task id，`wait_task` 再取回目标工具的结果或错误。

## 任务模型

- **Host 级、只在内存**：一个 Host 进程一个池；任务记录与结果不写 SQLite。Host 重启后 task id 全部失效；锁 Host 也会取消并丢弃任务（解锁后重建空池）。
- **所有非控制工具调用都是任务**：`task_list` 会看到普通调用（`foreground`）与 `async_run` 的后台任务（`background`）。五个任务控制工具（`async_run`、`wait_task`、`task_status`、`task_list`、`cancel_task`）由 Agent 循环内联执行，不进入池、不被计数——否则 `wait_task` 会占满并发槽而与其等待的任务死锁；`async_run` 也拒绝把这些名字当作 target。
- **状态**：`queued` → `running` → `succeeded` / `failed` / `cancelled`。终态不会再变。
- **ID**：`task-<n>`，进程内单调递增、唯一、不复用。
- **结果**：成功保存工具结果原文；失败保存 `err.Error()`；取消保存取消原因。`wait_task` 输出时按目标调用的 `description` 重新加上 `Purpose: <target description>` 行（外层 `wait_task` 自己的 `Purpose:` 行由 Agent 正常加在最前面）。
- **保留上限**：默认最多保留 256 条任务（`DefaultMaxRetained`）；超过时淘汰最老的终态任务（其 id 之后查不到），单个任务的结果上限 4 MiB（`DefaultMaxResultBytes`，超出会截断并注明）。运行时状态下 `task_list` 只列保留中的任务。

## 并发、队列与配置

| 配置 | 默认 | 环境变量 | 说明 |
|---|---|---|---|
| `MaxConcurrent` | 8 | `MOTE_TASK_MAX_CONCURRENCY`（1..128） | 同时运行的任务数 |
| `MaxQueued` | 64 | `MOTE_TASK_MAX_QUEUED`（1..4096） | FIFO 等待队列上限 |
| `MaxRetained` | 256 | 代码内 `tasks.Options` | 内存中保留的任务记录数 |
| `MaxResultBytes` | 4 MiB | 代码内 `tasks.Options` | 单任务保存的结果字节上限 |

- 满了之后 `Submit` 返回 `task queue is full (limit N; wait for running tasks to finish)` —— 在 Agent 里变成普通工具错误。
- **嵌套调用不占第二个槽**：某个任务执行期间（例如 `async_run(subagent)` 的子代理读文件）的 foreground 提交会识别执行上下文并直接开始，不排队也不计入并发上限。否则并发槽全被互相等待的父任务占满会死锁。后台提交仍正常排队。实际并发上限最多约为 `MaxConcurrent` 的两倍。
- 任务完成后立刻从队列取下一个（FIFO）。`wait_task` 的等待本身不占并发槽（它是内联控制工具）。

## 上下文、取消与审批

- **普通调用**：任务的 ctx 派生自调用方 ctx。`SendMessage` 的 HTTP 请求 ctx 取消 → Agent 返回 ctx 错误并中止回合，该任务被判 `cancelled`。
- **后台任务**：`async_run` 用 `context.WithoutCancel(callerCtx)` 派生任务 ctx（保留 context value，去掉取消与 deadline），所以原 `SendMessage` 返回后任务继续运行，之后的新 SendMessage（同 session 或其它 session）可以 `wait_task(task_id=...)`。Host 关机 / 锁定时池会取消所有 queued/running 任务。
- **审批 gate**：后台任务保留创建时 turn 的 `approval` gate（Approver 随 ctx 传递）。
  - 模型在**同一回合**调用 `async_run` 后接着 `wait_task`（回合仍在进行）→ 后台目标若是 `*_elevated`（例如 `shell_elevated`）或处于 pending consent，其 `approval.Ask` 显示在原会话，用户批准后任务继续，`wait_task` 拿到结果。**普通工具（如 `shell`/`read_file`）越界不审批，任务直接失败为 `sandbox denied` 并提示对应 elevated 工具**；模型可在同回合改提交 `*_elevated`。`async_run` 的可用 targets 来自完整父工具列表，自动包含所有 elevated（无额外白名单）；子代理 targets 仍只有四个普通文件工具。
  - 原回合**已经结束**（gate 在 `unregisterTurn` 时 `Close`）→ 任务里的 `approval.Ask`（elevated 或 pending consent）立即得到 `approval gate is closed`，任务失败（`wait_task` 返回错误），**不会永久挂起也不会绕过审批**。需要审批的后台任务应在原回合内用 `wait_task` 保持等待。
  - 没有 approver 的调用（例如测试直接调用工具）仍 fail closed（`*approval.UnavailableError`）。
  - 同一 gate 同时只允许一个 pending；并发审批 Ask 得到 `ErrBusy`。
- **`cancel_task`**：queued 任务立即变成 `cancelled` 且永不执行；running 任务取消其 ctx（`shell` 的进程树机制会杀整个子进程树，超时/取消也会保存已有 stdout/stderr 日志），工具返回后状态变 `cancelled`；终态任务是 no-op，返回「already <status>; nothing to cancel」。`cancel_task` 返回后想观察最终结果用 `task_status` 或 `wait_task`。
- **Host 关机**：`shutdownStorage`（正常退出/`POST /api/v1/shutdown` 路径）先 `Pool.Shutdown`：拒绝新提交、取消全部 queued/running 并最多等 2 秒。`host.Run` 的退出流程会调用它。

## 工具

五个工具都有必填 `description`（R-005：非空单行、≤500 字符），schema 均 `additionalProperties:false`，参数与描述为英文。

### `async_run`

```json
{"description":"Run the slow test suite in the background","tool":"shell","arguments":{"description":"Run go test in the background","command":"go test ./..."}}
```

- `tool`：已注册的正常工具名（`shell`、`shell_elevated`、`read_file`、`read_file_elevated`、`glob`、`glob_elevated`、`grep`、`memory_*`、`subagent`、`title` 等；完整父工具列表自动包含 7 个 elevated）。未知工具 → 立即错误并列出可用工具；`async_run`/`wait_task`/`task_status`/`task_list`/`cancel_task` → 立即错误（task-control 工具不能作 target，防递归/自等）。
- `arguments`：**目标工具自己的完整参数对象**，必须包含目标自己的必填 `description`（提交前用 `tool.RequireDescription` 校验；缺了直接报错，不产生任务）。
- 成功立即返回（不等待）：

  ```text
  task_id: task-3
  tool: shell
  status: running
  description: Run go test in the background
  hint: use wait_task(task_id="task-3") to wait for the result, ...
  ```

- 队列满 / 池已关闭等会导致 `cannot start background task: ...` 错误。

### `wait_task`

参数：`description`（必填）、`task_id`（必填，如 `task-3`）、`timeout_seconds`（可选，1..600，默认 30）。

- 已完成成功：先给出 `task_id`/`tool`/`status: succeeded`/`duration_ms`，空行后是目标结果的 `Purpose:` 行 + 原文。
- 已完成失败：返回工具错误，文本 `task task-3 (shell) failed: <原错误>`（+ `task description: ...`）。Agent 记为 `is_error=true`。
- 已取消：工具错误 `task task-3 (shell) was cancelled`。
- 超时（仍在 running 或 queued）：正常返回（不算错误）当前快照 + `waited_seconds` + 提示再次 `wait_task`；不会取消任务。
- 已完成后再 `wait_task` 幂等返回同一结果；未知 id 返回 `unknown task id "..."`（提示用 `task_list`，任务仅内存保存且旧终态会被淘汰）。

### `task_status`

`description` + `task_id`。非阻塞返回：task_id、tool、status、background、description、session_id、created_at/started_at/finished_at、duration_ms；失败/取消给 `error`；成功给 `result_chars` 与 `result_preview`（前 400 字符）；未结束给提示。

### `task_list`

`description` + 可选 `session_id` 过滤、`limit`（默认 20，最大 100）。按创建时间**最新在前**列出保留任务：`task-id | status | foreground/background | tool | session=… | created=… | duration_ms=… | description=…`。默认是 Host 全局列表；`session_id` 只筛该 session 提交的任务（任务记录上的 session_id 来自提交它的 Agent.Send）。

### `cancel_task`

`description` + `task_id`。见上文取消语义；未知 id 报错，终态 no-op。

## 与 Agent / Host 的接线

- `agent.Options.TaskPool *tasks.Pool` 非空时，`Agent.executeTool` 把每个**非控制**工具调用提交到池并 `Wait`：成功返回内容（仍加该调用自己的 `Purpose:` 前缀），工具错误仍是 `error: ...` 的 is_error 结果，ctx 取消仍向上返回。五个控制工具直接通过 `Tools` 执行。
- `host.buildAgent(ctx, sessionID)` 每次 Send 构建：`async_run` 的目标 registry 是「21 个正常工具」（14 个普通，含 `title` + 7 个 elevated）的 `sandboxGatedRegistry`（不含任务工具；`async_run` 自动允许 elevated）；完整 registry = 那 21 个 + 5 个任务工具并再包一层 consent gate；`agent.Options.TaskPool = a.pool`。`title` 工具由闭包绑定本次 `buildAgent` 的 session id，没有模型可选的 session 参数；`async_run(tool:"title", ...)` 的后台任务继承该闭包，即使排队到原回合结束后运行也只改发起会话的标题。
- 子代理仍只有 4 个文件工具（不含任务控制工具），但子 Agent 也拿到同一个 `TaskPool`，它的文件调用同样记为 foreground 任务（通过嵌套规则不额外占槽）。
- gate consent 由 `sandboxGatedRegistry.Execute` 在 `ensureWorkspaceConsent` 里对普通与 elevated 共 14 个工作区工具完成（见 [workspace-approval.md](workspace-approval.md)），因此 foreground、async、子代理三条路径都在执行前处理 pending 沙盒；elevated 的提权审批在进入工具实现后经同一个 ctx 里的回合 gate 发出。

## 示例：跨回合等待后台上限

1. 第 1 回合：模型调用 `async_run(tool="shell", arguments={"description":"Slow suite","command":"go test ./..."})`，拿到 `task_id: task-1`，随后直接给出最终回答。HTTP 返回后任务继续运行。
2. 第 2 回合（Host 未关）：模型调用 `wait_task(task_id="task-1", timeout_seconds=120)`；任务完成后收到 `status: succeeded` + 目标结果；若 120 秒内没完成则得到 `status: running` 的提示并可再次 wait。
3. 模型可随时用 `task_status`、`task_list` 查看进度；`cancel_task` 取消长任务。

## 已知限制

- 仅内存：Host 重启/锁 Host 丢任务；无持久审计表（会话日志仍有每次工具调用/结果）。
- 没有流式进度或 `task_output`：shell 可用 `shell_log_id` + `read_shell_log` 查已落库的输出（日志在命令结束时写入），其它工具只能等完成。
- 结果上限 4 MiB（截断带提示）；超过 256 条后的旧任务不可查。
- 审批 gate 每回合只挂一个 pending；后台任务与前台调用并发申请审批时可能得到 `ErrBusy`。
- 一个 task 唯一持有创建时 ctx 的 approval gate；跨回合审批不走新回合 gate（不会借新回合的批准）。
- `task_list` 不做长期审计，仅显示仍在内存保留窗口内的任务。
