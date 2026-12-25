package clientcli

import (
	"github.com/qeggs-dev/mote/internal/wire"
)

// sandboxSummaryLines formats the Host workspace sandbox state for the CLI
// startup summary and /status in the default (English) language. Callers that
// know the selected CLI language use sandboxSummaryLinesLang.
func sandboxSummaryLines(st wire.StatusResponse) []string {
	return sandboxSummaryLinesLang(DefaultLanguage, st)
}

// sandboxSummaryLinesLang is sandboxSummaryLines localized to lang. An empty
// sandbox_mode (older Host) is treated like workspace mode for compatibility.
func sandboxSummaryLinesLang(lang string, st wire.StatusResponse) []string {
	switch st.SandboxMode {
	case "pending":
		return []string{
			translate(lang, "sandbox.workspace.pending", st.Workspace),
			translate(lang, "sandbox.mode.pending"),
		}
	case "none":
		return []string{
			translate(lang, "sandbox.workspace.none", st.Workspace),
			translate(lang, "sandbox.warning.none"),
		}
	case "workspace", "":
		if st.Workspace == "" {
			return nil
		}
		return []string{
			translate(lang, "sandbox.workspace.workspace", st.Workspace),
			translate(lang, "sandbox.mode.workspace"),
		}
	default:
		return []string{translate(lang, "sandbox.workspace.other", st.Workspace, st.SandboxMode)}
	}
}
