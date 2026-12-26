package clientweb

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
)

func TestHandlerRequiresBrowserKeyAndHidesHostToken(t *testing.T) {
	host := newFakeHost(t)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))

	get := func(target string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	if w := get("/", nil); w.Code != http.StatusForbidden {
		t.Fatalf("no cookie = %d", w.Code)
	}
	if w := get("/?key=wrong", nil); w.Code != http.StatusForbidden {
		t.Fatalf("wrong key = %d", w.Code)
	}
	w := get("/?key="+browserKey, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("key exchange = %d location=%q", w.Code, w.Header().Get("Location"))
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" {
		t.Fatalf("cookie = %+v", cookie)
	}
	requireNoHostSecret(t, "key exchange response", w.Body.String())

	w = get("/", cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("authed GET = %d: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{
		fakeHostVer, "Host 已连接", "4242", "Schema 版本", "2026-01-02T03:04:05Z",
		"Host 版本", "协议版本", "Host PID", "WebUI 版本", "配置",
		"新建会话", "会话", "发送", "消息输入框", "LLM 配置",
		"Base URL", "模型", "API Key", "保存配置", "会话列表", "消息区",
		"quote-action", "Alt+Q", "quote.label", "quote.add",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
	requireNoHostSecret(t, "WebUI page", body)
	if strings.Contains(body, host.srv.URL) {
		t.Errorf("WebUI page should not expose the Host URL")
	}
	// The shell must load only same-origin embedded assets: i18n.js, the vendored
	// KaTeX runtime and app.js (in that order), with no inline script or style
	// declarations that CSP would have to weaken for.
	if strings.Count(body, "<script") != 3 {
		t.Errorf("page should load exactly three external same-origin scripts (i18n, katex, app)")
	}
	i18nAt := strings.Index(body, `<script defer src="/assets/i18n.js"></script>`)
	katexAt := strings.Index(body, `<script defer src="/assets/vendor/katex.min.js"></script>`)
	appAt := strings.Index(body, `<script defer src="/assets/app.js"></script>`)
	if i18nAt < 0 || katexAt < 0 || appAt < 0 || i18nAt > katexAt || katexAt > appAt {
		t.Errorf("page must load i18n.js, vendored katex.min.js then app.js in order (i18n=%d katex=%d app=%d)", i18nAt, katexAt, appAt)
	}
	if !strings.Contains(body, `<link rel="stylesheet" href="/assets/app.css">`) {
		t.Errorf("page should load the same-origin stylesheet")
	}
	if !strings.Contains(body, `<link rel="icon" type="image/svg+xml" href="/assets/logo.svg">`) ||
		!strings.Contains(body, `<link rel="alternate icon" type="image/x-icon" href="/assets/favicon.ico">`) {
		t.Errorf("page should declare the same-origin Foldwing favicon (SVG and ICO fallback)")
	}
	if !strings.Contains(body, `<img class="brand-logo" src="/assets/logo.svg" width="30" height="30" alt="" aria-hidden="true">`) {
		t.Errorf("WebUI header should show the same-origin Foldwing brand logo")
	}
	for _, inline := range []string{"style=", "onclick=", "onerror=", "javascript:"} {
		if strings.Contains(body, inline) {
			t.Errorf("page must not contain inline %q", inline)
		}
	}
	if strings.Contains(body, "innerHTML") {
		t.Errorf("page must not rely on innerHTML")
	}

	csp := w.Header().Get("Content-Security-Policy")
	for _, want := range []string{
		"default-src 'none'", "script-src 'self'", "style-src 'self'",
		"connect-src 'self'", "img-src 'self' data:", "base-uri 'none'",
		"form-action 'none'", "frame-ancestors 'none'",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q missing %q", csp, want)
		}
	}
	for _, weak := range []string{"unsafe-inline", "unsafe-eval"} {
		if strings.Contains(csp, weak) {
			t.Errorf("CSP must not contain %q: %q", weak, csp)
		}
	}
	for header, want := range map[string]string{
		"X-Content-Type-Options":     "nosniff",
		"X-Frame-Options":            "DENY",
		"Referrer-Policy":            "no-referrer",
		"Cache-Control":              "no-store",
		"Cross-Origin-Opener-Policy": "same-origin",
	} {
		if got := w.Header().Get(header); got != want {
			t.Errorf("header %s = %q, want %q", header, got, want)
		}
	}

	r := httptest.NewRequest(http.MethodGet, "/other", nil)
	r.AddCookie(cookie)
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	if rw.Code != http.StatusNotFound {
		t.Fatalf("other path = %d", rw.Code)
	}
	r = httptest.NewRequest(http.MethodPost, "/", nil)
	r.AddCookie(cookie)
	rw = httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	if rw.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST / = %d", rw.Code)
	}
	if allow := rw.Header().Get("Allow"); allow != http.MethodGet {
		t.Errorf("POST / Allow = %q", allow)
	}

	// Static assets are cookie-protected like every other route.
	for _, asset := range []string{"/assets/app.js", "/assets/i18n.js", "/assets/app.css", "/assets/logo.svg", "/assets/favicon.ico", "/assets/vendor/katex.min.js", "/assets/vendor/katex.LICENSE.txt"} {
		if w := get(asset, nil); w.Code != http.StatusForbidden {
			t.Errorf("anonymous %s = %d, want 403", asset, w.Code)
		}
	}
	if w := get("/assets/missing.js", cookie); w.Code != http.StatusNotFound {
		t.Errorf("missing asset = %d", w.Code)
	}
}

func TestStaticAssetsReachableAndSafe(t *testing.T) {
	host := newFakeHost(t)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)

	jsResp := c.get("/assets/app.js")
	if jsResp.Code != http.StatusOK {
		t.Fatalf("app.js = %d", jsResp.Code)
	}
	if ct := jsResp.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("app.js content-type = %q", ct)
	}
	if jsResp.Body.String() != appJS {
		t.Error("served app.js differs from embedded asset")
	}
	requireNoHostSecret(t, "app.js", jsResp.Body.String())
	if csp := jsResp.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("asset response missing CSP: %q", csp)
	}

	i18nResp := c.get("/assets/i18n.js")
	if i18nResp.Code != http.StatusOK {
		t.Fatalf("i18n.js = %d", i18nResp.Code)
	}
	if ct := i18nResp.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("i18n.js content-type = %q", ct)
	}
	if i18nResp.Body.String() != i18nJS || i18nJS == "" {
		t.Error("served i18n.js differs from the embedded asset or is empty")
	}
	requireNoHostSecret(t, "i18n.js", i18nResp.Body.String())
	if csp := i18nResp.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("i18n.js response missing CSP: %q", csp)
	}

	cssResp := c.get("/assets/app.css")
	if cssResp.Code != http.StatusOK {
		t.Fatalf("app.css = %d", cssResp.Code)
	}
	if ct := cssResp.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
		t.Errorf("app.css content-type = %q", ct)
	}
	if cssResp.Body.String() != appCSS {
		t.Error("served app.css differs from embedded asset")
	}

	katexResp := c.get("/assets/vendor/katex.min.js")
	if katexResp.Code != http.StatusOK {
		t.Fatalf("katex.min.js = %d", katexResp.Code)
	}
	if ct := katexResp.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("katex.min.js content-type = %q", ct)
	}
	if katexResp.Body.String() != katexJS || katexJS == "" {
		t.Error("served katex.min.js differs from embedded asset or is empty")
	}
	if !strings.Contains(katexJS, "0.19.1") {
		t.Error("vendored katex.min.js does not report the pinned 0.19.1 version")
	}
	if csp := katexResp.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("katex.min.js response missing CSP: %q", csp)
	}
	licenseResp := c.get("/assets/vendor/katex.LICENSE.txt")
	if licenseResp.Code != http.StatusOK || licenseResp.Body.String() != katexLicense {
		t.Errorf("katex license asset mismatch: code=%d", licenseResp.Code)
	}
	if !strings.Contains(katexLicense, "The MIT License") || !strings.Contains(katexLicense, "Khan Academy") {
		t.Error("vendored KaTeX license text is missing or truncated")
	}

	logoResp := c.get("/assets/logo.svg")
	if logoResp.Code != http.StatusOK {
		t.Fatalf("logo.svg = %d", logoResp.Code)
	}
	if ct := logoResp.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/svg+xml") {
		t.Errorf("logo.svg content-type = %q", ct)
	}
	if logoResp.Body.String() != logoAsset || logoAsset == "" {
		t.Error("served logo.svg differs from the embedded asset or is empty")
	}
	for _, want := range []string{"<svg", "viewBox=\"0 0 1024 1024\"", "#FBF5E9", "#FF8A5B", "clipPath"} {
		if !strings.Contains(logoAsset, want) {
			t.Errorf("logo.svg missing %q", want)
		}
	}
	if strings.Contains(logoAsset, "<script") || strings.Contains(logoAsset, "href=\"http") {
		t.Error("logo.svg must stay a static self-contained image")
	}
	if csp := logoResp.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("logo.svg response missing CSP: %q", csp)
	}
	favResp := c.get("/assets/favicon.ico")
	if favResp.Code != http.StatusOK {
		t.Fatalf("favicon.ico = %d", favResp.Code)
	}
	if ct := favResp.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/x-icon") {
		t.Errorf("favicon.ico content-type = %q", ct)
	}
	if len(faviconAsset) < 4 || string(faviconAsset[:4]) != "\x00\x00\x01\x00" || favResp.Body.Len() != len(faviconAsset) {
		t.Error("served favicon.ico is not a valid ICO or differs from the embedded bytes")
	}

	if appJS == "" || appCSS == "" || i18nJS == "" || katexJS == "" || katexLicense == "" || logoAsset == "" || len(faviconAsset) == 0 {
		t.Fatal("embedded assets are empty")
	}
	// No HTML injection sinks, no eval-like dynamic code. Approval polling uses
	// chained one-shot setTimeout calls (never setInterval).
	for _, banned := range []string{
		"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write",
		"setInterval", "eval(", "new Function",
		"sessionStorage", "<script", "document.cookie",
	} {
		if strings.Contains(appJS, banned) {
			t.Errorf("app.js must not contain %q", banned)
		}
	}
	if strings.Count(appJS, "setTimeout") < 1 {
		t.Error("app.js must poll pending approvals with setTimeout")
	}
	// app.js may use localStorage only for the browser-local theme preference.
	for _, line := range strings.Split(appJS, "\n") {
		if strings.Contains(line, "localStorage") && !strings.Contains(line, "THEME_STORAGE_KEY") {
			t.Errorf("app.js localStorage use is not the theme preference: %q", strings.TrimSpace(line))
		}
	}
	// i18n.js is the only asset allowed to persist the locale preference; it must
	// stay dependency-free and free of HTML/script injection sinks too.
	for _, banned := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "setInterval", "setTimeout", "eval(", "new Function", "<script"} {
		if strings.Contains(i18nJS, banned) {
			t.Errorf("i18n.js must not contain %q", banned)
		}
	}
	for _, want := range []string{"MoteI18n", "mote.locale", "normalizeLocale", "replaceState"} {
		if !strings.Contains(i18nJS, want) {
			t.Errorf("i18n.js missing %q", want)
		}
	}
	// Required browser behaviour: same-origin API, custom write header, safe DOM
	// text insertion, Enter/Shift+Enter, Esc, auto-growing textarea, config flow.
	for _, want := range []string{
		"X-Mote-Web", "/api/ui/status", "/api/ui/config", "/api/ui/sessions",
		"textContent", "createElement", "scrollHeight", "shiftKey", "Escape",
		"isComposing", "disabled", "encodeURIComponent",
		"api_key_set", "config-api-key", "entries", "tool-group", "reasoning",
		"/api/ui/security/password", "/api/ui/lock", "/api/ui/unlock", "/steer", "/export",
		"mote.theme", "data-theme", "Blob", "URL.createObjectURL", "download",
		"config-protocol", "config-reasoning", "config-system-prompt", "config-theme",
		"config-current-password", "config-new-password", "lock-host", "password-save",
		"password-remove", "export-log", "pending-steer", "send.steer",
		"formatQuoteText", "buildQuoteInsertion", "selectionchange", "pointerdown",
		"md-user-quote", "quote.add", "quote.inserted",
	} {
		if !strings.Contains(appJS, want) {
			t.Errorf("app.js missing %q", want)
		}
	}
	// The API key input is rendered as a password field and never prefilled.
	if !strings.Contains(pageHTML, `type="password" id="config-api-key" name="api_key" value=""`) {
		t.Error("page must contain an empty, non-prefilled password API key input")
	}
	// No external resources are referenced from embedded assets.
	for _, banned := range []string{"@import", "url(", "http://", "https://"} {
		if strings.Contains(appCSS, banned) {
			t.Errorf("app.css must not contain %q", banned)
		}
	}
	for _, banned := range []string{"http://", "https://", "XMLHttpRequest", "WebSocket"} {
		if strings.Contains(appJS, banned) {
			t.Errorf("app.js must not reference external endpoints (%q)", banned)
		}
	}
}

func TestRunPrintsLoopbackURLAndServesPage(t *testing.T) {
	host := newFakeHost(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pr, pw := io.Pipe()
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, Options{HostURL: host.srv.URL, Token: hostSecret, Out: pw})
	}()
	lineCh := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(pr).ReadString('\n')
		lineCh <- strings.TrimSpace(line)
	}()
	var line string
	select {
	case line = <-lineCh:
	case <-time.After(10 * time.Second):
		t.Fatal("WebUI did not print its URL")
	}
	if !strings.HasPrefix(line, "mote web: ") {
		t.Fatalf("banner = %q", line)
	}
	webURL := strings.TrimPrefix(line, "mote web: ")
	u, err := url.Parse(webURL)
	if err != nil || u.Hostname() != "127.0.0.1" || u.Query().Get("key") == "" {
		t.Fatalf("web URL = %q: %v", webURL, err)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	resp, err := client.Get(webURL)
	if err != nil {
		t.Fatalf("browser GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), fakeHostVer) {
		t.Fatalf("page = %d: %s", resp.StatusCode, string(body))
	}
	requireNoHostSecret(t, "Run page", string(body))
	if len(jar.Cookies(u)) == 0 {
		t.Fatal("browser session cookie was not stored")
	}
	if resp.Request.URL.String() != "http://"+u.Host+"/" {
		t.Fatalf("browser was not redirected to clean URL: %s", resp.Request.URL)
	}

	// The running server exposes the same browser API and assets to the cookie.
	for _, tc := range []struct{ path, want string }{
		{"/api/ui/status", fakeHostVer},
		{"/api/ui/config", "api_key_set"},
		{"/api/ui/sessions", "sessions"},
		{"/assets/app.js", "X-Mote-Web"},
		{"/assets/i18n.js", "MoteI18n"},
		{"/assets/app.css", "prefers-color-scheme"},
	} {
		r, err := client.Get("http://" + u.Host + tc.path)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		b, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if r.StatusCode != http.StatusOK || !strings.Contains(string(b), tc.want) {
			t.Errorf("GET %s = %d, body missing %q", tc.path, r.StatusCode, tc.want)
		}
		requireNoHostSecret(t, "Run "+tc.path, string(b))
	}
	var statusBody statusAPIResponse
	r, err := client.Get("http://" + u.Host + "/api/ui/status")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	_ = json.NewDecoder(r.Body).Decode(&statusBody)
	_ = r.Body.Close()
	if statusBody.Version != fakeHostVer || statusBody.Protocol != version.Current.String() {
		t.Errorf("Run status = %+v", statusBody)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run returned: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("WebUI did not stop after cancel")
	}
}

func TestRunMissingEnvironment(t *testing.T) {
	t.Setenv("MOTE_HOST_URL", "")
	t.Setenv("MOTE_HOST_TOKEN", "")
	err := Run(context.Background(), Options{Out: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "MOTE_HOST_URL") {
		t.Fatalf("missing env error = %v", err)
	}
}

func TestPageEscapesHostErrorText(t *testing.T) {
	host := newFakeHost(t)
	host.failRoute("GET", "/api/v1/status", failure.New(failure.Internal, "<script>alert(1)</script> "+hostSecret))
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)
	w := c.get("/")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("page with Host error = %d, want 502", w.Code)
	}
	body := w.Body.String()
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatal("Host error HTML was not escaped in the template")
	}
	requireNoHostSecret(t, "error page", body)
	if !strings.Contains(body, "[redacted]") {
		t.Error("error page should show redacted Host error text")
	}
}

// TestKeyExchangePreservesLanguageQuery pins that the one-time key exchange
// keeps ?lang=... (and any future parameters) so the first page a browser opens
// already carries the requested locale, while the secret key is dropped.
func TestKeyExchangePreservesLanguageQuery(t *testing.T) {
	host := newFakeHost(t)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))

	r := httptest.NewRequest(http.MethodGet, "/?key="+browserKey+"&lang=ja&foo=bar", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("key exchange with lang = %d, want 303", w.Code)
	}
	location := w.Header().Get("Location")
	u, err := url.Parse(location)
	if err != nil {
		t.Fatalf("Location %q: %v", location, err)
	}
	q := u.Query()
	if u.Path != "/" || q.Get("lang") != "ja" || q.Get("foo") != "bar" {
		t.Errorf("Location = %q, want / with lang=ja and foo=bar", location)
	}
	if q.Get("key") != "" {
		t.Errorf("Location = %q, the one-time key must not survive the exchange", location)
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie = %+v", cookie)
	}
}
