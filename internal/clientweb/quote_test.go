package clientweb

import (
	"strings"
	"testing"
)

// TestQuoteStaticContracts pins the selected-text quote UI contract: a floating
// native-selection action with Alt+Q, CSSOM-only positioning, a literal user
// blockquote renderer, theme-token styling, and complete 12-locale copy.
func TestQuoteStaticContracts(t *testing.T) {
	for _, want := range []string{
		`id="quote-action"`, `id="quote-action-btn"`, `id="quote-action-label"`,
		`id="quote-assist"`, `id="quote-status"`, `aria-keyshortcuts="Alt+Q"`,
		`aria-describedby="quote-assist"`, `role="group"`,
		`data-i18n="quote.add"`, `data-i18n-aria-label="quote.label"`,
		`data-i18n-title="quote.title"`, `data-i18n="quote.assistant"`,
		`aria-live="polite"`, `type="button"`,
	} {
		if !strings.Contains(pageHTML, want) {
			t.Errorf("page.html missing quote markup %q", want)
		}
	}
	tag := `<div class="quote-action" id="quote-action"`
	if !strings.Contains(pageHTML, tag) || !strings.Contains(pageHTML, `data-i18n-aria-label="quote.label" hidden>`) {
		t.Error("the floating quote action must start hidden and be labelled through i18n")
	}

	for _, want := range []string{
		"function normalizeQuoteNewlines(text)",
		"function formatQuoteText(text)",
		"function messageQuoteRanges(text)",
		"function appendUserQuoteContent(body, text)",
		"function buildQuoteInsertion(value, selectionStart, selectionEnd, quoteText)",
		"function readQuoteSelection()",
		"function updateQuoteAction()",
		"function hideQuoteAction()",
		"function insertQuoteText(rawText)",
		"function insertQuoteFromAction()",
		"function tryQuoteKeyboardShortcut(ev)",
		`replace(/\r\n?/g, '\n')`,
		`quote.className = 'md-user-quote';`,
		`body.classList.add('has-user-quote');`,
		`els.quoteBtn.addEventListener('mousedown', keepQuoteSelection);`,
		`els.quoteBtn.addEventListener('pointerdown', keepQuoteSelection);`,
		`document.addEventListener('selectionchange', updateQuoteAction);`,
		`document.addEventListener('scroll', updateQuoteAction, true);`,
		`window.addEventListener('resize', updateQuoteAction)`,
		`els.input.dispatchEvent(ev)`,
		`el.style.left = Math.round(left) + 'px';`,
		`t('quote.add')`, `t('quote.label')`, `t('quote.title')`,
		`t('quote.assistant')`, `t('quote.inserted')`,
		`ev.code === 'KeyQ'`,
		`key === 'q' || key === 'Q'`,
	} {
		if !strings.Contains(appJS, want) {
			t.Errorf("app.js missing quote contract %q", want)
		}
	}

	// Quote geometry is assigned through CSSOM properties only; the strict CSP
	// (style-src 'self' without unsafe-inline/unsafe-eval) stays untouched.
	for _, banned := range []string{
		"setAttribute('style'", "style=\"", ".cssText",
		"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write",
		"eval(", "new Function",
	} {
		if strings.Contains(appJS, banned) {
			t.Errorf("app.js quote code must not use %q", banned)
		}
	}
	for _, weak := range []string{"unsafe-inline", "unsafe-eval"} {
		if strings.Contains(contentSecurityPolicy, weak) {
			t.Errorf("CSP must stay strict: contains %q", weak)
		}
	}
	if !strings.Contains(contentSecurityPolicy, "style-src 'self'") || !strings.Contains(contentSecurityPolicy, "script-src 'self'") {
		t.Error("CSP must keep same-origin script/style sources")
	}

	for _, want := range []string{
		".quote-action {",
		"position: fixed;",
		".quote-action[hidden] { display: none; }",
		".quote-action-btn {",
		".quote-action-btn:focus-visible {",
		".msg-content blockquote.md-user-quote {",
		"white-space: pre-wrap;",
		"var(--card)", "var(--line-strong)", "var(--shadow)",
		"var(--ink)", "var(--hover)", "var(--accent)", "var(--ink-secondary)",
	} {
		if !strings.Contains(appCSS, want) {
			t.Errorf("app.css missing quote style %q", want)
		}
	}
	quoteBlock := ".quote-action {\n  position: fixed; z-index: 15; display: inline-flex; align-items: center;\n  padding: 2px; border: 1px solid var(--line-strong); border-radius: 999px;\n  background: var(--card); box-shadow: var(--shadow);\n}"
	if !strings.Contains(appCSS, quoteBlock) {
		t.Error("quote action must use existing light/dark theme tokens")
	}

	langs, messages := loadI18nCatalog(t)
	if len(langs) != 12 {
		t.Fatalf("locale count = %d, want 12", len(langs))
	}
	for _, lang := range langs {
		for _, key := range []string{"quote.add", "quote.label", "quote.title", "quote.assistant", "quote.inserted"} {
			if strings.TrimSpace(messages[lang.Code][key]) == "" {
				t.Errorf("%s missing quote copy %q", lang.Code, key)
			}
		}
	}
	for _, name := range []string{
		"testQuoteFormattingPure", "testQuoteUserRenderAndClickSend",
		"testQuoteActionHiddenStatesAndViewportCleanup",
		"testQuoteKeyboardShortcutAndCachedButton",
		"testQuoteInsertionDuringSendingSteer",
	} {
		if strings.Count(settingsDOMHarness, name) < 2 {
			t.Errorf("quote scenario %q must be defined and invoked by the DOM harness", name)
		}
	}
	if !strings.Contains(settingsDOMHarness, `scenarios: 22`) {
		t.Error("DOM harness scenario count must include the five quote scenarios")
	}
}
