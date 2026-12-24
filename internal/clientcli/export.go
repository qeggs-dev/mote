package clientcli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/sessionlog"
)

// safeExportComponent keeps a session id usable as a file-name component.
// Session ids are normally generated, but the CLI must not let an arbitrary
// id create path separators or escape the intended default filename.
func safeExportComponent(s string) string {
	if s == "" {
		return "session"
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" {
		return "session"
	}
	if len(out) > 120 {
		out = out[:120]
	}
	return out
}

func trimExportPath(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			s = strings.TrimSpace(s[1 : len(s)-1])
		}
	}
	return s
}

// exportSession writes the selected session's portable Session Log JSON (the
// same wire.SessionExport document the WebUI download uses) to arg, or to
// mote-session-<id>.json in the current directory when no path was given.
func (r *repl) exportSession(arg string) error {
	if r.current == "" {
		return failure.New(failure.Usage, "no current session; use /new or send a message first")
	}
	exp, err := r.api.ExportSession(r.ctx, r.current)
	if err != nil {
		return err
	}
	if exp.Entries == nil {
		exp.Entries = []sessionlog.Entry{}
	}
	path := trimExportPath(arg)
	id := exp.Session.ID
	if id == "" {
		id = r.current
	}
	if path == "" {
		path = "mote-session-" + safeExportComponent(id) + ".json"
	}
	data, err := json.MarshalIndent(exp, "", "  ")
	if err != nil {
		return failure.Wrap(failure.Internal, err, "encode session export")
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return failure.Wrap(failure.Internal, err, "write session export %s", path)
	}
	shown := path
	if abs, absErr := filepath.Abs(path); absErr == nil {
		shown = abs
	}
	fmt.Fprintf(r.out, "exported session %s (%d entries) to %s\n", id, len(exp.Entries), shown)
	return nil
}
