package files

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/workspace"
)

func modeCall(t *testing.T, tk *Toolkit, name string, args map[string]any) (string, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return rawToolCall(t, tk, name, string(raw))
}

func TestNoSandboxAccessAllowsOutsideWithoutApproval(t *testing.T) {
	base := t.TempDir()
	other := t.TempDir()
	outside := filepath.Join(other, "outside.txt")
	if err := os.WriteFile(outside, []byte("OUTSIDE-NO-SANDBOX"), 0o644); err != nil {
		t.Fatal(err)
	}
	tk := NewWithAccess(workspace.Static(workspace.Access{Mode: workspace.ModeNone, Root: base}))
	out, err := modeCall(t, tk, "read_file", map[string]any{"description": "Read an outside file without a sandbox", "path": outside})
	if err != nil || out != "OUTSIDE-NO-SANDBOX" {
		t.Fatalf("no-sandbox read_file = %q, %v", out, err)
	}
	list, err := modeCall(t, tk, "list_dir", map[string]any{"description": "List the outside directory", "path": other})
	if err != nil || !strings.Contains(list, "outside.txt") {
		t.Fatalf("no-sandbox list_dir = %q, %v", list, err)
	}
	created := filepath.Join(other, "new", "created.txt")
	if _, err := modeCall(t, tk, "write_file", map[string]any{"description": "Write outside without a sandbox", "path": created, "content": "written"}); err != nil {
		t.Fatalf("no-sandbox write_file: %v", err)
	}
	if data, err := os.ReadFile(created); err != nil || string(data) != "written" {
		t.Fatalf("no-sandbox write content = %q, %v", data, err)
	}
	if _, err := modeCall(t, tk, "edit_file", map[string]any{"description": "Edit outside without a sandbox", "path": created, "old_text": "written", "new_text": "edited"}); err != nil {
		t.Fatalf("no-sandbox edit_file: %v", err)
	}
	if data, _ := os.ReadFile(created); string(data) != "edited" {
		t.Fatalf("no-sandbox edit content = %q", data)
	}
	// Relative traversal out of the base dir is allowed too.
	rel := filepath.Join("..", filepath.Base(other), "outside.txt")
	if out, err := modeCall(t, tk, "read_file", map[string]any{"description": "Read outside via relative traversal", "path": rel}); err != nil || out != "OUTSIDE-NO-SANDBOX" {
		t.Fatalf("no-sandbox relative read = %q, %v", out, err)
	}
}

func TestPendingAccessFailsClosedAndWorkspaceModeStillAsks(t *testing.T) {
	root := t.TempDir()
	pending := NewWithAccess(workspace.Static(workspace.Access{Mode: workspace.ModePending, Root: root}))
	if _, err := modeCall(t, pending, "list_dir", map[string]any{"description": "List while consent is pending", "path": "."}); err == nil || !strings.Contains(err.Error(), "pending") {
		t.Fatalf("pending list_dir err = %v, want consent-pending refusal", err)
	}
	workspaceTK := NewWithAccess(workspace.Static(workspace.Access{Mode: workspace.ModeWorkspace, Root: root}))
	other := t.TempDir()
	if _, err := modeCall(t, workspaceTK, "list_dir", map[string]any{"description": "List outside in workspace mode", "path": other}); err == nil || !strings.Contains(err.Error(), "no approver") && !strings.Contains(err.Error(), "approval") {
		t.Fatalf("workspace-mode outside list err = %v, want approval-unavailable", err)
	}
}
