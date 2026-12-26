# mote

一粒微尘，一个单可执行文件的 Agent 宿主。

mote 用 Go 编写：同一个二进制按 `--role` 参数加载 Starter、Host、CLI Client 或 WebUI Client 模块。工作目录里的 SQLite 数据库保存全部运行数据，Host 独占数据库并通过本机 HTTP 提供能力，Client 只负责用户交互。

## 当前能力

- 单一可执行文件；`--role` 选择模块，默认是 Starter。Host 成功就绪后会在控制台（stderr）打印一块 ASCII **MOTE** 字符画，stdout 仍只输出机器可读的 ready JSON 行。
- Starter 只读预检数据库（非 SQLite、版本不兼容、被占用等立即返回稳定错误码），再生成临时令牌并拉起 Host 与 Client。
- Host 独占 SQLite，公开 `GET /version`，其余接口要求 Bearer 令牌与协议版本头。
- **Agent 核心与多供应商**：OpenAI 兼容 `/chat/completions`、Anthropic Messages、Gemini generateContent Provider，受限的工具调用循环、会话持久化；Host 可保存多个供应商 profile（协议、base URL、模型、API Key、思考强度）并切换 active，旧单一配置自动迁移为 `default`，新回合使用 active；API Key 仅落库、永不回显。
- **CLI/TUI 与 WebUI 配置操作对等**：两者均可管理供应商（列出、新增、编辑/重命名、删除、切换 active）、设置全部模型/上下文/提示词/流式/语言选项、获取模型列表、设置或移除密码及锁定/解锁。CLI 全部在 `/config ...` 命令族（TUI NORMAL `:config ...` 使用同一 dispatcher），WebUI 对应「模型与连接」的供应商区与其余设置标签页；主题仅是浏览器本地偏好。详见 [docs/cli.md](docs/cli.md) 与 [docs/protocol.md](docs/protocol.md)。
- **APPEND_ONLY Session Log**：schema v4 把每一轮的事件追加到 `session_log`（思维链、assistant 内容、tool/call、tool/result、压缩摘要）；模型上下文只加载 model-visible 投影（默认不含思维链；可按模型开启 `send_reasoning` 回传），其余按需查数据库。
- **自动上下文压缩**：达到阈值时用当前 Provider 为旧前缀生成持久摘要，随后以 User 消息请求模型确认 "Got It" 并填入 User "Continue the task." 再继续任务；默认保留最近 100 条结构合法的消息（可在尾部回退到完整 tool 配对），旧日志 Append-only 保留。上下文上限 / 阈值 / 保留消息数 / 思维链回传都是**每个模型单独设置**（默认 128000 / 96000 / 100 / false），在 WebUI 设置页可调；`MOTE_CONTEXT_LIMIT_TOKENS`、`MOTE_COMPACT_AFTER_TOKENS` 作为未配置模型的环境回退，每回合最多 4 次压缩。
- **Workspace、沙盒拦截与提权**：`--workspace DIR` 显式指定沙盒；未设置/无效时首次 Workspace 工具调用前经审批 UI 询问是否用候选路径建立沙盒，拒绝则进入 **无沙盒模式**（CLI/WebUI 明确警示）。Workspace 内文件读写与 shell 自动执行，不逐次授权；普通 `list_dir`/`read_file`/`write_file`/`edit_file`/`glob`/`grep`/`shell` 越界时由沙盒直接返回 `sandbox denied`（不弹审批）。需要外部访问时改用对应 `*_elevated` 工具（如 `shell_elevated`）申请提权：审批通过后走另一条**无沙箱但功能相同**的路线（同样的输出/日志/超时/取消），拒绝则不执行。所有工具调用必须带 `description`；`subagent` 使用独立子 session、全新上下文，当前仅含沙盒内四文件工具。**阶段 29–37 起**普通 workspace 工具由真实 OS 原语在底层强制：Windows 用 DSH 式 `WRITE_RESTRICTED` 受限令牌 + Workspace 写能力 SID + Low integrity + 现有 Job Object（**只强制写/删除；读隔离仍在 Windows 上靠路径检查**，故意混淆的 shell 读外不受 OS 拒）；Linux 用 Landlock helper（读写白名单）。路径解析/shell 静态扫描只作早诊断；OS 原语不可用时默认 **fail-closed** 返回 `sandbox unavailable`（引导用户显式选 no-sandbox 或 elevated），不静默退回路径检查。Windows 受限令牌后端已由 Lead 在高完整性环境真实 smoke 验证通过（内部读写删成功、外部写/删被 OS 拒、helper read_file=INSIDE-OK；outside read 按设计允许）；Linux Landlock 尚未实机验证。实现/限制/smoke 命令见 docs/workspace-approval.md 阶段 29–39。
- **Shell 日志、搜索、分片 IO 与 SQLite 记忆**：`shell` 每次执行的 stdout/stderr 自动写入 `shell_logs` 表并返回 `shell_log_id`（`read_shell_log` 按 ID 分页查）；`glob` / `grep` 搜索路径与内容；`read_file` 支持 `offset/limit` 行分片，`write_file` 支持 `append:true` 原子分片追加；`memories` 表与有限记忆工具跨会话持久化（不暴露任意 SQL）。Windows 下 shell 执行后端为内置 Windows PowerShell 5.1（`powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand <base64 UTF-16LE wrapper>`，PowerShell 语法），Unix 仍为 `/bin/sh -c`；`shell`/`shell_elevated` 支持可选 `encoding`（缺省 `utf-8`；支持 UTF-16LE/UTF-16BE/UTF-32LE/UTF-32BE、GBK/GB2312/GB18030/Big5、Shift_JIS、EUC-JP/EUC-KR、Latin1/Windows-1252 等常见编码，仅用于把捕获的 stdout/stderr 解码为 UTF-8 后写入日志与预览，不影响 stdin），`timeout_seconds` 保持 1..300、缺省 30，超时/取消由 Windows Job Object 杀整棵 PowerShell 进程树。详见 [docs/tools.md](docs/tools.md)。
- **统一后台任务池**：普通工具调用经 Host 任务池提交并隐式等待；`async_run` 将任意普通工具作为后台任务并返回 `task_id`，用 `wait_task` 等待结果，另有 `task_status` / `task_list` / `cancel_task`。任务在 Host 进程内存中，可跨回合等待（需审批的调用应在原回合内等待），关机会取消未完成任务。
- **可扩展上下文注入**：请求前经 `internal/contextinject` Pipeline 收集按优先级排序且有字符预算的上下文块，以一条带 `<mote-context kind=...>` 标记的 system 消息紧跟顶层系统提示注入（不写日志/不进入用户历史）；内置 `agent-instructions`（Workspace `AGENTS.md`）、`runtime-context`、`time-context`、`system-reminder`、`tool-guidance`、`memory-guidance`、`skill-catalog`（`.mote/skills/*/SKILL.md` 元数据）；新 Provider 可注册扩展。
- **全流程流式输出（默认）**：OpenAI 兼容 / Anthropic / Gemini Provider 均支持 SSE 流式与非流式 `Chat`，Agent 实时发出文本/推理/工具步骤事件；Host 新增 SSE 端点 `/api/v1/sessions/{id}/messages/stream` 与 WebUI 同源代理，原同步 `/messages` 端点保持兼容。WebUI 与 CLI 默认增量显示并在 `done` 后按最终 entries 收敛；每模型设置 `streaming`（默认 true），可在 WebUI 设置页或 `/config set streaming` 关闭并回退整条非流式链路。
- CLI Client：默认在交互 TTY 上提供对话优先的全屏多行输入框（Enter 发送、Ctrl+J / Shift+Enter 换行、`/` 开头执行斜杠命令、Tab 补全与候选、`?` 快捷键面板、Thinking spinner 与中断）；Esc 进入 NORMAL 模态（类 Vim 键位：h/j/k/l、dd、yy/p、u…），NORMAL 按 `:` 可用 `:sessions`、`:new`、`:use`、`:history`、`:export [file]`、`:web`、`:config`、`:status`、`:version`、`:help`、`:quit` 等命令；工具调用与结果默认折叠为仅含编号、工具名与 description 的条目，用 `:tools` / `:expand` / `:collapse` / `:toggle` 查看或改变展开状态；默认交互输入框会把 assistant Markdown 渲染为 ANSI SGR（标题/粗体/斜体/下划线/删除线/blink/reverse/conceal/overline/行内代码/代码块/列表/引用/链接/分隔线/GFM 表格/安全内联 HTML 与 16/256/TrueColor 前景背景色等）；仅旧式无 ANSI Escape 的老终端兼容模式用 `--cli-mode=ansi`（或旧别名 `--cli-vim=false`）。CLI 忙碌期间若出现待审批请求，输入区会变成审批输入框，必须键入 y/yes 或 n/no（不分大小写，Enter 提交）；WebUI 的输入区则替换为审批卡片，有「审批通过」「审批拒绝」按钮。启动时摘要模型配置；`/config`、`/sessions`、`/new`、`/use`、`/history`、`/export`、`/web`、`/status`、`/version` 等命令与旧版一致；非 TTY 自动回退原有逐行界面。 新增 `--lang CODE` / `--language CODE`（默认 `en`，12 个 locale，`--help`/提示/错误/帮助面板/审批/streaming 状态均可切换）；也可用 SQLite 设置或 `/config set language CODE` 固定默认语言（优先级：flag > `MOTE_CLI_LANG` > DB `cli_language` > `en`）。 `/sessions [page|next|prev]` 分页列出会话（每页 10 条、编号从 1 开始），`/use <当前页编号|#编号|SESSION-ID>` 可切换当前页对应会话；交互式 Markdown 先经 goldmark → HTML 中间层 → x/net/html 解析/安全 allowlist 清理 → ANSI SGR（支持内联/块级 HTML、CSS 颜色/形状与完整实用 ANSI SGR）；GFM 表格用 Unicode 框线，按终端宽度压缩列并折行、自动计算 rowHeight，绝不超过终端宽度（ANSI 模式仍保留原始 Markdown）。TUI 支持鼠标滚轮：聊天/流式、`?` 命令表、`/` 候选列表、`/sessions` 滚轮翻页与 `/chos` 选择器；方向键与 PageUp/PageDown 保持原语义。`/chos`（choice session；NORMAL `:chos`）打开实时会话选择器：↑/↓ 选择、Enter 切换到所选会话（复用 /use）、Esc/Ctrl+C 取消，列表可滚轮/翻页定位。 TUI 内支持鼠标拖选与 NORMAL `v` VISUAL 键盘选区（方向键/hjkl、PgUp/PgDn、Home/End、g/G）；确认后显示待引用预览，下一次普通发送自动按 DSH 格式把选中文本作为 Markdown blockquote（每行 `> `，与输入间空一行）附在消息前；Esc（有待引用时先清引用）、空输入 Backspace、单击别处清除，斜杠/冒号命令不附引用，quote-only 也可发送。
- WebUI Client：完整的本机聊天界面（会话列表、新建/切换、消息历史）、LLM 配置表单；工具调用与结果合并折叠、思维链折叠，折叠摘要显示模型填写的操作描述，卡片更单调且为直角；亮白/暗色主题沿用 DSH 的语义配色、细边框与系统字体栈；输入区下方有 DSH 风格会话统计栏（轮/步、平均 tok/s、输入与缓存命中率、总计、最近上下文 token）；界面 i18n 支持 12 种常见语言（顶栏切换、自动检测、记住选择）；设置中心管理协议（OpenAI 兼容 / Anthropic / Gemini）、API Key、思考强度、自定义系统提示词、每模型上下文上限/收缩阈值/保留最近消息数、思维链回传开关（send_reasoning）、流式输出开关（streaming）、亮暗/跟随系统主题、密码与锁定；支持发送中插话、Session Log 导出；设置密码后可锁定 Host 并整个文件加密数据库（未设密码不加密）；回环 cookie 鉴权，同源读写 API 与 CSRF 校验。 设置弹窗已拆为四个标签页（模型与连接 / 生成与上下文 / 外观 / 安全与锁定，ARIA+键盘可切）；填写 API URL 与 API Key 后可点击获取模型列表并点选模型（支持 OpenAI 兼容 / Anthropic / Gemini，Key 不返回且错误脱敏）；assistant 历史与流式气泡使用安全纯 JS Markdown→DOM 渲染：支持 GFM 表格（窄屏横向滚动）、安全内联/块级 HTML allowlist（含安全 CSS color/background-color/font-weight/font-style/text-decoration 等颜色与形状）、离线 KaTeX 0.19.1 行内/块级 LaTeX（`$…$`、`$$…$$`、`\(…\)`、`\[…\]`，MathML 输出）；拒绝 script/事件/危险 URL，不依赖 CDN；外观页可设 CLI 默认语言。 会话正文支持浏览器原生选区（鼠标或 Shift+方向键等），非空选区浮出「引用」按钮并支持 `Alt+Q`，点击将选中文本以同样的 DSH Markdown blockquote（每行 `> `、与相邻文本空行分隔）插入输入框并从普通消息发送；用户气泡中的显式引用行安全渲染为 blockquote（纯文本，不解析 HTML）。
- MCP stdio 客户端库（JSON-RPC 2.0、initialize、tools/list、tools/call）已实现；尚未接入 Host。
- 纯 Go 依赖（含 SQLite），`CGO_ENABLED=0` 可静态构建。

> A2A / ACP 适配器、MCP 工具装配留待后续阶段。WebUI 的浏览器交互逻辑由单测、端到端测试及可选 headless 浏览器 DOM 冒烟覆盖；像素级视觉未做自动回归。

## 构建

需要 Go 1.26 或更高版本。

```sh
go build -o mote ./cmd/mote
# Windows 可得到 mote.exe；也可设置 CGO_ENABLED=0 静态构建。
```

## 快速开始

```sh
# 默认在当前目录创建 mote.db，启动 Host 与交互式 CLI Client（TTY）
./mote

# TTY 默认是对话优先的输入框 ❯：Enter 发送，/ 开头是斜杠命令，Tab 补全。
# Ctrl+J 换行（Shift+Enter 视终端支持，或 \ + Enter）；Esc 进入 NORMAL 模态；? 看键位。

# 配置一个 OpenAI 兼容端点（API Key 只写入 SQLite，不进入输出）
/config set https://api.openai.com/v1 <model> <api-key>

# 直接输入自然语言；Agent 可调用文件工具修改当前工作目录中的文件
Read hello.txt and replace world with mote

# 老旧终端：无 ANSI Escape 的 ANSI 兼容模式（逐行 mote> 提示符）
./mote --cli-mode=ansi

# 旧别名（等价于 --cli-mode=ansi）
./mote --cli-vim=false

# 同一 cwd 下的另一个数据库，两个实例可并行
./mote --db scratch.db

# 启动 WebUI Client（按终端打印的带 key 链接打开）
./mote --client web

# 同时拉起两个内置 Client
./mote --client cli,web

# CLI 里输入 /web 可随时重新打印当前 WebUI 的带 key 链接

# 只运行 Host，不附带内置 Client（Ctrl+C 结束）
./mote --client none
```

CLI 命令：`/config`、`/sessions`、`/chos`、`/new`、`/use`、`/history`、`/export [file]`、`/web`、`/status`、`/version`、`/help`、`/quit`（`/exit` 别名）。管道与重定向自动使用逐行模式。 其中 `/quit` / `/exit` 是全局退出命令：CLI 会请求 Host 优雅关闭，Starter 随即结束同实例的其他客户端；直接关闭终端/EOF 不会主动关 Host，兄弟客户端可继续独立运行。

`/web`（NORMAL `:web`）会再次打印当前实例 WebUI 的完整链接（含浏览器登录 key），与 WebUI 启动时打印的 `mote web: ...` 相同；WebUI 未运行时打印本地化提示并正常返回。链接只存在 Host 内存（不写数据库，Host 退出即清空），WebUI 退出按相同 URL compare-and-delete；CLI 绝不打印 Host bearer。详见 [docs/cli.md](docs/cli.md) 与 [docs/webui.md](docs/webui.md)。

### CLI 快捷键

TTY 默认输入框（对话优先）；完整键位、边界与终端差异见 [docs/cli.md](docs/cli.md)。

| 输入框 | 作用 |
| --- | --- |
| `Enter` | 发送；以 `/` 开头的输入改为执行斜杠命令 |
| `Ctrl+J` / `Shift+Enter` / `\` + `Enter` | 输入多行（Ctrl+J 与 `\`+Enter 所有终端可用） |
| `Tab` | 补全 `/` 命令，重复 Tab 轮换候选 |
| `↑`/`↓`, `Ctrl+P`/`Ctrl+N` | 多行光标移动；首/末行翻历史 |
| `Ctrl+A`/`E`, `Ctrl+K`/`U`/`W`, `Ctrl+Y` | 行首尾、删除、粘贴删除内容 |
| `Esc` / `Ctrl+C` / `Ctrl+D` | 进入 NORMAL / 清空或中断、再按退出 / 删除字符、空输入两次退出 |
| `?` · `PageUp`/`PageDown` · 鼠标滚轮/拖选 | 空输入时开关快捷键面板 · 滚动记录（滚轮也滚动帮助、斜杠候选、`/sessions` 分页与 `/chos` 选择器） · 在 transcript 中拖选文本，松手确认引用 |

| NORMAL 模态（Esc 进入，`i`/`a` 返回） | 作用 |
| --- | --- |
| `i a I A o O` | 进入 INSERT（光标前/后、行首/行尾、下/上开行） |
| `h j k l`, `0 ^ $`, `w b e`, `gg G` | 移动：行内、行首尾、词、首末行 |
| `x X D dd dw d$ d0`, `C S cc s`, `r{char}`, `J` | 删除 / 修改 / 替换 / 合并行 |
| `yy`, `p`/`P`, `u`, `/` | 复制行、粘贴、撤销、进入 INSERT 并插入 `/` |
| `:` | 打开底部 `: ` 命令输入（Enter 执行 · Esc/Ctrl+C 取消 · ↑/↓ 历史） |

| NORMAL 的 `:` 命令 | 作用 |
| --- | --- |
| `:sessions`, `:chos`, `:new [title]`, `:use ID`, `:history` | 会话管理（同 WebUI 能力）；`:chos` 打开交互式会话选择器 |
| `:export [file]` | 导出 Session Log JSON；默认 `mote-session-<id>.json`，打印保存路径 |
| `:config`, `:status`, `:version`, `:help`, `:quit` | 配置（不回显 API Key）、状态、帮助、退出 |
| `:web` | 重新打印当前实例 WebUI 的完整登录 URL（含浏览器 key）；没有 WebUI 时打印本地化提示 |
| `:tools`, `:expand N`, `:collapse N`, `:toggle N` | 工具条目列表 / 展开 / 折叠 / 翻转；`N` 可写编号或 `all` |

> 工具条目默认只显示 `→ [编号] 工具名 · description`，不显示参数/结果/字数预览；只有 `:expand` 等命令才会展开完整参数与结果（20k 字符上限）。
>
> 管道/重定向/测试自动保持逐行界面；`--cli-mode=ansi`（或旧别名 `--cli-vim=false`）强制无 ANSI Escape 的逐行模式，直接 `--role client-cli` 对应 `MOTE_CLI_MODE=ansi` / `MOTE_CLI_VIM=0`。默认 `tui` 全屏界面会把 Markdown 渲染为 ANSI SGR。

## 文档索引

- [架构](docs/architecture.md)：角色、进程树、Agent 回路、文件工具与 MCP 客户端。
- [HTTP 协议](docs/protocol.md)：`/version`、配置、会话、对话、鉴权与 WebUI 链接注册表。
- [CLI 交互式输入与 NORMAL 模态键位](docs/cli.md)：对话优先的全屏输入框、斜杠命令补全、多行编辑、NORMAL 模态、`:` 命令、`/web` 链接、`/chos` 会话选择器、鼠标滚轮与命令表/会话分页滚动、Markdown→HTML→ANSI 渲染（表格/内联 HTML/完整 SGR）、`--cli-mode` / `--cli-vim` 及 `--lang` 多语言/DB 默认语言。
- [WebUI 客户端与浏览器 API](docs/webui.md)：cookie 登录、启动注册与 `/web`、同源写校验、设置标签页、模型列表获取、GFM 表格/安全 HTML/离线 KaTeX LaTeX 渲染、界面行为与快捷键。
- [数据库](docs/database.md)：schema v4、迁移、`shell_logs` / `memories`、独占与元数据。
- [会话日志](docs/session-log.md)：APPEND_ONLY `session_log`、事件类型、model-visible 投影与审计查询。
- [自动上下文压缩](docs/context-compaction.md)：每模型上限/阈值/保留最近 100 条、User "Got It" / "Continue the task." 握手、持久化边界、环境回退与已知限制。
- [上下文注入](docs/context-injection.md)：Provider/Registry/Pipeline 扩展点、内置 kinds、优先级/预算/安全清理与 ephemeral 注入取舍。
- [流式输出](docs/streaming.md)：Provider SSE 解析、Agent 事件、Host SSE 端点、WebUI/CLI 增量渲染、每模型 streaming 开关与回退行为。
- [LLM 配置与思维链回传](docs/llm.md)：每模型 `send_reasoning` 及 OpenAI / Anthropic / Gemini 的请求差异。
- [工具：文件、Shell、搜索、日志与分片 IO](docs/tools.md)：全部 26 个工具（含 `*_elevated` 提权路线与 `title` 会话标题工具）的参数、`shell_logs`、分片读写、`read_shell_log`、glob/grep 与审批。
- [Workspace 与访问审批](docs/workspace-approval.md)：Workspace 边界、沙盒同意/pending/no-sandbox、审批 HTTP 协议、CLI y/yes/n/no 与 WebUI 审批卡片；阶段 29–37 OS 强制边界（Windows WRITE_RESTRICTED 受限令牌只强制写/删除、Linux Landlock 读写白名单、fail-closed 能力错误、已知限制与真实 smoke 命令）。
- [任务池与异步工具](docs/tasks.md)：统一任务池、`async_run` / `wait_task` / 任务状态/取消、并发/队列、审批与生命周期边界。
- [记忆系统](docs/memory.md)：SQLite `memories` 表与 `memory_write` / `memory_search` / `memory_read` / `memory_list` 有限接口。
- [SubAgent](docs/subagent.md)：`subagent` 参数、独立 session/新上下文、一跳限制与 usage 口径。
- [MCP stdio 客户端](docs/mcp.md)：已实现的 MCP 客户端范围与用法。
- [安全设置与锁定加密](docs/security.md)：设置中心字段、多协议/思考强度、插话、Session Log 导出、密码、Host 锁定与数据库加密边界。
- [错误码](docs/errors.md)：结构化错误信封与稳定错误码。
- [开发](docs/development.md)：目录结构、测试、构建与扩展点。

## 许可证

[MIT](LICENSE) © 2026 Qeggs
