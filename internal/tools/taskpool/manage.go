package taskpool

import (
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

// ---- task_status ----

type taskStatusTool struct{ tk *Toolkit }

type taskStatusArgs struct {
	TaskID string `json:"task_id"`
}

func (t *taskStatusTool) Definition() llm.ToolSpec {
	return taskDef(tasks.TaskStatusToolName,
		"Return a non-blocking status snapshot of one task created by async_run or by an ordinary tool call: id, tool, status (queued, running, succeeded, failed or cancelled), timestamps, duration and a bounded result or error preview. Use wait_task to block for the full result.",
		taskStatusSchema)
}

func (t *taskStatusTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if _, err := tool.RequireDescription(args); err != nil {
		return "", err
	}
	if err := t.tk.ensurePool(); err != nil {
		return "", err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var in taskStatusArgs
	if err := decodeObject(args, &in); err != nil {
		return "", err
	}
	id := strings.TrimSpace(in.TaskID)
	if id == "" {
		return "", errors.New("task_id is required")
	}
	snap, ok := t.tk.pool.Snapshot(id)
	if !ok {
		return "", taskNotFoundError(id)
	}
	var b strings.Builder
	taskHeader(&b, snap)
	switch snap.Status {
	case tasks.StatusFailed, tasks.StatusCancelled:
		fmt.Fprintf(&b, "error: %s\n", previewText(snap.Error))
	case tasks.StatusSucceeded:
		fmt.Fprintf(&b, "result_chars: %d\n", snap.ResultChars)
		if res, werr := t.tk.pool.Wait(ctx, id); werr == nil {
			fmt.Fprintf(&b, "result_preview:\n%s\n", previewText(res.Content))
		}
	default:
		b.WriteString("note: the task has not finished; use wait_task to block for its result.\n")
	}
	return b.String(), nil
}

// ---- task_list ----

type taskListTool struct{ tk *Toolkit }

type taskListArgs struct {
	SessionID string `json:"session_id"`
	Limit     *int   `json:"limit"`
}

const (
	defaultTaskListLimit = 20
	maxTaskListLimit     = 100
)

func (t *taskListTool) Definition() llm.ToolSpec {
	return taskDef(tasks.TaskListToolName,
		"List the Host task pool's retained tasks, newest first: id, tool, status, background flag, session id, creation time, duration and description. Includes background tasks from async_run and the recorded foreground tool calls. Optionally filter by session_id and cap the row count with limit (default 20, max 100). The list is Host-wide and in-memory: Host restart clears it and old finished tasks are evicted.",
		taskListSchema)
}

func (t *taskListTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if _, err := tool.RequireDescription(args); err != nil {
		return "", err
	}
	if err := t.tk.ensurePool(); err != nil {
		return "", err
	}
	var in taskListArgs
	if err := decodeObject(args, &in); err != nil {
		return "", err
	}
	limit := defaultTaskListLimit
	if in.Limit != nil {
		if *in.Limit < 1 || *in.Limit > maxTaskListLimit {
			return "", fmt.Errorf("limit must be between 1 and %d", maxTaskListLimit)
		}
		limit = *in.Limit
	}
	sessionFilter := strings.TrimSpace(in.SessionID)
	all := t.tk.pool.Snapshots()
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].ID > all[j].ID
		}
		return all[i].CreatedAt.After(all[j].CreatedAt)
	})
	matched := make([]tasks.Snapshot, 0, len(all))
	for _, s := range all {
		if sessionFilter != "" && s.SessionID != sessionFilter {
			continue
		}
		matched = append(matched, s)
	}
	var b strings.Builder
	if len(matched) == 0 {
		if sessionFilter != "" {
			fmt.Fprintf(&b, "No tasks found for session %s.\n", sessionFilter)
		} else {
			b.WriteString("No tasks found.\n")
		}
		return b.String(), nil
	}
	shown := matched
	truncated := false
	if len(shown) > limit {
		shown = shown[:limit]
		truncated = true
	}
	fmt.Fprintf(&b, "tasks: %d shown of %d (newest first)\n", len(shown), len(matched))
	for _, s := range shown {
		kind := "foreground"
		if s.Background {
			kind = "background"
		}
		fmt.Fprintf(&b, "%s | %s | %s | %s | session=%s | created=%s | duration_ms=%d",
			s.ID, s.Status, kind, s.Tool, orDash(s.SessionID), formatTime(s.CreatedAt), s.DurationMs)
		if s.Description != "" {
			fmt.Fprintf(&b, " | description=%s", s.Description)
		}
		b.WriteByte('\n')
	}
	if truncated {
		fmt.Fprintf(&b, "[truncated: showing %d of %d matching tasks; raise limit or filter by session_id]\n", len(shown), len(matched))
	}
	return b.String(), nil
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// ---- cancel_task ----

type cancelTaskTool struct{ tk *Toolkit }

type cancelTaskArgs struct {
	TaskID string `json:"task_id"`
}

func (t *cancelTaskTool) Definition() llm.ToolSpec {
	return taskDef(tasks.CancelTaskToolName,
		"Cancel a queued or running task created by async_run or by an ordinary tool call. A queued task is cancelled immediately and never runs. A running task has its context cancelled, which terminates it (the shell tool kills the whole process tree). Cancelling an already-finished task is a no-op reported clearly. Use task_status or wait_task afterwards to observe the final status.",
		cancelTaskSchema)
}

func (t *cancelTaskTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if _, err := tool.RequireDescription(args); err != nil {
		return "", err
	}
	if err := t.tk.ensurePool(); err != nil {
		return "", err
	}
	var in cancelTaskArgs
	if err := decodeObject(args, &in); err != nil {
		return "", err
	}
	id := strings.TrimSpace(in.TaskID)
	if id == "" {
		return "", errors.New("task_id is required")
	}
	out, err := t.tk.pool.Cancel(id)
	if err != nil {
		if errors.Is(err, tasks.ErrNotFound) {
			return "", taskNotFoundError(id)
		}
		return "", err
	}
	if !out.Changed {
		return fmt.Sprintf("task %s (%s) is already %s; nothing to cancel.\n", out.Snapshot.ID, out.Snapshot.Tool, out.Snapshot.Status), nil
	}
	if out.Snapshot.Status == tasks.StatusCancelled {
		return fmt.Sprintf("Cancelled task %s (%s) before it started.\n", out.Snapshot.ID, out.Snapshot.Tool), nil
	}
	return fmt.Sprintf("Cancellation requested for task %s (%s). The tool context is cancelled; use task_status(task_id=%q) or wait_task(task_id=%q) to observe the final status.\n", out.Snapshot.ID, out.Snapshot.Tool, out.Snapshot.ID, out.Snapshot.ID), nil
}

const taskStatusSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this status check is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "task_id": {
      "type": "string",
      "description": "Required. The task id returned by async_run (or seen in task_list), for example \"task-3\"."
    }
  },
  "required": ["description", "task_id"],
  "additionalProperties": false
}`

const taskListSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this task listing is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "session_id": {
      "type": "string",
      "description": "Optional. Only list tasks submitted from this session id. Omit to list the Host-wide task list."
    },
    "limit": {
      "type": "integer",
      "minimum": 1,
      "maximum": 100,
      "description": "Optional maximum number of tasks to return, newest first. Default 20; maximum 100."
    }
  },
  "required": ["description"],
  "additionalProperties": false
}`

const cancelTaskSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this cancellation is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "task_id": {
      "type": "string",
      "description": "Required. The id of the queued or running task to cancel, for example \"task-3\"."
    }
  },
  "required": ["description", "task_id"],
  "additionalProperties": false
}`
