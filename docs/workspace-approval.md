# Workspace、审批与 shell 工具

用户要求（阶段 12B 追加）：**Workspace 路径没有设置好时，先请用户同意建立沙盒；不同意则以无沙盒模式运行**。加上原要求：**Workspace 内自由操作，Workspace 之外必须经用户审批**。WebUI 的输入框在待审批时变为审批卡片（「审批通过」「审批拒绝」），CLI 的输入区域变为审批输入（输入 `y` / `yes` / `n` / `no`，不区分大小写，Enter 提交）。本文是这条链路的实现、协议、客户端与安全边界说明。

## Workspace 是什么

- **Workspace 沙盒**由顶层 `--workspace DIR` 直接建立（有效目录）；未给或给的是无效路径时 Host 进入 `pending`，候选路径为 cwd（或给出的无效路径），等首次工作区工具调用时征求同意（见下一节）。
- Host 用 `internal/workspace.Canonical` 把有效目录绝对化并 `EvalSymlinks`；`workspace` 模式下 `api.workdir` 是该规范路径。
- `GET /api/v1/status` 有 `workspace`（基/候选路径）与 **`sandbox_mode`**（`pending` | `workspace` | `none`）字段；WebUI 顶部状态条显示 `host.workspace`（`#host-workspace`）与 `#host-sandbox` 徽标，并显示 `#sandbox-banner` 警告条；CLI 启动摘要与 `/status` 打印 `workspace: ...` 和 sandbox 行（none 时显示 `WARNING: NO-SANDBOX MODE ...`）。
- 所有路径判定都用**解析后的绝对路径**，不是字符串前缀：`internal/workspace.Within` 用 `filepath.Rel`（Windows 下先 case-fold），所以 `C:\work\root-evil` 不属于 `C:\work\root`；Windows 大小写不敏感比较、`C:foo` 驱动器相对路径、`\\server\share` UNC、根相对 `\foo` 都有明确处理。
- **符号链接**：`internal/workspace.Resolve` 从目标向上找到最长的已存在前缀，对它 `EvalSymlinks`，再把不存在的尾部拼回去。于是 Workspace 里的 symlink 指向外面会被识别为外部目标；悬空 symlink 会报错而不是被写穿。审批通过后还会重新解析一次，若目标被换掉（例如审批期间 symlink 被改指向另一个外部文件）则拒绝执行（file tools 的 "changed while awaiting approval"）。\* 这不是 TOCTOU 的完全消除（真实文件系统操作仍是路径检查后的另一步），但挡住了“审批一个目标、执行另一个目标”的常见技巧。
- Workspace 内（含绝对路径/带 `..` 但最终解析回 Workspace 内的路径）的文件操作和 shell 命令**直接执行，不询问**。


## 阶段 12B：Workspace 沙盒同意 / 无沙盒模式

状态：`sandbox_mode` = `pending`（尚未决定）| `workspace`（沙盒已启用，原有边界行为）| `none`（用户拒绝 → **无沙盒模式**）。`workspace` 字段在 pending 时是候选路径，在 workspace 时是规范根目录，在 none 时是相对路径的基准目录（存在的候选目录，否则 Host cwd）。

启动决策（`resolveSandboxStartup` + `initSandbox` + `applyWorkspaceOnStoreOpen`）：

- 显式 `--workspace DIR` 且有效 → 立即 `workspace` 模式（根为 canonical 目录，保持旧行为），并写入 `settings.workspace.sandbox = {"mode":"workspace","root":"..."}` 供以后无 flag 启动沿用。
- 未给 `--workspace` → 先把候选设为 cwd：读取持久决定；`workspace` root 仍存在 → 恢复 workspace 模式；`none` → 恢复 no-sandbox；没有或 root 已失效 → 保持 `pending`（失效时 `sandboxNote` 记原因）。
- 显式 `--workspace` 但路径不存在/不是目录 → **不再报 usage**，而是 `pending`，候选即该绝对路径。
- 显式 flag 优先于持久决定。Starter 不再在缺少 flag 时把 cwd 作为 `--workspace` 注入 Host。
- 锁定 Host 时取消并丢弃内存任务池，解锁后若有需要重新读持久 choice；任务池本来就不持久。

同意流程（`api.ensureWorkspaceConsent`；在 `sandboxGatedRegistry.Execute` 中对 `list_dir`/`read_file`/`write_file`/`edit_file`/`glob`/`grep`/`shell` 执行前调用）：

- 处于 pending 时，通过本回合的 approval gate 发一条**复用现有协议**的请求：`tool:"workspace"`、`action:"sandbox"`、`target` 与 `workspace` 都是候选路径、`description` 文案包含候选路径并说明「批准=建立沙盒；拒绝=NO-SANDBOX（不受限的 file/shell 访问）」、`reason` 说明路径未设置/不可用以及触发本次请求的工具调用。CLI 与 WebUI 的既有审批卡片/提示可直接显示并回答（`y`/`n`、审批按钮），无需新增 wire 字段。
- **批准**（`Ask` 返回 nil）→ `os.MkdirAll(candidate)`（缺失目录会创建）+ `workspace.Canonical` → `workspace` 模式、`workdir=根`，持久化 `{mode:"workspace",root}`；触发审批的这次工具调用继续正常执行。
- **拒绝**（`*approval.DeniedError`）→ 切换到 `none`（`workdir` = 存在的候选目录，否则 Host cwd），持久化 `{mode:"none"}`；**当前这次工具调用接着按无沙盒模式执行**，之后文件/shell/搜索工具都不再检查边界、不调用 approval.Ask（shell 静态扫描也不执行）。
- **没有 approver / gate 已关闭 / ctx 取消** → 返回原错误（fail closed），保持 pending；不会把未批准当同意，也不会自动进入 none。非交互脚本需给显式有效 `--workspace`，否则首次工作区工具调用会得到 approval unavailable 的工具错误。
- 只有工作区相关工具触发同意；`memory_*` 与 `read_shell_log` 不访问工作区，pending 下可直接使用。若 pending 时绕过 consent 直接调用工作区工具，工具的 `workspace.Accessor` 返回 `workspace sandbox consent is pending` 错误（fail closed）。
- 子代理文件工具经同一个 `sandboxGatedRegistry` / 父回合 gate：pending 时同意请求显示在父会话。
- `workspace` 模式下原有行为不变：内部直接执行；外部（绝对路径、`..`、symlink 逃逸、shell cwd 或静态路径命中）再次经 `approval.Ask`。
- `none` 模式：files/search/shell 不受 Workspace 边界约束、不需要审批；相对路径按 `workdir` 解析。仍受参数校验与自身错误约束；它不是 OS 级沙盒，进程还是同一用户权限。
- 持久化 key：`settings.workspace.sandbox`（JSON）。
- 上下文注入也跟随该状态（[context-injection.md](context-injection.md)）：只在 `workspace` 时读取并注入 `AGENTS.md` / workspace skill 元数据并显示 `workspace (enforced)`；`pending` 显示 Proposed path 与「尚未批准」提醒、不读工作区文件；`none` 显示 NO SANDBOX 提醒、不读工作区文件。状态改变后的下一次请求即反映（每次收集读取最新状态）。

测试：`internal/host/sandbox_test.go` 覆盖显式 `--workspace` → workspace；pending → 批准 → 创建目录 → workspace（之后外部读取仍需审批）；pending → 拒绝 → none（触发调用本身即可越界，后续 shell/write_file 无审批）；无 approver fail closed，保持 pending 且不创建目录；持久化/重启（批准→workspace、拒绝→none、显式 flag 覆盖 none）；status 的 `sandbox_mode`/`workspace`；pending 下 memory 工具不被阻塞。`internal/tools/{files,search,shell}/sandbox_mode_test.go` 覆盖 none 模式越界读写/搜索/命令免审批与 pending fail closed。`internal/clientcli/sandbox_test.go` 与 `internal/clientweb/sandbox_ui_test.go` 覆盖 CLI 文案、WebUI 标记/i18n/状态代理。`internal/app` 覆盖无效 `--workspace` 不再立即 USAGE（Host 可 ready）；`internal/starter` 覆盖不再默认注入 cwd。

## 审批基础设施：`internal/approval`

```go
type Request struct {
    ID          string `json:"id"`          // Gate 分配的唯一 id
    Tool        string `json:"tool"`        // read_file / shell / ...
    Description string `json:"description"` // 必填：模型给该工具调用的 description
    Action      string `json:"action"`      // read/list/write/edit/shell
    Target      string `json:"target"`      // 解析后的绝对路径，或完整 shell 命令
    Reason      string `json:"reason,omitempty"`
    Workspace   string `json:"workspace"`
}

type Approver interface {
    Ask(ctx context.Context, req Request) error // nil=通过；*DeniedError=用户拒绝；ctx.Err()=取消
}
```

- 每回合一个 `*approval.Gate`，绑定在 `activeTurn.gate`，通过 `approval.WithApprover(ctx, gate)` 放进该回合的 `context`；工具调用 `approval.Ask(ctx, req)`，从 ctx 里取本次回合的 approver。**没有 approver 不会默认放行**：返回 `*approval.UnavailableError`（`errors.Is(err, approval.ErrUnavailable)`），并在错误中带上 description 与 target。
- `Gate.Ask` 发布 pending 后阻塞，直到 `Decide(id, approve)`、ctx 取消（清 pending，返回 `ctx.Err()`）或 `Close`（回合结束清理，返回 `ErrGateClosed`）。**每回合最多一个 pending**；并发 Ask 返回 `ErrBusy`（不静默排队）。
- 请求 id 由 Gate 生成（`apr-<seq>-<6 随机字节 hex>`，crypto/rand）。`Decide` 要求 id 与当前 pending 完全相同：错误 id 返回 `ErrStaleID` 且**不会**清掉 pending；没有 pending 返回 `ErrNoPending`；**决定只接受一次**（第二次返回 `ErrNoPending`）。并发 Decide 由互斥锁串行化，只有一个成功。
- 拒绝：`Ask` 返回 `*approval.DeniedError`，错误文本形如 `approval denied by user: tool "read_file" (read): <description>; target: <target>`，Agent 会把它当作工具错误（tool message + `is_error=true`，前面照常有 `Purpose:` 行）交给模型，模型可以继续或改方案。取消：`ctx.Err()` 向上返回，Agent 结束该回合，不会伪装成 normal result。
- Host 的 `sendMessage` 先 `registerTurn`（创建 gate）再 `buildAgent`，最后 `ag.SendWithSteer(ctx, ...)`。`turnMu` 仍然全局串行。回合结束时 `unregisterTurn` -> `gate.Close()`，任何残余 pending 都会被拒绝/清理。
- **子代理共享父回合 approver**：`internal/host/subagent_runtime.go` 的 runner 使用父调用传入的 `ctx` 创建并运行子 Agent；ctx 里的 approver 是父回合的 gate，所以子代理的 `read_file` 等越界调用也显示在**父会话**的审批 UI 上（`GET /api/v1/sessions/{parent}/approval`），对子会话的 approval 端点查询得到 `pending:null`，向子会话 POST 决定会 409。子代理的工具集仍然是四个文件工具（不含 shell、不含 subagent）。

## HTTP 协议（Host，受 Bearer + `X-Mote-Protocol` 保护）

| 方法与路径 | 说明 |
|---|---|
| `GET /api/v1/sessions/{id}/approval` | 200 `{"pending": null}` 或 `{"pending":{"id","tool","description","action","target","reason","workspace"}}`；会话不存在 → 404 |
| `POST /api/v1/sessions/{id}/approval` | body `{"id":"apr-…","approve":true\|false}`；200 `{"ok":true,"id":"…","approve":true}` |

- `approve` 是 JSON `*`bool：**缺少**（或 id 为空）→ 400 `BAD_REQUEST`，不会被当作 false。
- 无 pending / 过期或错误 id / gate 已关闭 → 409 `CONFLICT`，message 明确区分（`no pending approval for this session` / `approval id is stale or does not match the pending request`）。
- 成功的决定只接受一次：紧接着的第二次 POST 得到 409；回合完成/取消后同一 id 也得到 409。
- 发送消息的 `POST /api/v1/sessions/{id}/messages` 在工具等审批时**继续挂起**（HTTP 请求不返回）；客户端/WebUI 通过独立请求轮询并 POST 决定。客户端断开（ctx 取消）会清掉 pending 并中止回合。
- 所有端点走现有的 `protect`：Bearer 令牌、`X-Mote-Protocol` 兼容校验、锁定时 423。

### apiclient

`internal/apiclient` 新增：

- `GetApproval(ctx, sessionID) (wire.ApprovalResponse, error)`
- `DecideApproval(ctx, sessionID, id string, approve bool) (wire.ApprovalDecisionResponse, error)`
- `ApprovalContext(parent) (ctx, cancel)`：默认给单次 poll/decision 加 5 秒超时（`ApprovalPollTimeout`）；父 context 若已有更早的 deadline 会保留。
- 全部方法带 context；调用方（CLI/WebUI proxy）各自再用 `context.WithTimeout` 限定单次调用。

### WebUI 同源代理

- `GET /api/ui/sessions/{id}/approval` → 透传 Host 的 `wire.ApprovalResponse`。
- `POST /api/ui/sessions/{id}/approval` → 透传决定；与其他浏览器写请求一样**必须带 `X-Mote-Web: 1`**，并做 `Origin` / `Sec-Fetch-Site` 的同源校验；校验失败 403 且不触达 Host。缺失 `approve`/空 id → 400 且不触达 Host；Host 的 409 code `CONFLICT` 映射为浏览器 409；其他 Host 错误按统一映射（502 等）。
- `GET /api/ui/status` 增加 `workspace` 字段（`statusAPIResponse.Workspace`）。

## 文件工具（`internal/tools/files`）

- 不再直接拒绝绝对路径或 `../`：先用 `workspace.Resolve` 解析目标；**在 Workspace 内就直接执行**（指向 Workspace 内的绝对路径、`../root/inside` 这类回绕路径都允许）。
- 目标在 Workspace 外（含经 symlink 逃出）→ `approval.Ask`，请求里 `Tool` 为工具名、`Action` 为 `list`/`read`/`write`/`edit`、`Target` 为解析后的绝对路径、`Description` 是模型给的必填 description、`Reason` 为 "path resolves outside the workspace"、`Workspace` 为根。通过则执行；拒绝/取消/无 approver 则不执行并返回错误。
- 审批后重新解析并比较目标；目标在审批期间变化 → 拒绝。
- 仍不允许把 Workspace 根目录本身当写文件目标。`read_file` 无分片时仍是 1 MiB 上限（超限报错并提示分片），给 `offset`/`limit` 时按 1-based 行号分片（`[read_file chunk]` 元数据头 + `---` + 原始行文本，`next_offset` 翻页）；`write_file` 新增 `append:true`，以同目录临时文件 + rename 原子追加并保留权限位，Toolkit 的 `writeMu` 串行化覆盖/追加/编辑的读改写。详见 [tools.md](tools.md)。

### 搜索工具（`internal/tools/search`）

- `glob`/`grep` 的 `path` 起点解析方式与文件工具相同：用 `workspace.Resolve` 解析，Workspace 内直接执行；解析到 Workspace 外（含 symlink 指向外面）→ `approval.Ask`，`Tool` 为 `glob`/`grep`、`Action:"search"`、`Target` 为解析后的绝对路径、`Description` 为必填 description、`Reason:"search path resolves outside the workspace"`；批准后重新解析并比对目标。
- 搜索遍历**不跟随任何 symlink**（文件或目录），并跳过 `.git`/`.hg`/`.svn`/`node_modules`（显式起点为该目录时除外）；因此未获批准的路径不可能被 include 或 symlink 间接读取。详见 [tools.md](tools.md)。
- 没有 approver 的旧单元测试调用语义变成 `UnavailableError`（仍然失败、不产生副作用）。

旧测试 `TestPathConfinement` 中“绝对路径 inside root 应被拒绝”的两条已按新语义更新为成功；其余越界用例（无 approver 时）仍必须失败。

## shell 工具（`internal/tools/shell`）

模型可见工具名 `shell`。**父 Agent** 的 registry 现在有 18 个工具：13 个普通工具（四个文件工具 + `shell` + `read_shell_log` + `glob` + `grep` + `memory_write` + `memory_search` + `memory_read` + `memory_list` + `subagent`）加 5 个任务控制工具（`async_run`/`wait_task`/`task_status`/`task_list`/`cancel_task`，见 [tasks.md](tasks.md)）；子代理仍只有四个文件工具。新工具的越界审批与日志/记忆语义见 [tools.md](tools.md) 与 [memory.md](memory.md)。

### 参数（schema：required、additionalProperties=false、英文参数说明）

| 参数 | 必填 | 说明 |
|---|---|---|
| `description` | 是 | R-005 操作描述：非空、单行、≤500 字符（`tool.RequireDescription`） |
| `command` | 是 | 要执行的命令行（不得为空、不得含 NUL） |
| `cwd` | 否 | 相对 Workspace 或 Workspace 内绝对路径；缺省 Workspace 根。必须是已存在目录 |
| `timeout_seconds` | 否 | 整数 1..300，缺省 30；超时杀进程树并返回部分输出 |

### 执行

- Windows：`cmd.exe /d /s /c "<command>"`，用 `SysProcAttr.CmdLine` 原样传入（避免 Go 默认转义把内嵌引号变成 `\"`；`/s` 会剥掉我们加的外层引号对）。Unix：`/bin/sh -c <command>`。stdin 为 null，非交互。
- 子进程环境用 `childenv.Sanitized(os.Environ(), nil)`：继承的 **所有 `MOTE_*` 被删除**（包括 `MOTE_HOST_TOKEN` 与预算变量），不会把 Host bearer 泄漏给 shell 子进程；PATH 等正常环境保留。测试用 `set` / `env` 验证 token 不出现在子进程环境。
- **超时与进程树**：Unix 设置新进程组（Setpgid），超时/取消时 `kill(-pgid, SIGKILL)`；Windows 把子进程放进带 `KILL_ON_JOB_CLOSE` 的 Job Object，超时用 `TerminateJobObject`（taskkill 在某些受限环境会被拒绝），`cmd.exe` 与其子进程（如 ping）都会结束。另有 `WaitDelay` 兜底。父 context 取消返回 `ctx.Err()`，不当正常结果。
- **输出与日志**：stdout / stderr 各自**硬捕获上限 4 MiB**（`DefaultMaxCaptureBytes`），超过后置 `truncated=true` 并终止命令（避免 `yes` 这类无限输出）；写入 `shell_logs` 的是这 4 MiB 内已捕获的完整字节（两流分开的 BLOB）。返回给模型的预览每流默认 `DefaultPreviewBytes = 64 KiB`；预览被截断只是 `[stdout preview truncated: ...]` 并指向 `read_shell_log`，不影响完整捕获落库。Host 通过 `shell.NewWithLogStore(a.workdir, a.store)` 注入 Store，因此每次实际启动的执行（成功、非零退出、超时、截断、ctx 取消）都会写一行 `shell_logs` 并在结果带 `shell_log_id` 与 `shell_log_view` 摘要；结果文本形如：

  ```text
  exit_code: 0
  duration_ms: 12
  timed_out: false
  shell_log_id: 7
  shell_log_view: use read_shell_log(id=7, stream="stdout"|"stderr"|"both", offset=0, limit=16384) to page the stored streams (captured bytes: stdout=6, stderr=0)
  stdout:
  hello
  stderr:
  (empty)
  ```

  非零退出、超时、输出截断都是**正常返回**的文本结果（带 exit_code / timed_out / note / `[stdout truncated at ...]` / `[stdout preview truncated: ...]`），不是 panic/Go error。只有启动失败、参数错误、审批拒绝/取消才返回 error（拒绝会变成 Agent 的 is_error 工具消息）。ctx 取消仍返回 `ctx.Err()`，但此前已用脱离取消的短超时上下文保存了已捕获的 stdout/stderr。保存失败时结果带 `shell_log_id: unavailable` 与 `shell_log_error: ...`，命令输出不丢。`read_shell_log` 可按 `shell_log_id`、`stream`、0-based 字节 `offset`/`limit`（默认 16384、最大 65536 每流）分页读取；`truncated=true` 时日志本身在捕获上限处不完整。
- 原始 `cmd.exe /d /s /c "..."` 与 `/bin/sh -c` 的引用/展开语义由操作系统 shell 决定；命令里包含换行也可执行。

### 外部访问审批

进入 `Execute` 后：

1. 解析 `cwd`（缺省 Workspace 根；`workspace.Resolve` + 必须存在且是目录）。若 cwd 在 Workspace 外 → 构造一条 `Action:"shell"`, `Target: <完整 command>`, `Reason: "cwd is outside the workspace: <cwd>"` 的审批。批准后才运行。
2. cwd 在 Workspace 内时，用**静态扫描器**（`scan.go`）分析 `command`；有 finding → `Action:"shell"`, `Target: <完整 command>`, `Reason` 列出最多 3 条 + 数量。**用户拒绝时不启动任何进程**。cwd 在外时不再重复扫命令（cwd 本身已审批）。

静态扫描覆盖（按词法切分命令，处理单/双引号、空白、`; & && | || ( )`、`< > >>`、反引号、POSIX 反斜杠转义、Windows 原样反斜杠）：

- **绝对路径**：Unix `/...`（允许 `/dev/null`、`/dev/stdout`、`/dev/stderr`、`/dev/zero` 这几个无害设备）；Windows 盘符 `C:\...`/`C:/...`、驱动器相对 `C:foo`（按进程 per-drive cwd 解析）、UNC `\\server\share\...`、根相对 `\foo`；Windows 下 `/word` 仅当形如 cmd 开关（`/s`、`/b`、`/q` 等，≤4 且字母数字）时视为开关，其余视为路径。
- **`..` 越界**：把相对路径按“当前虚拟 cwd”解析（跟踪简单的 `cd` / `pushd` 相对目录变化，所以 `cd sub && cat ../inside.txt` 不需要审批），解析后不在 Workspace 内则 finding。`cd` 不带参数、`cd -` / `popd` 视为可能进入外部。
- **符号链接逃逸**：对看起来是路径的词用 `workspace.Resolve` 解析，解析到 Workspace 外则 finding。
- **`~` 家目录**：`~`、`~/x`、`--flag=~/x` 直接 finding（不依赖展开）。
- **环境变量**：Windows `%NAME%`、`!NAME!`、`$env:...`；POSIX `$NAME`、`${...}`、`$(`（命令替换）——都 conservative 地 finding。
- **`=` 值**：`VAR=value`、`--flag=value` 的 value 部分继续按路径检查（`--output=C:\Windows\x` 会命中）。
- **Unix 紧贴 flag 的绝对路径**：`-I/usr/include`、`-o/tmp/x` 检查后缀。
- URL（`scheme://...`）跳过；`nul`（Windows）和上述 `/dev/null` 等安全设备跳过。

**必须诚实说明的局限（不是 OS 级沙箱）**：这是路径级、静态启发式检测，无法抵抗故意混淆或运行时构造路径的 shell 表达式。例如：变量拼接/间接引用之后才形成路径、`eval`、`base64 -d | sh`、脚本文件内部访问外部、PATH 上的程序自己读写外部文件、`for`/`if` 等复杂复合语句、带引号/转义的变形、`@`/延迟展开等 cmd 特性、硬链接或审批后替换的 target、Windows 8.3 短名/重解析点、以及命令通过函数/别名/内建命令（`call`、`start` 等）间接访问。**通过 shell 能运行的任何东西仍以 Host 用户权限运行**；扫描通过 ≠ 沙箱保证。需要强隔离时请用操作系统账户/容器/虚拟机/文件系统权限，而不是只依赖本功能。Workspace 内正常命令（`dir`、`ls -la`、`go test ./...`、`echo hi > out.txt`、`cd sub && cat ../inside.txt`、URL 等）不会触发审批（有单测）。

## WebUI 审批卡片

- 发送消息（`state.sending=true`）期间，`.composer-wrap` 内每 **300ms** 用一次 `setTimeout` 链轮询 `GET /api/ui/sessions/{id}/approval`（上一请求 settle 后才安排下一次，不重叠；`state.approvalPollSeq` 防止旧回合/过期响应）。发送成功、失败或锁定（`setSending(false)`）就停止；**轮询网络错误只记录在内部并下次重试，不清空输入、不冻结界面**。
- 收到 pending：`#composer` 隐藏，`#approval-card`（`role="alertdialog"`、`aria-labelledby="approval-title"`）显示并占据输入区，**此时不能普通输入/发送/插话**（`handleSend`/`handleSteer` 在 `state.approval` 非空时直接 return，输入框 disabled、发送按钮 disabled、`#composer` hidden）。卡片显示：**突出的 description**、工具名、action、target（等宽 `<code>`）、reason（空则隐藏该行）、workspace（等宽）、错误行 `#approval-message`。
- 按钮 `<button type="button" id="approval-approve">` 与 `id="approval-reject"` 带 i18n 文案。点击 → `POST /api/ui/sessions/{id}/approval` body `{id, approve}`（通过 `api()` 自动带 `X-Mote-Web: 1`）。
  - 提交中：两个按钮 disabled，通过按钮文案变 "提交中…"，重复点击被 `approvalSubmitting` 忽略（不会重复 POST）。
  - 成功（200）：清 `state.approval`，卡片隐藏、`#composer` 恢复显示，**原 SendMessage 请求仍在进行**；轮询继续，所以同一回合后续的审批会再次弹出卡片；SendMessage 最终完成/失败后输入区恢复。
  - 409 `CONFLICT`（过期/已处理）：清除当前卡片并恢复输入区，`#chat-error` 显示 `approval.stale`；若还有更新的 pending，下一次 poll 会再次显示卡片。
  - 其他错误：保留卡片、按钮重新可用、`#approval-message` 显示 `approval.failed`（含格式化 message）可重试。
  - 轮询发现 pending:null：若卡片正显示且不是提交中，自动隐藏并恢复输入区（外部取消/已处理）。
- 语言：新增 key 已覆盖全部 12 个 locale：`host.workspace`、`approval.title/tool/action/target/reason/workspace/approve/reject/submitting/stale/failed`（`approval.failed` 用 `{message}`）。`handleLocaleChange` 会重绘卡片与提示。
- 不使用 `window.confirm`，不阻塞主线程。轮询只使用链式一次性 `setTimeout`（`setInterval` 仍禁用）。

## CLI 审批输入

### TUI（默认全屏界面）

- 回合一忙，事件循环每个 spinner tick（120ms）在后台轮询一次 approval；有 in-flight 保护（`pollInFlightSeq`），按 `activeSeq` 丢弃旧回合的迟到响应；网络错误下个 tick 重试，界面保持响应。发送完成后 `finishChat` 清掉所有 approval 状态。
- 收到 pending → 输入区整体变成**审批卡片**：加粗的「需要审批: <description>」、工具/操作行、目标（完整 command/路径）、原因、工作区，黄色提示 `审批模式 · 输入 y/yes 批准 或 n/no 拒绝（不分大小写）· Enter 提交 · Esc/Ctrl+C 取消本轮`，下面是 `审批>` 前缀的真实输入行（可 Backspace/Delete/←/→/Home/End/Ctrl+U/粘贴）。底部状态行变成 `● 审批模式 · APPROVAL`，右侧显示 `y/yes 批准 · n/no 拒绝`。普通聊天草稿被保留，但审批期间无法输入/发送普通消息、/ 命令、NORMAL 模态。
- 输入 `y` / `yes` / `n` / `no`（可含空白、大小写随意）按 Enter：合法则**只发出一次** `effectApproval`（此时置 `approvalBusy`，再按 Enter 被忽略，显示「提交审批中…」）；非法输入不发决定、不清卡片，卡片内显示「无效输入：请输入 y/yes 或 n/no（不区分大小写）」。
- 决定 POST 由事件循环后台发出：成功 → 标记该 id 已解决并清卡片，记录「✓ 已批准 / ✕ 已拒绝，等待 Agent 继续」，继续轮询下一条 pending；原 SendMessage 返回后照常渲染最终结果。409 → 清卡片、标记 id、记录「审批已失效或已被处理」，由下一次 poll 重新同步（有新 pending 会再显示）。其他错误 → 保留卡片、恢复可输入、note 显示「提交失败: ... 可重新输入 y/n 重试」。
- **Esc / Ctrl+C** 在审批模式（包括提交中）取消整回合：调用 `cancelActive`（SendMessage ctx 取消，Host 清 pending），清卡片，回到普通输入；不会把取消当批准，也不会退出 CLI。取消后键盘恢复正常。
- 输入区极小（高度不足）时会裁掉换行后的提示/详情，但始终保留输入行（`审批>`）与主要 description。

### ANSI / 经典逐行界面

- 等待 SendMessage 时同样用 120ms ticker 轮询 pending；有待审批时输出纯文本 prompt（无 ESC）：

  ```text
  === 审批 / APPROVAL REQUIRED ===
  需要审批: <description>
  工具: read_file · 操作: read
  目标: <target>
  原因: <reason>
  工作区: <workspace>
  输入 y/yes 批准，n/no 拒绝（不分大小写），Enter 提交:
  ```

- 从同一个逐行输入流读取答案：非法输入打印「无效输入 ... 请输入 y/yes 或 n/no（不分大小写）」并重新提示；合法则 POST 决定，打印「已批准/已拒绝」后继续等原 SendMessage。**多个串行审批**会依次出现；临时 poll 错误会自动重试。若在待审批时输入流 EOF、没有更多行，则**取消该回合并报错，不会把 EOF 当批准**。审批挂起期间若轮询得到 pending:null（如外部取消）会清掉 pending；原本的普通逐行聊天（无审批）行为不变。ANSI 模式依然不输出任何 ANSI Escape。
- **不读取**待审批以外的输入行（未遇到 pending 时，逐行循环的 scanner 并不消费这些行）；「读下一行作为 y/n」只在 pending 显示时发生。

## 测试

- `internal/approval`: Ask 阻塞/批准/拒绝/取消/Close、错误 id 不清 pending、只接受一次（并发 32 个 Decide 只 1 个成功）、并发 Ask 得 ErrBusy、id 唯一、description 必填、无 approver 得 ErrUnavailable。
- `internal/workspace`: Canonical、前缀 sibling、Windows 大小写（条件测试）、symlink 解析、缺失尾部、NUL/空。
- `internal/tools/files/approval_test.go`: 外部读/写/编辑/list 需审批并显示正确 Request；拒绝不改文件且错误含 description/target；绝对/../回绕到内部免审批；symlink 逃逸需审批；无 approver 失败；ctx 取消；审批期间目标被换掉 → 拒绝。`files_chunk_test.go` 另测 `write_file append:true` 外部路径仍需审批；`internal/tools/search/search_test.go` 测 glob/grep 外部起点无 approver 得 ErrUnavailable、批准后的 Request（Tool/Action:"search"/Description/Target）与拒绝、include 不越界；`internal/tools/shell/log_test.go` 测取消/超时/截断后日志仍保存。
- `internal/tools/shell`: schema 必填/英文说明/additionalProperties、表单校验；Workspace 内 `echo`/读文件/cwd/非零退出免审批；外部路径/cwd 外/../越界/env/tilde 需审批并显示完整 command/target；批准执行、拒绝不执行；超时（1s）杀进程树；大输出截断并终止；`MOTE_*` 从子进程环境剥离；ctx 取消；“`cd sub && cat ../inside.txt`/go test ./.../dir /s /b/URL/重定向`” 不误报；symlink 逃逸、`cd` 追踪、引号/操作符 lexer。
- `internal/host/approval_test.go`: 无 pending 的 GET/409/非法 body/405；挂起 SendMessage → GET 看到 pending → 错误 id 409 且 pending 保留 → approve 后完成并读到外部文件内容；拒绝 → tool/result `is_error=true` 且 error 含 description/target，模型继续下一步；取消刚 SendMessage → pending 清空、同一 id 过后 409；shell 内/外审批完整链路；子代理审批只出现在父会话；status.workspace 规范路径。
- `internal/apiclient/approval_test.go`: Get/Decide 请求形状、approve=false 仍显式发送、409→CONFLICT、context 取消、ApprovalContext 的 5 秒默认 deadline 与保留更早 deadline。
- WebUI：`approval_proxy_test.go`（代理 GET/POST、CSRF 缺失/跨源 403 不触达 Host、缺字段 400、409/502 映射、无 cookie 401、status.workspace）；`approval_runtime_test.go` + settings Node DOM harness 新增两段真实 app.js 测试：poll → 卡片显示各字段/输入禁用 → 批准按钮（提交中禁用、二次点击不重复 POST）→ 原 SendMessage 仍挂起 → 同回合第二个审批拒绝 → 外部取消清理 → 完成恢复；以及 409 过期提示、500 可重试并保留卡片、poll 瞬断后恢复。新增 12 语言 key 的 i18n 静态检查与 HTML/CSS 断言。
- CLI：`clientcli/approval_test.go` 覆盖 y/yes/n/no 大小写、非法输入不清卡片、审批模式输入不污染正常 buffer、审批渲染多字段/小终端、Ctrl+C/Esc 取消、poll 生命周期/过期 seq/网络错误、决定成功/409/可重试失败/重复 Enter、finishChat 清卡片恢复普通输入；`approval_line_test.go` 用 httptest 假 Host（SendMessage 被 approval 阻塞）跑真实 line-mode：提示、非法输入、批准/拒绝、多个串行审批、poll 失败重试、EOF 取消不产生决定、无审批普通聊天回归、无 ESC 输出、workspace 启动摘要。
- `internal/app` / `internal/starter`: 无效 `--workspace` 不再返回 usage（Host 以 pending 启动并可 ready）；`withDefaults` 只在显式给出时把 workspace 绝对化；`hostCommandArgs` 只在显式给出时传 `--workspace`；任务池 env 白名单。
- 阶段 12B 的沙盒同意/无沙盒测试见上文「阶段 12B」一节的清单；任务池测试见 [tasks.md](tasks.md)。
- 完整验收：`gofmt -w`、`go vet ./...`、`go test ./... -count=1`、`GOOS=linux GOARCH=amd64 go build ./...`、`git diff --check`。