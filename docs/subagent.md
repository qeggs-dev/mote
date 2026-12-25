# SubAgent（`subagent` 工具）

`subagent` 是主 Agent 唯一可用的委派工具：在同一个 Host、同一个 Store、同一个 Provider、同一个工作目录下，为一项自包含任务创建**全新的独立 session** 与**全新的上下文**，同步跑一个普通子 Agent 回合，然后把子 session id 和最终报告作为工具结果交回父 Agent。子代理只有文件工具，不能再委派（一跳限制），也没有 `title` 工具，不能修改会话标题。实现位于 `internal/tools/subagent` 与 `internal/host/subagent_runtime.go`。

## 参数（模型可见 schema）

| 参数 | 必需 | 约束与含义 |
|---|---|---|
| `description` | 是 | 按 R-005：本次调用目的的单行说明，非空、最多 500 字符、不得含控制字符；用于审计与 `Purpose:` 行。缺失/空白/非法会在任何副作用之前被 `tool.RequireDescription` 拒绝。 |
| `prompt` | 是 | 交给子代理的完整任务。`TrimSpace` 后必须非空；可多行。子代理上下文全新且不能向用户追问，调用方必须在这里写清目标、约束与所需上下文。 |
| `name` | 否 | 短标签，用于子 session 标题。最多 64 个 rune，必须单行且不含 Unicode 控制字符；前后空白会去掉。省略或空白时用 `prompt` 压成单行后的前 48 个 rune 作为标题摘要。 |

JSON Schema 的 `required` 为 `["description", "prompt"]`，`additionalProperties: false`。工具说明与参数说明均为英文（R-006）。非法参数在创建子 session 前返回英文工具错误。`name` 超长、换行/制表符/控制字符会被拒绝。

调用示例（模型发出的 tool call）：

```json
{"name":"subagent","arguments":"{\"description\":\"Ask a fresh subagent to inspect notes.txt\",\"prompt\":\"Read notes.txt and report its exact contents. Do not edit anything.\",\"name\":\"note-reader\"}"}
```

## 执行语义

1. 父 Agent 自己的 registry 有 26 个工具：14 个普通工具（四个文件工具 + `shell` + `read_shell_log` + `glob` + `grep` + `memory_write` + `memory_search` + `memory_read` + `memory_list` + `subagent` + `title`）+ 7 个 elevated 工具（`list_dir_elevated`/`read_file_elevated`/`write_file_elevated`/`edit_file_elevated`/`glob_elevated`/`grep_elevated`/`shell_elevated`）+ 5 个任务控制工具（`async_run`/`wait_task`/`task_status`/`task_list`/`cancel_task`）。子代理仍只有四个**普通**文件工具（**没有 elevated**）；它的文件调用也经共享 TaskPool 提交为 foreground 任务（嵌套提交不另占并发槽），父可以用 `async_run(tool:"subagent", ...)` 把委派放到后台（要在同一回合 `wait_task` 才能参与审批）。见 [tasks.md](tasks.md)。
2. `subagent.Execute` 校验参数后回调 Host 闭包；回调直接用当前轮构建好的 Provider、Store 与文件工具 registry，**不经过 Host HTTP，也不获取 `host.turnMu`**，所以不会与父回合的全局锁死锁。
3. Host 在共享 Store 中 `CreateSession` 一个新会话，标题为 `Subagent: <name>`；`name` 省略时为 `Subagent: <prompt 的简短单行摘要>`。该 session 与普通会话完全同构，出现在 `GET /api/v1/sessions` 与 WebUI 会话列表，可由用户切换、看历史、导出。
4. 子 Agent 用相同 Provider/Store 和同一个以 Host Workspace 为 root 的文件工具集合（仍是四个**普通**文件工具，带 `read_file` 的 `offset`/`limit` 分片与 `write_file` 的 `append` 参数，**不含 elevated**、`shell`、搜索、日志或记忆工具），系统提示为「父系统提示 + 子代理角色说明」：明确它是受委托的子代理、拥有全新上下文、仅文件工具、不能向用户提问也不能再委派，完成任务后给简短报告。它沿用父调用传入的 ctx，**继承父回合的审批 gate**：`pending` 时子代理的首次文件调用可触发**父会话**上的 sandbox consent（子 session 的 approval 端点为 `pending:null`，决定只从父会话提交）；进入 `workspace` 后，子的越界文件调用**不会阻塞审批**，而是直接返回 `sandbox denied: ... outside workspace ...`（提示 `read_file_elevated` 等，但子并未被提供 elevated 工具），因此子只能访问 Workspace 内文件。
5. 子 Agent 从全新上下文运行普通 `Agent.Send`（同一 `MaxSteps=16`、相同的每模型上下文预算：limit / threshold / keep_recent_messages / send_reasoning、父回合的同一个 contextinject Pipeline），把 `prompt` 作为全新 session 的第一条 user 消息。子代理每次主调用同样收到 runtime-context、time-context、agent-instructions（受 workspace 沙盒状态约束）等注入，但 `tool-guidance` 按子代理仅有的四个文件工具裁剪，且没有 `memory-guidance`，也不会出现 `title` 的标题引导；注入仍是 ephemeral、不写子日志。子调用同步串行完成；若子在回合中触发压缩，也走与父相同的摘要 -> User `Got It` 握手 -> `Continue the task.` 流程。
6. 成功后工具结果格式为：

   ```text
   Purpose: <父模型提供的 description>
   Subagent session: ses_...

   <子代理最终 content>
   ```

   子最终内容为空时用占位文本 `(the subagent returned no final response)`，仍返回 session id。

7. 子 Agent 若失败（Provider 报错、上下文错误、构造错误等），工具以 `subagent session <child id>: ...` 返回 Go error；`Agent.executeTool` 会把它作为带 `Purpose:` 前缀的模型可见 `error: ...` 工具结果（`is_error:true`），父 Agent 可继续修正或自行完成。已创建的失败子 session 与其已追加日志保留，便于审计；错误里包含 child id 以便定位。

### 独立上下文与日志

- 子 session 只有自己的 `user/message`、`assistant/message`、`tool/call`、`tool/result` 等日志；不会复制父 session 的历史，父也不复制子日志。父的模型只看到 `subagent` 工具结果里的 child session id 与最终报告，不会直接看到子代理每次文件工具调用的原文。
- 子 session 的 `system/message`（如自动压缩握手边界）、完整 reasoning 与 usage 都在子日志中，按 [session-log.md](session-log.md) 的同一规则投影；`send_reasoning=true` 时子代理的后续 Provider 请求也会按 [llm.md](llm.md) 回传其之前的 reasoning（不包含父的 reasoning，因上下文独立）。
- 父子共享 Workspace 和普通文件工具的实现与边界：Workspace 内直接执行；Workspace 外（含 symlink 逃逸）普通工具直接 `sandbox denied`。父可以通过 `*_elevated` 工具（每次审批后无沙箱）访问外部，**子代理没有 elevated 工具、也无法提权**；子在 pending 时的同意请求仍通过父回合 `approval.Gate` 显示在父会话。子代理没有 `shell` 工具；它修改的文件对父及用户可见。

### 一跳限制

子 Agent 的 registry **只有**四个普通工具 `list_dir`、`read_file`、`write_file`、`edit_file`，**不含任何 `*_elevated`**、也不含 `shell`/`shell_elevated`、`read_shell_log`、`glob`/`grep`、`memory_*`、`subagent` 与 `title`，因此不会递归委派、执行命令、查询 shell 日志、访问记忆库、修改任何会话标题或提权到无沙箱。父 Agent 的 `title` 工具用 `buildAgent` 的当前 session id 闭包绑定，schema 没有 session id 参数；子代理拿不到这个工具，也不能借父的工具改标题。子代理也可用带分片参数的文件工具（共享同一个 `files.Toolkit`，`writeMu` 串行化写）。父调用参数中的 `name`/`prompt` 不会让子获得委派工具；若子在无工具的情况下尝试 `subagent`，会得到普通未知工具错误。

## 用量口径

子 Agent 的主调用、文件工具步数与压缩调用只记在子 session 的日志中；`subagent` 工具返回给父的 `Content` 不包含子 usage。父回合的 `Result.Usage` / `Result.Steps` / `Result.ToolCalls` / `Result.Compactions` **只统计父自己的调用**：一次 `subagent` 调用对父只是一个工具调用（`ToolCalls+1`，子步骤不增加父 `Steps`）。子 session 的 usage 可从自己的 `entries` 读取；WebUI 切换到子会话时按该会话自己的统计栏显示。子代理继承父当次 `buildAgent` 的上下文压缩预算，因此子也可能出现 `system/message` Compaction 边界和 `compactions` 计数。

## 已知限制与边界

- 仅一层委派；子不能再创建子代理。
- 同步、顺序执行：父的一次 `subagent` 调用等子整个回合结束才返回；多个调用按父 assistant 的 tool_calls 顺序逐个运行，并行委派尚未实现。
- 子 session 无独立的 HTTP 活跃回合注册（只有父回合可被 `/steer` 插话）；不能向运行中的子代理发 steer。
- 没有 parent id / tree 结构存储：子 session 与普通 session 同构，只靠 `Subagent: …` 标题与父子日志内容识别；`/sessions` 不做嵌套 UI。
- 子代理结果只回到父为它生成的 tool/result，不自动展示给用户；用户可在会话列表切换查看完整子日志。
- 子代理与父共享同一个 Workspace root 和四个普通文件工具，但**不是相同的完整权限**：子代理没有 elevated/shell，被 Workspace 沙盒限制，Workspace 外访问直接 sandbox denied，无法像父那样经用户审批后走无沙箱路线。它也没有额外的 OS 级隔离。
- 没有独立的子代理专用超时；随父请求的 `context` 一起取消，取消后已追加的子日志保留。
