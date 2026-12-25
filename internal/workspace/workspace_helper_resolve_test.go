package workspace

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestResolveHelperCandidatePreservesSymlinkBoundary exercises the Windows
// helper resolver (no ancestor FindFirstFile). It runs on every OS because the
// path/symlink logic is shared; only Resolve enables it on Windows helpers.
func TestResolveHelperCandidatePreservesSymlinkBoundary(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "inside.txt"), []byte("inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "deep.txt"), []byte("deep"), 0o644); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("inside.txt", filepath.Join(root, "alias.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink("sub", filepath.Join(root, "linkdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "escape.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escapedir")); err != nil {
		t.Fatal(err)
	}

	cand := func(input string) string {
		c, err := Candidate(root, input)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	check := func(name, input, want string, wantInside bool) {
		t.Helper()
		got, err := resolveHelperCandidate(root, cand(input))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if runtime.GOOS == "windows" {
			if !Same(got, want) {
				t.Fatalf("%s: got %q want %q", name, got, want)
			}
		} else if got != want {
			t.Fatalf("%s: got %q want %q", name, got, want)
		}
		if Within(root, got) != wantInside {
			t.Fatalf("%s: Within(%q)=%v want %v (got %q)", name, root, Within(root, got), wantInside, got)
		}
	}
	check("plain", "inside.txt", filepath.Join(root, "inside.txt"), true)
	check("absolute-inside", filepath.Join(root, "sub", "deep.txt"), filepath.Join(root, "sub", "deep.txt"), true)
	check("missing-tail", filepath.Join("newdir", "deeper", "new.txt"), filepath.Join(root, "newdir", "deeper", "new.txt"), true)
	check("symlink-file-inside", "alias.txt", filepath.Join(root, "inside.txt"), true)
	check("symlink-dir-inside", filepath.Join("linkdir", "deep.txt"), filepath.Join(root, "sub", "deep.txt"), true)
	check("symlink-file-escape", "escape.txt", secret, false)
	check("symlink-dir-escape", filepath.Join("escapedir", "secret.txt"), secret, false)
	if got, err := resolveHelperCandidate(root, cand(filepath.Join("..", filepath.Base(outside), "secret.txt"))); err != nil || Within(root, got) {
		t.Fatalf("lexical outside: got=%q err=%v", got, err)
	}
	if got, err := resolveHelperCandidate(root, filepath.Join(root, "sub", "..", "inside.txt")); err != nil || !Same(got, filepath.Join(root, "inside.txt")) {
		t.Fatalf("cleaned dotdot: got=%q err=%v", got, err)
	}
}
