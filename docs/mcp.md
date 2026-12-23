# MCP stdio 客户端

`internal/mcp` 实现了 Model Context Protocol 的 **stdio 传输客户端**：JSON-RPC 2.0、每行一个 JSON 消息（不是 LSP 的 `Content-Length` 帧），默认请求协议版本 `2025-06-18`。

> 当前它只是可复用的客户端库与单测，**尚未接入 Host**（Host 的 `settings` 里还没有 MCP server 配置，也没有把 MCP 工具注册进 Agent）。

## 导出 API

```go
opts := mcp.Options{Command: "some-mcp-server", Args: []string{"--stdio"}}
c, err := mcp.NewStdioClient(ctx, opts) // 启动子进程，不自动 handshake
defer c.Close()
init, err := c.Initialize(ctx)          // initialize + notifications/initialized
tools, err := c.ListTools(ctx)          // tools/list，自动跟随 nextCursor
res, err := c.CallTool(ctx, "echo", json.RawMessage(`{"text":"hi"}`))
text := res.Text()
```

导出的主要类型：`Options`、`Client`、`InitializeResult`、`Tool`、`Content`、`CallResult`、`RPCError`；常量 `DefaultProtocolVersion`。

## 行为细节

- `NewStdioClient` 用 `Command` / `Args` / `Dir` 启动子进程；`Env` 为空时继承当前进程环境，否则使用给定的完整环境。
- `Initialize` 发送 `initialize`（`protocolVersion`、`capabilities:{}`、`clientInfo`），成功后发送 `notifications/initialized`；重复调用返回缓存结果。
- `ListTools` 处理 `nextCursor` 分页，并设置最多 100 页的防御上限。
- `CallTool` 将 `arguments` 原样作为 JSON 值传给服务器（不双重编码）；解析 `content`、`isError`、`structuredContent`。
- 服务器返回的 JSON-RPC 错误映射为 `*RPCError`；服务器向客户端发来的请求（带 id 的方法）回 `-32601 Method not found`；未知通知忽略。
- 子进程 stdout EOF / 退出会让所有 pending 请求返回错误，而不是挂死。协议流只读 stdout，stderr 不混入 JSON-RPC 流。
- 单行读取上限至少 8 MiB；`Close` 结束并回收子进程。

## 测试

`go test ./internal/mcp -count=1`。测试用当前测试二进制作为 helper 子进程模拟 MCP server，覆盖 initialize/initialized、分页 tools/list、tools/call 文本与错误、JSON-RPC error、关闭；不访问网络。