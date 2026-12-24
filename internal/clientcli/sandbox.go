package clientcli

import (
	"fmt"

	"github.com/qeggs-dev/mote/internal/wire"
)

// sandboxSummaryLines formats the Host workspace sandbox state for the CLI
// startup summary and /status. An empty sandbox_mode (older Host) is treated
// like workspace mode for compatibility.
func sandboxSummaryLines(st wire.StatusResponse) []string {
	switch st.SandboxMode {
	case "pending":
		return []string{
			fmt.Sprintf("workspace: %s (sandbox pending consent)", st.Workspace),
			"sandbox mode: pending — the first file/shell/search tool call asks whether to create the sandbox; rejecting runs in NO-SANDBOX mode",
		}
	case "none":
		return []string{
			fmt.Sprintf("workspace: %s (NO-SANDBOX mode)", st.Workspace),
			"WARNING: NO-SANDBOX MODE — file and shell tools have unrestricted access without approval; the workspace boundary is not enforced",
		}
	case "workspace", "":
		if st.Workspace == "" {
			return nil
		}
		return []string{
			fmt.Sprintf("workspace: %s (outside access requires approval)", st.Workspace),
			"sandbox mode: workspace",
		}
	default:
		return []string{fmt.Sprintf("workspace: %s (sandbox mode %s)", st.Workspace, st.SandboxMode)}
	}
}
