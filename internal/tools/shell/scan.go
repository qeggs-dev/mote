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
//
// On Unix the lexer follows /bin/sh quoting (backslash escapes, backtick
// command substitution, single and double quotes). On Windows the shell is
// Windows PowerShell 5.1, so the lexer follows PowerShell rules: backtick is
// the escape character (\x60), single-quoted strings are literal (with ''
// escaping a quote), double-quoted strings expand $variables and $(...)
// subexpressions, '' and "" escape quotes, # starts a comment at a token
// boundary, and ';' '|' '&&' '||' '&' (the call operator) and redirections
// are operators. PowerShell variable references that obviously point outside
// the workspace ($env:*, braced env: references, $HOME and related
// home/profile automatic variables) are findings; single-quoted or
// backtick-escaped dollar signs are literal and are not. Other PowerShell
// variables are not resolved statically.

type shellToken struct {
	text string
	op   bool
	// expandable is the subset of a PowerShell word that PowerShell expands.
	// Single-quoted and backtick-escaped characters are omitted; POSIX lexing
	// leaves it empty and hasEnvRef uses text.
	expandable string
}

func isOpByte(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', ';', '&', '|', '<', '>', '(', ')':
		return true
	}
	return false
}

// lexCommand splits a command line into words and operator tokens. Quote
// delimiters are removed; quoted whitespace stays inside one token. POSIX
// lexing keeps the historical /bin/sh rules (backslash escapes the next byte,
// backtick is a control operator). Windows lexing uses PowerShell rules, where
// backslash is a path separator and backtick is the escape character.
func lexCommand(s string, windows bool) []shellToken {
	if windows {
		return lexPowerShellCommand(s)
	}
	return lexPOSIXCommand(s)
}

func lexPOSIXCommand(s string) []shellToken {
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
			if c == '\\' && i+1 < len(s) {
				switch s[i+1] {
				case '"', '\\', '$', '\x60':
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
		case c == '\\':
			if i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			}
		case c == '\x60':
			flush()
			toks = append(toks, shellToken{text: "\x60", op: true})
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

// lexPowerShellCommand lexes the PowerShell subset relevant to path checks.
// It records in token.expandable only the characters PowerShell would expand
// (unquoted text and double-quoted text, minus backtick-escaped characters).
func lexPowerShellCommand(s string) []shellToken {
	var toks []shellToken
	var b, exp strings.Builder
	flush := func() {
		if b.Len() > 0 {
			toks = append(toks, shellToken{text: b.String(), expandable: exp.String()})
			b.Reset()
			exp.Reset()
		}
	}
	const (
		psOutside = iota
		psSingle
		psDouble
	)
	state := psOutside
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch state {
		case psSingle:
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					b.WriteByte('\'')
					i++
					continue
				}
				state = psOutside
				continue
			}
			b.WriteByte(c)
			continue
		case psDouble:
			if c == '"' {
				if i+1 < len(s) && s[i+1] == '"' {
					b.WriteByte('"')
					i++
					continue
				}
				state = psOutside
				continue
			}
			if c == '\x60' && i+1 < len(s) {
				i++
				b.WriteByte(s[i]) // escaped: literal text, not expanded
				continue
			}
			if c == '$' && i+1 < len(s) && s[i+1] == '{' {
				if end := strings.IndexByte(s[i+2:], '}'); end >= 0 {
					seg := s[i : i+2+end+1]
					b.WriteString(seg)
					exp.WriteString(seg)
					i += 2 + end
					continue
				}
			}
			b.WriteByte(c)
			exp.WriteByte(c)
			continue
		}
		// Unquoted PowerShell context.
		switch {
		case c == '\'':
			state = psSingle
		case c == '"':
			state = psDouble
		case c == '\x60':
			if i+1 < len(s) {
				i++
				b.WriteByte(s[i]) // escaped literal, never a variable expansion
			}
		case c == '#' && b.Len() == 0:
			// Comment at a token boundary: ignore through the end of the line.
			for i+1 < len(s) && s[i+1] != '\n' {
				i++
			}
		case c == '$' && i+1 < len(s) && s[i+1] == '{':
			if end := strings.IndexByte(s[i+2:], '}'); end >= 0 {
				seg := s[i : i+2+end+1]
				b.WriteString(seg)
				exp.WriteString(seg)
				i += 2 + end
				continue
			}
			b.WriteByte(c)
			exp.WriteByte(c)
		case c == ' ' || c == '\t' || c == '\r':
			flush()
		case c == '\n' || c == ';' || c == '|' || c == '&' || c == '<' || c == '>' || c == '(' || c == ')' || c == '{' || c == '}':
			flush()
			if (c == '&' || c == '|' || c == '<' || c == '>') && i+1 < len(s) && s[i+1] == c {
				i++
				toks = append(toks, shellToken{text: string([]byte{c, c}), op: true})
			} else {
				toks = append(toks, shellToken{text: string([]byte{c}), op: true})
			}
		default:
			b.WriteByte(c)
			exp.WriteByte(c)
		}
	}
	flush()
	return toks
}

func isControlOp(op string) bool {
	switch op {
	case ";", "&&", "||", "|", "&", "\n", "\x60":
		return true
	}
	return false
}

// isPowerShellBoundaryOp reports operators after which a new command can
// start inside a PowerShell statement/script block.
func isPowerShellBoundaryOp(op string) bool {
	switch op {
	case "{", "}", "(", ")":
		return true
	}
	return isControlOp(op)
}

var (
	urlSchemeRe   = regexp.MustCompile("^[A-Za-z][A-Za-z0-9+.-]*://")
	winVarRe      = regexp.MustCompile("%[A-Za-z_][A-Za-z0-9_()]*%")
	winDelayedRe  = regexp.MustCompile("![A-Za-z_][A-Za-z0-9_]*!")
	posixVarRe    = regexp.MustCompile("\\$(?:[A-Za-z_]|\\{|\\()")
	psVarRe       = regexp.MustCompile("\\$(\\{[^}]*\\}|[A-Za-z_][A-Za-z0-9_]*(?::[A-Za-z0-9_]+)?)")
	windowsSwitch = regexp.MustCompile("^/[A-Za-z?][A-Za-z0-9?]*$")
)

// psPathVars are PowerShell automatic variables that point at the user's home
// or profile area. $env:* is always treated as a finding separately.
var psPathVars = map[string]bool{
	"home": true, "homedrive": true, "homepath": true, "userprofile": true,
	"appdata": true, "localappdata": true, "pshome": true, "profile": true,
}

func hasPowerShellEnvRef(refs string) bool {
	for _, m := range psVarRe.FindAllStringSubmatch(refs, -1) {
		name := strings.TrimSuffix(strings.TrimPrefix(m[1], "{"), "}")
		lower := strings.ToLower(name)
		if strings.HasPrefix(lower, "env:") {
			return true
		}
		if i := strings.LastIndexByte(lower, ':'); i >= 0 {
			lower = lower[i+1:]
		}
		if psPathVars[lower] {
			return true
		}
	}
	return false
}

// hasEnvRef reports whether a word references an environment variable or home
// path. expandable is the PowerShell-expandable subset of the token (ignored
// on POSIX, where text has historically been checked as a whole).
func hasEnvRef(word, expandable string, windows bool) bool {
	if windows {
		if winVarRe.MatchString(expandable) || winDelayedRe.MatchString(expandable) {
			return true
		}
		return hasPowerShellEnvRef(expandable)
	}
	return winVarRe.MatchString(word) || winDelayedRe.MatchString(word) || posixVarRe.MatchString(word)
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
// expandable is the PowerShell-expandable subset of the same word; recursive
// checks of a value after '=' pass an empty expandable because the top-level
// call already evaluated the whole word for variable references.
func scanWord(root, vcwd, word, expandable string, windows bool) (string, []string) {
	if word == "" || isSafeDevice(word, windows) || urlSchemeRe.MatchString(word) {
		return "", nil
	}
	if hasEnvRef(word, expandable, windows) {
		return "", []string{fmt.Sprintf("references an environment variable that may expand outside the workspace: %s", word)}
	}
	if hasTildeRef(word) {
		return "", []string{fmt.Sprintf("references the home directory (~): %s", word)}
	}
	// Flags that embed an absolute path (-I/usr/include, -o/tmp/out): inspect
	// the suffix that starts at the first path separator.
	if strings.HasPrefix(word, "-") && strings.Contains(word, "=") {
		if _, rhs, ok := strings.Cut(word, "="); ok && rhs != "" && rhs != word {
			if _, fs := scanWord(root, vcwd, rhs, "", windows); len(fs) > 0 {
				return "", fs
			}
		}
	}
	if !windows && strings.HasPrefix(word, "-") && len(word) > 1 {
		if idx := strings.IndexAny(word[1:], "/"); idx >= 0 {
			suffix := word[1+idx:]
			if _, fs := scanWord(root, vcwd, suffix, "", windows); len(fs) > 0 {
				return "", fs
			}
		}
	}
	if strings.Contains(word, "=") {
		// VAR=value or --flag=value: also evaluate the value part as a path.
		if _, rhs, ok := strings.Cut(word, "="); ok && rhs != "" && rhs != word {
			if _, fs := scanWord(root, vcwd, rhs, "", windows); len(fs) > 0 {
				return "", fs
			}
		}
	}
	if windows && strings.HasPrefix(word, "/") && !strings.ContainsAny(word[1:], "/\\") && isWindowsSwitch(word) {
		// cmd.exe-style switch such as /s /b /q (for example inside
		// cmd.exe /c ...); not a filesystem path. PowerShell's own parameters
		// use '-' and are handled by the path check below.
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

// isCDCommand reports commands that change the current directory. On Windows
// these are PowerShell's Set-Location and its aliases.
func isCDCommand(word string, windows bool) bool {
	if windows {
		switch strings.ToLower(word) {
		case "cd", "chdir", "set-location", "sl", "pushd", "push-location":
			return true
		}
		return false
	}
	return word == "cd" || word == "pushd"
}

// isCDSkipFlag reports parameter tokens that may precede a PowerShell
// Set-Location path. PowerShell parameters start with '-'; cmd.exe-style /d
// and /? remain accepted for compatibility.
func isCDSkipFlag(word string, windows bool) bool {
	if windows {
		if len(word) > 1 && word[0] == '-' {
			return true
		}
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

// psSubexpressions returns the contents of the $(...) subexpressions found in
// a PowerShell-expandable word. Parentheses are balanced; a quotation-aware
// PowerShell parser is deliberately out of scope for this heuristic.
func psSubexpressions(s string) []string {
	var out []string
	for i := 0; i+1 < len(s); i++ {
		if s[i] != '$' || s[i+1] != '(' {
			continue
		}
		depth := 1
		j := i + 2
		for ; j < len(s); j++ {
			switch s[j] {
			case '(':
				depth++
			case ')':
				depth--
			}
			if depth == 0 {
				break
			}
		}
		if depth == 0 {
			out = append(out, s[i+2:j])
			i = j
			continue
		}
		out = append(out, s[i+2:])
		break
	}
	return out
}

// analyzePowerShellSubexpressions recursively scans $(...) subexpressions that
// were embedded inside a double-quoted PowerShell word. The lexer keeps such a
// word together, so its inner command text is checked separately.
func analyzePowerShellSubexpressions(root, vcwd, expandable, goos string) []string {
	if !strings.Contains(expandable, "$(") {
		return nil
	}
	var findings []string
	for _, sub := range psSubexpressions(expandable) {
		findings = append(findings, analyzeCommand(root, vcwd, sub, goos)...)
	}
	return findings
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
			if windows {
				if isPowerShellBoundaryOp(tok.text) {
					atStart = true
				}
			} else if isControlOp(tok.text) {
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
			resolved, fs := scanWord(root, vcwd, word, tok.expandable, windows)
			add(fs...)
			if windows {
				add(analyzePowerShellSubexpressions(root, vcwd, tok.expandable, goos)...)
			}
			if resolved != "" && workspace.Within(root, resolved) {
				if info, err := os.Stat(resolved); err == nil && info.IsDir() {
					vcwd = resolved
				}
			}
			continue
		}
		if atStart {
			if _, val, ok := splitAssignment(word); ok {
				_, fs := scanWord(root, vcwd, val, "", windows)
				add(fs...)
				continue
			}
			if isCDCommand(word, windows) {
				atStart = false
				cdArg = true
				continue
			}
			if windows && (strings.EqualFold(word, "popd") || strings.EqualFold(word, "pop-location")) {
				add("popd returns to a previous directory that may be outside the workspace")
			}
			atStart = false
		}
		if _, fs := scanWord(root, vcwd, word, tok.expandable, windows); len(fs) > 0 {
			add(fs...)
		}
		if windows {
			add(analyzePowerShellSubexpressions(root, vcwd, tok.expandable, goos)...)
		}
	}
	if cdArg {
		add("cd without an explicit directory changes to the home directory outside the workspace")
	}
	return findings
}
