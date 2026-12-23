# 文件工具

Host 以**启动时的进程 working directory（cwd）**为 root，通过 `internal/tools/files.New(root).Tools()` 向 Agent 提供四个工具。它们让模型能读、写、改当前工作目录中的文件。

| 工具 | 必需参数 | 可选参数 | 行为 |
|---|---|---|---|
| `list_dir` | — | `path`（相对 root，缺省 `.`） | 按名称排序列出目录条目；目录名带 `/` |
| `read_file` | `path` | — | 原样返回文件文本，不加行号；超过 1 MiB 报错 |
| `write_file` | `path`、`content` | — | 创建或覆盖文件；root 内缺失的父目录会创建；原子写（同目录临时文件 + rename），保留已有权限位，新文件 0644 |
| `edit_file` | `path`、`old_text`、`new_text` | `replace_all`（默认 false） | 精确字面替换；出现 0 次报错；出现多次且未设 `replace_all` 时报错且不修改；成功返回替换次数并原子写回 |

四个工具的名字、描述与 JSON Schema 都由 `Definition()` 暴露给模型。参数 JSON 的字段名与上表一致（`old_text`、`new_text`、`replace_all` 为 snake_case）。

## 路径边界

- 所有路径相对 root 解析；`..`、root 外绝对路径、指向 root 外的符号链接都会被拒绝。
- `write_file` / `edit_file` 不允许把 root 本身作为目标。
- 已有文件的目标路径会经过 `EvalSymlinks` 校验，写入新文件时也会校验最近存在的父目录。
- 这是文件工具的路径边界，不是操作系统级沙箱：Host 本身以启动用户权限运行。

## 失败语义

- 文件不存在、是目录、参数缺少/类型错误、读文件超限、路径越界、`old_text` 匹配 0 次或多次（无 `replace_all`）都会以 Go error 返回给 `Agent.executeTool`。
- Agent 会把这类错误转成 `tool` 消息的 `error: ...` 内容交给模型，让模型有机会修正（例如先 `read_file` 再重试 `edit_file`）。
- `read_file` 不自动转换行尾；在 Windows 上读到的 CRLF 文本需要按原文匹配或先统一行尾。

## 示例

模型会发出类似调用：

```json
{"name":"edit_file","arguments":"{\"path\":\"notes.txt\",\"old_text\":\"hello world\",\"new_text\":\"hello mote\"}"}
```

`internal/e2e` 的 `TestAgentEditsWorkspaceFileThroughCLI` 用真实二进制验证：CLI 配置 OpenAI 兼容端点 → 假 Provider 返回 `edit_file` 工具调用 → Host 修改工作目录里的 `greeting.txt` → 第二轮 Provider 返回最终回答 → SQLite 中保留完整四消息会话。

当前没有 shell 工具，也没有逐次工具审批面板。