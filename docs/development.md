# 开发

## 环境与命令

需要 Go 1.26 或更高版本；生产构建不需要 CGO。

```sh
go build -o mote ./cmd/mote
go vet ./...
go test ./... -count=1
```

仅用标准库与纯 Go 依赖（`modernc.org/sqlite`；交互终端的 raw 模式/窗口尺寸用 `golang.org/x/sys`；CLI Markdown 的 HTML 中间层用 `github.com/yuin/goldmark` 与 `golang.org/x/net/html`；shell 输出 `encoding` 解码用 `golang.org/x/text` v0.27.0，由 x/net v0.42.0 的模块图要求；v0.25.0 不满足该最低版本）。可验证无 CGO 构建：

```sh
CGO_ENABLED=0 go build -o mote ./cmd/mote
```

可读应用版本默认 `0.2.0-dev`，可在链接时覆盖：

```sh
go build -ldflags "-X github.com/qeggs-dev/mote/internal/version.App=0.2.0" -o mote ./cmd/mote
```

协议版本是源码中的 `internal/version.Current`（当前 `0.2.0`）；改动 HTTP 语义时同步更新它和协议文档。

## 包布局

| 包 | 职责 |
|---|---|
| `cmd/mote` | 入口：信号上下文、错误 JSON、退出码 |
| `internal/app` | flag 解析与 `--role` 模块分发 |
| `internal/starter` | 预检编排、令牌、环境净化、Host/Client 监督与关停 |
| `internal/host` | Host 生命周期、就绪消息、HTTP API、配置/会话/对话路由、Agent 装配 |
| `internal/clientcli` | CLI Client：启动配置摘要、命令解析/渲染、配置/会话/聊天/状态命令；TTY 上默认的对话优先全屏 prompt（键解码、多行编辑缓冲、NORMAL 模态状态机、ANSI 渲染、终端 raw/恢复） |
| `internal/clientweb` | WebUI Client：回环服务、cookie/CSRF 校验、浏览器 API、内嵌 HTML/JS/CSS |
| `internal/apiclient` | Host HTTP 客户端：握手、状态、配置、会话、对话、SSE 流式对话 (`SendMessageStream`)、错误映射 |
| `internal/store` | SQLite 独占打开、schema v1→v2→v3→v4 迁移、append-only `session_log`/设置/`shell_logs`/`memories` 存取、model-visible 投影 |
| `internal/preflight` | Starter 的只读数据库检查包装 |
| `internal/version` | 可读版本与协议三元组、兼容规则 |
| `internal/failure` | 稳定错误码、错误信封与解析 |
| `internal/auth` | 临时令牌、Bearer 解析、常数时间比较 |
| `internal/childenv` | 去掉继承的 `MOTE_*` 再写入本次覆盖 |
| `internal/wire` | HTTP 与就绪握手的 JSON 类型（含 ApprovalRequest/Response/Decision） |
| `internal/approval` | 每回合审批 Gate（唯一 id、只接受一次、ctx 取消、Close）、`Request`/`Approver` 与 context 绑定 |
| `internal/workspace` | Workspace 规范化、`Within`（Windows 大小写不敏感 + Rel）、symlink 感知的 `Resolve`、`Mode`/`Access`/`Accessor` 动态沙盒状态；**阶段 29–37 OS 边界**：`osboundary*.go`（Windows WRITE_RESTRICTED 受限令牌 + 写能力 SID + Low integrity、Linux Landlock helper、能力错误与测试模拟） |
| `internal/llm` | Provider 无关的 Message/ToolCall/ToolSpec/Request/Response/Provider 接口、StreamEvent/StreamingProvider 与 ChatStream 回退 |
| `internal/sse` | 共享 Server-Sent Events 读取器（任意分块、CRLF、注释、多行 data；供 LLM Provider 与 apiclient 使用） |
| `internal/llm/openai` | OpenAI 兼容 `/chat/completions` 非流式实现 + SSE `ChatStream`（`stream_options` 400 重试、忽略 stream 的 JSON 响应降级）；解析 `reasoning_content` 到 `llm.Message.Reasoning`（不回传） |
| `internal/llm/anthropic` / `internal/llm/gemini` | Messages / generateContent 非流式 + SSE 流式（详见 `docs/streaming.md`） |
| `internal/llm/modellist` | 模型目录发现共享 helper：GET、重定向拒绝、错误 body 截断/脱敏、排序去重；三个 Provider 的 `ListModels` 各自实现 URL 拼接/默认头/分页 |
| `internal/sessionlog` | 日志事件结构、类型校验与 model-visible `ModelMessages` 投影 |
| `internal/tool` | `Tool` 与 `Registry` 接口；必填 `description` 校验（非空、单行、≤500 字符） |
| `internal/tools/files` | 文件读取（1-based 行分片）/写入（原子覆盖与 `append` 分片）/编辑工具；`writeMu` 串行化读改写；Workspace 内直接执行，普通外部直接 sandbox denied；`*_elevated` 审批后无沙箱共享实现 |
| `internal/tools/search` | `glob` 文件名搜索与 `grep` RE2 内容搜索：glob/doublestar 子集、symlink 不跟随、跳过规则、limit/扫描上限与截断标记；普通外部起点直接 sandbox denied；`glob_elevated`/`grep_elevated` 审批后无边界 |
| `internal/tools/shell` | `shell` / `shell_elevated`：普通 workspace shell 经 OS 边界（Windows WRITE_RESTRICTED 受限令牌 / Linux Landlock helper）执行并在能力不可用时 fail-closed；schema（含 `encoding`，缺省 `utf-8`）、Windows PowerShell 5.1 后端（`-EncodedCommand` 包装、退出码、`[Console]::OutputEncoding`/`SetOut` 编码设置）、Unix `/bin/sh -c` 不变、`golang.org/x/text` 编码解码为 UTF-8、`timeout_seconds` 1..300/默认 30 与 Job Object 进程树、普通 PowerShell 感知静态扫描命中即拒、elevated 审批后无扫描，共用执行、每流 4 MiB 原始字节捕获/64 KiB UTF-8 预览/进程树清理、环境净化、`shell_logs` 持久化 UTF-8；`read_shell_log` 分页读取 |
| `internal/tools/memory` | `memory_write/search/read/list` 有限记忆工具：schema、tags 规范化、摘要、参数化 LIKE 搜索（无任意 SQL） |
| `internal/tools/subagent` | 一跳 `subagent` 工具的 schema、参数校验与 Host 注入的同步回调（子代理仅四个文件工具） |
| `internal/tools/title` | `title` 工具：schema、标题校验（非空、单行无控制字符、≤120 rune）、错误文本；Host 用闭包绑定当前 session id（不暴露 session 参数） |
| `internal/contextinject` | 请求级上下文注入：Provider/Registry/Pipeline、内置 kinds（agent-instructions/runtime-context/time-context/tool-guidance/memory-guidance/system-reminder/skill-catalog）、清理/脱敏/去重/预算/诊断 |
| `internal/agent` | 带工具调用的有界 Agent 循环、系统提示与 `Options.ContextInjector` 接入、usage 累计、上下文预算/自动压缩；内存 `Registry`；`Options.TaskPool` 时所有非控制工具调用经任务池提交并隐式等待 |
| `internal/tasks` | Host 级有界任务池：Submit/Wait/Snapshot/Snapshots/Cancel/Shutdown，queued/running/终态，并发/队列/保留上限、嵌套调用不另占槽 |
| `internal/tools/taskpool` | 五个任务控制工具 `async_run`/`wait_task`/`task_status`/`task_list`/`cancel_task` 的 schema、校验与格式化 |
| `internal/mcp` | MCP stdio 客户端库（尚未接入 Host） |
| `internal/e2e` | 构建真二进制的端到端测试 |

## 测试

- 各包单测用 `t.TempDir()` 构造独立数据库与临时目录；不读取用户真实数据。
- `internal/store` 有跨进程独占锁测试（测试二进制自身作为 helper 子进程）和 schema v1→v4 / v2→v4 / v3→v4 迁移测试（含旧 messages → session_log 转换、append-only 触发器、v3→v4 新表创建与失败回滚、v4 表的列/索引）；`store_v4_test.go` 覆盖 `shell_logs`（BLOB 字节往返、布尔/时间/limit/list/重开持久化）与 `memories`（创建/读取/搜索/列表、大小写、多词 AND、`%`/`_`/`!` 字面转义、SQL 样式输入不执行、重开持久化）；`internal/sessionlog` 独立测投影。
- 会话日志与模型可见性：`internal/agent` 的新增测试证明 reasoning 会被写入日志但不会进入下一次 Provider 请求；`internal/llm/openai` 测 `reasoning_content`/`reasoning` 捕获和不回传；Host 测试检查 `messages` 与 `entries` 同时返回且 reasoning 不在 messages 里。
- `internal/llm/openai` 用 `httptest` 假 OpenAI 服务验证请求形状、tool_calls 解析、错误与取消；另有 5 组 usage 缓存字段用例（DeepSeek 顶层命中、OpenAI `prompt_tokens_details.cached_tokens`、同时出现、零命中、无缓存字段）。
- `internal/agent` 用 fake Provider + fake Store + fake tool 覆盖纯文本、工具调用、错误恢复、MaxSteps、usage（含 cache_hit_tokens 累计与 provider 调用 duration_ms 记录）、日志事件顺序、reasoning 投影排除与 `Purpose:` 前缀。
- `internal/tool` / `internal/tools/files`：每个文件工具的 schema、描述校验（缺失/空白/控制字符/超过 500 rune 拒绝且无文件副作用）及正常调用均测试。
- `internal/mcp` 用 helper 子进程模拟 MCP server；不访问网络。
- `internal/host` 的 `TestAgentSessionEditsWorkspaceFile` 用 `httptest` 假 OpenAI 服务驱动完整 Host API 并实际修改临时目录中的文件；假响应含 `reasoning_content`，断言完整日志 `entries` 与不泄漏 reasoning 的 `messages`。
- `internal/clientweb`：cookie 登录/CSRF/XSS、浏览器 API 全流程、静态资源（含 `/assets/i18n.js`）、`Run` 的 URL 打印与停止；日志渲染测试检查工具调用+结果在同一折叠、思维链单行预览（换行扁平化、超宽省略）及展开多行原文、单调直角卡片、description 操作描述展示与旧数据回退、底部统计栏的聚合/格式化/语言切换断言；`i18n_test.go` 校验 12 语言、key/占位符一致性、别名/优先级/持久化与 Node DOM 语言切换。
- `internal/e2e` 的 `TestMain` 在 Go 临时目录编译一次 `./cmd/mote`；现有测试含 CLI 全链路、预检失败、锁竞争、同 cwd 多数据库，`TestAgentEditsWorkspaceFileThroughCLI`（真实二进制 + CLI + 假 Provider → `edit_file` 改写文件，模型可见 4 条消息 + 5 行完整日志且 reasoning 不进入请求）和 `TestWebUIBrowserAPIDrivesRealHostAndEditsFile`（真实 Host 进程 + WebUI 浏览器 API + 假 Provider → 编辑文件，校验 entries、cache usage、duration_ms 与统计栏 DOM 数值）。
- 可选真实浏览器冒烟：设置 `MOTE_EDGE_PATH`（以及可选的 `MOTE_WEBUI_SCREENSHOT`、`MOTE_EDGE_FORCE_DARK=1`）后只跑该测试；默认测试不依赖浏览器，未设置时该分支不执行。`internal/clientweb/theme_test.go` 校验 DSH 亮白/暗色 token 与旧暖色不得回归。
- 阶段 8：`internal/llm/anthropic` / `internal/llm/gemini` 用 httptest 测多协议请求/响应/工具调用/thinking/usage cache；`internal/store/encrypt_test.go` 测加解密往返/错密码不改文件/重复加密；`internal/host` 测 config 新字段验证、密码锁定/解锁（含模拟重启与真正 `Run` 加密库启动）、Host 退出重加密、steer 队列/409、Session Log 导出；`internal/clientweb/settings_runtime_test.go` 的 Node mock DOM 覆盖设置保存、主题、锁定屏、插话与导出。
- 阶段 9：`internal/clientcli` 的 `keys_test.go` / `buffer_test.go` / `vim_test.go` / `vim_render_test.go` / `paste_test.go` / `vim_integration_test.go` 覆盖 ANSI/CSI-u 键解码（含 Shift+Enter、Ctrl+J、bracketed paste）、多行编辑/词移动/折行、模式切换、`/` 命令 vs 对话路由、历史与草稿找回、Ctrl+C/D、思考中中断、斜杠补全、快捷键帮助、状态行渲染与窄终端、滚动、非 TTY 回退和 TTY 检测；`internal/app` 与 `internal/starter` 测 `--cli-vim` flag、MOTE_CLI_VIM 环境变量传递。设计细节见 `docs/cli.md`。阶段 10 增补的 `colon_test.go` / `tools_test.go` 覆盖 NORMAL `:` 命令路由、`:export` 与 :sessions/:new/:use/:history 集成、工具条目默认折叠、`:expand`/`:collapse`/`:toggle`/`:tools`、20k 结果截断、编号跨轮稳定和滚动联动。
- 自动上下文压缩与每模型设置：`internal/sessionlog` 测新握手投影（User summary -> assistant ack -> User `Continue the task.` -> kept tail -> 后续）、`kept_messages`、旧无 `compaction_prompt` 边界兼容、普通 system 不重置、默认去 reasoning 与 `ModelMessagesWithReasoning` opt-in；`internal/store` 测边界元数据/tail 持久化并保留完整旧日志；`internal/agent` 用 fake Provider/Store 测默认 100 条保留（含 100 边界落 tool 组中向前扩展拥有者 assistant 的完整配对）、`keep_recent=0/2/50`、安全后缀/孤立 tool/不完整配对回退、新 Agent 重载投影一致、摘要与 ack 的真实调用/失败/空/取消不写边界、handshake 后继续工具循环、旧摘要失败路径、无 usage fallback、近上限剪裁、tail 超限明确报错、多次压缩取最新边界、每回合 4 次压缩防循环、`send_reasoning` 多轮/工具/toggle/压缩后重放与始终脱敏的默认请求；`internal/llm/*/send_reasoning_test.go` 做 OpenAI wire `reasoning_content`、Anthropic assistant text block、Gemini `thought:true` part 的 payload 断言和默认关闭不重放。`internal/host/context_settings_test.go` 覆盖 per-model 持久化、切换独立、省略/null 保留、limit/threshold/keep/send_reasoning 校验、默认 128000/96000/100/false、阈值 0 自动 75%、env 逐字段回退与优先覆盖、PUT/GET/buildAgent 接线；`budget_test.go`/`subagent_test.go`/`send_reasoning_test.go` 用 httptest 假 OpenAI 服务验证 env 回退、显式预算覆盖、父/子继承压缩与 `SendReasoning` 的 payload；`internal/starter` 测 env 白名单透传。
- SubAgent：`internal/tools/subagent` 测 schema 必填 `description`/`prompt` 与可选 `name`、R-005 `description` 语法/长度/控制字符、prompt 空/类型错误、name 单行/64 rune 上限、title 生成、回调参数与错误/session id 校验；`internal/host` 用 httptest 假 OpenAI 服务测父 `subagent` tool_call → 独立子 session 用新上下文做一次 `read_file` → 子报告回父 → 父 final；并断言父子日志独立、子标题 `Subagent: note-reader`、子工具集仅四个文件工具、子上下文无父消息、父 usage 不含子大额 usage、子失败变成带 Purpose 的 tool error 且父恢复、子继承压缩/send_reasoning 预算并在子回合生成 compaction 握手边界。`internal/clientweb` 的 API/DOM/i18n 测试覆盖 WebUI 三个 context 数字输入 + `send_reasoning` 开关的默认值/回填、payload、校验、按模型省略未改字段与互不影响。
- title 工具（阶段 19）：`internal/store` 的 `UpdateSessionTitle`/`NormalizeSessionTitle` 测试标题 trim、UTC RFC3339Nano `updated_at` 刷新与排序、空/控制字符/121 rune 拒绝、非法标题不改库、缺 session 返回 `NOT_FOUND`；`internal/tools/title` 测 schema（required 为 `description`+`title`、`additionalProperties:false`、无 `session_id`）、有效调用结果与被绑定 session 的 Store 调用、缺/空/非字符串/控制字符/超长错误、额外 session 字段不能换目标、nil store/空绑定/ctx 取消与 Store 错误；`internal/host/title_tool_test.go` 用假 OpenAI 驱动真实回合验证标题工具经 TaskPool 前台任务更新**当前** session、其他 session 未动、`Purpose:` 结果与 tool/result 日志（不新增事件类型）、无效标题成为 `is_error` 且不改库、子代理 registry 仍只有四文件工具（无 title）、`async_run(tool:"title", ...)` 排队到原回合结束后由另一 session 的 `wait_task` 等待仍只改发起会话；`internal/contextinject/builtin_test.go` 测父工具列表含 title 时出现引导而子代理/仅 title 列表按 Tools 裁剪；`internal/clientweb/settings_runtime_test.go` 新增 DOM 场景验证非流式响应与流式 done 后 `loadSessions()` 刷新侧栏新标题并保留当前选择、输入草稿与滚动位置，审批流完成后同样刷新。
- 阶段 13（Workspace / 审批 / shell）：`internal/approval` 测 Gate 阻塞/批准/拒绝/取消/Close/过期 id/并发只接受一次/ErrBusy/id 唯一；`internal/workspace` 测 Canonical、前缀 sibling、Windows 大小写、symlink、缺失尾部；`internal/tools/files/approval_test.go` 测外部读写编辑 list 的审批、拒绝无副作用、内部绝对/`..` 免审批、symlink 逃逸、取消、审批期间目标变更；`internal/tools/shell` 测 schema/描述、内部命令免审批、外部路径/cwd/`..`/env/`~` 审批、拒绝不执行、超时杀进程树、大输出截断、`MOTE_*` 环境剥离、lexer 与扫描器（含 `cd` 追踪、symlink、URL/开关/设备白名单）；`internal/host/approval_test.go` 用 httptest 假 OpenAI 驱动真实挂起的 SendMessage：GET pending、错误 id 409 且 pending 保留、批准后完成、拒绝 → is_error 工具结果且模型可继续、取消清 pending、shell 内外链路、子代理审批只显示在父会话、status.workspace；`internal/apiclient/approval_test.go` 测 Get/Decide/context 取消/ApprovalContext 超时；`internal/clientweb/approval_proxy_test.go` 测代理路由/CSRF/400/409/502/无 cookie/status.workspace，`settings_runtime_test.go` 的 Node DOM harness 新增两段审批卡片真实 app.js 场景（含提交中禁用与不重复 POST、409 stale、500 可重试、poll 瞬断恢复），`approval_runtime_test.go` 做静态 markup/CSS/i18n 断言并重跑 harness；`internal/clientcli/approval_test.go` 测 y/yes/n/no 大小写、非法输入、审批模式渲染/小终端、Ctrl+C/Esc 取消、poll/决定状态机、重复 Enter；`approval_line_test.go` 用阻塞 SendMessage 的假 Host 跑真实 line-mode（非法→合法、拒绝、多审批、poll 失败重试、EOF 取消、无审批回归）；`internal/app`、`internal/starter` 测 `--workspace`。设计见 [workspace-approval.md](workspace-approval.md)。
- 阶段 12A（工具扩展）：`internal/tools/shell/log_test.go` 测 read_shell_log schema/校验/错误 id、shell 成功/非零退出/超时/ctx 取消/预览截断/捕获上限仍保存 stdout+stderr 分离日志、保存失败不吞输出、分页/both/offset 越界/limit 上限；`internal/tools/search/search_test.go` 测 glob 的 `**`/`*`/basename/排序/path/limit/扫描上限/跳过目录/symlink 不跟随、grep 的 RE2 格式/字节列/大小写/include/limit/二进制/超大文件/超长行/摘要窗口/无匹配/无效正则、外部路径审批与 include 不越界；`internal/tools/files/files_chunk_test.go` 测 read_file 行范围/头部/total_lines/next_offset/byte_limit/CRLF/无尾换行/空文件/越界错误/大文件分页/与 edit_file raw 兼容、write_file append 创建/覆盖/权限/并发不丢块/外部审批；`internal/tools/memory/memory_test.go` 测四个记忆工具 schema/描述/校验/摘要上限/搜索字面转义/无 SQL 注入/重开持久化；`internal/host/tools_expansion_test.go` 用 httptest 假 OpenAI 驱动真实 Host 回合串起 glob→grep→read_file 分片→write_file append→shell→read_shell_log→memory_* 并跨 session 召回，核对 SQLite 中 shell_logs/memories。文档见 [tools.md](tools.md)、[memory.md](memory.md)、[database.md](database.md)。
- 阶段 14（全流程流式，默认开启）：`internal/llm/{openai,anthropic,gemini}/stream_test.go` 以 httptest 假 SSE 服务覆盖 reasoning/text/tool 参数分片拼接、usage/finish_reason、任意分块/CRLF/注释、错误帧与脱敏、断流、ctx 取消、emit 错误；OpenAI `stream_options` 400 回退与 JSON 响应降级；非流式请求仍不带 stream 字段。`internal/agent/streaming_test.go` 覆盖 fake streaming provider 的事件顺序（step/tool 生命周期）、无重复/丢失、与非流式结果相等、Chat-only 自动回退、`Streaming=false` 只调 Chat、压缩用 ChatStream 但摘要/ack 的思考与正文不外泄。`internal/host/stream_test.go` 覆盖 SSE 端点 headers/事件/done 完整响应、旧端点强制同步 JSON、默认与 per-model streaming 开关/切换/省略保留、Provider 错误成为 error 事件、客户端断开取消上游并注销 active turn。`internal/apiclient/stream_test.go` 覆盖分块读取、done、error、非 2xx、EOF before done、回调错误、取消。`internal/clientweb/stream_api_test.go` 与 `settings_runtime_test.go` Node DOM harness 新增 4 个流式场景（共 12）与 12 语言 i18n；`internal/clientcli/stream_test.go` 覆盖 ANSI 无 ESC 增量、`[thinking]`、done-only 回退、错误、streaming=false 旧端点，以及 TUI `applyStreamEvent`/live 渲染/done 收敛/取消/错误/陈旧事件。文档见 [streaming.md](streaming.md)。
- 阶段 13（上下文注入）：`internal/contextinject` 单测覆盖 Registry 注册/禁用、确定性排序/tie-break/去重、总预算/单块预算、错误与 panic 隔离、环境 panic、诊断观察者、块校验（durable fail closed）、控制字符清理与 wrapper 中和、secret 脱敏（Metadata/诊断不泄漏）、内置 runtime/time/agent-instructions/tool-guidance/memory-guidance/system-reminder/skill-catalog 与 Tools 过滤；`internal/agent/context_injector_test.go` 验证注入位于系统提示后/历史前、逐步骤刷新并传 tools、不写日志/投影、计入上下文预算（超限不调用 Provider）、非法注入被拒；`internal/host/context_injection_test.go` 用 httptest 假 OpenAI 验证逐请求注入与 time 刷新、entries/messages 不含注入、defaultSystemPrompt 精简、pending→workspace→none 动态切换、compaction 握手后注入恰好一次、subagent 同管线且文件工具裁剪、自定义 Provider 注册/注销、secret 不泄漏；`internal/llm/anthropic|gemini/injection_test.go` 验证注入 system 消息被提升到顶层 system 而不占对话 turn。设计见 [context-injection.md](context-injection.md)。
- 阶段 16（WebUI 标签页 / 模型列表 / Markdown / CLI 默认语言）：`internal/host/models_test.go` 用 httptest 假 models 端点覆盖 OpenAI/Anthropic/Gemini 的 URL、鉴权头、分页、排序去重、空列表、无效 JSON、非 2xx 脱敏、超时（`api.modelsTimeout` 可缩短）、保存 key 复用/协议或 base 不匹配拒绝；`internal/llm/modellist/modellist_test.go` 覆盖错误脱敏/排序去重/拒绝重定向；`internal/llm/{openai,anthropic,gemini}/models_test.go` 固定 base URL 规则。`internal/clientweb/models_proxy_test.go` 覆盖 `POST /api/ui/config/models` 转发、cookie/CSRF、400/502/504/423 映射与 key 脱敏；`internal/host/cli_language_test.go` 与 `internal/clientweb/cli_language_test.go` 覆盖全局 `cli_language` 默认/规范化/非法 400 无部分写入/省略保留/仅语言 PUT/代理往返；`internal/clientweb/markdown_test.go` 的 Node DOM harness 覆盖 Markdown 语法、安全 URL、raw HTML 不成为元素与未闭合输入；`webui_polish_test.go` 静态固定标签页 ARIA/键盘/模型选择器/CLI 语言/CSS/i18n。`settings_runtime_test.go` 的 Node harness 场景数现为 16：新增标签页切换与键盘/未保存值/隐藏标签保存/Esc、模型列表 loading/成功点选/失败脱敏/超时/空/重试/复用 key/关闭失效，以及流式 Markdown 增量→done 收敛、title 工具修改后发送完成时侧栏标题刷新（非流式/流式 done，保留选择/草稿/滚动并兼容审批流）。
- 阶段 25（Windows PowerShell shell、encoding 与 timeout_seconds）：`internal/tools/shell/encoding_test.go` 覆盖规范名/别名（大小写、`_`/`-`/空格不敏感；utf-8/utf16le/unicode/utf-32/ascii/latin1/windows-1252/gbk/gb2312/gb18030/big5/shift_jis/sjis/euc-jp/euc-kr 等）、x/text 解码与 BOM 优先级、ASCII/UTF-16 截断替换、`utf8Prefix` 不切 rune、普通与 elevated schema 的 `encoding`、非法名字在审批/启动前失败且无 marker、默认 UTF-8 中文日志可由 `read_shell_log` 读回、显式各编码解码（Windows 实跑 PowerShell `Write-Output`/`[Console]::Error.WriteLine`；Unix 用 `cat` 喂原始字节）、GBK 日志按 UTF-8 存入 `shell_logs`、preview 截断保持合法 UTF-8；`internal/tools/shell/powershell_test.go`（`//go:build windows`）覆盖 argv 前缀与 `-EncodedCommand` 的 UTF-16LE 解码、wrapper 设置编码/`SetOut`/`SetError`/LASTEXITCODE、base64 UTF-8 命令载荷、超长命令清晰拒绝、多行/单双引号/反引号/Unicode、`exit N`、最后原生命令退出码（含后续 cmdlet 不覆盖 `$LASTEXITCODE`）、显式 `$LASTEXITCODE`、`throw`/语法错误退出 1 与普通文本错误、cmdlet 失败 `$?` 退出 1、timeout 4s 与 ctx 取消杀嵌套 `powershell.exe`（child-ready.flag/child-marker.txt 证明子树被杀）；`internal/tools/shell/scan_test.go` 覆盖 PowerShell lexer（反引号转义、单引号 `''`、双引号 `""`/反引号转义、`; | && || &`、`{}`/`()`、注释、字面 `$` vs 展开）与扫描 finding（`$env:*`、`${env:*}`, `$HOME`、home/profile 自动变量、`~`、盘符/UNC/`..`、`Set-Location -Path` 追踪、`popd`/`Pop-Location`、`$()` 子表达式、`&` 调用），普通 PowerShell 命令不误报；既有 shell/log/elevated/host/taskpool 测试的 Windows 命令改为 PowerShell 等价（Unix `/bin/sh` 命令不变）；`internal/contextinject` 的 `DefaultShell("windows")` 改为 PowerShell argv 描述并测 runtime-context。
- 测试里的错误码断言用 `failure.CodeOf`；不要匹配 message 文本。

## 加入新的角色模块

1. 新建 `internal/<name>`，暴露 `Run(ctx context.Context, opts Options) error`，错误用 `failure.Code`。
2. 在 `internal/app/app.go` 的 `switch *role` 中添加分派，并在 README/协议文档记录该角色。
3. 若需要启动参数，由 Starter 在明确的路由表里只传该角色需要的参数；令牌类信息只走环境变量，不进 `argv`。
4. 同步添加该模块的单测；涉及完整进程启动行为的，在 `internal/e2e` 增加测试。

## 新增工具

实现 `internal/tool.Tool` 的两个方法：`Definition() llm.ToolSpec` 与 `Execute(ctx, json.RawMessage) (string, error)`。在 Host 的 `buildAgent` 中用 `agent.NewRegistry(...)` 注册（当前父 Agent 共 26 个工具 = 14 个普通（含仅绑定当前会话的 `title`）+ 7 个 elevated + 5 个任务控制；子代理仍只拿四个普通文件工具（无 elevated），若要扩展子代理需同步 `subagent_test.go` 与文档），把 `description` 放进 schema 的 `required` 并在 `Execute` 开头调用 `tool.RequireDescription`，同时把工具实现的行为、参数与边界补进 `docs/tools.md` 和单测。新增持久化能力时通过 Store 方法注入（如 `shell.NewWithLogStore`、`memory.New`），不要在工具里自己打开数据库或执行模型拼接的 SQL。

普通沙盒工具对 Workspace 之外的访问直接返回 `sandbox denied: ... outside workspace ...`（不调用 `approval.Ask`），并提示对应的 `*_elevated` 工具；需要访问 Workspace 之外的显式 elevated 工具必须调用 `approval.Ask(ctx, approval.Request{...})`（从回合 context 取 gate，Tool/Action/Reason 明示 elevated/unsandboxed），不要自己绕过审批；没有 approver 时要失败关闭，拒绝/取消不执行。`none` 模式下 elevated 直接执行（仍走同一共享实现）。不得在 shell 子进程环境里保留 `MOTE_*`/token（用 `childenv.Sanitized`）；elevated shell 必须复用普通 shell 的捕获/日志/超时/取消/清理。

## 新增上下文注入 Provider

实现 `contextinject.Provider`（或 `contextinject.ProviderFunc{ProviderID, Func}`），在 Host 的 `a.contextRegistry` 上 `Register`；每个 block 填 `Kind`、`Source`、`Text`、`Priority`，来自工作区文件的文本用 `TrustWorkspace` 并自行截断。Provider 出错/panic 会被 Pipeline 隔离为 Diagnostic，不影响请求；不要读 secret 或写 session_log（所有内置块都是 ephemeral）。不新增 schema/迁移；若需要持久上下文，先设计 `sessionlog` 事件/投影。用固定 `Clock`/`Environment` 的 Pipeline 单测，再加 Host httptest 断言 Provider 请求里的 `<mote-context>` 消息。完整扩展步骤、排序/预算/安全边界见 [context-injection.md](context-injection.md)。

## 设计约束

- 模块化优先、同步单元测试（项目内规范）。
- 不引入 CGO、不引入 Web 框架；路由用 `net/http`。
- 所有状态写入都由 Host 执行；Client 无状态、只走 HTTP。
- 启动预检只读；任何写 schema 的动作在 Host 取到独占锁后进行。
- 不设置密码时数据库和 Key 按设计为明文（删除数据库文件仍清空全部）；只有用户显式设置 Host 密码后才在锁定/正常退出时加密整个数据库文件（`internal/store/encrypt.go`，AES-256-GCM + PBKDF2），不要改成默认隐式加密。

## 阶段 12B（任务池与 Workspace 沙盒同意）测试

- `internal/tasks/pool_test.go`：并发上限/排队/队列满、ID 唯一、Wait 超时后再等、幂等重复 Wait、取消 queued/running、终态 Cancel no-op、未知 id、后台任务跨调用方取消、前台跟随取消、嵌套提交不死锁、Shutdown 全取消、保留上限、panic 转失败、并发提交/取消。
- `internal/tools/taskpool/taskpool_test.go`：五个工具 schema（`description` 必填、`additionalProperties:false`、`timeout_seconds` 边界、`arguments` 示例）、缺 description 拒绝、元工具递归 target 拒绝、未知工具/参数错误、async_run→wait_task 目标结果与 `Purpose:` 行、超时仍 running、失败/取消错误、task_status 摘要、task_list 排序/session 过滤/limit、cancel_task、nil pool。
- `internal/host/taskpool_test.go`（httptest 假 Provider 驱动真实回合）：`async_run(shell)` 跨回合继续并 `wait_task` 取回结果、同一回合 `wait_task` 期间 `async_run(shell_elevated)` 审批通过、回合结束 gate 关闭后后台任务失败而非挂起/绕过（wait_task 为 is_error）、task_status/cancel_task（杀长 shell）/wait_task cancelled/task_list、关闭 Host 存储时取消后台任务、HOST 环境配置、普通 foreground 调用也留任务记录、控制工具错误。
- `internal/host/sandbox_test.go`：`resolveSandboxStartup`、status `sandbox_mode`、pending→批准→workspace→普通内部读免审批、普通外部读直接 sandbox denied、`read_file_elevated` 才弹审批并读到外部文件、pending→拒绝→none（触发调用即越界、后续 shell/write_file 免审批）、无 approver fail closed、持久化/重启（workspace/none/显式 flag 覆盖）、pending 下 memory 工具不被阻塞、显式有效 workspace 免同意。`internal/host/sandbox_elevated_test.go`：pending 下 elevated 先 consent，批准后仍需第二次 elevated 审批；拒绝 consent→none 直接执行；无 approver fail closed。
- `internal/tools/{files,search,shell}/sandbox_mode_test.go`：none 模式下普通与 elevated 越界读写/编辑/搜索/shell 无审批，pending 模式 fail closed，workspace 模式普通工具越界直接 sandbox denied。`internal/tools/shell/elevated_test.go`：elevated shell schema、审批拒绝/不可用/批准、cwd/env/tilde、none 免审批、日志/超时/截断/取消。
- `internal/clientcli/sandbox_test.go`、`internal/clientweb/sandbox_ui_test.go`、`internal/app`、`internal/starter`：CLI 启动//status 三种文案、WebUI 标记/i18n/状态代理字段、无效 `--workspace` 启动 pending、starter 不再注入默认 cwd、任务池 env 白名单。
- 文档：新增 [tasks.md](tasks.md)，更新 [workspace-approval.md](workspace-approval.md)、[tools.md](tools.md)、[protocol.md](protocol.md) 等。

## 阶段 29–37（OS 强制 Workspace 写边界）实现/测试说明

- 公共代码：`internal/workspace/osboundary.go`（能力错误/测试模拟/helper 协议/缓存）、`osboundary_linux.go`（Landlock ABI 探测/规则集、helper 自限、shell helper `syscall.Exec`）、`osboundary_other.go`（unsupported fail-closed）；`internal/host/os_sandbox.go` 包装普通 files/search helper；`internal/tools/files`/`search` init 注册 helper 入口。
- **Windows 后端（阶段 37，取代 AppContainer）**：`osboundary_windows.go` 用 `CreateRestrictedToken(DISABLE_MAX_PRIVILEGE|WRITE_RESTRICTED)`，restricting SIDs=`[logonSID, Everyone, workspaceWriteSID]`；workspaceWriteSID 为按规范 Workspace 路径 SHA-256 派生的 `S-1-5-21-...` 写能力 SID；直接 Win32 ACL API（`GetNamedSecurityInfoW`→清 `INHERITED_ACE` materialize→`SetEntriesInAclW`→自相对 SD→`SetFileSecurityW`）只给 Workspace 根及已有后代（跳过 symlink）F ACE，根与目录带 OI|CI；`SetTokenInformation(TokenIntegrityLevel)` 降 Low，并用 `AddMandatoryAce`+`SetFileSecurityW(LABEL_SECURITY_INFORMATION)` 给 Workspace 树加 Low no-write-up 标签；扩展 TokenDefaultDacl；helper/shell 用 `SysProcAttr.Token` 启动；helper 验证 `TokenRestrictedSids` 含 workspaceWriteSID。**不使用 AppContainer/icacls/祖先或卷根 ACL**。阶段 38 创建 token 后重新启用 `SeChangeNotifyPrivilege`（绕过祖先 traverse）；阶段 39 Windows helper 跳过 `filepath.EvalSymlinks`（其 normBase 用 FindFirstFile 列祖先求 list 权限），改用从 canonical root 逐组件 `Lstat/Readlink` 的 `resolveHelperCandidate` 保留 symlink 逃逸判定。**Windows 只强制写/删除；读、网络、进程可见性不限制**（Workspace 外读仍靠路径检查）。
- 历史（阶段 29–36 AppContainer 尝试）留作教训但已不在代码中：CreateAppContainerToken 第一参数为源令牌 HANDLE；AppContainer 祖先 traverse 与 SetNamedSecurityInfoW 继承重传播挂起；AccessCheck 需 impersonation token；最终卷根 D:\ 无 traverse 且不可改 DACL → 放弃。
- 默认 fail-closed：`workspace.GetOSBoundary(root)` 失败 → `workspace.SandboxUnavailableError(tool, err)` → 模型可见 `sandbox unavailable: OS-level workspace isolation ... fail closed ... NOT fall back to path checks ... <tool>_elevated ... no-sandbox`。`none`/elevated 语义不变。
- 测试模拟：Go 测试二进制默认 `OS_SANDBOX_TEST_MOCK=1` 走进程内模拟；生产二进制不自动模拟；e2e TestMain 显式继承；真实原语用 `OS_SANDBOX_REAL=1`。
- 测试：`internal/workspace/osboundary_test.go`（错误文案/模拟）、`osboundary_windows_test.go`（workspaceWriteSID 确定性/大小写与尾斜杠稳定/不同根不同 SID）、`osboundary_linux_test.go`、`internal/host/os_sandbox_test.go`（真实原语不可用环境 fail-closed）、`osboundary_smoke_test.go`：Windows 断言 Workspace 内读/写/新建/删除成功、外部写与删除被 OS 拒（不再断言外部读被 OS 拒）；Linux 额外断言外部读被拒。真实 smoke 命令见 [workspace-approval.md](workspace-approval.md) 阶段 29–37。
- 环境限制（诚实记录）：子代理在 DSH 外层受限沙箱，嵌套 `CreateRestrictedToken` 返回 `ERROR_INVALID_PARAMETER/ERROR_PRIVILEGE_NOT_HELD`，无法实测真实受限 token 后端；此前阶段 34 的 raw ACL 写曾影响测试机 `D:\Deepseek_Harness_Temp` 继承 ACE（阶段 35 起 materialize 修复，历史 ACL 需高权限恢复）。现已通过 Windows 构建、Linux 交叉编译、单测与模拟接线；**Lead 高完整性真实运行 `OS_SANDBOX_REAL=1 go test ./internal/workspace -run '^TestRealOSBoundarySmoke$' -count=1 -v` 已通过（阶段 43，Windows WRITE_RESTRICTED token，0.89s：内部读写删成功、外部写/删被拒、helper read_file=INSIDE-OK；outside read 按设计允许）**。Linux Landlock 未在本环境实机运行。
