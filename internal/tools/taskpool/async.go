package taskpool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/tasks"
	"github.com/qeggs-dev/mote/internal/tool"
)

type asyncRunTool struct{ tk *Toolkit }

type asyncRunArgs struct {
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
}

func (t *asyncRunTool) Definition() llm.ToolSpec {
	return taskDef(tasks.AsyncRunToolName,
		"Start any normal registered tool (for example shell, read_file, glob, grep, memory_write or subagent) as a background task and return its task id immediately. The task keeps running after this turn returns while the Host stays up. Use wait_task with the returned task_id to get the target tool's result, task_status to poll, task_list to list tasks, or cancel_task to stop it. Task-control tools (async_run, wait_task, task_status, task_list, cancel_task) cannot be targets. The arguments object must be the target tool's exact arguments, including the target tool's own required description.",
		asyncRunSchema)
}

func (t *asyncRunTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if _, err := tool.RequireDescription(args); err != nil {
		return "", err
	}
	if err := t.tk.ensurePool(); err != nil {
		return "", err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var in asyncRunArgs
	if err := decodeObject(args, &in); err != nil {
		return "", err
	}
	target := strings.TrimSpace(in.Tool)
	if target == "" {
		return "", errors.New("tool is required and must not be empty")
	}
	if tasks.IsControlTool(target) {
		return "", fmt.Errorf("tool %q is a task-control tool and cannot be used as an async_run target (task-control tools run inline and must not recurse into the task pool)", target)
	}
	if !t.tk.hasTarget(target) {
		avail := t.tk.availableTargets()
		sort.Strings(avail)
		return "", fmt.Errorf("unknown tool %q for async_run; available tools: %s", target, strings.Join(avail, ", "))
	}
	rawArgs := bytes.TrimSpace(in.Arguments)
	if len(rawArgs) == 0 || bytes.Equal(rawArgs, []byte("null")) {
		return "", errors.New("arguments is required and must be a JSON object with the target tool's arguments")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(rawArgs, &obj); err != nil || obj == nil {
		if err == nil {
			err = errors.New("got null")
		}
		return "", fmt.Errorf("arguments must be a JSON object with the target tool's arguments: %v", err)
	}
	targetDescription, err := tool.RequireDescription(rawArgs)
	if err != nil {
		return "", fmt.Errorf("target tool arguments must include a valid description: %w", err)
	}
	// Copy the arguments: the caller's slice may be reused after this call.
	targetArgs := json.RawMessage(append([]byte(nil), rawArgs...))
	snap, err := t.tk.pool.Submit(ctx, tasks.Request{
		Tool:        target,
		Description: targetDescription,
		SessionID:   t.tk.sessionID,
		Background:  true,
		Run: func(runCtx context.Context) (string, error) {
			return t.tk.targets.Execute(runCtx, target, targetArgs)
		},
	})
	if err != nil {
		return "", fmt.Errorf("cannot start background task: %w", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "task_id: %s\n", snap.ID)
	fmt.Fprintf(&b, "tool: %s\n", snap.Tool)
	fmt.Fprintf(&b, "status: %s\n", snap.Status)
	fmt.Fprintf(&b, "description: %s\n", snap.Description)
	fmt.Fprintf(&b, "hint: use wait_task(task_id=%q) to wait for the result, task_status(task_id=%q) to check progress, task_list to list tasks, or cancel_task(task_id=%q) to cancel it.\n", snap.ID, snap.ID, snap.ID)
	return b.String(), nil
}

const asyncRunSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this background call is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "tool": {
      "type": "string",
      "description": "Required. Name of the registered tool to run as a background task. Examples: \"shell\", \"read_file\", \"glob\", \"grep\", \"memory_write\", \"subagent\". Task-control tools (async_run, wait_task, task_status, task_list, cancel_task) cannot be targets."
    },
    "arguments": {
      "type": "object",
      "description": "Required. The exact arguments object for the target tool, including the target tool's own required description field. Example for shell: {\"description\":\"Run the slow test suite in the background\",\"command\":\"go test ./...\"}. Example for read_file: {\"description\":\"Read notes.txt in the background\",\"path\":\"notes.txt\"}."
    }
  },
  "required": ["description", "tool", "arguments"],
  "additionalProperties": false
}`
