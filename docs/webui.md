# WebUI 客户端

`mote --client web`（或 `mote --client cli,web`）会启动 WebUI Client。Client 验证 Host、在 `127.0.0.1:0` 开一个回环 HTTP 服务并打印：

```text
mote web: http://127.0.0.1:<port>/?key=<browser-key>
```

第一次打开该链接时，`GET /?key=...` 将随机 key 换成 `HttpOnly; SameSite=Strict` 的 `mote_web_session` cookie 并 303 到 `/`。此后页面、静态资源与所有浏览器 API 都要求该 cookie；没有 cookie 的 `/api/*` 返回 401 JSON，其它路径返回 403。

**Host 的 Bearer 令牌只在 WebUI Client 服务端使用，绝不出现在浏览器 HTML/JS/JSON/URL 中。** 所有 Host 调用都由服务端 `apiclient.Client` 发出。

## 启动注册与 CLI `/web`

- WebUI Client 在随机 key 与回环监听就绪后，把完整登录链接（即 `mote web: ...` 打印的同一字符串）通过 `PUT /api/v1/webui` 尽力注册到 Host 的内存注册表（2 秒超时）。注册通常发生在启动 banner 打印之前；失败（例如旧 Host 没有该路由、超时）会被忽略，WebUI 仍正常提供服务并保留原 banner，不依赖注册成功。
- Host 的注册表只按当前 Host 实例存在内存中（不写数据库、日志或配置响应），Host 退出或重启即清空。新注册会替换旧链接；WebUI Client 退出（ctx 取消或服务器停止）时用独立的 1 秒上下文 `DELETE /api/v1/webui`，在 body 中带上自己注册的同一 URL；Host 只在 URL 与当前注册完全相等时清空，所以旧 WebUI 关闭不会误删后来启动的新 WebUI 链接。
- 同一实例的 CLI 中可随时用 `/web`（TUI、经典逐行与 ANSI；NORMAL `:web`）经 `apiclient.GetWebUI` 读取 Host 的 `GET /api/v1/webui`，并打印与启动时相同的完整 `mote web: http://127.0.0.1:<port>/?key=<browser-key>`，方便重新打开或复制。未运行 WebUI 时打印本地化提示（英文为 `WebUI is not running in this instance. Start mote with --client web or --client cli,web.`）并正常返回；Host 调用失败按普通命令错误处理。详见 [cli.md](cli.md) 与 [protocol.md](protocol.md)。
- 安全：`/api/v1/webui` 需要 Host bearer + 协议头（锁定时仍可用，见 [protocol.md](protocol.md)），响应含浏览器登录 key，但浏览器 API `/api/ui/*` 不暴露也不代理该注册表；CLI `/web` 只打印此 URL，绝不打印 Host bearer。启动 banner 与 `/web` 输出会留在终端滚动记录中，请勿公开分享带 key 的链接。Host 只接受严格形状 `http://127.0.0.1:<port>/?key=<non-empty>` 的 URL（校验规则见 [protocol.md](protocol.md)）。

## 界面

- 顶部：Host 状态条（版本、协议、schema、PID、启动时间、**Workspace 路径** \(#host-workspace\)、**沙盒状态徽标** `#host-sandbox`，以及 pending/none 时的 `#sandbox-banner` 警告条）与「导出会话日志」按钮（有当前会话时可用）。「设置」入口位于**左下角会话侧边栏底部**（`.sidebar-foot` 内、配置摘要下方），不再占用顶栏。
- 左侧：会话列表、新建会话、模型配置摘要。
- 主区：按 `seq` 渲染完整 `session_log` 的 `entries`（不是只用模型可见的 `messages`）：`user/message` 为用户气泡；`assistant/message` 显示正文，并在 `reasoning` 非空时先显示一个默认折叠的「思维链 · 单行预览」块：summary 展示推理原文的**单行预览**（所有换行/连续空白折叠为空格，所以换行后直接接着显示下一行开头），超宽时用省略号截断且不换行；点击展开后显示原始多行全文（保留换行）。`tool/call` 用 `call_id` 找对应的 `tool/result`，把调用名、参数、结果全文放进**同一个**默认折叠的 `<details class="tool-group">` 卡片组；summary 形如「工具调用 · 编辑文件 · 更新 greeting.txt 的问候语」（工具名按界面语言本地化；操作描述取 `tool/call.data.arguments` JSON 的必填 `description` 字段，旧日志没有时回退「工具调用 · 工具名 · 参数摘要」），展开后包含「操作描述 / 调用参数 / 结果」三段、seq/time/call id 与错误/未完成/无对应调用的状态标注。没有对应结果的 call 和没有对应 call 的 result 都不会被丢弃。未知类型的未来日志行仍以折叠的原始 JSON 显示，便于审计。
- 输入区：多行 textarea，`Enter` 发送、`Shift+Enter` 换行；`Esc` 关闭配置面板，或在输入框聚焦时清空草稿；输入框随内容自动长高（上限 200px 后内部滚动）。 回合进行中（发送按钮显示「插话」）输入框与按钮保持可用：按 Enter 不再开第二个回合，而是 `POST /api/ui/sessions/{id}/steer`；成功后清空输入、在消息末尾乐观显示带「插话」标签的用户气泡，等待原回合的最终响应返回后再按完整 `entries` 重绘。若回合刚好结束（409 `CONFLICT`）则显示提示并保留输入。
- 底部会话统计栏：输入区下方的 `#stats-bar` 以四个指标组显示当前会话的轮/步与平均 tok/s、输入 token 与缓存命中率、总计 token、最近一次请求的上下文 token；无当前会话或尚无日志时隐藏。详见下节。
- 设置面板：一个弹窗内分成 4 个 ARIA 标签页——**模型与连接** / **生成与上下文** / **外观** / **安全与锁定**（详见下节），合并模型协议、Base URL、Model、API Key、获取模型列表、思考强度、初始提示词、上下文与流式开关、主题、CLI 默认语言以及 Host 密码/锁定。API key 输入框始终为空（placeholder 提示已设置/未设置）；留空保存表示保留旧 key，响应只含 `api_key_set`，不含 key 明文。
- 主题：亮白与暗色两套，跟随 `prefers-color-scheme`；配色、细描边、圆角与系统字体栈对齐 DSH 的亮/暗视觉（见下节）。窄屏可用，无外部 CDN/字体/图片。

## 流式输出（默认开启）

模型设置 `streaming=true`（Host 默认值）时，WebUI 的发送不再等整轮结束：`handleSend` 用 `fetch` POST 同源代理 `/api/ui/sessions/{id}/messages/stream`（`X-Mote-Web: 1`、`Accept: text/event-stream`），用 `ReadableStream` + `TextDecoder` 解析 SSE，实时更新聊天区末尾的临时 assistant 气泡：

- `article.msg.role-assistant.streaming[data-streaming="true"]`：`.stream-status`（第 N 步 / 正在压缩上下文…）、默认折叠的 `details.reasoning`（summary 单行预览、展开完整 reasoning 原文）、`.live-content.md`（增量文本用安全 Markdown 渲染器重绘当前容器，见下节）、`.live-tools` 中每个调用的运行中/完成/出错行（`data-call-id`；`→ tool 参数 · 状态`）。状态文案来自新 i18n key `stream.step` / `stream.compacting` / `stream.tool_running` / `stream.tool_done` / `stream.tool_error` / `stream.disconnected` / `stream.cancelled`。
- 增量到达时只更新 live DOM（不重绘已提交 entries）；收到 `done` 后清空 live，用 `response.entries` 走既有 `renderMessages` 完整渲染，所以最终正文只出现一次、折叠/审计视图与旧行为一致。
- 发送完成后侧栏会刷新会话列表：无论流式 `done` 还是非流式 JSON 响应，`handleSend` 都会重新请求 `GET /api/ui/sessions` 并 `renderSessions()`，所以模型用 `title` 工具修改的会话标题立即可见（无需 reload，新 `updated_at` 排序同时生效）。此时 `state.sending` 仍为 true 且当前会话仍在列表中，刷新只替换 `state.sessions` 并重绘侧栏：不切换当前会话、不重新拉取 messages、不清空输入草稿或消息滚动位置，也不触碰 live 气泡与审批状态。
- SSE `error` 事件、HTTP 非 2xx、流在 done 前断开、Abort 都清理临时 live 并恢复输入框内容（错误显示在 `#chat-error`）。锁定 Host 时 abort 正在进行的 fetch。
- 审批轮询（300ms GET approval、POST 决定）与流同时运行：审批卡片显示时 live 气泡保留，批准后流继续。
- 设置页新增 `#config-streaming` 复选框（`name="streaming"`，默认勾选）和 `config.streaming` / `config.streaming_hint` 12 语言文案；保存时与其它上下文设置一起按模型提交，未改字段仍可省略。`GET /api/ui/config` 的 `streaming` 会回填复选框（缺字段按非流式旧 Host）。
- `streaming` 不为 true 时（用户关闭、旧 Host 缺字段）发送仍走原 `POST /api/ui/sessions/{id}/messages` 同步 JSON 路径，无增量、无 SSE。
- 浏览器端实现只用 `textContent` 与 `createElement`/`createTextNode` 等 DOM API 构造节点，不使用 `innerHTML` 等 HTML sink；assistant 正文的原始 HTML 也只经 allowlist tokenizer 用 `createElement` 重建（见 Markdown 渲染）。

完整事件、Host SSE 端点、代理与容器细节见 [streaming.md](streaming.md)。

## 审批卡片（Workspace 外部访问）

Workspace 内的工具操作直接运行；文件工具或 shell 工具要访问 Workspace 外时，Host 把该回合的 pending approval 暴露给 WebUI。发送消息（`state.sending`）期间 WebUI 用 **300ms** 间隔的链式一次性 `setTimeout` 轮询 `GET /api/ui/sessions/{id}/approval`（上一次请求完成才安排下一次，不重叠；`state.approvalPollSeq` 防旧回合/过期响应；发送完成/失败/锁定即停止）。**轮询网络错误只忽略并下次重试，不清空输入、不冻结界面**。

- 有 pending：`#composer` 表单隐藏，输入区变成 `#approval-card`（`role="alertdialog"`、`aria-labelledby="approval-title"`，初始 hidden）。卡片突出显示 description（`#approval-description`），并列出工具、操作（action）、目标（`#approval-target` 等宽 `code`，shell 时是完整命令）、原因（`#approval-reason-row`，空则隐藏）、Workspace（`#approval-workspace`）。此时 `#message-input` disabled、`#send-btn` disabled、`handleSend` / `handleSteer` 在 `state.approval` 非空时直接 return，**不能普通打字/发送/插话**。
- 按钮为显式 `<button type="button">`：`#approval-approve`（审批通过）、`#approval-reject`（审批拒绝），带 i18n。点击通过 `api()` 发 `POST /api/ui/sessions/{id}/approval`，body `{id, approve}`，自动带 `X-Mote-Web: 1`。
  - 提交中：两按钮 disabled，通过按钮文案变「提交中…」，`approvalSubmitting` 忽略重复点击（保证只 POST 一次）。
  - 200 成功：清 `state.approval`，隐藏卡片并恢复 `#composer` 与输入框；原 `POST .../messages` 请求仍挂起，轮询继续，同一回合的后续审批会再次弹卡片；SendMessage 最终返回/报错后恢复空闲输入。
  - 409 `CONFLICT`（过期/已处理）：清除当前卡片恢复输入区，`#chat-error` 显示 `approval.stale`；若 Host 已有新的 pending，下一次 poll 会再次弹卡。
  - 其他错误：保留卡片与字段、按钮重新可用、`#approval-message` 显示 `approval.failed`（含格式化 message），可再次点击重试。
  - poll 返回 `pending:null` 时若正显示卡片（非提交中）自动隐藏恢复输入区（例如回合被取消/外部已处理）。
- 语言：12 个 locale 都新增 `host.workspace` 与 `approval.title/tool/action/target/reason/workspace/approve/reject/submitting/stale/failed` 共 13 个 key（en 目录 170 个 key），`handleLocaleChange` 重绘卡片与提示。不使用 `window.confirm`，不阻塞主线程。
- 轮询/卡片只使用 DOM `textContent` 写入字段；无 `innerHTML`。CSS 用上边框强调（不用 `border-left`，保持与日志折叠块一致的直角中性风格）；`.composer[hidden]{display:none}`。
- 实现与协议细节见 [workspace-approval.md](workspace-approval.md)。

## 主题（对齐 DSH 视觉）

WebUI 的亮色主题以**亮白画布**为底（`#ffffff`），侧栏与低层 chrome 用 DSH 的冷灰白 `#f9fafb`，主文字 `#0f1115`、次级文字 `#61666b`、弱化 `#81858c`；细边框是低透明度黑色，聚焦环、发送按钮、链接式强调和用户气泡用 DSH 的蓝色（`#4176e6` / 柔和底 `#edf3fe` / `#e4edfd`）。暗色主题用 DSH 的 `#151517` 画布、`#1b1b1c` 侧栏、`#232324` 卡片，文字 `#f9fafb` / `#cfd3d6` / `#adb2b8`，强调蓝切到 `#7aaaff`。成功/错误色、圆角（8/10/12/16/20px）与 `-apple-system` + Segoe UI + PingFang/微软雅黑系统字体栈同样取自 DSH 的语义 token。

聊天区是白色/近黑画布，assistant 回答不再套气泡；用户消息是浅蓝/深蓝的右对齐圆角气泡。日志折叠块（工具组、思维链、未知日志）刻意更单调：1px 中性细边框、`border-radius: 0`（直角）、`box-shadow: none`、无渐变、无蓝色左侧强调条；summary 用正常字重和次级文字色，错误仅用错误色文字标注，展开的参数/结果 pre 也是方角等宽字体。输入区仍是居中 DSH 风格圆角 composer，聚焦时显示蓝色细环；正文、代码/工具 pre 与 markdown 式排版使用同一套字号与字重层级。`theme_test.go` 的 `TestThemeUsesDSHPalette` 固定亮/暗两组关键 token 值，并防止退回暖米色旧配色。

**可审计性**：工具组和思维链卡片的折叠只是显示层，日志原文、chat/tool 参数、结果（过长时仅截断显示并明确标出）、seq/time/call id、错误状态都保留在 DOM 中可展开查看；节点带有 `data-log-seq` / `data-log-type` / `data-call-id` / `data-state` 属性。数据源与完整审计查询见 [session-log.md](session-log.md)。

页面脚本只使用 `createElement`/`createTextNode`/`textContent` 等 DOM API 渲染：user 消息的显式 Markdown 引用行会以字面文本构造安全的 `<blockquote class="md-user-quote">`（不解析其中的 HTML/Markdown，见「选区引用」），其余用户文本、系统消息、reasoning、工具参数/结果仍是纯文本；assistant 正文走下述 Markdown 渲染器，模型文本从不作为 HTML 字符串注入；原始 HTML 只经 allowlist tokenizer 重建为干净节点；测试覆盖含 `<img onerror=...>`、`<script>`、`<svg>` 的消息不会产生对应元素或执行脚本。

## Markdown 渲染（assistant 正文）

只有 assistant 正文使用本地 Markdown 渲染：历史 `assistant/message.data.content` 与流式 live 气泡的 `.live-content.md`。用户输入不做 Markdown/HTML 解析，只把显式的 blockquote 行（最多 3 个前导空格 + `>`）安全地渲染为字面 `<blockquote class="md-user-quote">`（见「选区引用」）；其余用户文本、reasoning、tool 参数/结果、system 消息与未知日志保持原有的 `textContent` 纯文本。实现位于 `assets/app.js`（无外部运行时依赖、无 CDN；额外加载同源嵌入的本地 KaTeX，见下）。渲染器用 `createElement`/`createTextNode` 逐个构造 DOM 节点，不存在 `innerHTML` 之类的 HTML sink。

- **块级语法**：ATX 标题 `#`…`######`；段落与单换行（段落内换行输出 `<br>`，保留尾随空格）；围栏代码块（三个反引号或三个波浪线开头，可带语言标签显示在 `.md-code-head`，`pre` 保留缩进/换行且 `white-space: pre; overflow: auto` 可横向滚动；未闭合围栏延续到文末）；无序/有序列表（支持缩进嵌套、有序列表 `start`）；任务列表 `- [x]`/`- [ ]`（禁用 checkbox）；引用（可嵌套）；`---`/`***`/`___` 分隔线；**GFM 表格**。
- **GFM 表格**：表头行 + 分隔行（列数必须与表头一致；每列只能是 `:---` / `:---:` / `---:` / `---` 等对齐标记）生成真实的 `<div class="md-table-wrap"><table class="md-table"><thead>…<tbody>…<tr><th|td>` DOM。首尾 `|` 可省略；单元格内容走同一套行内 Markdown（粗体/斜体/行内代码/链接/数学/安全 HTML 等），`\|` 是单元格内字面竖线；行内代码里的竖线按 GFM 须转义为 `\|`（渲染为 `|`）；数据行缺列补空单元格、多出的列忽略。分隔行列数不匹配、分隔单元格非法、或表格语法出现在围栏代码块内时都不生成 `<table>`，保持字面文本。对齐用 `md-align-left/center/right` class（并带 `align` 属性），样式来自主题变量；窄屏或超宽表格在 `.md-table-wrap` 内横向滚动（`overflow-x:auto`），不会撑破消息列。
- **行内语法**：`**粗体**` / `__粗体__`、`*斜体*` / `_斜体_`、`~~删除线~~`、行内代码（反引号，内部不再解析 Markdown）、`[text](url)`、`<https://…>` / 裸 http(s) 自动链接、`mailto:`，反斜杠转义（含 `\$`、`\|` 等）以及常见 HTML 实体（`&amp;`/`&lt;`/数字实体等）。未闭合的强调/链接/行内代码保持字面文本；强调支持 `***both***`、`**bold *italic* tail**` 等常见嵌套；解析带递归与搜索长度/次数上限，避免超长/恶意输入拖死流式增量渲染。
- **内联 HTML（严格 allowlist）**：模型/用户文本里的原始 HTML 先由小型 tokenizer 拆成标签与属性，再用 `createElement` 按白名单重建，**从不**把字符串交给 HTML sink，也不复制任何 `on*` 事件处理器、`class`/`id` 或未知属性（注释、doctype 丢弃）。允许的标签：`a`、`abbr`、`b`、`bdi`、`bdo`、`blockquote`、`br`、`caption`、`cite`、`code`、`dd`、`del`、`details`、`dfn`、`div`、`dl`、`dt`、`em`、`figcaption`、`figure`、`font`、`h1`–`h6`、`hr`、`i`、`ins`、`kbd`、`li`、`mark`、`ol`、`p`、`pre`、`q`、`s`、`samp`、`section`、`small`、`span`、`strong`、`sub`、`summary`、`sup`、`table`/`thead`/`tbody`/`tfoot`/`tr`/`th`/`td`、`time`、`u`、`ul`、`var`、`wbr`。危险容器 `script`/`style`/`iframe`/`object`/`embed`/`svg`/`math`/`template`/`noscript`/`textarea`/`title`/`xmp` 等连同其内容整段丢弃；其它不在白名单的标签（如 `img`、`video`、`audio`、`form`、`input`、`button`）只去掉标签、保留子文本——不会加载远程图片或执行任何活动内容。块级 HTML（行首 ≤3 空格且以 `details`/`div`/`table`/`ul`/`ol`/`blockquote`/`pre`/`p`/标题等块标签或 `<!--` 开头）可作为 HTML 块跨行（直到配对的闭合标签；未闭合则到空行）；块内文本按 HTML 原样（解码实体）显示、不再解析 Markdown；行内 HTML 与周围 Markdown 可混排，行内标签内仍解析 Markdown（如 `<b>*em*</b>`）。链接：`a` 必须带可通过既有 URL 白名单（去控制/空白后仅 `http`/`https`/`mailto`，拒绝 `javascript:`/`data`/`vbscript:`/相对/协议相对/反斜杠，实体先解码）的 `href`；通过的锚点强制 `target="_blank" rel="noopener noreferrer"`（忽略页面提供的 `target`）；`href` 不安全时整个 `a` 标签剥离但保留可读文本。其它允许属性只有 `title`、`lang`、`dir`、`details[open]`、`ol[start]`、`td`/`th` 的 `colspan`/`rowspan`/`th[scope]`、`time[datetime]` 与 `font[color]`，数值/枚举都做范围校验。
- **安全的内联样式（颜色与字形）**：`style` 属性不原样写回 DOM；只解析 `color`、`background-color`、`font-weight`、`font-style`、`text-decoration` 五个属性，值用窄语法校验（颜色名、`#rgb`/`#rrggbb` 等十六进制、`rgb()/rgba()/hsl()/hsla()` 数值形式；字重 `normal|bold|bolder|lighter|1–1000`；`font-style` 的 `normal|italic|oblique`；`text-decoration` 的 `underline|line-through|overline|none` 组合），显式拒绝 `url()`、`expression()`、`var()`、反斜杠/引号/注释、`!important`、分号以及任何额外声明。通过校验的值用 CSSOM 的 `el.style.color = …` 等逐个赋值（不写 `style` 属性），因此**不需要**给 CSP 加 `'unsafe-inline'`。`<font color="…">` 映射到同一颜色校验；`<mark>`、`<sub>`、`<sup>`、`<u>`、`<s>`/`<del>`、`<b>`/`<strong>`、`<i>`/`<em>`、`<code>` 等形状保留并走主题样式。
- **LaTeX 数学（离线 KaTeX 0.19.1）**：行内 `$…$`、`\(…\)` 与块级 `$$…$$`、`\[…\]`。块级形式要求 `$$`/`\[` 位于行首（≤3 空格），可单行也可跨行（最多扫描 400 行）；段落中间的 `$$…$$` 作为展示公式。`$…$` 采用防货币误判规则：开 `$` 后不能是空白，闭 `$` 前不能是空白且后面不能紧跟数字，因此 `$5`、`$10`、`$5-$10` 等保持字面文本；`\$` 是转义美元；代码跨度、围栏代码、HTML 块内容与 HTML 标签属性内都不解析数学。`\begin{aligned}`、`\begin{matrix}/pmatrix/bmatrix`、`\begin{cases}` 等 KaTeX 内置环境可用（如 `\frac`、`\sqrt`、`\sum`、`\text` 等常见宏）。实际排版由随 WebUI 嵌入的 `assets/vendor/katex.min.js`（KaTeX 0.19.1，MIT；许可证 `assets/vendor/katex.LICENSE.txt` 与来源说明 `assets/vendor/README.md`）完成：`katex.render(tex, el, { output: 'mathml', displayMode, throwOnError: true, trust: false, strict: 'ignore' })`，输出 `<span class="katex"><math>…MathML…</math></span>`。**只用 KaTeX 的原生 MathML 输出**，故意不引入 KaTeX CSS 与 webfont：排版使用浏览器内置 MathML 字体（现代 Chromium/Edge、Firefox、Safari 均支持 MathML Core；旧浏览器会退化为可读的 MathML/文本），因此不需要 `font-src`、不产生内联 `style`、也没有运行时 CDN/字体请求。包装节点：行内 `span.md-math.md-math-inline`，块级 `div.md-math.md-math-display`（主题样式，宽度不足时内部横向滚动）。`trust:false` 禁用 `\href`/`\htmlStyle` 等 HTML 扩展；未加载 mhchem 等 contrib；非法 TeX（如 `\frac{1}`）不会抛到界面外，而是变成 `.md-math-error` + `.md-math-source` 原文（`title` 为 KaTeX 错误），KaTeX 脚本缺失时同样显示 `.md-math-fallback` 原文。行内数学可出现在表格单元格与行内 HTML 文本中；HTML 块（包含原始 `<math>`）不解析数学。
- **流式**：每个 `text_delta` 只重绘当前 live 的 `.live-content.md`（从零重解析当前累计文本）；`done` 后清空 live 并按 `response.entries` 完整重绘收敛，最终正文只出现一次。流式与非流式共用同一个 `renderMarkdownInto`，所以表格、安全 HTML、颜色/字形样式与数学公式在 live 与最终消息里 DOM 结构一致。未闭合的标记（未闭合的标签/表格分隔行/`$`/`$$`/强调/反引号/围栏…）在闭合前按其字面文本降级显示，闭合后变为对应 DOM。`.md` 样式（标题、段落、列表、引用、`pre`/`code`、链接、`hr`、表格、`details`/`mark`/`kbd`、数学）全部使用现有亮/暗主题变量与系统字体；长词/链接 `overflow-wrap: anywhere`，代码块、表格与展示公式各自在容器内横向滚动。
- **测试**：`markdown_test.go` 的 Node DOM harness 在真实 `app.js` + 嵌入的 KaTeX 上运行 14 组场景：标题/段落/换行/强调/嵌套/转义、列表/任务列表/有序 start、引用/分隔线、围栏代码（含未闭合）、链接白名单/自动链接、HTML allowlist/危险标签与危险 URL/`on*`/危险 style 剥离与安全 style/font color、块级 `details`/`ul`/`table` 与跨空行 HTML、表格 DOM/对齐/转义竖线/列数不匹配/表格围栏不解析、行内与块级数学（`$…$`、`\(…\)`、`$$…$$`、`\[…\]`、aligned/cases）、货币/转义美元/代码内不误判、非法 TeX 回退、实体解码、未闭合语法、空输入；`settings_runtime_test.go` / `approval_runtime_test.go` 的流式场景覆盖增量 HTML/表格/数学 + done 收敛一致且不重复；`TestRichRenderStaticContracts`/`TestVendoredKatexRuntime` 与 `client_test.go` 固定白名单/样式/CSP 不下调、vendored KaTeX 版本与 MIT 许可证、同源路由与无 CDN 引用。


## 选区引用（会话消息 → 输入框）

在会话消息正文（assistant 的 `.msg-content.md`、user 的 `.msg-content` 及其块引用、pending steer 气泡；选区须在同一 `.msg-content` 内）用浏览器原生选区选中非空文本——鼠标拖选或键盘 `Shift+方向键` 等原生选区均可——选区附近会浮出主题化的「引用」胶囊。页面骨架 `#quote-action`（`role="group"`、初始 `hidden`）内是真实 `<button type="button" id="quote-action-btn" aria-keyshortcuts="Alt+Q">`，可见标签 `quote.add`，`aria-label`/`title`/`aria-describedby` 分别来自 `quote.label` / `quote.title` / `quote.assistant`，另有 `aria-live="polite"` 的 `#quote-status` 宣告插入完成。浮动层用 CSSOM 的 `style.left/top` 相对视口定位：默认居中在选区上方，空间不足时放下方，并夹在视口内；不写 inline style 属性，不需要给 CSP 加 `unsafe-inline`，也不会盖住选中的文字。

- **显示条件**：选区非折叠、`trim()` 后非空，且起止都在 `#messages` 内同一个 `.msg-content` 中。当前会话存在且可写——`state.locked` 为假、`state.approval` 为空（审批卡显示时 composer 隐藏、`#message-input` disabled）、设置面板未打开、不在加载消息——才显示。选区在 textarea/input 内、消息角色标签或按钮 chrome 内、设置面板内、折叠选区、仅空白选区、锁定或审批状态下一律隐藏。
- **更新与清理**：`document` 的 `selectionchange`、`mouseup`、`keyup`（捕获阶段的 `scroll`）以及窗口 `resize`、`#messages` 的 `scroll` 都会重新校验选区：仍有效时重算位置，清空/移出消息/失效时隐藏。`renderMessages()`、打开设置、进入审批（`syncComposerForApproval`）、锁定（`clearSensitiveUi`/`showLockScreen`）与消息重绘都会立即隐藏按钮，不残留幽灵浮层。
- **触发方式**：鼠标点击「引用」时 `mousedown`/`pointerdown` 调用 `preventDefault()`，保持浏览器选区不被清掉，再由 `click` 插入；键盘 `Alt+Q`（同时接受 `code === 'KeyQ'`）在有效消息选区上插入并 `preventDefault()`，焦点在 textarea/input/select/button 等可交互控件时不劫持按键。按钮是普通可聚焦的 `<button type="button">`，Tab 聚焦后 Enter/Space 同样可用；若聚焦使选区消失，仍可用显示时缓存的候选文本插入。
- **插入格式**：选中文本经 `normalizeQuoteNewlines`（`\r\n?` → `\n`）并去掉首尾空白后，由 `formatQuoteText` 生成普通 Markdown blockquote：**每行前加 `> `，空行得到 `> `**。例：`第一行\n\n第二行` → `> 第一行\n> \n> 第二行`（CJK 原样保留）。`buildQuoteInsertion(value, selectionStart, selectionEnd, quoteText)` 在 textarea 当前光标/选区插入（非折叠选区会以引用替换选中草稿，前后原文保留），并用空行 `\n\n` 与相邻文本分隔：若光标前已有文本，末尾换行补到至少两个（已有 1 个则补 1 个，已有 2+ 不叠加）；若光标后有文本，开头换行补到至少两个；空输入框插入后为 `> …\n\n` 且光标放在末尾，方便直接继续输入；光标落在文字中间时前后原文保留，光标移到引用后的新段落起点。已有 `\n`、`\n\n` 或更多换行时不会产生多余分隔。
- **插入后**：先写入 textarea 并 `setSelectionRange` 设置 caret，清空浏览器选区、隐藏浮动按钮并 `focus()` `#message-input`；派发普通 `input` 事件（`new Event('input', { bubbles: true })`）触发既有 `autoGrow()` 自动高度逻辑。`#quote-status` 写入 `quote.inserted`。
- **发送**：没有 quote 元数据或额外 API 字段——引用就是普通用户文本。`Enter` / 发送按钮仍走既有 `handleSend()`，请求体 `POST /api/ui/sessions/{id}/messages` 的 `{text}` 与用户消息内容都包含 `> ` 行和空行分隔。回合进行中（`state.sending`）输入框仍可用：插入引用后 Enter 走 `handleSteer()` 发 `POST .../steer`，同样携带引用文本；成功后 pending steer 气泡也按用户引用规则渲染。
- **用户消息渲染**：`renderEntries` 的 `user/message` 与 `renderPendingSteer` 走 `appendUserQuoteContent`：最多 3 个前导空格加 `>` 开头的连续行（`messageQuoteRanges`，正则等价 DSH 的显式引用行识别；不做 Markdown 懒惰续行、不解析代码围栏）被渲染为 `<blockquote class="md-user-quote" data-user-quote="true">`，外层 `.msg-content.has-user-quote`。`quoteTextOf` 只去掉每行一个 `> ` 标记，其余内容作为纯 `textContent` 放入 blockquote 并保留换行（`white-space: pre-wrap`）；**不解析任意 HTML/Markdown**——`<script>alert(1)</script>`、`<img src=x onerror=…>` 等仍是字面文本，不会创建对应元素或执行。其余用户文本仍由文本节点构成（不再是整段 `textContent`，但内容不变）。assistant 正文的 Markdown blockquote 继续走既有 Markdown 渲染器与 `.md blockquote` 样式；`.md-user-quote` 复用同一左侧边线/次级文字 token。
- **分隔空行的展示（DSH `quote-rule` separator）**：紧邻引用的连续换行每 2 个显示为一个空格（一个空行 → `' '`），超过 2 个时只保留多出的换行（3 个 → 1 个 `\n`，4 个 → 2 个 `\n`）；单个换行仍是字面换行；普通文本内部的换行不变。因此 `前言\n\n> 引用一\n> 引用二\n\n后记` 的 DOM 文本为「前言 」+ blockquote（两行）+「 后记」。
- **安全与 CSP**：没有新增任何 HTML sink——不使用 `innerHTML` / `outerHTML` / `insertAdjacentHTML` / `document.write` / `eval` / `new Function`；用户引用只用 `createElement('blockquote')` + `textContent` 和 `createTextNode` 构造，位置只用 CSSOM 的 `el.style.left/top` 写入（不写 `style="…"` 属性）。CSP 保持 `default-src 'none'; script-src 'self'; style-src 'self'; …`，无 `unsafe-inline` / `unsafe-eval`。
- **i18n**：12 个 locale 各新增 `quote.add`（可见标签）、`quote.label`（aria-label）、`quote.title`（title，含 Alt+Q）、`quote.assistant`（辅助说明）、`quote.inserted`（aria-live 状态）；英文目录共 206 key，`i18n_test.go` 的完整性/引用检查通过。
- **测试**：`settings_runtime_test.go` 的 Node DOM harness 新增 5 个场景（总数 21），使用真实 `app.js` + 模拟原生 `Range`/`Selection`/`selectionchange`/几何 rect：① `formatQuoteText` 的 CRLF/CR、空行、CJK 与 `buildQuoteInsertion` 的空输入框/已有前后文字/选区内替换/caret/空行不叠加；② 用户引用安全 DOM（`<script>`/`<img onerror>` 仍字面文本、分隔空行变空格）、初始 assistant blockquote、非空选区显示与 `mousedown`/`pointerdown` preventDefault、点击插入、`input` 事件自动高度、Enter 发送请求体含 `> ` 与 `\n\n`、发送后的用户消息含 blockquote；③ 折叠/纯空白/textarea/消息 chrome/设置/审批/锁定选区不显示，滚动/resize 重定位或隐藏，选区清空和消息重绘清理；④ `Alt+Q` 在 textarea 焦点不劫持、在消息选区上插入并清选区，缓存文本支持聚焦按钮点击；⑤ sending 期间 `Alt+Q` 插入后 Enter 走 steer，请求与 pending steer 气泡均含引用。`quote_test.go` 的 `TestQuoteStaticContracts` 固定 page 标记/ARIA/`aria-keyshortcuts="Alt+Q"`、app.js 纯函数与事件接线、CSSOM 无 inline style/无 HTML sink、主题 token、CSP 仍严格、12 locale 的 5 个 key 和 harness 接线/场景数。

## 底部会话统计栏

有当前会话且有日志时，输入框下方显示一条 DSH 风格的 `#stats-bar` 细栏；无当前会话、加载中或空会话时隐藏。所有数字都由浏览器端从现有 `entries` 聚合，不新增 API：

| 显示 | 计算 |
|---|---|
| `N 轮 M 步` | `user/message` 条数（一次用户提交）与 `assistant/message` 条数（一次模型调用） |
| `X tok/s` | Σ `assistant/message.usage.completion_tokens` ÷ Σ `assistant/message.duration_ms` × 1000；`duration_ms` 是 Agent 测得的该次 Provider 调用耗时（最小记为 1ms；旧日志或迁移数据没有时省略该项） |
| `P tok · 缓存命中 H%` | `P = Σ usage.prompt_tokens`；`H = Σ usage.cache_hit_tokens / Σ prompt_tokens × 100`（仅当 provider 报告了正的缓存命中 token 时显示） |
| `Σ 总计 T` | `Σ usage.total_tokens`（未提供时退回 prompt + completion） |
| `上下文 C tok` | 最后一次带 usage 的 assistant 请求的 `prompt_tokens`：最近一次请求的上下文大小，**不是**模型 context window 的百分比（mote 没有模型上下文窗口元数据） |

缓存命中 token 的解析：DeepSeek 顶层 `usage.prompt_cache_hit_tokens` 优先，否则 OpenAI `usage.prompt_tokens_details.cached_tokens`，统一映射为 `llm.Usage.cache_hit_tokens`。每项带一个内联 SVG 小图标（activity / database / sigma / ring），沿用主题 token，不引入外部资源；数字使用 `Intl.NumberFormat` 按 locale 格式化/紧凑缩写。统计栏在会话加载、发送完成和切换语言后重绘。旧日志没有 usage 时只显示轮/步。

## 设置、主题与 Host 锁定

左下角侧边栏底部的「设置」按钮打开设置弹窗（`#config-panel`）。弹窗内分成 **4 个标签页**：`#config-tab-model` 模型与连接 / `#config-tab-generation` 生成与上下文 / `#config-tab-appearance` 外观 / `#config-tab-security` 安全与锁定；对应 `role="tabpanel"` 面板 `#config-panel-model` / `#config-panel-generation` / `#config-panel-appearance` / `#config-panel-security`。同一时间只显示当前面板（其余 `hidden`），切换标签只改 `hidden`/ARIA，不重置任何未保存输入或错误状态；每次打开固定选第一页「模型与连接」。tab 是 `type="button" role="tab"`，带 `aria-selected` / `aria-controls` / `tabindex`；tablist 上有 `data-i18n-aria-label="config.tabs.label"`。键盘 ←/→ 循环、Home/End 跳到首/尾并聚焦；Enter 不会误提交。`#config-form` 包含 4 个面板与公共 footer（`#config-message` 与 `#config-cancel`/`#config-save`），保存时隐藏标签里的输入也随表单提交；Esc/取消/关闭/保存/密码操作保持原行为。

- **模型与连接**：协议 `<select id="config-protocol">`（`openai` 兼容 Chat Completions / `anthropic` Messages / `gemini` generateContent）、Base URL、Model、API Key（始终空白，留空保持旧 key，不回显）、**获取模型列表**按钮、可选模型按钮与 `datalist`（详见下节）。
- **生成与上下文**：思考强度 `<select id="config-reasoning">`（默认 / low / medium / high）、初始系统提示词 `<textarea id="config-system-prompt">`（空=内置默认；非空覆盖角色描述但 Host 仍追加每次工具调用必须带 `description` 的规则），以及下述 per-model 上下文/流式项。保存走 `PUT /api/ui/config`；GET 回填全部字段；`password_set` 决定安全区状态。
- **上下文压缩与流式（每模型）**：三个数字输入与两个开关——`#config-context-limit`（`context_limit_tokens`，默认 128000，1..4,000,000）、`#config-compact-after`（`compact_after_tokens`，默认上限的 75%；0 或留空在前端提交 0，由 Host 取 75%）、`#config-keep-recent`（`keep_recent_messages`，默认 100，0..1000）、`#config-send-reasoning`（`send_reasoning` checkbox，默认关闭，回传此前 assistant 的 reasoning 到后续模型请求，见 [llm.md](llm.md)）、`#config-streaming`（`streaming` checkbox，默认开启，关闭后整条链路使用非流式；见 [streaming.md](streaming.md)）。表单有 12 语言帮助文案，提示这些值按模型名分别保存；前端提交前校验整数范围与阈值 `<=` 上限，不合法只显示本地化错误且不发 PUT；保存成功用响应回填生效值（阈值 0 会显示 Host 返回的 75% 实际值）。仅改模型名且未改动上下文数值时，payload 不带这四个字段，让 Host 返回/加载目标模型已存设置；编辑了任一字段则整组发到新模型名下。旧客户端省略这些字段时 Host 保留 per-model 值。
- **外观**：`<select id="config-theme">` 跟随系统 / 浅色 / 深色，保存在 `localStorage["mote.theme"]`，即时在 `<html data-theme="…">` 生效并在下次打开恢复；`system` 使用 `prefers-color-scheme`。CSS 对 `data-theme` 强制亮/暗 token，保留与 DSH 相同的配色、细描边与系统字体。另有 **CLI 默认语言** `<select id="config-cli-language" name="cli_language">`：选项由 `i18n.languages` 动态生成（沿用现有 12 语言 native 名称），保存时随 config PUT 发送 `cli_language`，GET 回填；Host 将其存在全局 settings 的 `cli.language`（默认 `en`，不随模型切换；大小写不敏感规范化成 canonical locale code）。
- **安全**：显示 `password_set` 状态；当前密码（已设置时必填）与新密码（password input，均不写 localStorage/日志；提交后清空）。「保存密码」调用 `PUT /api/ui/security/password`；「移除密码」提交空 `new_password`。已设置后改密码/移除都要当前密码。「立即锁定 Host」在已设密码时可用：`POST /api/ui/lock` 成功后清空界面会话、消息与密码字段，进入全屏锁定屏。
- **锁定屏** `#lock-screen`：页面启动 `GET /api/ui/status` 若 `locked:true`（包括 Host 因加密数据库重启后直接处于锁定态），或刚点立即锁定，即显示密码输入与解锁按钮。此时只调用 `POST /api/ui/unlock`；错误显示本地化错误，成功后重新拉 status / config / 会话并恢复 UI。锁定时 status 的 `schema_version` 为 0。
- **导出**：顶栏「导出会话日志」在无当前会话时禁用；点击通过 `GET /api/ui/sessions/{id}/export` 获取 `wire.SessionExport` JSON，用 Blob 下载 `mote-session-<id>.json`，不包含 API Key/bearer/密码。格式与字段见 [security.md](security.md#相关-api新增) 与 [protocol.md](protocol.md)。

设置、锁定、解锁、插话与导出要求的 Host 行为、密码处理和加密边界见 [security.md](security.md)。

### 获取模型列表（模型与连接标签）

- 入口 `#config-models-fetch`（`type="button"`，带 `#config-models-spinner` 与 `#config-models-fetch-label`）：加载中 disabled、转圈、`aria-busy="true"` 并显示 `config.models.fetching`；重复点击忽略。请求 `POST /api/ui/config/models`，body `{base_url, protocol, api_key?}`。API Key 取当前输入框值（trim）；为空时**仅当**当前 Base URL（忽略尾斜杠）与协议都等于已保存配置且 `api_key_set` 才在 Host 端复用已保存 key（请求不带 `api_key` 字段）；否则前端直接显示 `config.models.need_key`，Host 也会以 400 校验。已存 key 从不回传浏览器。前端另对空 URL / 非 http(s) URL 给出 `config.models.need_url` / `invalid_url` 本地化错误且不发请求。
- 成功：`#config-models-list` 显示可点击的模型按钮（`data-model`，点击填 `#config-model` 并高亮；仍可手动输入），`datalist#config-model-options` 提供输入补全；`#config-models-status`（role=status，aria-live=polite）显示 `config.models.loaded` 数量。加载中先清空旧列表，失败/空结果不写回输入框。
- 失败：`#config-models-status` 加错误样式并显示本地化消息——`MODEL_LIST_TIMEOUT`→`config.models.timeout`、`MODEL_LIST_EMPTY`→`config.models.empty`、其它→`config.models.failed` 带 `formatError`；按钮/转圈恢复可重试，表单内容（URL、Key、Model、上下文、其他标签）保持不变；显示前把本次提交的 key 再次替换为 `[redacted]`（即使 Host/上游错误回显）。关闭设置、锁定或 HOST_LOCKED 会使在途请求的序号失效，迟到响应不写入已关闭面板；重新打开是干净状态。成功返回的模型名若含提交的 key 也会在前端脱敏。
- 协议/端点/超时/错误码细节见 [protocol.md](protocol.md#模型列表发现)。

## 界面语言（i18n）

WebUI 的界面文案集中在嵌入的 `/assets/i18n.js`（独立于 app.js，在页面中先于 app.js 加载）里，支持 **12 种常见语言**：`zh-CN` 简体中文、`zh-TW` 繁體中文、`en` English、`ja` 日本語、`ko` 한국어、`es` Español、`fr` Français、`de` Deutsch、`it` Italiano、`pt-BR` Português (Brasil)、`ru` Русский、`vi` Tiếng Việt。英文是最终 fallback；每个 locale 有同一套 232 个 key，支持 `{name}` 占位符插值、缺失 key 回退英文、显式指定 locale 后立即重绘。新增 key：供应商管理相关 `config.section_providers`、`config.providers.*`（hint/empty/active_badge/activate/delete/delete_confirm/new/cancel_new/add_title/add_hint/name/name_placeholder/activate_on_add/create/editing_hint/current_name/need_name/need_url/need_model/added/activated/deleted/load_failed/failed/list_label）；4 个标签页/模型列表/CLI 默认语言相关 `config.tabs.label`、`config.tab.model`、`config.tab.generation`、`config.models.*`（fetch/fetching/loaded/list_label/need_url/need_key/invalid_url/failed/empty/timeout/hint）与 `config.cli_language` / `config.cli_language_hint`；选区引用相关 `quote.add` / `quote.label` / `quote.title` / `quote.assistant` / `quote.inserted`（12 个 locale 均有）。

- **locale 选择优先级**：URL 查询参数 `?lang=…`（允许 `zh`、`zh-Hans`、`zh-Hant`、`zh-HK`、`pt`、`en-US` 等别名）→ 上次选择保存在 `localStorage["mote.locale"]`（只存语言偏好）→ `navigator.languages / navigator.language` → 英文。首次 `/?key=…&lang=ja` 的 key 兑换 303 会只去掉 `key` 并保留 `lang` 等查询参数；加载时与切换后都用 `history.replaceState` 把 `lang` 写入当前 URL（不增加历史项），并同步 `<html lang>`。
- 顶栏的 `<select id="lang-select">` 用各自 native 名称列出 12 种语言，切换时即时更新状态条、会话列表/空态、消息折叠块的提示与按钮、配置面板、错误与占位文案，以及日期/数字格式（`toLocaleString`），不 reload 页面。页面 HTML 中保留中文 fallback 文本与 `data-i18n` / `data-i18n-placeholder` / `data-i18n-aria-label` 属性，脚本加载后按当前 locale 应用。
- 只有 UI chrome 被翻译；用户/模型正文、thinking 原文、工具参数/结果、错误 message 原文保持原样。工具显示名对 `list_dir` / `read_file` / `write_file` / `edit_file` 提供本地化标签；未知工具显示原名。工具折叠摘要优先显示 `description` 操作描述，展开可看完整描述、调用参数、结果。相关规则见 [tools.md](tools.md)。

`i18n_test.go` 校验：12 语言清单与全部 key/占位符一致性、别名解析与优先级（URL → saved → navigator → fallback）、`t()` 插值/回退、`localStorage` 与 URL 同步；并扫描 page.html 的 `data-i18n-*` 和 app.js 的 `t("…")` 字面量 key 是否存在。Node DOM harness 另验证 zh-CN/en 切换后的动态文案、工具操作描述与旧日志回退，以及底部统计栏的聚合值、格式化与切换语言后的重绘。

## 浏览器 API（仅由 WebUI Client 提供）

这些是 WebUI Client 自己的同源 JSON 接口，不是 Host 的 `/api/v1/*`（Host 的 token 协议见 [protocol.md](protocol.md)）。全部需要 `mote_web_session` cookie。Host 的 `/api/v1/webui` 注册表不属于浏览器 API，`/api/ui/*` 不会暴露或代理它。

| 方法与路径 | 说明 |
|---|---|
| `GET /api/ui/status` | Host 状态 + WebUI 版本 + **`workspace`** + **`sandbox_mode`**（pending/workspace/none） |
| `GET /api/ui/config` | 脱敏配置：active 供应商的 `base_url`、`model`、`api_key_set`、`protocol`、`reasoning_effort` 与全局 `system_prompt`、`context_limit_tokens`、`compact_after_tokens`、`keep_recent_messages`、`send_reasoning`、`streaming`、`password_set`、`cli_language`，以及全部脱敏 `providers` 与 `active_provider_id` |
| `PUT /api/ui/config` | 配置更新请求代理到 Host `/api/v1/config`（含 `provider_name` 重命名 active；上下文/推理开关、`cli_language` 等指针字段原样转发；省略 `cli_language` 保留原值）；返回新的脱敏生效 config |
| `POST /api/ui/config/models` | 模型列表发现代理：body `{base_url, protocol, api_key?}` → `{models:[…]}`（排序去重）；**必须带 `X-Mote-Web: 1` + 同源 + cookie**，缺字段/空列表/超时/上游失败映射为 400/502/504 与 Host 错误码；错误与返回模型名对提交 key 再次脱敏；已存 key 复用规则同下节 protocol |
| `GET /api/ui/providers` | 列出全部供应商与 active id（只含 `api_key_set`，不返回 key） |
| `POST /api/ui/providers` | 新增供应商代理；body `{name,protocol,base_url,model,api_key?,reasoning_effort,activate?}`；需 `X-Mote-Web:1` + 同源；返回 201 `{provider,providers,active_provider_id}` |
| `PUT /api/ui/providers/{id}` | 更新供应商代理（空 API key 保留，`clear_api_key:true` 清空）；需 `X-Mote-Web:1` + 同源；返回 `{provider,providers,active_provider_id}` |
| `DELETE /api/ui/providers/{id}` | 删除供应商代理（active 时自动回退剩余第一项）；需 `X-Mote-Web:1` + 同源；返回新列表 |
| `POST /api/ui/providers/{id}/activate` | 切换 active 供应商代理；需 `X-Mote-Web:1` + 同源；返回 `{provider,providers,active_provider_id}` |
| `GET /api/ui/sessions` | `{sessions:[Session...]}` |
| `POST /api/ui/sessions` | `{title}` → 201 `{session}` |
| `GET /api/ui/sessions/{id}/messages` | `{session, messages:[...model-visible...], entries:[...完整 session_log...]}` |
| `POST /api/ui/sessions/{id}/messages` | `{text}` → 同步运行一轮 Agent，返回与 Host `wire.SendMessageResponse` 相同结构（含 `messages` 与 `entries`）；等待审批期间挂起 |
| `POST /api/ui/sessions/{id}/messages/stream` | `{text}` → 同名同源代理 Host SSE 端点；`200 text/event-stream`，事件为 `wire.StreamEvent`（含 `done.response` 完整响应与 `error`）。校验错误在 SSE 头前返回 JSON 400；须 `X-Mote-Web: 1` + 同源 + cookie；浏览器断开取消上游；错误文本脱敏 Host bearer |
| `GET /api/ui/sessions/{id}/approval` | 透传 Host 的 `wire.ApprovalResponse`（`{"pending":null}` 或 pending 对象：id/tool/description/action/target/reason/workspace） |
| `POST /api/ui/sessions/{id}/approval` | body `{id, approve}` → 透传 Host 决定（200 `{"ok":true,"id","approve"}`；409 `CONFLICT`）；**必须带 `X-Mote-Web: 1` + 同源**，缺字段 400 且不触达 Host |

所有 `POST`/`PUT`（包括 `POST /api/ui/sessions/{id}/approval`）都必须带 `X-Mote-Web: 1`，并在存在 `Origin`/`Sec-Fetch-Site` 时校验同源（`Origin` 的 scheme/host 必须等于请求 Host；`Sec-Fetch-Site` 只接受 `same-origin`/`none`）。缺少自定义头 → 403 `FORBIDDEN`；未带 cookie → 401 `UNAUTHORIZED`。这层校验在调用 Host 之前执行。

错误响应使用与 Host 相同的错误信封（`{"error":{"code":"...","message":"..."}}`）；WebUI Client 转发 Host 错误时会移除 Host bearer 文本。

`/assets/app.js`、`/assets/app.css`、`/assets/i18n.js`、`/assets/vendor/katex.min.js`、`/assets/vendor/katex.LICENSE.txt`、`/assets/logo.svg`、`/assets/favicon.ico` 是同源、需 cookie 的嵌入静态资源。CSP 仍为 `default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`：没有 `unsafe-inline`/`unsafe-eval`，也没有新增 `font-src`（KaTeX 只用 MathML 输出，不加载 webfont）。渲染器把校验过的颜色/字形样式通过 CSSOM `el.style.*` 赋值而不是 `style` 属性，原始 HTML 的 `style` 属性也不会原样写回，因此 `style-src 'self'` 无需放宽。页面只额外加载一个同源 vendored 脚本（`/assets/vendor/katex.min.js`，在 `i18n.js` 之后、`app.js` 之前），没有任何 CDN 或外部字体/图片引用。

## 测试

`go test ./internal/clientweb -count=1`：cookie 兑换、无 cookie/错 key、未授权 API 不触达 Host、缺失 `X-Mote-Web`/跨源拒绝、config 脱敏、会话与消息浏览器 API 全流程（含 `entries`）、静态资源与 XSS 转义、`Run` 的 URL 打印与停止、缺 env；`theme_test.go` 固定 DSH 亮/暗 token；`log_render_test.go` 同时做源码级断言和 Node 最小 DOM harness（node 不存在时跳过），验证工具调用+结果在同一 `<details class="tool-group">` 默认折叠、思维链默认折叠且 summary 为折叠空白后的单行预览（含换行后下一行开头、无实际换行符）、展开 pre 的原文精确保留、孤儿/未完成/错误/截断标注、seq 顺序、summary 的单行省略 CSS、直角单调样式、折叠摘要中 description 展示和旧数据回退、底部统计栏的 `computeSessionStats`/渲染断言；i18n 测试见下节；`stream_api_test.go` 覆盖 WebUI 流式代理的 cookie/CSRF/空文本/转发/done/错误脱敏/config streaming 往返；`settings_runtime_test.go` 的 Node harness 新增流式增量文本与思考、工具状态、done 收敛不重复、error/断流清理、开关关闭走旧端点、与审批卡片共存等场景；并新增发送完成后侧栏标题刷新场景：假 Host 在非流式响应与流式 `done` 后让列表中的标题改变，断言侧栏显示新标题、当前选择/草稿/滚动位置保持，流式期间旧标题不变且审批卡片流程完成后也刷新。`settings_runtime_test.go` 的 Node harness 在 mock DOM 上覆盖设置字段回填与保存、主题切换持久化、密码/锁定/解锁、锁定态启动、插话乐观气泡、导出下载，以及三项上下文输入/`send_reasoning` 开关的默认/回填、保存 payload、阈值 0 自动 75% 回写、三段前端校验、模型切换省略未改字段与 per-model 互不影响；并新增两段**审批卡片**真实 app.js 场景（poll → 显示 description/tool/target/reason/workspace → 输入禁用 → 批准、提交中按钮禁用与不重复 POST → 原 SendMessage 仍挂起 → 同回合第二个审批拒绝 → 外部取消清理 → 完成恢复输入；以及 409 过期提示、500 可重试保留卡片、503 poll 瞬时失败后恢复）。`approval_proxy_test.go` 覆盖审批代理的 GET/POST/CSRF/400/409/502/无 cookie 与 status.workspace；`approval_runtime_test.go` 做审批 HTML/CSS/i18n/key 静态断言并重跑 DOM harness 校验两段审批场景确实执行。`api_test.go` 另验证浏览器 API 对 4 个新配置字段的转发、默认值、切换模型独立性、省略字段保持与 Host 错误透传。真实浏览器冒烟（可选）：设置 `MOTE_EDGE_PATH` 指向 Chromium 内核浏览器并运行 `TestWebUIBrowserAPIDrivesRealHostAndEditsFile`，会新开 profile 用带 key 的 URL 登录，等 `app.js` 拉取配置与会话，断言 `--dump-dom` 中渲染出消息与工具调用；设置 `MOTE_WEBUI_SCREENSHOT` 可保存 1440×1000 截图；设置 `MOTE_EDGE_FORCE_DARK=1` 会加 `--force-dark-mode` 验证暗色主题；设置 `MOTE_WEBUI_LANG`（如 `en`、`ja`、`zh-CN`）会加到 WebUI URL 的 `lang` 查询参数并在 DOM 中断言相应语言的标签。2026-12-24 已用此方式在 Edge headless 下验证 zh-CN 亮色、en 亮色与 ja 暗色界面（含操作描述摘要与底部统计栏的本地化数值），并保存截图。2026-12-24 亮色与暗色都在本机 Edge headless 下通过了 DOM 冒烟并截图检查（页面渲染了用户消息、`edit_file` 调用与结果、最终回答）。像素级视觉未做自动差异回归。

`internal/e2e.TestWebUIBrowserAPIDrivesRealHostAndEditsFile` 用真实编译的 `mote` Host 进程 + 回环 WebUI 运行 + `httptest` 假 OpenAI 服务验证：cookie 登录 → 配置 → 创建会话 → 发消息 → Agent 调用 `edit_file` 改写工作目录文件 → 历史持久化；假 Provider 的 usage 带 `prompt_cache_hit_tokens`，并验证 `duration_ms`、cache 聚合和浏览器 DOM 中的统计栏（1 轮 2 步、80% 缓存命中、总计 38、上下文 20 tok）。

WebUI 注册生命周期测试：`webui_registration_test.go` 覆盖 Run 注册与退出注销、旧 Host 404 容忍、注册失败容忍、退出不删除新链接、锁定态注册以及浏览器页面不泄漏注册 URL；Host 侧见 `internal/host/webui_test.go`，CLI 侧见 `internal/clientcli/web_test.go` 与 `web_integration_test.go`（真实 Host + WebUI + CLI 闭环）。

## 阶段 12B：沙盒状态显示

- `GET /api/ui/status` 透传 Host 的 `sandbox_mode`；WebUI 顶栏 `#host-sandbox` 显示本地化状态（workspace sandbox / sandbox consent pending / NO-SANDBOX MODE）。
- pending 时页面顶部 `#sandbox-banner`（role=status）显示黄色提示：尚未建立沙盒，首次 file/shell/search 调用会请求同意，拒绝则进入无沙盒模式；none 时显示红色加粗 **NO-SANDBOX MODE** 警告：文件与 shell 工具可无审批访问任意路径，工作区边界不生效。workspace 模式隐藏 banner。`handleLocaleChange` 会重绘这两处文字。
- i18n 新增 12 语言 key：`host.sandbox`、`sandbox.mode.workspace`、`sandbox.mode.pending`、`sandbox.mode.none`、`sandbox.pending.detail`、`sandbox.none.detail`。测试：`internal/clientweb/sandbox_ui_test.go` 静态检查标记/CSS/i18n/状态 DTO，`approval_proxy_test.go` 断言 status 代理带 `sandbox_mode`。
- 审批卡片无需新字段：沙盒同意请求的 `tool:"workspace"`、`action:"sandbox"`、`target`/`workspace` 候选路径、description 与 reason 都走现有卡片显示。

## 阶段 16：设置标签页、模型列表与 Markdown

- **设置标签页**：`#config-panel` 拆成 `role="tablist"` + 4 个 `role="tab"`（`type="button"`）+ 4 个 `role="tabpanel"`（`aria-labelledby`/`aria-controls`/`aria-selected`/`aria-hidden 由 JS 同步 `hidden`/`tabindex`）；键盘 ←/→ 循环、Home/End；打开默认第一页；切换只改可见性，不丢输入/错误；`#config-form` 继续作为唯一表单，隐藏面板字段照常提交，`#config-save`/`#config-cancel`/`#config-close`/`#password-save`/`#password-remove`/`#lock-host`/`#config-message` 语义不变。窄屏下 `.config-tabs` 横向滚动、`.modal` 为 flex 列且 `overflow:hidden`，只有 `.tab-panel` 纵向滚动。
- **模型列表**：新增 `POST /api/v1/config/models` 与 `POST /api/ui/config/models`，三协议（OpenAI 兼容 GET {base_url}/models Bearer；Anthropic v1/models x-api-key + anthropic-version + 分页；Gemini v1beta/models x-goog-api-key + pageSize=1000 + nextPageToken）结果排序去重；key 留空仅当 base_url（忽略尾斜杠）与协议匹配已保存配置时复用；错误码 `MODEL_LIST_FAILED`（502）/ `MODEL_LIST_TIMEOUT`（504）/ `MODEL_LIST_EMPTY`（502）；不跟随重定向；key 不写日志/响应/错误，上游错误 body 截断并脱敏，模型名中意外含 key 也会替换成 `[REDACTED]`。测试见 `internal/host/models_test.go`、`internal/llm/modellist/modellist_test.go`、`internal/llm/{openai,anthropic,gemini}/models_test.go`、`internal/clientweb/models_proxy_test.go`。
- **Markdown**：`markdown_test.go` 的 Node harness（阶段 16 时 8 组场景）验证标题/段落/换行、强调/嵌套、列表/任务列表、引用/分隔线、围栏代码（含未闭合）、链接白名单/自动链接、未闭合语法；原始 HTML 与表格/数学在阶段 21 改为白名单渲染并扩展到 14 组（见下节）；`settings_runtime_test.go` 的 DOM 场景（共 21）：标签页点击/键盘/ARIA/未保存状态/隐藏字段保存/Esc 重开；模型列表本地校验/loading/成功点选/manual 输入/失败脱敏/超时/空列表/重试/已存 key 复用/关闭失效；Markdown 流式增量 + XSS 片段 + done 收敛不重复；发送完成后侧栏标题刷新（非流式与流式 done、保留当前选择/草稿/滚动、审批流完成后同样刷新）；以及 5 个选区引用场景（纯格式/插入、用户引用安全渲染 + 点击命中 + 发送请求、隐藏状态/滚动与 resize 清理、Alt+Q 与可聚焦按钮、sending 期间 steer）。
- **CLI 默认语言**：`GET/PUT /api/v1/config` 的 `cli_language`（全局 settings `cli.language`，默认 en；PUT 用 `*string` 可选，nil 保留；去空白大小写规范化 12 codes；显式空串重置 en；其它非法 400 不产生部分写入；仅 `cli_language` 的 PUT 在其它字段全空时可先于模型配置使用）。WebUI 外观标签的 `#config-cli-language` 随保存 PUT/回填。测试见 `internal/host/cli_language_test.go`、`internal/clientweb/cli_language_test.go` 与 DOM 场景。CLI 自身读取/参数在 CLI 侧实现。

## 阶段 21：GFM 表格、安全内联 HTML 与离线 LaTeX

- **表格**：见「Markdown 渲染」的 GFM 表格条；`.md-table-wrap` 横向滚动、`.md-table` 细线主题表格、`md-align-*` 对齐、转义 `\|` 与列数校验。
- **HTML sanitizer**：`assets/app.js` 内新增 `markdownParseHtmlTagAt` / `markdownParseHtmlAttrs` / `markdownCreateHtmlElement` / `markdownSkipDangerousElement` / `markdownApplySafeStyle` / `appendMarkdownHtmlBlock`。白名单标签、属性与样式范围见上；所有节点通过 `createElement`/`createTextNode` 重建（无 HTML sink）；危险容器整段丢弃；`on*`/`class`/`id`/未知属性不复制；`a[href]` 复用 `markdownSafeUrl`（仅 http/https/mailto）并强制 `target="_blank" rel="noopener noreferrer"`。
- **样式**：仅 `color`、`background-color`、`font-weight`、`font-style`、`text-decoration` 五个属性；严格正则/长度校验并拒绝 `url()`、`expression()`、`var()`、转义、注释、`!important` 与额外声明；通过 CSSOM `el.style.*` 赋值（CSP `style-src 'self'` 保持不变）；`<font color>` 同样经颜色校验。
- **LaTeX**：`$…$` / `\(…\)` / `$$…$$` / `\[…\]`；防货币规则、`\$` 转义、代码跨度/围栏/HTML 块不解析；KaTeX 0.19.1 通过 npm `katex@0.19.1` 的 `dist/katex.min.js` vendoring 到 `internal/clientweb/assets/vendor/katex.min.js`（MIT，`katex.LICENSE.txt`、`README.md` 记录来源与 SHA-256），由 `client.go` 的 `go:embed` 打进二进制并由 `/assets/vendor/katex.min.js` 同源提供（同样需要 cookie；`/assets/vendor/katex.LICENSE.txt` 提供许可证文本）；`page.html` 在 `app.js` 前加载。使用 `output:'mathml'`、`throwOnError:true`、`trust:false`、`strict:'ignore'`，不引入 KaTeX CSS/webfont，不需要新增 CSP 指令；非法 TeX 降级为 `.md-math-error` 原文节点，缺少 KaTeX 时降级为 `.md-math-fallback`。
- **已知限制**：只用 KaTeX 的 MathML 输出，排版质量/字体取决于浏览器原生 MathML 支持（现代 Chromium/Edge、Firefox、Safari 可用；很旧的浏览器可能只显示语义 MathML 文本）；不含 mhchem 等 contrib 扩展；`trust:false` 下 `\href`、`\htmlStyle`、`\includegraphics` 等需要 trust 的宏不可用；HTML 块内不解析 Markdown 与数学；不支持的标签（含 `img`/`video`/`audio`/`form` 控件）被剥离，不能嵌入远程媒体；`style` 仅支持五个属性，`position`/`width`/`background-image`/`font-size`/自定义属性等被忽略；`text-decoration` 仅支持 `none|underline|line-through|overline` 组合；原始 `<math>`/MathML 不被允许（仅 KaTeX 产出的 MathML 进入 DOM）；`$…$` 的闭合规则按 GFM/Pandoc 惯例（闭 `$` 后不能紧跟数字）可能让 `$x$2` 这类文本保持字面量。
- **测试**：`markdown_test.go` Node harness 14 场景（含 KaTeX）；`TestRichRenderStaticContracts`/`TestVendoredKatexRuntime` 固定静态契约与许可证；`client_test.go` 验证第三个脚本顺序、vendored 资源的 cookie 保护/内容类型/CSP/许可证；`settings_runtime_test.go`（兼 `approval_runtime_test.go` 复用）流式场景覆盖 `<b>`、表格、`$E=mc^2$` 与 `$5` 的 live/final 一致性；`node --check assets/app.js`；`go test ./internal/clientweb -count=1`。**未做真实浏览器截图/像素回归**：本环境 Edge headless 被沙箱阻止启动，MathML 的视觉排版与 CSSOM 样式在真实 Chromium 下的最终观感未自动截图验证；DOM/HTML 语义与 CSP 兼容性由单测与规范依据保证。


## 阶段 42–44：多供应商与配置对等

- **多供应商**：Host 保存多个 LLM 供应商 profile（id/name/protocol/base_url/model/api_key/reasoning_effort）与全局 active；旧单一配置第一次读取时自动迁移为 `default`。WebUI 通过同源代理调用 Host `/api/v1/providers*`；表单继续使用 `GET/PUT /api/ui/config`（含 `provider_name`）更新 active profile 及全局设置。旧接口与 legacy settings 镜像保持兼容；API Key 永不回显。协议细节见 [protocol.md](protocol.md#多供应商配置)。
- **设置中心供应商区**（`#config-panel-model` 顶部）：`#config-providers-list` 展示每个供应商（名称/协议/base_url/model/active 徽标与 api_key_set）；每个非 active 项有「设为当前」，删除为两次点击确认（第一次进入确认态，无 `window.confirm`）；`#provider-new` 展开新增面板（name/protocol/base_url/model/api_key/reasoning_effort + 默认勾选激活），保存后重新拉取配置与列表；错误/成功经 `#config-message` 显示，提交的 key 从错误中脱敏；请求序号防止旧响应覆盖新状态。
- **当前供应商编辑**：`#config-provider-name` 可重命名 active；主表单仍覆盖全部连接、思考强度、system prompt、context/compact/keep-recent、send_reasoning、streaming、语言等设置；模型列表获取沿用当前表单，密码设置/修改/移除、锁定/解锁与主题保留。所有配置操作与 CLI/TUI `/config ...` 对等（主题为浏览器本地偏好）。
- **CLI/TUI**：`/config`、`/config set FIELD VALUE`（含 provider_name/protocol/reasoning_effort/system_prompt/context_limit_tokens/compact_after_tokens/keep_recent_messages/send_reasoning/streaming/language）、`/config models`、`/config provider [list|add|use|remove|rename]`、`/config lock|unlock`、`/config password set|remove`；命令和引号/脱敏规则见 [cli.md](cli.md#完整配置命令多供应商与-webui-对等)。
- **测试**：Go `providers_proxy_test.go`（代理 CRUD、CSRF/方法/错误映射 400/404/409/423、key 脱敏、旧客户端 config 兼容）、`providers_ui_test.go`（markup/CSS/JS 接线、12 locale 文案）；Node DOM `settings_runtime_test.go` 新增供应商管理场景（列表/active/编辑重命名/切换/新增校验/激活与否/409/key 脱敏/两次确认删除/自动回退/空列表），共 22 个场景。`go test ./internal/clientweb -count=1` 通过。
