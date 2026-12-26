# 安全设置、Host 锁定与数据库加密

> 另见 [workspace-approval.md](workspace-approval.md)：Workspace 边界、逐次工具审批；阶段 29–37 起普通 workspace 工具由 **OS 强制边界**保护（Linux Landlock 读写白名单；Windows WRITE_RESTRICTED 受限令牌 + Workspace 写能力 SID + Low integrity，**仅强制写/删除，不强制读**），默认 fail-closed；路径解析与 shell 静态检测仅作早诊断，详见该文档「阶段 29–37」。

## Workspace 与外部访问审批

- **Workspace 沙盒**由显式有效 `--workspace DIR` 或用户对沙盒同意的批准建立（规范化为绝对路径并解析 symlink）。未给/无效 `--workspace` 时 Host 为 `pending`，首次工作区工具调用先请用户同意；拒绝即 **no-sandbox 模式**（`sandbox_mode: none`）：没有边界保护，普通与 elevated 文件/shell/搜索工具都可无审批访问任意路径（CLI/WebUI 显著警告）。`GET /api/v1/status` 的 `workspace` 与 `sandbox_mode` 字段对所有已认证客户端可见；同意结果持久化在 `settings.workspace.sandbox`。
- **workspace 模式的两条路线（阶段 15）**：Workspace 内的普通 `list_dir`/`read_file`/`write_file`/`edit_file`/`glob`/`grep`/`shell` 直接执行、**不逐次审批**。普通工具遇到 Workspace 外目标（绝对/相对/`..`、symlink 逃逸、shell cwd 越界或静态扫描命中）**直接返回 `sandbox denied: ... outside workspace ...` 工具错误，不弹审批也不执行**；错误提示模型改用对应的 `*_elevated` 工具。提权工具（`list_dir_elevated`/`read_file_elevated`/`write_file_elevated`/`edit_file_elevated`/`glob_elevated`/`grep_elevated`/`shell_elevated`）在 workspace 模式下**每次调用**都先 `approval.Ask`（`Tool` 为 elevated 名，`Action` 为 `elevated_*`，`Reason` 明示 “Elevation requested … unsandboxed”）；批准后走共享实现、无 Workspace 边界、无 shell 静态扫描；拒绝/取消/无 approver 则失败关闭（`ErrDenied`/`ErrUnavailable`）且不执行；批准后重新解析目标并比对（only elevated 需要）。`none` 模式普通与 elevated 工具都直接执行、无需审批。`pending` 下一次 elevated 调用先走沙盒同意：批准进入 workspace 后**仍需**第二次 elevated 审批，拒绝进入 none 后直接执行。**子代理仍只有四个普通文件工具**，不能 `elevated`；子代理的越界文件访问只会得到 sandbox denied。
- 边界判定用真实路径：`internal/workspace.Resolve` 解析最长已存在前缀的 symlink；`Within` 用 `filepath.Rel`（Windows 大小写不敏感），绝不做字符串前缀比较；`..`、驱动器相对路径、UNC、绝对路径、symlink 逃逸都被正确归类。普通工具在 workspace 模式对越界目标直接拒绝；elevated 工具在审批通过后会重新解析目标，目标在审批期间改变则拒绝执行。仍不能完全消除 TOCTOU（检查与真实 I/O 之间）。
- 每回合一个 `approval.Gate`，经回合 context 传给 elevated 工具、sandbox consent gate，以及**子代理**（pending 时子代理首次文件调用也会触发父会话的沙盒同意；进入 workspace 后子代理只能走普通文件工具，越界直接拒绝、无审批）。最多一个 pending；唯一 id；决定只接受一次；过期 id → 409 且不清 pending；无 pending → 409；`approve` 缺省不会被当作 false（400）；ctx 取消清 pending 并中止回合；回合结束 `Close`。拒绝是普通工具错误（`is_error=true`，含 description 与 target），不会自动继续执行；通过后工具才真正执行。**没有 approver 时 elevated 工具的审批与 pending 沙盒同意失败关闭（`ErrUnavailable`），不会默认放行。**
- WebUI：`/api/ui/sessions/{id}/approval` 的 POST 与其他写请求一样要求 `X-Mote-Web: 1` + 同源（缺头/跨源 403 且不触达 Host）、cookie 鉴权；Host bearer 只留在 WebUI 服务端。审批期间 composer 被卡片替换，不能普通输入/发送/插话；按钮提交中禁用、重复点击不会重复 POST；409 清卡片显示过期提示、其他错误保留卡片可重试。轮询网络错误不会清输入或卡死界面。没有 `window.confirm`。
- CLI：TUI 的审批输入只接受 y/yes/n/no（大小写不敏感）；非法输入不发决定；Esc/Ctrl+C 取消整回合（不是批准）；ANSI/逐行模式待审批时 EOF 取消回合，不把 EOF 当批准。
- **安全边界（必须诚实）**：
  1. 阶段 29–37 起：**普通 workspace 工具**的写/删除越界在 Windows 由 OS 原语强制（`CreateRestrictedToken` flags `DISABLE_MAX_PRIVILEGE|WRITE_RESTRICTED` + restricting SIDs `[logonSID, Everyone, workspaceWriteSID]` + 仅 Workspace 的 capability SID ACE + Low integrity token 与 Workspace Low no-write-up label + 既有 Job Object；**不修改祖先/卷根 ACL**），Linux 由 Landlock 文件系统白名单同时强制读/写。文件/搜索 helper 与普通 shell 在边界内执行；路径检查（含 symlink 解析）与 shell 静态扫描只作更早诊断，不是安全边界。OS 原语不可用（初始化失败、无 logon SID、旧内核、不支持平台）时默认 **fail-closed**：返回 `sandbox unavailable: OS-level workspace isolation ...`，不会静默退回路径检查/静态扫描；用户只能显式选择 no-sandbox，或经审批改用 `*_elevated`。提权工具是**用户显式批准的 unsandboxed 路线**：批准即代表允许该次操作越过 Workspace 边界；`none` 模式按定义为无沙盒、无审批。
  2. **OS 边界的已知限制（诚实）**：**Windows 的 WRITE_RESTRICTED 只限制写/删除，不限制读、网络或进程可见性**（DSH 同款受限令牌设计）。普通文件/搜索工具的 Workspace 外读取仍由真实路径检查（含 symlink）拒绝；但故意混淆的 shell 读取 Workspace 外文件在 Windows 上不会被 OS 拒绝——需要 OS 级读隔离请用 Linux Landlock、独立账户/容器/VM，不能把 Windows 后端说成完整读隔离。Windows 还保留 DSH 已知边界：restricting SID 中 Everyone 的 ambient 写 ACE 仍生效（部分 Everyone 可写且 Low label 允许的对象可能可写，执行属部分强制）；Workspace ACE/Low label 常驻不自动撤销（确定性 Workspace SID 复用，`Close` 只关 token）。授予 ACE/Low label 需能写这些对象的 DACL/SACL（通常需为 Workspace 所有者），失败 fail-closed。Linux Landlock 只约束文件系统（不限制网络/进程可见性），仅允许 Workspace 读写、常见系统运行时目录只读、`/dev/null` 等设备可写；读取其他用户文件/`/root`/`/tmp`/`/var` 等会被内核拒绝（需要时用 elevated）。当前开发子代理环境在 DSH 外层受限沙箱内（嵌套 `CreateRestrictedToken` 报 `ERROR_INVALID_PARAMETER/ERROR_PRIVILEGE_NOT_HELD`；WSL/Docker 不可用）。**Windows 受限令牌后端已由 Lead 在高完整性 `super_workspace_exec` 真实运行 `TestRealOSBoundarySmoke` 通过（0.89s：内部读写删成功、外部写/删被拒、helper read_file=INSIDE-OK；outside read 按设计允许）**；Linux Landlock 在本环境仍只有交叉编译/规则单测，未实机运行。详见 [workspace-approval.md](workspace-approval.md) 阶段 29–39。
  3. shell 子进程环境用 `childenv.Sanitized` 去掉所有继承的 `MOTE_*`（含 `MOTE_HOST_TOKEN`、上下文预算变量），不把 Host bearer 泄漏给被执行的命令；普通与 elevated shell 都使用同一清理路径；但命令仍继承用户的其他环境变量。
  4. 审批 UI 只显示 description/tool/action/target/reason/workspace 文本；WebUI 用 `textContent` 写入，无 HTML 注入；Host 错误经 WebUI 转发时仍会脱敏 Host bearer。`*_elevated` 工具复用现有审批卡片/CLI 审批输入，不需要新 UI，也没有额外的免审批旁路。
  5. `--workspace` 不改变 Host/Client 自身的访问权限；它只定义普通工具自动授权的范围与 elevated 提权的边界。Host 本身仍以启动用户权限运行。
- 相关测试：`internal/workspace/osboundary_test.go`（能力错误/模拟）、`internal/workspace/osboundary_smoke_test.go`（capability-gated 真实 OS 越界 smoke，`OS_SANDBOX_REAL=1`）、`internal/host/os_sandbox_test.go`（OS 原语不可用时 fail-closed）、`internal/approval`、`internal/workspace`、`internal/tools/files/{approval,sandbox_mode,description}_test.go`、`internal/tools/search/{search,sandbox_mode}_test.go`、`internal/tools/shell/{shell,scan,elevated,log}_test.go`、`internal/host/{approval,sandbox,sandbox_elevated,taskpool,subagent}_test.go`、`internal/contextinject/builtin_test.go`、`internal/clientweb/approval_*_test.go`、`internal/clientcli/approval*_test.go`（见 [workspace-approval.md](workspace-approval.md) 的测试清单）。

WebUI 的「设置」弹窗或 Host API 可以设置一个可选的 Host 密码。**不设置密码时，数据库不加密**，行为与之前相同（仅依赖文件系统/用户账户权限与独占锁）。设置密码后，它同时用于：

1. **锁定 Host**：`POST /api/v1/lock` 成功返回 `{"locked":true}`。锁定状态下除 `GET /api/v1/status`、`POST /api/v1/unlock`、`POST /api/v1/lock`、`POST /api/v1/shutdown` 与内存中的 `GET/PUT/DELETE /api/v1/webui` 链接注册表之外的受保护 API 返回 HTTP 423，`error.code = "HOST_LOCKED"`。`GET /api/v1/status` 返回 `locked:true`、`schema_version:0`。
2. **解锁 Host**：`POST /api/v1/unlock`，Body `{"password":"…"}`（仍需 Host bearer 令牌与协议头）。密码错误返回 HTTP 401 `UNAUTHORIZED`，且不解密、不改写文件。解锁成功后返回 `{"locked":false}`，Host 恢复所有 API。
3. **数据库加密**：锁定 Host 时，Host 关闭 SQLite 连接，然后用密码派生的密钥加密整个数据库文件（文件魔数 `MOTEDB01`）。如果 Host 在解锁状态且设置了密码时正常退出（包括 `POST /api/v1/shutdown` / 取消 ctx），也会先关闭连接并加密文件。下次启动发现加密文件时，Host 直接进入锁定状态（只提供 `/version`、认证后的 `/status`/`/unlock`/`/shutdown`，以及内存中的 `/api/v1/webui` 链接注册表），输入密码解锁后才打开 SQLite 与恢复数据。**不设置密码**时退出不加密、也不进入锁定态。
   - 加密信封：`[8 字节 magic][16 字节随机 salt][12 字节随机 nonce][AES-256-GCM ciphertext+tag]`；密钥由 PBKDF2-HMAC-SHA256（120,000 次迭代，32 字节）派生。salt/nonce 每次加密重新随机生成。明文先经校验必须是 SQLite 数据库，密文原子替换原文件（同目录临时文件 + rename）。
   - 密码只保存在 Host 进程内存中（解锁期间）；锁定后清除内存中的密码，解锁必须重新输入。密码不写入数据库、日志、API 响应或页面 localStorage。加密文件无法用错误密码恢复；忘记密码即不可恢复。
   - **边界（请明确）**：这是整文件静态加密，不是 SQLite 页级透明加密。Host 已解锁并运行时，SQLite 连接需要可读写的明文数据库文件（与之前一样位于原数据库路径）；因此运行中的明文文件仍在磁盘上。锁定时、以及带密码正常退出后文件为密文。进程被强杀或崩溃且当时处于解锁状态时，不会自动加密。密码保护用于 at-rest 锁定/正常退出；不防御同一账户下可读取进程内存或运行中文件的攻击者，也不替代操作系统账户与文件权限保护。
   - 数据库 sidecar（如 WAL/SHM）使用默认 SQLite 模式，正常退出并加密时由关闭的连接收尾；不要在 Host 运行时复制该数据库。备份方式：锁定 Host 后复制原数据库文件（密文）与记忆中的密码。
4. **密码管理**：`PUT /api/v1/security/password`，Body `{"current_password":"…","new_password":"…"}`（Host 令牌 + 协议头）。首次设置 current 可空；已设置后修改/移除必须提供正确 current，否则 401。`new_password:""` 移除密码。密码更新不会重置当前内存/连接状态；新的锁定/下一次正常退出会使用新密码。锁定状态下该 API 返回 423。
   - 密码长度最多 512 字节，不 trim 首尾空格（按输入字节用于 PBKDF2）。API 响应只有 `{"password_set":bool}`，`GET /api/v1/config` 的 `password_set` 表示当前是否启用密码。

## 设置中心（API 与 WebUI 对应）

`GET /api/v1/config` / `PUT /api/v1/config` 与 WebUI `GET/PUT /api/ui/config` 扩展了（旧的 base_url/model/api_key 调用仍兼容）：

多供应商（阶段 42+）：`settings.llm.providers` 保存多个 profile 的 name/protocol/base_url/model/api_key/reasoning_effort，`llm.active_provider_id` 指向当前使用项；旧的 `llm.base_url/model/api_key/protocol/reasoning_effort` 保留为 active 的兼容镜像。供应商 API `GET/POST /api/v1/providers`、`PUT/DELETE /api/v1/providers/{id}`、`POST /api/v1/providers/{id}/activate`（浏览器同源代理 `/api/ui/providers*`）均需鉴权、受 Host 锁定约束；响应/错误只返回 `api_key_set` 或脱敏值，永不回传 API Key。删除 active 自动切换到剩余第一项；无密码时 API Key 与其他配置一样明文落库，设置密码并锁定/正常退出后整库加密。旧单配置自动迁移为 `default`，不丢 key。

以下为原有全局/每模型字段说明（`protocol` 与 `reasoning_effort` 现在存于 active provider profile）：

| 字段 | 说明 |
|---|---|
| `protocol` | `openai`（OpenAI 兼容 Chat Completions，默认）/`anthropic`（Messages）/`gemini`（Google Gemini generateContent） |
| `reasoning_effort` | `""`（默认，不发送）/`low`/`medium`/`high`。OpenAI 兼容：`reasoning_effort`；Anthropic：启用 thinking budget；Gemini：`thinkingConfig.thinkingBudget`（详见各 provider） |
| `system_prompt` | 自定义初始系统提示词；空=内置默认。非空会替换默认角色/工作方式文本并原样使用；工具规则、工作区指令与 runtime/time 改由请求级上下文注入（[context-injection.md](context-injection.md)）提供，不再向自定义提示追加内容。最多 20000 字符 |
| `context_limit_tokens` | 当前模型的上下文预算；默认 128000，范围 1..4,000,000；按模型保存（`llm.model_context_profiles`） |
| `compact_after_tokens` | 当前模型自动压缩阈值；默认上限 75%（96000），`0` 表示自动 75%，必须 `<= context_limit_tokens` |
| `keep_recent_messages` | 压缩后保留的安全 tail 条数；默认 100，范围 0..1000 |
| `send_reasoning` | 是否回传此前 assistant reasoning（默认 false；Provider 协议限制见 [llm.md](llm.md)） |
| `password_set` | 只读布尔：当前 Host 进程是否持有一个已设的密码 |

`PUT` 的 `reasoning_effort` / `system_prompt` 是可选 JSON 字段：省略或 null 保持原值；显式 `""` 清除。`protocol` 省略/空保持原值。三项 context 数字与 `send_reasoning` 是每模型独立的可选字段：省略或 null 保留该模型原值；同时改 model 时新值写到新模型名下；不发送这些字段的旧客户端不会清掉它们。所有校验通过后才写入。

**上下文注入的安全边界**：`internal/contextinject` 的内置 Provider 不读取 API key、Host token、密码或任意环境变量；Host 另把 `a.token`、当前 API Key 与内存中的密码（若有）作为 `Options.Secrets` 交给 Pipeline，对长度 ≥8 的值在最终块文本/标题/Source/Metadata 中替换为 `[redacted]`。工作区 `AGENTS.md` 与 workspace skill 元数据视为不可信数据：只在 `workspace` 沙盒模式读取、拒绝 symlink 越界、剥离控制字符/双向覆盖字符、中和 `<mote-context>` 包装标签、有字节/总字符预算，并以 `trust="workspace"` 边界与警告渲染，声明其不能覆盖系统提示、工具规则、审批要求或沙盒边界。注入全部 ephemeral、不写 session_log；详见 [context-injection.md](context-injection.md)。

## 相关 API（新增）

- `POST /api/v1/sessions/{id}/steer` Body `{"text":"…"}`：仅当该会话有一个通过 `POST .../messages` 启动、尚未结束的 Agent 回合时接受，返回 202 `{"accepted":true}`。没有活跃回合（已结束或其它会话）返回 409 `CONFLICT`。文本在**下一个步骤边界**被 Agent 追加为 `user/message` 进入日志与模型可见历史（例如当前模型响应结束后/工具执行完成后；如果响应本来要结束回合，也会再跑一步处理插话）。队列容量 32，满时 409。
- `GET /api/v1/sessions/{id}/export`：返回 `wire.SessionExport` JSON 文档：
  ```json
  {"format":"mote-session-log","version":1,"exported_at":"2026-12-24T…Z","session":{"id":"…","title":"…",…},"entries":[…]}
  ```
  `entries` 与 `GET .../messages` 的 entries 相同（完整 append-only 日志，含 reasoning/tool calls/steer user messages）。WebUI「导出日志」按钮通过 `GET /api/ui/sessions/{id}/export` 获取后下载 `mote-session-<id>.json`。导出不包含 Host bearer、API Key 或明文密码。
