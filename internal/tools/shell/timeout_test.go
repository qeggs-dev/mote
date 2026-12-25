package shell

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestTimeoutSecondsContract pins the existing timeout_seconds name, default
// and 1..300 bounds now that Windows runs commands in PowerShell.
func TestTimeoutSecondsContract(t *testing.T) {
	if DefaultTimeout != 30*time.Second || MaxTimeout != 300*time.Second {
		t.Fatalf("timeout defaults changed: DefaultTimeout=%s MaxTimeout=%s", DefaultTimeout, MaxTimeout)
	}
	tl := New(t.TempDir())
	if tl.effectiveDefaultTimeout() != 30*time.Second || tl.effectiveMaxTimeout() != 300*time.Second {
		t.Fatalf("effective timeouts = %s / %s, want 30s / 300s", tl.effectiveDefaultTimeout(), tl.effectiveMaxTimeout())
	}
	for _, raw := range []string{
		`{"description":"reject zero timeout","command":"echo hi","timeout_seconds":0}`,
		`{"description":"reject too large timeout","command":"echo hi","timeout_seconds":301}`,
		`{"description":"reject negative timeout","command":"echo hi","timeout_seconds":-5}`,
	} {
		if _, err := tl.Execute(context.Background(), []byte(raw)); err == nil || !strings.Contains(err.Error(), "timeout_seconds must be between 1 and 300") {
			t.Errorf("Execute(%s) = %v, want the existing 1..300 timeout error", raw, err)
		}
	}
	out, err := callShell(t, tl, context.Background(), map[string]any{
		"description":     "Use the maximum allowed timeout for a fast command",
		"command":         "echo hi",
		"timeout_seconds": 300,
	})
	if err != nil || !strings.Contains(out, "exit_code: 0") || !strings.Contains(out, "timed_out: false") || !strings.Contains(out, "hi") {
		t.Fatalf("timeout_seconds=300 fast command = %q, %v", out, err)
	}
}
