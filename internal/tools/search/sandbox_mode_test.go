package search

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/workspace"
)

func searchCall(t *testing.T, tk *Toolkit, name string, args map[string]any) (string, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range append(tk.Tools(), tk.ElevatedTools()...) {
		if tl.Definition().Name == name {
			return tl.Execute(context.Background(), raw)
		}
	}
	t.Fatalf("unknown search tool %q", name)
	return "", nil
}

func TestSearchNoSandboxAllowsAnyStartAndPendingFailsClosed(t *testing.T) {
	base := t.TempDir()
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "outside.txt"), []byte("needle outside-data\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tk := NewWithAccess(workspace.Static(workspace.Access{Mode: workspace.ModeNone, Root: base}))
	globOut, err := searchCall(t, tk, "glob", map[string]any{"description": "Find files outside the sandbox", "pattern": "*.txt", "path": other})
	if err != nil || !strings.Contains(globOut, "outside.txt") {
		t.Fatalf("no-sandbox glob = %q, %v", globOut, err)
	}
	grepOut, err := searchCall(t, tk, "grep", map[string]any{"description": "Search contents outside the sandbox", "pattern": "outside-data", "path": other})
	if err != nil || !strings.Contains(grepOut, "outside-data") {
		t.Fatalf("no-sandbox grep = %q, %v", grepOut, err)
	}
	pending := NewWithAccess(workspace.Static(workspace.Access{Mode: workspace.ModePending, Root: base}))
	if _, err := searchCall(t, pending, "glob", map[string]any{"description": "Glob while consent is pending", "pattern": "*"}); err == nil || !strings.Contains(err.Error(), "pending") {
		t.Fatalf("pending glob err = %v, want consent-pending refusal", err)
	}
	if _, err := searchCall(t, pending, "glob_elevated", map[string]any{"description": "Elevated glob while consent is pending", "pattern": "*"}); err == nil || !strings.Contains(err.Error(), "pending") {
		t.Fatalf("pending elevated glob err = %v, want consent-pending refusal", err)
	}
	if _, err := searchCall(t, pending, "grep_elevated", map[string]any{"description": "Elevated grep while consent is pending", "pattern": "x"}); err == nil || !strings.Contains(err.Error(), "pending") {
		t.Fatalf("pending elevated grep err = %v, want consent-pending refusal", err)
	}
}

func TestSearchNoSandboxElevatedToolsRunWithoutApproval(t *testing.T) {
	base := t.TempDir()
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "outside.txt"), []byte("needle elevated-data\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tk := NewWithAccess(workspace.Static(workspace.Access{Mode: workspace.ModeNone, Root: base}))
	// No approver is bound: in no-sandbox mode elevated search must not ask.
	globOut, err := searchCall(t, tk, "glob_elevated", map[string]any{"description": "Find files outside with elevated glob", "pattern": "*.txt", "path": other})
	if err != nil || !strings.Contains(globOut, "outside.txt") {
		t.Fatalf("no-sandbox glob_elevated = %q, %v", globOut, err)
	}
	grepOut, err := searchCall(t, tk, "grep_elevated", map[string]any{"description": "Search contents outside with elevated grep", "pattern": "elevated-data", "path": other})
	if err != nil || !strings.Contains(grepOut, "elevated-data") {
		t.Fatalf("no-sandbox grep_elevated = %q, %v", grepOut, err)
	}
}
