package clientcli

import (
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/wire"
)

func TestSandboxSummaryLines(t *testing.T) {
	w := wire.StatusResponse{Workspace: "D:\\work\\repo"}
	lines := strings.Join(sandboxSummaryLines(w), "\n")
	if !strings.Contains(lines, "workspace: D:\\work\\repo (outside access requires approval)") || !strings.Contains(lines, "sandbox mode: workspace") {
		t.Fatalf("legacy/workspace summary = %q", lines)
	}
	pending := strings.Join(sandboxSummaryLines(wire.StatusResponse{Workspace: "D:\\work\\repo", SandboxMode: "pending"}), "\n")
	if !strings.Contains(pending, "pending") || !strings.Contains(pending, "NO-SANDBOX") || !strings.Contains(pending, "D:\\work\\repo") {
		t.Fatalf("pending summary = %q", pending)
	}
	none := strings.Join(sandboxSummaryLines(wire.StatusResponse{Workspace: "D:\\work\\repo", SandboxMode: "none"}), "\n")
	if !strings.Contains(none, "NO-SANDBOX MODE") || !strings.Contains(none, "unrestricted access") {
		t.Fatalf("none summary = %q", none)
	}
	if got := sandboxSummaryLines(wire.StatusResponse{SandboxMode: "workspace"}); got != nil {
		t.Fatalf("empty workspace summary = %v", got)
	}
}
