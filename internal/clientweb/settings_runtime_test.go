package clientweb

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestSettingsRuntimeDOM executes the real i18n.js + app.js against a minimal
// DOM/fetch shim and covers settings population/save payloads, theme persistence,
// password/lock/unlock, locked startup, steer optimism and export downloads.
func TestSettingsRuntimeDOM(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available; Go static catalog/markup checks already ran")
	}
	appPath, err := filepath.Abs(filepath.Join("assets", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	i18nPath, err := filepath.Abs(filepath.Join("assets", "i18n.js"))
	if err != nil {
		t.Fatal(err)
	}
	pagePath, err := filepath.Abs("page.html")
	if err != nil {
		t.Fatal(err)
	}
	harnessPath := filepath.Join(t.TempDir(), "settings_harness.js")
	if err := os.WriteFile(harnessPath, []byte(settingsDOMHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, harnessPath, appPath, i18nPath, pagePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node settings harness failed: %v\n%s", err, out)
	}
	t.Logf("node settings harness: %s", strings.TrimSpace(string(out)))
}

func selectBlock(t *testing.T, id string) string {
	t.Helper()
	re := regexp.MustCompile("(?s)<select[^>]*id=\"" + regexp.QuoteMeta(id) + "\"[^>]*>.*?</select>")
	m := re.FindString(pageHTML)
	if m == "" {
		t.Fatalf("page.html missing select %q", id)
	}
	return m
}

func TestPhase8SettingsMarkup(t *testing.T) {
	for _, want := range []string{
		`id="config-protocol"`, `id="config-reasoning"`, `id="config-system-prompt"`,
		`id="config-theme"`, `id="config-current-password"`, `id="config-new-password"`,
		`id="password-save"`, `id="password-remove"`, `id="lock-host"`,
		`id="lock-screen"`, `id="unlock-password"`, `id="unlock-form"`,
		`id="export-log"`, `id="app-shell"`, `id="steer-hint"`,
		`id="config-current-password" name="current_password" autocomplete="current-password"`,
		`id="config-new-password" name="new_password" autocomplete="new-password"`,
		`id="unlock-password" name="password" autocomplete="current-password"`,
		`id="export-log" class="btn ghost" disabled`,
		`type="password" id="config-api-key" name="api_key" value=""`,
		`type="number" id="config-context-limit" name="context_limit_tokens" min="1" max="4000000" step="1"`,
		`type="number" id="config-compact-after" name="compact_after_tokens" min="0" max="4000000" step="1"`,
		`type="number" id="config-keep-recent" name="keep_recent_messages" min="0" max="1000" step="1"`,
		`type="checkbox" id="config-send-reasoning" name="send_reasoning"`,
		`placeholder="128000"`, `placeholder="96000"`, `placeholder="100"`,
		`data-i18n="config.section_context"`, `data-i18n="config.context_per_model_hint"`,
		`data-i18n="config.send_reasoning_hint"`,
	} {
		if !strings.Contains(pageHTML, want) {
			t.Errorf("page.html missing phase 8 markup %q", want)
		}
	}
	// Password fields never carry an initial value attribute.
	for _, id := range []string{"config-current-password", "config-new-password", "unlock-password"} {
		re := regexp.MustCompile("(?s)<input[^>]*id=\"" + regexp.QuoteMeta(id) + "\"[^>]*>")
		tag := re.FindString(pageHTML)
		if tag == "" {
			t.Errorf("missing password input %q", id)
			continue
		}
		if strings.Contains(tag, "value=") {
			t.Errorf("password input %q must not prefill a value: %s", id, tag)
		}
	}
	protocol := selectBlock(t, "config-protocol")
	for _, want := range []string{`value="openai"`, `value="anthropic"`, `value="gemini"`} {
		if !strings.Contains(protocol, want) {
			t.Errorf("protocol select missing %s", want)
		}
	}
	reasoning := selectBlock(t, "config-reasoning")
	for _, want := range []string{`value=""`, `value="low"`, `value="medium"`, `value="high"`} {
		if !strings.Contains(reasoning, want) {
			t.Errorf("reasoning select missing %s", want)
		}
	}
	theme := selectBlock(t, "config-theme")
	for _, want := range []string{`value="system"`, `value="light"`, `value="dark"`} {
		if !strings.Contains(theme, want) {
			t.Errorf("theme select missing %s", want)
		}
	}
	// The settings modal contains the system prompt textarea with a localized placeholder.
	if !strings.Contains(pageHTML, `data-i18n-placeholder="config.system_prompt_placeholder"`) {
		t.Error("system prompt textarea missing localized placeholder hook")
	}
	// CSS needs real explicit theme overrides and the lock screen/pending styles.
	for _, want := range []string{
		`html[data-theme="dark"] {`, `html[data-theme="light"] { color-scheme: light; }`,
		`html:not([data-theme="light"]):not([data-theme="dark"])`,
		`.lock-screen {`, `.msg.pending-steer`, `.settings-section`,
	} {
		if !strings.Contains(appCSS, want) {
			t.Errorf("app.css missing phase 8 rule %q", want)
		}
	}
}

const settingsDOMHarness = `
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const appPath = process.argv[2];
const i18nPath = process.argv[3];
const pagePath = process.argv[4];
const appSource = fs.readFileSync(appPath, 'utf8');
const i18nSource = fs.readFileSync(i18nPath, 'utf8');
const pageHtml = fs.readFileSync(pagePath, 'utf8');
const nodePath = require('node:path');
const katexSource = fs.readFileSync(nodePath.join(nodePath.dirname(appPath), 'vendor', 'katex.min.js'), 'utf8');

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
    this.nodeType = String(tag) === '#text' ? 3 : (String(tag) === '#fragment' ? 11 : 1);
    this.children = [];
    this.attrs = {};
    this.className = '';
    this._text = '';
    this.style = {};
    this.hidden = false;
    this.value = '';
    this.disabled = false;
    this.required = false;
    this.placeholder = '';
    this.scrollTop = 0;
    this.scrollHeight = 0;
    this.parentNode = null;
    this.listeners = Object.create(null);
    this.clicked = 0;
    this.classList = new ClassList(this);
    this.selectionStart = null;
    this.selectionEnd = null;
    this.offsetWidth = 0;
    this.offsetHeight = 0;
    this._rect = null;
  }
  get childNodes() { return this.children; }
  contains(node) {
    for (let cur = node; cur; cur = cur.parentNode) { if (cur === this) { return true; } }
    return false;
  }
  getBoundingClientRect() {
    if (this._rect) { return this._rect; }
    if (this.parentNode && this.parentNode.getBoundingClientRect) { return this.parentNode.getBoundingClientRect(); }
    return { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 };
  }
  setSelectionRange(start, end) { this.selectionStart = start; this.selectionEnd = end; }
  dispatchEvent(ev) { this.dispatch(ev.type, ev); return !(ev && ev.defaultPrevented); }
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
      for (let i = 0; i < items.length; i++) {
        this.children.push(items[i]);
        items[i].parentNode = this;
      }
      child.children = [];
      return child;
    }
    this.children.push(child);
    if (child) { child.parentNode = this; }
    return child;
  }
  removeChild(child) {
    const idx = this.children.indexOf(child);
    if (idx >= 0) { this.children.splice(idx, 1); child.parentNode = null; }
    return child;
  }
  setAttribute(name, value) { this.attrs[String(name)] = String(value); }
  getAttribute(name) { return Object.prototype.hasOwnProperty.call(this.attrs, name) ? this.attrs[name] : null; }
  removeAttribute(name) { delete this.attrs[name]; }
  toggleAttribute(name, force) {
    if (force === undefined) { force = !Object.prototype.hasOwnProperty.call(this.attrs, name); }
    if (force) { this.attrs[String(name)] = ''; if (name === 'open') { this.open = true; } }
    else { delete this.attrs[String(name)]; if (name === 'open') { this.open = false; } }
    return force;
  }
  addEventListener(type, fn) {
    if (!this.listeners[type]) { this.listeners[type] = []; }
    this.listeners[type].push(fn);
  }
  dispatch(type, ev) {
    const list = this.listeners[type] || [];
    const event = ev || { type: type, target: this, defaultPrevented: false, preventDefault: function () { this.defaultPrevented = true; } };
    for (let i = 0; i < list.length; i++) { list[i](event); }
    return event;
  }
  click() {
    this.clicked++;
    if (this._anchorSink) { this._anchorSink(this); }
    this.dispatch('click', { type: 'click', target: this, currentTarget: this, defaultPrevented: false, preventDefault: function () { this.defaultPrevented = true; } });
  }
  focus() { FakeNode.lastFocused = this; }
  blur() {}
  select() {}
}

class FakeRange {
  constructor() {
    this.startContainer = null;
    this.startOffset = 0;
    this.endContainer = null;
    this.endOffset = 0;
    this._rect = null;
  }
  get collapsed() { return this.startContainer === this.endContainer && this.startOffset === this.endOffset; }
  setStart(node, offset) { this.startContainer = node; this.startOffset = offset; }
  setEnd(node, offset) { this.endContainer = node; this.endOffset = offset; }
  getBoundingClientRect() {
    if (this._rect) { return this._rect; }
    if (this.startContainer && this.startContainer.getBoundingClientRect) {
      const r = this.startContainer.getBoundingClientRect();
      if (r && (r.width || r.height)) { return r; }
    }
    return { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 };
  }
  getClientRects() { return [this.getBoundingClientRect()]; }
  cloneRange() {
    const r = new FakeRange();
    r.startContainer = this.startContainer; r.startOffset = this.startOffset;
    r.endContainer = this.endContainer; r.endOffset = this.endOffset;
    r._rect = this._rect;
    return r;
  }
  cloneContents() {
    const frag = new FakeNode('#fragment');
    if (this.startContainer === this.endContainer) {
      const c = this.startContainer;
      if (c.nodeType === 3) {
        const textNode = new FakeNode('#text');
        textNode._text = c.textContent.slice(this.startOffset, this.endOffset);
        frag.appendChild(textNode);
      } else {
        const kids = c.children || [];
        for (let i = this.startOffset; i < this.endOffset && i < kids.length; i++) { frag.appendChild(deepCloneFake(kids[i])); }
      }
      return frag;
    }
    const textNode = new FakeNode('#text');
    textNode._text = this.toString();
    frag.appendChild(textNode);
    return frag;
  }
  toString() {
    if (this.startContainer === this.endContainer) {
      if (this.startContainer.nodeType === 3) { return this.startContainer.textContent.slice(this.startOffset, this.endOffset); }
      const kids = this.startContainer.children || [];
      let out = '';
      for (let i = this.startOffset; i < this.endOffset && i < kids.length; i++) { out += kids[i].textContent; }
      return out;
    }
    const lca = fakeCommonAncestor(this.startContainer, this.endContainer);
    return lca ? lca.textContent : '';
  }
}

function fakeCommonAncestor(a, b) {
  for (let cur = a; cur; cur = cur.parentNode) {
    for (let other = b; other; other = other.parentNode) { if (cur === other) { return cur; } }
  }
  return null;
}

function deepCloneFake(node) {
  if (!node) { return node; }
  const copy = new FakeNode(node.tagName);
  copy.nodeType = node.nodeType;
  copy.className = node.className;
  copy.attrs = Object.assign({}, node.attrs);
  copy._text = node._text;
  copy.hidden = node.hidden;
  const kids = node.children || [];
  for (let i = 0; i < kids.length; i++) { copy.appendChild(deepCloneFake(kids[i])); }
  return copy;
}

class FakeSelection {
  constructor() { this.ranges = []; }
  get rangeCount() { return this.ranges.length; }
  get isCollapsed() { return this.ranges.length === 0 || this.ranges[0].collapsed; }
  getRangeAt(index) { return this.ranges[index]; }
  addRange(range) { this.ranges = [range]; }
  removeAllRanges() { this.ranges = []; }
  toString() { return this.ranges.length ? this.ranges[0].toString() : ''; }
}

class FakeEvent {
  constructor(type, options) {
    this.type = type;
    this.bubbles = !!(options && options.bubbles);
    this.cancelable = !!(options && options.cancelable);
    this.defaultPrevented = false;
    this.target = null;
  }
  preventDefault() { this.defaultPrevented = true; }
  stopPropagation() {}
}

function fire(node, type) {
  const ev = { type: type, target: node, currentTarget: node, defaultPrevented: false, preventDefault: function () { this.defaultPrevented = true; } };
  node.dispatch(type, ev);
  return ev;
}

function waitRounds(rounds) {
  let chain = Promise.resolve();
  for (let i = 0; i < (rounds || 14); i++) {
    chain = chain.then(function () { return new Promise(function (resolve) { setImmediate(resolve); }); });
  }
  return chain;
}

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise(function (res, rej) { resolve = res; reject = rej; });
  return { promise: promise, resolve: resolve, reject: reject };
}

function copy(value) { return JSON.parse(JSON.stringify(value)); }

function makeService(opts) {
  opts = opts || {};
  const svc = {
    locked: !!opts.lockedInitially,
    password: opts.password === undefined ? 'open-sesame' : opts.password,
    config: {
      base_url: 'https://api.example.test/v1',
      model: 'model-a',
      api_key_set: true,
      protocol: 'anthropic',
      reasoning_effort: 'high',
      system_prompt: 'Be terse.',
      context_limit_tokens: 200000,
      compact_after_tokens: 150000,
      keep_recent_messages: 50,
      send_reasoning: false,
      cli_language: 'en'
    },
    contexts: {
      'model-a': { context_limit_tokens: 200000, compact_after_tokens: 150000, keep_recent_messages: 50, send_reasoning: false },
      'model-b': { context_limit_tokens: 64000, compact_after_tokens: 48000, keep_recent_messages: 2, send_reasoning: true }
    },
    sessions: [{ id: 'sess-1', title: 'First session', created_at: '2026-01-02T03:04:05Z', updated_at: '2026-01-03T04:05:06Z' }],
    entries: [
      { seq: 1, type: 'user/message', time: '2026-01-02T03:04:05Z', data: { text: 'Hello' } },
      { seq: 2, type: 'assistant/message', time: '2026-01-02T03:04:06Z', data: { content: 'Hi there' } }
    ],
    calls: [],
    routes: {}
  };
  if (opts.config) { Object.assign(svc.config, opts.config); }
  svc.providers = [
    { id: 'p1', name: 'Primary', protocol: svc.config.protocol || 'openai', base_url: svc.config.base_url, model: svc.config.model, api_key: svc.config.api_key_set === false ? '' : 'sk-provider-primary-secret', reasoning_effort: svc.config.reasoning_effort || '' },
    { id: 'p2', name: 'Backup', protocol: 'openai', base_url: 'https://backup.example.test/v1', model: 'model-b', api_key: 'sk-provider-backup-secret', reasoning_effort: 'low' }
  ];
  svc.activeProviderId = 'p1';
  svc.nextProviderSeq = 3;
  if (opts.providers) { svc.providers = opts.providers; }
  if (opts.activeProviderId !== undefined) { svc.activeProviderId = opts.activeProviderId; }
  if (opts.sessions) { svc.sessions = opts.sessions; }
  if (opts.entries) { svc.entries = opts.entries; }
  function lockedErr() { return { status: 423, body: { error: { code: 'HOST_LOCKED', message: 'host is locked' } } }; }
  function defaultContextValues() {
    return { context_limit_tokens: 128000, compact_after_tokens: 96000, keep_recent_messages: 100, send_reasoning: false };
  }
  function effectiveContext(model) {
    return copy(Object.prototype.hasOwnProperty.call(svc.contexts, model) ? svc.contexts[model] : defaultContextValues());
  }
  function activeProvider() {
    for (let i = 0; i < svc.providers.length; i++) {
      if (svc.providers[i].id === svc.activeProviderId) { return svc.providers[i]; }
    }
    return null;
  }
  function providerById(id) {
    for (let i = 0; i < svc.providers.length; i++) {
      if (svc.providers[i].id === id) { return svc.providers[i]; }
    }
    return null;
  }
  function providerNameTaken(name, exceptId) {
    const lower = String(name).toLowerCase();
    for (let i = 0; i < svc.providers.length; i++) {
      const p = svc.providers[i];
      if (p.id !== exceptId && String(p.name).toLowerCase() === lower) { return true; }
    }
    return false;
  }
  function publicProvider(pr) {
    return { id: pr.id, name: pr.name, protocol: pr.protocol, base_url: pr.base_url, model: pr.model, api_key_set: !!pr.api_key, reasoning_effort: pr.reasoning_effort || '', active: pr.id === svc.activeProviderId };
  }
  function providersBody() {
    return svc.providers.map(function (pr) { return publicProvider(pr); });
  }
  function syncConfigFromActive() {
    const ap = activeProvider();
    if (!ap) {
      svc.config.base_url = '';
      svc.config.model = '';
      svc.config.protocol = 'openai';
      svc.config.reasoning_effort = '';
      svc.config.api_key_set = false;
      return;
    }
    svc.config.base_url = ap.base_url;
    svc.config.model = ap.model;
    svc.config.protocol = ap.protocol;
    svc.config.reasoning_effort = ap.reasoning_effort || '';
    svc.config.api_key_set = !!ap.api_key;
  }
  function validateProviderRequest(b) {
    b = b || {};
    const name = String(b.name === undefined || b.name === null ? '' : b.name).trim();
    if (!name || name.length > 80) { return { error: 'provider name must be 1-80 characters' }; }
    const protocol = String(b.protocol === undefined || b.protocol === null ? '' : b.protocol).trim().toLowerCase() || 'openai';
    if (['openai', 'anthropic', 'gemini'].indexOf(protocol) === -1) { return { error: 'protocol must be openai, anthropic or gemini' }; }
    const baseURL = String(b.base_url === undefined || b.base_url === null ? '' : b.base_url).trim();
    let parsed = null;
    try { parsed = new URL(baseURL); } catch (err) { parsed = null; }
    if (!parsed || (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') || !parsed.host) { return { error: 'base_url must be a valid http(s) URL' }; }
    const model = String(b.model === undefined || b.model === null ? '' : b.model).trim();
    if (!model) { return { error: 'model is required' }; }
    const reasoning = String(b.reasoning_effort === undefined || b.reasoning_effort === null ? '' : b.reasoning_effort).trim();
    if (['', 'low', 'medium', 'high'].indexOf(reasoning) === -1) { return { error: 'reasoning_effort must be empty, low, medium or high' }; }
    return { error: null, name: name, protocol: protocol, base_url: baseURL, model: model, reasoning_effort: reasoning, api_key: String(b.api_key || '') };
  }
  function configBody() {
    const cfg = copy(svc.config);
    const ap = activeProvider();
    if (ap) {
      cfg.base_url = ap.base_url;
      cfg.model = ap.model;
      cfg.protocol = ap.protocol;
      cfg.reasoning_effort = ap.reasoning_effort || '';
      cfg.api_key_set = !!ap.api_key;
    }
    cfg.password_set = svc.password !== '';
    cfg.providers = providersBody();
    cfg.active_provider_id = svc.activeProviderId || '';
    Object.assign(cfg, effectiveContext(cfg.model));
    return cfg;
  }
  svc.routes = {
    'GET /api/ui/status': function () {
      return { status: 200, body: { status: 'ok', pid: 4242, started_at: '2026-01-02T03:04:05Z', version: '0.1.0-test', protocol: '1.0', schema_version: svc.locked ? 0 : 2, web_version: '0.1.0', locked: svc.locked } };
    },
    'GET /api/ui/config': function () { return svc.locked ? lockedErr() : { status: 200, body: configBody() }; },
    'PUT /api/ui/config': function (call) {
      if (svc.locked) { return lockedErr(); }
      const b = call.body || {};
      const baseURL = String(b.base_url === undefined || b.base_url === null ? '' : b.base_url).trim();
      const model = String(b.model === undefined || b.model === null ? '' : b.model).trim();
      if (baseURL === '' || model === '') {
        return { status: 400, body: { error: { code: 'BAD_REQUEST', message: 'base_url and model are required' } } };
      }
      if (b.protocol !== undefined && b.protocol !== '' && ['openai', 'anthropic', 'gemini'].indexOf(b.protocol) === -1) {
        return { status: 400, body: { error: { code: 'BAD_REQUEST', message: 'unsupported protocol' } } };
      }
      if (b.reasoning_effort !== undefined && b.reasoning_effort !== null && ['', 'low', 'medium', 'high'].indexOf(b.reasoning_effort) === -1) {
        return { status: 400, body: { error: { code: 'BAD_REQUEST', message: 'invalid reasoning_effort' } } };
      }
      let newName = '';
      if (b.provider_name !== undefined && b.provider_name !== null) {
        newName = String(b.provider_name).trim();
        if (newName === '' || newName.length > 80) {
          return { status: 400, body: { error: { code: 'BAD_REQUEST', message: 'provider name must be 1-80 characters' } } };
        }
        if (providerNameTaken(newName, svc.activeProviderId)) {
          return { status: 409, body: { error: { code: 'CONFLICT', message: 'provider name already exists' } } };
        }
      }
      let ap = activeProvider();
      if (!ap) {
        ap = { id: 'default', name: newName || 'Default', protocol: (typeof b.protocol === 'string' && b.protocol !== '') ? b.protocol : 'openai', base_url: baseURL, model: model, api_key: b.api_key || '', reasoning_effort: b.reasoning_effort || '' };
        svc.providers.push(ap);
        svc.activeProviderId = 'default';
      } else {
        ap.base_url = baseURL;
        ap.model = model;
        if (typeof b.protocol === 'string' && b.protocol !== '') { ap.protocol = b.protocol; }
        if (b.reasoning_effort !== undefined && b.reasoning_effort !== null) { ap.reasoning_effort = b.reasoning_effort; }
        if (b.api_key) { ap.api_key = b.api_key; }
        if (newName !== '') { ap.name = newName; }
      }
      if (typeof b.cli_language === 'string') { svc.config.cli_language = b.cli_language; }
      if (b.system_prompt !== undefined && b.system_prompt !== null) { svc.config.system_prompt = b.system_prompt; }
      syncConfigFromActive();
      const ctx = effectiveContext(model);
      if (b.context_limit_tokens !== undefined && b.context_limit_tokens !== null) { ctx.context_limit_tokens = b.context_limit_tokens; }
      if (b.compact_after_tokens !== undefined && b.compact_after_tokens !== null) {
        ctx.compact_after_tokens = b.compact_after_tokens === 0 ? Math.floor(ctx.context_limit_tokens * 0.75) : b.compact_after_tokens;
      } else if (ctx.compact_after_tokens > ctx.context_limit_tokens) {
        ctx.compact_after_tokens = Math.floor(ctx.context_limit_tokens * 0.75);
      }
      if (b.keep_recent_messages !== undefined && b.keep_recent_messages !== null) { ctx.keep_recent_messages = b.keep_recent_messages; }
      if (b.send_reasoning !== undefined && b.send_reasoning !== null) { ctx.send_reasoning = !!b.send_reasoning; }
      if (b.streaming !== undefined && b.streaming !== null) { svc.config.streaming = !!b.streaming; }
      if (ctx.compact_after_tokens > ctx.context_limit_tokens) {
        return { status: 400, body: { error: { code: 'BAD_REQUEST', message: 'compact_after_tokens exceeds context_limit_tokens' } } };
      }
      svc.contexts[model] = ctx;
      return { status: 200, body: configBody() };
    },
    'POST /api/ui/config/models': function (call) {
      if (svc.locked) { return lockedErr(); }
      if (svc.onModelRequest) { return svc.onModelRequest(call); }
      return { status: 200, body: { models: ['model-a', 'model-b'] } };
    },
    'GET /api/ui/sessions': function () { return svc.locked ? lockedErr() : { status: 200, body: { sessions: copy(svc.sessions) } }; },
    'POST /api/ui/sessions': function (call) {
      if (svc.locked) { return lockedErr(); }
      const s = { id: 'sess-new', title: (call.body && call.body.title) || 'New chat', created_at: '2026-01-04T00:00:00Z', updated_at: '2026-01-04T00:00:00Z' };
      svc.sessions.unshift(s);
      return { status: 201, body: { session: s } };
    },
    'GET /api/ui/sessions/sess-1/messages': function () { return svc.locked ? lockedErr() : { status: 200, body: { session: copy(svc.sessions[0] || {}), messages: [], entries: copy(svc.entries) } }; },
    'POST /api/ui/sessions/sess-1/messages': function () { return svc.locked ? lockedErr() : { status: 200, body: { content: 'Done', steps: 1, tool_calls: 0, usage: {}, messages: [], entries: copy(svc.entries) } }; },
    'POST /api/ui/sessions/sess-1/steer': function () { return svc.locked ? lockedErr() : { status: 202, body: { accepted: true } }; },
    'GET /api/ui/sessions/sess-1/approval': function () { return svc.locked ? lockedErr() : { status: 200, body: { pending: null } }; },
    'GET /api/ui/sessions/sess-1/export': function () { return svc.locked ? lockedErr() : { status: 200, body: { format: 'mote-session-log', version: 1, exported_at: '2026-01-06T07:08:09Z', session: copy(svc.sessions[0] || {}), entries: copy(svc.entries) } }; },
    'PUT /api/ui/security/password': function (call) {
      if (svc.locked) { return lockedErr(); }
      const b = call.body || {};
      if (svc.password !== '' && b.current_password !== svc.password) {
        return { status: 401, body: { error: { code: 'UNAUTHORIZED', message: 'current password is incorrect' } } };
      }
      svc.password = b.new_password || '';
      return { status: 200, body: { password_set: svc.password !== '' } };
    },
    'POST /api/ui/lock': function () {
      if (svc.locked) { return lockedErr(); }
      if (svc.password === '') { return { status: 400, body: { error: { code: 'BAD_REQUEST', message: 'a password must be set before locking' } } }; }
      svc.locked = true;
      return { status: 200, body: { locked: true } };
    },
    'POST /api/ui/unlock': function (call) {
      const pwd = call.body ? call.body.password : '';
      if (svc.password !== '' && pwd === svc.password) {
        svc.locked = false;
        return { status: 200, body: { locked: false } };
      }
      return { status: 401, body: { error: { code: 'UNAUTHORIZED', message: 'incorrect password' } } };
    }
  };
  svc.dynamicRoute = function (method, path, call) {
    if (path === '/api/ui/providers') {
      if (method === 'GET') {
        if (svc.locked) { return lockedErr(); }
        return { status: 200, body: { providers: providersBody(), active_provider_id: svc.activeProviderId || '' } };
      }
      if (method === 'POST') {
        if (svc.locked) { return lockedErr(); }
        const b = call.body || {};
        const v = validateProviderRequest(b);
        if (v.error) { return { status: 400, body: { error: { code: 'BAD_REQUEST', message: v.error } } }; }
        if (providerNameTaken(v.name, '')) { return { status: 409, body: { error: { code: 'CONFLICT', message: 'provider name already exists' } } }; }
        const pr = { id: 'p' + svc.nextProviderSeq, name: v.name, protocol: v.protocol, base_url: v.base_url, model: v.model, api_key: v.api_key, reasoning_effort: v.reasoning_effort };
        svc.nextProviderSeq++;
        svc.providers.push(pr);
        if (b.activate === true || !svc.activeProviderId) { svc.activeProviderId = pr.id; syncConfigFromActive(); }
        return { status: 201, body: { provider: publicProvider(pr), providers: providersBody(), active_provider_id: svc.activeProviderId } };
      }
      return { status: 405, body: { error: { code: 'METHOD_NOT_ALLOWED', message: 'method not allowed' } } };
    }
    let m = /^\/api\/ui\/providers\/([^/]+)\/activate$/.exec(path);
    if (m) {
      if (method !== 'POST') { return { status: 405, body: { error: { code: 'METHOD_NOT_ALLOWED', message: 'method not allowed' } } }; }
      if (svc.locked) { return lockedErr(); }
      const id = decodeURIComponent(m[1]);
      const pr = providerById(id);
      if (!pr) { return { status: 404, body: { error: { code: 'NOT_FOUND', message: 'provider not found' } } }; }
      svc.activeProviderId = id;
      syncConfigFromActive();
      return { status: 200, body: { provider: publicProvider(pr), providers: providersBody(), active_provider_id: svc.activeProviderId } };
    }
    m = /^\/api\/ui\/providers\/([^/]+)$/.exec(path);
    if (m) {
      if (svc.locked) { return lockedErr(); }
      const id = decodeURIComponent(m[1]);
      const idx = svc.providers.findIndex(function (x) { return x.id === id; });
      if (method === 'PUT') {
        if (idx < 0) { return { status: 404, body: { error: { code: 'NOT_FOUND', message: 'provider not found' } } }; }
        const b = call.body || {};
        const v = validateProviderRequest(b);
        if (v.error) { return { status: 400, body: { error: { code: 'BAD_REQUEST', message: v.error } } }; }
        if (providerNameTaken(v.name, id)) { return { status: 409, body: { error: { code: 'CONFLICT', message: 'provider name already exists' } } }; }
        const pr = svc.providers[idx];
        pr.name = v.name;
        pr.protocol = v.protocol;
        pr.base_url = v.base_url;
        pr.model = v.model;
        pr.reasoning_effort = v.reasoning_effort;
        if (b.clear_api_key === true) { pr.api_key = ''; }
        else if (v.api_key !== '') { pr.api_key = v.api_key; }
        syncConfigFromActive();
        return { status: 200, body: { provider: publicProvider(pr), providers: providersBody(), active_provider_id: svc.activeProviderId } };
      }
      if (method === 'DELETE') {
        if (idx < 0) { return { status: 404, body: { error: { code: 'NOT_FOUND', message: 'provider not found' } } }; }
        const wasActive = svc.activeProviderId === id;
        svc.providers.splice(idx, 1);
        if (wasActive) { svc.activeProviderId = svc.providers.length > 0 ? svc.providers[0].id : ''; }
        syncConfigFromActive();
        return { status: 200, body: { providers: providersBody(), active_provider_id: svc.activeProviderId } };
      }
      return { status: 405, body: { error: { code: 'METHOD_NOT_ALLOWED', message: 'method not allowed' } } };
    }
    return null;
  };
  if (opts.routes) { Object.assign(svc.routes, opts.routes); }
  return svc;
}


class FakeBlob {
  constructor(parts, options) {
    this.parts = Array.from(parts || []);
    this.type = options && options.type ? options.type : '';
    this.text = this.parts.join('');
  }
}

function createEnv(svc, options) {
  options = options || {};
  const storage = Object.assign({}, options.storage || {});
  const events = { blobs: [], anchors: [], revoked: [], objectURLs: [] };
  const logs = [];
  const docListeners = Object.create(null);
  const winListeners = Object.create(null);
  const selection = new FakeSelection();
  const nodes = Object.create(null);
  const sandboxLog = function () { logs.push(Array.from(arguments)); };

  const localStorage = {
    getItem: function (key) { return Object.prototype.hasOwnProperty.call(storage, key) ? storage[key] : null; },
    setItem: function (key, value) { storage[String(key)] = String(value); },
    removeItem: function (key) { delete storage[key]; }
  };

  let urlSeq = 0;
  const fakeURL = {
    createObjectURL: function (blob) {
      urlSeq++;
      const url = 'blob:mote-test-' + urlSeq;
      events.objectURLs.push(url);
      events.blobs.push(blob);
      return url;
    },
    revokeObjectURL: function (url) { events.revoked.push(url); }
  };

  function createNode(tag) {
    const node = new FakeNode(tag);
    if (String(tag).toLowerCase() === 'a') {
      node._anchorSink = function (a) {
        events.anchors.push({ href: a.href, download: a.download, clicked: a.clicked });
      };
    }
    return node;
  }

  const tagRe = /<[^>]*\bid="([^"]+)"[^>]*>/g;
  let tm;
  while ((tm = tagRe.exec(pageHtml)) !== null) {
    const id = tm[1];
    if (nodes[id]) { continue; }
    const tagMatch = /^<([a-zA-Z0-9]+)/.exec(tm[0]);
    const node = new FakeNode(tagMatch ? tagMatch[1] : 'div');
    node.id = id;
    if (/\shidden(?=[\s>])/.test(tm[0])) { node.hidden = true; }
    if (/\sdisabled(?=[\s>])/.test(tm[0])) { node.disabled = true; }
    if (/\srequired(?=[\s>])/.test(tm[0])) { node.required = true; }
    nodes[id] = node;
  }

  const docEl = new FakeNode('html');
  docEl.lang = 'zh-CN';
  const location = { search: '?lang=en', pathname: '/', hash: '' };
  const document = {
    readyState: 'complete',
    compatMode: 'CSS1Compat',
    documentElement: docEl,
    activeElement: null,
    body: new FakeNode('body'),
    getElementById: function (id) { return nodes[id] || null; },
    createElement: createNode,
    createElementNS: function (namespace, tag) { return createNode(tag); },
    createTextNode: function (text) { const n = new FakeNode('#text'); n._text = String(text); return n; },
    createDocumentFragment: function () { return new FakeNode('#fragment'); },
    addEventListener: function (type, fn) { (docListeners[type] = docListeners[type] || []).push(fn); },
    getSelection: function () { return selection; },
    querySelectorAll: function () { return []; },
    querySelector: function () { return null; }
  };

  function fetchMock(path, opts) {
    opts = opts || {};
    const method = opts.method || 'GET';
    let parsedBody = null;
    if (opts.body !== undefined && opts.body !== null) {
      try { parsedBody = JSON.parse(opts.body); } catch (err) { parsedBody = opts.body; }
    }
    const call = { method: method, path: path, headers: opts.headers || {}, body: parsedBody };
    svc.calls.push(call);
    const key = method + ' ' + path;
    const route = svc.routes[key];
    let result;
    if (route) { result = route(call); }
    else if (svc.dynamicRoute) { result = svc.dynamicRoute(method, path, call); }
    if (result === undefined || result === null) { return Promise.reject(new Error('unexpected fetch ' + key)); }
    return Promise.resolve(result).then(function (res) {
      if (!res || typeof res.status !== 'number') { throw new Error('bad mocked response for ' + key); }
      if (res.streamController) {
        const sc = res.streamController;
        return {
          ok: res.status >= 200 && res.status < 300, status: res.status,
          body: { getReader: function () { return sc.reader(); } },
          text: function () { return Promise.resolve(''); }
        };
      }
      const text = res.body === undefined ? '' : JSON.stringify(res.body);
      return { ok: res.status >= 200 && res.status < 300, status: res.status, text: function () { return Promise.resolve(text); } };
    });
  }

  const sandbox = {
    document: document,
    navigator: { languages: ['en-US', 'en'], language: 'en-US' },
    location: location,
    history: {
      replaceState: function (state, title, url) {
        const q = String(url).indexOf('?');
        location.search = q >= 0 ? String(url).slice(q) : '';
      }
    },
    localStorage: localStorage,
    Blob: FakeBlob,
    URL: fakeURL,
    fetch: fetchMock,
    Event: FakeEvent,
    innerWidth: 1024,
    innerHeight: 768,
    getSelection: function () { return selection; },
    addEventListener: function (type, fn) { (winListeners[type] = winListeners[type] || []).push(fn); },
    removeEventListener: function () {},
    console: { log: sandboxLog, warn: sandboxLog, error: sandboxLog },
    Intl: Intl,
    Date: Date,
    Promise: Promise,
    TextDecoder: TextDecoder,
    setTimeout: setTimeout,
    clearTimeout: clearTimeout
  };
  sandbox.window = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(i18nSource, sandbox, { filename: 'i18n.js' });
  if (options.withKatex) { vm.runInContext(katexSource, sandbox, { filename: 'katex.min.js' }); }

  const exportNames = [
    'state', 't', 'renderMessages', 'renderEntries', 'normalizeEntries', 'setupLanguage',
    'handleLocaleChange', 'setupTheme', 'applyTheme', 'readThemePreference', 'openConfig',
    'closeConfig', 'saveConfig', 'handleSend', 'handleSteer', 'exportCurrentSession',
    'safeExportFileName', 'updateExportButton', 'handlePasswordSave', 'handlePasswordRemove',
    'lockHostNow', 'showLockScreen', 'handleUnlock', 'refreshStatus', 'loadConfig',
    'loadSessions', 'selectSession', 'computeSessionStats', 'renderStats',
    'applyPendingApproval', 'pollApproval', 'decideApproval', 'renderApproval', 'syncComposerForApproval', 'stopApprovalPolling',
    'formatQuoteText', 'normalizeQuoteNewlines', 'buildQuoteInsertion', 'messageQuoteRanges', 'quoteTextOf', 'userQuoteGapText',
    'readQuoteSelection', 'updateQuoteAction', 'hideQuoteAction', 'insertQuoteFromAction'
  ];
  let source = appSource;
  const closing = source.lastIndexOf('})();');
  if (closing < 0) { throw new Error('app.js must close its IIFE'); }
  const exportLines = ['globalThis.__mote = {', '  getEls: function () { return els; },'];
  for (const name of exportNames) { exportLines.push('  ' + name + ': ' + name + ','); }
  exportLines.push('};');
  source = source.slice(0, closing) + '\n' + exportLines.join('\n') + '\n' + source.slice(closing);
  vm.runInContext(source, sandbox, { filename: 'app.js' });
  const mote = sandbox.__mote;
  if (!mote) { throw new Error('app export bridge missing'); }
  return {
    sandbox: sandbox,
    doc: document,
    docEl: docEl,
    nodes: nodes,
    eles: mote.getEls(),
    get els() { return mote.getEls(); },
    mote: mote,
    calls: svc.calls,
    storage: storage,
    events: events,
    logs: logs,
    svc: svc,
    i18n: sandbox.MoteI18n,
    selection: selection,
    fireDocument: function (type, ev) {
      const list = docListeners[type] || [];
      for (let i = 0; i < list.length; i++) { list[i](ev); }
      return ev;
    },
    fireWindow: function (type, ev) {
      const list = winListeners[type] || [];
      for (let i = 0; i < list.length; i++) { list[i](ev); }
      return ev;
    }
  };
}

function callBody(call) { return call.body || {}; }

function lastCall(env, method, path) {
  for (let i = env.calls.length - 1; i >= 0; i--) {
    if (env.calls[i].method === method && env.calls[i].path === path) { return env.calls[i]; }
  }
  return null;
}

function countCalls(env, method, path) {
  let n = 0;
  for (let i = 0; i < env.calls.length; i++) {
    if (env.calls[i].method === method && env.calls[i].path === path) { n++; }
  }
  return n;
}

function hasClass(node, name) { return node && node.classList && node.classList.contains(name); }


async function testStartupSettingsAndTheme() {
  const env = createEnv(makeService());
  await waitRounds();
  const els = env.els;
  const t = env.mote.t;
  assert.equal(env.calls[0].method, 'GET');
  assert.equal(env.calls[0].path, '/api/ui/status');
  assert.equal(env.mote.state.locked, false);
  assert.equal(env.mote.state.currentId, 'sess-1');
  assert.equal(env.mote.state.sessions.length, 1);
  assert.equal(env.mote.state.entries.length, 2);
  assert.equal(els.lockScreen.hidden, true);
  assert.equal(els.appShell.hidden, false);
  assert.equal(els.exportLog.disabled, false);
  assert.equal(env.docEl.getAttribute('data-theme'), 'system');
  assert.equal(els.configTheme.value, 'system');
  assert.equal(els.configSummary.textContent.indexOf('model-a') !== -1, true);

  fire(els.configOpen, 'click');
  await waitRounds();
  assert.equal(els.configPanel.hidden, false);
  assert.equal(els.configProtocol.value, 'anthropic');
  assert.equal(els.configBaseUrl.value, 'https://api.example.test/v1');
  assert.equal(els.configModel.value, 'model-a');
  assert.equal(els.configReasoning.value, 'high');
  assert.equal(els.configSystemPrompt.value, 'Be terse.');
  assert.equal(els.configContextLimit.value, '200000');
  assert.equal(els.configCompactAfter.value, '150000');
  assert.equal(els.configKeepRecent.value, '50');
  assert.equal(els.configSendReasoning.checked, false);
  assert.equal(els.configApiKey.value, '');
  assert.equal(els.configCurrentPassword.value, '');
  assert.equal(els.configNewPassword.value, '');
  assert.equal(els.passwordStatus.textContent, t('security.status_set'));
  assert.equal(els.lockHost.disabled, false);
  assert.equal(els.configCurrentPassword.required, true);
  assert.equal(els.configCurrentPassword.disabled, false);
  assert.equal(els.passwordRemove.disabled, false);
  assert.equal(els.lockHint.textContent, t('security.lock_hint_set'));

  els.configProtocol.value = 'gemini';
  els.configBaseUrl.value = '  https://gemini.example.test/v1  ';
  els.configModel.value = '  gemini-pro  ';
  els.configReasoning.value = 'low';
  els.configSystemPrompt.value = 'Stay brief.\nNo fluff.';
  els.configApiKey.value = 'sk-new-ui-secret-123';
  fire(els.configForm, 'submit');
  await waitRounds();
  let put = lastCall(env, 'PUT', '/api/ui/config');
  assert.ok(put);
  assert.equal(put.body.base_url, 'https://gemini.example.test/v1');
  assert.equal(put.body.model, 'gemini-pro');
  assert.equal(put.body.protocol, 'gemini');
  assert.equal(put.body.reasoning_effort, 'low');
  assert.equal(put.body.system_prompt, 'Stay brief.\nNo fluff.');
  assert.equal(put.body.api_key, 'sk-new-ui-secret-123');
  assert.equal(Object.prototype.hasOwnProperty.call(put.body, 'context_limit_tokens'), false);
  assert.equal(els.configApiKey.value, '');
  assert.equal(env.mote.state.config.protocol, 'gemini');
  assert.equal(els.configMessage.hidden, false);
  assert.equal(els.configMessage.textContent, t('config.saved'));
  assert.equal(hasClass(els.configMessage, 'ok'), true);
  // gemini-pro had no stored context profile, so the response's built-in
  // defaults (128000 / 96000 / 100 / false) are displayed after model switch.
  assert.equal(els.configContextLimit.value, '128000');
  assert.equal(els.configCompactAfter.value, '96000');
  assert.equal(els.configKeepRecent.value, '100');
  assert.equal(els.configSendReasoning.checked, false);

  els.configProtocol.value = 'openai';
  els.configReasoning.value = '';
  els.configSystemPrompt.value = '';
  els.configApiKey.value = '';
  const beforeClear = countCalls(env, 'PUT', '/api/ui/config');
  fire(els.configForm, 'submit');
  await waitRounds();
  assert.equal(countCalls(env, 'PUT', '/api/ui/config'), beforeClear + 1);
  put = lastCall(env, 'PUT', '/api/ui/config');
  assert.equal(put.body.protocol, 'openai');
  assert.equal(put.body.reasoning_effort, '');
  assert.equal(put.body.system_prompt, '');
  assert.equal(Object.prototype.hasOwnProperty.call(put.body, 'api_key'), false);

  els.configTheme.value = 'dark';
  fire(els.configTheme, 'change');
  assert.equal(env.docEl.getAttribute('data-theme'), 'dark');
  assert.equal(env.storage['mote.theme'], 'dark');
  assert.equal(env.mote.state.theme, 'dark');
  els.configTheme.value = 'light';
  fire(els.configTheme, 'change');
  assert.equal(env.docEl.getAttribute('data-theme'), 'light');
  assert.equal(env.storage['mote.theme'], 'light');

  const env2 = createEnv(makeService(), { storage: env.storage });
  await waitRounds();
  assert.equal(env2.docEl.getAttribute('data-theme'), 'light');
  assert.equal(env2.els.configTheme.value, 'light');
  assert.equal(env2.storage['mote.theme'], 'light');
  console.log('testStartupSettingsAndTheme ok');
}


async function testPasswordLockUnlock() {
  const svc = makeService({ password: '' });
  const env = createEnv(svc);
  await waitRounds();
  const els = env.els;
  const t = env.mote.t;
  assert.equal(env.mote.state.config.password_set, false);

  fire(els.configOpen, 'click');
  await waitRounds();
  assert.equal(els.passwordStatus.textContent, t('security.status_unset'));
  assert.equal(els.lockHost.disabled, true);
  assert.equal(els.lockHint.textContent, t('security.lock_hint_unset'));
  assert.equal(els.passwordRemove.disabled, true);
  assert.equal(els.configCurrentPassword.required, false);
  assert.equal(els.configCurrentPassword.disabled, true);

  fire(els.passwordSave, 'click');
  await waitRounds(4);
  assert.equal(els.securityMessage.hidden, false);
  assert.equal(els.securityMessage.textContent, t('security.new_required'));
  assert.equal(countCalls(env, 'PUT', '/api/ui/security/password'), 0);

  els.configCurrentPassword.value = '';
  els.configNewPassword.value = 'alpha-secret-1';
  fire(els.passwordSave, 'click');
  await waitRounds();
  let put = lastCall(env, 'PUT', '/api/ui/security/password');
  assert.ok(put);
  assert.equal(put.body.current_password, '');
  assert.equal(put.body.new_password, 'alpha-secret-1');
  assert.equal(svc.password, 'alpha-secret-1');
  assert.equal(els.configCurrentPassword.value, '');
  assert.equal(els.configNewPassword.value, '');
  assert.equal(env.mote.state.config.password_set, true);
  assert.equal(els.passwordStatus.textContent, t('security.status_set'));
  assert.equal(els.lockHost.disabled, false);
  assert.equal(els.passwordRemove.disabled, false);
  assert.equal(els.configCurrentPassword.required, true);
  assert.equal(els.configCurrentPassword.disabled, false);
  assert.equal(els.securityMessage.hidden, false);
  assert.equal(els.securityMessage.textContent, t('security.saved'));
  assert.equal(hasClass(els.securityMessage, 'ok'), true);

  // A wrong current password is a localized failure and keeps the typed values.
  els.configCurrentPassword.value = 'wrong-current';
  els.configNewPassword.value = 'beta-secret-2';
  fire(els.passwordSave, 'click');
  await waitRounds();
  assert.equal(els.securityMessage.hidden, false);
  assert.equal(els.securityMessage.textContent, t('security.wrong_current'));
  assert.equal(svc.password, 'alpha-secret-1');
  assert.equal(els.configCurrentPassword.value, 'wrong-current');
  assert.equal(els.configNewPassword.value, 'beta-secret-2');

  els.configCurrentPassword.value = 'alpha-secret-1';
  els.configNewPassword.value = 'beta-secret-2';
  fire(els.passwordSave, 'click');
  await waitRounds();
  assert.equal(svc.password, 'beta-secret-2');
  assert.equal(els.configCurrentPassword.value, '');
  assert.equal(els.configNewPassword.value, '');
  assert.equal(els.securityMessage.textContent, t('security.saved'));

  els.configCurrentPassword.value = 'beta-secret-2';
  els.configNewPassword.value = '';
  const securityPutsBefore = countCalls(env, 'PUT', '/api/ui/security/password');
  fire(els.passwordSave, 'click');
  await waitRounds(4);
  assert.equal(els.securityMessage.textContent, t('security.new_required'));
  assert.equal(countCalls(env, 'PUT', '/api/ui/security/password'), securityPutsBefore);

  // Explicit remove action sends an empty new_password with the current one.
  fire(els.passwordRemove, 'click');
  await waitRounds();
  put = lastCall(env, 'PUT', '/api/ui/security/password');
  assert.equal(put.body.current_password, 'beta-secret-2');
  assert.equal(put.body.new_password, '');
  assert.equal(svc.password, '');
  assert.equal(env.mote.state.config.password_set, false);
  assert.equal(els.configCurrentPassword.value, '');
  assert.equal(els.configNewPassword.value, '');
  assert.equal(els.passwordStatus.textContent, t('security.status_unset'));
  assert.equal(els.lockHost.disabled, true);
  assert.equal(els.passwordRemove.disabled, true);
  assert.equal(els.configCurrentPassword.required, false);
  assert.equal(els.securityMessage.textContent, t('security.removed'));

  // Set a password again through the UI, then lock via the enabled button.
  els.configCurrentPassword.value = '';
  els.configNewPassword.value = 'lock-secret-3';
  fire(els.passwordSave, 'click');
  await waitRounds();
  assert.equal(svc.password, 'lock-secret-3');
  assert.equal(els.lockHost.disabled, false);
  const configCallsBeforeLock = countCalls(env, 'GET', '/api/ui/config');
  const sessionCallsBeforeLock = countCalls(env, 'GET', '/api/ui/sessions');
  fire(els.lockHost, 'click');
  await waitRounds();
  assert.equal(svc.locked, true);
  assert.equal(env.mote.state.locked, true);
  assert.equal(env.mote.state.sessions.length, 0);
  assert.equal(env.mote.state.currentId, null);
  assert.equal(env.mote.state.entries.length, 0);
  assert.equal(env.mote.state.pendingSteers.length, 0);
  assert.equal(env.mote.state.config, null);
  assert.equal(els.lockScreen.hidden, false);
  assert.equal(els.appShell.hidden, true);
  assert.equal(els.configPanel.hidden, true);
  assert.equal(els.messages.children.length, 0);
  assert.equal(els.messages.textContent, '');
  assert.equal(els.sessionList.children.length, 0);
  assert.equal(els.statsBar.hidden, true);
  assert.equal(els.exportLog.disabled, true);
  assert.equal(els.configApiKey.value, '');
  assert.equal(els.configCurrentPassword.value, '');
  assert.equal(els.configNewPassword.value, '');
  assert.equal(els.unlockPassword.value, '');
  assert.equal(countCalls(env, 'GET', '/api/ui/config'), configCallsBeforeLock);
  assert.equal(countCalls(env, 'GET', '/api/ui/sessions'), sessionCallsBeforeLock);

  // Wrong unlock password: localized error, lock screen stays, password input cleared.
  els.unlockPassword.value = 'not-the-password';
  fire(els.unlockForm, 'submit');
  await waitRounds();
  assert.equal(env.mote.state.locked, true);
  assert.equal(els.lockScreen.hidden, false);
  assert.equal(els.appShell.hidden, true);
  assert.equal(els.unlockError.hidden, false);
  assert.equal(els.unlockError.textContent, t('lock.wrong_password'));
  assert.equal(els.unlockPassword.value, '');
  assert.equal(els.unlockBtn.disabled, false);
  assert.equal(countCalls(env, 'GET', '/api/ui/config'), configCallsBeforeLock);
  assert.equal(countCalls(env, 'GET', '/api/ui/sessions'), sessionCallsBeforeLock);

  // Correct password: hide the lock screen and reload status/config/sessions.
  const callsBeforeUnlock = env.calls.length;
  els.unlockPassword.value = 'lock-secret-3';
  fire(els.unlockForm, 'submit');
  await waitRounds(20);
  assert.equal(svc.locked, false);
  assert.equal(env.mote.state.locked, false);
  assert.equal(els.lockScreen.hidden, true);
  assert.equal(els.appShell.hidden, false);
  assert.equal(els.unlockPassword.value, '');
  assert.equal(els.unlockError.hidden, true);
  assert.equal(env.mote.state.currentId, 'sess-1');
  assert.equal(env.mote.state.sessions.length, 1);
  assert.equal(env.mote.state.entries.length, 2);
  assert.equal(env.mote.state.config.password_set, true);
  assert.equal(els.exportLog.disabled, false);
  const reloadPaths = env.calls.slice(callsBeforeUnlock).map(function (c) { return c.method + ' ' + c.path; });
  assert.ok(reloadPaths.indexOf('GET /api/ui/status') !== -1);
  assert.ok(reloadPaths.indexOf('GET /api/ui/config') !== -1);
  assert.ok(reloadPaths.indexOf('GET /api/ui/sessions') !== -1);
  assert.ok(reloadPaths.indexOf('GET /api/ui/sessions/sess-1/messages') !== -1);

  for (const secret of ['alpha-secret-1', 'beta-secret-2', 'lock-secret-3', 'not-the-password']) {
    assert.equal(JSON.stringify(env.storage).indexOf(secret), -1, 'password must not enter localStorage');
    assert.equal(JSON.stringify(env.logs).indexOf(secret), -1, 'password must not be logged');
  }
  console.log('testPasswordLockUnlock ok');
}


async function testLockedStartup() {
  const svc = makeService({ lockedInitially: true });
  const env = createEnv(svc);
  await waitRounds();
  const els = env.els;
  assert.equal(env.calls.length, 1);
  assert.equal(env.calls[0].method, 'GET');
  assert.equal(env.calls[0].path, '/api/ui/status');
  assert.equal(env.mote.state.locked, true);
  assert.equal(els.lockScreen.hidden, false);
  assert.equal(els.appShell.hidden, true);
  assert.equal(env.mote.state.sessions.length, 0);
  assert.equal(env.mote.state.currentId, null);
  assert.equal(env.mote.state.entries.length, 0);
  assert.equal(els.exportLog.disabled, true);
  assert.equal(els.hostSchema.textContent, '0');
  assert.equal(env.mote.state.hostConnected, true);

  els.unlockPassword.value = 'open-sesame';
  fire(els.unlockForm, 'submit');
  await waitRounds(20);
  assert.equal(svc.locked, false);
  assert.equal(env.mote.state.locked, false);
  assert.equal(els.lockScreen.hidden, true);
  assert.equal(els.appShell.hidden, false);
  assert.equal(env.mote.state.currentId, 'sess-1');
  assert.equal(env.mote.state.sessions.length, 1);
  assert.equal(env.mote.state.entries.length, 2);
  assert.equal(els.hostSchema.textContent, '2');
  assert.equal(els.exportLog.disabled, false);
  console.log('testLockedStartup ok');
}

async function testSteeringOptimisticBubble() {
  const mainDeferred = deferred();
  const svc = makeService({
    routes: {
      'POST /api/ui/sessions/sess-1/messages': function () { return mainDeferred.promise; },
      'POST /api/ui/sessions/sess-1/steer': function (call) {
        if (call.body && call.body.text === 'too late') {
          return { status: 409, body: { error: { code: 'CONFLICT', message: 'no active turn' } } };
        }
        return { status: 202, body: { accepted: true } };
      }
    }
  });
  const env = createEnv(svc);
  await waitRounds();
  const els = env.els;
  const t = env.mote.t;
  assert.equal(env.mote.state.currentId, 'sess-1');
  assert.equal(els.messages.children.length, 2);

  els.input.value = 'hello';
  fire(els.composer, 'submit');
  await waitRounds(4);
  assert.equal(env.mote.state.sending, true);
  assert.equal(countCalls(env, 'POST', '/api/ui/sessions/sess-1/messages'), 1);
  assert.equal(els.sendBtn.disabled, false);
  assert.equal(els.input.disabled, false);
  assert.equal(els.sendBtn.textContent, t('send.steer'));
  assert.equal(els.sendingIndicator.hidden, false);
  assert.equal(els.sendingSteerHint.hidden, false);
  assert.equal(els.input.value, '');

  // An empty interjection is ignored and does not call the steer endpoint.
  els.input.value = '   ';
  fire(els.composer, 'submit');
  await waitRounds(3);
  assert.equal(countCalls(env, 'POST', '/api/ui/sessions/sess-1/steer'), 0);
  assert.equal(env.mote.state.pendingSteers.length, 0);

  els.input.value = 'steer one';
  fire(els.composer, 'submit');
  await waitRounds();
  const steerCall = lastCall(env, 'POST', '/api/ui/sessions/sess-1/steer');
  assert.ok(steerCall);
  assert.equal(steerCall.body.text, 'steer one');
  assert.equal(env.mote.state.pendingSteers.length, 1);
  assert.equal(env.mote.state.pendingSteers[0], 'steer one');
  assert.equal(els.input.value, '');
  let lastMessage = els.messages.children[els.messages.children.length - 1];
  assert.equal(lastMessage.getAttribute('data-pending-steer'), 'true');
  assert.equal(lastMessage.getAttribute('data-log-seq'), null);
  assert.equal(hasClass(lastMessage, 'pending-steer'), true);
  assert.ok(lastMessage.textContent.indexOf('steer one') !== -1);
  assert.equal(els.messages.children.length, 3);
  assert.equal(countCalls(env, 'POST', '/api/ui/sessions/sess-1/messages'), 1);

  // CONFLICT keeps the entered text and shows the localized conflict message.
  els.input.value = 'too late';
  fire(els.composer, 'submit');
  await waitRounds();
  assert.equal(els.input.value, 'too late');
  assert.equal(els.chatError.hidden, false);
  assert.equal(els.chatError.textContent, t('steer.conflict'));
  assert.equal(env.mote.state.pendingSteers.length, 1);
  assert.equal(countCalls(env, 'POST', '/api/ui/sessions/sess-1/messages'), 1);

  els.input.value = 'steer two';
  fire(els.composer, 'submit');
  await waitRounds();
  assert.equal(env.mote.state.pendingSteers.length, 2);
  assert.equal(els.input.value, '');
  let pending = Array.from(els.messages.children).filter(function (n) { return n.getAttribute && n.getAttribute('data-pending-steer') === 'true'; });
  assert.equal(pending.length, 2);
  assert.ok(pending[1].textContent.indexOf('steer two') !== -1);
  assert.equal(countCalls(env, 'POST', '/api/ui/sessions/sess-1/messages'), 1);

  const finalEntries = [
    { seq: 1, type: 'user/message', time: '2026-01-02T03:04:05Z', data: { text: 'hello' } },
    { seq: 2, type: 'assistant/message', time: '2026-01-02T03:04:06Z', data: { content: 'working' } },
    { seq: 3, type: 'user/message', time: '2026-01-02T03:04:07Z', data: { text: 'steer one' } },
    { seq: 4, type: 'user/message', time: '2026-01-02T03:04:08Z', data: { text: 'steer two' } },
    { seq: 5, type: 'assistant/message', time: '2026-01-02T03:04:09Z', data: { content: 'done' } }
  ];
  svc.entries = finalEntries;
  mainDeferred.resolve({ status: 200, body: { content: 'done', steps: 1, tool_calls: 0, usage: {}, messages: [], entries: finalEntries } });
  await waitRounds(20);
  assert.equal(env.mote.state.sending, false);
  assert.equal(env.mote.state.pendingSteers.length, 0);
  assert.equal(env.mote.state.entries.length, 5);
  assert.equal(els.sendBtn.textContent, t('send'));
  assert.equal(els.sendBtn.disabled, false);
  assert.equal(els.input.disabled, false);
  assert.equal(els.sendingIndicator.hidden, true);
  assert.equal(els.sendingSteerHint.hidden, true);
  pending = Array.from(els.messages.children).filter(function (n) { return n.getAttribute && n.getAttribute('data-pending-steer') === 'true'; });
  assert.equal(pending.length, 0);
  assert.equal(els.messages.children.length, 5);
  assert.equal(countCalls(env, 'POST', '/api/ui/sessions/sess-1/messages'), 1);
  console.log('testSteeringOptimisticBubble ok');
}

async function testExportDownload() {
  const exportDeferred = deferred();
  const svc = makeService({
    routes: {
      'GET /api/ui/sessions/sess-1/export': function () { return exportDeferred.promise; }
    }
  });
  const env = createEnv(svc);
  await waitRounds();
  const els = env.els;
  const t = env.mote.t;
  assert.equal(els.exportLog.disabled, false);
  fire(els.exportLog, 'click');
  await waitRounds(3);
  assert.equal(countCalls(env, 'GET', '/api/ui/sessions/sess-1/export'), 1);
  assert.equal(els.exportLog.disabled, true);

  const exportDoc = {
    format: 'mote-session-log', version: 1, exported_at: '2026-01-06T07:08:09Z',
    session: { id: 'sess-1', title: 'First session' },
    entries: [{ seq: 1, type: 'user/message', data: { text: 'Hello' } }]
  };
  exportDeferred.resolve({ status: 200, body: exportDoc });
  await waitRounds();
  assert.equal(els.exportLog.disabled, false);
  assert.equal(env.events.blobs.length, 1);
  assert.equal(env.events.blobs[0].type, 'application/json');
  assert.deepEqual(JSON.parse(env.events.blobs[0].text), exportDoc);
  assert.equal(env.events.anchors.length, 1);
  assert.equal(env.events.anchors[0].download, 'mote-session-sess-1.json');
  assert.equal(env.events.anchors[0].href, env.events.objectURLs[0]);
  assert.equal(env.events.anchors[0].clicked, 1);
  assert.deepEqual(env.events.revoked, [env.events.objectURLs[0]]);
  assert.equal(env.doc.body.children.length, 0);
  assert.equal(els.chatError.hidden, false);
  assert.equal(hasClass(els.chatError, 'ok'), true);
  assert.equal(els.chatError.textContent, t('export.ready', { filename: 'mote-session-sess-1.json' }));
  assert.equal(env.mote.safeExportFileName('a/b c'), 'mote-session-a_b_c.json');
  assert.equal(env.mote.safeExportFileName('../x').indexOf('/'), -1);

  svc.routes['GET /api/ui/sessions/sess-1/export'] = function () {
    return { status: 500, body: { error: { code: 'INTERNAL', message: 'boom' } } };
  };
  fire(els.exportLog, 'click');
  await waitRounds();
  assert.equal(env.events.anchors.length, 1);
  assert.equal(env.events.blobs.length, 1);
  assert.equal(els.exportLog.disabled, false);
  assert.equal(els.chatError.hidden, false);
  assert.equal(hasClass(els.chatError, 'ok'), false);
  const expected = t('export.failed', { message: t('error.code_message', { code: 'INTERNAL', message: 'boom' }) });
  assert.equal(els.chatError.textContent, expected);
  console.log('testExportDownload ok');
}

async function testContextSettingsAndReasoning() {
  const svc = makeService();
  const env = createEnv(svc);
  await waitRounds();
  const els = env.els;
  const t = env.mote.t;
  fire(els.configOpen, 'click');
  await waitRounds();
  assert.equal(els.configContextLimit.value, '200000');
  assert.equal(els.configCompactAfter.value, '150000');
  assert.equal(els.configKeepRecent.value, '50');
  assert.equal(els.configSendReasoning.checked, false);

  // Saving sends all new per-model fields. A blank threshold is sent as 0 and
  // the response's effective auto threshold (75%) is written back into the form.
  els.configContextLimit.value = '300000';
  els.configCompactAfter.value = '';
  els.configKeepRecent.value = '20';
  els.configSendReasoning.checked = true;
  let before = countCalls(env, 'PUT', '/api/ui/config');
  fire(els.configForm, 'submit');
  await waitRounds();
  assert.equal(countCalls(env, 'PUT', '/api/ui/config'), before + 1);
  let put = lastCall(env, 'PUT', '/api/ui/config');
  assert.equal(put.body.context_limit_tokens, 300000);
  assert.equal(put.body.compact_after_tokens, 0);
  assert.equal(put.body.keep_recent_messages, 20);
  assert.equal(put.body.send_reasoning, true);
  assert.equal(els.configCompactAfter.value, '225000');
  assert.equal(els.configSendReasoning.checked, true);
  assert.equal(env.mote.state.config.context_limit_tokens, 300000);

  // Front-end validation rejects all three bad shapes without issuing a PUT.
  before = countCalls(env, 'PUT', '/api/ui/config');
  els.configContextLimit.value = '0';
  fire(els.configForm, 'submit');
  await waitRounds(4);
  assert.equal(countCalls(env, 'PUT', '/api/ui/config'), before);
  assert.equal(els.configMessage.textContent, t('config.context_limit_invalid'));
  els.configContextLimit.value = '100000';
  els.configCompactAfter.value = '100001';
  fire(els.configForm, 'submit');
  await waitRounds(4);
  assert.equal(countCalls(env, 'PUT', '/api/ui/config'), before);
  assert.equal(els.configMessage.textContent, t('config.compact_after_invalid'));
  els.configCompactAfter.value = '50000';
  els.configKeepRecent.value = '1001';
  fire(els.configForm, 'submit');
  await waitRounds(4);
  assert.equal(countCalls(env, 'PUT', '/api/ui/config'), before);
  assert.equal(els.configMessage.textContent, t('config.keep_recent_invalid'));

  // Restore the successfully saved model-a values, then switch only the model
  // name. Untouched context fields are omitted so model-b's stored values apply
  // and are shown when the save response returns.
  els.configContextLimit.value = '300000';
  els.configCompactAfter.value = '225000';
  els.configKeepRecent.value = '20';
  els.configSendReasoning.checked = true;
  els.configModel.value = 'model-b';
  fire(els.configForm, 'submit');
  await waitRounds();
  put = lastCall(env, 'PUT', '/api/ui/config');
  assert.equal(put.body.model, 'model-b');
  assert.equal(Object.prototype.hasOwnProperty.call(put.body, 'context_limit_tokens'), false);
  assert.equal(Object.prototype.hasOwnProperty.call(put.body, 'compact_after_tokens'), false);
  assert.equal(Object.prototype.hasOwnProperty.call(put.body, 'keep_recent_messages'), false);
  assert.equal(Object.prototype.hasOwnProperty.call(put.body, 'send_reasoning'), false);
  assert.equal(els.configContextLimit.value, '64000');
  assert.equal(els.configCompactAfter.value, '48000');
  assert.equal(els.configKeepRecent.value, '2');
  assert.equal(els.configSendReasoning.checked, true);

  // Editing model-b context fields sends them under model-b only.
  els.configKeepRecent.value = '3';
  els.configSendReasoning.checked = false;
  fire(els.configForm, 'submit');
  await waitRounds();
  put = lastCall(env, 'PUT', '/api/ui/config');
  assert.equal(put.body.model, 'model-b');
  assert.equal(put.body.context_limit_tokens, 64000);
  assert.equal(put.body.compact_after_tokens, 48000);
  assert.equal(put.body.keep_recent_messages, 3);
  assert.equal(put.body.send_reasoning, false);

  // Returning to model-a without touching context fields shows its own values
  // again (300000/225000/20/true) without overwriting them with model-b's.
  els.configModel.value = 'model-a';
  fire(els.configForm, 'submit');
  await waitRounds();
  put = lastCall(env, 'PUT', '/api/ui/config');
  assert.equal(put.body.model, 'model-a');
  assert.equal(Object.prototype.hasOwnProperty.call(put.body, 'context_limit_tokens'), false);
  assert.equal(els.configContextLimit.value, '300000');
  assert.equal(els.configCompactAfter.value, '225000');
  assert.equal(els.configKeepRecent.value, '20');
  assert.equal(els.configSendReasoning.checked, true);
  assert.equal(svc.contexts['model-b'].keep_recent_messages, 3);
  assert.equal(svc.contexts['model-b'].send_reasoning, false);
  console.log('testContextSettingsAndReasoning ok');
}

async function testApprovalCardApproveReject() {
  let pendingNow = {
    id: 'apr-101', tool: 'read_file', description: 'Read the external release notes',
    action: 'read', target: 'D:\\outside\\notes.txt', reason: 'path resolves outside the workspace',
    workspace: 'D:\\work\\repo'
  };
  const mainDeferred = deferred();
  let decisionDeferred = deferred();
  let postCount = 0;
  const svc = makeService({
    routes: {
      'POST /api/ui/sessions/sess-1/messages': function () { return mainDeferred.promise; },
      'GET /api/ui/sessions/sess-1/approval': function () { return { status: 200, body: { pending: pendingNow ? copy(pendingNow) : null } }; },
      'POST /api/ui/sessions/sess-1/approval': function (call) { postCount++; return decisionDeferred.promise; }
    }
  });
  const env = createEnv(svc);
  await waitRounds();
  const els = env.els;
  const t = env.mote.t;
  assert.equal(env.mote.state.currentId, 'sess-1');
  els.input.value = 'do the thing';
  fire(els.composer, 'submit');
  await waitRounds(4);
  assert.equal(env.mote.state.sending, true);
  assert.equal(env.mote.state.approval, null);
  assert.equal(els.approvalCard.hidden, true);
  assert.equal(els.composer.hidden, false);

  await env.mote.pollApproval(env.mote.state.approvalPollSeq);
  await waitRounds(4);
  assert.equal(env.mote.state.approval && env.mote.state.approval.id, 'apr-101');
  assert.equal(els.approvalCard.hidden, false);
  assert.equal(els.composer.hidden, true);
  assert.equal(els.input.disabled, true);
  assert.equal(els.sendBtn.disabled, true);
  assert.equal(els.approvalDescription.textContent, pendingNow.description);
  assert.equal(els.approvalTool.textContent, 'read_file');
  assert.equal(els.approvalAction.textContent, 'read');
  assert.equal(els.approvalTarget.textContent, pendingNow.target);
  assert.equal(els.approvalReason.textContent, pendingNow.reason);
  assert.equal(els.approvalWorkspace.textContent, pendingNow.workspace);
  assert.equal(els.approvalReasonRow.hidden, false);
  assert.equal(els.approvalApprove.textContent, t('approval.approve'));
  assert.equal(els.approvalReject.textContent, t('approval.reject'));
  assert.equal(els.approvalApprove.disabled, false);
  assert.equal(els.approvalReject.disabled, false);
  assert.equal(els.approvalMessage.hidden, true);
  assert.equal(env.mote.state.approval.description, 'Read the external release notes');

  // Normal chat input is blocked while the approval card replaces the composer.
  els.input.value = 'blocked while waiting';
  fire(els.composer, 'submit');
  await waitRounds(3);
  assert.equal(countCalls(env, 'POST', '/api/ui/sessions/sess-1/messages'), 1);
  assert.equal(env.mote.state.approval.id, 'apr-101');

  const approveCall = els.approvalApprove.click();
  await waitRounds(2);
  assert.equal(postCount, 1);
  const decisionCall = lastCall(env, 'POST', '/api/ui/sessions/sess-1/approval');
  assert.equal(decisionCall.body.id, 'apr-101');
  assert.equal(decisionCall.body.approve, true);
  assert.equal(decisionCall.headers['X-Mote-Web'], '1');
  assert.equal(env.mote.state.approvalSubmitting, true);
  assert.equal(els.approvalApprove.disabled, true);
  assert.equal(els.approvalReject.disabled, true);
  assert.equal(els.approvalApprove.textContent, t('approval.submitting'));
  // A second click while submitting must not post again.
  els.approvalApprove.click();
  await waitRounds(2);
  assert.equal(postCount, 1);

  pendingNow = null;
  decisionDeferred.resolve({ status: 200, body: { ok: true, id: 'apr-101', approve: true } });
  await waitRounds(8);
  assert.equal(env.mote.state.approval, null);
  assert.equal(env.mote.state.approvalSubmitting, false);
  assert.equal(els.approvalCard.hidden, true);
  assert.equal(els.composer.hidden, false);
  assert.equal(els.input.disabled, false);
  assert.equal(els.sendBtn.disabled, false);
  assert.equal(env.mote.state.sending, true);
  assert.equal(els.sendingIndicator.hidden, false);

  // A second approval in the same turn shows a fresh card; reject posts false.
  pendingNow = {
    id: 'apr-102', tool: 'shell', description: 'Run the cleanup command',
    action: 'shell', target: 'del C:\\temp\\old.log', reason: 'references a path outside the workspace',
    workspace: 'D:\\work\\repo'
  };
  decisionDeferred = deferred();
  await env.mote.pollApproval(env.mote.state.approvalPollSeq);
  await waitRounds(4);
  assert.equal(env.mote.state.approval.id, 'apr-102');
  assert.equal(els.approvalDescription.textContent, 'Run the cleanup command');
  assert.equal(els.approvalTool.textContent, 'shell');
  els.approvalReject.click();
  await waitRounds(2);
  assert.equal(postCount, 2);
  const rejectCall = lastCall(env, 'POST', '/api/ui/sessions/sess-1/approval');
  assert.equal(rejectCall.body.id, 'apr-102');
  assert.equal(rejectCall.body.approve, false);
  pendingNow = null;
  decisionDeferred.resolve({ status: 200, body: { ok: true, id: 'apr-102', approve: false } });
  await waitRounds(8);
  assert.equal(env.mote.state.approval, null);
  assert.equal(els.approvalCard.hidden, true);
  assert.equal(els.composer.hidden, false);
  assert.equal(env.mote.state.sending, true);

  // A pending approval that disappears (canceled externally) clears the card.
  pendingNow = { id: 'apr-103', tool: 'write_file', description: 'Write outside', action: 'write', target: '/tmp/x', reason: 'outside', workspace: '/w' };
  await env.mote.pollApproval(env.mote.state.approvalPollSeq);
  await waitRounds(4);
  assert.equal(env.mote.state.approval.id, 'apr-103');
  pendingNow = null;
  await env.mote.pollApproval(env.mote.state.approvalPollSeq);
  await waitRounds(4);
  assert.equal(env.mote.state.approval, null);
  assert.equal(els.approvalCard.hidden, true);
  assert.equal(els.composer.hidden, false);
  assert.equal(env.mote.state.sending, true);

  // Nothing is pending any more; finishing the original send restores input.
  const finalEntries = [{ seq: 9, type: 'assistant/message', time: '2026-01-02T03:04:06Z', data: { content: 'finished' } }];
  mainDeferred.resolve({ status: 200, body: { content: 'finished', steps: 1, tool_calls: 0, usage: {}, messages: [], entries: finalEntries } });
  await waitRounds(14);
  assert.equal(env.mote.state.sending, false);
  assert.equal(els.approvalCard.hidden, true);
  assert.equal(els.composer.hidden, false);
  assert.equal(els.input.disabled, false);
  assert.equal(els.sendBtn.disabled, false);
  assert.equal(els.sendingIndicator.hidden, true);
  console.log('testApprovalCardApproveReject ok');
}

async function testApprovalStaleConflictAndRetryableError() {
  // 409 on decision: clear the stale card, keep the send pending, show localized alert.
  let pendingNow = { id: 'apr-201', tool: 'shell', description: 'Run outside command', action: 'shell', target: 'ls /root', reason: 'outside', workspace: '/w' };
  const mainDeferred = deferred();
  let decisionDeferred = deferred();
  let postCount = 0;
  const svc = makeService({
    routes: {
      'POST /api/ui/sessions/sess-1/messages': function () { return mainDeferred.promise; },
      'GET /api/ui/sessions/sess-1/approval': function () { return { status: 200, body: { pending: pendingNow ? copy(pendingNow) : null } }; },
      'POST /api/ui/sessions/sess-1/approval': function () { postCount++; return decisionDeferred.promise; }
    }
  });
  const env = createEnv(svc);
  await waitRounds();
  const els = env.els;
  const t = env.mote.t;
  els.input.value = 'run it';
  fire(els.composer, 'submit');
  await waitRounds(4);
  await env.mote.pollApproval(env.mote.state.approvalPollSeq);
  await waitRounds(4);
  assert.equal(env.mote.state.approval.id, 'apr-201');
  els.approvalApprove.click();
  await waitRounds(2);
  pendingNow = null;
  decisionDeferred.resolve({ status: 409, body: { error: { code: 'CONFLICT', message: 'approval id is stale or does not match the pending request' } } });
  await waitRounds(8);
  assert.equal(env.mote.state.approval, null);
  assert.equal(env.mote.state.approvalSubmitting, false);
  assert.equal(els.approvalCard.hidden, true);
  assert.equal(els.composer.hidden, false);
  assert.equal(els.input.disabled, false);
  assert.equal(els.sendBtn.disabled, false);
  assert.equal(env.mote.state.sending, true);
  assert.equal(els.chatError.hidden, false);
  assert.equal(els.chatError.textContent, t('approval.stale'));

  // Network / server error on decision: keep the card and allow retry.
  pendingNow = { id: 'apr-202', tool: 'read_file', description: 'Retryable external read', action: 'read', target: '/etc/hosts', reason: 'outside', workspace: '/w' };
  decisionDeferred = deferred();
  await env.mote.pollApproval(env.mote.state.approvalPollSeq);
  await waitRounds(4);
  assert.equal(env.mote.state.approval.id, 'apr-202');
  els.approvalApprove.click();
  await waitRounds(2);
  decisionDeferred.resolve({ status: 500, body: { error: { code: 'INTERNAL', message: 'boom' } } });
  await waitRounds(8);
  assert.equal(env.mote.state.approval.id, 'apr-202');
  assert.equal(els.approvalCard.hidden, false);
  assert.equal(els.approvalApprove.disabled, false);
  assert.equal(els.approvalReject.disabled, false);
  assert.equal(els.approvalMessage.hidden, false);
  assert.notEqual(els.approvalMessage.textContent.indexOf('boom'), -1);
  assert.equal(env.mote.state.approvalSubmitting, false);

  decisionDeferred = deferred();
  els.approvalApprove.click();
  await waitRounds(2);
  assert.equal(postCount, 3);
  pendingNow = null;
  decisionDeferred.resolve({ status: 200, body: { ok: true, id: 'apr-202', approve: true } });
  await waitRounds(8);
  assert.equal(env.mote.state.approval, null);
  assert.equal(els.approvalCard.hidden, true);
  mainDeferred.resolve({ status: 200, body: { content: 'ok', steps: 1, tool_calls: 0, usage: {}, messages: [], entries: [] } });
  await waitRounds(14);
  assert.equal(env.mote.state.sending, false);

  // Transient poll failure must not freeze polling: a later poll still shows the card.
  const svc2 = makeService({
    routes: {
      'POST /api/ui/sessions/sess-1/messages': function () { return deferredSend.promise; },
      'GET /api/ui/sessions/sess-1/approval': function () { return getFail ? { status: 502, body: { error: { code: 'INTERNAL', message: 'gateway down' } } } : { status: 200, body: { pending: copy(retryPending) } }; },
      'POST /api/ui/sessions/sess-1/approval': function () { return { status: 200, body: { ok: true, id: 'apr-301', approve: false } }; }
    }
  });
  const deferredSend = deferred();
  let getFail = true;
  const retryPending = { id: 'apr-301', tool: 'shell', description: 'Recovered pending card', action: 'shell', target: 'ls /tmp', reason: 'outside', workspace: '/w' };
  const env2 = createEnv(svc2);
  await waitRounds();
  env2.els.input.value = 'go';
  fire(env2.els.composer, 'submit');
  await waitRounds(4);
  await env2.mote.pollApproval(env2.mote.state.approvalPollSeq);
  await waitRounds(4);
  assert.equal(env2.mote.state.sending, true);
  assert.equal(env2.mote.state.approval, null);
  assert.equal(env2.els.approvalCard.hidden, true);
  getFail = false;
  await env2.mote.pollApproval(env2.mote.state.approvalPollSeq);
  await waitRounds(4);
  assert.equal(env2.mote.state.approval.id, 'apr-301');
  assert.equal(env2.els.approvalCard.hidden, false);
  assert.equal(env2.els.composer.hidden, true);
  env2.els.approvalReject.click();
  await waitRounds(4);
  assert.equal(env2.mote.state.approval, null);
  deferredSend.resolve({ status: 200, body: { content: 'ok', steps: 1, tool_calls: 0, usage: {}, messages: [], entries: [] } });
  await waitRounds(14);
  assert.equal(env2.mote.state.sending, false);
  console.log('testApprovalStaleConflictAndRetryableError ok');
}

function makeStreamController() {
  const queue = [];
  let waiter = null;
  let closed = false;
  const sc = {
    cancelled: 0,
    push: function (chunk) {
      if (closed) { return; }
      if (waiter) { const w = waiter; waiter = null; w({ value: chunk, done: false }); }
      else { queue.push(chunk); }
    },
    close: function () {
      if (closed) { return; }
      closed = true;
      if (waiter) { const w = waiter; waiter = null; w({ value: undefined, done: true }); }
    },
    reader: function () {
      return {
        read: function () {
          if (queue.length) { return Promise.resolve({ value: queue.shift(), done: false }); }
          if (closed) { return Promise.resolve({ value: undefined, done: true }); }
          return new Promise(function (resolve) { waiter = resolve; });
        },
        cancel: function () { sc.cancelled++; queue.length = 0; closed = true; return Promise.resolve(); }
      };
    }
  };
  return sc;
}

function sseFrame(ev) {
  return 'event: ' + ev.type + '\ndata: ' + JSON.stringify(ev) + '\n\n';
}

function findClass(node, cls) {
  if (!node) { return null; }
  if (node.classList && node.classList.contains(cls)) { return node; }
  const kids = node.children || [];
  for (let i = 0; i < kids.length; i++) {
    const found = findClass(kids[i], cls);
    if (found) { return found; }
  }
  return null;
}

function liveNode(env) {
  const kids = env.els.messages.children;
  for (let i = 0; i < kids.length; i++) {
    if (kids[i].getAttribute && kids[i].getAttribute('data-streaming') === 'true') { return kids[i]; }
  }
  return null;
}

function findSSECall(env) {
  return env.calls.find(function (c) { return c.path.indexOf('/messages/stream') !== -1; }) || null;
}

async function testStreamingIncrementalToolAndDoneConvergence() {
  const sc = makeStreamController();
  const finalEntries = [
    { seq: 1, type: 'user/message', time: '2026-01-02T03:04:05Z', data: { text: 'Hello' } },
    { seq: 2, type: 'assistant/message', time: '2026-01-02T03:04:06Z', data: { content: 'Hi there' } },
    { seq: 3, type: 'user/message', time: '2026-01-02T03:04:07Z', data: { text: 'hello' } },
    { seq: 4, type: 'assistant/message', time: '2026-01-02T03:04:08Z', data: { content: 'Hello world' } }
  ];
  const svc = makeService({
    config: { streaming: true },
    routes: {
      'POST /api/ui/sessions/sess-1/messages/stream': function () { return { status: 200, streamController: sc }; }
    }
  });
  const env = createEnv(svc);
  await waitRounds();
  const els = env.els;
  assert.equal(env.mote.state.config.streaming, true);
  els.input.value = 'hello';
  fire(els.composer, 'submit');
  await waitRounds(6);
  assert.equal(env.mote.state.sending, true);
  assert.equal(countCalls(env, 'POST', '/api/ui/sessions/sess-1/messages'), 0);
  const call = findSSECall(env);
  assert.ok(call, 'streaming endpoint was not called');
  assert.equal(call.headers['X-Mote-Web'], '1');
  assert.equal(call.headers['Accept'], 'text/event-stream');
  assert.equal(call.body.text, 'hello');
  let live = liveNode(env);
  assert.ok(live, 'live assistant bubble missing after send');
  assert.ok(findClass(live, 'live-content'));

  sc.push(sseFrame({ type: 'step_started', step: 1 }));
  await waitRounds(2);
  live = liveNode(env);
  assert.equal(findClass(live, 'stream-status').textContent, env.mote.t('stream.step', { step: '1' }));

  sc.push(sseFrame({ type: 'reasoning_delta', step: 1, delta: 'think ' }));
  await waitRounds(2);
  live = liveNode(env);
  assert.equal(findClass(live, 'reasoning-text').textContent, 'think ');
  assert.equal(findClass(live, 'live-reasoning').hidden, false);

  const text1 = sseFrame({ type: 'text_delta', step: 1, delta: 'Hel' });
  sc.push(text1.slice(0, 9));
  await waitRounds(2);
  sc.push(text1.slice(9) + sseFrame({ type: 'text_delta', step: 1, delta: 'lo' }));
  await waitRounds(2);
  live = liveNode(env);
  assert.equal(findClass(live, 'live-content').textContent, 'Hello');
  assert.equal(findClass(live, 'reasoning-text').textContent, 'think ');

  sc.push(sseFrame({ type: 'tool_call_started', step: 1, index: 0, call_id: 'c1', name: 'read_file' }));
  await waitRounds(2);
  live = liveNode(env);
  let rows = findClass(live, 'live-tools').children;
  assert.equal(rows.length, 1);
  assert.equal(rows[0].getAttribute('data-tool-state'), 'running');
  assert.ok(rows[0].textContent.indexOf('read_file') !== -1);
  assert.ok(rows[0].textContent.indexOf(env.mote.t('stream.tool_running')) !== -1);

  sc.push(sseFrame({ type: 'tool_call_completed', step: 1, index: 0, call_id: 'c1', name: 'read_file', arguments: '{"path":"a.txt"}' }));
  sc.push(sseFrame({ type: 'tool_result', step: 1, index: 0, call_id: 'c1', name: 'read_file', content: 'contents', is_error: false }));
  await waitRounds(3);
  live = liveNode(env);
  rows = findClass(live, 'live-tools').children;
  assert.equal(rows.length, 1);
  assert.equal(rows[0].getAttribute('data-tool-state'), 'done');
  assert.ok(rows[0].textContent.indexOf('a.txt') !== -1);
  assert.ok(rows[0].textContent.indexOf(env.mote.t('stream.tool_done')) !== -1);

  const done = {
    type: 'done',
    response: { content: 'Hello world', steps: 1, tool_calls: 1, usage: {}, messages: [], entries: copy(finalEntries) }
  };
  sc.push(sseFrame(done));
  await waitRounds(16);
  assert.equal(env.mote.state.sending, false);
  assert.equal(env.mote.state.live, null);
  assert.equal(liveNode(env), null, 'live bubble must disappear after done');
  assert.equal(env.mote.state.entries.length, 4);
  const rendered = els.messages.textContent;
  assert.equal(rendered.split('Hello world').length - 1, 1, 'done content must not be duplicated');
  assert.equal(els.sendingIndicator.hidden, true);
  console.log('testStreamingIncrementalToolAndDoneConvergence ok');
}

async function testStreamingErrorAndDisconnectCleanup() {
  const sc = makeStreamController();
  const svc = makeService({
    config: { streaming: true },
    routes: {
      'POST /api/ui/sessions/sess-1/messages/stream': function () { return { status: 200, streamController: sc }; }
    }
  });
  const env = createEnv(svc);
  await waitRounds();
  const els = env.els;
  els.input.value = 'will fail';
  fire(els.composer, 'submit');
  await waitRounds(6);
  sc.push(sseFrame({ type: 'text_delta', step: 1, delta: 'partial' }));
  await waitRounds(2);
  assert.equal(findClass(liveNode(env), 'live-content').textContent, 'partial');
  sc.push(sseFrame({ type: 'error', error: { code: 'INTERNAL', message: 'provider exploded' } }));
  await waitRounds(12);
  assert.equal(env.mote.state.sending, false);
  assert.equal(env.mote.state.live, null);
  assert.equal(liveNode(env), null, 'live bubble must be cleared on error');
  assert.equal(env.mote.state.entries.length, 2, 'failed turn leaves previous entries intact');
  assert.equal(els.chatError.hidden, false);
  assert.ok(els.chatError.textContent.indexOf('provider exploded') !== -1);
  assert.equal(els.input.value, 'will fail', 'failed input restored for retry');

  const sc2 = makeStreamController();
  const svc2 = makeService({
    config: { streaming: true },
    routes: {
      'POST /api/ui/sessions/sess-1/messages/stream': function () { return { status: 200, streamController: sc2 }; }
    }
  });
  const env2 = createEnv(svc2);
  await waitRounds();
  env2.els.input.value = 'cut off';
  fire(env2.els.composer, 'submit');
  await waitRounds(6);
  sc2.push(sseFrame({ type: 'text_delta', step: 1, delta: 'half' }));
  await waitRounds(2);
  sc2.close();
  await waitRounds(12);
  assert.equal(env2.mote.state.sending, false);
  assert.equal(env2.mote.state.live, null);
  assert.equal(liveNode(env2), null);
  assert.equal(env2.els.chatError.hidden, false);
  assert.ok(env2.els.chatError.textContent.indexOf(env2.mote.t('stream.disconnected')) !== -1);
  console.log('testStreamingErrorAndDisconnectCleanup ok');
}

async function testStreamingConfigToggleUsesNonStreamPath() {
  const svc = makeService({ config: { streaming: true } });
  const env = createEnv(svc);
  await waitRounds();
  const els = env.els;
  fire(els.configOpen, 'click');
  await waitRounds();
  assert.equal(els.configStreaming.checked, true, 'streaming checkbox must default to checked when config.streaming is true');

  els.configStreaming.checked = false;
  fire(els.configForm, 'submit');
  await waitRounds();
  const put = lastCall(env, 'PUT', '/api/ui/config');
  assert.ok(put);
  assert.equal(put.body.streaming, false);
  assert.equal(env.mote.state.config.streaming, false);
  assert.equal(els.configStreaming.checked, false);

  fire(els.configClose, 'click');
  els.input.value = 'off path';
  fire(els.composer, 'submit');
  await waitRounds(14);
  assert.equal(countCalls(env, 'POST', '/api/ui/sessions/sess-1/messages'), 1);
  assert.equal(countCalls(env, 'POST', '/api/ui/sessions/sess-1/messages/stream'), 0);
  assert.equal(env.mote.state.sending, false);
  assert.equal(env.mote.state.live, null);

  env.mote.state.config.streaming = true;
  els.input.value = 'on path';
  fire(els.composer, 'submit');
  await waitRounds(14);
  assert.equal(countCalls(env, 'POST', '/api/ui/sessions/sess-1/messages'), 1);
  assert.equal(countCalls(env, 'POST', '/api/ui/sessions/sess-1/messages/stream'), 1);
  console.log('testStreamingConfigToggleUsesNonStreamPath ok');
}

async function testStreamingWithApprovalCoexist() {
  const sc = makeStreamController();
  let pendingNow = null;
  const finalEntries = [
    { seq: 1, type: 'user/message', time: '2026-01-02T03:04:05Z', data: { text: 'Hello' } },
    { seq: 2, type: 'assistant/message', time: '2026-01-02T03:04:06Z', data: { content: 'Hi there' } },
    { seq: 3, type: 'user/message', time: '2026-01-02T03:04:07Z', data: { text: 'needs approval' } },
    { seq: 4, type: 'assistant/message', time: '2026-01-02T03:04:08Z', data: { content: 'approved result' } }
  ];
  const svc = makeService({
    config: { streaming: true },
    routes: {
      'POST /api/ui/sessions/sess-1/messages/stream': function () { return { status: 200, streamController: sc }; },
      'GET /api/ui/sessions/sess-1/approval': function () { return { status: 200, body: { pending: pendingNow ? copy(pendingNow) : null } }; },
      'POST /api/ui/sessions/sess-1/approval': function () { pendingNow = null; return { status: 200, body: { ok: true, id: 'apr-stream-1', approve: true } }; }
    }
  });
  const env = createEnv(svc);
  await waitRounds();
  const els = env.els;
  els.input.value = 'needs approval';
  fire(els.composer, 'submit');
  await waitRounds(6);
  sc.push(sseFrame({ type: 'step_started', step: 1 }));
  sc.push(sseFrame({ type: 'text_delta', step: 1, delta: 'before approval ' }));
  await waitRounds(3);
  assert.equal(findClass(liveNode(env), 'live-content').textContent, 'before approval ');

  pendingNow = { id: 'apr-stream-1', tool: 'shell', description: 'Run outside command', action: 'shell', target: 'ls /tmp', reason: 'outside', workspace: '/w' };
  await env.mote.pollApproval(env.mote.state.approvalPollSeq);
  await waitRounds(4);
  assert.equal(env.mote.state.sending, true);
  assert.equal(env.mote.state.approval.id, 'apr-stream-1');
  assert.equal(els.approvalCard.hidden, false);
  assert.equal(els.composer.hidden, true);
  assert.ok(liveNode(env), 'live bubble remains while approval card is pending');
  assert.equal(findClass(liveNode(env), 'live-content').textContent, 'before approval ');

  els.approvalApprove.click();
  await waitRounds(6);
  assert.equal(env.mote.state.approval, null);
  assert.equal(els.approvalCard.hidden, true);
  assert.equal(env.mote.state.sending, true);

  sc.push(sseFrame({ type: 'text_delta', step: 1, delta: 'after approval' }));
  await waitRounds(2);
  assert.equal(findClass(liveNode(env), 'live-content').textContent, 'before approval after approval');

  svc.sessions[0].title = 'Renamed after approved stream';
  svc.sessions[0].updated_at = '2026-01-05T08:09:10Z';
  sc.push(sseFrame({ type: 'done', response: { content: 'approved result', steps: 1, tool_calls: 0, usage: {}, messages: [], entries: copy(finalEntries) } }));
  await waitRounds(16);
  assert.equal(env.mote.state.sending, false);
  assert.equal(env.mote.state.live, null);
  assert.equal(liveNode(env), null);
  assert.ok(els.messages.textContent.indexOf('approved result') !== -1);
  assert.equal(env.mote.state.currentId, 'sess-1');
  assert.equal(env.mote.state.approval, null);
  assert.equal(els.approvalCard.hidden, true);
  assert.equal(env.mote.state.sessions[0].title, 'Renamed after approved stream');
  assert.ok(els.sessionList.textContent.indexOf('Renamed after approved stream') !== -1, 'post-approval streaming done must refresh the sidebar title');
  assert.equal(els.sessionList.textContent.indexOf('First session'), -1);
  console.log('testStreamingWithApprovalCoexist ok');
}

function keydownEvent(key) {
  return { type: 'keydown', key: key, target: null, currentTarget: null, defaultPrevented: false, preventDefault: function () { this.defaultPrevented = true; } };
}

function findTag(node, tag) {
  if (!node) { return null; }
  if (node.tagName === tag) { return node; }
  const kids = node.children || [];
  for (let i = 0; i < kids.length; i++) {
    const found = findTag(kids[i], tag);
    if (found) { return found; }
  }
  return null;
}

function findTagByClass(node, tag, cls) {
  if (!node) { return null; }
  if (node.tagName === tag && hasClass(node, cls)) { return node; }
  const kids = node.children || [];
  for (let i = 0; i < kids.length; i++) {
    const found = findTagByClass(kids[i], tag, cls);
    if (found) { return found; }
  }
  return null;
}

async function testSettingsTabsKeyboardAndStatePersistence() {
  const env = createEnv(makeService());
  await waitRounds();
  const els = env.els;
  const t = env.mote.t;
  fire(els.configOpen, 'click');
  await waitRounds();
  assert.equal(env.mote.state.configTab, 'model');
  assert.equal(els.configPanelModel.hidden, false);
  assert.equal(els.configPanelGeneration.hidden, true);
  assert.equal(els.configPanelAppearance.hidden, true);
  assert.equal(els.configPanelSecurity.hidden, true);
  assert.equal(els.configTabModel.getAttribute('aria-selected'), 'true');
  assert.equal(els.configTabGeneration.getAttribute('aria-selected'), 'false');
  assert.equal(els.configTabSecurity.getAttribute('aria-selected'), 'false');
  assert.equal(els.configTabModel.getAttribute('tabindex'), '0');
  assert.equal(els.configTabGeneration.getAttribute('tabindex'), '-1');
  assert.equal(hasClass(els.configTabModel, 'active'), true);
  assert.equal(hasClass(els.configTabGeneration, 'active'), false);
  assert.equal(els.configCliLanguage.children.length, 12);
  assert.deepEqual(els.configCliLanguage.children.map(function (o) { return o.value; }), Array.from(env.i18n.languages, function (l) { return l.code; }));
  assert.deepEqual(els.configCliLanguage.children.map(function (o) { return o.textContent; }), Array.from(env.i18n.languages, function (l) { return l.name; }));
  assert.equal(els.configCliLanguage.value, 'en');

  // Type into every tab without saving, then leave a validation error visible.
  els.configBaseUrl.value = 'https://changed.example.test/v1';
  els.configModel.value = 'unsaved-model';
  els.configApiKey.value = 'sk-unsaved-tab-secret';
  els.configSystemPrompt.value = 'unsaved prompt';
  els.configContextLimit.value = '0';
  els.configTheme.value = 'dark';
  els.configCliLanguage.value = 'ja';
  els.configNewPassword.value = 'unsaved-password';
  fire(els.configForm, 'submit');
  await waitRounds(3);
  assert.equal(els.configMessage.hidden, false);
  assert.equal(els.configMessage.textContent, t('config.context_limit_invalid'));
  const errorText = els.configMessage.textContent;
  els.configContextLimit.value = '321000';

  // Mouse switch to the generation tab keeps every unsaved value and the error.
  els.configTabGeneration.click();
  assert.equal(env.mote.state.configTab, 'generation');
  assert.equal(els.configPanelModel.hidden, true);
  assert.equal(els.configPanelGeneration.hidden, false);
  assert.equal(els.configTabGeneration.getAttribute('aria-selected'), 'true');
  assert.equal(els.configTabModel.getAttribute('aria-selected'), 'false');
  assert.equal(els.configMessage.hidden, false);
  assert.equal(els.configMessage.textContent, errorText);
  assert.equal(els.configSystemPrompt.value, 'unsaved prompt');
  assert.equal(els.configContextLimit.value, '321000');
  assert.equal(els.configBaseUrl.value, 'https://changed.example.test/v1');
  assert.equal(els.configModel.value, 'unsaved-model');
  assert.equal(els.configApiKey.value, 'sk-unsaved-tab-secret');
  assert.equal(els.configTheme.value, 'dark');
  assert.equal(els.configCliLanguage.value, 'ja');
  assert.equal(els.configNewPassword.value, 'unsaved-password');

  // ArrowRight, End, ArrowRight (wrap), ArrowLeft (wrap), Home.
  let ev = keydownEvent('ArrowRight');
  els.configTabGeneration.dispatch('keydown', ev);
  assert.equal(ev.defaultPrevented, true);
  assert.equal(env.mote.state.configTab, 'appearance');
  assert.equal(els.configPanelAppearance.hidden, false);
  assert.equal(els.configPanelGeneration.hidden, true);
  assert.equal(FakeNode.lastFocused, els.configTabAppearance);
  assert.equal(els.configTabAppearance.getAttribute('tabindex'), '0');
  assert.equal(els.configTabGeneration.getAttribute('tabindex'), '-1');

  els.configTabAppearance.dispatch('keydown', keydownEvent('End'));
  assert.equal(env.mote.state.configTab, 'security');
  assert.equal(els.configPanelSecurity.hidden, false);
  assert.equal(FakeNode.lastFocused, els.configTabSecurity);

  els.configTabSecurity.dispatch('keydown', keydownEvent('ArrowRight'));
  assert.equal(env.mote.state.configTab, 'model');
  assert.equal(els.configPanelModel.hidden, false);
  assert.equal(els.configPanelSecurity.hidden, true);

  els.configTabModel.dispatch('keydown', keydownEvent('ArrowLeft'));
  assert.equal(env.mote.state.configTab, 'security');
  assert.equal(els.configPanelSecurity.hidden, false);

  els.configTabSecurity.dispatch('keydown', keydownEvent('Home'));
  assert.equal(env.mote.state.configTab, 'model');
  assert.equal(els.configPanelModel.hidden, false);

  const ignored = keydownEvent('Tab');
  els.configTabModel.dispatch('keydown', ignored);
  assert.equal(ignored.defaultPrevented, false);
  assert.equal(env.mote.state.configTab, 'model');

  // Everything typed survives visiting every tab.
  assert.equal(els.configBaseUrl.value, 'https://changed.example.test/v1');
  assert.equal(els.configModel.value, 'unsaved-model');
  assert.equal(els.configApiKey.value, 'sk-unsaved-tab-secret');
  assert.equal(els.configSystemPrompt.value, 'unsaved prompt');
  assert.equal(els.configContextLimit.value, '321000');
  assert.equal(els.configTheme.value, 'dark');
  assert.equal(els.configCliLanguage.value, 'ja');
  assert.equal(els.configNewPassword.value, 'unsaved-password');
  assert.equal(els.configMessage.textContent, errorText);

  // Save while another tab is visible: hidden-tab values are still submitted
  // and the current tab is not reset by the response.
  els.configTabSecurity.click();
  assert.equal(env.mote.state.configTab, 'security');
  fire(els.configForm, 'submit');
  await waitRounds();
  const put = lastCall(env, 'PUT', '/api/ui/config');
  assert.ok(put);
  assert.equal(put.body.base_url, 'https://changed.example.test/v1');
  assert.equal(put.body.model, 'unsaved-model');
  assert.equal(put.body.protocol, 'anthropic');
  assert.equal(put.body.cli_language, 'ja');
  assert.equal(put.body.system_prompt, 'unsaved prompt');
  assert.equal(put.body.context_limit_tokens, 321000);
  assert.equal(put.body.api_key, 'sk-unsaved-tab-secret');
  assert.equal(env.mote.state.configTab, 'security');
  assert.equal(els.configPanelSecurity.hidden, false);
  assert.equal(els.configPanelModel.hidden, true);
  assert.equal(els.configMessage.hidden, false);
  assert.equal(hasClass(els.configMessage, 'ok'), true);
  assert.equal(els.configApiKey.value, '');
  assert.equal(env.mote.state.config.cli_language, 'ja');

  // Escape still closes the modal; reopening always selects the first tab.
  const esc = { type: 'keydown', key: 'Escape', defaultPrevented: false, preventDefault: function () { this.defaultPrevented = true; } };
  env.fireDocument('keydown', esc);
  assert.equal(esc.defaultPrevented, true);
  assert.equal(els.configPanel.hidden, true);
  fire(els.configOpen, 'click');
  await waitRounds();
  assert.equal(els.configPanel.hidden, false);
  assert.equal(env.mote.state.configTab, 'model');
  assert.equal(els.configPanelModel.hidden, false);
  assert.equal(els.configPanelGeneration.hidden, true);
  assert.equal(els.configPanelSecurity.hidden, true);
  assert.equal(els.configTabModel.getAttribute('aria-selected'), 'true');
  assert.equal(els.configCliLanguage.value, 'ja', 'saved cli_language is refilled from the config');
  console.log('testSettingsTabsKeyboardAndStatePersistence ok');
}

async function testModelsFetchListLoadingFailureAndReuse() {
  let pending = null;
  const svc = makeService({ config: { protocol: 'openai', base_url: 'https://api.example.test/v1' } });
  svc.onModelRequest = function () { return pending.promise; };
  const env = createEnv(svc);
  await waitRounds();
  const els = env.els;
  const t = env.mote.t;
  const modelsPath = '/api/ui/config/models';
  fire(els.configOpen, 'click');
  await waitRounds();
  assert.equal(els.configApiKey.value, '');

  // Local validation: empty URL, invalid URL, and an empty key that cannot be reused.
  els.configBaseUrl.value = '   ';
  els.configApiKey.value = '';
  fire(els.configModelsFetch, 'click');
  await waitRounds(3);
  assert.equal(els.configModelsStatus.hidden, false);
  assert.equal(els.configModelsStatus.textContent, t('config.models.need_url'));
  assert.equal(hasClass(els.configModelsStatus, 'error'), true);
  assert.equal(els.configModelsFetch.disabled, false);
  assert.equal(countCalls(env, 'POST', modelsPath), 0);

  els.configBaseUrl.value = 'ftp://bad.example/v1';
  els.configApiKey.value = 'sk-typed-model-secret';
  fire(els.configModelsFetch, 'click');
  await waitRounds(3);
  assert.equal(els.configModelsStatus.textContent, t('config.models.invalid_url'));
  assert.equal(countCalls(env, 'POST', modelsPath), 0);

  els.configBaseUrl.value = 'https://other.example.test/v1';
  els.configApiKey.value = '';
  fire(els.configModelsFetch, 'click');
  await waitRounds(3);
  assert.equal(els.configModelsStatus.textContent, t('config.models.need_key'));
  assert.equal(countCalls(env, 'POST', modelsPath), 0);

  // A valid fetch: deferred response lets us inspect loading state.
  pending = deferred();
  els.configBaseUrl.value = 'https://new.example.test/v1';
  els.configProtocol.value = 'anthropic';
  els.configApiKey.value = 'sk-typed-model-secret';
  els.configModel.value = 'manual-model';
  els.configSystemPrompt.value = 'keep this prompt';
  fire(els.configModelsFetch, 'click');
  await waitRounds(3);
  assert.equal(countCalls(env, 'POST', modelsPath), 1);
  const call = lastCall(env, 'POST', modelsPath);
  assert.equal(call.headers['X-Mote-Web'], '1');
  assert.equal(call.body.base_url, 'https://new.example.test/v1');
  assert.equal(call.body.protocol, 'anthropic');
  assert.equal(call.body.api_key, 'sk-typed-model-secret');
  assert.equal(els.configModelsFetch.disabled, true);
  assert.equal(els.configModelsFetch.getAttribute('aria-busy'), 'true');
  assert.equal(els.configModelsSpinner.hidden, false);
  assert.equal(els.configModelsFetchLabel.textContent, t('config.models.fetching'));
  assert.equal(els.configModelsStatus.textContent, t('config.models.fetching'));
  assert.equal(els.configModel.value, 'manual-model');

  // A second click while loading is ignored.
  fire(els.configModelsFetch, 'click');
  await waitRounds(2);
  assert.equal(countCalls(env, 'POST', modelsPath), 1);

  pending.resolve({ status: 200, body: { models: ['zeta-model', 'alpha-model'] } });
  await waitRounds(8);
  assert.equal(els.configModelsFetch.disabled, false);
  assert.equal(els.configModelsFetch.getAttribute('aria-busy'), 'false');
  assert.equal(els.configModelsSpinner.hidden, true);
  assert.equal(els.configModelsFetchLabel.textContent, t('config.models.fetch'));
  assert.equal(els.configModelsStatus.hidden, false);
  assert.equal(hasClass(els.configModelsStatus, 'ok'), true);
  assert.equal(els.configModelsStatus.textContent, t('config.models.loaded', { count: '2' }));
  assert.equal(els.configModelsList.hidden, false);
  assert.equal(els.configModelsList.children.length, 2);
  assert.equal(els.configModelsList.children[0].tagName, 'BUTTON');
  assert.equal(els.configModelsList.children[0].type, 'button');
  assert.equal(els.configModelsList.children[0].getAttribute('data-model'), 'zeta-model');
  assert.equal(els.configModelsList.children[1].textContent, 'alpha-model');
  assert.equal(els.configModelOptions.children.length, 2);
  assert.equal(els.configModelOptions.children[1].value, 'alpha-model');

  // Clicking an option fills the model input; manual typing still works.
  els.configModelsList.children[1].click();
  assert.equal(els.configModel.value, 'alpha-model');
  assert.equal(hasClass(els.configModelsList.children[1], 'selected'), true);
  assert.equal(hasClass(els.configModelsList.children[0], 'selected'), false);
  els.configModel.value = 'typed-manually';
  assert.equal(els.configModel.value, 'typed-manually');

  // Fetching never clears form fields or leaks the key into storage/logs/DOM.
  assert.equal(els.configBaseUrl.value, 'https://new.example.test/v1');
  assert.equal(els.configApiKey.value, 'sk-typed-model-secret');
  assert.equal(els.configSystemPrompt.value, 'keep this prompt');
  assert.equal(els.configTheme.value, 'system');
  assert.equal(JSON.stringify(env.storage).indexOf('sk-typed-model-secret'), -1);
  assert.equal(JSON.stringify(env.logs).indexOf('sk-typed-model-secret'), -1);
  assert.equal(els.configPanel.textContent.indexOf('sk-typed-model-secret'), -1);

  // Failure: the inline error is localized, the key is redacted even if the
  // upstream/Host message echoes it, and the button becomes clickable again.
  pending = deferred();
  fire(els.configModelsFetch, 'click');
  await waitRounds(3);
  assert.equal(els.configModelsFetch.disabled, true);
  pending.resolve({ status: 502, body: { error: { code: 'MODEL_LIST_FAILED', message: 'upstream said sk-typed-model-secret bad' } } });
  await waitRounds(8);
  const expectedFailed = t('config.models.failed', { message: t('error.code_message', { code: 'MODEL_LIST_FAILED', message: 'upstream said [redacted] bad' }) });
  assert.equal(els.configModelsStatus.textContent, expectedFailed);
  assert.equal(hasClass(els.configModelsStatus, 'error'), true);
  assert.equal(els.configModelsStatus.textContent.indexOf('sk-typed-model-secret'), -1);
  assert.equal(els.configModelsFetch.disabled, false);
  assert.equal(els.configModelsSpinner.hidden, true);
  assert.equal(els.configModelsList.hidden, true);
  assert.equal(els.configModel.value, 'typed-manually');
  assert.equal(els.configBaseUrl.value, 'https://new.example.test/v1');
  assert.equal(els.configApiKey.value, 'sk-typed-model-secret');
  assert.equal(els.configSystemPrompt.value, 'keep this prompt');
  assert.equal(JSON.stringify(env.storage).indexOf('sk-typed-model-secret'), -1);
  assert.equal(JSON.stringify(env.logs).indexOf('sk-typed-model-secret'), -1);
  assert.equal(els.configPanel.textContent.indexOf('sk-typed-model-secret'), -1);

  // Timeout and empty-list codes map to dedicated localized messages.
  pending = deferred();
  fire(els.configModelsFetch, 'click');
  await waitRounds(3);
  pending.resolve({ status: 504, body: { error: { code: 'MODEL_LIST_TIMEOUT', message: 'timed out' } } });
  await waitRounds(8);
  assert.equal(els.configModelsStatus.textContent, t('config.models.timeout'));
  assert.equal(els.configModelsFetch.disabled, false);

  pending = deferred();
  fire(els.configModelsFetch, 'click');
  await waitRounds(3);
  pending.resolve({ status: 200, body: { models: [] } });
  await waitRounds(8);
  assert.equal(els.configModelsStatus.textContent, t('config.models.empty'));
  assert.equal(els.configModelsFetch.disabled, false);

  // Retry after failures succeeds.
  pending = deferred();
  fire(els.configModelsFetch, 'click');
  await waitRounds(3);
  pending.resolve({ status: 200, body: { models: ['retry-model'] } });
  await waitRounds(8);
  assert.equal(els.configModelsStatus.textContent, t('config.models.loaded', { count: '1' }));
  assert.equal(els.configModelsList.children[0].textContent, 'retry-model');

  // Saved-key reuse: blank key + identical base URL/protocol sends no api_key
  // field, while changing either one without a key is blocked locally.
  let reuseCall = null;
  const svc2 = makeService();
  svc2.onModelRequest = function (call) { reuseCall = call; return { status: 200, body: { models: ['claude-reused'] } }; };
  const env2 = createEnv(svc2);
  await waitRounds();
  fire(env2.els.configOpen, 'click');
  await waitRounds();
  assert.equal(env2.els.configApiKey.value, '');
  assert.equal(env2.els.configBaseUrl.value, 'https://api.example.test/v1');
  assert.equal(env2.els.configProtocol.value, 'anthropic');
  fire(env2.els.configModelsFetch, 'click');
  await waitRounds(8);
  assert.ok(reuseCall);
  assert.equal(Object.prototype.hasOwnProperty.call(reuseCall.body, 'api_key'), false);
  assert.equal(reuseCall.body.base_url, 'https://api.example.test/v1');
  assert.equal(reuseCall.body.protocol, 'anthropic');
  assert.equal(env2.els.configModelsStatus.textContent, env2.mote.t('config.models.loaded', { count: '1' }));
  assert.equal(countCalls(env2, 'POST', modelsPath), 1);

  env2.els.configBaseUrl.value = 'https://elsewhere.example.test/v1';
  fire(env2.els.configModelsFetch, 'click');
  await waitRounds(3);
  assert.equal(env2.els.configModelsStatus.textContent, env2.mote.t('config.models.need_key'));
  assert.equal(countCalls(env2, 'POST', modelsPath), 1);

  env2.els.configBaseUrl.value = 'https://api.example.test/v1';
  env2.els.configProtocol.value = 'openai';
  fire(env2.els.configModelsFetch, 'click');
  await waitRounds(3);
  assert.equal(env2.els.configModelsStatus.textContent, env2.mote.t('config.models.need_key'));
  assert.equal(countCalls(env2, 'POST', modelsPath), 1);

  // Closing while a request is in flight invalidates the late response.
  let late = deferred();
  const svc3 = makeService();
  svc3.onModelRequest = function () { return late.promise; };
  const env3 = createEnv(svc3);
  await waitRounds();
  fire(env3.els.configOpen, 'click');
  await waitRounds();
  fire(env3.els.configModelsFetch, 'click');
  await waitRounds(3);
  assert.equal(env3.els.configModelsFetch.disabled, true);
  fire(env3.els.configClose, 'click');
  await waitRounds(2);
  assert.equal(env3.els.configPanel.hidden, true);
  late.resolve({ status: 200, body: { models: ['stale-model'] } });
  await waitRounds(8);
  fire(env3.els.configOpen, 'click');
  await waitRounds();
  assert.equal(env3.els.configModelsStatus.hidden, true);
  assert.equal(env3.els.configModelsList.hidden, true);
  assert.equal(env3.els.configModelsFetch.disabled, false);
  assert.equal(env3.els.configModelsList.children.length, 0);
  console.log('testModelsFetchListLoadingFailureAndReuse ok');
}

async function testMarkdownStreamingAndDoneConvergence() {
  function countTag(node, tag) {
    let n = 0;
    (function walk(x) { if (!x) { return; } if (x.tagName === tag) { n++; } (x.children || []).forEach(walk); })(node);
    return n;
  }
  function countClass(node, cls) {
    let n = 0;
    (function walk(x) { if (!x) { return; } if (hasClass(x, cls)) { n++; } (x.children || []).forEach(walk); })(node);
    return n;
  }
  const sc = makeStreamController();
  const TICK = String.fromCharCode(96);
  const d1 = '## Tit';
  const d2 = '<b>bold</b> <img src=x onerror=alert(1)> and **bo';
  const d3 = 'ld** ' + TICK + 'co';
  const d4 = 'de' + TICK + ' [safe](https://safe.example/x) [bad](javascript:alert(1))';
  const d5 = '\n\n| Name | Value |\n| :--- | ---: |\n| **A** | ' + TICK + 'b' + TICK + ' |\n\n';
  const d6 = 'Inline math $E=mc^2$ costs $5.';
  const finalContent = d1 + d2 + d3 + d4 + d5 + d6;
  const finalEntries = [
    { seq: 1, type: 'user/message', time: '2026-01-02T03:04:05Z', data: { text: 'render md' } },
    { seq: 2, type: 'assistant/message', time: '2026-01-02T03:04:08Z', data: { content: finalContent } }
  ];
  const svc = makeService({
    config: { streaming: true },
    routes: {
      'POST /api/ui/sessions/sess-1/messages/stream': function () { return { status: 200, streamController: sc }; }
    }
  });
  const env = createEnv(svc, { withKatex: true });
  await waitRounds();
  const els = env.els;
  els.input.value = 'render md';
  fire(els.composer, 'submit');
  await waitRounds(6);
  sc.push(sseFrame({ type: 'step_started', step: 1 }));
  sc.push(sseFrame({ type: 'text_delta', step: 1, delta: d1 }));
  await waitRounds(2);
  let live = liveNode(env);
  assert.ok(live, 'live bubble missing');
  let content = findClass(live, 'live-content');
  assert.ok(hasClass(content, 'md'), 'live content must use the Markdown renderer');
  assert.ok(findTag(content, 'H2'), 'partial streaming Markdown should render a heading');
  assert.equal(content.textContent, 'Tit');

  sc.push(sseFrame({ type: 'text_delta', step: 1, delta: d2 }));
  await waitRounds(2);
  live = liveNode(env);
  content = findClass(live, 'live-content');
  assert.equal(findTag(content, 'IMG'), null, 'IMG raw HTML must never become an element');
  assert.equal(findTag(content, 'SCRIPT'), null);
  assert.equal(findTag(content, 'B').textContent, 'bold', 'allowlisted inline HTML renders while streaming');
  assert.equal(content.textContent.indexOf('onerror'), -1, 'dangerous raw HTML is stripped, not echoed');
  assert.equal(content.textContent.indexOf('<img'), -1);
  assert.equal(findTag(content, 'STRONG'), null, 'unclosed emphasis stays literal');

  sc.push(sseFrame({ type: 'text_delta', step: 1, delta: d3 }));
  await waitRounds(2);
  content = findClass(liveNode(env), 'live-content');
  assert.ok(findTag(content, 'STRONG'), 'emphasis appears once its closing delimiter streams in');
  assert.equal(findTag(content, 'CODE'), null, 'an unclosed code span stays literal until its closing backtick arrives');
  assert.equal(findTag(content, 'IMG'), null);

  sc.push(sseFrame({ type: 'text_delta', step: 1, delta: d4 }));
  await waitRounds(2);
  content = findClass(liveNode(env), 'live-content');
  assert.ok(findTag(content, 'CODE'), 'inline code appears incrementally once closed');
  const liveLinks = [];
  (function walk(n) { if (n.tagName === 'A') { liveLinks.push(n); } (n.children || []).forEach(walk); })(content);
  assert.equal(liveLinks.length, 1, 'only the safe link becomes an anchor');
  assert.equal(liveLinks[0].getAttribute('href'), 'https://safe.example/x');
  assert.ok(content.textContent.indexOf('javascript:alert(1)') !== -1, 'rejected link stays visible as literal text');

  sc.push(sseFrame({ type: 'text_delta', step: 1, delta: d5 }));
  await waitRounds(2);
  content = findClass(liveNode(env), 'live-content');
  const liveTable = findTag(content, 'TABLE');
  assert.ok(liveTable, 'GFM table renders in the live stream bubble');
  assert.equal(findTag(liveTable, 'TH').textContent, 'Name');
  assert.equal(findTag(liveTable, 'TD').textContent, 'A');
  assert.ok(findTag(liveTable, 'THEAD'));
  assert.ok(findTag(liveTable, 'TBODY'));

  sc.push(sseFrame({ type: 'text_delta', step: 1, delta: d6 }));
  await waitRounds(2);
  content = findClass(liveNode(env), 'live-content');
  assert.equal(countClass(content, 'katex'), 1, 'only $E=mc^2$ is typeset, not the $5 price');
  assert.ok(findTag(content, 'MATH'), 'KaTeX MathML appears in the live stream bubble');
  assert.ok(content.textContent.indexOf('$5.') !== -1, 'currency stays literal');

  sc.push(sseFrame({ type: 'done', response: { content: finalContent, steps: 1, tool_calls: 0, usage: {}, messages: [], entries: copy(finalEntries) } }));
  await waitRounds(16);
  assert.equal(env.mote.state.sending, false);
  assert.equal(env.mote.state.live, null);
  assert.equal(liveNode(env), null, 'live bubble disappears after done');
  assert.equal(findClass(els.messages, 'live-content'), null);
  const assistant = els.messages.children.filter(function (n) { return n.getAttribute && n.getAttribute('data-log-seq') === '2'; })[0];
  assert.ok(assistant);
  const finalBody = findTagByClass(assistant, 'DIV', 'msg-content');
  assert.ok(finalBody);
  assert.ok(hasClass(finalBody, 'md'));
  assert.ok(findTag(finalBody, 'H2'));
  assert.ok(findTag(finalBody, 'STRONG'));
  assert.ok(findTag(finalBody, 'CODE'));
  assert.equal(findTag(finalBody, 'IMG'), null);
  assert.equal(findTag(finalBody, 'SCRIPT'), null);
  assert.equal(findTag(finalBody, 'B').textContent, 'bold');
  const finalTable = findTag(finalBody, 'TABLE');
  assert.ok(finalTable, 'the committed render also contains the table');
  assert.equal(findTag(finalTable, 'TH').textContent, 'Name');
  assert.equal(findTag(finalTable, 'TD').textContent, 'A');
  assert.equal(countTag(finalBody, 'TABLE'), 1, 'table is rendered exactly once in the committed message');
  assert.equal(countClass(finalBody, 'katex'), 1, 'the committed message typesets the same single formula');
  const finalLink = findTag(finalBody, 'A');
  assert.ok(finalLink);
  assert.equal(finalLink.getAttribute('href'), 'https://safe.example/x');
  assert.equal(finalLink.getAttribute('target'), '_blank');
  assert.equal(finalLink.getAttribute('rel'), 'noopener noreferrer');
  assert.equal(els.messages.textContent.split('Tit').length - 1, 1, 'done must not duplicate the streamed heading');
  console.log('testMarkdownStreamingAndDoneConvergence ok');
}

async function testSendRefreshesSessionTitleInSidebar() {
  function sidebarTitles(env) {
    const out = [];
    function walk(n) {
      if (!n) { return; }
      if (hasClass(n, 'session-title')) { out.push(n.textContent); }
      const kids = n.children || [];
      for (let i = 0; i < kids.length; i++) { walk(kids[i]); }
    }
    walk(env.els.sessionList);
    return out;
  }
  function activeSessionButton(env) {
    const items = env.els.sessionList.children;
    for (let i = 0; i < items.length; i++) {
      const btn = items[i].children && items[i].children[0];
      if (btn && hasClass(btn, 'session-item') && hasClass(btn, 'active')) { return btn; }
    }
    return null;
  }

  // 1) Non-streaming send: the Host title tool has already changed svc.sessions;
  // only the GET /api/ui/sessions after the send returns the new title.
  const pendingSend = deferred();
  const nonstream = makeService({
    routes: {
      'POST /api/ui/sessions/sess-1/messages': function () {
        nonstream.sessions[0].title = 'Renamed by non-stream title tool';
        nonstream.sessions[0].updated_at = '2026-01-05T06:07:08Z';
        return pendingSend.promise;
      }
    }
  });
  const env = createEnv(nonstream);
  await waitRounds();
  const els = env.els;
  assert.deepEqual(sidebarTitles(env), ['First session']);
  const listCallsBefore = countCalls(env, 'GET', '/api/ui/sessions');
  const messageCallsBefore = countCalls(env, 'GET', '/api/ui/sessions/sess-1/messages');
  const nonstreamEntries = copy(nonstream.entries).concat([
    { seq: 3, type: 'user/message', time: '2026-01-05T06:07:08Z', data: { text: 'rename this chat' } },
    { seq: 4, type: 'assistant/message', time: '2026-01-05T06:07:09Z', data: { content: 'Done' } }
  ]);
  els.messages.scrollHeight = 640;
  els.input.value = 'rename this chat';
  fire(els.composer, 'submit');
  await waitRounds(6);
  assert.equal(env.mote.state.sending, true);
  assert.equal(countCalls(env, 'POST', '/api/ui/sessions/sess-1/messages'), 1);
  assert.deepEqual(sidebarTitles(env), ['First session'], 'sidebar must not change before the send response');
  els.input.value = 'draft typed while waiting';
  pendingSend.resolve({ status: 200, body: { content: 'Done', steps: 1, tool_calls: 1, usage: {}, messages: [], entries: nonstreamEntries } });
  await waitRounds(18);
  assert.equal(env.mote.state.sending, false);
  assert.equal(env.mote.state.currentId, 'sess-1', 'the selected session must not change after the list refresh');
  assert.equal(env.mote.state.sessions[0].title, 'Renamed by non-stream title tool');
  assert.deepEqual(sidebarTitles(env), ['Renamed by non-stream title tool']);
  assert.equal(countCalls(env, 'GET', '/api/ui/sessions'), listCallsBefore + 1, 'post-send refresh must fetch the session list once');
  assert.equal(countCalls(env, 'GET', '/api/ui/sessions/sess-1/messages'), messageCallsBefore, 'refresh must not reload or re-select the current session');
  assert.equal(env.mote.state.entries.length, 4);
  assert.equal(els.messages.scrollTop, 640, 'list refresh must not reset the message scroll position');
  assert.equal(els.input.value, 'draft typed while waiting', 'list refresh must not clear the composer draft');
  assert.ok(activeSessionButton(env), 'current session must remain active in the sidebar after refresh');
  assert.equal(env.mote.state.approval, null);
  assert.equal(els.approvalCard.hidden, true);
  console.log('testSendRefreshesSessionTitleInSidebar non-stream ok');

  // 2) Streaming send: the sidebar keeps the old title until done; the done
  // response commits entries, then the list refresh shows the new title while
  // the current selection, draft and scroll position survive.
  const sc = makeStreamController();
  const streaming = makeService({
    config: { streaming: true },
    routes: {
      'POST /api/ui/sessions/sess-1/messages/stream': function () { return { status: 200, streamController: sc }; }
    }
  });
  const env2 = createEnv(streaming);
  await waitRounds();
  const els2 = env2.els;
  assert.deepEqual(sidebarTitles(env2), ['First session']);
  const listCallsBefore2 = countCalls(env2, 'GET', '/api/ui/sessions');
  const messageCallsBefore2 = countCalls(env2, 'GET', '/api/ui/sessions/sess-1/messages');
  const streamEntries = copy(streaming.entries).concat([
    { seq: 3, type: 'user/message', time: '2026-01-05T07:08:09Z', data: { text: 'stream title topic' } },
    { seq: 4, type: 'assistant/message', time: '2026-01-05T07:08:10Z', data: { content: 'Streamed title done' } }
  ]);
  els2.messages.scrollHeight = 520;
  els2.input.value = 'stream title topic';
  fire(els2.composer, 'submit');
  await waitRounds(6);
  assert.equal(env2.mote.state.sending, true);
  assert.ok(liveNode(env2), 'streaming bubble must be visible before done');
  els2.input.value = 'draft during stream';
  sc.push(sseFrame({ type: 'step_started', step: 1 }));
  sc.push(sseFrame({ type: 'text_delta', step: 1, delta: 'Working' }));
  await waitRounds(3);
  streaming.sessions[0].title = 'Renamed by streamed title tool';
  streaming.sessions[0].updated_at = '2026-01-05T07:08:11Z';
  assert.deepEqual(sidebarTitles(env2), ['First session'], 'sidebar must keep the old title while streaming is still active');
  sc.push(sseFrame({ type: 'done', response: { content: 'Streamed title done', steps: 1, tool_calls: 1, usage: {}, messages: [], entries: streamEntries } }));
  await waitRounds(20);
  assert.equal(env2.mote.state.sending, false);
  assert.equal(env2.mote.state.live, null);
  assert.equal(liveNode(env2), null);
  assert.equal(env2.mote.state.currentId, 'sess-1', 'streaming done refresh must keep the selected session');
  assert.equal(env2.mote.state.sessions[0].title, 'Renamed by streamed title tool');
  assert.deepEqual(sidebarTitles(env2), ['Renamed by streamed title tool'], 'sidebar must show the new title after streaming done without reload');
  assert.equal(countCalls(env2, 'GET', '/api/ui/sessions'), listCallsBefore2 + 1, 'streaming done must refresh the session list once');
  assert.equal(countCalls(env2, 'GET', '/api/ui/sessions/sess-1/messages'), messageCallsBefore2, 'streaming done refresh must not re-select the session');
  assert.equal(env2.mote.state.entries.length, 4);
  assert.equal(els2.messages.textContent.indexOf('Streamed title done') !== -1, true);
  assert.equal(els2.messages.scrollTop, 520, 'list refresh after done must not reset the message scroll position');
  assert.equal(els2.input.value, 'draft during stream', 'list refresh after done must not clear the composer draft');
  assert.ok(activeSessionButton(env2), 'streamed session must remain active after refresh');
  assert.equal(env2.mote.state.approval, null);
  assert.equal(els2.approvalCard.hidden, true);
  console.log('testSendRefreshesSessionTitleInSidebar ok');
}

function collectClass(node, cls, out) {
  out = out || [];
  if (!node) { return out; }
  if (node.classList && node.classList.contains(cls)) { out.push(node); }
  const kids = node.children || [];
  for (let i = 0; i < kids.length; i++) { collectClass(kids[i], cls, out); }
  return out;
}

function collectTag(node, tag, out) {
  out = out || [];
  if (!node) { return out; }
  if (node.tagName === tag) { out.push(node); }
  const kids = node.children || [];
  for (let i = 0; i < kids.length; i++) { collectTag(kids[i], tag, out); }
  return out;
}

function findTextNode(node, needle) {
  if (!node) { return null; }
  if (node.nodeType === 3) { return node.textContent.indexOf(needle) !== -1 ? node : null; }
  const kids = node.children || [];
  for (let i = 0; i < kids.length; i++) {
    const found = findTextNode(kids[i], needle);
    if (found) { return found; }
  }
  return null;
}

function firstTextNode(node) {
  if (!node) { return null; }
  if (node.nodeType === 3) { return node.textContent !== '' ? node : null; }
  const kids = node.children || [];
  for (let i = 0; i < kids.length; i++) {
    const found = firstTextNode(kids[i]);
    if (found) { return found; }
  }
  return null;
}

function quoteRect(left, top, width, height) {
  return { left: left, top: top, right: left + width, bottom: top + height, width: width, height: height };
}

function selectOffsets(env, textNode, start, end, rect) {
  const range = new FakeRange();
  range.setStart(textNode, start);
  range.setEnd(textNode, end);
  range._rect = rect || quoteRect(140, 220, 240, 20);
  env.selection.addRange(range);
  env.fireDocument('selectionchange', { type: 'selectionchange' });
  return range;
}

function selectNeedle(env, root, needle, rect) {
  const textNode = findTextNode(root, needle);
  if (!textNode) { throw new Error('quote test text not found: ' + needle); }
  const start = textNode.textContent.indexOf(needle);
  return selectOffsets(env, textNode, start, start + needle.length, rect);
}

function clearEnvSelection(env) {
  env.selection.removeAllRanges();
  env.fireDocument('selectionchange', { type: 'selectionchange' });
}

function findAncestorClass(node, cls) {
  for (let cur = node; cur; cur = cur.parentNode) {
    if (cur.classList && cur.classList.contains(cls)) { return cur; }
  }
  return null;
}

function altQuoteEvent(target) {
  return {
    type: 'keydown', key: 'q', code: 'KeyQ', altKey: true, ctrlKey: false, metaKey: false, shiftKey: false,
    isComposing: false, target: target || null, defaultPrevented: false, stopped: false,
    preventDefault: function () { this.defaultPrevented = true; },
    stopPropagation: function () { this.stopped = true; }
  };
}

function fireAltQ(env, target) {
  const ev = altQuoteEvent(target);
  env.fireDocument('keydown', ev);
  return ev;
}


async function testQuoteFormattingPure() {
  const env = createEnv(makeService());
  await waitRounds();
  const m = env.mote;
  assert.equal(m.normalizeQuoteNewlines('a\r\nb\rc'), 'a\nb\nc');
  assert.equal(m.formatQuoteText('第一行\r\n\r\n第二行\r第三行'), '> 第一行\n> \n> 第二行\n> 第三行');
  assert.equal(m.formatQuoteText(''), '> ');
  assert.equal(m.formatQuoteText('a\n\nb'), '> a\n> \n> b');
  assert.equal(m.formatQuoteText('  indented\n\ttab'), '>   indented\n> \ttab');
  let plan = m.buildQuoteInsertion('', 0, 0, 'line1\r\n\r\nline2');
  assert.equal(plan.formattedQuote, '> line1\n> \n> line2');
  assert.equal(plan.value, '> line1\n> \n> line2\n\n');
  assert.equal(plan.selectionStart, plan.value.length);
  assert.equal(plan.selectionEnd, plan.value.length);
  plan = m.buildQuoteInsertion('hello', 5, 5, 'quote');
  assert.equal(plan.value, 'hello\n\n> quote\n\n');
  assert.equal(plan.selectionStart, plan.value.length);
  plan = m.buildQuoteInsertion('before after', 7, 7, 'quote');
  assert.equal(plan.value, 'before \n\n> quote\n\nafter');
  assert.equal(plan.value.slice(0, plan.selectionStart), 'before \n\n> quote\n\n');
  assert.equal(plan.value.slice(plan.selectionEnd), 'after');
  plan = m.buildQuoteInsertion('left middle right', 5, 11, 'chosen');
  assert.equal(plan.value, 'left \n\n> chosen\n\n right');
  assert.equal(plan.selectionStart, 17);
  plan = m.buildQuoteInsertion('hello', 0, 5, 'q');
  assert.equal(plan.value, '> q\n\n');
  assert.equal(plan.selectionStart, plan.value.length);
  plan = m.buildQuoteInsertion('a\n', 2, 2, 'q');
  assert.equal(plan.value, 'a\n\n> q\n\n');
  plan = m.buildQuoteInsertion('a\n\n', 3, 3, 'q');
  assert.equal(plan.value, 'a\n\n> q\n\n');
  plan = m.buildQuoteInsertion('x\n\ny', 1, 1, 'q');
  assert.equal(plan.value, 'x\n\n> q\n\ny');
  assert.equal(plan.value.slice(plan.selectionStart), 'y');
  assert.equal(m.buildQuoteInsertion('', 0, 0, ' \n\t '), null);
  assert.equal(m.buildQuoteInsertion('draft', 5, 5, ''), null);
  let ranges = m.messageQuoteRanges('intro\n> one\n> two\n\nafter');
  assert.equal(ranges.length, 1);
  assert.equal('intro\n> one\n> two\n\nafter'.slice(ranges[0].start, ranges[0].end), '> one\n> two');
  assert.equal(m.quoteTextOf('  > one\n>\n>  two'), 'one\n\n two');
  assert.equal(m.messageQuoteRanges('    > code\nx > inline\n>').length, 0);
  assert.equal(m.messageQuoteRanges('>').length, 0);
  ranges = m.messageQuoteRanges('> alpha\nmid\n\n   > beta\n> gamma');
  assert.equal(ranges.length, 2);
  assert.equal(m.quoteTextOf('> alpha'), 'alpha');
  assert.equal(m.quoteTextOf('   > beta\n> gamma'), 'beta\ngamma');
  assert.equal(m.userQuoteGapText('\n\n', false, true), ' ');
  assert.equal(m.userQuoteGapText('\n\n', true, true), ' ');
  assert.equal(m.userQuoteGapText('\n\n\n', false, true), '\n');
  assert.equal(m.userQuoteGapText('\n', false, true), '\n');
  assert.equal(m.userQuoteGapText('\n\n', false, false), '\n\n');
  assert.equal(m.userQuoteGapText('\n\nAB\n\n', true, true), ' AB ');
  console.log('testQuoteFormattingPure ok');
}

async function testQuoteUserRenderAndClickSend() {
  const entries = [
    { seq: 1, type: 'user/message', time: '2026-01-02T03:04:05Z', data: { text: 'Please keep this draft intact.' } },
    { seq: 2, type: 'assistant/message', time: '2026-01-02T03:04:06Z', data: { content: 'Answer intro\n\nSelectable answer text here.\n\n> existing assistant quote' } },
    { seq: 3, type: 'user/message', time: '2026-01-02T03:04:07Z', data: { text: 'Before\n\n> quoted <script>alert(1)</script> & <img src=x onerror=alert(1)>\n> second line\n\nAfter text' } }
  ];
  let svc;
  svc = makeService({
    entries: copy(entries),
    routes: {
      'POST /api/ui/sessions/sess-1/messages': function (call) {
        const sent = call.body && call.body.text;
        const next = copy(svc.entries).concat([{ seq: 4, type: 'user/message', time: '2026-01-02T03:04:08Z', data: { text: sent } }]);
        svc.entries = next;
        return { status: 200, body: { content: 'Done', steps: 1, tool_calls: 0, usage: {}, messages: [], entries: copy(next) } };
      }
    }
  });
  const env = createEnv(svc);
  await waitRounds();
  const els = env.els;
  const t = env.mote.t;
  assert.equal(els.quoteAction.hidden, true);
  assert.ok(pageHtml.indexOf('id="quote-action"') !== -1, 'page must contain the floating quote action');
  assert.ok(pageHtml.indexOf('aria-keyshortcuts="Alt+Q"') !== -1, 'quote button must advertise Alt+Q');
  const contents = collectClass(els.messages, 'msg-content');
  const md = contents.filter(function (c) { return hasClass(c, 'md'); })[0];
  assert.ok(md, 'assistant Markdown content missing');
  assert.equal(collectTag(md, 'BLOCKQUOTE').length, 1, 'assistant Markdown blockquote uses the existing renderer');
  const initialQuotes = collectClass(els.messages, 'md-user-quote');
  assert.equal(initialQuotes.length, 1, 'explicit user blockquote renders as md-user-quote');
  const userQuote = initialQuotes[0];
  assert.equal(userQuote.tagName, 'BLOCKQUOTE');
  assert.equal(userQuote.textContent, 'quoted <script>alert(1)</script> & <img src=x onerror=alert(1)>\nsecond line');
  const quotedBody = findAncestorClass(userQuote, 'msg-content');
  assert.ok(hasClass(quotedBody, 'has-user-quote'));
  assert.equal(findTag(quotedBody, 'SCRIPT'), null, 'user quote must never create a script element');
  assert.equal(findTag(quotedBody, 'IMG'), null, 'user quote must never create an img element');
  assert.equal(findTag(quotedBody, 'B'), null, 'user quote must not parse arbitrary Markdown/HTML');
  assert.ok(quotedBody.textContent.indexOf('<script>alert(1)</script>') !== -1, 'script source stays literal');
  assert.ok(quotedBody.textContent.indexOf('<img src=x onerror=alert(1)>') !== -1, 'img source stays literal');
  assert.equal(quotedBody.textContent.indexOf('Before '), 0, 'blank line before a quote displays as a space');
  assert.ok(quotedBody.textContent.indexOf(' After text') !== -1, 'blank line after a quote displays as a space');
  const plainUserBodies = contents.filter(function (c) { return !hasClass(c, 'md') && c !== quotedBody; });
  assert.equal(plainUserBodies.length, 1);
  assert.equal(plainUserBodies[0].textContent, 'Please keep this draft intact.', 'ordinary user text stays plain');
  assert.equal(collectTag(plainUserBodies[0], 'BLOCKQUOTE').length, 0);

  // Native selection inside an existing user quote block extracts multi-line text.
  const quoteTextNode = firstTextNode(userQuote);
  assert.ok(quoteTextNode);
  selectOffsets(env, quoteTextNode, 0, quoteTextNode.textContent.length, quoteRect(140, 220, 240, 20));
  assert.equal(els.quoteAction.hidden, false, 'selection inside a user blockquote is quotable');
  els.quoteBtn.click();
  assert.equal(els.input.value, '> ' + quoteTextNode.textContent.replace('\n', '\n> ') + '\n\n', 'multi-line DOM selection is quoted line by line');
  els.input.value = '';
  els.input.setSelectionRange(0, 0);
  assert.equal(els.quoteAction.hidden, true);

  els.quoteAction.offsetWidth = 80;
  els.quoteAction.offsetHeight = 30;
  els.input.scrollHeight = 64;
  selectNeedle(env, md, 'Selectable answer text here.', quoteRect(140, 220, 240, 20));
  assert.equal(els.quoteAction.hidden, false, 'non-empty message selection must show Quote');
  assert.equal(els.quoteLabel.textContent, t('quote.add'));
  assert.equal(els.quoteBtn.getAttribute('aria-label'), t('quote.label'));
  assert.equal(els.quoteBtn.getAttribute('title'), t('quote.title'));
  assert.equal(els.quoteAssist.textContent, t('quote.assistant'));
  assert.equal(els.quoteAction.style.left, '220px', 'quote action is centered over the selection');
  assert.equal(els.quoteAction.style.top, '182px', 'quote action sits above the selection rect');
  assert.equal(els.quoteAction.getAttribute('style'), null, 'geometry uses CSSOM, not an inline style string');
  let ev = { type: 'mousedown', defaultPrevented: false, preventDefault: function () { this.defaultPrevented = true; } };
  els.quoteBtn.dispatch('mousedown', ev);
  assert.equal(ev.defaultPrevented, true, 'mousedown must prevent the selection from clearing');
  ev = { type: 'pointerdown', defaultPrevented: false, preventDefault: function () { this.defaultPrevented = true; } };
  els.quoteBtn.dispatch('pointerdown', ev);
  assert.equal(ev.defaultPrevented, true, 'pointerdown must prevent the selection from clearing');
  els.quoteBtn.click();
  const expectedQuote = 'Selectable answer text here.';
  assert.equal(els.input.value, '> ' + expectedQuote + '\n\n');
  assert.equal(els.input.selectionStart, els.input.value.length);
  assert.equal(els.input.selectionEnd, els.input.value.length);
  assert.equal(env.selection.rangeCount, 0, 'inserting clears the browser selection');
  assert.equal(els.quoteAction.hidden, true, 'quote action hides after insertion');
  assert.equal(FakeNode.lastFocused, els.input, 'insertion focuses the composer');
  assert.equal(els.input.style.height, '64px', 'input event re-runs composer autoGrow');
  assert.equal(els.quoteStatus.textContent, t('quote.inserted'));
  els.input.value = els.input.value + 'my reply';
  els.input.setSelectionRange(els.input.value.length, els.input.value.length);
  fire(els.composer, 'submit');
  await waitRounds(20);
  const send = lastCall(env, 'POST', '/api/ui/sessions/sess-1/messages');
  assert.ok(send, 'send did not reach the API');
  assert.equal(send.body.text, '> ' + expectedQuote + '\n\nmy reply', 'request body carries the Markdown quote and blank separator');
  assert.equal(svc.entries[svc.entries.length - 1].data.text, '> ' + expectedQuote + '\n\nmy reply');
  assert.equal(env.mote.state.entries.length, 4);
  const quotedBodies = collectClass(els.messages, 'msg-content').filter(function (c) { return !hasClass(c, 'md') && hasClass(c, 'has-user-quote'); });
  assert.equal(quotedBodies.length, 2, 'both the initial quote and the newly sent quote render');
  const sentBody = quotedBodies[1];
  const sentQuote = collectTag(sentBody, 'BLOCKQUOTE')[0];
  assert.ok(sentQuote);
  assert.equal(sentQuote.textContent, expectedQuote);
  assert.ok(sentBody.textContent.indexOf('my reply') !== -1);
  assert.equal(collectTag(sentBody, 'SCRIPT').length, 0);
  console.log('testQuoteUserRenderAndClickSend ok');
}

async function testQuoteActionHiddenStatesAndViewportCleanup() {
  const entries = [
    { seq: 1, type: 'user/message', time: '2026-01-02T03:04:05Z', data: { text: 'Hello plain user message' } },
    { seq: 2, type: 'assistant/message', time: '2026-01-02T03:04:06Z', data: { content: 'Alpha line one\n\nSelectable answer text here.' } }
  ];
  const env = createEnv(makeService({ entries: entries }));
  await waitRounds();
  const els = env.els;
  els.quoteAction.offsetWidth = 80;
  els.quoteAction.offsetHeight = 30;
  const md = collectClass(els.messages, 'msg-content').filter(function (c) { return hasClass(c, 'md'); })[0];
  const textNode = findTextNode(md, 'Selectable answer text here.');
  assert.ok(textNode);
  assert.equal(els.quoteAction.hidden, true);

  let range = new FakeRange();
  range.setStart(textNode, 4); range.setEnd(textNode, 4); range._rect = quoteRect(140, 220, 240, 20);
  env.selection.addRange(range);
  env.fireDocument('selectionchange', { type: 'selectionchange' });
  assert.equal(els.quoteAction.hidden, true, 'collapsed selection must hide the quote action');

  const spaceIndex = textNode.textContent.indexOf(' ');
  range = new FakeRange();
  range.setStart(textNode, spaceIndex); range.setEnd(textNode, spaceIndex + 1); range._rect = quoteRect(140, 220, 240, 20);
  env.selection.addRange(range);
  env.fireDocument('selectionchange', { type: 'selectionchange' });
  assert.equal(els.quoteAction.hidden, true, 'whitespace-only selection must hide the quote action');

  range = new FakeRange();
  range.setStart(els.input, 0); range.setEnd(els.input, 1); range._rect = quoteRect(140, 220, 240, 20);
  env.selection.addRange(range);
  env.fireDocument('selectionchange', { type: 'selectionchange' });
  assert.equal(els.quoteAction.hidden, true, 'selection inside the message textarea must not show Quote');

  const roleNode = collectClass(els.messages, 'msg-role')[0];
  assert.ok(roleNode);
  range = new FakeRange();
  range.setStart(roleNode, 0); range.setEnd(roleNode, 1); range._rect = quoteRect(140, 220, 240, 20);
  env.selection.addRange(range);
  env.fireDocument('selectionchange', { type: 'selectionchange' });
  assert.equal(els.quoteAction.hidden, true, 'selection in message chrome must not show Quote');

  selectNeedle(env, md, 'Selectable answer', quoteRect(140, 220, 240, 20));
  assert.equal(els.quoteAction.hidden, false);
  fire(els.configOpen, 'click');
  assert.equal(els.quoteAction.hidden, true, 'opening settings dismisses the floating quote action');
  await waitRounds();
  assert.equal(els.configPanel.hidden, false);
  selectNeedle(env, md, 'Selectable answer', quoteRect(140, 220, 240, 20));
  assert.equal(els.quoteAction.hidden, true, 'selection must not show Quote while settings are open');
  fire(els.configClose, 'click');
  assert.equal(els.configPanel.hidden, true);
  clearEnvSelection(env);
  assert.equal(els.quoteAction.hidden, true);

  selectNeedle(env, md, 'Selectable answer', quoteRect(140, 220, 240, 20));
  assert.equal(els.quoteAction.hidden, false);
  env.mote.state.approval = { id: 'ap-1', description: 'Approve?', tool: 'shell', action: 'run', target: 'x', reason: '', workspace: '/tmp' };
  env.mote.renderApproval();
  assert.equal(els.quoteAction.hidden, true, 'approval must hide the quote action');
  assert.equal(els.input.disabled, true);
  env.mote.updateQuoteAction();
  assert.equal(els.quoteAction.hidden, true, 'approval blocks quote updates even with an old selection');
  env.mote.state.approval = null;
  env.mote.renderApproval();
  assert.equal(els.input.disabled, false);
  env.mote.updateQuoteAction();
  assert.equal(els.quoteAction.hidden, false, 'valid selection shows again after approval clears');

  const valid = selectNeedle(env, md, 'Selectable answer', quoteRect(140, 220, 240, 20));
  assert.equal(els.quoteAction.style.top, '182px');
  valid._rect = quoteRect(140, 120, 240, 20);
  env.fireDocument('scroll', { type: 'scroll' });
  assert.equal(els.quoteAction.hidden, false, 'scroll repositions a still-valid selection');
  assert.equal(els.quoteAction.style.top, '82px');
  valid._rect = quoteRect(140, 900, 240, 20);
  env.fireDocument('scroll', { type: 'scroll' });
  assert.equal(els.quoteAction.hidden, true, 'selection scrolled completely out of view hides the action');
  valid._rect = quoteRect(140, 120, 240, 20);
  env.fireDocument('scroll', { type: 'scroll' });
  assert.equal(els.quoteAction.hidden, false, 'selection scrolling back into view shows the action again');
  env.sandbox.innerWidth = 150;
  env.fireWindow('resize', { type: 'resize' });
  assert.equal(els.quoteAction.style.left, '62px', 'resize clamps the floating action into the viewport');
  env.sandbox.innerWidth = 1024;
  env.fireWindow('resize', { type: 'resize' });
  env.selection.removeAllRanges();
  env.fireDocument('scroll', { type: 'scroll' });
  assert.equal(els.quoteAction.hidden, true, 'scroll after the selection is cleared hides the action');

  selectNeedle(env, md, 'Selectable answer', quoteRect(140, 220, 240, 20));
  assert.equal(els.quoteAction.hidden, false);
  env.selection.removeAllRanges();
  env.fireWindow('resize', { type: 'resize' });
  assert.equal(els.quoteAction.hidden, true, 'resize after the selection is cleared hides the action');

  selectNeedle(env, md, 'Selectable answer', quoteRect(140, 220, 240, 20));
  env.selection.removeAllRanges();
  env.fireDocument('selectionchange', { type: 'selectionchange' });
  assert.equal(els.quoteAction.hidden, true, 'selectionchange after clearing hides the action');

  selectNeedle(env, md, 'Selectable answer', quoteRect(140, 220, 240, 20));
  assert.equal(els.quoteAction.hidden, false);
  env.mote.renderMessages();
  assert.equal(els.quoteAction.hidden, true, 're-rendering messages removes a stale quote action');
  const md2 = collectClass(els.messages, 'msg-content').filter(function (c) { return hasClass(c, 'md'); })[0];
  selectNeedle(env, md2, 'Selectable answer', quoteRect(140, 220, 240, 20));
  assert.equal(els.quoteAction.hidden, false);
  env.mote.showLockScreen();
  assert.equal(env.mote.state.locked, true);
  assert.equal(els.quoteAction.hidden, true, 'locking the Host hides the quote action');
  env.mote.updateQuoteAction();
  assert.equal(els.quoteAction.hidden, true, 'locked state never shows the quote action');
  console.log('testQuoteActionHiddenStatesAndViewportCleanup ok');
}

async function testQuoteKeyboardShortcutAndCachedButton() {
  const entries = [
    { seq: 1, type: 'user/message', time: '2026-01-02T03:04:05Z', data: { text: 'Hello there' } },
    { seq: 2, type: 'assistant/message', time: '2026-01-02T03:04:06Z', data: { content: 'Alpha line one\n\nSelectable answer text here.' } }
  ];
  const env = createEnv(makeService({ entries: entries }));
  await waitRounds();
  const els = env.els;
  const t = env.mote.t;
  els.quoteAction.offsetWidth = 80;
  els.quoteAction.offsetHeight = 30;
  const md = collectClass(els.messages, 'msg-content').filter(function (c) { return hasClass(c, 'md'); })[0];
  const needle = 'Selectable answer text here.';
  selectNeedle(env, md, needle, quoteRect(140, 220, 240, 20));
  assert.equal(els.quoteAction.hidden, false);
  assert.equal(pageHtml.indexOf('aria-label="引用选中文本"') !== -1 || pageHtml.indexOf('data-i18n-aria-label="quote.label"') !== -1, true);
  els.input.value = 'draft text';
  els.input.setSelectionRange(5, 5);
  let ev = fireAltQ(env, els.input);
  assert.equal(ev.defaultPrevented, false, 'Alt+Q must not hijack typing in the textarea');
  assert.equal(els.input.value, 'draft text');
  assert.equal(els.quoteAction.hidden, false);
  ev = fireAltQ(env, null);
  assert.equal(ev.defaultPrevented, true, 'Alt+Q must consume a valid message selection');
  assert.equal(ev.stopped, true);
  assert.equal(els.input.value, 'draft\n\n> ' + needle + '\n\n text');
  const caretExpected = ('draft\n\n> ' + needle + '\n\n').length;
  assert.equal(els.input.selectionStart, caretExpected);
  assert.equal(els.input.selectionEnd, caretExpected);
  assert.equal(env.selection.rangeCount, 0, 'keyboard insertion clears the native selection');
  assert.equal(els.quoteAction.hidden, true);
  assert.equal(FakeNode.lastFocused, els.input);
  assert.equal(els.quoteStatus.textContent, t('quote.inserted'));

  // A keyboard-focused quote button still inserts when focusing it collapses the selection.
  els.input.value = '';
  els.input.setSelectionRange(0, 0);
  selectNeedle(env, md, 'Selectable answer', quoteRect(140, 220, 240, 20));
  assert.equal(els.quoteAction.hidden, false);
  assert.equal(els.quoteBtn.tagName, 'BUTTON');
  assert.equal(els.quoteBtn.disabled, false);
  env.selection.removeAllRanges();
  els.quoteBtn.click();
  assert.equal(els.input.value, '> Selectable answer\n\n');
  assert.equal(els.input.selectionStart, els.input.value.length);
  assert.equal(els.quoteAction.hidden, true);

  els.input.value = 'untouched';
  els.input.setSelectionRange(9, 9);
  ev = fireAltQ(env, null);
  assert.equal(ev.defaultPrevented, false, 'Alt+Q without a quote selection is a no-op');
  assert.equal(els.input.value, 'untouched');
  console.log('testQuoteKeyboardShortcutAndCachedButton ok');
}

async function testQuoteInsertionDuringSendingSteer() {
  const mainDeferred = deferred();
  const svc = makeService({
    entries: [
      { seq: 1, type: 'user/message', time: '2026-01-02T03:04:05Z', data: { text: 'Hello there' } },
      { seq: 2, type: 'assistant/message', time: '2026-01-02T03:04:06Z', data: { content: 'Alpha line one\n\nSelectable answer text here.' } }
    ],
    routes: {
      'POST /api/ui/sessions/sess-1/messages': function () { return mainDeferred.promise; },
      'POST /api/ui/sessions/sess-1/steer': function () { return { status: 202, body: { accepted: true } }; }
    }
  });
  const env = createEnv(svc);
  await waitRounds();
  const els = env.els;
  els.quoteAction.offsetWidth = 80;
  els.quoteAction.offsetHeight = 30;
  els.input.value = 'working';
  fire(els.composer, 'submit');
  await waitRounds(4);
  assert.equal(env.mote.state.sending, true);
  assert.equal(els.input.disabled, false, 'steer input stays enabled while sending');
  assert.equal(els.sendBtn.disabled, false);
  const md = collectClass(els.messages, 'msg-content').filter(function (c) { return hasClass(c, 'md'); })[0];
  selectNeedle(env, md, 'Selectable answer', quoteRect(140, 220, 240, 20));
  assert.equal(els.quoteAction.hidden, false, 'selection can be quoted while sending for steer');
  let ev = fireAltQ(env, null);
  assert.equal(ev.defaultPrevented, true);
  assert.equal(els.input.value, '> Selectable answer\n\n');
  els.input.value += 'steer follow-up';
  fire(els.composer, 'submit');
  await waitRounds(16);
  const steer = lastCall(env, 'POST', '/api/ui/sessions/sess-1/steer');
  assert.ok(steer, 'steer request was not sent');
  assert.equal(steer.body.text, '> Selectable answer\n\nsteer follow-up');
  assert.equal(env.mote.state.pendingSteers.length, 1);
  assert.equal(env.mote.state.pendingSteers[0], '> Selectable answer\n\nsteer follow-up');
  const pending = els.messages.children[els.messages.children.length - 1];
  assert.equal(pending.getAttribute('data-pending-steer'), 'true');
  const pendingQuote = findTagByClass(pending, 'BLOCKQUOTE', 'md-user-quote');
  assert.ok(pendingQuote, 'pending steer bubble uses safe user quote rendering');
  assert.equal(pendingQuote.textContent, 'Selectable answer');
  assert.ok(pending.textContent.indexOf('steer follow-up') !== -1);
  assert.equal(els.quoteAction.hidden, true);
  const sent = '> Selectable answer\n\nsteer follow-up';
  const finalEntries = copy(svc.entries).concat([
    { seq: 3, type: 'user/message', time: '2026-01-02T03:04:07Z', data: { text: sent } },
    { seq: 4, type: 'assistant/message', time: '2026-01-02T03:04:08Z', data: { content: 'Done' } }
  ]);
  mainDeferred.resolve({ status: 200, body: { content: 'Done', steps: 1, tool_calls: 0, usage: {}, messages: [], entries: copy(finalEntries) } });
  await waitRounds(24);
  assert.equal(env.mote.state.sending, false);
  assert.equal(env.mote.state.pendingSteers.length, 0);
  const quotes = collectClass(els.messages, 'md-user-quote');
  assert.equal(quotes.length, 1);
  assert.equal(quotes[0].textContent, 'Selectable answer');
  console.log('testQuoteInsertionDuringSendingSteer ok');
}

function findDeep(node, predicate) {
  if (!node) { return null; }
  if (predicate(node)) { return node; }
  const kids = node.children || [];
  for (let i = 0; i < kids.length; i++) {
    const hit = findDeep(kids[i], predicate);
    if (hit) { return hit; }
  }
  return null;
}

async function testProviderManagement() {
  const svc = makeService();
  const env = createEnv(svc);
  await waitRounds();
  const els = env.els;
  const t = env.mote.t;
  const providerPath = '/api/ui/providers';
  const STORED_KEYS = ['sk-provider-primary-secret', 'sk-provider-backup-secret'];
  function rows() { return els.configProvidersList.children || []; }
  function rowOf(id) {
    const list = rows();
    for (let i = 0; i < list.length; i++) {
      if (list[i].getAttribute('data-provider-id') === id) { return list[i]; }
    }
    return null;
  }
  function actionOf(id, action) {
    const row = rowOf(id);
    if (!row) { return null; }
    return findDeep(row, function (n) { return n.tagName === 'BUTTON' && n.getAttribute('data-action') === action; });
  }
  function providerNamed(name) {
    const list = env.mote.state.providers || [];
    for (let i = 0; i < list.length; i++) { if (list[i].name === name) { return list[i]; } }
    return null;
  }
  function assertNoSecretLeak(extraSecrets) {
    const secrets = STORED_KEYS.concat(extraSecrets || []);
    const text = env.els.configPanel.textContent + ' ' + JSON.stringify(env.mote.state);
    for (let i = 0; i < secrets.length; i++) {
      assert.equal(text.indexOf(secrets[i]), -1, 'provider API key leaked into the DOM/state: ' + secrets[i]);
    }
    assert.equal(els.configApiKey.value, '', 'active API key input must stay empty');
  }

  // Startup loaded providers from GET /api/ui/config and rendered the list.
  assert.equal(env.mote.state.providers.length, 2);
  assert.equal(env.mote.state.activeProviderId, 'p1');
  fire(els.configOpen, 'click');
  await waitRounds();
  assert.ok(countCalls(env, 'GET', providerPath) >= 1, 'openConfig must read GET /api/ui/providers');
  assert.equal(rows().length, 2);
  assert.equal(hasClass(rows()[0], 'provider-item'), true);
  assert.equal(hasClass(rows()[0], 'active'), true);
  assert.ok(rows()[0].textContent.indexOf('Primary') !== -1);
  assert.ok(rows()[0].textContent.indexOf(t('config.providers.active_badge')) !== -1);
  assert.equal(hasClass(rows()[1], 'active'), false);
  assert.ok(rows()[1].textContent.indexOf('Backup') !== -1);
  assert.ok(rows()[1].textContent.indexOf('model-b') !== -1);
  assert.ok(rows()[1].textContent.indexOf('https://backup.example.test/v1') !== -1);
  assert.equal(els.configProvidersEmpty.hidden, true);
  assert.equal(els.configProviderName.value, 'Primary');
  assertNoSecretLeak([]);

  // Edit + rename the active provider through PUT /api/ui/config.
  els.configProviderName.value = 'Primary Renamed';
  els.configBaseUrl.value = 'https://api.example.test/v2';
  els.configModel.value = 'model-a2';
  els.configReasoning.value = 'medium';
  els.configApiKey.value = '';
  fire(els.configForm, 'submit');
  await waitRounds();
  let put = lastCall(env, 'PUT', '/api/ui/config');
  assert.ok(put);
  assert.equal(put.body.provider_name, 'Primary Renamed');
  assert.equal(put.body.model, 'model-a2');
  assert.equal(put.body.base_url, 'https://api.example.test/v2');
  assert.equal(put.body.reasoning_effort, 'medium');
  assert.equal(Object.prototype.hasOwnProperty.call(put.body, 'api_key'), false, 'blank key must be omitted');
  assert.equal(env.mote.state.config.model, 'model-a2');
  assert.equal(providerNamed('Primary Renamed') !== null, true, 'provider list must be refreshed from the save response');
  assert.equal(rows().length, 2);
  assert.ok(rowOf('p1').textContent.indexOf('Primary Renamed') !== -1);
  assert.ok(rowOf('p1').textContent.indexOf(t('config.key_set')) !== -1, 'saved key state must survive a blank-key save');
  assert.equal(rows()[0], rowOf('p1'));
  assert.equal(hasClass(rowOf('p1'), 'active'), true);
  assert.equal(els.configMessage.textContent, t('config.saved'));
  assertNoSecretLeak([]);

  // Switch the active provider to Backup (p2).
  const useBtn = actionOf('p2', 'activate');
  assert.ok(useBtn, 'non-active provider row must offer an activate button');
  useBtn.click();
  await waitRounds();
  const activateCall = lastCall(env, 'POST', providerPath + '/p2/activate');
  assert.ok(activateCall, 'activate must POST /api/ui/providers/{id}/activate');
  assert.equal(svc.activeProviderId, 'p2');
  assert.equal(env.mote.state.activeProviderId, 'p2');
  assert.equal(env.mote.state.config.model, 'model-b');
  assert.equal(els.configModel.value, 'model-b');
  assert.equal(els.configBaseUrl.value, 'https://backup.example.test/v1');
  assert.equal(els.configProtocol.value, 'openai');
  assert.equal(els.configReasoning.value, 'low');
  assert.equal(els.configProviderName.value, 'Backup');
  assert.equal(hasClass(rowOf('p2'), 'active'), true);
  assert.equal(hasClass(rowOf('p1'), 'active'), false);
  assert.equal(actionOf('p2', 'activate'), null, 'the active row must not offer activate');
  assert.ok(actionOf('p1', 'activate'), 'the former active row must offer activate again');
  assert.equal(els.configMessage.textContent, t('config.providers.activated'));
  assert.equal(hasClass(els.configMessage, 'ok'), true);
  assert.equal(els.configApiKey.value, '');
  assertNoSecretLeak([]);

  // Add-provider form: local validation messages, no request for invalid input.
  fire(els.providerNew, 'click');
  assert.equal(els.providerAddPanel.hidden, false);
  assert.equal(els.providerNew.getAttribute('aria-expanded'), 'true');
  const beforeCreate = countCalls(env, 'POST', providerPath);
  fire(els.providerCreate, 'click');
  await waitRounds(3);
  assert.equal(els.configMessage.textContent, t('config.providers.need_name'));
  els.providerName.value = 'Temp';
  els.providerBaseUrl.value = 'ftp://bad.example/v1';
  els.providerModel.value = 'new-model';
  fire(els.providerCreate, 'click');
  await waitRounds(3);
  assert.equal(els.configMessage.textContent, t('config.providers.need_url'));
  els.providerBaseUrl.value = 'https://new.example.test/v1';
  els.providerModel.value = '';
  fire(els.providerCreate, 'click');
  await waitRounds(3);
  assert.equal(els.configMessage.textContent, t('config.providers.need_model'));
  assert.equal(countCalls(env, 'POST', providerPath), beforeCreate, 'invalid add form must not POST');

  // Create with API key and activate:true.
  const NEW_KEY = 'sk-brand-new-secret-9911';
  els.providerModel.value = 'new-model';
  els.providerProtocol.value = 'gemini';
  els.providerReasoning.value = 'high';
  els.providerApiKey.value = NEW_KEY;
  assert.equal(els.providerActivate.checked, true, 'activate defaults to checked');
  fire(els.providerCreate, 'click');
  await waitRounds();
  const createCall = lastCall(env, 'POST', providerPath);
  assert.ok(createCall);
  assert.equal(createCall.body.name, 'Temp');
  assert.equal(createCall.body.protocol, 'gemini');
  assert.equal(createCall.body.base_url, 'https://new.example.test/v1');
  assert.equal(createCall.body.model, 'new-model');
  assert.equal(createCall.body.reasoning_effort, 'high');
  assert.equal(createCall.body.api_key, NEW_KEY);
  assert.equal(createCall.body.activate, true);
  assert.equal(env.mote.state.providers.length, 3);
  const tempProv = providerNamed('Temp');
  assert.ok(tempProv, 'created provider must appear in the list');
  assert.equal(env.mote.state.activeProviderId, tempProv.id);
  assert.equal(svc.activeProviderId, tempProv.id);
  assert.equal(env.mote.state.config.model, 'new-model');
  assert.equal(els.configModel.value, 'new-model');
  assert.equal(els.configProviderName.value, 'Temp');
  assert.equal(els.providerApiKey.value, '', 'add-form key input must be cleared after create');
  assert.equal(els.providerAddPanel.hidden, true);
  assert.equal(els.providerNew.getAttribute('aria-expanded'), 'false');
  assert.equal(els.configMessage.textContent, t('config.providers.added'));
  assert.equal(hasClass(els.configMessage, 'ok'), true);
  assert.equal(hasClass(rowOf(tempProv.id), 'active'), true);
  assert.equal(hasClass(rowOf('p2'), 'active'), false);
  assert.equal(env.els.configPanel.textContent.indexOf(NEW_KEY), -1);
  assertNoSecretLeak([NEW_KEY]);

  // Create a second provider without activate and without an API key.
  fire(els.providerNew, 'click');
  await waitRounds(2);
  els.providerName.value = 'Spare';
  els.providerProtocol.value = 'openai';
  els.providerBaseUrl.value = 'https://spare.example.test/v1';
  els.providerModel.value = 'spare-model';
  els.providerReasoning.value = '';
  els.providerApiKey.value = '';
  els.providerActivate.checked = false;
  fire(els.providerCreate, 'click');
  await waitRounds();
  const spareCall = lastCall(env, 'POST', providerPath);
  assert.equal(spareCall.body.name, 'Spare');
  assert.equal(Object.prototype.hasOwnProperty.call(spareCall.body, 'api_key'), false, 'blank new-provider key must be omitted');
  assert.equal(Object.prototype.hasOwnProperty.call(spareCall.body, 'activate'), false);
  assert.equal(env.mote.state.providers.length, 4);
  const spareProv = providerNamed('Spare');
  assert.ok(spareProv);
  assert.equal(env.mote.state.activeProviderId, tempProv.id, 'create without activate must keep the active provider');
  assert.equal(hasClass(rowOf(spareProv.id), 'active'), false);
  assert.equal(hasClass(rowOf(tempProv.id), 'active'), true);
  assert.equal(env.mote.state.config.model, 'new-model');
  assert.equal(els.providerAddPanel.hidden, true);
  assertNoSecretLeak([NEW_KEY]);

  // Rename conflict is relayed through the existing config-message alert.
  els.configProviderName.value = 'Spare';
  fire(els.configForm, 'submit');
  await waitRounds();
  assert.equal(els.configMessage.hidden, false);
  assert.equal(hasClass(els.configMessage, 'ok'), false);
  assert.ok(els.configMessage.textContent.indexOf('provider name already exists') !== -1, 'conflict message must be shown: ' + els.configMessage.textContent);
  assert.equal(providerNamed('Spare') !== null, true);
  assert.equal(providerNamed('Temp') !== null, true, 'conflicting rename must not change the provider');
  assert.equal(els.configProviderName.value, 'Spare', 'unsaved name stays in the form for correction');
  els.configProviderName.value = 'Temp';

  // Failed create with a submitted API key: the relayed error must not echo it.
  const LEAK_KEY = 'sk-typed-leak-check-123';
  const originalDynamic = svc.dynamicRoute;
  svc.dynamicRoute = function (method, path, call) {
    if (method === 'POST' && path === providerPath) {
      return { status: 400, body: { error: { code: 'BAD_REQUEST', message: 'upstream rejected key ' + LEAK_KEY } } };
    }
    return originalDynamic(method, path, call);
  };
  fire(els.providerNew, 'click');
  els.providerName.value = 'Leaky';
  els.providerBaseUrl.value = 'https://leak.example.test/v1';
  els.providerModel.value = 'leak-model';
  els.providerApiKey.value = LEAK_KEY;
  fire(els.providerCreate, 'click');
  await waitRounds();
  assert.equal(els.providerAddPanel.hidden, false, 'failed create keeps the add form open');
  assert.equal(hasClass(els.configMessage, 'ok'), false);
  assert.equal(els.configMessage.textContent.indexOf(LEAK_KEY), -1, 'error text must not echo the submitted key');
  assert.ok(els.configMessage.textContent.indexOf('[redacted]') !== -1, 'submitted key must be redacted: ' + els.configMessage.textContent);
  assert.equal(env.mote.state.providers.length, 4);
  svc.dynamicRoute = originalDynamic;
  fire(els.providerCancel, 'click');
  assert.equal(els.providerAddPanel.hidden, true);
  assert.equal(els.providerApiKey.value, '', 'cancelling the add form clears the typed key');
  assertNoSecretLeak([NEW_KEY, LEAK_KEY]);

  // Delete a non-active provider: first click arms, second click deletes.
  let delBtn = actionOf(spareProv.id, 'delete');
  assert.ok(delBtn);
  const deletesBefore = countCalls(env, 'DELETE', providerPath + '/' + spareProv.id);
  delBtn.click();
  await waitRounds(3);
  assert.equal(countCalls(env, 'DELETE', providerPath + '/' + spareProv.id), deletesBefore, 'first delete click only arms');
  assert.ok(rowOf(spareProv.id), 'armed row must stay visible');
  delBtn = actionOf(spareProv.id, 'delete');
  assert.equal(delBtn.textContent, t('config.providers.delete_confirm'));
  delBtn.click();
  await waitRounds();
  assert.equal(countCalls(env, 'DELETE', providerPath + '/' + spareProv.id), deletesBefore + 1);
  assert.equal(env.mote.state.providers.length, 3);
  assert.equal(rowOf(spareProv.id), null);
  assert.equal(env.mote.state.activeProviderId, tempProv.id, 'deleting a non-active provider keeps the active one');
  assert.equal(els.configMessage.textContent, t('config.providers.deleted'));
  assert.equal(hasClass(els.configMessage, 'ok'), true);

  // Delete the active provider: the Host response's new active (p1) is applied.
  delBtn = actionOf(tempProv.id, 'delete');
  delBtn.click();
  await waitRounds(2);
  delBtn = actionOf(tempProv.id, 'delete');
  assert.equal(delBtn.textContent, t('config.providers.delete_confirm'));
  delBtn.click();
  await waitRounds();
  assert.equal(lastCall(env, 'DELETE', providerPath + '/' + tempProv.id) !== null, true);
  assert.equal(env.mote.state.providers.length, 2);
  assert.equal(env.mote.state.activeProviderId, 'p1');
  assert.equal(rowOf(tempProv.id), null);
  assert.equal(hasClass(rowOf('p1'), 'active'), true);
  assert.equal(env.mote.state.config.model, 'model-a2');
  assert.equal(els.configModel.value, 'model-a2');
  assert.equal(els.configBaseUrl.value, 'https://api.example.test/v2');
  assert.equal(els.configProviderName.value, 'Primary Renamed');
  assert.equal(els.configMessage.textContent, t('config.providers.deleted'));
  assertNoSecretLeak([NEW_KEY, LEAK_KEY]);

  // Delete the remaining providers until none are left: empty state is shown.
  for (const remainingId of ['p2', 'p1']) {
    actionOf(remainingId, 'delete').click();
    await waitRounds(2);
    actionOf(remainingId, 'delete').click();
    await waitRounds();
  }
  assert.equal(env.mote.state.providers.length, 0);
  assert.equal(env.mote.state.activeProviderId, '');
  assert.equal(rows().length, 0);
  assert.equal(els.configProvidersEmpty.hidden, false);
  assert.equal(env.mote.state.config.model, '');
  assert.equal(els.configModel.value, '');
  assert.equal(els.configProviderName.value, '');
  assert.equal(els.configApiKey.value, '');
  assert.equal(svc.providers.length, 0);
  console.log('testProviderManagement ok');
}

(async function () {
  try {
    await testStartupSettingsAndTheme();
    await testPasswordLockUnlock();
    await testLockedStartup();
    await testSteeringOptimisticBubble();
    await testExportDownload();
    await testContextSettingsAndReasoning();
    await testApprovalCardApproveReject();
    await testApprovalStaleConflictAndRetryableError();
    await testStreamingIncrementalToolAndDoneConvergence();
    await testStreamingErrorAndDisconnectCleanup();
    await testStreamingConfigToggleUsesNonStreamPath();
    await testStreamingWithApprovalCoexist();
    await testSettingsTabsKeyboardAndStatePersistence();
    await testModelsFetchListLoadingFailureAndReuse();
    await testMarkdownStreamingAndDoneConvergence();
    await testSendRefreshesSessionTitleInSidebar();
    await testQuoteFormattingPure();
    await testQuoteUserRenderAndClickSend();
    await testQuoteActionHiddenStatesAndViewportCleanup();
    await testQuoteKeyboardShortcutAndCachedButton();
    await testQuoteInsertionDuringSendingSteer();
    await testProviderManagement();
    console.log(JSON.stringify({ ok: true, scenarios: 22 }));
    process.exit(0);
  } catch (err) {
    console.error(err && err.stack ? err.stack : err);
    process.exit(1);
  }
})();
`
