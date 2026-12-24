package workspace

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCanonical(t *testing.T) {
	dir := t.TempDir()
	got, err := Canonical(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("Canonical = %q, want absolute", got)
	}
	if _, err := Canonical(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("Canonical accepted a missing directory")
	}
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Canonical(file); err == nil {
		t.Fatal("Canonical accepted a regular file")
	}
	if _, err := Canonical("   "); err == nil {
		t.Fatal("Canonical accepted a blank path")
	}
}

func TestWithinAvoidsPrefixAndTraversalTricks(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "work", "root")
	cases := []struct {
		p    string
		want bool
	}{
		{root, true},
		{filepath.Join(root, "a", "b"), true},
		{filepath.Join(root, "..", "root-evil"), false},
		{filepath.Join(root, "..", "other"), false},
		{filepath.Join(root, "..", "root2", "x"), false},
		{root + "-evil" + string(filepath.Separator) + "x", false},
	}
	for _, tc := range cases {
		if got := Within(root, tc.p); got != tc.want {
			t.Errorf("Within(%q, %q) = %v, want %v", root, tc.p, got, tc.want)
		}
	}
	if Within("", root) || Within(root, "") {
		t.Error("empty path reported within")
	}
	if runtime.GOOS == "windows" {
		if !Within("C:\\Work\\Root", "c:\\work\\root\\sub\\file.txt") {
			t.Error("Windows comparison should be case-insensitive")
		}
		if Within("C:\\Work\\Root", "c:\\work\\root-evil\\file.txt") {
			t.Error("Windows prefix sibling reported within")
		}
	}
}

func TestResolveFollowsSymlinksAndMissingTail(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "inside.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Resolve(root, "sub/../inside.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !Same(got, filepath.Join(root, "inside.txt")) {
		t.Fatalf("Resolve relative = %q", got)
	}
	got, err = Resolve(root, filepath.Join(root, "new-dir", "new.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !Within(root, got) || !strings.HasSuffix(got, filepath.Join("new-dir", "new.txt")) {
		t.Fatalf("Resolve missing tail = %q", got)
	}
	got, err = Resolve(root, filepath.Join("..", "outside.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if Within(root, got) {
		t.Fatalf("Resolve ../outside = %q, want outside root", got)
	}

	outsideDir := filepath.Join(parent, "outside")
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(root, "linkdir")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	got, err = Resolve(root, filepath.Join("linkdir", "new.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if Within(root, got) {
		t.Fatalf("Resolve symlink dir escape = %q, want outside root", got)
	}
	if err := os.Symlink(filepath.Join(root, "inside.txt"), filepath.Join(root, "alias.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	got, err = Resolve(root, "alias.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !Same(got, filepath.Join(root, "inside.txt")) {
		t.Fatalf("Resolve internal symlink = %q", got)
	}
}

func TestCandidateRejectsNULAndEmpty(t *testing.T) {
	if _, err := Candidate(t.TempDir(), ""); err == nil {
		t.Error("empty path accepted")
	}
	if _, err := Candidate(t.TempDir(), "a"+string([]byte{0})+"b"); err == nil {
		t.Error("NUL path accepted")
	}
}
