# 架构

## 角色

mote 只有一个可执行文件。`--role` 选择要加载的模块，默认 `starter`。

| 角色 | 职责 |
|---|---|
| Starter | 读参数、只读预检、生成令牌、拉起 Host 与 Client、监督并在结束时清理 |
| Host | 独占 SQLite 数据库；监听本机 HTTP；后续承载 Agent 循环与操作 |
| CLI Client | 终端交互；只通过 Host HTTP API 读写 |
| WebUI Client | 内嵌页面的本机 HTTP 服务；服务端代理 Host API |

一次运行中 Starter、Host 各一个；Client 可有零到多个。`mote --client cli,web` 会同时拉起两个内置 Client。

## 进程树与启动流程

```text
Starter (mote [flags])
  ├─ Host   (mote --role host --db <absolute path>)
  └─ Client (mote --role client-cli | client-web)
```

1. Starter 解析参数并解析规范化数据库绝对路径。
2. Starter 做只读预检：不存在则允许新建；已存在则检查 SQLite 头、application_id、元数据与 schema 版本、是否能取得独占权。失败立即返回，不启动任何子进程。
3. Starter 生成 32 字节随机临时令牌（64 位十六进制）。
4. Starter 拉起 Host：只传 `--role host` 与 `--db <path>`，令牌通过环境变量 `MOTE_HOST_TOKEN` 传入。
5. Host 打开并独占数据库，绑定 `127.0.0.1:0`，开始服务后在 stdout 打印一行就绪 JSON：

   ```json
   {"type":"ready","url":"http://127.0.0.1:PORT","pid":1234}
   ```

   并保持 stdout 不再写业务内容；诊断走 stderr。
6. Starter 向该 URL 请求 `/version`，校验协议兼容性。
7. Starter 拉起每个选定的 Client，只传 `--role client-cli` 或 `--role client-web`，通过环境变量传 `MOTE_HOST_URL` 与 `MOTE_HOST_TOKEN`。
8. 所有 Client 正常结束后，Starter 调用 `POST /api/v1/shutdown`，等 Host 优雅退出后关闭数据库；若 Client 失败或超时，Starter 终止剩余进程并返回结构化错误。

所有子进程继承 Starter 的 cwd。Starter 创建子进程环境时会先删除继承的 `MOTE_*` 变量再写入本次实例的值，避免外部预置的旧令牌污染实例。

### 就绪与退出

- Host 先启动 HTTP 监听循环再打印 ready 行；`/version` 同时充当就绪探针。
- 一个 Client 正常退出（例如 `/quit`）不会终止其他 Client；所有 Client 都结束后才关闭 Host。
- 任一 Client 以错误退出时，Starter 终止其余 Client、请求 Host 关停并返回 `CLIENT_FAILED`。
- 上下文被取消（终端 Ctrl+C / SIGINT）时，Starter 终止剩余 Client、请求 Host 关停并清理。
- Host 提前退出时 Starter 终止 Client 并返回 `HOST_EXITED`。
- `--client none` 时 Starter 只保持 Host 运行，直到上下文取消或 Host 退出。

## 环境变量

| 名称 | 接收者 | 说明 |
|---|---|---|
| `MOTE_HOST_TOKEN` | Host、Client | 本次实例的临时 Bearer 令牌；Host 只从环境读取，不写盘、不进日志 |
| `MOTE_HOST_URL` | Client | Host 的 `http://127.0.0.1:<port>`，Host 就绪后由 Starter 填入 |

Host、Client 的 stdout/stderr 继承自 Starter（web Client 的 stdout 会打印带 key 的浏览器地址）。除这些变量外，Starter 不把自身的其他 `MOTE_*` 环境泄漏给子进程。

## 通信边界

- Host ↔ Client 一律走本机 HTTP；不共享内存、不直接读写对方的文件。
- Host 只监听 `127.0.0.1` 的随机端口，端口不写固定配置。
- `/version` 免鉴权；`/api/v1/*` 同时要求 Bearer 令牌与 `X-Mote-Protocol` 头。
- WebUI 浏览器只与 WebUI Client 的回环端口通信，Host 令牌由 WebUI Client 在服务端使用，绝不下发页面。
- 当前未实现：向已经在运行的 Host 追加 Client、自定义外部 Client 命令。Starter 只拉起内置的两个 Client 模块。

## 模块与目录

```text
cmd/mote/            入口：信号上下文与退出码
internal/app/        --role 分发与参数解析
internal/starter/    预检、子进程启动、监督、环境分发
internal/host/       HTTP API、就绪握手、数据库所有权
internal/clientcli/  CLI Client
internal/clientweb/  WebUI Client 与内嵌页面
internal/apiclient/  Host HTTP 客户端
internal/store/      SQLite 所有权、元数据与只读检查
internal/preflight/  Starter 的只读预检包装
internal/version/    可读版本与协议三元组
internal/failure/    错误码与 JSON 错误信封
internal/auth/       临时令牌生成、常数时间比较、Bearer 解析
internal/childenv/   子进程环境净化
internal/wire/       JSON 协议文档类型
```