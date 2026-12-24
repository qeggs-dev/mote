# 文件工具

Host 以**启动时的进程 working directory（cwd）**为 root，通过 `internal/tools/files.New(root).Tools()` 提供四个文件工具。它们让模型能读、写、改当前工作目录中的文件。父 Agent 的 registry 还注册一个 `subagent` 委派工具（见 [subagent.md](subagent.md)）；子代理的 registry 只有下面这四个文件工具，不含 `subagent`。

| 工具 | 必需参数 | 可选参数 | 行为 |
|---|---|---|---|
| `list_dir` | `description` | `path`（相对 root，缺省 `.`） | 按名称排序列出目录条目；目录名带 `/` |
| `read_file` | `description`、`path` | — | 原样返回文件文本，不加行号；超过 1 MiB 报错 |
| `write_file` | `description`、`path`、`content` | — | 创建或覆盖文件；root 内缺失的父目录会创建；原子写（同目录临时文件 + rename），保留已有权限位，新文件 0644 |
| `edit_file` | `description`、`path`、`old_text`、`new_text` | `replace_all`（默认 false） | 精确字面替换；出现 0 次报错；出现多次且未设 `replace_all` 时报错且不修改；成功返回替换次数并原子写回 |

四个文件工具的名字、描述与 JSON Schema 都由 `Definition()` 暴露给模型。参数 JSON 的字段名与上表一致（`old_text`、`new_text`、`replace_all` 为 snake_case）。`subagent` 也要求同样的 `description`，并用 `prompt`（必填）和可选 `name` 委派独立子 session：见 [subagent.md](subagent.md)。

## 必填操作描述（`description`）

每个工具调用都必须带一个非空的 `description` 字符串，用来说明**这次调用要做什么/为什么需要它**（用户规则 R-005：用于合规检查，让用户知道工具内容）。四个文件工具与 `subagent` 的 schema 都把 `description` 列入 `required`，并带英文参数说明（模型面向文本一律英文）。

- 校验由共享的 `internal/tool.RequireDescription` 完成并在 `internal/tools/files.Tools()` 的 wrapper 里执行：`strings.TrimSpace` 后必须非空；**不得含任何 Unicode 控制字符（换行、制表符、NUL 等）**；按 rune 计最多 500 字符。违反时返回英文错误（如 `description is required` / `description must be a single line without control characters` / `description must be at most 500 characters`），且**在产生任何文件系统副作用之前**拒绝。
- Agent 对带有效 `description` 的工具调用，在模型可见的工具结果前加一行 `Purpose: <description>`（成功结果与工具执行错误都会带；description 无效/缺失时结果只有 error，不会伪造 Purpose）。这一行同时进入环境里用于下一轮模型的历史和 append-only 会话日志的 `tool/result.content`。这样折叠工具卡的摘要可以显示操作描述，完整日志也能逐条回答「这次为什么做」。
- 操作描述的值（模型输出原文）不翻译；UI 的界面标签可以按用户界面语言本地化。

## 路径边界

- 所有路径相对 root 解析；`..`、root 外绝对路径、指向 root 外的符号链接都会被拒绝。
- `write_file` / `edit_file` 不允许把 root 本身作为目标。
- 已有文件的目标路径会经过 `EvalSymlinks` 校验，写入新文件时也会校验最近存在的父目录。
- 这是文件工具的路径边界，不是操作系统级沙箱：Host 本身以启动用户权限运行。

## 失败语义

- 文件不存在、是目录、参数缺少/类型错误、读文件超限、路径越界、`old_text` 匹配 0 次或多次（无 `replace_all`）、`description` 缺失/含控制字符/超长都会以 Go error 返回给 `Agent.executeTool`。
- Agent 会把这类错误转成 `tool` 消息的 `error: ...`（有有效 description 时前面带 `Purpose: ...`）交给模型，让模型有机会修正（例如先 `read_file` 再重试 `edit_file`）。
- `read_file` 不自动转换行尾；在 Windows 上读到的 CRLF 文本需要按原文匹配或先统一行尾。

## 示例

模型会发出类似调用（所有工具调用都必须带 `description`）：

```json
{"name":"edit_file","arguments":"{\"description\":\"Update greeting.txt to say hello to the user\",\"path\":\"greeting.txt\",\"old_text\":\"hello world\",\"new_text\":\"hello mote\"}"}
```

成功后的工具结果开头是：

```text
Purpose: Update greeting.txt to say hello to the user
Replaced 1 occurrence(s) in "greeting.txt".
```

`internal/e2e` 的 `TestAgentEditsWorkspaceFileThroughCLI` 用真实二进制验证：CLI 配置 OpenAI 兼容端点 → 假 Provider 返回带 `description` 的 `edit_file` 工具调用 → Host 修改工作目录里的 `greeting.txt` → 第二轮 Provider 返回最终回答；会话日志保留 5 行事件（user / assistant / tool.call / tool.result / assistant），模型可见 `messages` 为 4 条，工具结果含 Purpose 行。`TestWebUIBrowserAPIDrivesRealHostAndEditsFile` 验证 WebUI 的同一流程以及折叠卡片展示 description。

当前没有 shell 工具，也没有逐次工具审批面板。自动上下文压缩的阈值、持久边界与已知限制见 [context-compaction.md](context-compaction.md)。
