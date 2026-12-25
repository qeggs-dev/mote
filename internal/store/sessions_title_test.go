package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
)

func openTitleTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "titles.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestUpdateSessionTitleUpdatesTimestampAndOrder(t *testing.T) {
	ctx := context.Background()
	s := openTitleTestStore(t)
	first, err := s.CreateSession(ctx, "First title")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	second, err := s.CreateSession(ctx, "Second title")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if err := s.UpdateSessionTitle(ctx, first.ID, "  Chosen title  "); err != nil {
		t.Fatalf("UpdateSessionTitle: %v", err)
	}
	got, err := s.GetSession(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Chosen title" {
		t.Fatalf("title = %q, want trimmed Chosen title", got.Title)
	}
	if got.CreatedAt != first.CreatedAt {
		t.Fatalf("created_at changed: %q -> %q", first.CreatedAt, got.CreatedAt)
	}
	if got.UpdatedAt == first.UpdatedAt {
		t.Fatal("UpdateSessionTitle did not refresh updated_at")
	}
	parsed, err := time.Parse(time.RFC3339Nano, got.UpdatedAt)
	if err != nil || parsed.Location() != time.UTC {
		t.Fatalf("updated_at %q is not UTC RFC3339Nano: %v", got.UpdatedAt, err)
	}
	other, err := s.GetSession(ctx, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if other.Title != "Second title" || other.UpdatedAt != second.UpdatedAt {
		t.Fatalf("other session changed: %+v", other)
	}
	list, err := s.ListSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != first.ID || list[1].ID != second.ID {
		t.Fatalf("ListSessions order after title update = %+v, want updated first", list)
	}
}

func TestUpdateSessionTitleValidatesInput(t *testing.T) {
	ctx := context.Background()
	s := openTitleTestStore(t)
	sess, err := s.CreateSession(ctx, "Original")
	if err != nil {
		t.Fatal(err)
	}
	bad := []string{"", "   ", "\n", "trailing newline\n", "\nleading newline", "line one\nline two", "tab\tseparated", "null\x00byte", strings.Repeat("x", MaxSessionTitleRunes+1)}
	for _, title := range bad {
		if err := s.UpdateSessionTitle(ctx, sess.ID, title); failure.CodeOf(err) != failure.BadRequest {
			t.Errorf("UpdateSessionTitle(%q) err = %v, want BadRequest", title, err)
		}
	}
	if err := s.RenameSession(ctx, sess.ID, "bad\ntitle"); failure.CodeOf(err) != failure.BadRequest {
		t.Errorf("RenameSession invalid title err = %v, want BadRequest", err)
	}
	got, err := s.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Original" || got.UpdatedAt != sess.UpdatedAt {
		t.Fatalf("invalid title changed session: %+v", got)
	}
	// Exactly MaxSessionTitleRunes Unicode code points is accepted.
	maxTitle := strings.Repeat("界", MaxSessionTitleRunes)
	if err := s.UpdateSessionTitle(ctx, sess.ID, maxTitle); err != nil {
		t.Fatalf("max-length title rejected: %v", err)
	}
	got, err = s.GetSession(ctx, sess.ID)
	if err != nil || got.Title != maxTitle {
		t.Fatalf("max-length title = %q, %v", got.Title, err)
	}
}

func TestUpdateSessionTitleMissingReturnsNotFound(t *testing.T) {
	s := openTitleTestStore(t)
	if err := s.UpdateSessionTitle(context.Background(), "ses_missing", "Valid title"); failure.CodeOf(err) != failure.NotFound {
		t.Fatalf("UpdateSessionTitle missing err = %v, want NotFound", err)
	}
}
