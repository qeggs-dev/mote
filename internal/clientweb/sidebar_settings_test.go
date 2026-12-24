package clientweb

import (
	"strings"
	"testing"
)

// TestSettingsLauncherIsInSidebarFooter pins the requested placement: the
// settings button lives at the bottom-left of the session sidebar, not in the
// topbar.
func TestSettingsLauncherIsInSidebarFooter(t *testing.T) {
	topStart := strings.Index(pageHTML, "<header class=\"topbar\">")
	topEnd := strings.Index(pageHTML, "</header>")
	if topStart < 0 || topEnd < topStart {
		t.Fatal("page.html topbar markup missing")
	}
	if strings.Contains(pageHTML[topStart:topEnd], "id=\"config-open\"") {
		t.Error("settings button must not be in the topbar")
	}
	footStart := strings.Index(pageHTML, "<div class=\"sidebar-foot\">")
	if footStart < 0 {
		t.Fatal("page.html sidebar-foot markup missing")
	}
	footEnd := strings.Index(pageHTML[footStart:], "</div>")
	if footEnd < 0 || !strings.Contains(pageHTML[footStart:footStart+footEnd], "id=\"config-open\"") {
		t.Error("settings button must be inside the sidebar footer at bottom-left")
	}
	css := cssRuleFor(t, ".sidebar-foot ")
	if !strings.Contains(css, "display: flex;") || !strings.Contains(css, "flex-direction: column;") {
		t.Error("sidebar footer should stack config summary and settings launcher")
	}
}
