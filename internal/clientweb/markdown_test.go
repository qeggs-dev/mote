package clientweb

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMarkdownRendererRuntime runs the real app.js Markdown renderer against a
// tiny DOM shim in Node (skipped when node is unavailable). It covers common
// syntax, nested/unclosed input, raw HTML and unsafe links.
func TestMarkdownRendererRuntime(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available; static Markdown checks already ran")
	}
	appPath, err := filepath.Abs(filepath.Join("assets", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	harnessPath := filepath.Join(t.TempDir(), "markdown_harness.js")
	if err := os.WriteFile(harnessPath, []byte(markdownDOMHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, harnessPath, appPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node markdown harness failed: %v\n%s", err, out)
	}
	t.Logf("node markdown harness: %s", strings.TrimSpace(string(out)))
}

// TestMarkdownStaticContracts pins the safe-rendering contract: assistant
// Markdown uses DOM construction, user text stays literal except explicit quote
// lines (also built only from text nodes), reasoning stays textContent, and the
// CSS uses theme tokens with scrollable code blocks.
func TestMarkdownStaticContracts(t *testing.T) {
	for _, want := range []string{
		"function renderMarkdownInto(container, source)",
		"function markdownSafeUrl(raw)",
		"appendMarkdownInline(linkEl, parsedLink.label, { allowLinks: false, budget: budget }, depth + 1);",
		"linkEl.setAttribute('href', safeLink);",
		"linkEl.setAttribute('target', '_blank');",
		"linkEl.setAttribute('rel', 'noopener noreferrer');",
		"document.createTextNode(",
		"body.className = 'msg-content md';",
		"renderMarkdownInto(body, content);",
		"renderMarkdownInto(liveDom.content, live.content);",
		"content.className = 'msg-content live-content md';",
		"pre.textContent = reasoning;",
		"appendUserQuoteContent(body, text);",
		"body.textContent = text;",
		"quote.className = 'md-user-quote';",
		"quote.appendChild(document.createTextNode(quoteTextOf(source.slice(range.start, range.end))));",
		"markdownSafeUrl",
	} {
		if !strings.Contains(appJS, want) {
			t.Errorf("app.js missing Markdown safety contract %q", want)
		}
	}
	// Assistant Markdown is the only path that interprets Markdown/HTML. User
	// bubbles may build literal blockquote elements from explicit quote lines,
	// but only through textContent/createTextNode; raw HTML/markdown stays text.
	for _, banned := range []string{
		"document.createElement('img')", "document.createElement('script')",
		"document.createElement('iframe')", "document.createElement('style')",
	} {
		if strings.Contains(appJS, banned) {
			t.Errorf("app.js must not create raw HTML elements: found %q", banned)
		}
	}
	for _, want := range []string{
		".msg-content.md { white-space: normal; }",
		".md p { margin:",
		".md h1, .md h2, .md h3, .md h4, .md h5, .md h6 {",
		".md strong {", ".md em {", ".md del {", ".md a {",
		".md code {",
		".md .md-code-block {",
		".md .md-code-head {",
		".md .md-code-block pre {",
		"overflow: auto; white-space: pre;",
		".md ul, .md ol {",
		".md blockquote {",
		".md hr {",
		".md li.md-task-item {",
		".md .md-task {",
		"border-inline-start: 3px solid var(--line-strong);",
		"color: var(--accent);",
	} {
		if !strings.Contains(appCSS, want) {
			t.Errorf("app.css missing Markdown style %q", want)
		}
	}
}

// TestRichRenderStaticContracts pins the allowlist sanitizer, table, and math
// contracts and ensures the WebUI never depends on a runtime CDN.
func TestRichRenderStaticContracts(t *testing.T) {
	for _, want := range []string{
		"function markdownParseHtmlTagAt(text, start)",
		"function markdownCreateHtmlElement(name, attrs, options)",
		"function markdownApplySafeStyle(el, raw)",
		"var MD_HTML_DROP = markdownNameSet(",
		"var MD_SAFE_STYLE_PROPS =",
		"function markdownMatchTableAt(lines, i)",
		"function appendMarkdownTable(parent, block)",
		"function markdownMatchMathBlock(lines, i)",
		"function appendMarkdownMath(parent, tex, display)",
		"output: 'mathml'",
		"throwOnError: true",
		"trust: false",
		"markdownDecodeEntities",
	} {
		if !strings.Contains(appJS, want) {
			t.Errorf("app.js missing rich-render contract %q", want)
		}
	}
	for _, want := range []string{
		".md .md-table-wrap {",
		".md .md-table th, .md .md-table td {",
		".md .md-table .md-align-center { text-align: center; }",
		".md .md-table .md-align-right { text-align: right; }",
		".md .md-math-display {",
		"overflow-x: auto;",
		".md details > summary {",
		".md mark {",
	} {
		if !strings.Contains(appCSS, want) {
			t.Errorf("app.css missing rich-render style %q", want)
		}
	}
	// Everything is embedded and same-origin: no runtime CDN dependency.
	for name, asset := range map[string]string{"app.js": appJS, "app.css": appCSS, "i18n.js": i18nJS, "page.html": pageHTML} {
		for _, host := range []string{"cdn.jsdelivr.net", "unpkg.com", "cdnjs.cloudflare.com", "fonts.googleapis.com", "fonts.gstatic.com", "code.jquery.com", "cdn.katex.org"} {
			if strings.Contains(asset, host) {
				t.Errorf("%s references external CDN host %q", name, host)
			}
		}
	}
	if !strings.Contains(pageHTML, `<script defer src="/assets/vendor/katex.min.js"></script>`) {
		t.Error("page.html must load the vendored KaTeX runtime")
	}
	// Raw model HTML must never be handed to an HTML sink; safety comes from
	// rebuilding allowlisted nodes and CSSOM style assignment.
	for _, banned := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write"} {
		if strings.Contains(appJS, banned) {
			t.Errorf("app.js must not use %q", banned)
		}
	}
	// CSP must stay strict: inline styles are applied through CSSOM instead of
	// style-src 'unsafe-inline'.
	for _, weak := range []string{"unsafe-inline", "unsafe-eval"} {
		if strings.Contains(contentSecurityPolicy, weak) {
			t.Errorf("CSP unexpectedly contains %q: %s", weak, contentSecurityPolicy)
		}
	}
}

// TestVendoredKatexRuntime checks the offline KaTeX asset and its MIT license
// are present in the embedded WebUI.
func TestVendoredKatexRuntime(t *testing.T) {
	if len(katexJS) < 200000 {
		t.Fatalf("vendored katex.min.js is suspiciously small: %d bytes", len(katexJS))
	}
	if !strings.Contains(katexJS, "0.19.1") {
		t.Error("vendored katex.min.js does not report version 0.19.1")
	}
	for _, want := range []string{"The MIT License", "Khan Academy", "Permission is hereby granted"} {
		if !strings.Contains(katexLicense, want) {
			t.Errorf("vendored KaTeX license missing %q", want)
		}
	}
}

// markdownDOMHarness is a minimal, non-parsing DOM shim.
// Every assertion below inspects the element tree built by the real app.js renderer.
const markdownDOMHarness = `
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');

const TICK = String.fromCharCode(96);
const appPath = process.argv[2];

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
    this.disabled = false;
    this.checked = false;
    this.value = '';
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
      const items = child.children.slice();
      for (let i = 0; i < items.length; i++) { this.children.push(items[i]); }
      child.children = [];
      return child;
    }
    this.children.push(child);
    return child;
  }
  setAttribute(name, value) { this.attrs[String(name)] = String(value); if (name === 'checked') { this.checked = true; } }
  getAttribute(name) { return Object.prototype.hasOwnProperty.call(this.attrs, name) ? this.attrs[name] : null; }
  toggleAttribute(name, force) {
    if (force === undefined) { force = !Object.prototype.hasOwnProperty.call(this.attrs, name); }
    if (force) { this.attrs[String(name)] = ''; if (name === 'open') { this.open = true; } }
    else { delete this.attrs[String(name)]; if (name === 'open') { this.open = false; } }
    return force;
  }
  addEventListener() {}
  focus() {}
  blur() {}
}

const documentElement = new FakeNode('html');
const document = {
  readyState: 'loading',
  activeElement: null,
  compatMode: 'CSS1Compat',
  documentElement: documentElement,
  body: new FakeNode('body'),
  createElement(tag) { return new FakeNode(tag); },
  createElementNS(namespace, tag) { return new FakeNode(tag); },
  createTextNode(text) { const n = new FakeNode('#text'); n._text = String(text); return n; },
  createDocumentFragment() { return new FakeNode('#fragment'); },
  getElementById() { return null; },
  addEventListener() {},
  querySelectorAll() { return []; },
  querySelector() { return null; }
};
const sandbox = {
  document: document,
  console: console,
  Promise: Promise,
  Date: Date,
  Intl: Intl,
  setTimeout: setTimeout,
  clearTimeout: clearTimeout
};
sandbox.window = sandbox;
vm.createContext(sandbox);
let source = fs.readFileSync(appPath, 'utf8');
const closing = source.lastIndexOf('})();');
assert.ok(closing > 0, 'app.js must close its IIFE');
const exportLine = '\nglobalThis.__md = { renderMarkdownInto: renderMarkdownInto, parseMarkdownBlocks: parseMarkdownBlocks };\n';
source = source.slice(0, closing) + exportLine + source.slice(closing);
const katexSource = fs.readFileSync(path.join(path.dirname(appPath), 'vendor', 'katex.min.js'), 'utf8');
vm.runInContext(katexSource, sandbox, { filename: 'katex.min.js' });
assert.equal(typeof sandbox.katex, 'object', 'vendored KaTeX must load into the sandbox');
vm.runInContext(source, sandbox, { filename: 'app.js' });
const md = sandbox.__md;
assert.equal(typeof md.renderMarkdownInto, 'function');
assert.equal(typeof md.parseMarkdownBlocks, 'function');

function render(src) {
  const root = new FakeNode('div');
  md.renderMarkdownInto(root, src);
  return root;
}
function allNodes(root) {
  const out = [];
  (function walk(n) {
    out.push(n);
    for (let i = 0; i < n.children.length; i++) { walk(n.children[i]); }
  })(root);
  return out;
}
function tags(root, tag) { return allNodes(root).filter(function (n) { return n.tagName === tag; }); }
function hasClass(node, name) { return !!node && node.classList.contains(name); }
function findClass(root, name) { return allNodes(root).filter(function (n) { return hasClass(n, name); })[0] || null; }
function text(root) { return root.textContent; }
function hrefs(root) { return tags(root, 'A').map(function (a) { return a.getAttribute('href'); }); }
function assertSafeAnchor(a) {
  assert.equal(a.getAttribute('target'), '_blank');
  assert.equal(a.getAttribute('rel'), 'noopener noreferrer');
}

// 1. Headings, paragraphs, line breaks, emphasis, inline code and escapes.
let root = render('# H1\n\n###### H6\n\nPlain **bold** *em* _em2_ __bold2__ ~~del~~ and ' + TICK + 'code **not bold**' + TICK + '.\nline2\\*literal\\*');
assert.equal(tags(root, 'H1').length, 1);
assert.equal(tags(root, 'H1')[0].textContent, 'H1');
assert.equal(tags(root, 'H6').length, 1);
assert.equal(tags(root, 'H6')[0].textContent, 'H6');
const p1 = tags(root, 'P').filter(function (p) { return p.textContent.indexOf('Plain ') === 0; })[0];
assert.ok(p1, 'paragraph with inline Markdown missing');
assert.deepEqual(tags(p1, 'STRONG').map(function (n) { return n.textContent; }), ['bold', 'bold2']);
assert.deepEqual(tags(p1, 'EM').map(function (n) { return n.textContent; }), ['em', 'em2']);
assert.deepEqual(tags(p1, 'DEL').map(function (n) { return n.textContent; }), ['del']);
assert.equal(tags(p1, 'CODE').length, 1);
assert.equal(tags(p1, 'CODE')[0].textContent, 'code **not bold**');
assert.equal(tags(p1, 'CODE')[0].className, 'md-inline-code');
assert.equal(tags(p1, 'BR').length, 1, 'a single newline inside a paragraph becomes a line break');
assert.equal(p1.textContent, 'Plain bold em em2 bold2 del and code **not bold**.line2*literal*');

// 2. Nested emphasis forms.
root = render('***both*** and **bold *italic* tail** and *a **b** c*');
assert.equal(tags(root, 'STRONG').length, 3);
assert.equal(tags(root, 'EM').length, 3);
assert.equal(text(root), 'both and bold italic tail and a b c');

// 3. Unordered/ordered lists, nesting, ordered start and task checkboxes.
const listSrc = '- one\n  - nested a\n  - nested b\n- [x] done task\n- [ ] open task\n\n3. third\n4. fourth\n';
root = render(listSrc);
const uls = tags(root, 'UL');
const ols = tags(root, 'OL');
assert.equal(uls.length, 2, 'outer unordered list plus one nested list');
assert.equal(uls[0].children.length, 3, 'one, a completed task and an open task');
const firstLi = uls[0].children[0];
assert.equal(firstLi.tagName, 'LI');
assert.equal(firstLi.children[0].tagName, 'P');
assert.equal(firstLi.children[0].textContent, 'one');
assert.equal(firstLi.children[1].tagName, 'UL');
assert.equal(firstLi.children[1].children.length, 2);
assert.equal(firstLi.children[1].children[0].textContent, 'nested a');
assert.equal(firstLi.children[1].children[1].textContent, 'nested b');
const taskInputs = tags(root, 'INPUT');
assert.equal(taskInputs.length, 2);
assert.equal(taskInputs[0].getAttribute('type'), 'checkbox');
assert.equal(taskInputs[0].checked, true);
assert.equal(taskInputs[0].disabled, true);
assert.equal(taskInputs[1].checked, false);
assert.equal(taskInputs[1].disabled, true);
assert.ok(hasClass(uls[0].children[1], 'md-task-item'));
assert.equal(uls[0].children[1].textContent, 'done task');
assert.equal(uls[0].children[2].textContent, 'open task');
assert.ok(hasClass(uls[0].children[2], 'md-task-item'));
assert.equal(ols.length, 1);
assert.equal(ols[0].getAttribute('start'), '3');
assert.equal(ols[0].children.length, 2);
assert.equal(ols[0].children[1].textContent, 'fourth');

// 4. Blockquotes (nested) and horizontal rules.
root = render('> quoted **bold**\n> > deeper\n>\n> - item\n\n---\n\n***\n');
const quotes = tags(root, 'BLOCKQUOTE');
assert.equal(quotes.length, 2);
assert.equal(tags(quotes[0], 'STRONG').length, 1);
assert.equal(tags(quotes[1], 'P')[0].textContent, 'deeper');
assert.equal(tags(quotes[0], 'UL').length, 1);
assert.equal(tags(root, 'HR').length, 2);

// 5. Fenced code preserves indentation/newlines/lang and an unclosed fence.
const fence = TICK + TICK + TICK;
const codeSrc = 'before\n\n' + fence + 'go\nfunc main() {\n\tfmt.Println("hi") // **not bold**\n}\n' + fence + '\n\nafter\n\n~~~\nunclosed <b>tag</b>\n';
root = render(codeSrc);
assert.equal(tags(root, 'PRE').length, 2);
const codeBlocks = allNodes(root).filter(function (n) { return hasClass(n, 'md-code-block'); });
assert.equal(codeBlocks.length, 2);
assert.equal(findClass(codeBlocks[0], 'md-code-lang').textContent, 'go');
const codeTexts = tags(root, 'CODE');
assert.equal(codeTexts[0].textContent, 'func main() {\n\tfmt.Println("hi") // **not bold**\n}');
assert.equal(codeTexts[0].className, 'language-go');
assert.equal(findClass(codeBlocks[0], 'STRONG'), null, 'Markdown inside code blocks must stay literal');
assert.equal(codeTexts[1].textContent, 'unclosed <b>tag</b>\n', 'an unclosed fence keeps the trailing newline at end of input');
assert.equal(tags(root, 'B').length, 0);
assert.equal(codeBlocks[0].getAttribute('data-lang'), 'go');

// 6. Links, autolinks and scheme whitelist.
const linkSrc = '[ok](https://example.com/a?b=1&c=2) and <https://example.org/x> and https://bare.example/path. and [mail](mailto:me@example.com) and <mailto:you@example.com>\n\n'
  + '[bad](javascript:alert(1)) [bad2](JaVaScRiPt:alert(1)) [bad3](data:text/html,<script>alert(1)</script>) [bad4](vbscript:msgbox) [bad5](file:///etc/passwd) [rel](/relative) [proto](//evil.example/x) [ctl](java' + String.fromCharCode(9) + 'script:alert(1))';
root = render(linkSrc);
const links = tags(root, 'A');
assert.equal(links.length, 5, 'only http(s) and mailto targets become anchors');
assert.deepEqual(hrefs(root), [
  'https://example.com/a?b=1&c=2', 'https://example.org/x', 'https://bare.example/path',
  'mailto:me@example.com', 'mailto:you@example.com'
]);
for (let i = 0; i < links.length; i++) { assertSafeAnchor(links[i]); }
assert.equal(links[0].textContent, 'ok');
assert.equal(links[2].textContent, 'https://bare.example/path');
assert.equal(links[3].textContent, 'mail');
assert.ok(text(root).indexOf('javascript:alert(1)') !== -1);
assert.ok(text(root).indexOf('JaVaScRiPt:alert(1)') !== -1);
assert.ok(text(root).indexOf('data:text/html') !== -1);
assert.ok(text(root).indexOf('vbscript:msgbox') !== -1);
assert.ok(text(root).indexOf('file:///etc/passwd') !== -1);
assert.ok(text(root).indexOf('/relative') !== -1);
assert.ok(text(root).indexOf('//evil.example/x') !== -1);
assert.equal(text(root).indexOf('data:text/html,<script>alert(1)</script>') !== -1, true);

// 7. Raw HTML: allowlisted tags render, dangerous markup is stripped, styles are validated.
const htmlSrc = '<b>bold</b> <strong>strong</strong> <i>it</i> <em>em</em> <u>under</u> <s>strike</s> <del>del</del> <span title="tip" class="evil" id="bad" style="color: #c00; font-weight: 700; background-color: #ffeeaa; font-style: italic; text-decoration: underline" onclick="alert(1)">styled</span> <br> H<sub>2</sub>O x<sup>2</sup> <mark>mark</mark> <code>c</code> <font color="rgb(0, 128, 0)">green</font> <a href="https://safe.example/a?x=1&amp;y=2" target="_self" onclick="evil()">link</a>';
root = render(htmlSrc);
for (const tag of ['B', 'STRONG', 'I', 'EM', 'U', 'S', 'DEL', 'SPAN', 'BR', 'SUB', 'SUP', 'MARK', 'CODE', 'FONT', 'A']) {
  assert.equal(tags(root, tag).length, 1, 'allowlisted <' + tag.toLowerCase() + '> should render once');
}
const styledSpan = tags(root, 'SPAN')[0];
assert.equal(styledSpan.getAttribute('onclick'), null);
assert.equal(styledSpan.getAttribute('class'), null);
assert.equal(styledSpan.getAttribute('id'), null);
assert.equal(styledSpan.getAttribute('style'), null, 'styles go through CSSOM, not a style attribute');
assert.equal(styledSpan.style.color, '#c00');
assert.equal(styledSpan.style.backgroundColor, '#ffeeaa');
assert.equal(styledSpan.style.fontWeight, '700');
assert.equal(styledSpan.style.fontStyle, 'italic');
assert.equal(styledSpan.style.textDecoration, 'underline');
assert.equal(tags(root, 'FONT')[0].style.color, 'rgb(0, 128, 0)');
assert.equal(tags(root, 'FONT')[0].getAttribute('color'), null);
const htmlLink = tags(root, 'A')[0];
assert.equal(htmlLink.getAttribute('href'), 'https://safe.example/a?x=1&y=2');
assertSafeAnchor(htmlLink);
assert.equal(htmlLink.getAttribute('onclick'), null);
assert.ok(text(root).indexOf('H2O') !== -1 && text(root).indexOf('x2') !== -1);

root = render('<b>ok</b> <script>alert(1)</script> <iframe src="https://evil.example/"></iframe> <object data="x"></object> <embed src="x"> <style>body{display:none}</style> <img src=x onerror=alert(1)> <svg onload=alert(1)><circle></circle></svg> <span style="color: expression(alert(1)); background-color: url(https://evil.example/x); font-weight: 9999; position: fixed; width: 9999px">badstyle</span>');
assert.equal(tags(root, 'B').length, 1);
for (const tag of ['SCRIPT', 'IFRAME', 'OBJECT', 'EMBED', 'STYLE', 'IMG', 'SVG']) {
  assert.equal(tags(root, tag).length, 0, 'dangerous <' + tag.toLowerCase() + '> must not become an element');
}
assert.equal(text(root).indexOf('alert(1)'), -1, 'script/svg content must be dropped');
assert.equal(text(root).indexOf('display:none'), -1);
const badStyleSpans = tags(root, 'SPAN');
assert.equal(badStyleSpans.length, 1);
assert.equal(badStyleSpans[0].style.color, undefined);
assert.equal(badStyleSpans[0].style.backgroundColor, undefined);
assert.equal(badStyleSpans[0].style.fontWeight, undefined);
assert.equal(badStyleSpans[0].style.position, undefined);
assert.equal(badStyleSpans[0].style.width, undefined);

root = render('<a href="javascript:alert(1)">js-label</a> <a href="data:text/html,hi">data-label</a> <a href="vbscript:msgbox(1)">vb-label</a> <a href="https://ok.example/x">ok</a> <a href="mailto:me@example.com">mail</a>');
assert.deepEqual(hrefs(root), ['https://ok.example/x', 'mailto:me@example.com']);
for (const a of tags(root, 'A')) { assertSafeAnchor(a); }
assert.equal(text(root).indexOf('javascript:'), -1, 'unsafe href values are dropped');
assert.equal(text(root).indexOf('vbscript:'), -1);
assert.ok(text(root).indexOf('js-label') !== -1 && text(root).indexOf('data-label') !== -1 && text(root).indexOf('vb-label') !== -1, 'link text stays readable after the unsafe anchor is stripped');

root = render('<details open><summary>More</summary><b>inside</b></details>\n\n<ul><li>one</li><li>two <i>it</i></li></ul>\n\n<table><thead><tr><th>H</th></tr></thead><tbody><tr><td>D</td></tr></tbody></table>');
const htmlDetails = tags(root, 'DETAILS')[0];
assert.ok(htmlDetails, 'block details should render');
assert.equal(htmlDetails.open, true);
assert.equal(tags(root, 'SUMMARY')[0].textContent, 'More');
assert.equal(tags(root, 'LI').length, 2);
assert.equal(tags(root, 'UL').length, 1);
assert.equal(tags(root, 'TABLE').length, 1);
assert.equal(tags(root, 'TH')[0].textContent, 'H');
assert.equal(tags(root, 'TD')[0].textContent, 'D');

root = render('<details>\n<summary>More</summary>\n\nRaw **text** inside\n\n</details>\n\nafter');
assert.equal(tags(root, 'DETAILS').length, 1);
assert.equal(tags(root, 'SUMMARY')[0].textContent, 'More');
assert.ok(tags(root, 'DETAILS')[0].textContent.indexOf('Raw **text** inside') !== -1);
assert.ok(text(root).indexOf('after') !== -1);

root = render('<b>*em* **strong**</b> and [x <img src=y onerror=2>](https://safe.example/z)');
assert.equal(tags(root, 'B').length, 1);
assert.equal(tags(tags(root, 'B')[0], 'EM').length, 1, 'Markdown inside inline HTML still renders');
assert.equal(tags(tags(root, 'B')[0], 'STRONG').length, 1);
const strippedLabelLink = tags(root, 'A')[0];
assert.equal(strippedLabelLink.getAttribute('href'), 'https://safe.example/z');
assertSafeAnchor(strippedLabelLink);
assert.equal(tags(strippedLabelLink, 'IMG').length, 0);
assert.equal(strippedLabelLink.textContent.trim(), 'x');

// 8. Unclosed/malformed syntax stays literal and never throws.
root = render('**unclosed emphasis\n\n' + TICK + 'unclosed code\n\n[broken](ftp://example.com\n\n(empty)');
assert.ok(text(root).indexOf('**unclosed emphasis') !== -1);
assert.ok(text(root).indexOf(TICK + 'unclosed code') !== -1);
assert.ok(text(root).indexOf('[broken](ftp://example.com') !== -1);
assert.equal(tags(root, 'A').length, 0);
assert.equal(md.parseMarkdownBlocks([]).length, 0);
assert.equal(text(render('')), '');
assert.equal(text(render(null)), '');

// 9. GFM tables: real table DOM, alignment, inline Markdown and escaped pipes.
const tableSrc = '| Name | Value | Note |\n| :--- | :---: | ---: |\n| **bold** | ' + TICK + 'code' + TICK + ' | a \\| b |\n| left | center | right |\n';
root = render(tableSrc);
let tableEls = tags(root, 'TABLE');
assert.equal(tableEls.length, 1, 'pipe table should render a table');
assert.ok(hasClass(tableEls[0], 'md-table'));
const wrapEl = allNodes(root).filter(function (n) { return hasClass(n, 'md-table-wrap'); })[0];
assert.ok(wrapEl && wrapEl.tagName === 'DIV' && hasClass(wrapEl, 'md-table-wrap'));
const ths = tags(tableEls[0], 'TH');
assert.equal(ths.length, 3);
assert.deepEqual(ths.map(function (n) { return n.textContent; }), ['Name', 'Value', 'Note']);
assert.ok(hasClass(ths[0], 'md-align-left') && ths[0].getAttribute('align') === 'left');
assert.ok(hasClass(ths[1], 'md-align-center') && ths[1].getAttribute('align') === 'center');
assert.ok(hasClass(ths[2], 'md-align-right') && ths[2].getAttribute('align') === 'right');
assert.equal(tags(tableEls[0], 'THEAD').length, 1);
assert.equal(tags(tableEls[0], 'TBODY').length, 1);
const bodyRows = tags(tags(tableEls[0], 'TBODY')[0], 'TR');
assert.equal(bodyRows.length, 2);
const firstCells = bodyRows[0].children;
assert.equal(firstCells.length, 3);
assert.equal(firstCells[0].tagName, 'TD');
assert.equal(tags(firstCells[0], 'STRONG')[0].textContent, 'bold');
assert.equal(tags(firstCells[1], 'CODE')[0].textContent, 'code');
assert.equal(firstCells[2].textContent, 'a | b', 'escaped pipes stay inside one cell');
assert.ok(hasClass(firstCells[2], 'md-align-right'));
assert.deepEqual(bodyRows[1].children.map(function (n) { return n.textContent; }), ['left', 'center', 'right']);

root = render('**H1** | H2\n--- | :---:\n1 | ' + TICK + 'a\\|b' + TICK + '\n');
tableEls = tags(root, 'TABLE');
assert.equal(tableEls.length, 1);
assert.equal(tags(tableEls[0], 'TH').length, 2);
assert.equal(tags(tags(tableEls[0], 'TH')[0], 'STRONG')[0].textContent, 'H1');
assert.equal(tags(tags(tableEls[0], 'TD')[1], 'CODE')[0].textContent, 'a|b');

root = render('| A | B |\n| --- |\n| 1 | 2 |');
assert.equal(tags(root, 'TABLE').length, 0, 'delimiter column mismatch must not become a table');
assert.ok(text(root).indexOf('| A | B |') !== -1);
root = render('| A | B |\n| --- | nope |\n| 1 | 2 |');
assert.equal(tags(root, 'TABLE').length, 0);
root = render('before\n\n' + TICK + TICK + TICK + '\n| A | B |\n| --- | --- |\n| 1 | 2 |\n' + TICK + TICK + TICK + '\nafter');
assert.equal(tags(root, 'TABLE').length, 0, 'tables inside fenced code stay literal');
assert.ok(tags(root, 'CODE')[0].textContent.indexOf('| --- | --- |') !== -1);
root = render('| A | B |\n| --- | --- |\n| only |\n| 1 | 2 | extra |');
tableEls = tags(root, 'TABLE');
assert.equal(tags(tableEls[0], 'TD').length, 4, 'missing cells are padded, excess cells ignored');
assert.deepEqual(tags(tableEls[0], 'TD').slice(0, 2).map(function (n) { return n.textContent; }), ['only', '']);

// 10. LaTeX inline $...$ and \(...\) render KaTeX MathML nodes.
root = render('Euler: $e^{i\\pi}+1=0$ and \\(a^2+b^2=c^2\\) and \\(\\begin{pmatrix}1&2\\\\3&4\\end{pmatrix}\\) end.');
let katexEls = allNodes(root).filter(function (n) { return hasClass(n, 'katex'); });
assert.equal(katexEls.length, 3, 'three inline formulas should be typeset by KaTeX');
assert.equal(tags(root, 'MATH').length, 3);
assert.ok(tags(root, 'MSUP').length >= 2);
assert.ok(tags(root, 'MI').length >= 2);
assert.equal(tags(root, 'MTABLE').length, 1, 'pmatrix environment renders as a MathML table');
const inlineMathEls = allNodes(root).filter(function (n) { return hasClass(n, 'md-math-inline'); });
assert.equal(inlineMathEls.length, 3);
assert.equal(inlineMathEls[0].getAttribute('data-math'), 'katex');
assert.ok(text(root).indexOf('Euler:') !== -1 && text(root).indexOf('end.') !== -1);
assert.equal(text(root).indexOf('$e^{i'), -1, 'valid TeX source must not be shown raw');

// 11. Block $$...$$, \[...\], aligned/cases environments render display MathML.
const mathBlockSrc = 'Before\n\n$$\n\\frac{1}{2} + \\sqrt{x}\n$$\n\n\\[\n\\begin{aligned}\na &= b \\\\\nc &= d\n\\end{aligned}\n\\]\n\n$$\n\\begin{cases}\nx & x > 0 \\\\\n-x & x \\le 0\n\\end{cases}\n$$\n\nAfter';
root = render(mathBlockSrc);
const displayMath = allNodes(root).filter(function (n) { return hasClass(n, 'md-math-display'); });
assert.equal(displayMath.length, 3, 'three display formulas expected');
assert.equal(tags(root, 'MATH').length, 3);
assert.equal(tags(root, 'MFRAC').length, 1);
assert.equal(tags(root, 'MSQRT').length, 1);
assert.equal(tags(root, 'MTABLE').length, 2);
assert.ok(tags(root, 'MTR').length >= 4);
assert.ok(displayMath.every(function (n) { return n.tagName === 'DIV'; }));
assert.ok(tags(root, 'MATH').every(function (n) { return n.getAttribute('display') === 'block'; }));
assert.ok(text(root).indexOf('Before') !== -1 && text(root).indexOf('After') !== -1);

// 12. Currency, escaped dollars, code spans and fenced code never become math.
root = render('It costs $5 and $10, or $5-$10 today. Escaped \\$x\\$ stays literal.');
assert.equal(allNodes(root).filter(function (n) { return hasClass(n, 'katex'); }).length, 0, 'currency/escaped dollars must not become math');
assert.ok(text(root).indexOf('$5 and $10') !== -1);
assert.ok(text(root).indexOf('$x$') !== -1);
root = render('Code ' + TICK + '$x$ and $$y$$' + TICK + ' and real $z$.\n\n' + TICK + TICK + TICK + '\n$$\n\\frac{1}{2}\n$$\n' + TICK + TICK + TICK + '\n');
assert.equal(allNodes(root).filter(function (n) { return hasClass(n, 'katex'); }).length, 1, 'only the real formula should render');
const mathCodeSpan = tags(root, 'CODE').filter(function (n) { return hasClass(n, 'md-inline-code'); })[0];
assert.equal(mathCodeSpan.textContent, '$x$ and $$y$$');
assert.ok(tags(root, 'CODE').filter(function (n) { return n.textContent.indexOf('$$') !== -1; }).length >= 1, 'fenced math stays literal');
root = render('$x$2 and $x$ end, ($5) and ($10).');
assert.equal(allNodes(root).filter(function (n) { return hasClass(n, 'katex'); }).length, 1, 'a digit-closed dollar only typesets the later real formula');
assert.ok(text(root).indexOf('$x$2 and ') !== -1, 'the digit-closed fragment stays literal');
assert.ok(text(root).indexOf('($5) and ($10)') !== -1);

// 13. Invalid TeX degrades to a readable, non-fatal error node.
root = render('Bad $\\frac{1}$ formula');
const errMath = allNodes(root).filter(function (n) { return hasClass(n, 'md-math-error'); });
assert.equal(errMath.length, 1);
assert.equal(allNodes(root).filter(function (n) { return hasClass(n, 'katex'); }).length, 0);
assert.equal(tags(errMath[0], 'CODE').length, 1);
assert.ok(text(root).indexOf('Bad') !== -1 && text(root).indexOf('formula') !== -1);

// 14. Basic HTML entities decode in text and raw HTML without becoming markup.
root = render('A &amp; B &lt;tag&gt; &#x41; &copy;');
assert.equal(text(root), 'A & B <tag> A \u00a9');
assert.equal(tags(root, 'B').length, 0);

console.log(JSON.stringify({ ok: true, scenarios: 14 }));
`
