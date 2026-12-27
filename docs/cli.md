# CLI 交互式输入与 NORMAL 模态键位

mote 的 CLI 有两种接口模式：

- 默认 **tui**：在真正交互的 TTY（stdin 与 stdout 都是控制台）上启用对话优先的
  全屏多行输入框，并保留一套类 Vim 的 NORMAL 模态编辑扩展键（不是完整 Vim）。
- **ansi**（旧终端兼容）：无论 stdin/stdout 是否 TTY，都走经典逐行界面（mote> ），
  不进入 raw 模式/备用屏幕，不输出任何 ANSI Escape，也不做 Markdown SGR 渲染。

在管道、重定向、测试中，tui 模式会自动回退到经典逐行界面。
交互布局与键位沿用主流终端代理 CLI 的常见约定（Enter 提交、Ctrl+J 换行、
/ 命令、Esc 中断等）；mote 的界面与任何第三方产品无关，也不是其官方组件。

## 启动与模式选择

```sh
./mote                      # TTY 上默认进入全屏交互输入框（--cli-mode=tui）
./mote --cli-mode=ansi      # 无 ANSI Escape 的经典逐行兼容模式（TTY/管道皆可）
./mote --cli-vim=false      # 旧别名，等价于 --cli-mode=ansi
./mote --client web         # CLI 不在列表里时不会启动 CLI
./mote | cat                # stdout 不是 TTY：tui 自动回退逐行界面
printf '/status\n/quit\n' | ./mote
```

- `--cli-mode` 是顶层 string flag，值 `tui`（默认）或 `ansi`（大小写不敏感）。
  非法值返回 usage error。
- `--cli-vim` 是旧 bool flag（默认 true），仍受支持：`--cli-vim=false` 等价于
  `--cli-mode=ansi`，`--cli-vim=true` 等价于 `--cli-mode=tui`。**显式同时给两个
  flag 且互相矛盾**（如 `--cli-mode=tui --cli-vim=false` 或
  `--cli-mode=ansi --cli-vim=true`）会返回清晰的 usage error；一致时正常接受。
- 优先级：显式 flag > 环境变量 > 默认 tui。显式 `--cli-mode` / `--cli-vim` 会覆盖环境变量，
  显式 flag 存在时忽略无效的环境值。
- Starter：`--cli-mode` / `--cli-vim` 解析后通过环境变量传给 `--role client-cli`
  子进程：`MOTE_CLI_MODE=tui|ansi`，同时兼容写入 `MOTE_CLI_VIM=1|0`。不会把主机
  令牌放进 argv。
- 顶层 starter 与直接运行 `--role client-cli` 都使用同一解析规则：不给 flag 时读取
  `MOTE_CLI_MODE=ansi|tui`；`MOTE_CLI_VIM=0/false/off/no/classic` 仍作为旧别名
  等价 ansi。环境里两者同时存在且不一致时以 `MOTE_CLI_MODE` 为准；
  `MOTE_CLI_MODE` 非法会返回 usage error。（Starter 给子进程总是写一致的两个值。）
- 只有 tui 模式才检查 stdin 与 stdout 是否都为终端句柄；ansi 模式不依赖 TTY 检测，
  即使两者都是终端也走逐行模式。终端初始化（raw 模式 / Windows VT 模式）失败时
  打印 warning 并自动回退逐行模式，不会把终端留在半截状态。
- 全屏界面使用备用屏幕（alternate screen）。进入时依次启用 bracketed paste 与
  xterm 鼠标上报（DECSET 1000 普通跟踪 + 1002 按住拖动上报 + SGR 1006 坐标：
  `ESC[?1000h ESC[?1002h ESC[?1006h`）；退出（/quit、/exit、EOF、上下文取消、错误或
  panic 路径）时由 defer 按相反顺序恢复：先关闭 SGR 坐标（`ESC[?1006l`）、再关闭
  按住拖动上报（`ESC[?1002l`）、再关闭普通跟踪（`ESC[?1000l`），然后关闭 bracketed
  paste、恢复光标显示、离开备用屏幕、恢复 Windows 控制台模式或 Linux termios。主屏
  内容保留。鼠标模式只在交互 TUI 的备用屏幕期间开启；经典逐行、非 TTY 管道与
  `--cli-mode=ansi` 完全不输出这些序列。
- 全屏会话的聊天记录只显示在备用屏幕中，退出后不会写入主屏滚动区；需要保留内容
  请使用 :export [file] 或 WebUI / Session Log 导出。

## 界面语言（`--lang` 与持久化默认）

CLI 的静态界面文案支持 12 种语言；**默认是英语（en）**。语言只影响本机 CLI 的静态
UI（启动摘要、`/help`、命令输出标签、TUI 状态/占位符/flash、审批卡片、快捷键面板、
streaming live 状态、sandbox 摘要等），不会修改 Host/Agent 的模型输入、系统提示词，
也不修改 WebUI 自己的 locale 设置。模型回复、工具名/参数/结果、用户输入、上下文以及
命令名和 flag 名称保持原样。

支持的语言代码（与 WebUI 的 12 个 locale 相同，顺序如下）：

`en`, `zh-CN`, `zh-TW`, `ja`, `ko`, `es`, `fr`, `de`, `it`, `pt-BR`, `ru`, `vi`

### 启动参数、环境变量与优先级

```sh
./mote --lang zh-CN                 # 简体中文 TUI（本次启动）
./mote --language ja                # --language 是 --lang 的别名
./mote --lang=pt_br                 # 大小写不敏感，下划线等同连字符 → pt-BR
MOTE_CLI_LANG=fr ./mote             # 环境变量（未显式给 flag 时）
./mote --lang ja --help             # 用法/帮助文本也按所选语言输出
```

解析优先级（从高到低）：

1. 显式 `--lang CODE` / `--language CODE`；
2. 环境变量 `MOTE_CLI_LANG`；
3. Host 数据库 settings 表的全局设置 `cli.language`（通过 `GET /api/v1/config`
   的 `cli_language` 字段读取，默认 `en`）；
4. 默认 `en`。

- 显式 flag 会覆盖环境变量（即使环境变量的值无效也不报错）；环境变量/flag 只影响本次
  启动，**不会改写数据库**。未显式给语言时，CLI 先获取 `/config` 再决定最终 UI 语言：
  `cli_language` 为可识别 locale 时使用它，空值或无法识别的值回退 `en`。
- 值规范化（大小写不敏感、去首尾空白、`_` 等同 `-`）：精确代码如 `zh-cn`、
  `pt-br`；语言基名 `en`/`ja`/`ko`/`es`/`fr`/`de`/`it`/`ru`/`vi`；
  `zh`、`zh-Hans`、`zh-SG` → `zh-CN`；`zh-Hant`、`zh-HK`、`zh-MO` → `zh-TW`；
  `pt`、`pt-PT` → `pt-BR`；带地区后缀的写法按基名映射（`en-US` → `en`、
  `ja-JP` → `ja`、`fr-CA` → `fr` 等）。
- 不支持的语言是 usage error，并列出全部可选 locale（例如
  `invalid --lang "xx": unsupported language; supported locales: en, zh-CN, ...`）。
  空字符串的显式 `--lang=` 也非法。`MOTE_CLI_LANG` 无效时同样报 usage error。
- Starter 会把顶层 flag/env 解析出的**显式**语言通过 `MOTE_CLI_LANG` 传给
  `--role client-cli` 子进程；未显式选择时不写这个变量，让 CLI 自己读取 Host 的
  `cli_language`。直接运行 `--role client-cli --lang ja` 或设置 `MOTE_CLI_LANG` 也生效。
  `--lang` 连同 `--role host` 等其它角色也会被提前校验（非法值报 usage error）。
- 解析仍保持“flag > 环境变量 > 默认”；DB 设置位于环境变量与默认值之间，不会阻断显式
  flag/env。

### 持久化默认语言：`/config set language`

```text
/config show                    # 显示 base_url/model/streaming/language 等（API key 仍脱敏）
/config set language zh-CN      # 持久化到 Host 的 settings key cli.language
/config set language en         # 恢复英文默认
```

- `/config show` 输出增加一行 `language: <code>`（无设置时显示 `en`）。
- `/config set language <code>` 调用 Host 更新 `cli_language` 并持久化；值按上面的规则
  规范化成 canonical 代码（如 `zh_cn` → `zh-CN`）。非法值在 CLI 端就是 usage error
  （列出可选 locale），不会发出更新；Host 端也会 400 校验。未配置模型时也可以只设置
  语言（Host 接受仅 `cli_language` 的 PUT）。
- 新设置对**下一次新启动的 CLI** 生效（当前会话的 UI 语言保持不变；`/config show`
  会立即显示新值）。`/config set language` 写入的是全局默认；本次显式 `--lang` /
  `MOTE_CLI_LANG` 仍可临时覆盖而不写入 DB。
- CLI 从不直接打开 SQLite；语言设置由 Host 的 `/api/v1/config` 读写。

### 完整配置命令（多供应商，与 WebUI 对等）

`/config` 命令族同时服务于 TUI 的 `:config ...`、交互式 TUI 的 `/config ...` 与经典逐行 / ANSI 模式；三者都进入同一个 `repl.command` → `repl.config` 分发器。多供应商升级后：

```text
/config                                   # 同 /config show
/config show
/config set FIELD VALUE
/config set URL MODEL [KEY]               # 旧快捷写法，保留
/config models
/config provider [list]
/config provider add NAME PROTOCOL URL MODEL [KEY] [--activate]
/config provider use NAME|ID
/config provider remove NAME|ID
/config provider rename NAME|ID NEW_NAME
/config lock
/config unlock PASSWORD
/config password set NEW                  # 尚无密码时
/config password set CURRENT NEW          # 已有密码时
/config password remove [CURRENT]
```

#### `/config` / `/config show`

- 保留原有前 5 行及顺序：`base_url`、`model`、`api_key_set`、`streaming`（active 模型生效值）、`language`（规范化后的 `cli_language`，未设置为 `en`）。
- 追加展示 active 供应商完整字段：`provider_id`、`provider_name`、`protocol`、`reasoning_effort`（空显示 `(none)`）；全局字段：`system_prompt`（带引号转义，多行显示为 `\n`）、`context_limit_tokens`、`compact_after_tokens`、`keep_recent_messages`、`send_reasoning`、`password_set`。
- `providers:` 下列出全部已保存供应商，一行一个，字段齐全：`id`、`name`、`protocol`、`base_url`、`model`、`reasoning_effort`、`api_key_set`、`active`；active 行以 `* ` 标记并带 `active: true`，非 active 行以空格缩进。没有供应商时显示 `providers:` 后跟 `  (none)`，`provider_id` / `provider_name` 显示 `(none)`。
- API key 与密码永不出现在输出中，只有 `api_key_set` / `password_set` 布尔值。供应商名称、URL、模型等动态值的控制字符会被安全折叠或转义，不会向终端注入转义序列。

#### `/config set FIELD VALUE` 与引号

支持的字段（大小写不敏感）：

| 字段 | 说明 |
| --- | --- |
| `provider_name` | 重命名 active 供应商（经 `provider_name` 字段发给 `PUT /api/v1/config`） |
| `protocol` | `openai` \| `anthropic` \| `gemini`（Host 校验） |
| `base_url` | active 供应商的 http(s) 地址 |
| `model` | active 供应商的模型 |
| `api_key` | 设置/轮换 active 供应商的 key；空串表示保留已存 key |
| `reasoning_effort` | 空串（清空）\| `low` \| `medium` \| `high` |
| `system_prompt` | 系统提示词；长文本请加双引号；`""` 清空 |
| `context_limit_tokens` | 整数；Host 校验范围与依赖关系 |
| `compact_after_tokens` | 整数；Host 校验 |
| `keep_recent_messages` | 整数；Host 校验 |
| `send_reasoning` | `true`/`false`/`1`/`0`（也接受 `t`/`f` 等 ParseBool 形式） |
| `streaming` | 同上；并立即更新当前进程的 `repl.streaming` |
| `language` | 12 locale 之一，按既有规则规范化（`zh_cn` → `zh-CN`）；只写 `cli_language` |

- 参数按命令行风格切分：空白分隔参数；双引号可包裹含空格的值（如 `/config set system_prompt "You are helpful."`、`/config set provider_name "My Provider"`、`/config provider add "Work Claude" anthropic https://.../v1 claude-x "sk-..." --activate`）；引号内/外可用反斜杠转义：`\"`、`\\`、`\n`（换行）、`\t`、`\r`，其余 `\x` 取字面 `x`；单引号是普通字符。未闭合的双引号或末尾悬空反斜杠是 usage error。
- `""` 是真实的空参数：可清空 `system_prompt`、`reasoning_effort`（空 `protocol` 由 Host 默认 `openai`）；`base_url`/`model` 为空仍是缺失字段错误。用双引号传入数字（如 `context_limit_tokens "128000"`）会去掉外层引号后按整数解析。
- 字段后有多余未加引号的词（如 `/config set system_prompt hello world`）会报 usage error 并提示加双引号，不会误当旧快捷写法。
- 布尔值非法、整数解析失败都会在 CLI 端给出带字段名的本地化错误（不发出更新请求）；整数范围/依赖、URL、protocol、reasoning_effort 等语义校验由 Host 做，Host 的 400 错误原样显示。带 `api_key` 的更新（字段形式或旧快捷形式）如果 Host/代理在错误里回显了该 key，CLI 会把错误里的 key 替换为 `[redacted]`；成功输出里也没有 key。
- 非 language 的单字段更新都随请求发送当前 active 的 `base_url`+`model`（`PUT /api/v1/config` 新语义：更新 active provider 并应用全局字段）；与旧客户端一致，未配置 endpoint 时仅 `language` 可单独更新。`language` 更新保持原仅 `cli_language` 的请求形状（空的 base_url/model + cli_language 指针）。
- 旧快捷 `/config set URL MODEL [KEY]` 保留：2 或 3 个参数且不是已知字段名即按 URL/MODEL/[KEY] 处理；原有缺失值、旧快捷的校验提示（`missing ...`）与 `api_key` 脱敏不变。
- `language` 只持久化 Host 全局默认，新启动的 CLI 才使用；当前会话 `r.lang` 不变，`/config show` 立即显示新 `language`。
- 成功更新后打印完整 `/config` 输出（包含 active id/name/各字段/providers）并同步 `repl.streaming = cfg.Streaming`。

#### `/config models`

- 无参数。读取当前 `GET /api/v1/config` 后调用 `POST /api/v1/config/models`，请求体带 active 的 `base_url` 与 `protocol`，`api_key` 恒为空（不向请求写 key）；Host 只在 base_url/protocol 匹配时复用已存 key。
- 输出 `models (N):` 与每行 `  - <model-id>`（控制字符会被安全折叠）；空目录输出本地化 no-models 文案（成功）。
- 未配置 endpoint 时本地报既有 `missing base_url/model`；Host 报错原样显示（错误中不回显 key）；多余参数是 usage error，不发请求；Host 锁定（423）时显示解锁提示。

#### `/config provider ...`

- `provider` 或 `provider list`：调用 `GET /api/v1/providers`，以与 `/config show` 相同的 `providers:` 格式列出（不带全局字段）。
- `provider add NAME PROTOCOL URL MODEL [KEY] [--activate]`：`POST /api/v1/providers`。`--activate` 可出现在参数任意位置；当前无 active 时 Host 总会让新供应商成为 active，已有 active 时必须带 `--activate` 才切换。成功打印 `added provider NAME (ID)` 及新 provider 列表；API key 可省略（`api_key_set: false`），错误回显 key 时一律 `[redacted]`。
- `provider use NAME|ID`：先 `GET /api/v1/providers`，按 **id（大小写不敏感）或 name（去首尾空白、大小写不敏感）** 唯一解析后 `POST /api/v1/providers/{id}/activate`。成功打印 `active provider: NAME (ID)`、列表，并刷新 `repl.streaming`（active 模型变化可能改变生效的 streaming）。0 个匹配报 not found；多个匹配（例如名字与 id 冲突）报 ambiguous 并列出候选 `name (id)`，请改用 id；这两种情况都不会发出 activate 请求。
- `provider remove NAME|ID`：解析后 `DELETE /api/v1/providers/{id}`；成功打印 `removed provider NAME` 及 Host 返回的新列表。删除的是 active 时由 Host 自动激活剩余第一项（列表会标出新的 `*`/`active: true`），删除最后一项后 active 为空（`providers:` 后接 `  (none)`）；同时刷新 `repl.streaming`。
- `provider rename NAME|ID NEW_NAME`：解析后 `PUT /api/v1/providers/{id}`。按契约该 PUT 为全量替换：CLI 回传列表里已有的 `protocol`/`base_url`/`model`/`reasoning_effort` 与新 `name`，`api_key` 留空（保留已存 key，不发送 `clear_api_key`），`activate` 为 false；不改变 active。成功打印 `renamed provider OLD to NEW` 及列表。
- `add` 参数不足/过多、未知 `--flag`、未知子命令、`use`/`remove` 缺参、`rename` 少新名字等均为本地化 usage error（`usage: /config provider ...`）。
- Host 校验错误（重名 409、未知 id 404、非法 protocol/URL、空名字等）直接显示其 message；provider add 的错误若回显提交的 API key，会被替换成 `[redacted]`。

#### `/config lock`、`/config unlock` 与密码

- `/config lock`：`POST /api/v1/lock`。成功打印本地化 locked 提示（数据库已加密）；未设置密码时显示 Host 的错误（`set a password before locking the host`），不会进入锁定态。重复锁定 Host 返回 locked=true，CLI 正常打印提示。
- 锁定后除安全路由外其他 API 都返回 423；`/config`、`/config models`、`/config provider ...`、`/config password ...` 会显示本地化解锁提示（`host is locked: use /config unlock PASS to unlock it`），不会尝试修改。
- `/config unlock PASSWORD`：`POST /api/v1/unlock`。密码可含空格（双引号）；成功后打印解锁提示并尝试用 `GET /api/v1/config` 刷新 `repl.streaming`。密码错误显示 Host 的 `invalid password` 错误；如错误正文回显了提交的密码，CLI 会把提交的密码替换为 `[redacted]`，绝不输出密码原文。
- `/config password set ...`：先 `GET /api/v1/config` 读取 `password_set`。无密码时语法是 `set NEW`；已有密码时必须 `set CURRENT NEW`（只给一个参数会报 `a password is already set...` 的 usage error，不发请求）。调用 `PUT /api/v1/security/password`（`PasswordUpdateRequest`），成功打印 `host password updated`；当前密码错误 401、新密码过长 400 等错误中的 current/new 密码同样会被替换为 `[redacted]`；锁定状态下不能改密码（显示解锁提示）。
- `/config password remove [CURRENT]`：无密码时使用 `set NEW` 的提示；已有密码时必须给 `CURRENT`，调用 `PUT /api/v1/security/password` 且 `new_password` 为空（删除密码，成功打印 `host password removed`）；错误里的密码同样脱敏。`password_set` 可在 `/config show` 查看。
- 所有密码参数只出现在发往 Host 的 JSON 请求体里；CLI 输出、错误行、usage 提示都不会回显它们。

> WebUI 主题是浏览器本地偏好，不属于 Host 配置，因此 CLI 没有对应命令：这是契约明确的对等范围之外。


### 本地化范围与布局

- 本地化：启动摘要（connected 行、提示行、config 摘要、sandbox 模式/pending/warning
  说明、配置读取 warning）、`/help` 整页与斜杠命令说明、`/status` `/version`
  `/config` `/sessions` `/chos` `/new` `/use` `/history` `/export` `/web` 的输出标签与错误、
  `/config` 的校验提示、`/export` 保存结果、TUI 的 INSERT/NORMAL 状态徽标与
  CHAT/COMMAND 路由、状态行提示、输入占位符、flash 消息、NORMAL 冒号命令帮助、快捷键
  面板（标题/分组/说明/滚动提示）、审批卡片与 y/yes n/no 提示、streaming live
  （Streaming/Thinking/压缩/工具运行中 完成 出错）、错误前缀、sandbox 说明等。
- 会话分页的条目/页脚/页码与索引错误（`cmd.sessions.item`/`footer`/`invalidPage`/
  `pageOutOfRange`、`cmd.use.indexOutOfRange`）、帮助与 `?` 面板的翻页说明同样覆盖全部 12 个 locale。
  `/chos` 的斜杠说明、命令表行、经典模式提示、空列表/加载失败错误、选择器标题/范围/提示
  （`slash.chos`、`cmd.help`、`cmd.chos.*`、`picker.*`、`help.note.chos`）也覆盖全部 12 个 locale。
- `/web` / `:web` 文案（`slash.web`、`cmd.web.unavailable`、`cmd.web.url`、`cmd.help` 的 `/web` 行、`help.note.commands2` 的 `:web`）覆盖全部 12 个 locale；URL 输出一律使用 `mote web: %s`。
- 多供应商/配置对等新增的命令行文案（`cmd.config.help`、`cmd.configUsage`、`slash.config`、`help.note.config`、`cmd.config.provider*`、`cmd.config.models*`、`cmd.config.password*`、`cmd.config.locked`/`unlocked`/`hostLocked`、`cmd.config.unterminatedQuote`/`extraArgs`/`invalidBool`/`invalidNumber` 等）覆盖全部 12 个 locale；字段名、命令名与 `--flag` 保持不翻译，`/config` 的 `base_url`/`model`/`api_key_set` 等字段标签沿用原有技术字段名。
- 未翻译：模型回复与推理正文、工具名/参数/结果、用户输入、AGENTS/上下文、命令名、
  `--flag` 名、`INSERT`/`NORMAL`/`CHAT`/`COMMAND`/`APPROVAL` 等模式 token、
  `docs/cli.md` 等路径。中文文案作为 `zh-CN` 目录保留（旧中文默认值即 zh-CN 翻译）。
- 快捷键面板按**终端显示宽度**（CJK 宽字符、西里尔等均按 cell 宽度）测量列宽/折行/
  滚动；翻译后 key 列超过 26 列会截断并保留对齐，窄终端（<58 列）退化为单列；标题、
  行与页脚都受宽度约束。TUI 状态行/占位/审批提示按宽度选择候选或截断，不越界。
- ANSI / 行模式（`--cli-mode=ansi`、管道、非 TTY）使用对应语言的纯文本提示（含
  `[思考]`/`[thinking]` 等 thinking 前缀、审批 banner），仍保证不输出任何 ANSI
  Escape；Markdown 仍原样输出。未知 key 或缺失翻译运行期回退英文（测试保证 12 个
  locale 的 key 完整、格式动词一致）。
- Host 的模型配置/Agent 系统提示不受 CLI 语言影响；WebUI 的 locale 仍由 WebUI 自己的
  检测/设置管理，两边互不写入。

## 界面

> 本节及后文的界面示例使用 `--lang zh-CN` 的中文文案；默认 `en` 下为对应的英文文案
> （例如状态徽标为 `● INSERT · typing`，占位符为 `Type a message, or / for commands …`）。

```text
 对话 / 工具调用 / 错误 / 命令输出（可滚动，行宽自适应）
 ...
 ────────────────────────────────────────────────────────────────
 ❯ 输入的消息第一行
   第二行（多行输入在这里增长，超过上限时随光标滚动）
 ────────────────────────────────────────────────────────────────
 ● INSERT · 输入 › CHAT  Enter 发送 · Ctrl+J 换行 · ? for shortcuts      Ln 1/1
```

- 顶部是 transcript：启动摘要、用户输入回显（❯）、assistant 回答（Markdown → ANSI
  SGR 渲染）、工具调用与对应结果合并成的折叠工具条目、斜杠命令输出、错误
  （红色 error: ...）、中断提示。
  工具条目默认单行 `→ [1] read_file · 操作 description`（只有编号、工具名和
  description，不含参数/结果/字数预览），详见“工具条目折叠与展开”。
  transcript 会自动换行并可 PageUp/PageDown 或鼠标滚轮上下滚动（滚轮每格 3 行）；
  滚回时状态行显示 "↥ 回溯 N 行"。也可在可见 transcript 上左键拖选，或 NORMAL 按 `v`
  进入键盘选区后按 Enter/y 引用（见「选区引用」）。
- 输入框上方与下方各有一条 ─ 分隔线；首行前缀 ❯（NORMAL 的 : 命令输入前缀为 `: `），
  续行两空格；输入框随内容增长，最多 8 行，再长就随光标滚动（首行显示 ↥ 表示上有隐藏行）。
- **模式标签**在底部状态行最左侧，始终可见：
  - ● INSERT · 输入：默认输入状态，直接打字即可。
  - ● NORMAL · 模态：按 Esc 进入的 NORMAL 模态编辑（类 Vim 键位，非完整 Vim）。
  - 其后是路由标签：CHAT（普通对话）或 COMMAND（输入以 / 开头，或在 NORMAL 按 :
    进入 : 命令输入）。同一输入框靠 / 或 : 路由，不会互相冲突。
- 在 NORMAL 中按 `:` 在底部打开 `: ` 命令输入行（前缀 : 可见）；此时路由为 COMMAND，
  原聊天草稿和光标保持不变。Enter 执行，Esc / Ctrl+C 取消，↑/↓ 翻 : 命令历史。
  命令执行完或取消后仍回到 NORMAL；提交 / 对话时才回到 INSERT。
  - 右侧显示光标所在逻辑行与列（Ln 当前行/总行数 · Col 列；宽度不足时省略 Col
    或缩成 行:列）。输入框文本按终端宽度自动折行。
- 输入 / 开头的命令名时，输入框上方出现候选列表（名称 + 说明），支持 Tab 补全。
- 模型回复期间：状态行变成 braille spinner + "Thinking… 1.2s · Esc / Ctrl+C 中断"，
  提示文字变为"等待回复中…"，光标隐藏；此时除 Esc、Ctrl+C、PageUp/PageDown、
  鼠标滚轮、Ctrl+L 外的按键被忽略。回复到达后显示结果，回到 INSERT 输入状态。
  若回合在等审批，输入区改为审批卡片（见「Workspace 与审批输入」）。
- 空输入时按 ? 打开快捷键面板（覆盖 transcript 区）。面板分节显示：输入 · INSERT / NORMAL 模态 / NORMAL 命令 / 审批；按键列对齐、描述按可见宽度折行并悬挂缩进，窄终端自动退化为单列。超过可视高度的内容可用 ↑/↓、j/k、PgUp/PgDn、鼠标滚轮、Home/End 或 g/G 滚动，状态行显示「帮助 起–止/总行数」；滚轮每格 3 行且不会触发关闭，Esc、Enter、q 或其他非滚动键关闭。
- 错误显示在 transcript 的 error 行（红色）。聊天请求失败且输入框仍为空时，
  失败的那条输入会放回输入框便于重试；主动中断不会回填。

## 默认输入（对话优先）键位

| 按键 | 作用 |
| --- | --- |
| Enter | 提交输入：以 / 开头 = 执行斜杠命令；否则把普通文本发送给 Agent |
| Shift+Enter | 在光标处换行（终端必须发送扩展按键序列，见下） |
| Ctrl+J | 在光标处换行（所有终端可用） |
| \ + Enter | 在光标前一个字符是 \ 时按 Enter：删掉该 \ 并在光标处换行（所有终端） |
| Tab | 补全 / 斜杠命令；再次 Tab 在匹配项间轮换；无候选时提示 |
| ↑ / ↓ | 在折行/多行输入中移动；已在首/末可视行时翻历史 |
| Ctrl+P / Ctrl+N | 上一条 / 下一条历史（不先移动光标） |
| ← / → | 移动光标（可跨行） |
| Home / End, Ctrl+A / Ctrl+E | 当前逻辑行首 / 行尾 |
| Backspace / Delete | 删除光标前 / 后的字符；行首/行尾时合并上下行 |
| Ctrl+K | 删除光标到逻辑行尾；存入 kill ring |
| Ctrl+U | 删除光标到逻辑行首；在行首再按一次删上一行（跨行连续清空） |
| Ctrl+W | 删除到前一个空白（保留那个空白；忽略标点，整段路径一次删掉） |
| Ctrl+Y | 粘贴最近一次 Ctrl+K/U/W 删除的内容 |
| Ctrl+S | 有文字：暂存并清空输入；空输入：恢复上次暂存的文字与模式 |
| Ctrl+← / Ctrl+→ | 按词左/右移动（终端发送带修饰键的 CSI 序列时；也可用 Alt+B/F） |
| Alt+B / Alt+F / Alt+D | 按词后退/前进/删到词尾（仅终端发送 CSI-u 时；否则用 Ctrl+W / Ctrl+←→） |
| Ctrl+Backspace | 删除前一个词（终端发送 CSI-u 时；普通终端用 Ctrl+W） |
| PageUp / PageDown | 向上 / 向下滚动 transcript，不移动输入光标（语义不变） |
| 鼠标滚轮（上/下） | 向上 / 向下滚动 transcript（每格 3 行），不移动输入光标；候选/帮助/会话列表/选择器中的行为见下文，方向键语义不变 |
| 鼠标左键拖选 | 在 transcript 可见行上按住左键拖动、松开即确认待引用选区；单击或点击别处清除（见「选区引用」） |
| Esc | 运行中：中断当前回复；空闲时：有待引用先清除待引用（保留草稿，仍在 INSERT）；否则从 INSERT 进入 NORMAL 模态 |
| Ctrl+C | 运行中：中断回复。空闲：有输入则清空（Up 可找回草稿）；空输入提示；2 秒内连续第二次退出。其他按键会重置计时 |
| Ctrl+D | 有输入：删除光标后的字符（同 Delete）；空输入：800ms 内按两次退出 |
| Ctrl+L | 请求重绘（界面本身在每次状态变化时都会重绘） |
| ? | 输入为空时开关快捷键面板；有文字时在 INSERT 中就是普通 ? 字符 |
| 粘贴 | 启用 bracketed paste（ESC[?2004h）；粘贴的换行不会触发提交，CRLF 归一为 LF，控制字符被丢弃 |

### 鼠标：滚轮滚动、拖选与终端支持

- 仅交互 TUI 启用 xterm 鼠标上报：进入备用屏幕时发送 DECSET 1000 + 1002 + 1006
  （`ESC[?1000h ESC[?1002h ESC[?1006h`），退出时按相反顺序关闭
  （`ESC[?1006l ESC[?1002l ESC[?1000l`），再恢复 bracketed paste、光标与主屏。经典
  逐行、非 TTY/管道与 `--cli-mode=ansi` 不发送这些序列（普通 ANSI/管道输出保持无 ESC）。
- 鼠标事件通过 SGR 1006 解码：`ESC[<64;列;行M` 滚轮向上、`65` 向下；Shift/Alt/Ctrl
  修饰位（4/8/16）仍按滚轮方向滚动。左键 `ESC[<0;列;行M` = 按下、`ESC[<32;列;行M`
  （motion 位） = 按住拖动、`ESC[<0;列;行m` = 松开，三者携带 1-based 列/行并用于
  transcript 拖选；Ctrl 修饰位（16）在按下/拖动/松开中保留：**Ctrl+左键点击链接**按渲染行
  保存的链接列范围直接交给系统默认程序打开（即使链接标签不是 URL 也能命中），不开始选区、
  不设置待引用、不影响已有草稿。终端是否上报 Ctrl 修饰位取决于终端设置。
  中键/右键、无按键 motion（button 3 或 35）、横向滚轮、扩展按钮与畸形坐标一律忽略，
  不会误当输入或关闭面板。旧式 X10 协议（`ESC[M` 后三字节）仍只最小兼容滚轮，不支持拖选。
- 滚轮步长：聊天 transcript 与帮助面板每格 3 行（上滚看历史，下滚回底部；到边界夹紧）；
  冒号命令模式、流式 busy 状态与普通 INSERT/NORMAL 一样滚动 transcript；审批卡片
  期间滚轮与 PageUp/PageDown 一样被安全忽略。斜杠候选菜单每格 3 项（输入变化时
  重置偏移，滚到边界不会穿透滚动 transcript）；帮助面板滚轮不会触发“任意键关闭”。
  带待引用时滚轮只滚动，不清除引用；选区按 transcript 内容行保存，滚动后高亮仍跟着原文。
- `/sessions` 的 TUI 列表与交互选择器（`/chos`、`/openlink` 多链接选择等）也支持滚轮（见对应
  小节：前者原地翻页，选择器移动高亮并自动滚动窗口）。`/chos` 与 `/openlink` 共用抽象选择器
  框架（`pickerModel` / `pickerView`：选中与滚动、分页、键位与鼠标命中、标题/页脚/极小终端布局）；
  左键点击选中项即选中并确认（切换会话/打开链接），点击标题、页脚或空白处只被吞掉、不改变选择。
- **不改变方向键与 PageUp/PageDown 语义**：↑/↓ 仍只用于输入框移动/历史（方向键
  选择仅新增在交互选择器内部）；PageUp/PageDown 仍按原整页步长滚动 transcript
  （帮助面板与选择器中的对应行为分别沿用/新增，不影响聊天键位）；`/sessions`
  的滚轮翻页也不会改变 PageUp/PageDown。Tab 补全与候选菜单的键盘逻辑保持不变。
- 终端支持：需要终端支持 xterm 鼠标跟踪与 SGR 1006（现代 Windows Terminal、Linux
  xterm 兼容终端、多数 SSH 终端等）。若终端不上报鼠标，则收不到滚轮/拖选事件，可继续用
  PageUp/PageDown 与 NORMAL `v` 的键盘选区；old-style X10 终端仅滚轮做最小兼容。
  由于 TUI 捕获左键拖动，需要终端原生复制时可使用终端自己的 Shift+拖动或等价选择
  修饰键（取决于终端）；本功能不接管 X10 拖选，也不读写系统剪贴板。

### 换行与 Shift+Enter 的终端差异

- Ctrl+J（字节 0x0a）与 \ + Enter 在任何终端都可用（通用的终端换行方式）。
- Shift+Enter 依赖终端把 Shift+Enter 报成扩展序列。解析器支持：
  - kitty keyboard protocol / CSI-u：ESC[13;2u（带 event type 的 13;2:1u 也可）；
  - xterm modifyOtherKeys：ESC[27;2;13~；
  - 支持 Option/Alt+Enter 换行的终端：CSI-u 的 13;3u 也按换行处理。
- 不支持扩展键位的终端（例如旧版 Windows Terminal、gnome-terminal）按 Shift+Enter
  仍可能被当作普通 Enter 提交；请用 Ctrl+J 或 \ + Enter。这是终端扩展键位支持的
  常见差异。mote 不修改终端配置，不提供 /terminal-setup。
- CSI-u 的 Ctrl+Enter（13;5u）与 modifyOtherKeys 的 Ctrl+Enter 按 Enter 处理（提交）。
- 不启用 kitty 键盘协议协商；终端主动发来的上述序列会被正确解析。

## 斜杠命令与补全

- 所有原有命令继续工作：/status、/version、/config [show]、/config set ...、
  /sessions [page|next|prev]、/chos、/openlink、/new [title]、/use SESSION-ID | INDEX、/history、/export [file]、/web、
  /help、/quit、/exit。
  /help 仍打印命令表和交互快捷键摘要；未知命令仍返回错误行。
  /export 是新增命令，与 NORMAL 的 :export 走同一条 apiclient.ExportSession 路径。
  /web（NORMAL :web）通过 apiclient.GetWebUI 读取 Host 当前实例注册的 WebUI 浏览器链接并打印完整 URL，见下文「/web：重新打印当前 WebUI 链接」。
- 在同一个输入框里：提交前 TrimSpace，然后**首字符是 /** 就调用
  repl.command（不会发给 Agent）；其他文本一律走 repl.chat（即使文本中间或换行后
  出现 /status）。仅 "/" 不会提交，会提示继续输入命令名。
- 输入 / 后出现候选（最多显示全部 14 个命令，终端较矮时用 "还有 N 个" 折叠）。
  候选超出一屏时可用鼠标滚轮上下翻看全部候选（每格 3 项，滚到边界夹住且不会滚动
  下方 transcript；输入文本变化（含 Tab 补全）后偏移重置）；Tab 补全与轮换逻辑不变。
  候选只在输入仍是一个 / 开头且不含空白/换行的命令名前缀时显示。
- Tab：补全到第一个匹配；匹配多个时重复 Tab 在候选间轮换（从上次的候选集合轮换，
  直到输入其他键）。补全后可按空格继续输入参数，例如 Tab 到 /config 后打
  空格再输入 set URL MODEL [KEY]。补全不会自动提交。
- 例：输入 /status 后 Enter → 执行命令；输入 hel/status 或 "/status 是什么意思"
  后 Enter → 当普通对话发给 Agent（不是命令）。
- 命令输出写入 transcript，错误写入红色 error 行；/quit /exit 退出并恢复终端。
- 命令历史与对话共用一份内存历史（最多 500 条，连续相同只记一次）。提交过的
  斜杠命令也可以按 Up 找回。

### 会话分页与 /use 索引

- `/sessions` 每次固定显示 10 条，并记住当前页（每个 CLI 进程的 `repl` 各自维护，默认第 1 页）。
  - `/sessions`：重显当前页；
  - `/sessions N`：切到第 N 页（1-based）；`/sessions next`、`/sessions prev`（也接受 `previous`）
    前后翻一页；参数首尾空白忽略，`next`/`prev` 不区分大小写；
  - 非法（非数字或非 next/prev，如 `abc`、`0`、`-1`）或越界的页码/翻页在 transcript 的 error 行
    （经典行模式写 stderr）给出本地化错误，且**保持原页不变**；
  - 会话列表缩短时无参 `/sessions` 会把当前页夹到最后一页；`/new` 插入新会话后，下次列表/索引
    仍按 Host 返回的最新列表重新计算当前页（不缓存旧条目）。
- 每个条目形如 `<标记> <SID> [<当前页内编号>]  <标题>  <更新时间>`：标记 `*` 是当前会话、
  空格是其他会话；编号在每个页内从 1 开始（最多 10）。页脚显示当前页/总页数/总会话数以及
  `/sessions <page> | next | prev` 和 `/use <index>` 提示；全部可见文案走 12 个 locale。
- `/use` 参数规则（先 TrimSpace）：
  - `ses_...` 等完整会话 ID：与旧版完全相同；
  - 纯数字 `N` 或 `#N`：选择**当前页**第 N 个会话（1-based，即列表中方括号里的编号）；
  - `N` 越界（含 `0`、超过当前页条目数）返回本地化 usage 错误，且不切换当前会话；非纯数字
    参数仍按会话 ID 处理（由 Host 报 not found）；`/use` 无参数仍是 usage 提示；
  - 切页后编号以该页为准：例如 12 个会话时 `/sessions 2` 后 `/use 1` 选中 `ses_11`，
    `/use #2` 选中 `ses_12`；`/use 11` 在第 1 页或第 2 页都越界（每页最多 10 条）。
- NORMAL 的 `:sessions [page|next|prev]` 与 `:use SESSION-ID|#N` 走同一条 `repl.command` 路径；
  TUI、经典逐行与 `--cli-mode=ansi` 共用同一分页状态与编号规则。
- **TUI 鼠标滚轮翻页（仅 TUI）**：`/sessions` 输出位于 transcript 末尾时，滚轮向下在
  列表底部（已回到底部）继续下滚会原地加载下一页并替换当前列表块，页脚与
  `repl.sessionPage` 同步更新，紧接着 `/use N` 按新页编号选择（例如翻到第 2 页后
  `/use 1` 选中 `ses_11`）。滚轮向上在列表底部或已滚到 transcript 顶部时加载上一页；
  其他情况仍按普通 transcript 滚动。列表输出后一旦有别的输出追加或执行其他命令，
  翻页状态自动失效。PageUp/PageDown 仍只滚动 transcript，不翻页；经典行模式与 ANSI
  模式的输出和 `/sessions N|next|prev` 语义不变。

### /web：重新打印当前 WebUI 链接

- `/web`（精确拼写；TUI、经典逐行与 ANSI 均可用；NORMAL `:web`、`:WEB` 或 `:/web` 由 submitColon 映射到同一 `/web`）调用 `apiclient.GetWebUI` → Host `GET /api/v1/webui`（Bearer + `X-Mote-Protocol`）。Host 返回 `available:true` 且 URL 非空时，向 `r.out` 打印与 WebUI 启动 banner 完全相同的 `mote web: <完整 URL>\n`（含 `?key=<browser-key>`）；TUI 中由 `runCommand` 收入 transcript，经典 line / ANSI 写入 stdout，均可直接点击/复制。不改变当前会话、草稿或模式。
- 本实例没有运行 WebUI / 注册已清空（`available:false` 或 URL 为空）时打印本地化 `cmd.web.unavailable` 并正常返回（不是未知命令，不是错误）。英文：`WebUI is not running in this instance. Start mote with --client web or --client cli,web.`。Host 调用本身失败（网络/401/500 等）按普通命令错误处理（TUI 红色 error 行，经典模式 stderr/error 行）。
- 注册生命周期：WebUI Client 启动后把打印的完整链接尽力 `PUT /api/v1/webui` 注册；Host 只在内存保存（不写数据库/日志；Host 重启或退出即清空）。WebUI 退出时以同一 URL `DELETE /api/v1/webui` compare-and-delete，不会误删新注册。旧 Host 无此路由时 WebUI 仍正常启动，只是 `/web` 会得到不可用或旧 Host 的 404 错误；`--client cli`（没有 web）时提示用 `--client web` 或 `--client cli,web` 启动。Host 锁定状态下 `/api/v1/webui` 仍可读，`/web` 照常工作。
- 安全：`/web` 输出的是**浏览器登录 key URL**，不输出 Host bearer token；Host 端点受 bearer 保护，浏览器 `/api/ui/*` 不暴露该注册表。带 key 的 URL 会进入终端输出/滚动记录，避免公开分享；需要时可用 `/web` 重新获取当前链接。
- `/web` 已加入斜杠补全（`/w` 匹配唯一项）、`/help` 命令表与 `?` 快捷键面板（`:web`）；新增 `slash.web`、`cmd.web.unavailable`、`cmd.web.url` 文案覆盖 12 个 locale。测试见 `web_test.go`（命令、TUI/经典、`:web`、补全/帮助/i18n）与 `web_integration_test.go`（真实 Host + WebUI + CLI 闭环）。

### /chos：交互式会话选择器（TUI）

- `/chos`（精确拼写；TUI 中输入 `/chos`，或在 NORMAL 用 `:chos`）打开覆盖 transcript 区
  的交互式会话选择器。打开时向 Host 实时获取会话列表（与 `/sessions` 同源的
  `ListSessions`、同排序）；打开期间约每秒后台刷新一次，按会话 ID 保持高亮项并更新
  标题/顺序。刷新失败或列表变空会关闭选择器并在 transcript 写入本地化提示；打开时
  列表为空或拉取失败同样关闭并友好报错，不会卡住输入。
- 初始高亮当前会话并自动滚动使其可见；若当前会话不在列表中（或尚无当前会话），
  选中第一项/最新会话。每行沿用 `/sessions` 的条目格式并加高亮游标：`❯` 是当前高亮，
  `*` 始终标当前会话，行内包含 ID、全局序号、标题与更新时间；标题行显示总会话数，
  页脚显示当前窗口范围（例如 `5–22 of 25`）。列表超过可视行数时随选择自动滚动窗口。
- 按键（仅在选择器打开时生效）：↑/↓ 逐项移动；PageUp/PageDown 按页移动（重叠 1 行）；
  鼠标滚轮每格移动 3 项并自动滚动窗口；Enter 切换；Esc 或 Ctrl+C 取消；左键点击某一行
  选中该项并立即切换（与 Enter 相同），点击标题/页脚不触发。其他按键被忽略，不会编辑草稿。
  方向键语义的改变仅限此选择器内部。`/chos` 与 `/openlink` 共用抽象选择器框架与上述鼠标操作。
- Enter 复用 `/use <完整会话 ID>`（不走当前页编号，避免编号错位）：关闭选择器后由
  既有 `/use` 逻辑更新 `r.current`、在 transcript 写入 `current session: ...` 并刷新
  当前会话状态；聊天草稿（包括 NORMAL 下 `:chos` 的草稿与模式）完整保留。
- 经典逐行、非 TTY 管道与 `--cli-mode=ansi` 不会进入选择器或等待方向键：`/chos`
  立即打印本地化提示，请在那些模式用 `/sessions` 列出会话 + `/use <SESSION-ID|INDEX>`
  切换。`/chos` 已加入斜杠补全、`/help` 命令表、`?` 快捷键面板，12 个 locale 文案齐全。

### /openlink 与 Ctrl+点击：用系统默认程序打开链接（TUI）

- 链接目标只来自 Markdown/安全 HTML 渲染时记录在每一行上的链接元数据（显示列区间 + 经过
  allowlist 的 URL）。因此按住 Ctrl 左键点击链接的**标签文字**即可跳转，即使该链接不显示
  协议或网址（例如 `[user@example.test](mailto:user@example.test)`）也一样；支持折行、列表/
  引用前缀、表格单元格、图片 alt 链接、`http://`、`https://`、`mailto:`（危险协议、行内代码
  和普通文本不会变成链接）。仅在 TUI 的 SGR 1006 鼠标事件中启用；Ctrl+点击不会启动选区。
- `/openlink`（TUI 输入或 NORMAL `:openlink`）读取当前 transcript 选区（鼠标拖选或 NORMAL
  `v`）：选区包含 0 个链接时提示未找到；只有 1 个不同链接时**立即打开**；有多个链接时打开
  共用选择器的交互列表，按阅读顺序逐项显示 URL，↑/↓、PageUp/PageDown、鼠标滚轮、Enter、
  左键点击（点击某项即打开）与 Esc/Ctrl+C 取消。同一 URL 重复出现去重；选区与链接区域只要
  有一个单元格重叠就算选中，跨行、折行与表格同样适用。
- 真正打开时校验只允许 `http://`、`https://`、`mailto:`：Windows 使用 `rundll32.exe`
  `url.dll,FileProtocolHandler`（隐藏控制台、无 shell 重解析），macOS 使用 `open`，
  Linux/其他 Unix 使用 `xdg-open`；后台启动并回收子进程，不阻塞 TUI。打开失败在 transcript
  写入本地化错误并显示状态提示；测试注入 `vimUI.openURL` 断言调用，不会真的弹出浏览器。
- `runCommand` 拦截 `/openlink`；经典逐行 / ANSI / 管道不接收选区，打印本地化提示
  （`cmd.openlink.classic`）。`/openlink` 已加入斜杠补全、`/help` 命令表、`?` 快捷键面板，
  所有新增文案（`slash.openlink`、`cmd.openlink.*`、`picker.link*`、`help.openLink*`）覆盖
  12 个 locale。`/chos` 与 `/openlink` 共用抽象选择器框架（状态、导航、鼠标命中、渲染）。

## NORMAL 的 “:” 命令

在 NORMAL 按 `:` 打开底部命令输入（前缀 `:` 可见，路由标签为 COMMAND）；Enter 执行、
Esc 或 Ctrl+C 取消，↑/↓ 翻 : 命令历史，←/→、Home/End、Backspace/Delete、
Ctrl+A/E/K/U/W/Y 也可编辑。命令名不区分大小写；输入里前导的 `:` 或 `/` 可省略，
所以 `sessions`、`:sessions`、`/sessions` 都可以。退出命令输入后原聊天草稿不变。

| 命令 | 作用 |
| --- | --- |
| `:sessions [page\|next\|prev]` | 分页列出会话（每页 10 条，当前会话带 *；无参重显当前页，见「会话分页与 /use 索引」） |
| `:chos` | TUI 中打开交互式会话选择器（↑/↓、滚轮/PgUp/PgDn、Enter 切换、Esc 取消；见「/chos：交互式会话选择器」） |
| `:openlink` | 用系统默认程序打开当前选区中的链接（单个立即打开，多个弹出交互选择器；见「/openlink 与 Ctrl+点击」） |
| `:new [title]` | 新建并选中会话 |
| `:use SESSION-ID \| #N` | 切换到现有会话：完整 SID，或当前页第 N 个（1-based；`N`/`#N` 均可） |
| `:history` | 用 WebUI 式 transcript 重放当前会话（工具条目折叠；重复执行按 call id 复用编号与展开状态）。交互 TUI 中的 `/history` 也走同一套 Markdown 渲染路径；经典逐行 / ANSI 的 `/history` 仍保留纯文本摘要格式 |
| `:export [file]` | 通过 apiclient.ExportSession 导出 Session Log JSON；无参数时写到当前目录的 `mote-session-<id>.json`，并在 transcript 打印保存路径；路径可带空格（首尾引号可选） |
| `:web` | 重新打印当前实例 WebUI 的完整登录 URL（含浏览器 key，同 `/web`）；没有 WebUI 时打印本地化提示并正常返回 |
| `:config` / `:config ...` | 同 `/config`（同一 dispatcher）：show/set/models/provider/lock/unlock/password 全部可用；不回显 API Key/密码，见「完整配置命令（多供应商，与 WebUI 对等）」 |
| `:status` / `:version` | 同 /status、/version |
| `:help` | 打印 /help（含 NORMAL 命令与快捷键摘要） |
| `:quit` | 退出（:exit、:q、:qa、:q! 也按退出处理） |
| `:tools` | 列出工具条目的编号、工具名、description 与展开/折叠状态 |
| `:expand <N\|all>` | 展开编号 N（或 all）的工具条目，显示完整参数与结果 |
| `:collapse <N\|all>` | 折叠编号 N（或 all）的工具条目，恢复仅 description 的摘要 |
| `:toggle <N\|all>` | 翻转编号 N（或 all）的展开状态 |

- 以上命令映射到现有能力：/sessions、/chos、/new、/use、/config、/status、/version、/help、
  /quit 与新增 /export、/web 仍走 repl.command（TUI 的 `/chos`、`/openlink` 与 `/sessions` 由 `runCommand`
  分别打开选择器、打开选区链接、启用滚轮翻页，`/history` 也由 `runCommand` 转入下面的 Markdown 感知回放，
  其余仍直接走 repl.command）；`:history` 与 TUI `/history` 通过现有 ListMessages 能力渲染
  WebUI 式折叠 transcript（已出现过的工具按 call id 复用条目与展开状态）；
  `expand/collapse/toggle/tools` 由交互 UI 本地处理。未知的 `:` 名称仍交给
  repl.command 报错（错误进 transcript）。
- `N` 可写 `1` 或 `#1`；缺参数、非数字、编号不存在都会在 transcript 的 error 行提示。
- : 命令历史与 INSERT 里的提示历史分开，最多 500 条、连续重复只记一次。
- `:help` 与空输入时的 `?` 快捷键面板都会列出 NORMAL 命令。

## 工具条目折叠与展开

交互式 CLI 用 `wire.SendMessageResponse.Messages` 的结构化消息构造 transcript（不再
解析旧的 → / ← 文本）：最后一次 user 之后，同一 assistant 的每个 tool_call 与
ToolCallID 对应的 tool 结果合成一个工具条目；assistant 文本按原顺序显示。

- 默认摘要只有一个 `→ [N] 工具名 · description` 行。description 从 tool_call 的
  JSON arguments 的 `description` 字段解析（与 WebUI 相同）；摘要里的空白会折叠，
  超过 160 字符仅以省略号截断（不显示字数）。**默认不显示参数、结果、字数/行数预览**。
- 旧数据没有 description、arguments 为空、JSON 非对象或 description 非字符串时，
  回退为 `（无描述）`，不会崩溃，也不会把参数或结果拿出来当摘要。
- 编号从 1 起单调递增，跨轮次、跨 :new / :use 都不重置；同一回合内多个 tool_call
  按出现顺序编号。展开状态保存在内存的条目上，跨轮次、窗口缩放和滚动都保持；
  `:collapse`/`:toggle` 只是改状态，不新建条目。只有显式命令会改变展开状态，
  包括工具报错时也绝不自动展开。
- `:expand N` 后追加“描述: / 参数: / 结果:”三段：参数为原始 arguments JSON；
  结果是完整原文（只做终端安全清理与按宽度折行），超过 20000 字符时截断并显示
  “结果已截断：共 N 字符，仅显示前 20000 字符”的提示（参考 WebUI 的 20k 上限）。
  没有 description 时显示（无描述），没有参数/结果或尚未返回结果也有对应占位。
- 找不到对应 tool_call 的孤立 tool 结果也会生成一个条目（展开时显示未找到对应
  tool call）；有 tool_call 但无结果时展开显示（未返回结果）。
- 展开/折叠通过现有 logView 动态重渲染完成，滚动仍是 PageUp/PageDown + 滚动偏移；
  transcript 高度变化时自动夹紧滚动。展开命令不会自动滚到底，后续新输出沿用
  原有逻辑滚到底部。


## Markdown 渲染（assistant 文本）

交互式 transcript 中，assistant/model 的普通文本（实时回复、TUI 的 `/history` 与 `:history` 回放）走真正的 HTML 中间层：

`sanitizeMarkdownSource → goldmark（extension.GFM，保留 raw HTML）→ HTML 字符串 → golang.org/x/net/html 解析 → 安全 allowlist 清理树 → ANSI SGR / GFM 表格`

最终仍产出 `[]renderedLog{text, styled}`：`text` 是纯文本，`logView` 用 `displayWidth` 计宽、折行、滚动；`styled` 只附加渲染器自己生成的 SGR。用户回显、命令输出、工具参数/结果、错误与面板保持原样式；非 TTY、管道和 `--cli-mode=ansi` 仍逐行输出原始 Markdown，不调用该管线。**流式 live 的 assistant 文本从第一个 delta 起就实时走同一条 Markdown → HTML → ANSI 管线**（不再等 `done` 才渲染，也不是纯文本）：`renderLiveLines` 把 live 内容按当前宽度渲染成同样的 `renderedLog` 行，状态行/思考文本/工具行仍保持原样式。`finishChat` 清空 live 后 `applyTurn` 对同一最终文本按相同宽度渲染，两处逐行一致（文本与 SGR 相同）时不会重复或跳变；提交后的 `logView` 按 `(width, rev)` 缓存渲染结果，流式帧不会重新解析已提交 transcript。`:history` 与 TUI `/history` 回放同样渲染 Markdown，正文前用 dim 的 `[assistant]` 标签行分隔；经典 ANSI/管道的 `/history` 仍保持纯文本摘要。

| 输入 | TUI 渲染 |
| --- | --- |
| `#` .. `######` 标题 | H1 加粗+下划线+青色，H2 加粗青色，H3 加粗洋红，H4-H6 加粗 |
| `**粗体**`, `__粗体__` / `<b>`, `<strong>` | SGR 1（bold）；`**<u>混合</u>**` 等 Markdown 与 HTML 可嵌套 |
| `*斜体*`, `_斜体_` / `<i>`, `<em>`, `<cite>`, `<var>`, `<dfn>` | SGR 3（italic）；snake_case 内的下划线不当斜体 |
| `~~删除线~~` / `<s>`, `<del>`, `<strike>` | SGR 9（strike） |
| `行内代码` / `<code>` / `<kbd>` | 行内代码青色（SGR 36），`kbd` 加粗；代码内容不解析 Markdown/HTML |
| 围栏/缩进代码块、`<pre>` | 保留原缩进/空行/多行，整体青色；块内 HTML 标签按字面文本显示；未闭合围栏渲染到消息末尾 |
| `-` / `*` / `+` / `1.` / `1)` 列表 | 项目符号或保留编号，支持嵌套缩进、任务列表 `[ ]`/`[x]` → ☐/☑；`<ul>/<ol>/<li>` 与 `start/value` 同样支持 |
| `> ` 引用、`blockquote` | dim 文字 + `│ ` 前缀（嵌套递增），内容可含 Markdown/HTML |
| `[text](url)`、`<url>`、`<a href>` | 仅 `http://` / `https://` / `mailto:`；链接文字青色下划线，label 与 URL 不同时附加可读 ` (url)`；不生成 OSC 8，不自动加载外部资源 |
| `![alt](https://…)`、安全 `<img src>` | 不加载图片；降级显示 alt（安全 http(s) src 时作为链接），不安全 src 仅保留 alt |
| `---` / `***` / `___` / `<hr>` | 按当前宽度输出整行 dim 的 `─` |
| GFM 表格 / raw HTML `<table>` | Unicode box-drawing 边框、对齐与单元格内联 Markdown/HTML/SGR，详见「GFM 表格」 |
| 原始内联 HTML（`<span>`、`<font>`、`<mark>` 等） | 经 allowlist 重建为文字 + SGR 样式，不显示字面标签，详见下节 |
| 原始块级 HTML（`<div>`、`<details>`、`<p>`、`<table>` 等） | 行首块标签/注释跨行识别；按 CommonMark 块级 raw HTML 内的 Markdown 不二次解析，安全标签透明保留其块级内容；未知安全标签降级为子内容 |
| 段落 / 软换行 / 硬换行（两空格或反斜杠）/ `<br>` | 保留分行与空行并按宽度折行；`<br>` 真正换行；未闭合强调、代码或链接按字面显示 |

### 流式 Markdown：稳定块缓存、容错与回写

live 区块的增量渲染由 `markdownStreamCache` 完成（实现见 `markdown_stream.go`、`markdown_tolerant.go`）。它只服务 live assistant content：已提交的 `u.log` 不变，`logView` 另有按 `(width, rev)` 缓存的稳定渲染；工具展开/收起、语言切换、追加/截断/清空都会 bump `rev` 使缓存失效。

- **只冻结不会再被未来文本改变的块**：缓存把文档分为「已冻结前缀 + 易变尾部」。只有在空行之后、下一行位于第 0 列且不是列表/引用延续（`-`/`*`/`+`/`1.`、`>`、缩进续行）的顶层块开始处才可能是安全边界；同时前缀内不能有未闭合的 raw HTML 元素/注释/raw-text 容器，也不能出现链接引用定义（`[label]: url` 影响全文解析）。满足这些条件时，新增文本不可能改写前缀；否则整个不稳定尾部在每次更新时重算。
- **通用回写（不只是表格）**：未闭合的 GFM 表格整块都是易变尾部——每次任何单元格/新行/新列变化都按所有当前行重算自然列宽、逐列压缩、单元格折行与 rowHeight、重排全部边框行，绝不把早先的窄列宽当稳定缓存；新行更宽时旧行会被重画并由终端行级 diff 重发。setext 标题（下一行 `===`/`---` 会把上一段变成标题）、未闭合围栏（闭合前内容仍算代码块）、未闭合 HTML 块/标签、松紧列表跨空行合并、blockquote 延迟延续、未闭合的强调/链接/行内代码，以及刚到达一半的表头/分隔行，全部留在 tail；一旦新增文本可能改变任一先前行，就从最早受影响的位置重算到尾部（当前实现是「最后一个安全边界之后」全算）。已冻结前缀的文本与 SGR 只有在满足上述安全条件后才复用。
- **缓存复用与复杂度**：已冻结前缀的渲染结果被缓存；当尾部中出现新的安全边界时，只渲染「新冻结的那一小段」并追加到缓存行（块之间补一个空行，与一次性 `renderMarkdown` 的 `appendMarkdownBlockRows` 规则一致）。设前缀 F、易变尾部 T：冻结时前缀只解析一次，之后每个 delta 只解析 T（`renderMarkdownWithColor(T)`），而不是整篇；定位安全边界的辅助扫描（空行/围栏/HTML 平衡/链接引用定义）只是 O(n) 字节的轻量检查，不构造 HTML/DOM；`renderMarkdown`/Markdown 解析的调用计数与解析字节数在 `markdownStreamStats` 中可观测（`StableRenders`/`StableBytes`/`TailRenders`/`TailBytes`/`ReusedStableBytes`/`ReusedUpdates`/`FullRenders`/`Resets`）。宽度或 `useColor` 改变、内容 rollback（新内容不再以已冻结前缀开头）、新 step、新 tool、compaction、新回合、finish、interrupt 都会丢弃/重置相应缓存；仅 reasoning delta 不触碰 content 的缓存（它不改变 Markdown 源）。同一文本不同 width/useColor 用不同缓存键，不会读错行。
- **回退与限制**：含链接引用定义的文档禁用前缀复用，每次完整渲染（仍正确，只是没有增量收益）；新文本导致前缀不再兼容时回退到当前内容的一次全量渲染；任何无法证明安全的边界都保守地并入 tail。最坏情况（一个很长的开放表格、未闭合围栏/HTML、整段都是列表）tail 就是全文，每次出帧仍要重算整块——这是正确性优先的取舍；代价由帧调度/合并与终端行级 diff 限制（见「流式输出」）。Markdown 源 1 MiB 上限、节点/深度/属性上限、危险 HTML 清理等既有安全边界不变；live 内容不写入 `u.log`，因此 `done` 后仍由 `applyTurn` 按最终 `Messages` 渲染一次权威文本。
- **语法容错（任意字节/字符切块）**：测试对代表性文档在**每个 rune、每个 byte 与多种固定块大小**的切分下验证：不 panic、可见文本不丢、最终与一次性 `renderMarkdown(完整内容)` 逐行一致（含文本、SGR 与折行）。未闭合的 `**`、`*`、`__`、反引号/围栏、`[text](`、表格分隔行、列表/引用标记、HTML 标签/属性/实体都保持合理字面或部分样式，闭合后平滑变成完整样式。多字节字符（CJK/emoji）在 chunk 边界被切开时，尾部不完整的 UTF-8 序列先保留在 `liveState.content`、不送入解析器（`trimIncompleteUTF8Suffix`），字节齐全后的下一帧自然显示，不会出现替换符或丢字。
- **未闭合 raw HTML 的容错**：完整、闭合的 HTML 行为不变（包括 `<script>`/`<style>`/注释等仍按安全白名单丢弃）。只有**在当前源末尾仍未闭合**的 raw HTML 才做容错：未闭合的注释、`script`/`style`/`svg`/`template` 等容器、以及 `<a>`/`<b>`/`<em>` 等会触发 HTML5 adoption-agency 克隆的 formatting 元素，会把它开头的 `<` 转义为 `&lt;` 以字面显示（文本不再被吞掉，也不会出现重复的 URL/空白行）；闭合标签到达后该转义消失，恢复为正常样式。该处理在 Markdown→HTML 阶段统一生效，所以 live 与最终一次性渲染对同一段（含未闭合片段的）文本始终一致；它是幂等、仅针对末尾未闭合开头的保守修复，不影响已有 markdown 测试与完整输入。

### 内联/块级 HTML 与安全边界

- 白名单标签（含透明容器）：`a` `abbr` `b` `bdi` `bdo` `blockquote` `br` `caption` `cite` `code` `dd` `del` `details` `dfn` `div` `dl` `dt` `em` `figcaption` `figure` `font` `h1`-`h6` `hr` `i` `ins` `kbd` `li` `mark` `ol` `p` `pre` `q` `s` `samp` `section` `small` `span` `strong` `sub` `summary` `sup` `table` `tbody` `td` `tfoot` `th` `thead` `time` `tr` `u` `ul` `var` `wbr`，以及 `article/aside/header/footer/main/nav/address/center/fieldset/legend/form` 等块容器（透明保留子内容）。
- 危险容器（连同内容整棵丢弃）：`script` `style` `iframe` `object` `embed` `template` `noscript` `noembed` `noframes` `xmp` `plaintext` `title` `textarea` `svg` `math` `canvas` `applet` `frame` `frameset` `head` `link` `meta` `base` 及媒体标签等；注释、doctype 丢弃；其他未知安全标签只透明保留子内容。
- 属性只保留必要项：`title/lang/dir`、`a[href]`、`details[open]`、`ol[start]`、`li[value]`、`td/th[colspan,rowspan,align,bgcolor]`、`th[scope]`、`time[datetime]`、通用 `color/bgcolor/style`；所有 `on*`、`class/id`、命名空间属性和未知属性丢弃。
- 链接 URL 只允许 `http://`、`https://`、`mailto:`；相对地址、协议相对地址、`javascript:`、`data:`、`vbscript:`、含控制字符或反斜杠的 href 被剥离（仅保留安全 label 文本）。实体先解码，文本节点再次清洗解码后出现的 ESC/C0/C1/DEL（例如 `&#27;`），模型原始转义不会进入终端。
- 解析器只产出自有 SGR；不输出 HTML 源码、CSS 原文、超链接 OSC 或其它终端转义。限制：Markdown 源 1 MiB（按 rune 边界截断加 `…`）、清理树最多 100000 节点、嵌套最多 64 层（更深子树用迭代取文本）、属性值 ≤4096、`style` 总长 ≤4096 / 最多 64 声明 / 单值 ≤512；超限声明/样式按实现拒绝。

### HTML/CSS 控制的 ANSI SGR（颜色与形状）

- **SGR 字符格式**：bold `1`、dim/faint `2`、italic `3`、underline `4`（double `4:2`、curly/wavy `4:3`）、slow blink `5`、rapid blink `6`、reverse `7`、conceal `8`、strikethrough `9`、overline `53`。
- **颜色**：前景 16 色 `30-37/90-97`、背景 16 色 `40-47/100-107`；256 色 `38;5;n` / `48;5;n`；TrueColor `38;2;r;g;b` / `48;2;r;g;b`；下划线色 `58;5;n` / `58;2;r;g;b`（仅下划线生效时输出）。
- **颜色语法**：16 基本 named colors（black/red/green/yellow/blue/magenta/cyan/white/gray → 标准 16 色；bright*/light* 别名 → 亮色）；orange/pink 等扩展 named 色输出精确 TrueColor；`#rgb` / `#rgba` / `#rrggbb` / `#rrggbbaa`；`rgb()` / `rgba()`（逗号或现代空格+`/alpha`，支持百分比）；`hsl()` / `hsla()`；显式 `ansi(n)`（0..15）与 `ansi256(n)`（0..255）。`transparent` 或 alpha=0：前景→conceal 并清前景，背景→清背景；非零 alpha 忽略 alpha 保留 RGB。
- **HTML 标签**：`<b>/<strong>` bold；`<i>/<em>` 等 italic；`<u>/<ins>` underline；`<s>/<del>/<strike>` strike；`<code>` 青色；`<kbd>` bold；`<mark>` bold + 黑字黄底（`1;30;43`）；`<small>` dim；`<big>` bold；`<blink>` slow blink；`<sub>/<sup>` 保留内容（不强改上下标）。
- **CSS 属性**：`color`、`background-color`、`background`（纯色/none/transparent）、`font-weight`、`font-style`、`text-decoration[-line|-style|-color]`、`opacity`、`visibility`、`filter: invert(...)`、`text-align`（仅决定表格对齐）；兼容属性 `color/bgcolor`（任意允许标签，含 `<font color>`、`<table bgcolor>`、`td/th/tr bgcolor`）。`style` 覆盖标签默认与兼容属性。
- **形状/效果映射**：`font-weight:bold|bolder|>=600` bold（normal/lighter 关）；`font-style:italic|oblique` italic；`text-decoration` 支持 underline/line-through/overline/blink/rapid-blink/`text-decoration-style: solid|double|wavy|curly`；`opacity` (0,1)→dim、0→dim+conceal；`visibility:hidden|collapse`→conceal；`filter:invert(>0)|invert(100%)`→reverse；`text-decoration:none` 清 underline/strike/overline/blink。
- **mote 自定义属性**（ANSI 没有直接 CSS 对应时的显式控制）：`-mote-blink: slow|rapid|none`、`-mote-underline-style: single|double|wavy|curly|none`、`-mote-reverse` / `-mote-conceal` / `-mote-overline: true|false`、`-mote-underline-color`。未知 CSS 属性忽略；`animation/transform/position/background-image/url()` 等不支持。
- **嵌套/恢复**：每次样式变化时输出 ESC[0m 并按子 span 的完整绝对样式重开；子 span 结束后下一兄弟恢复父样式；折行时在新行重开完整样式。CSS `normal/none` 可显式关闭属性；并不逐项依赖 22/23/24/25/27/28/29/39/49/55 关闭码。`NO_COLOR` / `useColor=false` 跳过全部颜色（含 legacy color、fg/bg、下划线色），保留全部结构属性。
- **安全**：style 严格白名单 + 窄值语法，拒绝 `url(`、`expression(`、`javascript:`、`vbscript:`、`data:`、`var(`、`@`、`behavior:`、`-moz-binding`、反斜杠、花括号、裸分号注入、控制字符或超长值；`color/bgcolor` 只接受可解析颜色；危险 style 声明/值丢弃，不会进入终端。

### GFM 表格

- 识别：由 goldmark GFM 解析表格，再构造 `mdTable`；兼容旧边界——表头行 + 分隔行，分隔行每列匹配 `:?-{3,}:?` 且列数与表头一致，否则不算表格（按普通段落原样渲染）。外边框管道可省略；`\|` 不拆分列（单元格内显示 `|`，代码段内 `\|` 也按 GFM 变为 `|`）；空行或其他块级结构结束表格；围栏/缩进代码内不解析。原始 HTML `<table>` 也走同一套表格渲染（首行作为 header，即使没有 `<th>`）。
- 单元格：走同一套行内 Markdown + 安全 HTML + SGR（粗体/斜体/删除线/行内代码/链接/彩色 span 等），表头默认加粗青色；`:---` 左对齐、`:---:` 居中、`---:` 右对齐（无冒号默认左对齐，HTML `align`/goldmark `text-align` 同样识别）。数据行缺列补空单元格，多出的列忽略；空单元格、空列、纯空白行都能正常渲染边框。
- 外观：`┌─┬─┐` 顶边、`│` 行/列边、`├─┼─┤` 表头分隔、`└─┴─┘` 底边；每列内容左右各 1 空格 padding。交互输出不会残留原始的 `|` 或 `---` 分隔行。默认边框 dim、表头加粗青色，不主动加背景色；单元格/表格上的 HTML/CSS `color`/`background-color`（如 `<font color>`、`bgcolor`）可控制 fg/bg 与所有 SGR 形状。`NO_COLOR` 只去掉颜色。
- 宽度/高度：列宽按 `displayWidth` 计算（CJK 双宽；ANSI SGR 不计宽，所有测量基于 `renderedLog.text` 纯文本）。先算自然列宽；若 `sum(自然列宽) + 3*列数 + 1 > width`（`3*列数+1` 是每列左右 padding 与边框），从最宽的列开始逐格压缩（列内容宽度下限 2），再把单元格按词边界/CJK 字符边界折行；超过整列宽度的无空格长串按字符强制折行，不截断内容。每个逻辑行的 rowHeight = 该行所有单元格折行后的最大行数；在 rowHeight 个物理行里重复画出左右 `│` 与列分隔 `│`，每格按对齐补空格。同一次渲染的每条表格行 displayWidth 相同且 `<= width`；多出来的物理行就是同一逻辑行折到下方继续画。
- 降级：当每列压到最小内容宽度 2 仍放不下（`sum(min(自然列宽,2)) + 3*列数 + 1 > width`，例如宽 24 放 5 个较宽的列）时，不输出框线表格，而是把原始 Markdown 行按宽度折成纯文本（保留原始 `|`/`---`，每行仍 `<= width`，内容不丢）。自然列宽本来就能放下的窄表格不会降级。
- 集成：表格只在交互 TUI 的 assistant/history Markdown 中渲染。`logView` 按当前宽度重新渲染（窗口缩放自动重排，行数、滚动与 PageUp/PageDown 按物理行计算）；**流式回复的 live 区块在完成前就实时渲染 GFM 表格**（见「流式 Markdown」）：未闭合表格整块保持易变、每行/列变化整表重算列宽与 rowHeight，新行变宽会让旧行一起重画并由终端行级 diff 重发；只有遇到空行/非表格行等确认表格闭合且后面出现安全的新块后才冻结缓存。回合结束写入 log 后仍渲染同一张表（不重复）。`--cli-mode=ansi`、非 TTY 与管道保持原始 Markdown 文本，不输出 ANSI 或 box-drawing 表格。`:history` 与 TUI `/history` 回放同样渲染表格；经典 ANSI/管道的 `/history` 仍为纯文本摘要。

实现位于 `internal/clientcli/markdown.go`、`markdown_sgr.go`、`markdown_html.go`、`markdown_html_style.go`、`markdown_html_render.go`、`markdown_table.go`、`markdown_stream.go` 与 `markdown_tolerant.go`；依赖 `github.com/yuin/goldmark v1.7.13`（GFM + unsafe raw HTML）与 `golang.org/x/net v0.42.0`（HTML5 tokenizer/树解析），均由 `go.mod` 固定并可离线构建。测试见 `markdown_test.go`、`markdown_table_test.go`、`markdown_html_test.go`、`markdown_style_test.go`：覆盖真实 HTML 中间字符串、内联/块级 HTML allowlist、危险标签/属性/URL、实体 ESC 注入、CJK 宽度与折行重开 SGR、完整 SGR 属性矩阵（含冒号子参数 4:2/4:3）、颜色语法与 NO_COLOR。流式增量另见 `stream_markdown_test.go`：`TestMarkdownStreamCacheEverySplitPointParity` 对 9 类代表性文档（标题、强调、链接/行内代码、围栏、列表/引用、CJK GFM 表格、内联/块级 HTML、颜色/形状 SGR、setext/分隔线、未闭合 HTML 尾部）做逐 rune、逐 byte 与 2/3/5/7/11 字节 chunk 的全量切分 parity + 可见 token 不丢失检查；`TestMarkdownStreamCacheReusesStablePrefixOnEveryDelta` 断言重复 append 小 delta 时 `StableRenders`/`StableBytes` 不增长、只解析 tail（解析字节数随 tail 长度而非全文）；`TestMarkdownStreamCacheKeepsUnstableStructuresVolatile` 覆盖表格增宽整体回写、setext、围栏、未闭合 HTML、强调/链接、松列表、blockquote 懒延续与链接引用定义回退；另有 live 收敛、step/tool 失效、rollback/width/colour 与 `TestTolerantLiveSyntaxPartialDisplay`、`TestCommittedLogRenderCacheAndLiveDeltas`。

## NORMAL 模态（类 Vim 键位）

Esc 从 INSERT 进入 NORMAL（光标如常见模态编辑器那样在行内左移一格；空行或列 0 不动）。
NORMAL 下 i/a/I/A/o/O 回到 INSERT：

| NORMAL 键 | 作用 |
| --- | --- |
| i / a | 光标前 / 后插入（a 在行尾时停在行尾） |
| v | 进入 transcript 键盘选区（VISUAL）模式：草稿与 NORMAL 状态保留，Enter 或 y 确认后进入 INSERT；详见「选区引用」 |
| I / A | 当前逻辑行首个非空白字符前 / 行尾插入 |
| o / O | 当前行下方 / 上方新开一行并进入 INSERT |
| h j k l, ← ↑ ↓ → | 左右不跨行（模态编辑语义）；上下按折行移动，到首/末行再按则翻历史 |
| 0 ^ $ | 行首 / 首个非空白 / 行尾 |
| w b e | 下一个词首 / 上一个词首 / 词尾（字母数字下划线为词，标点也按词类分组） |
| gg / G | 全文开头 / 最后一行行首 |
| x / X | 删除光标下字符 / 光标前字符（不删换行，行尾 x 无操作） |
| D | 删除光标到行尾（存入 kill ring） |
| C | 同 D 后进入 INSERT |
| dd | 删除当前整行（行存到 yy 寄存器，可用 p/P 粘贴） |
| dw, d$ , d0 | 删除一个词 / 到行尾 / 到行首（d 是待决 operator） |
| yy | 复制当前逻辑行到行寄存器（跨行时可 p/P） |
| p / P | 在当前行之后 / 之前粘贴行寄存器；空输入时直接粘贴该行 |
| s / S / cc | 替换字符并插入 / 清空当前行并插入（cc 即 S） |
| r{char} | 用下一个字符替换光标处字符（r 后按 Esc 取消） |
| J | 把下一行合并到当前行（中间补一个空格，下一行行首空白去掉） |
| u | 撤销：NORMAL 的每次修改、每次从 NORMAL 进入 INSERT 的会话各算一步（最多 200 步） |
| 空格 / l | 右移一格（不跨行） |
| / | 进入 INSERT 并在光标处插入 /（空输入时即打开斜杠命令补全） |
| : | 打开底部 : 命令输入（前缀 : 可见；Enter 执行 · Esc/Ctrl+C 取消 · ↑/↓ 历史） |
| Enter | 提交（与 INSERT 一样按 / 路由） |
| Ctrl+J / Shift+Enter | 在光标处插入换行并进入 INSERT（继续编辑多行草稿） |
| Tab | 与 INSERT 相同：补全 / 命令 |
| Esc | 清除未完成的 d/y/c/g/r 前缀；空闲时无其他动作 |

未实现的类 Vim 功能（明确边界）：计数前缀（3j 等）、字符/行/块可视（V / Ctrl+V；v 仅用于 transcript 选区）、f/F/t/T、% 括号匹配、
文本对象（iw/aw 等）、.（重复）、redo（Ctrl+R）、搜索 / 与 Ctrl+R 历史搜索、
宏、寄存器选择、缩进 << >>、:w/:e/:set 等在范围之外（:q/:qa/:q! 作为 /quit 别名支持）。
NORMAL 里 / 是"插入斜杠进入 INSERT"而不是搜索，: 打开 NORMAL 命令输入；
Ctrl+C/D/? 等全局键与 INSERT 相同。
撤销只保留文本与光标快照；不进入 INSERT 的 NORMAL 操作（如 yy）不产生 undo 步。

## 选区引用（鼠标拖选与 NORMAL `v`）

引用功能参考 DSH：**没有元数据、没有额外协议**，只是把选中的可见文本作为普通 Markdown
blockquote 附在下一条普通聊天消息前面。只改交互 TUI；经典逐行、`--cli-mode=ansi` 与
非 TTY 不启用鼠标选区，也没有 NORMAL 选区模式（输入照常按普通文本处理）。

### 选区范围与高亮

- 选区只覆盖 transcript 的可见渲染行（已提交 log + 正在流式的 live 区块），不选输入框、
  分隔线、状态栏、斜杠候选、帮助面板、交互选择器（`/chos`、`/openlink`）或审批卡片。帮助/选择器/审批等
  模态下鼠标按下与拖动不开始选区（帮助仍按原有「任意键关闭」语义关闭）；busy 流式期间
  可以拖选已显示的内容。
- 按终端显示列选择：CJK/emoji 等双宽字符按 2 列计，零宽组合符跟随基字符，ANSI SGR 不计宽。
  锚点/焦点落在宽字符中间时吸附到该字符起始列，选区按整字符重叠取文本，绝不截断宽字符。
  选区把每一条可见行（折行后的物理行）的纯文本用换行连接；每行末尾未用的空格/制表被裁掉，
  首尾空行省略，内部空行保留（引用为空行也加 `> ` 前缀）。
- 高亮叠加在已有 SGR 之上（不删除/重排原样式）：选中单元额外加 reverse（`ESC[7m` …
  `ESC[27m`）；键盘选区光标与鼠标拖动中的焦点单元再加 bold+underline（并在单元后恢复
  原有 bold/underline/reverse 状态）。纯文本宽度、折行、宽字符列与表格宽度完全不变。
- 选区快照记录所选渲染行的纯文本。滚动不会改变内容行索引，高亮随原文移动；若窗口缩放
  导致重新折行、流式行被改写、`/history` 等重绘替换了这些行，选区匹配失败：**高亮被
  丢弃，不会画在错误位置**；已确认的待引用文本是不可变快照，继续保留在预览里，不会被
  改写或误发送。resize 不会尝试把高亮重映射到新折行。

### 鼠标拖选（仅交互 TUI）

| 动作 | 行为 |
| --- | --- |
| 左键按下 transcript 可见行 | 设置锚点（替换旧选区；旧待引用预览在新选区松开前保持显示以稳定布局） |
| 按住左键拖动（SGR motion bit 32） | 移动焦点并扩展选区；拖出 transcript 可见区时夹到最上/最下行，列夹到行尾；不自动滚动 |
| 松开左键 | 有非空文本则确认：生成待引用 Markdown 预览并保持高亮；纯空白选区视为空并清除 |
| 在 transcript 内单击（按下+松开同一格，无拖动） | 清除待引用与高亮 |
| 在输入框/分隔线/状态栏/候选区等其他位置按下 | 清除待引用与高亮（点击 chrome 永远不会开始选区） |

滚轮与 PageUp/PageDown 的原有语义不变。右键/中键、无按键 motion、横向滚轮等被忽略。

### 键盘选区（NORMAL `v`）

在 NORMAL 按 `v` 进入选区模式（INSERT 中的 `v` 仍是普通字符）。模式徽标变为
`● VISUAL · select`（各 locale 本地化），状态行提示移动/确认/取消键；输入草稿与 NORMAL
状态保留。进入时选区光标（anchor）落在**当前可见 transcript 最后一个非空行**的最后一个
非空白字符上（没有可见非空行时退回整个 transcript 的最后非空行；transcript 空则提示
`Nothing to quote` 并留在 NORMAL），便于立刻向上选最近回答。

| 选区模式键 | 作用 |
| --- | --- |
| `h` / `j` / `k` / `l`，← ↑ ↓ → | 移动可见选区光标：h/l 在同一行内按字符边界左右（不跨行）；j/k 上下保持目标列（宽字符按起始列吸附）；选区从 anchor 到光标（含两端）持续扩展 |
| PageUp / PageDown | 滚动 transcript 一页并同时移动选区光标一页；滚轮（每格 3 行）同样滚动并移动光标 |
| Home / End、`0` / `$` | 当前行首 / 行尾（行尾是最后一个字符的起始列） |
| `g`（`gg` 等效）、`G` | 跳到 transcript 第一行 / 最后一行开头（必要时自动滚动使光标可见） |
| Enter 或 `y` | 确认选区：生成待引用并进入 INSERT（光标隐藏，光标单元恢复普通选中样式） |
| Esc（或 Ctrl+C） | 取消选区返回 NORMAL，草稿/模式不变；Ctrl+C 不会清空草稿 |
| `v` | 取消选区返回 NORMAL |

选区模式内其他未绑定的按键一律忽略：不会改草稿、不会提交消息、不会打开斜杠补全。空选区
（只含空白）按确认会提示 `Nothing to quote` 并留在选区模式。鼠标拖选与键盘选区共用同一
选区数据、高亮与待引用语义；新选区替换旧选区（旧待引用随之丢弃）。

### 待引用预览、清除与发送

- 确认后选区高亮保持，输入区上方出现待引用预览：一行标题（英文 `Quote pending · Esc
  clears · Enter sends`，各 locale 本地化）加实际将发送的 Markdown 引用文本（按当前宽度
  折行）。预览与输入框共享输入区高度：最多 4 行（标题 + 最多 3 行引用），随终端高度收缩；
  很小终端只显示标题；帮助 / `/chos` / `/openlink` 选择器 / 审批卡片期间隐藏预览但不清除引用。
- 清除方式：**有待引用时 Esc 先清除引用与高亮**并保留草稿（INSERT 中仍留在 INSERT，再按
  Esc 才按原语义进入 NORMAL；NORMAL 中 Esc 只清引用、留在 NORMAL）；INSERT 空输入时
  Backspace 也清除引用；在 transcript 内单击或在其他 chrome 上按下左键也清除。没有待引用
  时 Esc/Backspace 的原有语义完全不变。Ctrl+C 清草稿时不会暗中清掉待引用。
- 发送普通聊天消息时（Enter）：`typed = strings.TrimSpace(输入框)`；
  - 输入非空且有待引用：`quote + "\n\n" + typed`（恰好一个空行分隔，DSH 的
    `QUOTE_SEPARATOR`）；
  - 输入为空但有待引用：**允许 quote-only 发送**，发送文本就是 quote；
  - 只有输入：与原逻辑一致，发送 `typed`。
  发送文本就是交给 Host 的用户消息文本，也原样进入 transcript 的 `❯` 用户回显
  （引用行以 `❯ > ...` / 续行缩进显示），push 历史的是完整组合文本；发送后清空
  待引用、高亮、输入框并回到 INSERT。失败重试回填的也是组合后的完整文本。
- 引用格式与 DSH `formatQuoteText` 相同：先归一 CRLF/CR 为 LF，再对**每一行**（包括空行）
  加 `> ` 前缀，逐行用 `\n` 连接，不加末尾换行。例：选中 `first line`、空行、
  `second line`，输入 `explain this`，实际发送：

```text
> first line
>
> second line

explain this
```

  （上例的空引用行为了不产生行尾空格显示为 `>`；真实发送文本该行是 `> `（`>` 后一个空格），
  空行同样加前缀。精确转义表示：`"> first line\n> \n> second line\n\nexplain this"`（其中空引用行是 `> `，即 `>` 后一个空格）。
  只选 `alpha` 并直接 Enter 发送：`> alpha`。模型上下文照常收到这段普通用户文本。
- **斜杠命令不附带引用**：以 `/` 开头的输入仍按命令原样执行，绝不加 quote；待引用保持
  待用，留给下一条普通消息（之后可继续清除）。NORMAL 的 `:` 命令同理（`submitColon`
  不经过组合）。审批卡片的 y/yes/n/no 与打断（Esc/Ctrl+C）走独立路径，永远不会把待引用
  当成消息或决定发送。
- 限制：选区只含当前**渲染后的可见纯文本**（Markdown 已被转成纯文本/ANSI 样式；折叠工具
  条目的隐藏详情、输入框/状态栏/面板内容不可选）；基于渲染行快照，resize/流式改写后高亮
  丢弃、待引用文本冻结（如上）；拖选不自动滚动；不读写系统剪贴板、不做 X10 拖选；
  经典逐行 / ANSI / 非 TTY 没有选区/引用 UI。

## Workspace 与审批输入

- 启动摘要与 `/status` 显示 Host 的 Workspace 与 **沙盒状态**：workspace 模式打印 `workspace: <path> (outside access requires approval)` 与 `sandbox mode: workspace`；pending 打印 `workspace: <path> (sandbox pending consent)` 与 `sandbox mode: pending — ...`（说明首次 file/shell/search 调用会询问，拒绝即 NO-SANDBOX）；none 打印 `workspace: <path> (NO-SANDBOX mode)` 与 `WARNING: NO-SANDBOX MODE — file and shell tools have unrestricted access without approval; the workspace boundary is not enforced`。workspace 模式内的文件工具与 shell 命令直接运行；Workspace 外访问使原 SendMessage 等待用户审批。沙盒同意请求的审批也走同一套 y/n 输入（`tool: workspace`, `action: sandbox`）。
- 没有 `--workspace` 启动时候选路径是 cwd 的 `pending` 状态；首次工作区工具调用会在 CLI 审批提示里询问是否创建沙盒，回答 `y` 建立 / `n` 进入无沙盒模式（无交互脚本应显式传 `--workspace`）。
- **TUI（默认）**：回合忙时事件循环每个 spinner tick（约 120ms）后台轮询 approval（有 in-flight 与 `activeSeq` 保护，旧响应丢弃，网络错误下个 tick 重试）。有待审批时整个输入区变成**审批卡片**（`layout` 的审批模式；聊天草稿保留但打字/发送/命令/NORMAL 均不可用）：
  - 加粗 `需要审批: <description>`；`工具: <tool> · 操作: <action>`；`目标: <target>`（shell 为完整命令）；可选 `原因: ...`、`工作区: ...`；
  - 黄色提示「审批模式 · 输入 y/yes 批准 或 n/no 拒绝（不分大小写）· Enter 提交 · Esc/Ctrl+C 取消本轮」；
  - 真实输入行 `审批>`（可 Backspace/Delete/←/→/Home/End/Ctrl+U/粘贴，≤16 字符）；
  - 底部状态行变为 `● 审批模式 · APPROVAL`，右侧 `y/yes 批准 · n/no 拒绝`（提交中显示「提交审批中…」）。
  输入 `y` / `yes` / `n` / `no`（忽略首尾空白、大小写不敏感）后 Enter：合法就发一次 `effectApproval` 并置提交中（再按 Enter 被忽略，**决定只 POST 一次**）；非法输入不发决定、不清卡片，卡片内显示「无效输入：请输入 y/yes 或 n/no（不区分大小写）」。决定在后台 POST：成功清卡片并记录「✓ 已批准 / ✕ 已拒绝，等待 Agent 继续」，原 SendMessage 返回后正常显示结果；409 清卡片并记录「审批已失效或已被处理」，下一次 poll 重新同步；其他错误保留卡片可重试。**Esc / Ctrl+C 在审批模式（含提交中）取消整回合**（取消 SendMessage ctx，清 pending 与卡片，回到普通输入；不会当成批准，也不会退出 CLI）。同一回合可串行出现多个审批；`finishChat` 会清除所有残留审批状态。极小终端下会裁提示/详情，但始终保留输入行和主要 description。
- **ANSI / 经典逐行界面**：等待 SendMessage 时同样轮询；有待审批时输出纯文本（无 ESC）：

  ```text
  === 审批 / APPROVAL REQUIRED ===
  需要审批: <description>
  工具: read_file · 操作: read
  目标: <target>
  原因: <reason>
  工作区: <workspace>
  输入 y/yes 批准，n/no 拒绝（不分大小写），Enter 提交:
  ```

  从同一输入流读下一行作为决定：非法输入打印提示并重新提示；合法则 POST，「已批准」或「已拒绝」后继续等原 SendMessage；多个串行审批依次出现；poll 临时错误自动重试。**待审批时 EOF 会取消该回合并打印错误（绝不把 EOF 当批准）**；非 pending 时不会多消费输入行；没有审批的普通逐行聊天保持原样。ANSI 模式仍然不输出任何 ANSI Escape。协议细节见 [workspace-approval.md](workspace-approval.md)。

## ANSI 模式（旧终端兼容：无 ANSI Escape 的经典逐行界面）

`--cli-mode=ansi`（或旧别名 `--cli-vim=false`、`MOTE_CLI_MODE=ansi`、
`MOTE_CLI_VIM=0`）选择面向极老终端/纯文本模型输出的兼容模式。名字叫 ANSI，
但它**不发送任何 ANSI Escape**：

- 无论 stdin/stdout 是否 TTY，都强制经典逐行循环（runLineSession）；即使二者都是
  终端也绝不进入 raw 模式、备用屏幕、全屏 TUI、光标定位或 spinner。
- 不启用 bracketed paste，不输出任何 ESC 字节，不注入颜色/粗体等 SGR，不发 OSC。
- **模型回复的 Markdown 原样逐行打印**：`# 标题`、`**粗体**`、反引号、列表、
  代码块等标记都不被解释，也不调用 Markdown → SGR 渲染；不做颜色高亮。
- 斜杠命令、chat、`/quit` 等沿用经典逐行逻辑（与旧 `--cli-vim=false` 相同）；
  `/history` 等输出也保持 classic 格式。
- 只要 stdin 是终端就显示 ASCII 的 `mote> ` 提示符；stdin 是管道/重定向时
  不打印提示符（与旧逐行模式一致）。模式选择不依赖 stdout 是否是 TTY。
- 输出清理沿用既有安全清理（模型原始 ESC/控制字符被替换等）；正常 Unicode 不被剥离。
  Host 的 ASCII banner 仍可能显示。
- **兼容性边界**：ANSI 模式只承诺「没有 ANSI Escape」；没有把经典输出中 CLI
  自生成的 Unicode 符号/箭头（`→`、`←`、`…`、`●` 等）替换成 ASCII，模型
  原文中的 Unicode（含中文）也原样保留。极老且仅支持 ASCII 的终端需要终端侧做
  字体/字符映射；这个边界与「无 ESC」是两件事。

## 经典逐行界面（回退）

--cli-mode=ansi（含旧别名 --cli-vim=false）、tui 模式下非 TTY（管道、重定向、测试）或终端初始化失败时走原有路径：

- TTY 上提示符是 mote> ，每行一条输入，不能多行编辑（Esc/Ctrl+C 由终端/系统处理）。
- 以 / 开头走命令，其他走对话；单行 TrimSpace 后发送。输出格式、错误输出到 stderr、
  配置/会话/历史/状态/版本等行为与旧版一致。
- 非 TTY 模式与自动化/测试（stdio 管道）完全兼容，不会输出任何 ANSI 控制序列。
- ANSI 模式（--cli-mode=ansi / 旧别名）在任何 TTY 状态下都保证此逐行行为。

## 流式输出（默认开启）

CLI 启动时从 `GET /api/v1/config` 读取 `streaming`（默认 true）存入 `repl.streaming`；`/config set streaming true|false` 修改当前模型设置，`/config` 显示 `streaming: true|false`。`streaming=false`（或旧 Host 缺字段）时完全使用原同步 `POST .../messages` 路径。

- **TUI（默认 TTY 界面）**：发送时调用 `apiclient.SendMessageStream`（SSE `POST .../messages/stream`），事件通过 `streamResult` channel 回到主事件循环。`vimUI.applyStreamEvent` **只更新 `u.live` 状态并打脏标记，不在每个 delta 上同步渲染或写终端**。事件循环有独立的 33ms（约 30fps）帧 ticker（独立于 120ms spinner ticker）：一个 tick 内合并所有待处理 delta（直接接收后对 `streamResults` 做上限 128 个的非阻塞 drain 以保持按键优先），只渲染最新合并状态一次；到真正 flush 时才做增量 Markdown 重算（稳定块缓存，见「流式 Markdown」）与终端行级 diff（`frameWriter`），整帧 patch 合成一个字符串一次 `io.WriteString`。live 区块在已提交 transcript 之后追加：状态行（`✻ 流式输出 · 第 N 步` / 压缩）、`✻ 思考中…` 与最近最多 30 行 dim 思考文本、**实时 Markdown 渲染的可见文本增量**、`→ tool · 运行中/完成/出错`。该区块不写入 `u.log`；`finishChat` 清空 live 后仍用原有 `applyTurn` 渲染最终 assistant Markdown 和默认折叠的工具条目，`done` 后不会重复文本（最终文本与流式累积一致时逐行视觉一致，不会突然跳变）。**本地输入（按键/滚轮/选区）与 done/error/cancel、审批 poll/decision、`/chos` poll、resize 都立即强制 flush（同一循环回合内）**，不等帧预算；resize 时先 `invalidate()` 全量重绘；最终 `done` 即使未到帧时间也强制写出最新完整帧。`interrupt()`（Esc/Ctrl+C）清空 live 并取消 ctx，迟到事件按 sequence 丢弃。审批按键与 120ms approval 轮询不变，审批卡片期间 live 保留。空闲时帧 ticker 只是一次 pending 检查，不渲染、不写字节；无变化的帧 diff 为空、写 0 字节。
- **终端行级 diff 协议（`frameWriter`）**：首帧、窗口 resize、语言/颜色（`NO_COLOR`）变化、`invalidate()` 或退出重入后的首帧发送完整帧（`\x1b[?25l\x1b[H` + 全部 h 行，每行 reset + `\x1b[K`，行间 `\r\n`，末行无换行，不能触发滚动）。此后每帧把新的 h 行 rendered string 与上一帧快照逐行比较：只对发生变化的行输出 `\x1b[row;1H` + 新行 + `\x1b[0m` + `\x1b[K`；**未变化行不写、其文本不出现在 patch 中**，旧行更长时由 `EL` 清掉残留。光标可见时改写行前按需隐藏（`\x1b[?25l`），帧尾按原有规则定位/显示（hidden 时不发位置；光标位置/可见性未变时不重复发序列）；`\x1b[?25h` 只在从隐藏转为可见（或为改写临时隐藏）时出现。**任何行**（不限于尾部、不限于表格）只要渲染内容或样式变化就重发：表格列宽/rowHeight 重排导致的旧行改写、setext 标题、未闭合 HTML/围栏闭合、选区高亮变化、待引用预览插入、状态/输入行变化都走同一通用机制；未变化的前缀/其它行不会重发。patch 内不含换行（不滚动），一帧一次写出。
- **帧预算与自适应**：`frameScheduler` 用可注入 clock；目标间隔 `streamFrameInterval = 33ms`（约 30fps）。若一次 flush 的 render+write 耗时超过当前间隔，则把间隔加倍（上限 `streamFrameMaxInterval = 250ms`），期间 `flushDue` 的早到 tick 只记 `SkippedNotDue` 并保持 pending（下一帧合并更多 delta），快帧完成后再逐步减半恢复至 33ms。本地输入/done 等强制 flush 不受预算限制。`frameScheduleStats`（Marks/CoalescedMarks/Renders/Writes/Forced/SkippedNotDue/EmptyFrames/Bytes/AdaptiveSlowdowns）在测试中可观测；测试用假时钟证明 200 个高频 delta 只触发 1 次渲染/1 次写出、期间不解析 Markdown、只渲染最终合并态、done 强制 flush 最终帧、无变化零字节、慢帧降频与恢复，不依赖真实墙钟等待。
- **ANSI 模式 / 非 TTY 行模式**：`chatWithApproval` 使用流式端点，`lineStreamPrinter` 将 text delta 原样（去掉控制字符含 ESC，保留换行/制表）写到输出；reasoning delta 以一行 `[thinking] ` 前缀开始、随后纯文本增量；**不发出任何 ANSI Escape**。结束后 `renderTurnStreamed` 打印工具调用/结果与统计行并跳过已流式显示的 assistant 正文；若流没有任何 text delta（Provider 仅支持 Chat 的服务端会自动回退 done），则按旧 `renderTurn` 完整打印 `done` 的内容。SSE error/断流先输出已到达文本再向 stderr 报错。
- `streaming=false` 时 `sendTurnStreaming`/`chatWithApproval` 调用 `api.SendMessage`，TUI `startChat` 调 `sendTurn`，无 SSE、无 live 区块。
- **增量限制/性能取舍**：未闭合的表格/围栏/HTML 块/列表/引用、含链接引用定义的文档，以及任何无法证明安全的情况都会保守地重算 tail（最坏是整段）；这是正确性优先，不是 table special-case。稳定前缀只在能证明未来文本无法改写它时才冻结；一旦不能保证就回退。开放表格每次变化都整块重算（列宽压缩/rowHeight 改变会改写较早行），但终端只重发实际变化行，且帧率被合并/限速，因此不会出现「每个小 delta 都全屏重绘」。正常答案的段落/标题/闭合围栏/闭合表格在空行后成为稳定前缀，之后每帧只解析尾段。若一段长时间停在未闭合围栏/超宽表格，渲染成本会随该块长度增长（每帧最多一次，受帧预算约束）。`renderLiveLines` 仍受 Markdown 源 1 MiB 上限与全局安全限制。
- 事件与端点定义见 [streaming.md](streaming.md)。

## 已知边界与测试

- 历史与撤销只在本次 Client 进程内有效，不跨进程持久化。清空草稿缓冲只保留最近
  一次；按 Up 可找回（仅保留最近一次的简化实现）。
- 终端尺寸每 120ms 轮询一次（只在变化时重绘）；不主动监听 SIGWINCH。窗口缩放后
  自动重新折行。
- TUI transcript 支持左键拖选与 NORMAL `v` 键盘选区引用（见「选区引用」）；鼠标上报只在
  交互 TUI 的备用屏幕模式启用（DECSET 1000 + 1002 + 1006；旧式 X10 仅最小兼容滚轮，不支持
  拖选）。需要终端原生复制时仍可用 Shift+拖动或等价选择修饰键（取决于终端）；本功能不读写
  系统剪贴板。终端不上报鼠标时可用键盘选区；经典逐行 / ANSI / 非 TTY 不启用鼠标，也没有
  NORMAL 选区模式。选区只覆盖当前渲染出的 transcript 可见行：resize 重排、流式文本改写或
  重新渲染 `/history` 后高亮会失效（已确认的待引用文本作为快照保留，不会被悄悄改写）；
  拖到 transcript 可见区外时夹到最上/最下行，不自动滚动；不选输入框、状态栏、帮助、`/chos`
  或 `/openlink` 选择器、审批卡片。另不支持剪贴板图片、行内图片、
  语言级代码语法高亮（Markdown 代码块只做整体着色）；不提供 /terminal-setup。
  CLI 交互 Markdown 已支持 GFM 表格、内联/块级安全 HTML 与完整 ANSI SGR 颜色/形状（见「Markdown 渲染」与「GFM 表格」）；仍未实现脚注、引用式链接、LaTeX 数学、外部图片加载（图片降级为 alt/链接）、CSS 布局/动画或 OSC 8。
- 不使用任何外部 TUI 库；交互终端控制仍只用标准库和 golang.org/x/sys
  （Windows 控制台模式、Linux termios/ioctl）。Markdown→HTML 中间层使用 go.mod 中的
  github.com/yuin/goldmark 与 golang.org/x/net/html（纯 Go，可离线构建）。Windows 需要支持 VT 的控制台
  （Windows 10+ / Windows Terminal）；Linux 为 termios 原始模式。
- 审批测试：`approval_test.go` 覆盖 y/yes/n/no 大小写、非法输入、审批模式渲染（含 20x6 小终端）、Ctrl+C/Esc 取消、poll 生命周期/过期 seq/网络错误、决定成功/409/可重试失败/重复 Enter、finishChat 恢复输入；`approval_line_test.go` 用 httptest 假 Host 驱动真实 line-mode 审批（非法→合法、拒绝、多审批、poll 失败重试、EOF 取消不产生决定、无审批回归、无 ESC）。
- 单元测试不依赖真实 TTY 或网络：internal/clientcli 中的 key 解码/编辑缓冲/
  状态机/路由/历史/Ctrl+C/中断/渲染/补全测试使用内存 reader/writer 与假时钟；
  另有非 TTY 回退、终端检测、flag 与环境变量传递的测试；ANSI 模式通过可替换的
  终端检测/Options.ForceClassic 在伪 TTY 上验证不走全屏、输出无 ESC、Markdown 原样。
- 鼠标滚轮、拖选与选区引用测试：`keys_test` / `wheel_test` 覆盖 SGR 1006 滚轮解码与修饰位掩码、
  旧式 X10 滚轮、与键盘/粘贴交错解码；`selection_test.go` 覆盖左键 press/drag/release 解码与
  修饰位/右键/中键/无按键 motion/横向滚轮/畸形输入忽略、单行/多行/空行/CJK 双宽/带 SGR 样式与
  表格的拖选与高亮宽度、拖动越界夹取、单击与点击别处清除、滚动保持高亮、resize 失效与
  快照稳定、流式重绘时引用快照稳定、帮助/选择器/审批不开始选区、NORMAL `v` 的移动/分页/g/G/
  Home/End/0/$/Enter/y 确认/Esc 与 Ctrl+C 取消/未支持键不改草稿、待引用预览与小终端/模态隐藏、
  Esc 与 Backspace 清除、组合发送格式（每行 `> ` + 空行 + 输入）、quote-only、发送后清空与历史、
  斜杠/冒号命令不附带引用、审批与打断不误发引用、12 locale 文案；`wheel_test` 覆盖普通/NORMAL/
  busy/冒号/帮助/候选菜单与 `/sessions` 滚轮翻页（含 `/use` 页码对齐、失效清理）；`tty_mouse_test`
  验证 screenEnter/screenLeave 中 1000+1002+1006 的启用/关闭顺序及 ANSI/经典/管道不启用鼠标；
  `chos_test` 覆盖默认当前项、列表滚动与自动跟随、↑/↓、滚轮/PgUp/PgDn、Enter 切换并更新
  `r.current`、草稿保留、Esc/Ctrl+C、轮询刷新/过期结果、空列表/加载失败与 12 locale 文案。
  `openlink_test.go` 覆盖链接区域元数据（标签/显示 URL/mailto 隐藏目标/折行/列表前缀/表格/流式）、
  Ctrl+点击不启动选区、SGR Ctrl 修饰位、`/openlink` 单链接立即打开、多链接选择器（键盘/滚轮/
  点击打开/取消/去重）、无选区与无链接提示、抽象选择器（分页/点击命中/极小终端）与 `/chos`
  点击切换、`:openlink`/经典提示/12 locale 及跨平台启动参数与危险协议拒绝。

- 流式 Markdown/终端增量测试：`stream_markdown_test.go`（逐 rune/byte/chunk parity、稳定前缀解析计数/字节复用、宽度/颜色缓存键、rollback、开放表格增宽整表回写、setext/围栏/HTML/列表/引用/链接引用定义、live 与最终 `logView` 逐行收敛、step/tool/rollback/interrupt 失效、已提交 transcript 缓存不被流式帧重解析、未闭合语法字面显示与闭合后样式）；`frame_diff_test.go`（首帧全量、后续只发变化行、未变化行不出现、CJK/SGR、光标 hide/show、resize/invalidate/语言全量、缩尾清行、流式只发尾部变化行、表格列宽变化重发旧行、强调/行内代码/链接/setext/围栏开头/表格分隔行/列表标记/HTML/引用等回写旧行、选区+引用预览 diff）；`frame_scheduler_test.go`（假时钟下 200 个高频 delta 合并成 1 帧、delta 期间零渲染零写出、最终合并态、done 强制 flush、空闲/无变化零字节、本地输入立即 flush、慢帧自适应降频/恢复）。
- `/web` 测试：`web_test.go` 覆盖有 URL 时精确输出（并校验 apiclient 的 GET 请求/头部）、12 locale 不可用提示、Host 错误传播、TUI transcript 捕获与 NORMAL `:web` 映射、经典/ANSI 输出、斜杠补全、`/help`、`?` 命令表与 12 locale 文案；`web_integration_test.go` 用真实 Host + WebUI Client + CLI 验证注册、`/web` 输出同一带 key URL、浏览器可登录、退出后 compare-and-delete 清空；Host 路由/校验/锁定时可用/并发测试见 `internal/host/webui_test.go`，apiclient 方法测试见 `internal/apiclient/webui_test.go`，WebUI 注册生命周期测试见 `internal/clientweb/webui_registration_test.go`。
