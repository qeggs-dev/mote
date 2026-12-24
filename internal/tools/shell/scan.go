package shell

import (
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"

	"github.com/qeggs-dev/mote/internal/workspace"
)

// This file implements the static, path-level "obvious external access"
// detector for the shell tool. It is a heuristic, not a security sandbox: the
// shell can construct paths at runtime (variables, command substitution,
// programs, encoded strings, ...) and this scanner cannot follow those. The
// documented contract is to catch common explicit forms before execution and
// ask the user; it must not be relied on to contain a hostile model.

type shellToken struct {
	text string
	op   bool
}

func isOpByte(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', ';', '&', '|', '<', '>', '(', ')':
		return true
	}
	return false
}

// lexCommand splits a command line into words and operator tokens. Quote
// delimiters are removed; quoted whitespace stays inside one token. On POSIX
// shells backslash escapes the next byte; on cmd.exe backslash is a path
// separator, so it is kept literally.
func lexCommand(s string, windows bool) []shellToken {
	var toks []shellToken
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			toks = append(toks, shellToken{text: b.String()})
			b.Reset()
		}
	}
	inSingle, inDouble := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inSingle {
			if c == '\'' {
				inSingle = false
			} else {
				b.WriteByte(c)
			}
			continue
		}
		if inDouble {
			if c == '"' {
				inDouble = false
				continue
			}
			if !windows && c == '\\' && i+1 < len(s) {
				switch s[i+1] {
				case '"', '\\', '$', '`':
					i++
					b.WriteByte(s[i])
					continue
				}
			}
			b.WriteByte(c)
			continue
		}
		switch {
		case c == '\'':
			inSingle = true
		case c == '"':
			inDouble = true
		case c == '\\' && !windows:
			if i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			}
		case c == '`' && !windows:
			flush()
			toks = append(toks, shellToken{text: "`", op: true})
		case isOpByte(c):
			flush()
			if c == ' ' || c == '\t' || c == '\r' {
				continue
			}
			// Collapse the two-character control operators so they are
			// recognized below; redirection forms are kept distinct.
			if (c == '&' || c == '|' || c == '>') && i+1 < len(s) && s[i+1] == c {
				i++
				toks = append(toks, shellToken{text: string([]byte{c, c}), op: true})
			} else if c == '>' && i+1 < len(s) && s[i+1] == '&' {
				i++
				toks = append(toks, shellToken{text: ">&", op: true})
			} else if c == '<' && i+1 < len(s) && s[i+1] == '<' {
				i++
				toks = append(toks, shellToken{text: "<<", op: true})
			} else {
				toks = append(toks, shellToken{text: string([]byte{c}), op: true})
			}
		default:
			b.WriteByte(c)
		}
	}
	flush()
	return toks
}

func isControlOp(op string) bool {
	switch op {
	case ";", "&&", "||", "|", "&", "\n", "`":
		return true
	}
	return false
}

var (
	urlSchemeRe   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)
	winVarRe      = regexp.MustCompile(`%[A-Za-z_][A-Za-z0-9_()]*%`)
	winDelayedRe  = regexp.MustCompile(`![A-Za-z_][A-Za-z0-9_]*!`)
	posixVarRe    = regexp.MustCompile(`\$(?:[A-Za-z_]|\{|\()`)
	windowsSwitch = regexp.MustCompile(`^/[A-Za-z?][A-Za-z0-9?]*$`)
)

func hasEnvRef(word string, windows bool) bool {
	if winVarRe.MatchString(word) || winDelayedRe.MatchString(word) || posixVarRe.MatchString(word) {
		return true
	}
	return windows && strings.Contains(word, "$env:")
}

func hasTildeRef(word string) bool {
	if strings.HasPrefix(word, "~") {
		return true
	}
	if i := strings.IndexByte(word, '='); i >= 0 && strings.HasPrefix(word[i+1:], "~") {
		return true
	}
	return false
}

// isSafeDevice reports redirection targets that never name an outside file.
func isSafeDevice(word string, windows bool) bool {
	switch word {
	case "/dev/null", "/dev/stdout", "/dev/stderr", "/dev/zero":
		return !windows
	}
	return windows && strings.EqualFold(word, "nul")
}

func isWindowsSwitch(word string) bool {
	return windowsSwitch.MatchString(word)
}

// scanWord checks one shell word for obvious external path references. It
// returns the resolved absolute path when the word points inside the
// workspace (used to track "cd"), plus a list of human-readable findings.
func scanWord(root, vcwd, word string, windows bool) (string, []string) {
	if word == "" || isSafeDevice(word, windows) || urlSchemeRe.MatchString(word) {
		return "", nil
	}
	if hasEnvRef(word, windows) {
		return "", []string{fmt.Sprintf("references an environment variable that may expand outside the workspace: %s", word)}
	}
	if hasTildeRef(word) {
		return "", []string{fmt.Sprintf("references the home directory (~): %s", word)}
	}
	// Flags that embed an absolute path (-I/usr/include, -o/tmp/out): inspect
	// the suffix that starts at the first path separator.
	if strings.HasPrefix(word, "-") && strings.Contains(word, "=") {
		if _, rhs, ok := strings.Cut(word, "="); ok && rhs != "" && rhs != word {
			if _, fs := scanWord(root, vcwd, rhs, windows); len(fs) > 0 {
				return "", fs
			}
		}
	}
	if !windows && strings.HasPrefix(word, "-") && len(word) > 1 {
		if idx := strings.IndexAny(word[1:], "/"); idx >= 0 {
			suffix := word[1+idx:]
			if _, fs := scanWord(root, vcwd, suffix, windows); len(fs) > 0 {
				return "", fs
			}
		}
	}
	if strings.Contains(word, "=") {
		// VAR=value or --flag=value: also evaluate the value part as a path.
		if _, rhs, ok := strings.Cut(word, "="); ok && rhs != "" && rhs != word {
			if _, fs := scanWord(root, vcwd, rhs, windows); len(fs) > 0 {
				return "", fs
			}
		}
	}
	if windows && strings.HasPrefix(word, "/") && !strings.ContainsAny(word[1:], "/\\") && isWindowsSwitch(word) {
		// cmd.exe-style switch such as /s /b /q; not a filesystem path.
		return "", nil
	}

	resolved, err := workspace.Resolve(vcwd, word)
	if err != nil {
		// Fall back to a purely lexical decision so an unresolvable path that
		// is obviously outside is still reported.
		cand, cerr := workspace.Candidate(vcwd, word)
		if cerr == nil && !workspace.Within(root, cand) {
			return "", []string{fmt.Sprintf("references a path outside the workspace: %s", cand)}
		}
		return "", nil
	}
	if !workspace.Within(root, resolved) {
		return "", []string{fmt.Sprintf("references a path outside the workspace: %s", resolved)}
	}
	return resolved, nil
}

func isCDCommand(word string, windows bool) bool {
	if windows {
		return strings.EqualFold(word, "cd") || strings.EqualFold(word, "pushd")
	}
	return word == "cd" || word == "pushd"
}

func isCDSkipFlag(word string, windows bool) bool {
	if windows {
		return strings.EqualFold(word, "/d") || strings.EqualFold(word, "/?")
	}
	switch word {
	case "-L", "-P", "--":
		return true
	}
	return false
}

func splitAssignment(word string) (name, value string, ok bool) {
	i := strings.IndexByte(word, '=')
	if i <= 0 {
		return "", "", false
	}
	n := word[:i]
	for j := 0; j < len(n); j++ {
		c := n[j]
		if j == 0 {
			if !(c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) {
				return "", "", false
			}
			continue
		}
		if !(c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return "", "", false
		}
	}
	return n, word[i+1:], true
}

// analyzeCommand returns a de-duplicated list of reasons why command may
// access paths outside the workspace rooted at root. cwd must be the resolved
// absolute working directory inside (or equal to) root. goos defaults to
// runtime.GOOS when empty.
func analyzeCommand(root, cwd, command, goos string) []string {
	windows := runtime.GOOS == "windows"
	if goos != "" {
		windows = goos == "windows"
	}
	toks := lexCommand(command, windows)
	var findings []string
	seen := map[string]bool{}
	add := func(fs ...string) {
		for _, f := range fs {
			if f != "" && !seen[f] {
				seen[f] = true
				findings = append(findings, f)
			}
		}
	}
	vcwd := cwd
	atStart := true
	cdArg := false
	for _, tok := range toks {
		if tok.op {
			if isControlOp(tok.text) {
				atStart = true
			}
			if cdArg {
				add("cd without an explicit directory changes to the home directory outside the workspace")
				cdArg = false
			}
			continue
		}
		word := tok.text
		if strings.TrimSpace(word) == "" {
			continue
		}
		if cdArg {
			if isCDSkipFlag(word, windows) {
				continue
			}
			cdArg = false
			if word == "-" {
				add("cd - returns to a previous directory that may be outside the workspace")
				continue
			}
			resolved, fs := scanWord(root, vcwd, word, windows)
			add(fs...)
			if resolved != "" && workspace.Within(root, resolved) {
				if info, err := os.Stat(resolved); err == nil && info.IsDir() {
					vcwd = resolved
				}
			}
			continue
		}
		if atStart {
			if _, val, ok := splitAssignment(word); ok {
				_, fs := scanWord(root, vcwd, val, windows)
				add(fs...)
				continue
			}
			if isCDCommand(word, windows) {
				atStart = false
				cdArg = true
				continue
			}
			if windows && strings.EqualFold(word, "popd") {
				add("popd returns to a previous directory that may be outside the workspace")
			}
			atStart = false
		}
		if _, fs := scanWord(root, vcwd, word, windows); len(fs) > 0 {
			add(fs...)
		}
	}
	if cdArg {
		add("cd without an explicit directory changes to the home directory outside the workspace")
	}
	return findings
}
