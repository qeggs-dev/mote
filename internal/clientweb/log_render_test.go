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
		"summary.textContent = '思维链 · '",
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
		"callLabel.textContent = callEntry ? '调用参数' : '调用';",
		"resultLabel.textContent = '结果'",
		"argsPre.textContent = argsRaw === '' ? '（无参数）' : prettyArgs(argsRaw);",
		"resultPre.textContent = truncate(contentText, MAX_TOOL_TEXT);",
		"（未收到结果）",
		"（无对应调用）",
		"未完成",
		"无对应调用",
		"已截断",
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
	fixtureToolArgs          = "{\"path\":\"notes.txt\",\"encoding\":\"utf-8\"}"
	fixtureToolResult        = "第一行\n第二行 <script>alert(1)</script>\n"
	fixtureErrorResult       = "permission denied\n"
	fixtureAssistantContent  = "我先读一下。"
	fixtureUserText          = "请看 <b>notes.txt</b>\n第二行"
	fixtureLongResultUnit    = "行数据 "
	fixtureLongResultRepeats = 6000
)

func renderFixtureEntries() []sessionlog.Entry {
	longResult := strings.Repeat(fixtureLongResultUnit, fixtureLongResultRepeats)
	return []sessionlog.Entry{
		testLogEntry(1, sessionlog.TypeUser, sessionlog.UserMessageData{Text: fixtureUserText}),
		testLogEntry(2, sessionlog.TypeAssistant, sessionlog.AssistantMessageData{
			Content:   fixtureAssistantContent,
			Reasoning: fixtureReasoning,
			ToolCalls: []llm.ToolCall{
				{ID: "call-ok", Name: "read_file", Arguments: fixtureToolArgs},
				{ID: "call-declared-only", Name: "not_logged", Arguments: "{}"},
			},
		}),
		testLogEntry(3, sessionlog.TypeToolCall, sessionlog.ToolCallData{CallID: "call-ok", Name: "read_file", Arguments: fixtureToolArgs}),
		testLogEntry(4, sessionlog.TypeToolResult, sessionlog.ToolResultData{CallID: "call-ok", Name: "read_file", Content: fixtureToolResult}),
		testLogEntry(5, sessionlog.TypeToolCall, sessionlog.ToolCallData{CallID: "call-err", Name: "write_file", Arguments: "{\"path\":\"bad.txt\"}"}),
		testLogEntry(6, sessionlog.TypeToolResult, sessionlog.ToolResultData{CallID: "call-err", Name: "write_file", Content: fixtureErrorResult, IsError: true}),
		testLogEntry(7, sessionlog.TypeAssistant, sessionlog.AssistantMessageData{Content: "完成"}),
		testLogEntry(8, sessionlog.TypeToolCall, sessionlog.ToolCallData{CallID: "call-orphan", Name: "shell", Arguments: "{\"cmd\":\"ls\"}"}),
		testLogEntry(9, sessionlog.TypeToolResult, sessionlog.ToolResultData{CallID: "ghost", Name: "ghost_tool", Content: "孤儿结果"}),
		testLogEntry(10, sessionlog.TypeToolCall, sessionlog.ToolCallData{CallID: "call-long", Name: "big", Arguments: "{\"a\":1}"}),
		testLogEntry(11, sessionlog.TypeToolResult, sessionlog.ToolResultData{CallID: "call-long", Name: "big", Content: longResult}),
		testLogEntry(12, sessionlog.TypeAssistant, sessionlog.AssistantMessageData{Reasoning: fixtureReasoningOnly}),
		testLogEntry(13, sessionlog.TypeAssistant, sessionlog.AssistantMessageData{ToolCalls: []llm.ToolCall{{ID: "call-untracked", Name: "x"}}}),
		testLogEntry(14, sessionlog.Type("future/audit"), map[string]any{"k": "v"}),
	}
}

// TestRenderedSessionLogDOM executes the real app.js renderEntries against a
// minimal DOM shim in Node (skipped when node is unavailable) and asserts the
// audit-relevant structure: folded tool pairs, folded exact reasoning, orphan
// labels, sequence ordering, truncation notice and textContent-only text.
func TestRenderedSessionLogDOM(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available; source-level render assertions already ran")
	}
	entries := renderFixtureEntries()
	longResult := strings.Repeat(fixtureLongResultUnit, fixtureLongResultRepeats)
	fixture := map[string]any{
		"entries":            entries,
		"expectedTopSeqs":    []string{"1", "2", "3", "5", "7", "8", "9", "10", "12", "14"},
		"expectedGroupCount": 5,
		"userText":           fixtureUserText,
		"reasoning":          fixtureReasoning,
		"reasoningOnly":      fixtureReasoningOnly,
		"assistantContent":   fixtureAssistantContent,
		"toolArgs":           fixtureToolArgs,
		"toolResult":         fixtureToolResult,
		"errorResult":        fixtureErrorResult,
		"longResult":         longResult,
	}
	fixtureJSON, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	appPath, err := filepath.Abs(filepath.Join("assets", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	fixturePath := filepath.Join(dir, "fixture.json")
	if err := os.WriteFile(fixturePath, fixtureJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	harnessPath := filepath.Join(dir, "harness.js")
	if err := os.WriteFile(harnessPath, []byte(renderDOMHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, harnessPath, appPath, fixturePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node DOM harness failed: %v\n%s", err, out)
	}
	t.Logf("node DOM harness: %s", strings.TrimSpace(string(out)))
}

// renderDOMHarness is a deliberately tiny DOM shim: enough element anatomy for
// app.js's createElement/textContent renderer and nothing that parses HTML.
const renderDOMHarness = `'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const appPath = process.argv[2];
const fixture = JSON.parse(fs.readFileSync(process.argv[3], 'utf8'));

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
    this.classList = new ClassList(this);
  }
  set textContent(value) {
    this._text = value === undefined || value === null ? '' : String(value);
    this.children = [];
  }
  get textContent() {
    return this._text + this.children.map(function (child) { return child.textContent; }).join('');
  }
  appendChild(child) { this.children.push(child); return child; }
  setAttribute(name, value) { this.attrs[String(name)] = String(value); }
  getAttribute(name) { return Object.prototype.hasOwnProperty.call(this.attrs, name) ? this.attrs[name] : null; }
  addEventListener() {}
  focus() {}
  blur() {}
  select() {}
}

globalThis.document = {
  readyState: 'loading',
  activeElement: null,
  createElement(tag) { return new FakeNode(tag); },
  createTextNode(text) { const node = new FakeNode('#text'); node._text = String(text); return node; },
  createDocumentFragment() { return new FakeNode('#fragment'); },
  getElementById() { return null; },
  addEventListener() {},
  querySelector() { return null; }
};

let source = fs.readFileSync(appPath, 'utf8');
const closing = source.lastIndexOf('})();');
assert.ok(closing > 0, 'app.js must close its IIFE');
source = source.slice(0, closing) +
  "\nglobalThis.__moteRender = { renderEntries: renderEntries, normalizeEntries: normalizeEntries };\n" +
  source.slice(closing);
vm.runInThisContext(source, { filename: 'app.js' });

const render = globalThis.__moteRender;
assert.equal(typeof render.renderEntries, 'function');

const entries = fixture.entries;
const frag = render.renderEntries(entries);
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

// user message
let v = topBySeq(1);
assert.ok(v && v.tagName === 'ARTICLE' && hasClass(v, 'role-user'));
assert.ok(v.textContent.indexOf(fixture.userText) !== -1);

// assistant message: folded reasoning before plain content, no duplicate tool cards
v = topBySeq(2);
assert.ok(v && v.tagName === 'ARTICLE');
assert.equal(v.children.length, 3);
assert.ok(hasClass(v.children[1], 'reasoning'));
const reasoning = v.children[1];
assert.equal(reasoning.tagName, 'DETAILS');
assert.ok(reasoning.children[0].textContent.indexOf('思维链') === 0);
assert.equal(reasoning.children[1].children[0].textContent, fixture.reasoning);
assert.equal(v.children[2].textContent, fixture.assistantContent);
assert.equal(v.children[2].textContent.indexOf('<img') === -1, true);
assert.equal(allNodes(v).filter(function (n) { return hasClass(n, 'tool-group'); }).length, 0);

// matched tool/call + tool/result: one folded group holding both halves
let okGroups = groups.filter(function (g) { return g.attrs['data-call-id'] === 'call-ok'; });
assert.equal(okGroups.length, 1);
let group = okGroups[0];
assert.equal(group.attrs['data-state'], 'ok');
assert.equal(group.attrs['data-log-seq'], '3');
assert.equal(group.attrs['data-result-seq'], '4');
assert.equal(group.children.length, 2);
assert.equal(group.children[0].tagName, 'SUMMARY');
assert.ok(group.children[0].textContent.indexOf('工具调用') === 0);
assert.ok(group.children[0].textContent.indexOf('read_file') !== -1);
let groupNodes = allNodes(group);
let argsPre = groupNodes.filter(function (n) { return hasClass(n, 'tool-args'); })[0];
let resultPre = groupNodes.filter(function (n) { return hasClass(n, 'tool-result-text'); })[0];
assert.equal(argsPre.textContent, JSON.stringify(JSON.parse(fixture.toolArgs), null, 2));
assert.equal(resultPre.textContent, fixture.toolResult);
assert.equal(group.textContent.indexOf(fixture.toolResult) !== -1, true);
assert.equal(topBySeq(4), undefined);
assert.equal(groups.filter(function (g) { return g.attrs['data-call-id'] === 'call-declared-only'; }).length, 0);

// error state: plain error text, group still single and folded
let errGroup = groups.filter(function (g) { return g.attrs['data-call-id'] === 'call-err'; })[0];
assert.equal(errGroup.attrs['data-state'], 'error');
assert.ok(errGroup.children[0].textContent.indexOf('错误') !== -1);
let errPre = allNodes(errGroup).filter(function (n) { return hasClass(n, 'tool-result-text'); })[0];
assert.equal(errPre.textContent, fixture.errorResult);
assert.ok(hasClass(errPre, 'tool-error'));

// assistant without reasoning gets no reasoning block
let plain = topBySeq(7);
assert.ok(plain && plain.tagName === 'ARTICLE');
assert.equal(allNodes(plain).filter(function (n) { return hasClass(n, 'reasoning'); }).length, 0);
assert.equal(plain.children[1].textContent, '完成');

// orphan tool/call: folded, visibly unfinished
let unfinished = topBySeq(8);
assert.ok(unfinished && hasClass(unfinished, 'tool-group'));
assert.equal(unfinished.attrs['data-state'], 'unfinished');
assert.ok(unfinished.children[0].textContent.indexOf('未完成') !== -1);
let pendingPre = allNodes(unfinished).filter(function (n) { return hasClass(n, 'tool-result-text'); })[0];
assert.equal(pendingPre.textContent, '（未收到结果）');

// orphan tool/result: folded, visibly unmatched, content still readable
let orphan = topBySeq(9);
assert.ok(orphan && hasClass(orphan, 'tool-group'));
assert.equal(orphan.attrs['data-state'], 'orphan-result');
assert.ok(orphan.children[0].textContent.indexOf('无对应调用') !== -1);
assert.ok(orphan.textContent.indexOf('ghost_tool') !== -1);
assert.ok(orphan.textContent.indexOf('孤儿结果') !== -1);
let orphanArgs = allNodes(orphan).filter(function (n) { return hasClass(n, 'tool-args'); })[0];
assert.equal(orphanArgs.textContent, '（无对应调用）');

// long result: explicit truncation notice, bounded text
let longGroup = topBySeq(10);
let longPre = allNodes(longGroup).filter(function (n) { return hasClass(n, 'tool-result-text'); })[0];
assert.ok(longPre.textContent.length < fixture.longResult.length);
assert.ok(longPre.textContent.endsWith('（内容过长，已截断）'));
let labels = allNodes(longGroup).filter(function (n) { return hasClass(n, 'tool-section-label'); }).map(function (n) { return n.textContent; }).join('|');
assert.ok(labels.indexOf('已截断') !== -1);

// reasoning-only assistant: folded reasoning with no empty-content placeholder
let onlyReasoning = topBySeq(12);
assert.ok(onlyReasoning && onlyReasoning.tagName === 'ARTICLE');
assert.equal(onlyReasoning.children.length, 2);
assert.equal(onlyReasoning.children[1].children[1].children[0].textContent, fixture.reasoningOnly);
assert.equal(onlyReasoning.textContent.indexOf('（空消息）'), -1);

// empty assistant step (only tool_calls) renders no hollow card
assert.equal(topBySeq(13), undefined);

// unknown future log type survives, folded, instead of being silently dropped
let unknown = topBySeq(14);
assert.ok(unknown && unknown.tagName === 'DETAILS' && hasClass(unknown, 'log-raw'));
assert.ok(unknown.textContent.indexOf('future/audit') !== -1);

// textContent only: HTML-looking content never becomes elements
assert.equal(allNodes(frag).filter(function (n) {
  return ['IMG', 'SCRIPT', 'B'].indexOf(n.tagName) !== -1;
}).length, 0);

// seq sorting is defensive and nil/empty inputs are safe
const reversed = render.renderEntries(entries.slice().reverse());
assert.deepEqual(reversed.children.map(function (n) { return n.attrs['data-log-seq']; }), fixture.expectedTopSeqs);
assert.equal(render.renderEntries([]).children.length, 0);
assert.equal(render.renderEntries(null).children.length, 0);
assert.equal(render.renderEntries(undefined).children.length, 0);

console.log(JSON.stringify({ ok: true, topLevel: top.length, groups: groups.length, details: allDetails().length }));
`
