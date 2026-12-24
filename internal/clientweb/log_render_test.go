package clientweb

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
)

// TestLogRenderUsesEntries pins the WebUI's switch from the model-visible
// messages projection to the complete append-only session log. Reasoning and
// tool lines only exist in entries, so entries must be the single render source
// for both the GET and POST paths.
func TestLogRenderUsesEntries(t *testing.T) {
	for _, banned := range []string{"state.messages", "data.messages"} {
		if strings.Contains(appJS, banned) {
			t.Errorf("app.js still reads the model-visible projection (%q)", banned)
		}
	}
	if got := strings.Count(appJS, "Array.isArray(data.entries)"); got < 2 {
		t.Errorf("app.js reads data.entries %d times, want both GET and POST paths", got)
	}
	for _, want := range []string{
		"entries: []",
		"state.entries = data && Array.isArray(data.entries) ? data.entries : [];",
		"renderEntries(state.entries)",
		"type === 'user/message'",
		"type === 'assistant/message'",
		"type === 'system/message'",
		"type === 'tool/call'",
		"type === 'tool/result'",
		"data.reasoning",
		"data-log-seq",
		"data-log-type",
		"data-call-id",
		"data-state",
		"data-result-seq",
	} {
		if !strings.Contains(appJS, want) {
			t.Errorf("app.js missing %q", want)
		}
	}
}

// TestCollapsedBlocksNeverOpen ensures <details> for tool groups, reasoning and
// unknown log lines exist and are collapsed by default: the code must not set
// the open attribute or property.
func TestCollapsedBlocksNeverOpen(t *testing.T) {
	if got := strings.Count(appJS, "document.createElement('details')"); got < 3 {
		t.Errorf("app.js creates %d <details> nodes, want tool group, reasoning and unknown-entry fallback", got)
	}
	for _, want := range []string{
		"details.className = 'tool-group'",
		"details.className = 'reasoning'",
		"details.className = 'log-raw'",
		"document.createElement('summary')",
		"summary.textContent = toolSummaryText(callEntry, resultEntry, state);",
		"summary.textContent = t('reasoning.summary', { preview: singleLineReasoning(reasoning) });",
		"function singleLineReasoning(reasoning)",
		"return String(reasoning).replace(/\\s+/g, ' ').trim();",
		"pre.className = 'reasoning-text'",
		"pre.textContent = reasoning;",
		"data-state",
	} {
		if !strings.Contains(appJS, want) {
			t.Errorf("app.js missing %q", want)
		}
	}
	for _, banned := range []string{".open =", "setAttribute('open'", "setAttribute(\"open\"", "open: true", "open: ''"} {
		if strings.Contains(appJS, banned) {
			t.Errorf("app.js must not open collapsed blocks: found %q", banned)
		}
	}
}

// TestToolCallAndResultShareOneGroup pins the pairing logic: a tool/call looks
// ahead for the unused tool/result with the same call_id and renders both in a
// single tool-group card. Orphans are kept and labelled.
func TestToolCallAndResultShareOneGroup(t *testing.T) {
	for _, want := range []string{
		"function renderToolGroup(callEntry, resultEntry)",
		"node = renderToolGroup(entry, matchIndex >= 0 ? list[matchIndex] : null);",
		"node = renderToolGroup(null, entry);",
		"if (matchIndex >= 0) { usedResults[matchIndex] = true; }",
		"if (entryCallID(list[j]) === callID) { matchIndex = j; break; }",
		"callLabel.textContent = callEntry ? t('tool.args') : t('tool.call');",
		"resultLabel.textContent = t('tool.result');",
		"argsPre.textContent = argsRaw === '' ? t('tool.no_args') : prettyArgs(argsRaw);",
		"resultPre.textContent = truncate(contentText, MAX_TOOL_TEXT);",
		"t('tool.no_result_text')",
		"t('tool.no_call_text')",
		"t('tool.state.unfinished')",
		"t('tool.state.no_call')",
		"t('tool.result_truncated'",
	} {
		if !strings.Contains(appJS, want) {
			t.Errorf("app.js missing %q", want)
		}
	}
	for _, legacy := range []string{"renderToolCall(", "renderToolResult(", "className = 'tool-call'", "className = 'tool-result'"} {
		if strings.Contains(appJS, legacy) {
			t.Errorf("legacy separate tool call/result renderer must be gone: found %q", legacy)
		}
	}
}

// TestToolDescriptionInSummaryAndSection pins the operation-description
// contract: description is parsed from tool/call arguments, preferred in the
// collapsed summary, shown verbatim (untruncated) in the expanded section, and
// old arguments without it fall back to the legacy argument summary.
func TestToolDescriptionInSummaryAndSection(t *testing.T) {
	for _, want := range []string{
		"function toolDescription(callData)",
		"typeof parsed.description !== 'string'",
		"function summarizeDescription(desc)",
		"function toolDisplayName(rawName)",
		"case 'list_dir': return t('tool.name.list_dir');",
		"case 'read_file': return t('tool.name.read_file');",
		"case 'write_file': return t('tool.name.write_file');",
		"case 'edit_file': return t('tool.name.edit_file');",
		"t('tool.summary', { tool: tool, description: summarizeDescription(description) })",
		"t('tool.summary_legacy', { tool: tool, args: summarizeArgs(toolArgsText(callData)) })",
		"descSection.className = 'tool-section tool-description';",
		"descLabel.textContent = t('tool.description');",
		"descPre.className = 'tool-description-text';",
		"descPre.textContent = fullDescription;",
		"descPre.textContent = t('tool.no_description');",
	} {
		if !strings.Contains(appJS, want) {
			t.Errorf("app.js missing %q", want)
		}
	}
	// The description section precedes the arguments; the result content is
	// still rendered from tool/result verbatim (including any Purpose: line).
	descAt := strings.Index(appJS, "descSection.className = 'tool-section tool-description';")
	argsAt := strings.Index(appJS, "callSection.className = 'tool-section';")
	if descAt < 0 || argsAt < 0 || descAt > argsAt {
		t.Error("description section must be emitted before the arguments section")
	}
}

func TestCollapsedLogBlocksAreFlatAndSquare(t *testing.T) {
	card := cssRuleFor(t, ".tool-group, .reasoning, .log-raw")
	for _, want := range []string{
		"border-radius: 0;",
		"border: 1px solid var(--line);",
		"background: var(--surface);",
		"box-shadow: none;",
	} {
		if !strings.Contains(card, want) {
			t.Errorf("collapsed block rule missing %q", want)
		}
	}
	for _, banned := range []string{"border-left", "gradient", "var(--accent)", "box-shadow: 0"} {
		if strings.Contains(card, banned) {
			t.Errorf("collapsed block must stay flat and neutral; found %q", banned)
		}
	}

	summary := cssRuleFor(t, ".tool-group > summary, .reasoning > summary, .log-raw > summary")
	for _, want := range []string{"font-weight: 400;", "color: var(--ink-secondary);"} {
		if !strings.Contains(summary, want) {
			t.Errorf("collapsed summary rule missing %q", want)
		}
	}
	if strings.Contains(summary, "font-weight: 600") || strings.Contains(summary, "var(--accent)") {
		t.Error("collapsed summary must use normal weight and a neutral colour, not the accent")
	}

	reasoningLine := cssRuleFor(t, "details.reasoning > summary")
	for _, want := range []string{"white-space: nowrap;", "overflow: hidden;", "text-overflow: ellipsis;"} {
		if !strings.Contains(reasoningLine, want) {
			t.Errorf("single-line reasoning summary rule missing %q", want)
		}
	}

	pre := cssRuleFor(t, "\npre ")
	if !strings.Contains(pre, "border-radius: 0;") || !strings.Contains(pre, "font-family: var(--font-mono);") {
		t.Error("expanded arguments/results must keep the existing mono pre but render square")
	}

	errRule := cssRuleFor(t, ".tool-error ")
	if !strings.Contains(errRule, "color: var(--err);") || strings.Contains(errRule, "background") {
		t.Error("error state must be plain var(--err) text without a coloured background block")
	}
	if strings.Contains(appCSS, "border-left") {
		t.Error("app.css must not use an accent left rail on log blocks")
	}
	for _, legacy := range []string{".tool-call", ".tool-badge", ".tool-head", ".tool-args-summary"} {
		if strings.Contains(appCSS, legacy) {
			t.Errorf("legacy tool card CSS still present: %q", legacy)
		}
	}
}

// TestSessionStatsPanelWiring pins the footer stats bar contract: markup,
// data-driven renderer, computed inputs, and flat DSH-like layout styling.
func TestSessionStatsPanelWiring(t *testing.T) {
	for _, want := range []string{
		`id="stats-bar"`,
		`data-i18n-aria-label="stats.aria_label"`,
		`id="stat-activity"`, `id="stat-tokens"`, `id="stat-total"`, `id="stat-context"`,
		`id="stat-tokens-item"`, `id="stat-total-item"`, `id="stat-context-item"`,
	} {
		if !strings.Contains(pageHTML, want) {
			t.Errorf("page.html missing stats markup %q", want)
		}
	}
	for _, want := range []string{
		"function computeSessionStats(entries)",
		"function renderStats()",
		"renderStats();",
		"usage.cache_hit_tokens",
		"data.duration_ms",
		"stats.cacheHitPercent",
		"stats.tokensPerSecond",
		"t('stats.activity'",
		"t('stats.speed'",
		"t('stats.tokens'",
		"t('stats.cache_hit'",
		"t('stats.total'",
		"t('stats.context'",
		"formatCompactNumber",
		"formatRate",
	} {
		if !strings.Contains(appJS, want) {
			t.Errorf("app.js missing session stats logic %q", want)
		}
	}
	rule := cssRuleFor(t, ".stats-bar ")
	for _, want := range []string{"display: flex;", "flex-wrap: wrap;", "max-width: var(--content-width);", "border-top: 1px solid var(--line);", "color: var(--muted);"} {
		if !strings.Contains(rule, want) {
			t.Errorf("stats bar CSS missing %q", want)
		}
	}
	item := cssRuleFor(t, ".stat-item ")
	if !strings.Contains(item, "white-space: nowrap;") {
		t.Error("stat items must stay on one line rather than wrap their own value")
	}
}

// cssRuleFor returns the declaration block of the first rule whose selector
// text starts exactly at the selector argument.
func cssRuleFor(t *testing.T, selector string) string {
	t.Helper()
	idx := strings.Index(appCSS, selector)
	if idx < 0 {
		t.Fatalf("app.css has no %q rule", selector)
	}
	rest := appCSS[idx+len(selector):]
	open := strings.Index(rest, "{")
	close := strings.Index(rest, "}")
	if open < 0 || close < 0 || close < open {
		t.Fatalf("app.css rule %q is malformed", selector)
	}
	return rest[open+1 : close]
}

// fixture constants shared with the Node DOM harness assertions.
const (
	fixtureReasoning         = "第一步：读文件\n第二步：<img src=x onerror=alert(1)> 比较\n\n结束"
	fixtureReasoningOnly     = "只有思维链\n无正文"
	fixtureDescription       = "读取 notes.txt 并核对前两行"
	fixtureToolResult        = "Purpose: 读取 notes.txt 的前两行\n第一行\n第二行 <script>alert(1)</script>\n"
	fixtureErrorResult       = "permission denied\n"
	fixtureAssistantContent  = "我先读一下。"
	fixtureUserText          = "请看 <b>notes.txt</b>\n第二行"
	fixtureLongResultUnit    = "行数据 "
	fixtureLongResultRepeats = 6000
	fixtureOrphanText        = "孤儿结果"
	fixtureFinishedText      = "完成"
)

func quotedJSON(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func renderFixtureData() ([]sessionlog.Entry, map[string]any) {
	longResult := strings.Repeat(fixtureLongResultUnit, fixtureLongResultRepeats)
	longDescription := strings.Repeat("请仔细核对文件内容并确认结果。", 12) + "尾部标记"
	okArgs := `{"path":"notes.txt","encoding":"utf-8","description":` + quotedJSON(fixtureDescription) + `}`
	longArgs := `{"a":1,"description":` + quotedJSON(longDescription) + `}`
	legacyArgs := `{"path":"bad.txt"}`
	orphanArgs := `{"cmd":"ls"}`

	entries := []sessionlog.Entry{
		testLogEntry(1, sessionlog.TypeUser, sessionlog.UserMessageData{Text: fixtureUserText}),
		testLogEntry(2, sessionlog.TypeAssistant, sessionlog.AssistantMessageData{
			Content:   fixtureAssistantContent,
			Reasoning: fixtureReasoning,
			ToolCalls: []llm.ToolCall{
				{ID: "call-ok", Name: "read_file", Arguments: okArgs},
				{ID: "call-declared-only", Name: "not_logged", Arguments: "{}"},
			},
			Usage:      &llm.Usage{PromptTokens: 120, CompletionTokens: 30, TotalTokens: 150, CacheHitTokens: 90},
			DurationMs: 2000,
		}),
		testLogEntry(3, sessionlog.TypeToolCall, sessionlog.ToolCallData{CallID: "call-ok", Name: "read_file", Arguments: okArgs}),
		testLogEntry(4, sessionlog.TypeToolResult, sessionlog.ToolResultData{CallID: "call-ok", Name: "read_file", Content: fixtureToolResult}),
		testLogEntry(5, sessionlog.TypeToolCall, sessionlog.ToolCallData{CallID: "call-err", Name: "write_file", Arguments: legacyArgs}),
		testLogEntry(6, sessionlog.TypeToolResult, sessionlog.ToolResultData{CallID: "call-err", Name: "write_file", Content: fixtureErrorResult, IsError: true}),
		testLogEntry(7, sessionlog.TypeAssistant, sessionlog.AssistantMessageData{Content: fixtureFinishedText, Usage: &llm.Usage{PromptTokens: 80, CompletionTokens: 20, TotalTokens: 100}, DurationMs: 500}),
		testLogEntry(8, sessionlog.TypeToolCall, sessionlog.ToolCallData{CallID: "call-orphan", Name: "shell", Arguments: orphanArgs}),
		testLogEntry(9, sessionlog.TypeToolResult, sessionlog.ToolResultData{CallID: "ghost", Name: "ghost_tool", Content: fixtureOrphanText}),
		testLogEntry(10, sessionlog.TypeToolCall, sessionlog.ToolCallData{CallID: "call-long", Name: "big", Arguments: longArgs}),
		testLogEntry(11, sessionlog.TypeToolResult, sessionlog.ToolResultData{CallID: "call-long", Name: "big", Content: longResult}),
		testLogEntry(12, sessionlog.TypeAssistant, sessionlog.AssistantMessageData{Reasoning: fixtureReasoningOnly}),
		testLogEntry(13, sessionlog.TypeAssistant, sessionlog.AssistantMessageData{ToolCalls: []llm.ToolCall{{ID: "call-untracked", Name: "x"}}}),
		testLogEntry(14, sessionlog.Type("future/audit"), map[string]any{"k": "v"}),
	}
	meta := map[string]any{
		"expectedTopSeqs":    []string{"1", "2", "3", "5", "7", "8", "9", "10", "12", "14"},
		"expectedGroupCount": 5,
		"userText":           fixtureUserText,
		"reasoning":          fixtureReasoning,
		"reasoningOnly":      fixtureReasoningOnly,
		"assistantContent":   fixtureAssistantContent,
		"description":        fixtureDescription,
		"longDescription":    longDescription,
		"okArgs":             okArgs,
		"legacyArgs":         legacyArgs,
		"orphanArgs":         orphanArgs,
		"longArgs":           longArgs,
		"toolResult":         fixtureToolResult,
		"errorResult":        fixtureErrorResult,
		"longResult":         longResult,
		"orphanText":         fixtureOrphanText,
		"finishedText":       fixtureFinishedText,
	}
	return entries, meta
}

// TestRenderedSessionLogDOM executes the real i18n.js + app.js renderEntries
// against a minimal DOM shim in Node (skipped when node is unavailable). It
// runs with two explicitly pinned locales (zh-CN and en), asserts the folded
// tool/result structure, the operation-description summary/section and legacy
// fallback, then switches language through the locale engine and checks that
// the app's onChange handler redraws dynamic copy in the new language.
func TestRenderedSessionLogDOM(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available; source-level render assertions already ran")
	}
	appPath, err := filepath.Abs(filepath.Join("assets", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	i18nPath, err := filepath.Abs(filepath.Join("assets", "i18n.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ locale, switchTo string }{
		{"zh-CN", "en"},
		{"en", "zh-CN"},
	} {
		t.Run(tc.locale+"_to_"+tc.switchTo, func(t *testing.T) {
			entries, fixture := renderFixtureData()
			fixture["entries"] = entries
			fixture["locale"] = tc.locale
			fixture["switchTo"] = tc.switchTo
			fixtureJSON, err := json.Marshal(fixture)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			fixturePath := filepath.Join(dir, "fixture.json")
			if err := os.WriteFile(fixturePath, fixtureJSON, 0o600); err != nil {
				t.Fatal(err)
			}
			harnessPath := filepath.Join(dir, "harness.js")
			if err := os.WriteFile(harnessPath, []byte(renderDOMHarness), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(node, harnessPath, appPath, i18nPath, fixturePath)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("node DOM harness failed: %v\n%s", err, out)
			}
			t.Logf("node DOM harness: %s", strings.TrimSpace(string(out)))
		})
	}
}

// renderDOMHarness is a deliberately tiny DOM shim: enough element anatomy for
// app.js's createElement/textContent renderer and nothing that parses HTML.
const renderDOMHarness = `
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const appPath = process.argv[2];
const i18nPath = process.argv[3];
const fixture = JSON.parse(fs.readFileSync(process.argv[4], 'utf8'));

class ClassList {
  constructor(node) { this.node = node; }
  _names() { return String(this.node.className || '').split(/\s+/).filter(Boolean); }
  add() {
    const names = new Set(this._names());
    for (let i = 0; i < arguments.length; i++) { names.add(arguments[i]); }
    this.node.className = Array.from(names).join(' ');
  }
  remove() {
    const names = new Set(this._names());
    for (let i = 0; i < arguments.length; i++) { names.delete(arguments[i]); }
    this.node.className = Array.from(names).join(' ');
  }
  contains(name) { return this._names().indexOf(name) !== -1; }
}

class FakeNode {
  constructor(tag) {
    this.tagName = String(tag).toUpperCase();
    this.children = [];
    this.attrs = {};
    this.className = '';
    this._text = '';
    this.style = {};
    this.hidden = false;
    this.scrollTop = 0;
    this.scrollHeight = 0;
    this.value = '';
    this.disabled = false;
    this.placeholder = '';
    this.classList = new ClassList(this);
  }
  set textContent(value) {
    this._text = value === undefined || value === null ? '' : String(value);
    this.children = [];
  }
  get textContent() {
    return this._text + this.children.map(function (child) { return child.textContent; }).join('');
  }
  appendChild(child) {
    if (child && child.tagName === '#FRAGMENT') {
      for (let i = 0; i < child.children.length; i++) { this.children.push(child.children[i]); }
      child.children = [];
      return child;
    }
    this.children.push(child);
    return child;
  }
  setAttribute(name, value) { this.attrs[String(name)] = String(value); }
  getAttribute(name) { return Object.prototype.hasOwnProperty.call(this.attrs, name) ? this.attrs[name] : null; }
  addEventListener() {}
  focus() {}
  blur() {}
  select() {}
}

const documentElement = new FakeNode('html');
documentElement.lang = 'zh-CN';
globalThis.document = {
  readyState: 'loading',
  activeElement: null,
  documentElement: documentElement,
  createElement(tag) { return new FakeNode(tag); },
  createTextNode(text) { const node = new FakeNode('#text'); node._text = String(text); return node; },
  createDocumentFragment() { return new FakeNode('#fragment'); },
  getElementById() { return null; },
  addEventListener() {},
  querySelector() { return null; }
};
globalThis.window = globalThis;

const replacedUrls = [];
const storage = {};
Object.defineProperty(globalThis, 'navigator', {
  value: { languages: ['en-US', 'en'], language: 'en-US' },
  configurable: true,
  writable: true
});
globalThis.location = { search: '?lang=' + encodeURIComponent(fixture.locale), pathname: '/', hash: '' };
globalThis.history = {
  replaceState(state, title, url) {
    replacedUrls.push(url);
    const q = url.indexOf('?');
    globalThis.location.search = q >= 0 ? url.slice(q) : '';
  }
};
globalThis.localStorage = {
  getItem(key) { return Object.prototype.hasOwnProperty.call(storage, key) ? storage[key] : null; },
  setItem(key, value) { storage[key] = String(value); },
  removeItem(key) { delete storage[key]; }
};

vm.runInThisContext(fs.readFileSync(i18nPath, 'utf8'), { filename: 'i18n.js' });
const i18n = globalThis.MoteI18n;
assert.ok(i18n, 'i18n.js must expose window.MoteI18n');
assert.equal(i18n.getLanguage(), fixture.locale);
assert.equal(documentElement.lang, fixture.locale);
assert.equal(documentElement.attrs.lang, fixture.locale);
assert.ok(replacedUrls.length >= 1);
assert.ok(replacedUrls[replacedUrls.length - 1].indexOf('lang=' + encodeURIComponent(fixture.locale)) !== -1);
assert.equal(i18n.languages.length, 12);

let source = fs.readFileSync(appPath, 'utf8');
const closing = source.lastIndexOf('})();');
assert.ok(closing > 0, 'app.js must close its IIFE');
source = source.slice(0, closing) +
  "\nglobalThis.__mote = { renderEntries: renderEntries, normalizeEntries: normalizeEntries, setupLanguage: setupLanguage, handleLocaleChange: handleLocaleChange, els: els, state: state, t: t, computeSessionStats: computeSessionStats, renderStats: renderStats };\n" +
  source.slice(closing);
vm.runInThisContext(source, { filename: 'app.js' });
const mote = globalThis.__mote;
assert.equal(typeof mote.renderEntries, 'function');
assert.equal(typeof mote.setupLanguage, 'function');

const computedStats = mote.computeSessionStats(fixture.entries);
assert.deepEqual(computedStats, {
  turns: 1, steps: 4,
  promptTokens: 200, completionTokens: 50, cacheHitTokens: 90, totalTokens: 250,
  durationMs: 2500, contextTokens: 80,
  tokensPerSecond: 20, cacheHitPercent: 45
});
assert.deepEqual(mote.computeSessionStats([]), {
  turns: 0, steps: 0,
  promptTokens: 0, completionTokens: 0, cacheHitTokens: 0, totalTokens: 0,
  durationMs: 0, contextTokens: 0,
  tokensPerSecond: null, cacheHitPercent: null
});
assert.equal(typeof mote.renderStats, 'function');
const entries = fixture.entries;
const frag = mote.renderEntries(entries);
assert.equal(frag.tagName, '#FRAGMENT');

function allNodes(root) {
  const out = [];
  (function walk(node) {
    out.push(node);
    for (const child of node.children) { walk(child); }
  })(root);
  return out;
}
function hasClass(node, name) { return (' ' + node.className + ' ').indexOf(' ' + name + ' ') !== -1; }
function topBySeq(seq) { return frag.children.filter(function (n) { return n.attrs['data-log-seq'] === String(seq); })[0]; }
function allDetails() { return allNodes(frag).filter(function (n) { return n.tagName === 'DETAILS'; }); }

const collapsedDescription = fixture.description.replace(/\s+/g, ' ').trim();
function num(value) { return Number(value).toLocaleString(i18n.getLanguage()); }
const flattenedReasoning = fixture.reasoning.replace(/\s+/g, ' ').trim();
const expectedReasoningSummary = i18n.t('reasoning.summary', { preview: flattenedReasoning });
const expectedOkSummary = i18n.t('tool.summary', { tool: i18n.t('tool.name.read_file'), description: collapsedDescription });
const expectedErrSummary = i18n.t('tool.summary_legacy', { tool: i18n.t('tool.name.write_file'), args: fixture.legacyArgs }) + ' · ' + i18n.t('tool.state.error');
const expectedUnfinishedSummary = i18n.t('tool.summary_legacy', { tool: 'shell', args: fixture.orphanArgs }) + ' · ' + i18n.t('tool.state.unfinished');
const expectedOrphanSummary = i18n.t('tool.result_summary', { tool: 'ghost_tool', preview: fixture.orphanText }) + ' · ' + i18n.t('tool.state.no_call');
const longCollapsed = fixture.longDescription.replace(/\s+/g, ' ').trim();
const expectedLongSummary = i18n.t('tool.summary', { tool: 'big', description: longCollapsed.length > 160 ? longCollapsed.slice(0, 160) + '…' : longCollapsed });

// Order follows seq; paired tool/result lines must not get their own cards.
const top = frag.children;
assert.deepEqual(top.map(function (n) { return n.attrs['data-log-seq']; }), fixture.expectedTopSeqs);
const groups = top.filter(function (n) { return n.tagName === 'DETAILS' && hasClass(n, 'tool-group'); });
assert.equal(groups.length, fixture.expectedGroupCount);

// Every details block is collapsed: no open attribute or property anywhere.
for (const d of allDetails()) {
  assert.equal(d.attrs.open, undefined);
  assert.equal(d.getAttribute('open'), null);
  assert.equal(d.open, undefined);
}

// user message: role label is localized, body text is the user's original.
let v = topBySeq(1);
assert.ok(v && v.tagName === 'ARTICLE' && hasClass(v, 'role-user'));
assert.equal(v.children[0].textContent, i18n.t('role.user'));
assert.ok(v.textContent.indexOf(fixture.userText) !== -1);

// assistant message: localized role, folded exact reasoning, plain content.
v = topBySeq(2);
assert.ok(v && v.tagName === 'ARTICLE');
assert.equal(v.children[0].textContent, i18n.t('role.assistant'));
assert.equal(v.children.length, 3);
const reasoning = v.children[1];
assert.ok(hasClass(reasoning, 'reasoning'));
assert.equal(reasoning.tagName, 'DETAILS');
assert.equal(reasoning.children[0].textContent, expectedReasoningSummary);
assert.equal(reasoning.children[0].textContent.indexOf('\n'), -1);
assert.ok(reasoning.children[0].textContent.indexOf('第二步：') !== -1);
assert.equal(reasoning.children[1].children[0].textContent, fixture.reasoning);
assert.equal(v.children[2].textContent, fixture.assistantContent);
assert.equal(v.children[2].textContent.indexOf('<img') === -1, true);
assert.equal(allNodes(v).filter(function (n) { return hasClass(n, 'tool-group'); }).length, 0);

// matched tool/call + tool/result: one folded group; description preferred in
// the summary; full description + raw args + raw result in the expanded body.
let okGroups = groups.filter(function (g) { return g.attrs['data-call-id'] === 'call-ok'; });
assert.equal(okGroups.length, 1);
let group = okGroups[0];
assert.equal(group.attrs['data-state'], 'ok');
assert.equal(group.attrs['data-log-seq'], '3');
assert.equal(group.attrs['data-result-seq'], '4');
assert.equal(group.attrs['data-tool-name'], 'read_file');
assert.equal(group.children.length, 2);
assert.equal(group.children[0].tagName, 'SUMMARY');
assert.equal(group.children[0].textContent, expectedOkSummary);
assert.equal(group.children[0].textContent.indexOf('\n'), -1);
assert.equal(group.children[0].textContent.indexOf(fixture.okArgs), -1);
let groupNodes = allNodes(group);
let argsPre = groupNodes.filter(function (n) { return hasClass(n, 'tool-args'); })[0];
let resultPre = groupNodes.filter(function (n) { return hasClass(n, 'tool-result-text'); })[0];
let descPre = groupNodes.filter(function (n) { return hasClass(n, 'tool-description-text'); })[0];
assert.ok(descPre, 'expanded group must contain the operation description section');
assert.equal(descPre.textContent, fixture.description);
assert.equal(argsPre.textContent, JSON.stringify(JSON.parse(fixture.okArgs), null, 2));
assert.equal(resultPre.textContent, fixture.toolResult);
assert.equal(resultPre.textContent.indexOf('Purpose:') === 0, true);
let labels = groupNodes.filter(function (n) { return hasClass(n, 'tool-section-label'); }).map(function (n) { return n.textContent; });
assert.deepEqual(labels, [i18n.t('tool.description'), i18n.t('tool.args'), i18n.t('tool.result')]);
assert.equal(topBySeq(4), undefined);
assert.equal(groups.filter(function (g) { return g.attrs['data-call-id'] === 'call-declared-only'; }).length, 0);

// legacy arguments without description: old argument summary, no undefined,
// and the description section shows the localized "no description" placeholder.
let errGroup = groups.filter(function (g) { return g.attrs['data-call-id'] === 'call-err'; })[0];
assert.equal(errGroup.attrs['data-state'], 'error');
assert.equal(errGroup.children[0].textContent, expectedErrSummary);
let errDesc = allNodes(errGroup).filter(function (n) { return hasClass(n, 'tool-description-text'); })[0];
assert.equal(errDesc.textContent, i18n.t('tool.no_description'));
assert.ok(hasClass(errDesc, 'tool-pending'));
let errPre = allNodes(errGroup).filter(function (n) { return hasClass(n, 'tool-result-text'); })[0];
assert.equal(errPre.textContent, fixture.errorResult);
assert.ok(hasClass(errPre, 'tool-error'));
let errLabels = allNodes(errGroup).filter(function (n) { return hasClass(n, 'tool-section-label'); }).map(function (n) { return n.textContent; });
assert.equal(errLabels[2], i18n.t('tool.result') + ' · ' + i18n.t('tool.state.error'));
assert.equal(errGroup.textContent.indexOf('undefined'), -1);

// assistant without reasoning gets no reasoning block
let plain = topBySeq(7);
assert.ok(plain && plain.tagName === 'ARTICLE');
assert.equal(allNodes(plain).filter(function (n) { return hasClass(n, 'reasoning'); }).length, 0);
assert.equal(plain.children[1].textContent, fixture.finishedText);

// orphan tool/call: folded, visibly unfinished, legacy summary kept
let unfinished = topBySeq(8);
assert.ok(unfinished && hasClass(unfinished, 'tool-group'));
assert.equal(unfinished.attrs['data-state'], 'unfinished');
assert.equal(unfinished.children[0].textContent, expectedUnfinishedSummary);
let pendingPre = allNodes(unfinished).filter(function (n) { return hasClass(n, 'tool-result-text'); })[0];
assert.equal(pendingPre.textContent, i18n.t('tool.no_result_text'));

// orphan tool/result: folded, visibly unmatched, content still readable
let orphan = topBySeq(9);
assert.ok(orphan && hasClass(orphan, 'tool-group'));
assert.equal(orphan.attrs['data-state'], 'orphan-result');
assert.equal(orphan.children[0].textContent, expectedOrphanSummary);
assert.ok(orphan.textContent.indexOf('ghost_tool') !== -1);
assert.ok(orphan.textContent.indexOf(fixture.orphanText) !== -1);
assert.equal(allNodes(orphan).filter(function (n) { return hasClass(n, 'tool-description-text'); }).length, 0);
let orphanArgs = allNodes(orphan).filter(function (n) { return hasClass(n, 'tool-args'); })[0];
assert.equal(orphanArgs.textContent, i18n.t('tool.no_call_text'));

// unknown tool keeps its raw name; long description is ellipsized in the
// summary only, and the expanded description is the complete original.
let longGroup = topBySeq(10);
assert.equal(longGroup.children[0].textContent, expectedLongSummary);
assert.equal(longGroup.children[0].textContent.indexOf('\n'), -1);
let longDesc = allNodes(longGroup).filter(function (n) { return hasClass(n, 'tool-description-text'); })[0];
assert.equal(longDesc.textContent, fixture.longDescription);
let longPre = allNodes(longGroup).filter(function (n) { return hasClass(n, 'tool-result-text'); })[0];
assert.ok(longPre.textContent.length < fixture.longResult.length);
assert.ok(longPre.textContent.endsWith(i18n.t('truncate.notice')));
let longLabels = allNodes(longGroup).filter(function (n) { return hasClass(n, 'tool-section-label'); }).map(function (n) { return n.textContent; });
assert.ok(longLabels.indexOf(i18n.t('tool.result_truncated', { count: num(fixture.longResult.length) })) !== -1);

// reasoning-only assistant: folded reasoning with no empty-content placeholder
let onlyReasoning = topBySeq(12);
assert.ok(onlyReasoning && onlyReasoning.tagName === 'ARTICLE');
assert.equal(onlyReasoning.children.length, 2);
assert.equal(onlyReasoning.children[1].children[1].children[0].textContent, fixture.reasoningOnly);
assert.equal(onlyReasoning.textContent.indexOf(i18n.t('msg.empty')), -1);

// empty assistant step (only tool_calls) renders no hollow card
assert.equal(topBySeq(13), undefined);

// unknown future log type survives, folded, instead of being silently dropped
let unknown = topBySeq(14);
assert.ok(unknown && unknown.tagName === 'DETAILS' && hasClass(unknown, 'log-raw'));
assert.equal(unknown.children[0].textContent, i18n.t('log.unknown_type', { type: 'future/audit' }) + ' · ' + i18n.t('log.seq', { seq: num(14) }));

// textContent only: HTML-looking content never becomes elements
assert.equal(allNodes(frag).filter(function (n) {
  return ['IMG', 'SCRIPT', 'B'].indexOf(n.tagName) !== -1;
}).length, 0);

// seq sorting is defensive and nil/empty inputs are safe
const reversed = mote.renderEntries(entries.slice().reverse());
assert.deepEqual(reversed.children.map(function (n) { return n.attrs['data-log-seq']; }), fixture.expectedTopSeqs);
assert.equal(mote.renderEntries([]).children.length, 0);
assert.equal(mote.renderEntries(null).children.length, 0);
assert.equal(mote.renderEntries(undefined).children.length, 0);

// ---- language switch through the shared i18n engine + app listener --------
const select = new FakeNode('select');
const sendBtn = new FakeNode('button');
const messagesBox = new FakeNode('div');
mote.els.statsBar = new FakeNode('footer');
mote.els.statActivity = new FakeNode('span');
mote.els.statTokens = new FakeNode('span');
mote.els.statTotal = new FakeNode('span');
mote.els.statContext = new FakeNode('span');
mote.els.statTokensItem = new FakeNode('span');
mote.els.statTotalItem = new FakeNode('span');
mote.els.statContextItem = new FakeNode('span');
mote.els.langSelect = select;
mote.els.sendBtn = sendBtn;
mote.els.messages = messagesBox;
sendBtn.textContent = i18n.t('send');
mote.state.currentId = 'fixture-session';
mote.state.entries = entries;
mote.renderStats();
assert.equal(mote.els.statsBar.hidden, false);
assert.equal(mote.els.statActivity.textContent, i18n.t('stats.activity', { turns: '1', steps: '4' }) + ' · ' + i18n.t('stats.speed', { rate: '20' }));
const initialActivity = mote.els.statActivity.textContent;
assert.equal(mote.els.statTokens.textContent, i18n.t('stats.tokens', { tokens: '200' }) + ' · ' + i18n.t('stats.cache_hit', { percent: '45' }));
assert.equal(mote.els.statTotal.textContent, i18n.t('stats.total', { tokens: '250' }));
assert.equal(mote.els.statContext.textContent, i18n.t('stats.context', { tokens: i18n.t('stats.tokens', { tokens: '80' }) }));
assert.equal(mote.els.statTokensItem.hidden, false);
assert.equal(mote.els.statTotalItem.hidden, false);
assert.equal(mote.els.statContextItem.hidden, false);
mote.setupLanguage();
assert.equal(select.children.length, 12);
assert.deepEqual(select.children.map(function (o) { return o.value; }), i18n.languages.map(function (l) { return l.code; }));
assert.deepEqual(select.children.map(function (o) { return o.textContent; }), i18n.languages.map(function (l) { return l.name; }));
assert.equal(select.value, fixture.locale);
assert.equal(sendBtn.textContent, i18n.t('send'));
const beforeSend = sendBtn.textContent;

const beforeSummary = expectedReasoningSummary;
const switched = i18n.setLanguage(fixture.switchTo);
assert.equal(switched, fixture.switchTo);
assert.equal(i18n.getLanguage(), fixture.switchTo);
assert.equal(select.value, fixture.switchTo);
assert.equal(sendBtn.textContent, i18n.t('send'));
assert.notEqual(sendBtn.textContent, beforeSend);
assert.equal(documentElement.lang, fixture.switchTo);
assert.equal(documentElement.attrs.lang, fixture.switchTo);
assert.equal(storage['mote.locale'], fixture.switchTo);
assert.equal(Object.keys(storage).length, 1);
assert.ok(replacedUrls[replacedUrls.length - 1].indexOf('lang=' + encodeURIComponent(fixture.switchTo)) !== -1);

// The app's i18n.onChange subscription redrew the messages in place.
assert.equal(messagesBox.children.length, fixture.expectedTopSeqs.length);
assert.deepEqual(messagesBox.children.map(function (n) { return n.attrs['data-log-seq']; }), fixture.expectedTopSeqs);
const redrawnAssistant = messagesBox.children.filter(function (n) { return n.attrs['data-log-seq'] === '2'; })[0];
assert.equal(redrawnAssistant.children[1].children[0].textContent, i18n.t('reasoning.summary', { preview: flattenedReasoning }));
assert.notEqual(redrawnAssistant.children[1].children[0].textContent, beforeSummary);
const redrawnOk = messagesBox.children.filter(function (n) { return n.attrs['data-call-id'] === 'call-ok'; })[0];
assert.equal(redrawnOk.children[0].textContent, i18n.t('tool.summary', { tool: i18n.t('tool.name.read_file'), description: collapsedDescription }));
assert.notEqual(redrawnOk.children[0].textContent, expectedOkSummary);
assert.equal(mote.els.statActivity.textContent, i18n.t('stats.activity', { turns: '1', steps: '4' }) + ' · ' + i18n.t('stats.speed', { rate: '20' }));
assert.notEqual(mote.els.statActivity.textContent, initialActivity);
assert.equal(mote.els.statTokens.textContent, i18n.t('stats.tokens', { tokens: '200' }) + ' · ' + i18n.t('stats.cache_hit', { percent: '45' }));
assert.equal(mote.els.statTotal.textContent, i18n.t('stats.total', { tokens: '250' }));
assert.equal(mote.els.statContext.textContent, i18n.t('stats.context', { tokens: i18n.t('stats.tokens', { tokens: '80' }) }));

console.log(JSON.stringify({ ok: true, locale: fixture.locale, switchedTo: fixture.switchTo, topLevel: top.length, groups: groups.length }));
`
