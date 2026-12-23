# 架构

## 角色

mote 只有一个可执行文件。`--role` 选择要加载的模块，默认 `starter`。

| 角色 | 职责 |
|---|---|
| Starter | 读参数、只读预检、生成令牌、拉起 Host 与 Client、监督并在结束时清理 |
| Host | 独占 SQLite 数据库；监听本机 HTTP；运行 Agent 循环与文件工具；保存会话 |
| CLI Client | 终端交互；配置、会话管理与自然语言对话 |
| WebUI Client | 内嵌页面的完整聊天客户端；会话、消息、工具活动与配置；同源 cookie 鉴权 |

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
5. Host 打开并独占数据库（必要时把旧 schema 迁移到 v2），绑定 `127.0.0.1:0`，开始服务后在 stdout 打印一行就绪 JSON：

   ```json
   {"type":"ready","url":"http://127.0.0.1:PORT","pid":1234}
   ```

   此后 stdout 不再写业务内容；诊断走 stderr。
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

## Agent 回路（Host 内）

Host 收到 `POST /api/v1/sessions/{id}/messages` 后：

1. 从 SQLite `settings` 读取 `llm.base_url`、`llm.model`、`llm.api_key`；缺失或为空时返回 `CONFIG_REQUIRED`。
2. 用 `internal/llm/openai` 创建 Provider（非流式 `/chat/completions`），注册文件工具并构造 `internal/agent.Agent`。
3. Agent 把用户消息存入会话，把系统提示 + 历史发给 Provider，得到 assistant 消息（含可能的 `tool_calls`）并立即持久化。
4. 有工具调用时逐个执行（当前为文件工具），把结果作为 `tool` 消息持久化，再进入下一轮；未知工具、非法参数或工具错误会写回 `error: ...` 让模型自行修正。
5. 模型给出没有工具调用的回答后，返回最终文本、步数、工具调用次数、usage 与完整消息列表。

循环最多 16 步（Host 的 `defaultMaxSteps`）；`internal/agent` 自身默认 8 步。所有 Provider 调用与工具执行都传递 `context`，客户端断开时会取消。

### 文件工具

Host 以进程 cwd 为 root 构造 `internal/tools/files.Toolkit`，只暴露四个工具：`list_dir`、`read_file`、`write_file`、`edit_file`。它们拒绝 `..` 越界、root 外绝对路径与指向 root 外的符号链接；写入使用同目录临时文件 + rename，并保留既有权限位。详见 [tools.md](tools.md)。

### WebUI Client

`internal/clientweb` 在回环地址上提供同源页面与 `/api/ui/*` 浏览器 API：cookie 由一次性 key 兑换；所有写请求要求 `X-Mote-Web: 1` 和同源检查；Host bearer 只留在 Client 进程。页面支持会话列表/新建/切换、消息历史、工具调用与结果展示、LLM 配置表单；`Enter` 提交、`Shift+Enter` 换行、`Esc` 关闭配置或清空草稿、textarea 自动增高。详见 [webui.md](webui.md)。

### 配置与存储

- `settings` 表（key/value）：`llm.base_url`、`llm.model`、`llm.api_key`。API Key 和其他数据一样按设计明文存 SQLite；`GET /api/v1/config` 只返回 `api_key_set` 布尔值。
- `sessions` 与 `messages` 表保存全部会话历史；`tool_calls` 以 JSON 文本存入消息行，重启后仍可继续会话。
- 配置 API：`GET /api/v1/config`、`PUT /api/v1/config`。

## 环境变量

| 名称 | 接收者 | 说明 |
|---|---|---|
| `MOTE_HOST_TOKEN` | Host、Client | 本次实例的临时 Bearer 令牌；只从环境读取，不写盘、不进日志 |
| `MOTE_HOST_URL` | Client | Host 的 `http://127.0.0.1:<port>`，Host 就绪后由 Starter 填入 |

除这些变量外，Starter 不把自身的其他 `MOTE_*` 环境泄漏给子进程。

## 通信边界

- Host ↔ Client 一律走本机 HTTP。
- Host 只监听 `127.0.0.1` 的随机端口。
- `/version` 免鉴权；其余 `/api/v1/*` 同时要求 Bearer 令牌与 `X-Mote-Protocol` 头。
- WebUI 浏览器只与 WebUI Client 的回环端口通信，Host 令牌不离开服务端进程。
- 当前未实现：向已经在运行的 Host 追加 Client、外部自定义 Client 命令、MCP 接入 Host。

## 模块与目录

```text
cmd/mote/            入口：信号上下文与退出码
internal/app/        --role 分发与参数解析
internal/starter/    预检、子进程启动、监督、环境分发
internal/host/       HTTP API、就绪握手、数据库所有权、Agent 装配
internal/clientcli/  CLI Client
internal/clientweb/  WebUI Client：浏览器 API、内嵌页面与 JS/CSS 资源
internal/apiclient/  Host HTTP 客户端
internal/store/      SQLite 所有权、元数据、schema v2、会话/消息/设置
internal/preflight/  Starter 的只读预检包装
internal/version/    可读版本与协议三元组
internal/failure/    错误码与 JSON 错误信封
internal/auth/       临时令牌生成、常数时间比较、Bearer 解析
internal/childenv/   子进程环境净化
internal/wire/       JSON 协议文档类型
internal/llm/         Provider 无关的消息/工具/请求类型
internal/llm/openai/  OpenAI 兼容 /chat/completions Provider
internal/tool/        Tool 与 Registry 接口
internal/tools/files/ 文件读取、写入、编辑工具
internal/agent/      带工具调用的 Agent 循环与注册表
internal/mcp/        MCP stdio 客户端（库，尚未接入 Host）
```