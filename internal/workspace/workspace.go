// Package workspace defines mote's workspace boundary: path canonicalization,
// containment checks and symlink-aware target resolution.
//
// The workspace is the Host's working directory. Operations whose resolved
// target is inside it are pre-authorized. Resolution follows symlinks on the
// longest existing prefix, so a symlink inside the workspace that points out
// is detected as an outside target. Containment compares cleaned absolute
// paths case-insensitively on Windows after filepath.Rel; string prefixes alone
// are never trusted (a sibling "root-evil" directory is outside "root").
package workspace

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Canonical returns the absolute, symlink-resolved path of an existing
// directory.
func Canonical(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", errors.New("workspace path is required")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("workspace %q: %w", dir, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("workspace %q is not accessible: %w", dir, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("workspace %q is not accessible: %w", dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("workspace %q is not a directory", dir)
	}
	return resolved, nil
}

// Within reports whether p is root itself or lies beneath root. Both paths
// should be absolute and cleaned. On Windows comparison is case-insensitive.
func Within(root, p string) bool {
	if root == "" || p == "" {
		return false
	}
	r := filepath.Clean(root)
	q := filepath.Clean(p)
	if runtime.GOOS == "windows" {
		r = strings.ToLower(r)
		q = strings.ToLower(q)
	}
	rel, err := filepath.Rel(r, q)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Same reports whether a and b name the same cleaned path (case-insensitive on
// Windows).
func Same(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	x, y := filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(x, y)
	}
	return x == y
}

// Candidate turns a model-supplied path into an absolute candidate without
// resolving symlinks. Relative paths are joined to base. Absolute paths are
// accepted as-is; on Windows drive-relative ("C:foo") and root-relative
// ("\foo", "/foo") forms are resolved against the current drive of base.
func Candidate(base, input string) (string, error) {
	if strings.IndexByte(input, 0) >= 0 {
		return "", errors.New("path contains a NUL byte")
	}
	if strings.TrimSpace(input) == "" {
		return "", errors.New("path is required")
	}
	if filepath.IsAbs(input) {
		return filepath.Clean(input), nil
	}
	if runtime.GOOS == "windows" {
		if vol := filepath.VolumeName(input); vol != "" {
			// Drive-relative form ("C:foo"): use the process's per-drive cwd.
			abs, err := filepath.Abs(input)
			if err != nil {
				return "", fmt.Errorf("resolve path %q: %w", input, err)
			}
			return filepath.Clean(abs), nil
		}
		if strings.HasPrefix(input, "\\") || strings.HasPrefix(input, "/") {
			vol := filepath.VolumeName(base)
			return filepath.Clean(vol + string(filepath.Separator) + strings.TrimLeft(input, "\\/")), nil
		}
	}
	return filepath.Clean(filepath.Join(base, input)), nil
}

// Resolve resolves input relative to root (or as an absolute path) and follows
// symlinks on its longest existing prefix. The returned path can lie outside
// root: ordinary tools deny it, while elevated tools ask for approval. Missing
// trailing components are appended lexically to the resolved existing parent.
func Resolve(root, input string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("workspace %q: %w", root, err)
	}
	candidate, err := Candidate(absRoot, input)
	if err != nil {
		return "", err
	}
	return resolveExistingPrefix(candidate)
}

func resolveExistingPrefix(candidate string) (string, error) {
	cur := filepath.Clean(candidate)
	var tail []string
	for {
		_, err := os.Lstat(cur)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
	}
	resolved, err := filepath.EvalSymlinks(cur)
	if err != nil {
		return "", err
	}
	parts := append([]string{resolved}, tail...)
	return filepath.Join(parts...), nil
}
