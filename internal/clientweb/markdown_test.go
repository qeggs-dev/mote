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
// Markdown uses DOM construction, user/reasoning stay textContent, and the CSS
// uses theme tokens with scrollable code blocks.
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
		"body.textContent = text === '' ? t('msg.empty') : text;",
		"markdownSafeUrl",
	} {
		if !strings.Contains(appJS, want) {
			t.Errorf("app.js missing Markdown safety contract %q", want)
		}
	}
	// The only place assistant text becomes DOM is the Markdown renderer; the
	// user/system/pending-steer bubbles still use plain textContent.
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

// markdownDOMHarness is a minimal, non-parsing DOM shim. Every assertion below
// inspects the element tree built by the real app.js Markdown renderer.
const markdownDOMHarness = `
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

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
  addEventListener() {}
  focus() {}
  blur() {}
}

const documentElement = new FakeNode('html');
const document = {
  readyState: 'loading',
  activeElement: null,
  documentElement: documentElement,
  body: new FakeNode('body'),
  createElement(tag) { return new FakeNode(tag); },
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

// 7. Raw HTML is inert, including inside emphasis and a link label.
const xss = '<script>alert(1)</script>\n\n<img src=x onerror=alert(1)>\n\n<b>bold</b> <iframe src="javascript:alert(1)"></iframe> <svg onload=alert(1)>\n\n**<i>nested raw</i>**\n\n[x <img src=y onerror=2>](https://safe.example/z)';
root = render(xss);
for (const tag of ['SCRIPT', 'IMG', 'B', 'I', 'IFRAME', 'SVG']) {
  assert.equal(tags(root, tag).length, 0, 'raw <' + tag.toLowerCase() + '> must not become an element');
}
assert.ok(text(root).indexOf('<script>alert(1)</script>') !== -1);
assert.ok(text(root).indexOf('<img src=x onerror=alert(1)>') !== -1);
assert.equal(tags(root, 'STRONG')[0].textContent, '<i>nested raw</i>');
const xssLink = tags(root, 'A')[0];
assert.equal(xssLink.getAttribute('href'), 'https://safe.example/z');
assertSafeAnchor(xssLink);
assert.ok(xssLink.textContent.indexOf('<img src=y') !== -1);

// 8. Unclosed/malformed syntax stays literal and never throws.
root = render('**unclosed emphasis\n\n' + TICK + 'unclosed code\n\n[broken](ftp://example.com\n\n(empty)');
assert.ok(text(root).indexOf('**unclosed emphasis') !== -1);
assert.ok(text(root).indexOf(TICK + 'unclosed code') !== -1);
assert.ok(text(root).indexOf('[broken](ftp://example.com') !== -1);
assert.equal(tags(root, 'A').length, 0);
assert.equal(md.parseMarkdownBlocks([]).length, 0);
assert.equal(text(render('')), '');
assert.equal(text(render(null)), '');

console.log(JSON.stringify({ ok: true, scenarios: 8 }));
`
