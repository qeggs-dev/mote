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

func deniedApprover(ctx context.Context, req approval.Request) error {
	return &approval.DeniedError{Request: req}
}

func assertSandboxDenied(t *testing.T, err error, elevatedHint string) {
	t.Helper()
	if err == nil {
		t.Fatalf("ordinary outside access succeeded, want sandbox denied")
	}
	msg := err.Error()
	for _, want := range []string{"sandbox denied", "outside workspace", elevatedHint} {
		if !strings.Contains(msg, want) {
			t.Fatalf("sandbox denied error %q lacks %q", msg, want)
		}
	}
	if errors.Is(err, approval.ErrDenied) || errors.Is(err, approval.ErrUnavailable) {
		t.Fatalf("ordinary outside access produced an approval error (%v), want a direct sandbox denial", err)
	}
}

// TestOutsideOrdinaryToolsDeniedWithoutApproval is the core stage-15 rule:
// ordinary tools inside workspace mode never prompt for an outside target and
// never let it through; they return a direct sandbox denied error.
func TestOutsideOrdinaryToolsDeniedWithoutApproval(t *testing.T) {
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

	calls := 0
	ctx := approval.WithApprover(context.Background(), approveFunc(func(context.Context, approval.Request) error {
		calls++
		return nil
	}))
	cases := []struct {
		name string
		args map[string]any
		hint string
	}{
		{"read_file", map[string]any{"description": "Read the outside file", "path": "../outside.txt"}, "read_file_elevated"},
		{"list_dir", map[string]any{"description": "List the outside directory", "path": parent}, "list_dir_elevated"},
		{"write_file", map[string]any{"description": "Overwrite the outside file", "path": "../outside.txt", "content": "denied"}, "write_file_elevated"},
		{"edit_file", map[string]any{"description": "Edit the outside file", "path": "../outside.txt", "old_text": "old value", "new_text": "new value"}, "edit_file_elevated"},
	}
	for _, tc := range cases {
		_, err := callWithContext(ctx, tk, tc.name, tc.args)
		assertSandboxDenied(t, err, tc.hint)
	}

	// Absolute outside targets and relative traversals are both denied.
	if _, err := callWithContext(ctx, tk, "read_file", map[string]any{"description": "Read the absolute outside file", "path": outside}); err == nil {
		t.Fatal("absolute outside read succeeded")
	}
	if calls != 0 {
		t.Fatalf("ordinary outside tools called the approver %d times, want 0", calls)
	}
	if got := readRaw(t, outside); got != "old value" {
		t.Fatalf("denied ordinary writes modified outside file: %q", got)
	}
	if _, err := os.Stat(filepath.Join(parent, "created.txt")); !os.IsNotExist(err) {
		t.Fatalf("denied ordinary write created an outside file (stat err %v)", err)
	}
}

func TestElevatedOutsideReadRequiresApprovalAndSucceedsWhenApproved(t *testing.T) {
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
	args := map[string]any{"description": "Read the external release notes", "path": "../outside.txt"}

	// No approver: fail closed and never read the file.
	if out, err := callWithContext(context.Background(), tk, "read_file_elevated", args); !errors.Is(err, approval.ErrUnavailable) || out != "" {
		t.Fatalf("elevated read without approver = %q, %v; want ErrUnavailable", out, err)
	}

	var seen []approval.Request
	got, err := callWithContext(approving(t, &seen), tk, "read_file_elevated", args)
	if err != nil {
		t.Fatalf("approved elevated read: %v", err)
	}
	if got != "external data" {
		t.Fatalf("approved elevated read = %q", got)
	}
	if len(seen) != 1 {
		t.Fatalf("approval requests = %d, want 1", len(seen))
	}
	req := seen[0]
	wantTarget, _ := workspace.Resolve(root, outside)
	if req.Tool != "read_file_elevated" || req.Action != "elevated_read" || req.Description != "Read the external release notes" || !workspace.Same(req.Target, wantTarget) || !workspace.Same(req.Workspace, root) {
		t.Fatalf("elevated read approval request = %+v, want target %q", req, wantTarget)
	}
	if !strings.Contains(req.Reason, "Elevation requested") || !strings.Contains(req.Reason, "unsandboxed") || !strings.Contains(req.Reason, "outside the workspace") {
		t.Fatalf("elevated read reason = %q, want an explicit unsandboxed elevation explanation", req.Reason)
	}
}

func TestElevatedOutsideWriteAndEditDeniedThenApproved(t *testing.T) {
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

	// Denied elevated write: nothing changes and the error names description+target.
	ctxDenied := approval.WithApprover(context.Background(), approveFunc(deniedApprover))
	_, err := callWithContext(ctxDenied, tk, "write_file_elevated", map[string]any{"description": "Overwrite external config", "path": "../outside.txt", "content": "denied"})
	if !errors.Is(err, approval.ErrDenied) || !strings.Contains(err.Error(), "Overwrite external config") || !strings.Contains(err.Error(), "outside.txt") {
		t.Fatalf("denied elevated write err = %v", err)
	}
	if got := readRaw(t, outside); got != "old value" {
		t.Fatalf("denied elevated write modified outside file: %q", got)
	}

	var seen []approval.Request
	ctx := approving(t, &seen)
	if _, err := callWithContext(ctx, tk, "edit_file_elevated", map[string]any{"description": "Update external config", "path": "../outside.txt", "old_text": "old value", "new_text": "new value"}); err != nil {
		t.Fatalf("approved elevated edit: %v", err)
	}
	if got := readRaw(t, outside); got != "new value" {
		t.Fatalf("approved elevated edit content = %q", got)
	}
	if _, err := callWithContext(ctx, tk, "write_file_elevated", map[string]any{"description": "Create a new external file", "path": "../created.txt", "content": "hello"}); err != nil {
		t.Fatalf("approved elevated write: %v", err)
	}
	if got := readRaw(t, filepath.Join(parent, "created.txt")); got != "hello" {
		t.Fatalf("approved elevated new file = %q", got)
	}
	if len(seen) != 2 || seen[0].Action != "elevated_edit" || seen[1].Action != "elevated_write" || seen[0].Tool != "edit_file_elevated" || seen[1].Tool != "write_file_elevated" {
		t.Fatalf("elevated write/edit approval requests = %+v", seen)
	}
	if !workspace.Same(seen[1].Target, filepath.Join(parent, "created.txt")) {
		t.Fatalf("new elevated file approval target = %q", seen[1].Target)
	}
}

func TestElevatedOutsideListDirRequiresApproval(t *testing.T) {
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
	got, err := callWithContext(approving(t, &seen), tk, "list_dir_elevated", map[string]any{"description": "List external directory", "path": extDir})
	if err != nil || !strings.Contains(got, "note.txt") {
		t.Fatalf("approved elevated list_dir = %q, %v", got, err)
	}
	if len(seen) != 1 || seen[0].Tool != "list_dir_elevated" || seen[0].Action != "elevated_list" || !workspace.Same(seen[0].Target, extDir) {
		t.Fatalf("elevated list_dir approval = %+v", seen)
	}
}

func TestSymlinkEscapeDeniedForOrdinaryAndApprovedElevated(t *testing.T) {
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

	// Ordinary read through the symlink: direct denial, no approver call.
	var seen []approval.Request
	_, err := callWithContext(approving(t, &seen), tk, "read_file", map[string]any{"description": "Read the symlink target", "path": "link/secret.txt"})
	assertSandboxDenied(t, err, "read_file_elevated")
	if len(seen) != 0 {
		t.Fatalf("ordinary symlink escape asked for approval: %+v", seen)
	}
	if got := readRaw(t, secret); got != "secret" {
		t.Fatalf("symlink target changed: %q", got)
	}

	// Elevated without an approver still fails closed.
	if _, err := callWithContext(context.Background(), tk, "read_file_elevated", map[string]any{"path": "link/secret.txt"}); !errors.Is(err, approval.ErrUnavailable) {
		t.Fatalf("elevated no-approver symlink read err = %v, want ErrUnavailable", err)
	}

	got, err := callWithContext(approving(t, &seen), tk, "read_file_elevated", map[string]any{"description": "Read through the approved symlink with elevation", "path": "link/secret.txt"})
	if err != nil || got != "secret" {
		t.Fatalf("approved elevated symlink read = %q, %v", got, err)
	}
	if len(seen) != 1 {
		t.Fatalf("elevated symlink approval requests = %d, want 1", len(seen))
	}
	real, _ := filepath.EvalSymlinks(secret)
	if !workspace.Same(seen[0].Target, real) {
		t.Fatalf("elevated symlink approval target = %q, want resolved %q", seen[0].Target, real)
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

// TestElevatedInsideStillAsksInWorkspaceMode verifies that choosing the
// elevated route is itself the request for approval: even an in-workspace
// target goes through approval.Ask, and a rejection prevents execution.
func TestElevatedInsideStillAsksInWorkspaceMode(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	tk := New(root)

	if _, err := callWithContext(context.Background(), tk, "read_file_elevated", map[string]any{"description": "Read inside with elevation", "path": "a.txt"}); !errors.Is(err, approval.ErrUnavailable) {
		t.Fatalf("elevated inside without approver err = %v, want ErrUnavailable", err)
	}

	var seen []approval.Request
	got, err := callWithContext(approving(t, &seen), tk, "read_file_elevated", map[string]any{"description": "Read inside with elevation", "path": "a.txt"})
	if err != nil || got != "inside" {
		t.Fatalf("approved elevated inside read = %q, %v", got, err)
	}
	if len(seen) != 1 || seen[0].Tool != "read_file_elevated" || seen[0].Action != "elevated_read" {
		t.Fatalf("elevated inside approval = %+v", seen)
	}

	denied := approval.WithApprover(context.Background(), approveFunc(deniedApprover))
	if _, err := callWithContext(denied, tk, "read_file_elevated", map[string]any{"description": "Denied elevated inside read", "path": "a.txt"}); !errors.Is(err, approval.ErrDenied) {
		t.Fatalf("denied elevated inside read err = %v, want ErrDenied", err)
	}
}

func TestElevatedApprovalCancelReturnsContextError(t *testing.T) {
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
	_, err := callWithContext(ctx, tk, "read_file_elevated", map[string]any{"description": "Read elevated after cancel", "path": "../x.txt"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled elevated approval err = %v, want context.Canceled", err)
	}
}

func TestElevatedApprovedTargetChangedDuringApprovalIsRejected(t *testing.T) {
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
	if _, err := callWithContext(ctx, tk, "read_file_elevated", map[string]any{"description": "Read the approved link with elevation", "path": "link.txt"}); err == nil || !strings.Contains(err.Error(), "changed while awaiting approval") {
		t.Fatalf("changed-target elevated read err = %v", err)
	}
}

// callWithContext is the context-aware counterpart of the shared call helper.
func callWithContext(ctx context.Context, tk *Toolkit, name string, args map[string]any) (string, error) {
	for _, tl := range append(tk.Tools(), tk.ElevatedTools()...) {
		if tl.Definition().Name != name {
			continue
		}
		raw, _ := json.Marshal(args)
		return tl.Execute(ctx, raw)
	}
	return "", errors.New("unknown tool " + name)
}
