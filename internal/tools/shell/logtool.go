package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/tool"
)

// ReadShellLogToolName is the model-visible name of the shell log reader.
const ReadShellLogToolName = "read_shell_log"

// LogReader reads persisted shell logs. *store.Store satisfies it.
type LogReader interface {
	GetShellLog(ctx context.Context, id int64) (store.ShellLog, error)
}

// LogTool implements read_shell_log: paged byte access to a stored shell log.
type LogTool struct {
	logs LogReader
}

// NewLogTool returns the read_shell_log tool backed by logs.
func NewLogTool(logs LogReader) *LogTool { return &LogTool{logs: logs} }

func (t *LogTool) Definition() llm.ToolSpec {
	return llm.ToolSpec{
		Name:        ReadShellLogToolName,
		Description: "Read a shell execution log saved in SQLite by the shell tool. Required: description and id (the shell_log_id printed by shell). Select one stream (stdout, stderr or both; default both) and page with byte offset (0-based, default 0) and limit (1..65536 bytes per stream, default 16384). The result starts with metadata (exit_code, timed_out, command, cwd, durations, per-stream byte lengths, has_more and next offsets), then the requested text. Large logs are never returned in one call; follow has_more with the next offset for the same stream.",
		Parameters:  json.RawMessage(readShellLogSchema),
	}
}

type readShellLogArgs struct {
	Description string `json:"description"`
	ID          *int64 `json:"id"`
	Stream      string `json:"stream"`
	Offset      *int   `json:"offset"`
	Limit       *int   `json:"limit"`
}

// Execute validates arguments, loads the stored log and returns metadata plus a
// byte-bounded slice of the requested stream(s).
func (t *LogTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if _, err := tool.RequireDescription(args); err != nil {
		return "", err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	var in readShellLogArgs
	if err := json.Unmarshal(trimmed, &in); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}
	if in.ID == nil {
		return "", errors.New("id is required")
	}
	if *in.ID <= 0 {
		return "", errors.New("id must be a positive integer")
	}
	stream := strings.ToLower(strings.TrimSpace(in.Stream))
	if stream == "" {
		stream = "both"
	}
	switch stream {
	case "stdout", "stderr", "both":
	default:
		return "", fmt.Errorf("stream must be %q, %q or %q", "stdout", "stderr", "both")
	}
	offset := 0
	if in.Offset != nil {
		offset = *in.Offset
	}
	if offset < 0 {
		return "", errors.New("offset must be >= 0")
	}
	limit := DefaultLogReadLimit
	if in.Limit != nil {
		limit = *in.Limit
	}
	if limit < 1 || limit > MaxLogReadLimit {
		return "", fmt.Errorf("limit must be between 1 and %d", MaxLogReadLimit)
	}
	if t.logs == nil {
		return "", errors.New("read_shell_log has no log store configured")
	}
	entry, err := t.logs.GetShellLog(ctx, *in.ID)
	if err != nil {
		if failure.CodeOf(err) == failure.NotFound {
			return "", fmt.Errorf("shell log %d not found", *in.ID)
		}
		return "", err
	}
	showStdout := stream == "stdout" || stream == "both"
	showStderr := stream == "stderr" || stream == "both"
	stdoutChunk, stdoutMore, stdoutNext := sliceStream(entry.Stdout, offset, limit)
	stderrChunk, stderrMore, stderrNext := sliceStream(entry.Stderr, offset, limit)
	hasMore := (showStdout && stdoutMore) || (showStderr && stderrMore)

	var b strings.Builder
	fmt.Fprintf(&b, "shell_log_id: %d\n", entry.ID)
	fmt.Fprintf(&b, "command: %s\n", entry.Command)
	fmt.Fprintf(&b, "cwd: %s\n", entry.Cwd)
	fmt.Fprintf(&b, "exit_code: %d\n", entry.ExitCode)
	fmt.Fprintf(&b, "timed_out: %t\n", entry.TimedOut)
	fmt.Fprintf(&b, "truncated: %t\n", entry.Truncated)
	fmt.Fprintf(&b, "duration_ms: %d\n", entry.DurationMs)
	fmt.Fprintf(&b, "created_at: %s\n", entry.CreatedAt)
	fmt.Fprintf(&b, "stdout_bytes: %d\n", len(entry.Stdout))
	fmt.Fprintf(&b, "stderr_bytes: %d\n", len(entry.Stderr))
	fmt.Fprintf(&b, "stream: %s\n", stream)
	fmt.Fprintf(&b, "offset: %d\n", offset)
	fmt.Fprintf(&b, "limit: %d\n", limit)
	fmt.Fprintf(&b, "has_more: %t\n", hasMore)
	fmt.Fprintf(&b, "next_stdout_offset: %s\n", nextOffsetText(showStdout && stdoutMore, stdoutNext))
	fmt.Fprintf(&b, "next_stderr_offset: %s\n", nextOffsetText(showStderr && stderrMore, stderrNext))

	if showStdout {
		writeLogStream(&b, "stdout", entry.Stdout, stdoutChunk, offset)
	}
	if showStderr {
		writeLogStream(&b, "stderr", entry.Stderr, stderrChunk, offset)
	}
	return b.String(), nil
}

// sliceStream returns up to limit bytes of data starting at offset. next is
// the offset to request when more bytes remain, or -1 when the stream is done
// (including when offset is at or past the end).
func sliceStream(data []byte, offset, limit int) (chunk []byte, more bool, next int) {
	if offset >= len(data) {
		return nil, false, -1
	}
	end := offset + limit
	if end > len(data) {
		end = len(data)
	}
	return data[offset:end], end < len(data), end
}

func nextOffsetText(more bool, next int) string {
	if !more || next < 0 {
		return "none"
	}
	return fmt.Sprintf("%d", next)
}

func writeLogStream(b *strings.Builder, name string, all, chunk []byte, offset int) {
	fmt.Fprintf(b, "\n%s (offset %d, %d of %d bytes):\n", name, offset, len(chunk), len(all))
	if len(chunk) == 0 {
		if len(all) == 0 {
			b.WriteString("(empty)\n")
		} else {
			fmt.Fprintf(b, "(no bytes at offset %d; %s is %d bytes)\n", offset, name, len(all))
		}
		return
	}
	b.Write(chunk)
	if chunk[len(chunk)-1] != '\n' {
		b.WriteByte('\n')
	}
}

const readShellLogSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this read is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "id": {
      "type": "integer",
      "description": "Required. The shell_log_id shown in a shell tool result. Must be a positive integer."
    },
    "stream": {
      "type": "string",
      "enum": ["stdout", "stderr", "both"],
      "description": "Which captured stream to read. Defaults to both. Offset and limit apply independently to each selected stream."
    },
    "offset": {
      "type": "integer",
      "minimum": 0,
      "description": "0-based byte offset within each selected stream. Defaults to 0. An offset at or past the end returns no bytes with has_more false."
    },
    "limit": {
      "type": "integer",
      "minimum": 1,
      "maximum": 65536,
      "description": "Maximum bytes returned per selected stream. Defaults to 16384; maximum 65536."
    }
  },
  "required": ["description", "id"],
  "additionalProperties": false
}`
