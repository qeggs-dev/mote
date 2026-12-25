// Package workspace defines mote's workspace boundary: path canonicalization,
// containment checks, symlink-aware target resolution, and (stages 29-37) the OS
// boundary abstraction (Windows WRITE_RESTRICTED token, Linux Landlock) wired into the
// files/search/shell tools.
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

// InOSHelper reports whether the current process is a files/search helper
// re-exec started by OSBoundary.ExecuteTool. In that process the Windows
// WRITE_RESTRICTED token cannot list ancestor directories outside the
// workspace, so path canonicalization must not call filepath.EvalSymlinks on
// an absolute path (it uses FindFirstFile on every ancestor just to normalize
// case). The helper's root comes from the Host already canonical.
func InOSHelper() bool { return os.Getenv(osHelperEnv) != "" }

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
	if runtime.GOOS == "windows" && InOSHelper() {
		return resolveHelperCandidate(absRoot, candidate)
	}
	return resolveExistingPrefix(candidate)
}

// resolveHelperCandidate is the Windows helper variant of
// resolveExistingPrefix. It resolves symlinks by walking components from the
// trusted, Host-canonicalized root using os.Lstat/os.Readlink only. It never
// calls filepath.EvalSymlinks, whose Windows toNorm step calls FindFirstFile
// on every ancestor (including D: and temp roots) and needs list-directory
// permission the restricted token deliberately does not have outside the
// workspace. A symlink whose target leaves root returns that outside target so
// the caller's Within check denies it; chains that stay inside root restart at
// root and preserve the usual symlink-escape semantics.
func resolveHelperCandidate(root, candidate string) (string, error) {
	root = filepath.Clean(root)
	candidate = filepath.Clean(candidate)
	if !Within(root, candidate) {
		return candidate, nil
	}
	rel, ok := helperRel(root, candidate)
	if !ok || rel == "." {
		return root, nil
	}
	pending := splitHelperComponents(rel)
	resolved := root
	links := 0
	for len(pending) > 0 {
		c := pending[0]
		pending = pending[1:]
		if c == "" || c == "." {
			continue
		}
		if c == ".." {
			resolved = filepath.Dir(resolved)
			continue
		}
		next := filepath.Join(resolved, c)
		info, err := os.Lstat(next)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				for _, tail := range pending {
					next = filepath.Join(next, tail)
				}
				return filepath.Clean(next), nil
			}
			return "", err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			resolved = next
			continue
		}
		links++
		if links > 255 {
			return "", fmt.Errorf("too many symbolic links resolving %q", candidate)
		}
		target, err := os.Readlink(next)
		if err != nil {
			return "", err
		}
		// os.Readlink may return the NT extended prefix for junctions.
		if strings.HasPrefix(target, `\\?\UNC\`) {
			target = `\\` + target[len(`\\?\UNC\`):]
		} else if strings.HasPrefix(target, `\\?\`) || strings.HasPrefix(target, `\??\`) {
			target = target[4:]
		}
		var targetPath string
		if filepath.IsAbs(target) {
			targetPath = filepath.Clean(target)
		} else {
			targetPath = filepath.Clean(filepath.Join(resolved, target))
		}
		if !Within(root, targetPath) {
			for _, tail := range pending {
				targetPath = filepath.Join(targetPath, tail)
			}
			return filepath.Clean(targetPath), nil
		}
		relTarget, ok := helperRel(root, targetPath)
		if !ok {
			return candidate, nil
		}
		resolved = root
		pending = append(splitHelperComponents(relTarget), pending...)
	}
	return filepath.Clean(resolved), nil
}

func splitHelperComponents(rel string) []string {
	return strings.FieldsFunc(rel, func(r rune) bool { return r == '\\' || r == '/' })
}

func helperRel(root, p string) (string, bool) {
	root = filepath.Clean(root)
	p = filepath.Clean(p)
	if Same(root, p) {
		return ".", true
	}
	if !Within(root, p) {
		return "", false
	}
	prefix := root
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	if len(p) > len(prefix) && strings.EqualFold(p[:len(prefix)], prefix) {
		return p[len(prefix):], true
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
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
