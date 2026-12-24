package taskpool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/tasks"
	"github.com/qeggs-dev/mote/internal/tool"
)

const (
	defaultWaitTimeoutSeconds = 30
	maxWaitTimeoutSeconds     = 600
)

type waitTaskTool struct{ tk *Toolkit }

type waitTaskArgs struct {
	TaskID         string `json:"task_id"`
	TimeoutSeconds *int   `json:"timeout_seconds"`
}

func (t *waitTaskTool) Definition() llm.ToolSpec {
	return taskDef(tasks.WaitTaskToolName,
		"Wait for a background task created by async_run to finish and return the target tool's result (or its error). Blocks until the task reaches a terminal status or timeout_seconds elapses; on timeout it reports that the task is still running and can be called again with the same task_id. Waiting for an already-finished task returns the same result again. A task id is never reused; unknown ids return a clear error.",
		waitTaskSchema)
}

func (t *waitTaskTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if _, err := tool.RequireDescription(args); err != nil {
		return "", err
	}
	if err := t.tk.ensurePool(); err != nil {
		return "", err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var in waitTaskArgs
	if err := decodeObject(args, &in); err != nil {
		return "", err
	}
	id := strings.TrimSpace(in.TaskID)
	if id == "" {
		return "", errors.New("task_id is required")
	}
	timeoutSeconds := defaultWaitTimeoutSeconds
	if in.TimeoutSeconds != nil {
		if *in.TimeoutSeconds < 1 || *in.TimeoutSeconds > maxWaitTimeoutSeconds {
			return "", fmt.Errorf("timeout_seconds must be between 1 and %d", maxWaitTimeoutSeconds)
		}
		timeoutSeconds = *in.TimeoutSeconds
	}
	if _, ok := t.tk.pool.Snapshot(id); !ok {
		return "", taskNotFoundError(id)
	}
	waitCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	res, err := t.tk.pool.Wait(waitCtx, id)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			snap, ok := t.tk.pool.Snapshot(id)
			if !ok {
				return "", taskNotFoundError(id)
			}
			return stillRunningText(snap, timeoutSeconds), nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.Is(err, tasks.ErrNotFound) {
			return "", taskNotFoundError(id)
		}
		return "", err
	}
	if res.Status == tasks.StatusSucceeded {
		snap, _ := t.tk.pool.Snapshot(id)
		return resultText(res, snap.Description)
	}
	return resultText(res, taskDescription(t.tk.pool, res.ID))
}

func taskDescription(p *tasks.Pool, id string) string {
	if p == nil {
		return ""
	}
	if snap, ok := p.Snapshot(id); ok {
		return snap.Description
	}
	return ""
}

func stillRunningText(snap tasks.Snapshot, timeoutSeconds int) string {
	var b strings.Builder
	taskHeader(&b, snap)
	fmt.Fprintf(&b, "waited_seconds: %d\n", timeoutSeconds)
	switch snap.Status {
	case tasks.StatusQueued:
		fmt.Fprintf(&b, "note: the task is still queued (waiting for a concurrency slot); call wait_task again with task_id=%q to keep waiting.\n", snap.ID)
	default:
		fmt.Fprintf(&b, "note: the task is still running after waiting %d seconds; call wait_task again with task_id=%q to keep waiting.\n", timeoutSeconds, snap.ID)
	}
	return b.String()
}

const waitTaskSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this wait is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "task_id": {
      "type": "string",
      "description": "Required. The task id returned by async_run, for example \"task-3\"."
    },
    "timeout_seconds": {
      "type": "integer",
      "minimum": 1,
      "maximum": 600,
      "description": "Optional. Maximum number of seconds to block before returning while the task is still running. Default 30, minimum 1, maximum 600. On timeout the result reports the current status (running or queued) so wait_task can be called again."
    }
  },
  "required": ["description", "task_id"],
  "additionalProperties": false
}`
