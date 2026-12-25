package clientweb

import (
	"regexp"
	"strings"
	"testing"
)

// TestSettingsTabsAndModelPickerMarkup pins the non-DOM markup/CSS contract of
// the four-tab settings modal, the model discovery controls and the CLI
// default-language select.
func TestSettingsTabsAndModelPickerMarkup(t *testing.T) {
	for _, want := range []string{
		`id="config-tabs" role="tablist"`,
		`data-i18n-aria-label="config.tabs.label"`,
		`id="config-tab-model" role="tab" aria-selected="true" aria-controls="config-panel-model" tabindex="0"`,
		`id="config-tab-generation" role="tab" aria-selected="false" aria-controls="config-panel-generation" tabindex="-1"`,
		`id="config-tab-appearance" role="tab" aria-selected="false" aria-controls="config-panel-appearance" tabindex="-1"`,
		`id="config-tab-security" role="tab" aria-selected="false" aria-controls="config-panel-security" tabindex="-1"`,
		`id="config-panel-model" role="tabpanel" aria-labelledby="config-tab-model"`,
		`id="config-panel-generation" role="tabpanel" aria-labelledby="config-tab-generation"`,
		`id="config-panel-appearance" role="tabpanel" aria-labelledby="config-tab-appearance"`,
		`id="config-panel-security" role="tabpanel" aria-labelledby="config-tab-security"`,
		`id="config-models-fetch" aria-controls="config-models-list"`,
		`id="config-models-spinner" aria-hidden="true" hidden`,
		`id="config-models-fetch-label" data-i18n="config.models.fetch"`,
		`id="config-models-status" role="status" aria-live="polite" hidden`,
		`id="config-models-list" role="group"`,
		`data-i18n-aria-label="config.models.list_label"`,
		`<datalist id="config-model-options"></datalist>`,
		`list="config-model-options"`,
		`id="config-cli-language" name="cli_language"`,
		`data-i18n="config.cli_language"`,
		`data-i18n="config.cli_language_hint"`,
		`id="config-message" role="alert" hidden`,
		`type="submit" class="btn primary" id="config-save"`,
		`type="button" class="btn ghost" id="config-cancel"`,
		`type="button" class="btn ghost small" id="config-close"`,
		`type="button" class="btn ghost" id="password-remove"`,
		`type="button" class="btn" id="password-save"`,
		`type="button" class="btn danger" id="lock-host"`,
	} {
		if !strings.Contains(pageHTML, want) {
			t.Errorf("page.html missing settings-tabs/model-picker markup %q", want)
		}
	}

	// Only the first tabpanel starts visible; the other three are hidden.
	for _, tc := range []struct {
		panelID string
		hidden  bool
	}{
		{"config-panel-model", false},
		{"config-panel-generation", true},
		{"config-panel-appearance", true},
		{"config-panel-security", true},
	} {
		re := regexp.MustCompile(`(?s)<section[^>]*id="` + regexp.QuoteMeta(tc.panelID) + `"[^>]*>`)
		tag := re.FindString(pageHTML)
		if tag == "" {
			t.Errorf("missing tabpanel %q", tc.panelID)
			continue
		}
		hasHidden := regexp.MustCompile(`\shidden(?:[\s>]|$)`).MatchString(tag)
		if hasHidden != tc.hidden {
			t.Errorf("tabpanel %q hidden=%v, want %v: %s", tc.panelID, hasHidden, tc.hidden, tag)
		}
	}

	// Every role=tab control must be type=button so Enter never submits the form.
	tabTags := regexp.MustCompile(`<button[^>]*role="tab"[^>]*>`).FindAllString(pageHTML, -1)
	if len(tabTags) != 4 {
		t.Fatalf("role=tab buttons = %d, want 4", len(tabTags))
	}
	for _, tag := range tabTags {
		if !strings.Contains(tag, `type="button"`) {
			t.Errorf("tab button without type=button would submit the config form: %s", tag)
		}
	}
	// The form still owns the save action and all four panels live inside it.
	formStart := strings.Index(pageHTML, `<form id="config-form"`)
	formEnd := strings.Index(pageHTML[formStart:], "</form>")
	if formStart < 0 || formEnd < 0 {
		t.Fatal("page.html missing #config-form")
	}
	formBlock := pageHTML[formStart : formStart+formEnd]
	for _, panel := range []string{"config-panel-model", "config-panel-generation", "config-panel-appearance", "config-panel-security", "config-save", "config-cancel"} {
		if !strings.Contains(formBlock, panel) {
			t.Errorf("config form does not contain %q", panel)
		}
	}

	// Existing ids/names remain present after the tab restructure.
	for _, want := range []string{
		`id="config-protocol" name="protocol"`, `id="config-base-url" name="base_url"`,
		`id="config-model" name="model"`, `id="config-api-key" name="api_key"`,
		`id="config-reasoning" name="reasoning_effort"`, `id="config-system-prompt" name="system_prompt"`,
		`id="config-context-limit" name="context_limit_tokens"`, `id="config-compact-after" name="compact_after_tokens"`,
		`id="config-keep-recent" name="keep_recent_messages"`,
		`id="config-send-reasoning" name="send_reasoning"`, `id="config-streaming" name="streaming"`,
		`id="config-theme" name="theme"`, `id="config-current-password" name="current_password"`,
		`id="config-new-password" name="new_password"`,
	} {
		if !strings.Contains(pageHTML, want) {
			t.Errorf("page.html lost existing control %q", want)
		}
	}

	// CSS: scrollable tab panel, scrollable tab strip on narrow screens, model
	// option list and responsive modal rules.
	for _, want := range []string{
		".config-tabs {", "overflow-x: auto;",
		".config-tab {", ".config-tab.active {",
		".tab-panel {", "overflow-y: auto;",
		".model-picker {", ".model-fetch {", ".model-status.ok {", ".model-status.error {",
		".model-options {", "max-height: 132px; overflow-y: auto;",
		".model-option {", ".model-option.selected {",
		".config-form > .modal-actions { flex: none; }",
		".modal-backdrop { padding: 10px; }",
		".config-tab { padding: 7px 9px; font-size: 12px; }",
	} {
		if !strings.Contains(appCSS, want) {
			t.Errorf("app.css missing settings-tabs/model-picker rule %q", want)
		}
	}
	// The modal itself must not be the long vertical scroller: flex column with
	// overflow hidden and a scrollable tab panel.
	modalRule := cssRuleFor(t, ".modal ")
	for _, want := range []string{"display: flex;", "flex-direction: column;", "overflow: hidden;", "max-height: 90dvh;"} {
		if !strings.Contains(modalRule, want) {
			t.Errorf(".modal rule missing %q: %s", want, modalRule)
		}
	}

	// app.js wiring for tab ARIA/keyboard, model fetch and cli_language.
	for _, want := range []string{
		"function selectConfigTab(name, opts)",
		"setAttribute('aria-selected', active ? 'true' : 'false')",
		"setAttribute('tabindex', active ? '0' : '-1')",
		"ref.panel.hidden = !active;",
		"key === 'ArrowRight'", "key === 'ArrowLeft'", "key === 'Home'", "key === 'End'",
		"ref.tab.addEventListener('keydown', function (ev) { handleConfigTabKey(ev, index); });",
		"function handleFetchModels()",
		"api('POST', '/api/ui/config/models', body)",
		"els.configModelsFetch.disabled = loading;",
		"els.configModelsSpinner.hidden = !loading;",
		"showModelsStatus('loading', 'config.models.fetching')",
		"function renderCliLanguageOptions()",
		"cli_language: els.configCliLanguage ? els.configCliLanguage.value : 'en'",
		"els.configCliLanguage.value = cfg.cli_language || 'en'",
	} {
		if !strings.Contains(appJS, want) {
			t.Errorf("app.js missing settings-tabs/model-picker wiring %q", want)
		}
	}

	// All new i18n keys exist in all 12 locales (the generic catalog parity test
	// also enforces this; this pins the user-visible strings).
	langs, messages := loadI18nCatalog(t)
	if len(langs) != 12 {
		t.Fatalf("i18n languages = %d, want 12", len(langs))
	}
	for _, key := range []string{
		"config.tabs.label", "config.tab.model", "config.tab.generation",
		"config.models.fetch", "config.models.fetching", "config.models.loaded",
		"config.models.list_label", "config.models.need_url", "config.models.need_key",
		"config.models.invalid_url", "config.models.failed", "config.models.empty",
		"config.models.timeout", "config.models.hint",
		"config.cli_language", "config.cli_language_hint",
	} {
		for _, lang := range langs {
			if strings.TrimSpace(messages[lang.Code][key]) == "" {
				t.Errorf("i18n %s missing %q", lang.Code, key)
			}
		}
	}
}
