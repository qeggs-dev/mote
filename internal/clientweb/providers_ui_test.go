package clientweb

import (
	"regexp"
	"strings"
	"testing"
)

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// TestProviderSettingsMarkupAndWiring pins the multi-provider settings-center
// contract: the provider list, add-provider panel, active-provider rename field,
// write-only API key inputs and the browser API calls they are wired to.
func TestProviderSettingsMarkupAndWiring(t *testing.T) {
	for _, want := range []string{
		`id="config-providers-list"`,
		`id="config-providers-empty"`,
		`id="provider-new" aria-controls="provider-add-panel" aria-expanded="false"`,
		`id="provider-add-panel" hidden`,
		`id="provider-name" name="new_provider_name" maxlength="80"`,
		`id="provider-protocol" name="new_provider_protocol"`,
		`id="provider-base-url" name="new_provider_base_url"`,
		`id="provider-model" name="new_provider_model"`,
		`id="provider-api-key" name="new_provider_api_key" value="" autocomplete="new-password"`,
		`id="provider-reasoning" name="new_provider_reasoning_effort"`,
		`id="provider-activate" name="new_provider_activate" checked`,
		`type="button" class="btn primary small" id="provider-create"`,
		`type="button" class="btn ghost small" id="provider-cancel"`,
		`id="config-provider-name" name="provider_name" maxlength="80"`,
		`data-i18n="config.section_providers"`,
		`data-i18n="config.providers.hint"`,
		`data-i18n="config.providers.editing_hint"`,
		`data-i18n="config.providers.activate_on_add"`,
		`data-i18n-aria-label="config.providers.list_label"`,
	} {
		if !strings.Contains(pageHTML, want) {
			t.Errorf("page.html missing provider markup %q", want)
		}
	}
	// Every new provider button must be type=button so Enter/click never submits
	// the surrounding config form by accident.
	btnRe := regexp.MustCompile("(?s)<button[^>]*id=\"(provider-[a-z-]+|config-provider-name)\"[^>]*>")
	for _, id := range []string{"provider-new", "provider-create", "provider-cancel"} {
		re := regexp.MustCompile("(?s)<button[^>]*id=\"" + regexp.QuoteMeta(id) + "\"[^>]*>")
		tag := re.FindString(pageHTML)
		if tag == "" || !strings.Contains(tag, `type="button"`) {
			t.Errorf("provider button %q must be type=button: %s", id, tag)
		}
	}
	_ = btnRe
	// API key inputs are password fields that never carry a prefilled value.
	for _, id := range []string{"config-api-key", "provider-api-key"} {
		re := regexp.MustCompile("(?s)<input[^>]*id=\"" + regexp.QuoteMeta(id) + "\"[^>]*>")
		tag := re.FindString(pageHTML)
		if tag == "" {
			t.Errorf("missing API key input %q", id)
			continue
		}
		if !strings.Contains(tag, `type="password"`) || !strings.Contains(tag, `value=""`) {
			t.Errorf("API key input %q must be an empty password field: %s", id, tag)
		}
	}
	// Provider management lives inside the Model & connection panel.
	panelStart := strings.Index(pageHTML, `id="config-panel-model"`)
	panelEnd := strings.Index(pageHTML[panelStart:], `id="config-panel-generation"`)
	if panelStart < 0 || panelEnd < 0 {
		t.Fatal("model tab panel bounds not found")
	}
	panel := pageHTML[panelStart : panelStart+panelEnd]
	for _, want := range []string{`id="config-providers-list"`, `id="provider-add-panel"`, `id="config-provider-name"`, `id="config-protocol"`, `id="config-base-url"`, `id="config-model"`, `id="config-api-key"`, `id="config-models-fetch"`} {
		if !strings.Contains(panel, want) {
			t.Errorf("model tab panel missing %q", want)
		}
	}

	// app.js wiring: provider routes, active/delete/add calls and provider_name.
	for _, want := range []string{
		"'/api/ui/providers'",
		"'/api/ui/providers/' + encodeURIComponent(id) + '/activate'",
		"api('DELETE', '/api/ui/providers/' + encodeURIComponent(id))",
		"api('POST', '/api/ui/providers', body)",
		"provider_name",
		"provider.api_key_set",
		"function renderProviders()",
		"function loadProviders()",
		"function handleCreateProvider()",
		"function handleProviderDelete(id)",
		"function activateProvider(id)",
		"config.providers.delete_confirm",
		"config.providers.need_name",
		"config.providers.need_url",
		"config.providers.need_model",
		"activeProviderNameOf(cfg)",
		"syncProvidersFromConfig(cfg)",
		"state.providerAddOpen",
		"state.providerBusy",
		"state.providerDeleteArmed",
	} {
		if !strings.Contains(appJS, want) {
			t.Errorf("app.js missing provider wiring %q", want)
		}
	}
	// Only api_key_set may be read from responses; plain .api_key may only be
	// written (the user's typed key sent to the Host), never read back.
	for i := 0; i < len(appJS); {
		j := strings.Index(appJS[i:], ".api_key")
		if j < 0 {
			break
		}
		at := i + j
		rest := appJS[at:]
		if !strings.HasPrefix(rest, ".api_key_set") && !strings.HasPrefix(rest, ".api_key =") {
			t.Errorf("app.js reads a plain api_key field: %q", rest[:minInt(len(rest), 40)])
		}
		i = at + len(".api_key")
	}
	if strings.Contains(appJS, "window.prompt(") || strings.Contains(appJS, "window.confirm(") {
		t.Error("provider management must not rely on blocking browser dialogs")
	}

	// CSS hooks for the provider list, active badge and add panel.
	for _, want := range []string{".provider-list {", ".provider-item {", ".provider-item.active {", ".provider-badge {", ".provider-actions {", ".provider-add {", ".provider-add-actions {"} {
		if !strings.Contains(appCSS, want) {
			t.Errorf("app.css missing provider rule %q", want)
		}
	}

	// All provider strings exist in all 12 locales.
	langs, messages := loadI18nCatalog(t)
	if len(langs) != 12 {
		t.Fatalf("i18n languages = %d, want 12", len(langs))
	}
	for _, key := range []string{
		"config.section_providers", "config.providers.list_label", "config.providers.hint",
		"config.providers.empty", "config.providers.active_badge", "config.providers.activate",
		"config.providers.delete", "config.providers.delete_confirm", "config.providers.new",
		"config.providers.cancel_new", "config.providers.add_title", "config.providers.add_hint",
		"config.providers.name", "config.providers.name_placeholder", "config.providers.activate_on_add",
		"config.providers.create", "config.providers.editing_hint", "config.providers.current_name",
		"config.providers.need_name", "config.providers.need_url", "config.providers.need_model",
		"config.providers.added", "config.providers.activated", "config.providers.deleted",
		"config.providers.load_failed", "config.providers.failed",
	} {
		for _, lang := range langs {
			if strings.TrimSpace(messages[lang.Code][key]) == "" {
				t.Errorf("i18n %s missing %q", lang.Code, key)
			}
		}
	}
}
