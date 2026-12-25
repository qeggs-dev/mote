package host

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/workspace"
)

// TestOSBoundaryUnavailableFailsClosedInWorkspaceMode checks the default
// fail-closed policy on hosts where the real OS primitive cannot be
// established (for example because the current process is itself inside a
// lower-privilege or nested sandbox). It is skipped on hosts where the real
// real OS boundary works, because then there is nothing
// unavailable to exercise. No fallback to path checks is allowed.
func TestOSBoundaryUnavailableFailsClosedInWorkspaceMode(t *testing.T) {
	t.Setenv(workspace.OSBoundaryRealEnv, "1")
	t.Setenv(workspace.OSBoundaryMockEnv, "0")
	workspace.ResetOSBoundaryCache()
	t.Cleanup(workspace.ResetOSBoundaryCache)

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "inside.txt"), []byte("INSIDE-OS-DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	probe, perr := workspace.NewOSBoundary(root)
	if perr == nil {
		probe.Close()
		t.Skip("real OS workspace boundary is available on this host; fail-closed path is not reachable here")
	}
	t.Logf("real OS boundary unavailable as expected in this environment: %v", perr)

	a, st := newTestAPI(t)
	a.workdir = root
	readArgs := mkJSON(t, map[string]any{"description": "Read inside while the OS boundary is unavailable", "path": "inside.txt"})
	shellArgs := mkJSON(t, map[string]any{"description": "Run an inside command while the OS boundary is unavailable", "command": "echo should-not-run"})
	provider, _ := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_os_unavailable_read", "read_file", readArgs, 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_os_unavailable_shell", "shell", shellArgs, 20, 5))
		case 3:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("FAIL_CLOSED_OBSERVED", 30, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	sess, err := st.CreateSession(context.Background(), "os boundary unavailable")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := ac.SendMessage(ctx, sess.ID, "read and run a command")
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if out.Content != "FAIL_CLOSED_OBSERVED" || out.ToolCalls != 2 {
		t.Fatalf("result = %+v, want model to see both capability errors and continue", out)
	}
	for _, tc := range []struct{ id, elevated string }{
		{"call_os_unavailable_read", "read_file_elevated"},
		{"call_os_unavailable_shell", "shell_elevated"},
	} {
		text, ok := toolMessageByCallID(out, tc.id)
		if !ok {
			t.Fatalf("missing tool result %s", tc.id)
		}
		for _, want := range []string{"sandbox unavailable", "OS-level workspace isolation", "fail closed", "will NOT fall back to path checks", tc.elevated, "no-sandbox"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s result lacks %q:\n%s", tc.id, want, text)
			}
		}
		if strings.Contains(text, "INSIDE-OS-DATA") || strings.Contains(text, "should-not-run") {
			t.Errorf("%s executed despite unavailable OS boundary: %s", tc.id, text)
		}
	}
}
