package clientcli

import (
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/store"
)

// TestTUIHistorySlashRendersRichMarkdown is the regression for the reported
// "loaded history is not rendered correctly" issue: in the interactive TUI,
// the slash /history command used to go through the classic plain printer
// while :history used runHistory. Both must now share the Markdown-aware
// transcript renderer (while classic/ANSI line mode still prints plain text).
func TestTUIHistorySlashRendersRichMarkdown(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	srv, st := newFakeHost(t)
	defer srv.Close()
	st.sessions = []store.Session{{ID: "ses_hist_rich", Title: "Rich History"}}
	st.messages["ses_hist_rich"] = []llm.Message{
		{Role: llm.RoleUser, Content: "show the old answer"},
		{Role: llm.RoleAssistant, Content: "# Old Heading\n\n| Key | Value |\n| --- | --- |\n| A | 1 |\n\n<u>underlined</u> <span style=\"color:red\">red text</span>"},
	}
	r, _ := newTestRepl(t, srv.URL)
	r.current = "ses_hist_rich"
	u := testUI(80, 24)
	if quit := u.runCommand(r, "/history"); quit {
		t.Fatal("/history unexpectedly requested quit")
	}
	rows := u.log.renderLines(innerWidth(80))
	plain := strings.Join(markdownRowsText(rows), "\n")
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	for _, want := range []string{"Old Heading", "Key", "Value", "underlined", "red text", "┌", "│"} {
		if !strings.Contains(plain, want) {
			t.Errorf("TUI /history output missing %q:\n%s", want, plain)
		}
	}
	for _, raw := range []string{"# Old Heading", "| ---", "<u>", "<span", "style="} {
		if strings.Contains(plain, raw) {
			t.Errorf("TUI /history leaked raw markup %q:\n%s", raw, plain)
		}
	}
	if !strings.Contains(styled, "\x1b[1;4;36mOld Heading") || !strings.Contains(styled, "\x1b[4m") || !strings.Contains(styled, "\x1b[31mred text") {
		t.Errorf("TUI /history did not render ANSI styles for heading/HTML color/shape: %q", styled)
	}
}
