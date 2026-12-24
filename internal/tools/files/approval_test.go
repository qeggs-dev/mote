package files

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/approval"
	"github.com/qeggs-dev/mote/internal/workspace"
)

type approveFunc func(context.Context, approval.Request) error

func (f approveFunc) Ask(ctx context.Context, req approval.Request) error { return f(ctx, req) }

func approving(t *testing.T, seen *[]approval.Request) context.Context {
	t.Helper()
	return approval.WithApprover(context.Background(), approveFunc(func(_ context.Context, req approval.Request) error {
		*seen = append(*seen, req)
		return nil
	}))
}

func denyAll(context.Context, approval.Request) error {
	return errors.New("test: deny hook must not be called")
}

func TestOutsideReadRequiresApprovalAndSucceedsWhenApproved(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "outside.txt")
	if err := os.WriteFile(outside, []byte("external data"), 0o644); err != nil {
		t.Fatal(err)
	}
	tk := New(root)
	var seen []approval.Request
	ctx := approving(t, &seen)
	got, err := callWithContext(ctx, tk, "read_file", map[string]any{
		"description": "Read the external release notes",
		"path":        "../outside.txt",
	})
	if err != nil {
		t.Fatalf("approved read: %v", err)
	}
	if got != "external data" {
		t.Fatalf("approved read = %q", got)
	}
	if len(seen) != 1 {
		t.Fatalf("approval requests = %d, want 1", len(seen))
	}
	req := seen[0]
	wantTarget, _ := workspace.Resolve(root, outside)
	if req.Tool != "read_file" || req.Description != "Read the external release notes" || req.Action != "read" || req.Reason == "" || req.Workspace != root || !workspace.Same(req.Target, wantTarget) {
		t.Fatalf("approval request = %+v, want target %q", req, wantTarget)
	}
	if req.ID != "" {
		t.Fatalf("direct approver saw unprefixed id %q; gate assigns ids", req.ID)
	}
}

func TestOutsideWriteAndEditWaitForApproval(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "outside.txt")
	if err := os.WriteFile(outside, []byte("old value"), 0o644); err != nil {
		t.Fatal(err)
	}
	tk := New(root)

	// Denied: the operation must not run and the error names description+target.
	_, err := callWithContext(approval.WithApprover(context.Background(), approveFunc(func(_ context.Context, req approval.Request) error {
		return &approval.DeniedError{Request: req}
	})), tk, "write_file", map[string]any{"description": "Overwrite external config", "path": "../outside.txt", "content": "denied"})
	if !errors.Is(err, approval.ErrDenied) || !strings.Contains(err.Error(), "Overwrite external config") || !strings.Contains(err.Error(), "outside.txt") {
		t.Fatalf("denied write err = %v", err)
	}
	if got := readRaw(t, outside); got != "old value" {
		t.Fatalf("denied write modified outside file: %q", got)
	}

	var seen []approval.Request
	ctx := approving(t, &seen)
	if _, err := callWithContext(ctx, tk, "edit_file", map[string]any{"description": "Update external config", "path": "../outside.txt", "old_text": "old value", "new_text": "new value"}); err != nil {
		t.Fatalf("approved edit: %v", err)
	}
	if got := readRaw(t, outside); got != "new value" {
		t.Fatalf("approved edit content = %q", got)
	}
	if _, err := callWithContext(ctx, tk, "write_file", map[string]any{"description": "Create a new external file", "path": "../created.txt", "content": "hello"}); err != nil {
		t.Fatalf("approved write: %v", err)
	}
	if got := readRaw(t, filepath.Join(parent, "created.txt")); got != "hello" {
		t.Fatalf("approved new file = %q", got)
	}
	if len(seen) != 2 || seen[0].Action != "edit" || seen[1].Action != "write" {
		t.Fatalf("approval actions = %+v", seen)
	}
	if !workspace.Same(seen[1].Target, filepath.Join(parent, "created.txt")) {
		t.Fatalf("new file approval target = %q", seen[1].Target)
	}
}

func TestOutsideListDirAndAbsolutePathRequireApproval(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	extDir := filepath.Join(parent, "ext")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extDir, "note.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	tk := New(root)
	var seen []approval.Request
	ctx := approving(t, &seen)
	got, err := callWithContext(ctx, tk, "list_dir", map[string]any{"description": "List external directory", "path": extDir})
	if err != nil || !strings.Contains(got, "note.txt") {
		t.Fatalf("approved list_dir = %q, %v", got, err)
	}
	if len(seen) != 1 || seen[0].Action != "list" || !workspace.Same(seen[0].Target, extDir) {
		t.Fatalf("list_dir approval = %+v", seen)
	}
}

func TestSymlinkEscapeNeedsApproval(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideDir := filepath.Join(parent, "outside")
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(root, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	tk := New(root)

	// With no approver, the symlink escape still fails closed.
	if _, err := call(t, tk, "read_file", map[string]any{"path": "link/secret.txt"}); !errors.Is(err, approval.ErrUnavailable) {
		t.Fatalf("no-approver symlink read err = %v, want ErrUnavailable", err)
	}
	if got := readRaw(t, secret); got != "secret" {
		t.Fatalf("symlink target changed: %q", got)
	}

	var seen []approval.Request
	ctx := approving(t, &seen)
	if got, err := callWithContext(ctx, tk, "read_file", map[string]any{"description": "Read through the approved symlink", "path": "link/secret.txt"}); err != nil || got != "secret" {
		t.Fatalf("approved symlink read = %q, %v", got, err)
	}
	if len(seen) != 1 {
		t.Fatalf("symlink approval requests = %d, want 1", len(seen))
	}
	real, _ := filepath.EvalSymlinks(secret)
	if !workspace.Same(seen[0].Target, real) {
		t.Fatalf("symlink approval target = %q, want resolved %q", seen[0].Target, real)
	}
}

func TestInsidePathsDoNotAskForApproval(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	tk := New(root)
	ctx := approval.WithApprover(context.Background(), approveFunc(denyAll))
	if got, err := callWithContext(ctx, tk, "read_file", map[string]any{"description": "Read file inside the workspace", "path": "a.txt"}); err != nil || got != "inside" {
		t.Fatalf("inside read = %q, %v", got, err)
	}
	if got, err := callWithContext(ctx, tk, "write_file", map[string]any{"description": "Write inside the workspace", "path": "b.txt", "content": "inside"}); err != nil || !strings.Contains(got, "Wrote") {
		t.Fatalf("inside write = %q, %v", got, err)
	}
	if got, err := callWithContext(ctx, tk, "list_dir", map[string]any{"description": "List the workspace", "path": "."}); err != nil || !strings.Contains(got, "a.txt") {
		t.Fatalf("inside list = %q, %v", got, err)
	}
}

func TestOutsideApprovalCancelReturnsContextError(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "x.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	tk := New(root)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx = approval.WithApprover(ctx, approveFunc(func(ctx context.Context, _ approval.Request) error {
		cancel()
		<-ctx.Done()
		return ctx.Err()
	}))
	_, err := callWithContext(ctx, tk, "read_file", map[string]any{"description": "Read after cancel", "path": "../x.txt"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled approval err = %v, want context.Canceled", err)
	}
}

func TestApprovedTargetChangedDuringApprovalIsRejected(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(parent, "first.txt")
	second := filepath.Join(parent, "second.txt")
	for _, f := range []string{first, second} {
		if err := os.WriteFile(f, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(first, filepath.Join(root, "link.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	tk := New(root)
	ctx := approval.WithApprover(context.Background(), approveFunc(func(_ context.Context, req approval.Request) error {
		// Simulate a swap while the user is deciding: the symlink now points at
		// a different external target than the one shown in the approval card.
		_ = os.Remove(filepath.Join(root, "link.txt"))
		return os.Symlink(second, filepath.Join(root, "link.txt"))
	}))
	if _, err := callWithContext(ctx, tk, "read_file", map[string]any{"description": "Read the approved link", "path": "link.txt"}); err == nil || !strings.Contains(err.Error(), "changed while awaiting approval") {
		t.Fatalf("changed-target read err = %v", err)
	}
}

// callWithContext is the context-aware counterpart of the shared call helper.
func callWithContext(ctx context.Context, tk *Toolkit, name string, args map[string]any) (string, error) {
	for _, tl := range tk.Tools() {
		if tl.Definition().Name != name {
			continue
		}
		raw, _ := json.Marshal(args)
		return tl.Execute(ctx, raw)
	}
	return "", errors.New("unknown tool " + name)
}
