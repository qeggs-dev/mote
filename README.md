# mote

一粒微尘，一个单可执行文件的 Agent 宿主。

mote 用 Go 编写：同一个二进制按 `--role` 参数加载 Starter、Host、CLI Client 或 WebUI Client 模块。工作目录里的 SQLite 数据库保存全部运行数据，Starter 做只读预检与启动编排，Host 独占数据库并通过本机 HTTP 提供能力，Client 只负责用户交互。

## 当前能力

- 单一可执行文件；`--role` 选择模块，默认是 Starter。
- Starter 只读预检数据库（非 SQLite、版本不兼容、被占用等立即返回稳定错误码），再生成临时令牌并拉起 Host 与 Client。
- Host 独占 SQLite，监听 `127.0.0.1:0`；公开 `GET /version`，其余接口要求 Bearer 令牌与协议版本头。
- CLI Client：读取命令并查看 Host 状态。
- WebUI Client：内嵌页面、回环监听、浏览器会话密钥；Host 令牌不离开服务端进程。
- 纯 Go 依赖（含 SQLite），`CGO_ENABLED=0` 可交叉编译。

> 当前是进程与 HTTP 协议的基础版本：CLI/WebUI 只展示 Host 状态；Agent 循环、模型调用与 MCP / A2A / ACP 适配器尚未接入。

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

# 同一 cwd 下的另一个数据库，两个实例可并行
./mote --db scratch.db

# 启动 WebUI Client（按终端打印的带 key 链接打开）
./mote --client web

# 同时拉起两个内置 Client
./mote --client cli,web

# 只运行 Host，不附带内置 Client（Ctrl+C 结束）
./mote --client none
```

CLI 命令：`/status`、`/version`、`/help`、`/quit`。

## 文档索引

- [架构](docs/architecture.md)：角色、进程树、启动与回收流程、环境变量。
- [HTTP 协议](docs/protocol.md)：`/version`、协议兼容规则、鉴权、就绪握手。
- [数据库](docs/database.md)：独占、路径、元数据与版本、删除。
- [错误码](docs/errors.md)：结构化错误信封与稳定错误码。
- [开发](docs/development.md)：目录结构、测试、构建与扩展点。

## 许可证

[MIT](LICENSE) © 2026 Qeggs