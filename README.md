# mote

一粒微尘，一个单可执行文件的 Agent 宿主。

mote 用 Go 编写：同一个二进制按 `--role` 参数加载 Starter、Host、CLI Client 或 WebUI Client 模块。工作目录里的 SQLite 数据库保存全部运行数据，Host 独占数据库并通过本机 HTTP 提供能力，Client 只负责用户交互。

## 当前能力

- 单一可执行文件；`--role` 选择模块，默认是 Starter。Host 成功就绪后会在控制台（stderr）打印一块 ASCII **MOTE** 字符画，stdout 仍只输出机器可读的 ready JSON 行。
- Starter 只读预检数据库（非 SQLite、版本不兼容、被占用等立即返回稳定错误码），再生成临时令牌并拉起 Host 与 Client。
- Host 独占 SQLite，公开 `GET /version`，其余接口要求 Bearer 令牌与协议版本头。
- **Agent 核心**：OpenAI 兼容 `/chat/completions` Provider、受限的工具调用循环、会话持久化；配置（base URL、模型、API Key）存储在 SQLite 中。
- **APPEND_ONLY Session Log**：schema v3 把每一轮的事件追加到 `session_log`（思维链、assistant 内容、tool/call、tool/result）；模型上下文只加载 model-visible 投影（不含思维链），其余按需查数据库。
- **文件工具**：`list_dir`、`read_file`、`write_file`、`edit_file`，限定在 Host 的工作目录内，原子写回；每次调用必须带 `description` 操作描述，工具结果带 `Purpose:` 行。
- CLI Client：启动时摘要模型配置状态；`/config`、`/sessions`、`/new`、`/use`、`/history`、普通文本对话；每轮展示工具调用与结果摘要。
- WebUI Client：完整的本机聊天界面（会话列表、新建/切换、消息历史）、LLM 配置表单；工具调用与结果合并折叠、思维链折叠，折叠摘要显示模型填写的操作描述，卡片更单调且为直角；亮白/暗色主题沿用 DSH 的语义配色、细边框与系统字体栈；输入区下方有 DSH 风格会话统计栏（轮/步、平均 tok/s、输入与缓存命中率、总计、最近上下文 token）；界面 i18n 支持 12 种常见语言（顶栏切换、自动检测、记住选择）；设置中心管理协议（OpenAI 兼容 / Anthropic / Gemini）、API Key、思考强度、自定义系统提示词、亮暗/跟随系统主题、密码与锁定；支持发送中插话、Session Log 导出；设置密码后可锁定 Host 并整个文件加密数据库（未设密码不加密）；回环 cookie 鉴权，同源读写 API 与 CSRF 校验。
- MCP stdio 客户端库（JSON-RPC 2.0、initialize、tools/list、tools/call）已实现；尚未接入 Host。
- 纯 Go 依赖（含 SQLite），`CGO_ENABLED=0` 可静态构建。

> Agent 对话目前是同步（非流式）的；A2A / ACP 适配器、MCP 工具装配与流式输出留待后续阶段。WebUI 的浏览器交互逻辑由单测、端到端测试及可选 headless 浏览器 DOM 冒烟覆盖；像素级视觉未做自动回归。

## 构建

需要 Go 1.26 或更高版本。

```sh
go build -o mote ./cmd/mote
# Windows 可得到 mote.exe；也可设置 CGO_ENABLED=0 静态构建。
```

## 快速开始

```sh
# 默认在当前目录创建 mote.db，启动 Host 与 CLI Client
./mote

# 配置一个 OpenAI 兼容端点（API Key 只写入 SQLite，不进入输出）
mote> /config set https://api.openai.com/v1 <model> <api-key>

# 直接输入自然语言；Agent 可调用文件工具修改当前工作目录中的文件
mote> Read hello.txt and replace world with mote

# 同一 cwd 下的另一个数据库，两个实例可并行
./mote --db scratch.db

# 启动 WebUI Client（按终端打印的带 key 链接打开）
./mote --client web

# 同时拉起两个内置 Client
./mote --client cli,web

# 只运行 Host，不附带内置 Client（Ctrl+C 结束）
./mote --client none
```

CLI 命令：`/config`、`/sessions`、`/new`、`/use`、`/history`、`/status`、`/version`、`/help`、`/quit`。

## 文档索引

- [架构](docs/architecture.md)：角色、进程树、Agent 回路、文件工具与 MCP 客户端。
- [HTTP 协议](docs/protocol.md)：`/version`、配置、会话、对话与鉴权。
- [WebUI 客户端与浏览器 API](docs/webui.md)：cookie 登录、同源写校验、界面行为与快捷键。
- [数据库](docs/database.md)：schema v3、迁移、独占与元数据。
- [会话日志](docs/session-log.md)：APPEND_ONLY `session_log`、事件类型、model-visible 投影与审计查询。
- [文件工具](docs/tools.md)：`list_dir`、`read_file`、`write_file`、`edit_file`。
- [MCP stdio 客户端](docs/mcp.md)：已实现的 MCP 客户端范围与用法。
- [安全设置与锁定加密](docs/security.md)：设置中心字段、多协议/思考强度、插话、Session Log 导出、密码、Host 锁定与数据库加密边界。
- [错误码](docs/errors.md)：结构化错误信封与稳定错误码。
- [开发](docs/development.md)：目录结构、测试、构建与扩展点。

## 许可证

[MIT](LICENSE) © 2026 Qeggs