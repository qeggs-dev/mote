package clientweb

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSandboxStateMarkupAndWiring(t *testing.T) {
	for _, want := range []string{
		`id="host-sandbox"`, `id="sandbox-banner"`, `id="sandbox-banner-title"`,
		`id="sandbox-banner-detail"`, `data-i18n="host.sandbox"`, `class="sandbox-badge"`,
	} {
		if !strings.Contains(pageHTML, want) {
			t.Errorf("page.html missing sandbox state markup %q", want)
		}
	}
	for _, want := range []string{"sandbox_mode", "renderSandboxState", "sandbox-banner", "sandbox.mode.none", "sandbox.none.detail"} {
		if !strings.Contains(appJS, want) {
			t.Errorf("app.js missing sandbox state wiring %q", want)
		}
	}
	for _, want := range []string{".sandbox-banner", ".sandbox-badge", ".sandbox-none"} {
		if !strings.Contains(appCSS, want) {
			t.Errorf("app.css missing sandbox style %q", want)
		}
	}
	_, messages := loadI18nCatalog(t)
	for _, key := range []string{"host.sandbox", "sandbox.mode.workspace", "sandbox.mode.pending", "sandbox.mode.none", "sandbox.pending.detail", "sandbox.none.detail"} {
		for code, pack := range messages {
			if strings.TrimSpace(pack[key]) == "" {
				t.Errorf("%s is missing sandbox key %q", code, key)
			}
		}
	}
	// The proxied status DTO must carry sandbox_mode through to the browser.
	raw, err := json.Marshal(statusAPIResponse{SandboxMode: "pending"})
	if err != nil || !strings.Contains(string(raw), `"sandbox_mode":"pending"`) {
		t.Fatalf("statusAPIResponse JSON = %s, %v", raw, err)
	}
}
