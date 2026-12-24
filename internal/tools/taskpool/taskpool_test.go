package taskpool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/tasks"
	"github.com/qeggs-dev/mote/internal/tool"
)

type fakeTool struct {
	name string
	run  func(ctx context.Context, args json.RawMessage) (string, error)
}

func (f *fakeTool) Definition() llm.ToolSpec {
	return llm.ToolSpec{
		Name:        f.name,
		Description: "fake " + f.name,
		Parameters:  json.RawMessage(`{"type":"object","properties":{"description":{"type":"string"}},"required":["description"],"additionalProperties":false}`),
	}
}

func (f *fakeTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if _, err := tool.RequireDescription(args); err != nil {
		return "", err
	}
	if f.run == nil {
		return f.name + "-ok", nil
	}
	return f.run(ctx, args)
}

type fakeRegistry struct {
	tools map[string]tool.Tool
	order []string
}

func newFakeRegistry(ts ...tool.Tool) *fakeRegistry {
	r := &fakeRegistry{tools: map[string]tool.Tool{}}
	for _, t := range ts {
		r.tools[t.Definition().Name] = t
		r.order = append(r.order, t.Definition().Name)
	}
	return r
}

func (r *fakeRegistry) Definitions() []llm.ToolSpec {
	out := make([]llm.ToolSpec, 0, len(r.order))
	for _, n := range r.order {
		out = append(out, r.tools[n].Definition())
	}
	return out
}

func (r *fakeRegistry) Execute(ctx context.Context, name string, args json.RawMessage) (string, error) {
	if t, ok := r.tools[name]; ok {
		return t.Execute(ctx, args)
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

func newTestToolkit(t *testing.T, opts tasks.Options, fakes ...tool.Tool) (*Toolkit, *tasks.Pool) {
	t.Helper()
	if len(fakes) == 0 {
		fakes = []tool.Tool{&fakeTool{name: "echo"}, &fakeTool{name: "shell"}}
	}
	pool := tasks.New(opts)
	t.Cleanup(func() { pool.Shutdown(2 * time.Second) })
	return New(Options{Pool: pool, Targets: newFakeRegistry(fakes...), SessionID: "ses_test"}), pool
}

func findTool(t *testing.T, tk *Toolkit, name string) tool.Tool {
	t.Helper()
	for _, tl := range tk.Tools() {
		if tl.Definition().Name == name {
			return tl
		}
	}
	t.Fatalf("tool %q not found", name)
	return nil
}

func callTool(t *testing.T, tk *Toolkit, name string, args map[string]any) (string, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return findTool(t, tk, name).Execute(context.Background(), raw)
}

func taskIDFrom(t *testing.T, out string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "task_id: ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "task_id: "))
		}
	}
	t.Fatalf("no task_id in output:\n%s", out)
	return ""
}

func TestToolSchemasRequireDescriptionAndAreStrict(t *testing.T) {
	tk, _ := newTestToolkit(t, tasks.Options{})
	toolsOut := tk.Tools()
	wantNames := []string{"async_run", "wait_task", "task_status", "task_list", "cancel_task"}
	if len(toolsOut) != len(wantNames) {
		t.Fatalf("tools = %d, want %d", len(toolsOut), len(wantNames))
	}
	for i, tl := range toolsOut {
		def := tl.Definition()
		if def.Name != wantNames[i] {
			t.Errorf("tool[%d] name = %q, want %q", i, def.Name, wantNames[i])
		}
		if !strings.Contains(def.Description, "description") && !strings.Contains(def.Description, "Wait") && !strings.Contains(def.Description, "Return") && !strings.Contains(def.Description, "List") && !strings.Contains(def.Description, "Cancel") {
			t.Errorf("%s description = %q", def.Name, def.Description)
		}
		var schema struct {
			Type                 string                    `json:"type"`
			Properties           map[string]map[string]any `json:"properties"`
			Required             []string                  `json:"required"`
			AdditionalProperties *bool                     `json:"additionalProperties"`
		}
		if err := json.Unmarshal(def.Parameters, &schema); err != nil {
			t.Fatalf("%s schema: %v", def.Name, err)
		}
		if schema.Type != "object" {
			t.Errorf("%s schema type = %q", def.Name, schema.Type)
		}
		if schema.AdditionalProperties == nil || *schema.AdditionalProperties {
			t.Errorf("%s schema must set additionalProperties=false", def.Name)
		}
		if !containsString(schema.Required, "description") {
			t.Errorf("%s required = %v, must include description", def.Name, schema.Required)
		}
		descProp, ok := schema.Properties["description"]
		if !ok || descProp["type"] != "string" {
			t.Errorf("%s description property = %v", def.Name, descProp)
		}
		if text, _ := descProp["description"].(string); !strings.Contains(text, "Required") || !strings.Contains(text, "purpose") {
			t.Errorf("%s description property text = %q", def.Name, text)
		}
	}
	// async_run exposes tool + arguments and documents both with examples.
	var a struct {
		Properties map[string]map[string]any `json:"properties"`
		Required   []string                  `json:"required"`
	}
	_ = json.Unmarshal(findTool(t, tk, "async_run").Definition().Parameters, &a)
	for _, req := range []string{"description", "tool", "arguments"} {
		if !containsString(a.Required, req) {
			t.Errorf("async_run required missing %q: %v", req, a.Required)
		}
	}
	if a.Properties["arguments"]["type"] != "object" {
		t.Errorf("async_run arguments type = %v", a.Properties["arguments"]["type"])
	}
	if text, _ := a.Properties["arguments"]["description"].(string); !strings.Contains(text, "Example") {
		t.Errorf("async_run arguments description lacks an example: %q", text)
	}
	// wait_task optional timeout_seconds has bounds.
	var w struct {
		Properties map[string]map[string]any `json:"properties"`
		Required   []string                  `json:"required"`
	}
	_ = json.Unmarshal(findTool(t, tk, "wait_task").Definition().Parameters, &w)
	if !containsString(w.Required, "task_id") {
		t.Errorf("wait_task required = %v", w.Required)
	}
	for _, field := range []string{"minimum", "maximum"} {
		if _, ok := w.Properties["timeout_seconds"][field]; !ok {
			t.Errorf("wait_task timeout_seconds missing %s", field)
		}
	}
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestControlToolsRequireDescription(t *testing.T) {
	tk, _ := newTestToolkit(t, tasks.Options{})
	for _, tl := range tk.Tools() {
		name := tl.Definition().Name
		for _, raw := range []string{`{}`, `{"task_id":"task-1"}`, `{"tool":"echo","arguments":{}}`} {
			if _, err := tl.Execute(context.Background(), json.RawMessage(raw)); err == nil || !strings.Contains(err.Error(), "description is required") {
				t.Errorf("%s without description accepted %s: %v", name, raw, err)
			}
		}
	}
}

func TestAsyncRunStartsAndWaitTaskReturnsTargetResult(t *testing.T) {
	tk, pool := newTestToolkit(t, tasks.Options{})
	out, err := callTool(t, tk, "async_run", map[string]any{
		"description": "Run echo in the background",
		"tool":        "echo",
		"arguments":   map[string]any{"description": "Echo marker for the test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := taskIDFrom(t, out)
	if !strings.HasPrefix(id, "task-") || !strings.Contains(out, "status: queued") && !strings.Contains(out, "status: running") {
		t.Fatalf("async_run output = %q", out)
	}
	if !strings.Contains(out, "tool: echo") || !strings.Contains(out, "wait_task") {
		t.Fatalf("async_run output lacks hints: %q", out)
	}
	waited, err := callTool(t, tk, "wait_task", map[string]any{"description": "Wait for the echo task", "task_id": id})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(waited, "echo-ok") || !strings.Contains(waited, "status: succeeded") {
		t.Fatalf("wait_task output = %q", waited)
	}
	// The target's own Purpose line is part of the returned result.
	if !strings.Contains(waited, "Purpose: Echo marker for the test\n") {
		t.Fatalf("wait_task output lacks target Purpose line: %q", waited)
	}
	// Repeat wait is idempotent.
	again, err := callTool(t, tk, "wait_task", map[string]any{"description": "Wait for the echo task again", "task_id": id})
	if err != nil || again != waited {
		t.Fatalf("repeat wait = %q, %v; want identical to first (%q)", again, err, waited)
	}
	snap, ok := pool.Snapshot(id)
	if !ok || snap.Tool != "echo" || !snap.Background || snap.SessionID != "ses_test" || snap.Description != "Echo marker for the test" {
		t.Fatalf("task snapshot = %+v, ok=%v", snap, ok)
	}
}

func TestAsyncRunRejectsControlToolsAndUnknownTargets(t *testing.T) {
	tk, _ := newTestToolkit(t, tasks.Options{})
	validArgs := map[string]any{"description": "Descend recursively", "arguments": map[string]any{"description": "Nested async_run"}}
	for _, target := range tasks.ControlToolNames() {
		validArgs["tool"] = target
		_, err := callTool(t, tk, "async_run", validArgs)
		if err == nil || !strings.Contains(err.Error(), "task-control") {
			t.Errorf("async_run(%s) err = %v, want task-control rejection", target, err)
		}
	}
	_, err := callTool(t, tk, "async_run", map[string]any{"description": "Use a missing tool", "tool": "does_not_exist", "arguments": map[string]any{"description": "x"}})
	if err == nil || !strings.Contains(err.Error(), "unknown tool") || !strings.Contains(err.Error(), "echo") {
		t.Fatalf("unknown target err = %v", err)
	}
	_, err = callTool(t, tk, "async_run", map[string]any{"description": "No target", "tool": "", "arguments": map[string]any{"description": "x"}})
	if err == nil || !strings.Contains(err.Error(), "tool is required") {
		t.Fatalf("empty tool err = %v", err)
	}
	_, err = callTool(t, tk, "async_run", map[string]any{"description": "Bad arguments", "tool": "echo", "arguments": "not-an-object"})
	if err == nil {
		t.Fatal("string arguments accepted")
	}
	_, err = callTool(t, tk, "async_run", map[string]any{"description": "Missing target description", "tool": "echo", "arguments": map[string]any{}})
	if err == nil || !strings.Contains(err.Error(), "description") {
		t.Fatalf("target without description err = %v", err)
	}
	_, err = callTool(t, tk, "async_run", map[string]any{"description": "Null arguments", "tool": "echo", "arguments": nil})
	if err == nil || !strings.Contains(err.Error(), "arguments is required") {
		t.Fatalf("null arguments err = %v", err)
	}
}

func TestWaitTaskTimeoutThenFinishAndErrors(t *testing.T) {
	release := make(chan struct{})
	tk, _ := newTestToolkit(t, tasks.Options{}, &fakeTool{name: "slow", run: func(ctx context.Context, _ json.RawMessage) (string, error) {
		select {
		case <-release:
			return "slow-done", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}})
	out, err := callTool(t, tk, "async_run", map[string]any{"description": "Run slow work", "tool": "slow", "arguments": map[string]any{"description": "Wait for the gate"}})
	if err != nil {
		t.Fatal(err)
	}
	id := taskIDFrom(t, out)
	timed, err := callTool(t, tk, "wait_task", map[string]any{"description": "Wait briefly for slow work", "task_id": id, "timeout_seconds": 1})
	if err != nil {
		t.Fatalf("wait timeout returned error: %v", err)
	}
	if !strings.Contains(timed, "status: running") || !strings.Contains(timed, "still running") || !strings.Contains(timed, "waited_seconds: 1") {
		t.Fatalf("timeout output = %q", timed)
	}
	close(release)
	final, err := callTool(t, tk, "wait_task", map[string]any{"description": "Wait for slow work to finish", "task_id": id})
	if err != nil || !strings.Contains(final, "slow-done") || !strings.Contains(final, "status: succeeded") {
		t.Fatalf("final wait = %q, %v", final, err)
	}
	_, err = callTool(t, tk, "wait_task", map[string]any{"description": "Wait for missing task", "task_id": "task-999"})
	if err == nil || !strings.Contains(err.Error(), "unknown task id") {
		t.Fatalf("unknown wait err = %v", err)
	}
	_, err = callTool(t, tk, "wait_task", map[string]any{"description": "Bad timeout", "task_id": id, "timeout_seconds": 0})
	if err == nil || !strings.Contains(err.Error(), "timeout_seconds") {
		t.Fatalf("bad timeout err = %v", err)
	}
	_, err = callTool(t, tk, "wait_task", map[string]any{"description": "No task id"})
	if err == nil || !strings.Contains(err.Error(), "task_id is required") {
		t.Fatalf("missing task id err = %v", err)
	}
}

func TestWaitTaskReturnsTargetFailure(t *testing.T) {
	tk, _ := newTestToolkit(t, tasks.Options{}, &fakeTool{name: "boom", run: func(context.Context, json.RawMessage) (string, error) {
		return "", errors.New("exploded loudly")
	}})
	out, err := callTool(t, tk, "async_run", map[string]any{"description": "Run failing tool", "tool": "boom", "arguments": map[string]any{"description": "Trigger the failure"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = callTool(t, tk, "wait_task", map[string]any{"description": "Collect the failure", "task_id": taskIDFrom(t, out)})
	if err == nil || !strings.Contains(err.Error(), "failed") || !strings.Contains(err.Error(), "exploded loudly") {
		t.Fatalf("wait_task failure err = %v", err)
	}
}

func TestTaskStatusTaskListAndCancel(t *testing.T) {
	release := make(chan struct{})
	tk, pool := newTestToolkit(t, tasks.Options{MaxConcurrent: 1, MaxQueued: 4},
		&fakeTool{name: "hold", run: func(ctx context.Context, _ json.RawMessage) (string, error) {
			select {
			case <-release:
				return "released", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}},
		&fakeTool{name: "echo"},
	)
	first, err := callTool(t, tk, "async_run", map[string]any{"description": "Hold the only slot", "tool": "hold", "arguments": map[string]any{"description": "Block until released"}})
	if err != nil {
		t.Fatal(err)
	}
	firstID := taskIDFrom(t, first)
	second, err := callTool(t, tk, "async_run", map[string]any{"description": "Queue an echo", "tool": "echo", "arguments": map[string]any{"description": "Queued echo"}})
	if err != nil {
		t.Fatal(err)
	}
	secondID := taskIDFrom(t, second)
	// Wait until the first is running so the second is observably queued.
	deadline := time.Now().Add(3 * time.Second)
	for {
		snap, _ := pool.Snapshot(firstID)
		if snap.Status == tasks.StatusRunning || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	status, err := callTool(t, tk, "task_status", map[string]any{"description": "Check the queued echo", "task_id": secondID})
	if err != nil || !strings.Contains(status, "status: queued") || !strings.Contains(status, "tool: echo") {
		t.Fatalf("queued task_status = %q, %v", status, err)
	}
	list, err := callTool(t, tk, "task_list", map[string]any{"description": "List tasks"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(list, firstID) || !strings.Contains(list, secondID) || strings.Index(list, secondID) > strings.Index(list, firstID) {
		t.Fatalf("task_list = %q", list)
	}
	if !strings.Contains(list, "session=ses_test") || !strings.Contains(list, "background") {
		t.Fatalf("task_list missing fields: %q", list)
	}
	other, err := callTool(t, tk, "task_list", map[string]any{"description": "List other session", "session_id": "ses_other"})
	if err != nil || !strings.Contains(other, "No tasks found") {
		t.Fatalf("filtered task_list = %q, %v", other, err)
	}
	limited, err := callTool(t, tk, "task_list", map[string]any{"description": "List one task", "limit": 1})
	if err != nil || strings.Contains(limited, firstID) == strings.Contains(limited, secondID) {
		t.Fatalf("limited task_list = %q, %v", limited, err)
	}
	// Cancel the queued task: it is cancelled immediately and never runs.
	cancelOut, err := callTool(t, tk, "cancel_task", map[string]any{"description": "Cancel the queued echo", "task_id": secondID})
	if err != nil || !strings.Contains(cancelOut, "Cancelled task") {
		t.Fatalf("cancel queued = %q, %v", cancelOut, err)
	}
	status, err = callTool(t, tk, "task_status", map[string]any{"description": "Check the cancelled echo", "task_id": secondID})
	if err != nil || !strings.Contains(status, "status: cancelled") {
		t.Fatalf("cancelled task_status = %q, %v", status, err)
	}
	// Cancelling a terminal task is a clear no-op.
	noop, err := callTool(t, tk, "cancel_task", map[string]any{"description": "Cancel the finished echo", "task_id": secondID})
	if err != nil || !strings.Contains(noop, "already cancelled") || !strings.Contains(noop, "nothing to cancel") {
		t.Fatalf("cancel terminal = %q, %v", noop, err)
	}
	// Cancel the running task; the blocked tool observes context cancellation.
	_, err = callTool(t, tk, "cancel_task", map[string]any{"description": "Cancel the running hold", "task_id": firstID})
	if err != nil {
		t.Fatal(err)
	}
	res, err := pool.Wait(context.Background(), firstID)
	if err != nil || res.Status != tasks.StatusCancelled {
		t.Fatalf("cancelled running task result = %+v, %v", res, err)
	}
	status, err = callTool(t, tk, "task_status", map[string]any{"description": "Check the cancelled hold", "task_id": firstID})
	if err != nil || !strings.Contains(status, "status: cancelled") {
		t.Fatalf("cancelled running task_status = %q, %v", status, err)
	}
	_, err = callTool(t, tk, "cancel_task", map[string]any{"description": "Cancel missing task", "task_id": "task-404"})
	if err == nil || !strings.Contains(err.Error(), "unknown task id") {
		t.Fatalf("cancel unknown err = %v", err)
	}
}

func TestTaskStatusSuccessPreviewAndErrors(t *testing.T) {
	tk, _ := newTestToolkit(t, tasks.Options{})
	out, err := callTool(t, tk, "async_run", map[string]any{"description": "Run echo for status", "tool": "echo", "arguments": map[string]any{"description": "Echo for preview"}})
	if err != nil {
		t.Fatal(err)
	}
	id := taskIDFrom(t, out)
	if _, err := callTool(t, tk, "wait_task", map[string]any{"description": "Wait for echo", "task_id": id}); err != nil {
		t.Fatal(err)
	}
	status, err := callTool(t, tk, "task_status", map[string]any{"description": "Inspect finished echo", "task_id": id})
	if err != nil || !strings.Contains(status, "status: succeeded") || !strings.Contains(status, "result_preview:") || !strings.Contains(status, "echo-ok") {
		t.Fatalf("status = %q, %v", status, err)
	}
	_, err = callTool(t, tk, "task_status", map[string]any{"description": "Inspect missing task", "task_id": "task-404"})
	if err == nil || !strings.Contains(err.Error(), "unknown task id") {
		t.Fatalf("unknown task_status err = %v", err)
	}
	_, err = callTool(t, tk, "task_list", map[string]any{"description": "Bad list limit", "limit": 999})
	if err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("bad limit err = %v", err)
	}
}

func TestNilPoolErrorsClearly(t *testing.T) {
	tk := New(Options{})
	for _, tl := range tk.Tools() {
		raw := `{"description":"check nil pool","task_id":"task-1","tool":"echo","arguments":{"description":"x"}}`
		if _, err := tl.Execute(context.Background(), json.RawMessage(raw)); err == nil || !strings.Contains(err.Error(), "not configured") {
			t.Errorf("%s nil pool err = %v", tl.Definition().Name, err)
		}
	}
}

func TestAvailableTargetsSortedAndNoControlTools(t *testing.T) {
	tk, _ := newTestToolkit(t, tasks.Options{}, &fakeTool{name: "zeta"}, &fakeTool{name: "alpha"})
	got := append([]string(nil), tk.availableTargets()...)
	if len(got) != 2 || !sort.StringsAreSorted(got) {
		t.Fatalf("availableTargets = %v", got)
	}
}
