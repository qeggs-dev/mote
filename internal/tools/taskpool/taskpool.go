// Package taskpool defines the model-facing task-control tools: async_run,
// wait_task, task_status, task_list and cancel_task.
//
// The tools are thin adapters over the Host TaskPool (*tasks.Pool). The
// agent loop executes these control tools inline (never as pooled tasks) so
// they cannot recurse or deadlock on themselves. async_run refuses the
// control tools as targets and validates the target name and arguments
// before anything is submitted.
package taskpool

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/tasks"
	"github.com/qeggs-dev/mote/internal/tool"
)

// Options configures the task-control toolkit.
type Options struct {
	// Pool is the Host task pool (required).
	Pool *tasks.Pool
	// Targets is the registry of normal tools that async_run may submit.
	Targets tool.Registry
	// SessionID is recorded on background tasks submitted from this agent.
	SessionID string
}

// Toolkit exposes the five task-control tools.
type Toolkit struct {
	pool      *tasks.Pool
	targets   tool.Registry
	sessionID string
}

// New builds the task-control toolkit. A nil pool makes every tool return a
// clear setup error when invoked.
func New(opts Options) *Toolkit {
	return &Toolkit{pool: opts.Pool, targets: opts.Targets, sessionID: opts.SessionID}
}

// Tools returns the five task-control tools in display order: async_run,
// wait_task, task_status, task_list, cancel_task.
func (t *Toolkit) Tools() []tool.Tool {
	return []tool.Tool{
		&asyncRunTool{tk: t},
		&waitTaskTool{tk: t},
		&taskStatusTool{tk: t},
		&taskListTool{tk: t},
		&cancelTaskTool{tk: t},
	}
}

func (t *Toolkit) ensurePool() error {
	if t == nil || t.pool == nil {
		return errors.New("task pool is not configured")
	}
	return nil
}

// availableTargets lists the normal tool names async_run accepts, sorted.
func (t *Toolkit) availableTargets() []string {
	if t == nil || t.targets == nil {
		return nil
	}
	names := make([]string, 0, 16)
	for _, def := range t.targets.Definitions() {
		if def.Name == "" || tasks.IsControlTool(def.Name) {
			continue
		}
		names = append(names, def.Name)
	}
	sort.Strings(names)
	return names
}

func (t *Toolkit) hasTarget(name string) bool {
	for _, n := range t.availableTargets() {
		if n == name {
			return true
		}
	}
	return false
}

// ---- shared formatting helpers ----

const maxPreviewRunes = 400

func previewText(text string) string {
	runes := []rune(text)
	if len(runes) <= maxPreviewRunes {
		return text
	}
	return string(runes[:maxPreviewRunes]) + "..."
}

func formatTime(tm time.Time) string {
	if tm.IsZero() {
		return "-"
	}
	return tm.UTC().Format(time.RFC3339)
}

// taskHeader writes the common task identity block used by wait_task and
// task_status.
func taskHeader(b *strings.Builder, s tasks.Snapshot) {
	fmt.Fprintf(b, "task_id: %s\n", s.ID)
	fmt.Fprintf(b, "tool: %s\n", s.Tool)
	fmt.Fprintf(b, "status: %s\n", s.Status)
	fmt.Fprintf(b, "background: %t\n", s.Background)
	if s.Description != "" {
		fmt.Fprintf(b, "description: %s\n", s.Description)
	}
	if s.SessionID != "" {
		fmt.Fprintf(b, "session_id: %s\n", s.SessionID)
	}
	fmt.Fprintf(b, "created_at: %s\n", formatTime(s.CreatedAt))
	if !s.StartedAt.IsZero() {
		fmt.Fprintf(b, "started_at: %s\n", formatTime(s.StartedAt))
	}
	if !s.FinishedAt.IsZero() {
		fmt.Fprintf(b, "finished_at: %s\n", formatTime(s.FinishedAt))
		fmt.Fprintf(b, "duration_ms: %d\n", s.DurationMs)
	}
}

// resultText renders the model-visible result of a finished task for
// wait_task: the target's Purpose line followed by its content, or an error.
func resultText(res tasks.Result, desc string) (string, error) {
	switch res.Status {
	case tasks.StatusSucceeded:
		var b strings.Builder
		fmt.Fprintf(&b, "task_id: %s\n", res.ID)
		fmt.Fprintf(&b, "tool: %s\n", res.Tool)
		fmt.Fprintf(&b, "status: %s\n", res.Status)
		fmt.Fprintf(&b, "duration_ms: %d\n", res.Duration.Milliseconds())
		b.WriteString("\n")
		b.WriteString(tool.WithPurpose(desc, res.Content))
		return b.String(), nil
	case tasks.StatusFailed:
		msg := fmt.Sprintf("task %s (%s) failed: %s", res.ID, res.Tool, res.Error)
		if desc != "" {
			msg += "\ntask description: " + desc
		}
		return "", errors.New(msg)
	case tasks.StatusCancelled:
		msg := fmt.Sprintf("task %s (%s) was cancelled", res.ID, res.Tool)
		if res.Error != "" && res.Error != "context canceled" && res.Error != "cancelled" {
			msg += ": " + res.Error
		}
		if desc != "" {
			msg += "\ntask description: " + desc
		}
		return "", errors.New(msg)
	default:
		return "", fmt.Errorf("task %s is not finished (status %s)", res.ID, res.Status)
	}
}

// decodeObject unmarshals args (an empty value is treated as {}) into dst.
func decodeObject(args json.RawMessage, dst any) error {
	trimmed := strings.TrimSpace(string(args))
	if trimmed == "" {
		trimmed = "{}"
	}
	if err := json.Unmarshal([]byte(trimmed), dst); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	return nil
}

func taskNotFoundError(id string) error {
	return fmt.Errorf("unknown task id %q; use task_list to see retained task ids (tasks are kept in Host memory and older finished tasks may be evicted)", id)
}

func taskDef(name, description, schema string) llm.ToolSpec {
	return llm.ToolSpec{Name: name, Description: description, Parameters: json.RawMessage(schema)}
}
