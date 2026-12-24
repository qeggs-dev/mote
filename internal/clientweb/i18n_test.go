package clientweb

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

type i18nLanguage struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// wantI18nLanguages is the complete, deliberately ordered UI locale list.
var wantI18nLanguages = []i18nLanguage{
	{"zh-CN", "简体中文"},
	{"zh-TW", "繁體中文"},
	{"en", "English"},
	{"ja", "日本語"},
	{"ko", "한국어"},
	{"es", "Español"},
	{"fr", "Français"},
	{"de", "Deutsch"},
	{"it", "Italiano"},
	{"pt-BR", "Português (Brasil)"},
	{"ru", "Русский"},
	{"vi", "Tiếng Việt"},
}

func decodeI18nLiteral(t *testing.T, marker string, out any) {
	t.Helper()
	i := strings.Index(i18nJS, marker)
	if i < 0 {
		t.Fatalf("i18n.js missing JSON literal %q", marker)
	}
	dec := json.NewDecoder(strings.NewReader(i18nJS[i+len(marker):]))
	if err := dec.Decode(out); err != nil {
		t.Fatalf("decode i18n.js %q: %v", marker, err)
	}
}

func loadI18nCatalog(t *testing.T) ([]i18nLanguage, map[string]map[string]string) {
	t.Helper()
	var langs []i18nLanguage
	decodeI18nLiteral(t, "var LANGUAGES = ", &langs)
	var messages map[string]map[string]string
	decodeI18nLiteral(t, "var MESSAGES = ", &messages)
	return langs, messages
}

var i18nPlaceholderRe = regexp.MustCompile(`\{([A-Za-z0-9_]+)\}`)

func placeholderSet(text string) []string {
	seen := map[string]bool{}
	for _, m := range i18nPlaceholderRe.FindAllStringSubmatch(text, -1) {
		seen[m[1]] = true
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// TestI18nCatalogComplete runs purely in Go (no Node needed): the catalog must
// carry exactly the 12 required locales and every locale must define every
// English key with identical {placeholder} names and non-empty text.
func TestI18nCatalogComplete(t *testing.T) {
	langs, messages := loadI18nCatalog(t)
	if len(langs) != len(wantI18nLanguages) {
		t.Fatalf("languages = %d, want %d: %+v", len(langs), len(wantI18nLanguages), langs)
	}
	for i, want := range wantI18nLanguages {
		if langs[i] != want {
			t.Errorf("languages[%d] = %+v, want %+v", i, langs[i], want)
		}
	}
	if len(messages) != len(wantI18nLanguages) {
		t.Errorf("message packs = %d, want %d", len(messages), len(wantI18nLanguages))
	}
	en := messages["en"]
	if len(en) < 80 {
		t.Fatalf("english catalog has only %d keys", len(en))
	}
	for _, want := range wantI18nLanguages {
		pack, ok := messages[want.Code]
		if !ok {
			t.Errorf("missing message pack for %s", want.Code)
			continue
		}
		if len(pack) != len(en) {
			t.Errorf("%s has %d keys, want %d", want.Code, len(pack), len(en))
		}
		for key, enText := range en {
			text, ok := pack[key]
			if !ok {
				t.Errorf("%s is missing key %q", want.Code, key)
				continue
			}
			if strings.TrimSpace(text) == "" {
				t.Errorf("%s.%s is empty", want.Code, key)
			}
			wantPH := placeholderSet(enText)
			gotPH := placeholderSet(text)
			if strings.Join(gotPH, ",") != strings.Join(wantPH, ",") {
				t.Errorf("%s.%s placeholders = %v, want %v", want.Code, key, gotPH, wantPH)
			}
		}
	}
	// Engine surface and behaviours the Node harness relies on must be embedded.
	for _, want := range []string{
		"MoteI18n", "normalizeLocale", "resolve", "setLanguage", "getLanguage",
		"applyStatic", "onChange", "mote.locale", "replaceState",
		"data-i18n-placeholder", "data-i18n-aria-label",
	} {
		if !strings.Contains(i18nJS, want) {
			t.Errorf("i18n.js missing %q", want)
		}
	}
}

// TestI18nKeysCoverPageAndApp statically cross-checks every translation hook in
// page.html and every literal key used by app.js (t(...) plus the showAlert /
// showOk helper keys) against the catalog, and requires every catalog key to be
// referenced. It also enforces that app.js has no untranslated Han literals and
// that page.html only keeps Chinese as data-i18n fallbacks.
func TestI18nKeysCoverPageAndApp(t *testing.T) {
	_, messages := loadI18nCatalog(t)
	en := messages["en"]

	pageKeyRe := regexp.MustCompile(`data-i18n(?:-[a-z-]+)?="([^"]+)"`)
	appKeyRe := regexp.MustCompile(`\bt\('([a-z][A-Za-z0-9_.]*)'`)
	alertKeyRe := regexp.MustCompile(`show(?:Alert|Ok)\([^,]+,\s*'([a-z][A-Za-z0-9_.]*)'`)
	used := map[string]bool{}
	check := func(source, kind string, re *regexp.Regexp) int {
		matches := re.FindAllStringSubmatch(source, -1)
		for _, m := range matches {
			key := m[1]
			used[key] = true
			if _, ok := en[key]; !ok {
				t.Errorf("%s references undefined i18n key %q", kind, key)
			}
		}
		return len(matches)
	}
	pageCount := check(pageHTML, "page.html", pageKeyRe)
	appCount := check(appJS, "app.js t()", appKeyRe)
	alertCount := check(appJS, "app.js showAlert/showOk", alertKeyRe)
	if pageCount < 25 {
		t.Errorf("page.html has only %d data-i18n hooks", pageCount)
	}
	if appCount < 50 {
		t.Errorf("app.js has only %d literal t() calls", appCount)
	}
	if alertCount < 5 {
		t.Errorf("app.js has only %d alert helper translation keys", alertCount)
	}
	var unused []string
	for key := range en {
		if !used[key] {
			unused = append(unused, key)
		}
	}
	sort.Strings(unused)
	if len(unused) > 0 {
		t.Errorf("catalog keys never referenced: %v", unused)
	}
	// No translated key may be missing from any language pack.
	for _, want := range wantI18nLanguages {
		for key := range used {
			if _, ok := messages[want.Code][key]; !ok {
				t.Errorf("%s is missing used key %q", want.Code, key)
			}
		}
	}

	han := regexp.MustCompile(`\p{Han}`)
	if han.MatchString(appJS) {
		line := ""
		for _, l := range strings.Split(appJS, "\n") {
			if han.MatchString(l) {
				line = l
				break
			}
		}
		t.Errorf("app.js still contains an untranslated Han literal (first: %q)", strings.TrimSpace(line))
	}
	for i, line := range strings.Split(pageHTML, "\n") {
		if han.MatchString(line) && !strings.Contains(line, "data-i18n") {
			t.Errorf("page.html:%d keeps Chinese outside a data-i18n fallback: %q", i+1, strings.TrimSpace(line))
		}
	}
}

// TestI18nEngineBehaviour runs the embedded i18n.js in Node with isolated
// browser-like globals and exercises alias normalization, the URL > saved >
// navigator > en priority, interpolation/fallbacks, persistence, URL
// replaceState, change listeners and static DOM translation. Skipped cleanly
// when node is not installed (the Go catalog checks above always run).
func TestI18nEngineBehaviour(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available; Go catalog checks already ran")
	}
	i18nPath, err := filepath.Abs(filepath.Join("assets", "i18n.js"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	harnessPath := filepath.Join(dir, "i18n_harness.js")
	if err := os.WriteFile(harnessPath, []byte(i18nEngineHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, harnessPath, i18nPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node i18n harness failed: %v\n%s", err, out)
	}
	t.Logf("node i18n harness: %s", strings.TrimSpace(string(out)))
}

// i18nEngineHarness is the Node-side behaviour suite for assets/i18n.js.
const i18nEngineHarness = `
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const source = fs.readFileSync(process.argv[2], 'utf8');

function makeStorage(seed) {
  const data = Object.assign({}, seed || {});
  const ops = [];
  return {
    data: data,
    ops: ops,
    getItem: function (key) { return Object.prototype.hasOwnProperty.call(data, key) ? data[key] : null; },
    setItem: function (key, value) { ops.push([String(key), String(value)]); data[key] = String(value); },
    removeItem: function (key) { delete data[key]; }
  };
}

function makeEnv(opts) {
  opts = opts || {};
  const storage = opts.storage || makeStorage(opts.saved ? { 'mote.locale': opts.saved } : null);
  const replaced = [];
  const docEl = {
    lang: 'zh-CN',
    attrs: {},
    setAttribute: function (k, v) { this.attrs[k] = String(v); },
    getAttribute: function (k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; }
  };
  const sandbox = {};
  sandbox.window = sandbox;
  sandbox.document = {
    readyState: 'complete',
    documentElement: docEl,
    addEventListener: function () {},
    querySelectorAll: function () { return []; }
  };
  const location = { pathname: '/', hash: opts.hash || '', search: opts.search || '' };
  sandbox.location = location;
  sandbox.history = {
    replaceState: function (state, title, url) {
      replaced.push(url);
      const i = url.indexOf('?');
      location.search = i >= 0 ? url.slice(i) : '';
    }
  };
  sandbox.navigator = { languages: opts.languages || [], language: opts.language || '' };
  sandbox.localStorage = storage;
  vm.createContext(sandbox);
  vm.runInContext(source, sandbox, { filename: 'i18n.js' });
  return { sandbox: sandbox, api: sandbox.MoteI18n, storage: storage, replaced: replaced, location: location, docEl: docEl };
}

const expectedCodes = ['zh-CN', 'zh-TW', 'en', 'ja', 'ko', 'es', 'fr', 'de', 'it', 'pt-BR', 'ru', 'vi'];
const expectedNames = ['简体中文', '繁體中文', 'English', '日本語', '한국어', 'Español', 'Français', 'Deutsch', 'Italiano', 'Português (Brasil)', 'Русский', 'Tiếng Việt'];

// 1. default environment: no locale signal -> en fallback, document lang synced.
let e = makeEnv({ search: '' });
const api = e.api;
assert.ok(api, 'window.MoteI18n must exist');
assert.equal(api.languages.length, 12);
assert.deepEqual(Array.from(api.languages, function (l) { return l.code; }), expectedCodes);
assert.deepEqual(Array.from(api.languages, function (l) { return l.name; }), expectedNames);
assert.equal(api.getLanguage(), 'en');
assert.equal(e.docEl.lang, 'en');
assert.equal(e.docEl.attrs.lang, 'en');
assert.equal(api.defaultLanguage, 'en');

// 2. alias normalization (case-insensitive, underscores accepted).
const aliases = [
  ['zh', 'zh-CN'], ['zh-Hans', 'zh-CN'], ['ZH-HANS-cn', 'zh-CN'], ['zh-SG', 'zh-CN'],
  ['zh-Hant', 'zh-TW'], ['zh-Hant-HK', 'zh-TW'], ['zh-HK', 'zh-TW'], ['zh_MO', 'zh-TW'], ['zh_TW', 'zh-TW'],
  ['pt', 'pt-BR'], ['pt_BR', 'pt-BR'], ['pt-PT', 'pt-BR'],
  ['en-US', 'en'], ['EN-gb', 'en'], ['en-AU', 'en'],
  ['ja-JP', 'ja'], ['ko_KR', 'ko'], ['es-419', 'es'], ['fr-CA', 'fr'], ['de-AT', 'de'],
  ['it-IT', 'it'], ['ru-RU', 'ru'], ['vi-VN', 'vi']
];
for (const pair of aliases) {
  assert.equal(api.normalizeLocale(pair[0]), pair[1], 'normalizeLocale(' + pair[0] + ')');
}
for (const code of expectedCodes) {
  assert.equal(api.normalizeLocale(code), code, 'normalizeLocale(' + code + ')');
  assert.equal(api.normalizeLocale(code.toLowerCase()), code, 'normalizeLocale(lower ' + code + ')');
}
for (const bad of ['xx-YY', '', '   ', null, undefined]) {
  assert.equal(api.normalizeLocale(bad), null, 'normalizeLocale(' + String(bad) + ') must be null');
}

// 3. pure priority: URL (supported only) > saved > navigator.languages > language > en.
assert.equal(api.resolve({ search: '?lang=ja', saved: 'fr', languages: ['de-DE'], language: 'de' }), 'ja');
assert.equal(api.resolve({ search: '?lang=xx', saved: 'fr', languages: ['de-DE'], language: 'de' }), 'fr');
assert.equal(api.resolve({ search: '?lang=xx', saved: 'bad', languages: ['xx-YY', 'de-DE', 'fr'], language: 'fr' }), 'de');
assert.equal(api.resolve({ search: '', saved: '', languages: ['xx'], language: 'ko-KR' }), 'ko');
assert.equal(api.resolve({ search: '', languages: ['xx'], language: 'xx' }), 'en');
assert.equal(api.resolve({ search: '?lang=EN-GB', saved: 'de' }), 'en');
assert.equal(api.resolve({ search: '?lang=', saved: 'de' }), 'de');
assert.equal(api.resolve({ search: '?foo=1&lang=pt', saved: 'de' }), 'pt-BR');

// 4. environment-driven initial selection, document.documentElement.lang and
//    replaceState URL sync preserving unrelated query parameters.
e = makeEnv({ search: '?foo=1&lang=ja&bar=2', saved: 'de', languages: ['fr-FR'], language: 'fr-FR' });
assert.equal(e.api.getLanguage(), 'ja');
assert.equal(e.docEl.lang, 'ja');
assert.equal(e.docEl.attrs.lang, 'ja');
assert.equal(e.replaced.length, 1);
assert.ok(e.replaced[0].indexOf('foo=1') !== -1, 'replaceState must keep foo=1');
assert.ok(e.replaced[0].indexOf('bar=2') !== -1, 'replaceState must keep bar=2');
assert.ok(e.replaced[0].indexOf('lang=ja') !== -1, 'replaceState must set lang=ja');
assert.equal(e.replaced[0].indexOf('key='), -1);
assert.equal(e.location.pathname, '/');

e = makeEnv({ search: '', saved: 'fr', languages: ['de-DE'], language: 'de-DE' });
assert.equal(e.api.getLanguage(), 'fr');
assert.ok(e.replaced[0].indexOf('lang=fr') !== -1);

e = makeEnv({ search: '', languages: ['xx-YY', 'de-DE', 'en-US'], language: 'en-US' });
assert.equal(e.api.getLanguage(), 'de');
e = makeEnv({ search: '', languages: [], language: 'ko-KR' });
assert.equal(e.api.getLanguage(), 'ko');
e = makeEnv({ search: '', languages: ['fr-CA'], language: 'de-DE' });
assert.equal(e.api.getLanguage(), 'fr');
e = makeEnv({ search: '?lang=xx', saved: 'yy', languages: ['zz'], language: 'qq' });
assert.equal(e.api.getLanguage(), 'en');

// 5. setLanguage: current language, document lang, listener, storage only
//    mote.locale, URL replaceState preserving other params, invalid ignored.
e = makeEnv({ search: '?foo=1', languages: ['en-US'], language: 'en-US' });
const state = e.api;
assert.equal(state.getLanguage(), 'en');
const seen = [];
const off = state.onChange(function (code) { seen.push(code); });
assert.equal(state.setLanguage('ja'), 'ja');
assert.equal(state.getLanguage(), 'ja');
assert.equal(e.docEl.lang, 'ja');
assert.equal(e.docEl.attrs.lang, 'ja');
assert.equal(e.storage.data['mote.locale'], 'ja');
assert.deepEqual(Object.keys(e.storage.data), ['mote.locale']);
assert.deepEqual(e.storage.ops, [['mote.locale', 'ja']]);
const last = e.replaced[e.replaced.length - 1];
assert.ok(last.indexOf('foo=1') !== -1, 'setLanguage must keep foo=1');
assert.ok(last.indexOf('lang=ja') !== -1, 'setLanguage must set lang=ja');
assert.deepEqual(seen, ['ja']);
assert.equal(state.setLanguage('not-a-language'), 'ja');
assert.deepEqual(seen, ['ja']);
assert.equal(state.setLanguage('ZH-hant'), 'zh-TW');
assert.equal(state.getLanguage(), 'zh-TW');
assert.equal(state.t('send'), state.messages['zh-TW']['send']);
assert.equal(state.setLanguage('en-US'), 'en');
assert.equal(state.getLanguage(), 'en');
off();
state.setLanguage('de');
assert.deepEqual(seen, ['ja', 'zh-TW', 'en']);

// Persisted preference survives a fresh page load and beats navigator.
const sharedStorage = makeStorage();
e = makeEnv({ search: '', storage: sharedStorage, languages: ['en-US'] });
e.api.setLanguage('vi');
const reloaded = makeEnv({ search: '', storage: sharedStorage, languages: ['en-US'] });
assert.equal(reloaded.api.getLanguage(), 'vi');
assert.equal(reloaded.api.t('send'), reloaded.api.messages.vi['send']);

// 6. t(): {name} interpolation, missing key -> English -> key.
e = makeEnv({ search: '?lang=ja' });
const ja = e.api;
assert.equal(ja.t('send'), ja.messages.ja['send']);
assert.equal(
  ja.t('tool.summary', { tool: 'X', description: 'D' }),
  ja.messages.ja['tool.summary'].replace('{tool}', 'X').replace('{description}', 'D')
);
assert.equal(ja.t('totally.missing.key'), 'totally.missing.key');
const savedJaSend = ja.messages.ja['send'];
delete ja.messages.ja['send'];
assert.equal(ja.t('send'), ja.messages.en['send'], 'missing current key falls back to English');
ja.messages.ja['send'] = savedJaSend;
assert.equal(ja.t('send'), savedJaSend);
const rawSummary = ja.messages.ja['tool.summary'];
assert.equal(ja.t('tool.summary', { tool: 'X' }), rawSummary.replace('{tool}', 'X'), 'missing var stays literal');
assert.equal(ja.setLanguage('zh-CN'), 'zh-CN');
assert.equal(ja.t('role.user'), '你');

// 7. applyStatic/apply translates data-i18n, placeholder and aria-label, and
//    language changes re-apply to the same nodes.
e = makeEnv({ search: '?lang=de' });
const textNode = {
  _t: 'old',
  getAttribute: function (k) { return k === 'data-i18n' ? 'send' : null; },
  set textContent(v) { this._t = v; },
  get textContent() { return this._t; }
};
const placeholderNode = {
  attrs: {},
  getAttribute: function (k) { return k === 'data-i18n-placeholder' ? 'composer.placeholder' : null; },
  setAttribute: function (k, v) { this.attrs[k] = v; }
};
const ariaNode = {
  attrs: {},
  getAttribute: function (k) { return k === 'data-i18n-aria-label' ? 'lang.label' : null; },
  setAttribute: function (k, v) { this.attrs[k] = v; }
};
const fakeRoot = {
  querySelectorAll: function (sel) {
    if (sel === '[data-i18n]') return [textNode];
    if (sel === '[data-i18n-placeholder]') return [placeholderNode];
    if (sel === '[data-i18n-aria-label]') return [ariaNode];
    return [];
  }
};
assert.equal(typeof e.api.apply, 'function');
e.api.apply(fakeRoot);
assert.equal(textNode.textContent, e.api.messages.de['send']);
assert.equal(placeholderNode.attrs.placeholder, e.api.messages.de['composer.placeholder']);
assert.equal(ariaNode.attrs['aria-label'], e.api.messages.de['lang.label']);
e.api.setLanguage('fr');
e.api.apply(fakeRoot);
assert.equal(textNode.textContent, e.api.messages.fr['send']);
assert.equal(placeholderNode.attrs.placeholder, e.api.messages.fr['composer.placeholder']);
assert.equal(ariaNode.attrs['aria-label'], e.api.messages.fr['lang.label']);

console.log(JSON.stringify({ ok: true, languages: state.languages.length, normalizedAliases: aliases.length, staticNodes: 3 }));
`
