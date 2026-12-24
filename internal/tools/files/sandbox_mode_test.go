package files

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/approval"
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

func TestPendingAccessFailsClosedAndWorkspaceModeDeniesOutside(t *testing.T) {
	root := t.TempDir()
	pending := NewWithAccess(workspace.Static(workspace.Access{Mode: workspace.ModePending, Root: root}))
	if _, err := modeCall(t, pending, "list_dir", map[string]any{"description": "List while consent is pending", "path": "."}); err == nil || !strings.Contains(err.Error(), "pending") {
		t.Fatalf("pending list_dir err = %v, want consent-pending refusal", err)
	}
	if _, err := modeCall(t, pending, "read_file_elevated", map[string]any{"description": "Elevated read while consent is pending", "path": "."}); err == nil || !strings.Contains(err.Error(), "pending") {
		t.Fatalf("pending elevated read err = %v, want consent-pending refusal", err)
	}
	workspaceTK := NewWithAccess(workspace.Static(workspace.Access{Mode: workspace.ModeWorkspace, Root: root}))
	other := t.TempDir()
	_, err := modeCall(t, workspaceTK, "list_dir", map[string]any{"description": "List outside in workspace mode", "path": other})
	assertSandboxDenied(t, err, "list_dir_elevated")
}

func TestNoSandboxElevatedFileToolsRunWithoutApproval(t *testing.T) {
	base := t.TempDir()
	other := t.TempDir()
	outside := filepath.Join(other, "outside.txt")
	if err := os.WriteFile(outside, []byte("ELEVATED-NO-SANDBOX"), 0o644); err != nil {
		t.Fatal(err)
	}
	tk := NewWithAccess(workspace.Static(workspace.Access{Mode: workspace.ModeNone, Root: base}))
	// denyAll would fail the test if any elevated call tried to ask for approval.
	ctx := approval.WithApprover(context.Background(), approveFunc(denyAll))
	callName := func(name string, args map[string]any) (string, error) {
		raw, _ := json.Marshal(args)
		for _, tl := range tk.ElevatedTools() {
			if tl.Definition().Name == name {
				return tl.Execute(ctx, raw)
			}
		}
		t.Fatalf("unknown elevated tool %q", name)
		return "", nil
	}
	if out, err := callName("read_file_elevated", map[string]any{"description": "Read outside with no sandbox", "path": outside}); err != nil || out != "ELEVATED-NO-SANDBOX" {
		t.Fatalf("none-mode read_file_elevated = %q, %v", out, err)
	}
	if out, err := callName("list_dir_elevated", map[string]any{"description": "List outside with no sandbox", "path": other}); err != nil || !strings.Contains(out, "outside.txt") {
		t.Fatalf("none-mode list_dir_elevated = %q, %v", out, err)
	}
	created := filepath.Join(other, "new", "created.txt")
	if _, err := callName("write_file_elevated", map[string]any{"description": "Write outside with no sandbox", "path": created, "content": "written"}); err != nil {
		t.Fatalf("none-mode write_file_elevated: %v", err)
	}
	if _, err := callName("edit_file_elevated", map[string]any{"description": "Edit outside with no sandbox", "path": created, "old_text": "written", "new_text": "edited"}); err != nil {
		t.Fatalf("none-mode edit_file_elevated: %v", err)
	}
	if data, err := os.ReadFile(created); err != nil || string(data) != "edited" {
		t.Fatalf("none-mode elevated write/edit content = %q, %v", data, err)
	}
}
