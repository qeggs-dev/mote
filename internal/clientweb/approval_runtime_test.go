package clientweb

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestApprovalMarkupAndCSS statically checks the approval card contract: the
// composer is replaced by an accessible card with explicit type="button"
// buttons, the workspace is displayed, and no blocking confirm() is used.
func TestApprovalMarkupAndCSS(t *testing.T) {
	for _, want := range []string{
		`id="approval-card"`, `role="alertdialog"`, `aria-labelledby="approval-title"`,
		`id="approval-description"`, `id="approval-tool"`, `id="approval-action"`,
		`id="approval-target"`, `id="approval-reason"`, `id="approval-reason-row"`,
		`id="approval-workspace"`, `id="approval-message"`,
		`id="approval-approve"`, `id="approval-reject"`, `id="host-workspace"`,
		`data-i18n="approval.title"`, `data-i18n="approval.tool"`, `data-i18n="approval.action"`,
		`data-i18n="approval.target"`, `data-i18n="approval.reason"`, `data-i18n="approval.workspace"`,
		`data-i18n="approval.approve"`, `data-i18n="approval.reject"`, `data-i18n="host.workspace"`,
	} {
		if !strings.Contains(pageHTML, want) {
			t.Errorf("page.html missing approval markup %q", want)
		}
	}
	cardTag := regexp.MustCompile(`(?s)<section[^>]*id="approval-card"[^>]*>`).FindString(pageHTML)
	if cardTag == "" || !strings.Contains(cardTag, " hidden") {
		t.Errorf("approval card must start hidden: %q", cardTag)
	}
	for _, id := range []string{"approval-approve", "approval-reject"} {
		re := regexp.MustCompile(`<button[^>]*id="` + regexp.QuoteMeta(id) + `"[^>]*>`)
		tag := re.FindString(pageHTML)
		if tag == "" || !strings.Contains(tag, `type="button"`) {
			t.Errorf("approval button %s must use type=button: %q", id, tag)
		}
	}
	if strings.Contains(appJS, "window.confirm") || regexp.MustCompile(`\bconfirm\(`).MatchString(appJS) {
		t.Error("app.js must not use blocking window.confirm for approvals")
	}
	for _, want := range []string{"APPROVAL_POLL_MS", "/approval", "approvalPath", "approvalSubmitting", "approval.stale", "approval.failed"} {
		if !strings.Contains(appJS, want) {
			t.Errorf("app.js missing approval logic %q", want)
		}
	}
	for _, want := range []string{".approval-card {", ".approval-actions .btn:disabled", ".composer[hidden]"} {
		if !strings.Contains(appCSS, want) {
			t.Errorf("app.css missing approval rule %q", want)
		}
	}
	langs, messages := loadI18nCatalog(t)
	for _, lang := range langs {
		for _, key := range []string{"approval.title", "approval.approve", "approval.reject", "approval.stale", "approval.failed", "host.workspace"} {
			if strings.TrimSpace(messages[lang.Code][key]) == "" {
				t.Errorf("%s missing %s", lang.Code, key)
			}
		}
	}
}

// TestApprovalRuntimeDOM re-runs the shared WebUI DOM harness and requires the
// approval scenarios (approve/reject flow, stale conflict + retryable error +
// transient poll failure, approval while streaming) plus the post-send sidebar
// title refresh scenario to have executed against the real app.js.
func TestApprovalRuntimeDOM(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available; static approval checks already ran")
	}
	appPath, _ := filepath.Abs(filepath.Join("assets", "app.js"))
	i18nPath, _ := filepath.Abs(filepath.Join("assets", "i18n.js"))
	pagePath, _ := filepath.Abs("page.html")
	harnessPath := filepath.Join(t.TempDir(), "approval_harness.js")
	if err := os.WriteFile(harnessPath, []byte(settingsDOMHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, harnessPath, appPath, i18nPath, pagePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node approval harness failed: %v\n%s", err, out)
	}
	for _, want := range []string{"testApprovalCardApproveReject ok", "testApprovalStaleConflictAndRetryableError ok", "testStreamingWithApprovalCoexist ok", "testSendRefreshesSessionTitleInSidebar ok", `"scenarios":16`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("approval DOM harness output missing %q:\n%s", want, out)
		}
	}
	t.Logf("node approval harness: %s", strings.TrimSpace(string(out)))
}
