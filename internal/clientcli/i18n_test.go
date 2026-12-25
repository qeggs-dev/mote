package clientcli

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/wire"
)

func TestNormalizeLanguage(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"en", "en", true}, {"EN", "en", true}, {" en ", "en", true},
		{"zh-CN", "zh-CN", true}, {"zh-cn", "zh-CN", true}, {"zh_CN", "zh-CN", true},
		{"zh", "zh-CN", true}, {"zh-Hans", "zh-CN", true}, {"zh-Hans-CN", "zh-CN", true}, {"zh-SG", "zh-CN", true},
		{"zh-TW", "zh-TW", true}, {"zh_Hant", "zh-TW", true}, {"zh-HK", "zh-TW", true}, {"zh-Hant-TW", "zh-TW", true},
		{"ja", "ja", true}, {"ja-JP", "ja", true}, {"JA_jp", "ja", true},
		{"ko-KR", "ko", true}, {"es-419", "es", true}, {"fr-CA", "fr", true}, {"de-AT", "de", true},
		{"it-IT", "it", true}, {"pt", "pt-BR", true}, {"pt_BR", "pt-BR", true}, {"pt-PT", "pt-BR", true},
		{"ru-RU", "ru", true}, {"vi-VN", "vi", true},
		{"", "", false}, {"   ", "", false}, {"xx", "", false}, {"ar", "", false},
		{"hi", "", false}, {"english", "", false},
		{"zh-XX", "zh-CN", true}, // any region variant of a supported base maps to its locale
		{"en-XX", "en", true},
	}
	for _, tc := range cases {
		got, ok := NormalizeLanguage(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("NormalizeLanguage(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestRequestedLanguagePrecedence(t *testing.T) {
	cases := []struct {
		name    string
		flag    string
		flagSet bool
		env     string
		want    string
		wantErr bool
	}{
		{name: "nothing requested", want: ""},
		{name: "flag wins env", flag: "zh-CN", flagSet: true, env: "ja", want: "zh-CN"},
		{name: "flag normalizes", flag: "zh_cn", flagSet: true, want: "zh-CN"},
		{name: "flag wins invalid env", flag: "es", flagSet: true, env: "bogus", want: "es"},
		{name: "env alone", env: "JA", want: "ja"},
		{name: "env alias", env: "pt", want: "pt-BR"},
		{name: "empty flag set is invalid", flag: "", flagSet: true, wantErr: true},
		{name: "invalid flag", flag: "bogus", flagSet: true, wantErr: true},
		{name: "invalid env", env: "bogus", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := RequestedLanguage(tc.flag, tc.flagSet, tc.env)
			if tc.wantErr {
				if err == nil || failure.CodeOf(err) != failure.Usage {
					t.Fatalf("RequestedLanguage() error = %v, want Usage error", err)
				}
				if !strings.Contains(err.Error(), "supported locales") || !strings.Contains(err.Error(), "zh-CN") {
					t.Fatalf("invalid language error must list locales: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("RequestedLanguage(): %v", err)
			}
			if got != tc.want {
				t.Fatalf("RequestedLanguage = %q, want %q", got, tc.want)
			}
			// ResolveLanguage adds the default only when nothing was requested.
			resolved, rerr := ResolveLanguage(tc.flag, tc.flagSet, tc.env)
			if rerr != nil {
				t.Fatalf("ResolveLanguage(): %v", rerr)
			}
			wantResolved := tc.want
			if wantResolved == "" {
				wantResolved = DefaultLanguage
			}
			if resolved != wantResolved {
				t.Fatalf("ResolveLanguage = %q, want %q", resolved, wantResolved)
			}
		})
	}
}

var catalogVerbRE = regexp.MustCompile(`%(?:\[(\d+)\])?[-+# 0]*(?:\d+)?(?:\.\d+)?([a-zA-Z%])`)

func catalogVerbs(s string) string {
	matches := catalogVerbRE.FindAllStringSubmatch(s, -1)
	out := make([]byte, 0, len(matches))
	for _, m := range matches {
		if m[2] != "%" {
			out = append(out, m[2][0])
		}
	}
	return string(out)
}

func TestAllLocalesHaveCompleteCatalogs(t *testing.T) {
	if len(catalogs) != len(languageOrder) {
		t.Fatalf("catalog count = %d, want %d", len(catalogs), len(languageOrder))
	}
	if got := LanguageCodes(); strings.Join(got, ",") != "en,zh-CN,zh-TW,ja,ko,es,fr,de,it,pt-BR,ru,vi" {
		t.Fatalf("LanguageCodes = %v", got)
	}
	for _, code := range LanguageCodes() {
		cat, ok := catalogs[code]
		if !ok {
			t.Fatalf("missing catalog for %s", code)
		}
		for key, enMsg := range catalogEN {
			msg, found := cat[key]
			if !found || strings.TrimSpace(msg) == "" {
				t.Errorf("%s: missing or empty key %q", code, key)
				continue
			}
			if code == "en" {
				continue
			}
			if strings.Contains(msg, "%!") {
				t.Errorf("%s.%s contains a malformed format verb: %q", code, key, msg)
			}
			if got, want := catalogVerbs(msg), catalogVerbs(enMsg); got != want {
				t.Errorf("%s.%s format verbs = %q, want %q (en: %q)", code, key, got, want, enMsg)
			}
		}
		for key := range cat {
			if _, ok := catalogEN[key]; !ok {
				t.Errorf("%s: extra key %q not in the English catalog", code, key)
			}
		}
	}
	if len(SupportedLanguages()) != 12 || SupportedLanguages()[0].Code != "en" {
		t.Fatalf("SupportedLanguages() = %+v", SupportedLanguages())
	}
}

func TestCatalogFallbackToEnglish(t *testing.T) {
	saved, had := catalogs["ja"]["startup.hint"]
	if !had {
		t.Fatal("ja catalog is missing startup.hint")
	}
	delete(catalogs["ja"], "startup.hint")
	defer func() { catalogs["ja"]["startup.hint"] = saved }()
	if got := messageFor("ja", "startup.hint"); got != catalogEN["startup.hint"] {
		t.Fatalf("missing key fallback = %q, want English %q", got, catalogEN["startup.hint"])
	}
	if got := messageFor("no-such-locale", "startup.hint"); got != catalogEN["startup.hint"] {
		t.Fatalf("unknown locale fallback = %q", got)
	}
	if got := messageFor("en", "no.such.key"); got != "no.such.key" {
		t.Fatalf("unknown key fallback = %q", got)
	}
	if got := translate("ja", "flash.tabComplete", "/status", 1, 2); !strings.Contains(got, "/status") || strings.Contains(got, "%") {
		t.Fatalf("translate with args = %q", got)
	}
}

func TestUsageTextLanguageSwitch(t *testing.T) {
	enUsage := UsageText(DefaultLanguage)
	for _, want := range []string{"--lang CODE", "--language", "Supported:", "en, zh-CN, zh-TW, ja, ko, es, fr, de, it, pt-BR, ru, vi", "MOTE_CLI_LANG"} {
		if !strings.Contains(enUsage, want) {
			t.Errorf("English usage missing %q", want)
		}
	}
	for _, code := range LanguageCodes() {
		text := UsageText(code)
		if !strings.Contains(text, "--lang") || !strings.Contains(text, "--language") {
			t.Errorf("%s usage does not mention --lang/--language", code)
		}
		if !strings.Contains(text, LanguageList()) {
			t.Errorf("%s usage does not list supported locales", code)
		}
		if code != "en" && text == enUsage {
			t.Errorf("%s usage is not translated", code)
		}
	}
	if got := UsageText("bogus"); got != enUsage {
		t.Error("unknown language usage should fall back to English")
	}
	if !strings.Contains(UsageText("zh-CN"), "CLI 界面语言") {
		t.Error("zh-CN usage is not switched")
	}
	if !strings.Contains(UsageText("ja"), "使い方") {
		t.Error("ja usage is not switched")
	}
}

func TestDefaultLanguageEnglishUI(t *testing.T) {
	u := newVimUI(80, 24, &logView{})
	if u.lang != DefaultLanguage {
		t.Fatalf("newVimUI lang = %q, want %q", u.lang, DefaultLanguage)
	}
	plain := stripANSI(u.renderFrame())
	for _, want := range []string{
		"● INSERT · typing", "CHAT", "Enter send", "Ctrl+J newline", "? for shortcuts",
		"Type a message, or / for commands", "Ln 1/1", "❯ ",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("default English frame missing %q\n%s", want, plain)
		}
	}

	u.busy = true
	u.activeSeq = 1
	u.started = u.now()
	plain = stripANSI(u.renderFrame())
	for _, want := range []string{"Waiting for reply…", "Thinking…", "Esc / Ctrl+C interrupt"} {
		if !strings.Contains(plain, want) {
			t.Errorf("English busy frame missing %q\n%s", want, plain)
		}
	}
	u.busy = false
	u.activeSeq = 0

	// NORMAL badge and hint.
	feedText(u, "hello")
	pressKey(u, keyEsc)
	plain = stripANSI(u.renderFrame())
	for _, want := range []string{"● NORMAL · modal", "i/a type"} {
		if !strings.Contains(plain, want) {
			t.Errorf("English NORMAL frame missing %q\n%s", want, plain)
		}
	}

	// Help panel header and catalog.
	u = newVimUI(80, 24, &logView{})
	u.handleKey(keyEvent{kind: keyRune, r: '?'})
	plain = stripANSI(u.renderFrame())
	for _, want := range []string{"Shortcuts", "Input · INSERT", "Enter", "NORMAL mode"} {
		if !strings.Contains(plain, want) {
			t.Errorf("English help frame missing %q\n%s", want, plain)
		}
	}

	// Approval card prompt / badge / note.
	u = newVimUI(80, 24, &logView{})
	u.busy = true
	u.activeSeq = 1
	u.applyApproval(&wire.ApprovalRequest{ID: "a1", Description: "Read outside", Tool: "read_file", Action: "read", Target: "/outside/x", Reason: "outside workspace", Workspace: "/work"})
	plain = stripANSI(u.renderFrame())
	for _, want := range []string{"Approval required: Read outside", "Tool: read_file · Action: read", "Target: /outside/x", "Reason: outside workspace", "Workspace: /work", "Approval mode", "Approve>", "APPROVAL"} {
		if !strings.Contains(plain, want) {
			t.Errorf("English approval frame missing %q\n%s", want, plain)
		}
	}
	u.approvalBuf = editBufferFromString("maybe")
	pressKey(u, keyEnter)
	plain = stripANSI(u.renderFrame())
	if !strings.Contains(plain, "Invalid input: type y/yes or n/no (case-insensitive)") {
		t.Errorf("English approval invalid note missing:\n%s", plain)
	}

	// Streaming live block.
	s := newVimUI(80, 24, &logView{})
	s.busy = true
	s.activeSeq = 1
	s.nextSeq = 1
	s.started = s.now()
	s.applyStreamEvent(1, wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 1})
	s.applyStreamEvent(1, wire.StreamEvent{Type: wire.StreamEventReasoningDelta, Delta: "weigh it"})
	s.applyStreamEvent(1, wire.StreamEvent{Type: wire.StreamEventTextDelta, Delta: "Hello"})
	s.applyStreamEvent(1, wire.StreamEvent{Type: wire.StreamEventToolCallStarted, Index: 0, CallID: "c1", Name: "read_file"})
	s.applyStreamEvent(1, wire.StreamEvent{Type: wire.StreamEventToolCallCompleted, Index: 0, CallID: "c1", Name: "read_file", Arguments: "{\"path\":\"a.txt\"}"})
	plain = stripANSI(s.renderFrame())
	for _, want := range []string{"✻ Streaming", "step 1", "✻ Thinking…", "running", "read_file"} {
		if !strings.Contains(plain, want) {
			t.Errorf("English live block missing %q\n%s", want, plain)
		}
	}
	s.applyStreamEvent(1, wire.StreamEvent{Type: wire.StreamEventToolResult, Index: 0, CallID: "c1", Name: "read_file", IsError: true})
	plain = stripANSI(s.renderFrame())
	if !strings.Contains(plain, "error") {
		t.Errorf("English live error state missing:\n%s", plain)
	}
}

func TestRepresentativeLocalesSwitchUI(t *testing.T) {
	cases := []struct {
		lang string
		want []string
	}{
		{"zh-CN", []string{"● INSERT · 输入", "输入消息，或 / 使用命令", "快捷键 Shortcuts", "审批"}},
		{"ja", []string{"● INSERT · 入力", "メッセージを入力", "ショートカット", "承認"}},
		{"es", []string{"● INSERT · escritura", "Escriba un mensaje", "Atajos", "Aprobación"}},
		{"fr", []string{"● INSERT · saisie", "Tapez un message", "Raccourcis", "Approbation"}},
		{"de", []string{"● INSERT · Eingabe", "Nachricht tippen", "Kurzbefehle", "Freigabe"}},
		{"ru", []string{"● INSERT · ввод", "Введите сообщение", "Клавиши", "Одобрение"}},
		{"vi", []string{"● INSERT · nhập", "Gõ tin nhắn", "Phím tắt", "Phê duyệt"}},
		{"pt-BR", []string{"● INSERT · digitação", "Digite uma mensagem", "Atalhos", "Aprovação"}},
	}
	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			u := newVimUI(100, 30, &logView{})
			u.setLanguage(tc.lang)
			if u.log.lang != tc.lang {
				t.Fatalf("log lang = %q, want %q", u.log.lang, tc.lang)
			}
			plain := stripANSI(u.renderFrame())
			for _, want := range tc.want[:2] {
				if !strings.Contains(plain, want) {
					t.Errorf("%s frame missing %q\n%s", tc.lang, want, plain)
				}
			}
			u.showHelp = true
			plain = stripANSI(u.renderFrame())
			if !strings.Contains(plain, tc.want[2]) {
				t.Errorf("%s help frame missing %q\n%s", tc.lang, tc.want[2], plain)
			}
			// The approval section is at the bottom of the panel; scroll there.
			u.handleKey(keyEvent{kind: keyRune, r: 'G'})
			plain = stripANSI(u.renderFrame())
			if !strings.Contains(plain, tc.want[3]) {
				t.Errorf("%s scrolled help frame missing %q\n%s", tc.lang, tc.want[3], plain)
			}
			if got := translate(tc.lang, "badge.insert"); !strings.Contains(got, "INSERT") {
				t.Errorf("%s badge lost the stable INSERT token: %q", tc.lang, got)
			}
			if got := translate(tc.lang, "approval.badge"); !strings.Contains(got, "APPROVAL") {
				t.Errorf("%s approval badge lost the stable APPROVAL token: %q", tc.lang, got)
			}
		})
	}
}

func TestHelpLayoutFitsEveryLocale(t *testing.T) {
	for _, code := range LanguageCodes() {
		for _, width := range []int{79, 56, 40, 24, 10} {
			lines := buildHelpLinesLang(code, width)
			if len(lines) == 0 {
				t.Fatalf("%s width %d: no help lines", code, width)
			}
			for i, l := range lines {
				if w := displayWidth(l.plain); w > width {
					t.Errorf("%s width %d: line %d display width %d > %d: %q", code, width, i, w, width, l.plain)
				}
			}
		}
		wide := buildHelpLinesLang(code, 79)
		foundKey := false
		for _, l := range wide {
			if strings.HasPrefix(l.plain, "  Enter ") {
				foundKey = true
				break
			}
		}
		if !foundKey {
			t.Errorf("%s: aligned help column missing the Enter row", code)
		}
		narrow := buildHelpLinesLang(code, 40)
		foundSingle := false
		for _, l := range narrow {
			if strings.Contains(l.plain, " — ") {
				foundSingle = true
				break
			}
		}
		if !foundSingle {
			t.Errorf("%s: narrow help did not fall back to a single column", code)
		}
	}
}

func TestHelpPanelScrollsInEveryLocale(t *testing.T) {
	for _, code := range LanguageCodes() {
		u := newVimUI(80, 24, &logView{})
		u.setLanguage(code)
		u.handleKey(keyEvent{kind: keyRune, r: '?'})
		if !u.showHelp {
			t.Fatalf("%s: ? did not open help", code)
		}
		frame := stripANSI(u.renderFrame())
		if displayWidth(frame) == 0 {
			t.Fatalf("%s: empty help frame", code)
		}
		total := len(buildHelpLinesLang(code, innerWidth(u.width)))
		maxScroll := total - u.layout().logRows
		if maxScroll <= 0 {
			t.Fatalf("%s: help does not need scrolling at 80x24 (%d lines)", code, total)
		}
		u.handleKey(keyEvent{kind: keyPageDown})
		if u.helpScroll <= 0 || u.helpScroll > maxScroll {
			t.Errorf("%s: PageDown scroll = %d, max %d", code, u.helpScroll, maxScroll)
		}
		u.handleKey(keyEvent{kind: keyRune, r: 'G'})
		if u.helpScroll != maxScroll {
			t.Errorf("%s: G scroll = %d, want %d", code, u.helpScroll, maxScroll)
		}
		for i := 0; i < 2; i++ {
			u.handleKey(keyEvent{kind: keyPageDown})
		}
		if u.helpScroll != maxScroll {
			t.Errorf("%s: scroll not clamped: %d > %d", code, u.helpScroll, maxScroll)
		}
		u.handleKey(keyEvent{kind: keyRune, r: 'g'})
		if u.helpScroll != 0 {
			t.Errorf("%s: g scroll = %d, want 0", code, u.helpScroll)
		}
		// The scrolled frame must still fit the terminal.
		for i, row := range framePlainRows(u) {
			if w := displayWidth(row); w > u.width {
				t.Errorf("%s: help row %d width %d > %d: %q", code, i, w, u.width, row)
			}
		}
	}
}

func TestSandboxSummaryLocalized(t *testing.T) {
	st := wire.StatusResponse{Workspace: "/w", SandboxMode: "workspace"}
	en := strings.Join(sandboxSummaryLines(st), "\n")
	if !strings.Contains(en, "outside access requires approval") {
		t.Fatalf("English sandbox summary = %q", en)
	}
	zh := strings.Join(sandboxSummaryLinesLang("zh-CN", st), "\n")
	if !strings.Contains(zh, "区外访问需要审批") {
		t.Fatalf("Chinese sandbox summary = %q", zh)
	}
	ja := strings.Join(sandboxSummaryLinesLang("ja", st), "\n")
	if !strings.Contains(ja, "外側へのアクセスは承認が必要") {
		t.Fatalf("Japanese sandbox summary = %q", ja)
	}
	for _, line := range append(sandboxSummaryLinesLang("ar", st), sandboxSummaryLines(wire.StatusResponse{Workspace: "/w", SandboxMode: "none"})...) {
		if line == "" {
			t.Fatal("empty sandbox summary line")
		}
	}
}

func runCLIForTest(t *testing.T, opts Options, input string) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	opts.In = strings.NewReader(input)
	opts.Out = &out
	opts.Err = &errOut
	err := Run(context.Background(), opts)
	return out.String(), errOut.String(), err
}

func TestHostSavedLanguageSelectsStartupLanguage(t *testing.T) {
	t.Setenv(LanguageEnvVar, "")

	cases := []struct {
		name     string
		saved    string
		explicit string
		env      string
		wantLang string
	}{
		{name: "unset database defaults to en", saved: "", wantLang: "en"},
		{name: "database zh-CN", saved: "zh-CN", wantLang: "zh-CN"},
		{name: "database ja", saved: "ja", wantLang: "ja"},
		{name: "database fr with uppercase spelling", saved: "FR", wantLang: "fr"},
		{name: "unknown database value falls back to en", saved: "bogus", wantLang: "en"},
		{name: "explicit flag overrides database", saved: "ja", explicit: "zh-CN", wantLang: "zh-CN"},
		{name: "env overrides database", saved: "ja", env: "fr", wantLang: "fr"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(LanguageEnvVar, tc.env)
			srv, st := newFakeHost(t)
			defer srv.Close()
			st.config.CLILanguage = tc.saved
			out, _, err := runCLIForTest(t, Options{HostURL: srv.URL, Token: "tok", Lang: tc.explicit}, "/quit\n")
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			wantHint := messageFor(tc.wantLang, "startup.hint")
			if !strings.Contains(out, wantHint) {
				t.Errorf("startup output missing %s hint %q:\n%s", tc.wantLang, wantHint, out)
			}
			if tc.wantLang != "en" && strings.Contains(out, messageFor("en", "startup.hint")) {
				t.Errorf("startup output unexpectedly stayed English:\n%s", out)
			}
			if len(st.updates()) != 0 {
				t.Errorf("startup language resolution must not write the config: %+v", st.updates())
			}
		})
	}
}

func TestHostSavedLanguageAppliesToCommands(t *testing.T) {
	t.Setenv(LanguageEnvVar, "")
	srv, st := newFakeHost(t)
	defer srv.Close()
	st.config.CLILanguage = "ja"
	out, _, err := runCLIForTest(t, Options{HostURL: srv.URL, Token: "tok"}, "/help\n/status\n/quit\n")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(out, "コマンド:") || !strings.Contains(out, "状態: ok") {
		t.Errorf("commands were not rendered in the saved Japanese locale:\n%s", out[:min(len(out), 1200)])
	}
}

func TestExplicitOrEnvLanguageWinsOverHostSetting(t *testing.T) {
	t.Setenv(LanguageEnvVar, "")
	srv, st := newFakeHost(t)
	defer srv.Close()
	st.config.CLILanguage = "ja"
	out, _, err := runCLIForTest(t, Options{HostURL: srv.URL, Token: "tok", Lang: "zh-CN"}, "/quit\n")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(out, messageFor("zh-CN", "startup.hint")) {
		t.Errorf("explicit Lang did not override the saved language:\n%s", out)
	}
	if strings.Contains(out, messageFor("ja", "startup.hint")) {
		t.Errorf("startup leaked the overridden Japanese hint:\n%s", out)
	}
	t.Setenv(LanguageEnvVar, "fr")
	out, _, err = runCLIForTest(t, Options{HostURL: srv.URL, Token: "tok"}, "/quit\n")
	if err != nil {
		t.Fatalf("Run with env: %v", err)
	}
	if !strings.Contains(out, messageFor("fr", "startup.hint")) {
		t.Errorf("MOTE_CLI_LANG did not override the saved language:\n%s", out)
	}
}

func TestInvalidLanguageIsUsageErrorBeforeHostContact(t *testing.T) {
	t.Setenv(LanguageEnvVar, "")
	var out, errOut bytes.Buffer
	err := Run(context.Background(), Options{HostURL: "http://127.0.0.1:1", Token: "tok", Lang: "klingon", In: strings.NewReader(""), Out: &out, Err: &errOut})
	if failure.CodeOf(err) != failure.Usage {
		t.Fatalf("invalid Lang error code = %s: %v", failure.CodeOf(err), err)
	}
	if !strings.Contains(err.Error(), "supported locales") || !strings.Contains(err.Error(), "zh-CN") {
		t.Fatalf("invalid language error should list locales: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("invalid language wrote output: %q", out.String())
	}

	t.Setenv(LanguageEnvVar, "klingon")
	err = Run(context.Background(), Options{HostURL: "http://127.0.0.1:1", Token: "tok", In: strings.NewReader(""), Out: &out, Err: &errOut})
	if failure.CodeOf(err) != failure.Usage || !strings.Contains(err.Error(), "MOTE_CLI_LANG") {
		t.Fatalf("invalid env error = %s: %v", failure.CodeOf(err), err)
	}
}

func TestConfigSetLanguagePersistsAndAppliesToNextRun(t *testing.T) {
	t.Setenv(LanguageEnvVar, "")
	srv, st := newFakeHost(t)
	defer srv.Close()
	st.config = wire.ConfigResponse{BaseURL: "https://llm.example.test/v1", Model: "model-x", APIKeySet: true, Streaming: true}

	out, errOut, err := runCLIForTest(t, Options{HostURL: srv.URL, Token: "tok"}, "/config set language ja\n/config show\n/quit\n")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(out, "language: ja") {
		t.Errorf("/config show did not display the saved language:\n%s\n%s", out, errOut)
	}
	ups := st.updates()
	if len(ups) != 1 || ups[0].CLILanguage == nil || *ups[0].CLILanguage != "ja" {
		t.Fatalf("config update = %+v, want CLILanguage ja", ups)
	}
	if st.config.CLILanguage != "ja" {
		t.Fatalf("fake host cli_language = %q, want ja", st.config.CLILanguage)
	}
	// A new CLI run without flag/env now uses the persisted language.
	out2, _, err := runCLIForTest(t, Options{HostURL: srv.URL, Token: "tok"}, "/quit\n")
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if !strings.Contains(out2, messageFor("ja", "startup.hint")) {
		t.Errorf("new run did not pick up the saved language:\n%s", out2)
	}
}

func TestConfigSetLanguageNormalizesInvalidAndWorksWithoutModel(t *testing.T) {
	t.Setenv(LanguageEnvVar, "")
	srv, st := newFakeHost(t)
	defer srv.Close()

	out, errOut, err := runCLIForTest(t, Options{HostURL: srv.URL, Token: "tok"}, "/config set language zh_cn\n/quit\n")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	ups := st.updates()
	if len(ups) != 1 || ups[0].CLILanguage == nil || *ups[0].CLILanguage != "zh-CN" {
		t.Fatalf("normalized update = %+v, want zh-CN (out=%q err=%q)", ups, out, errOut)
	}
	if st.config.CLILanguage != "zh-CN" {
		t.Fatalf("saved language = %q, want zh-CN", st.config.CLILanguage)
	}

	srv2, st2 := newFakeHost(t)
	defer srv2.Close()
	_, errOut2, err := runCLIForTest(t, Options{HostURL: srv2.URL, Token: "tok"}, "/config set language unknown-lang\n/quit\n")
	if err != nil {
		t.Fatalf("invalid language Run: %v", err)
	}
	if !strings.Contains(errOut2, "invalid language") || !strings.Contains(errOut2, "zh-CN") {
		t.Errorf("invalid /config set language did not report an error listing locales: %q", errOut2)
	}
	if len(st2.updates()) != 0 {
		t.Errorf("invalid language reached UpdateConfig: %+v", st2.updates())
	}
	if st2.config.CLILanguage != "" && st2.config.CLILanguage != "en" {
		t.Errorf("invalid language changed the saved value: %q", st2.config.CLILanguage)
	}
}

func runLineApprovalLang(t *testing.T, h *approvalLineHost, lang, input string) (string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			HostURL: h.srv.URL, Token: "tok", In: strings.NewReader(input),
			Out: &out, Err: &errOut, Mode: CLIModeANSI, Lang: lang,
		})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v\nout=%s\nerr=%s", err, out.String(), errOut.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("localized line-mode approval flow hung: %s %s", out.String(), errOut.String())
	}
	return out.String(), errOut.String()
}

func TestANSILineModeApprovalLocalized(t *testing.T) {
	h := newApprovalLineHost(t, approvalFixture("apr-i18n"))
	out, errOut := runLineApprovalLang(t, h, "zh-CN", "go\nMAYBE\nyes\n/quit\n")
	for _, want := range []string{
		"=== 审批 / APPROVAL REQUIRED ===", "需要审批: Read the external release notes",
		"工具: read_file · 操作: read", "目标: D:\\outside\\notes.txt",
		"输入 y/yes 批准，n/no 拒绝（不分大小写），Enter 提交", "无效输入", "已批准，继续执行",
		"flow-done: go",
	} {
		if !strings.Contains(out+errOut, want) {
			t.Errorf("localized approval output missing %q:\n%s\n%s", want, out, errOut)
		}
	}
	if strings.Contains(out, "\x1b") || strings.Contains(errOut, "\x1b") {
		t.Error("localized line approval emitted ESC")
	}
	if decisions := h.decisionLog(); len(decisions) != 1 || decisions[0].Approve == nil || !*decisions[0].Approve {
		t.Fatalf("decisions = %+v", decisions)
	}

	h2 := newApprovalLineHost(t, approvalFixture("apr-i18n-ja"))
	out2, _ := runLineApprovalLang(t, h2, "ja", "go\nno\n/quit\n")
	for _, want := range []string{"承認が必要:", "ツール: read_file · 操作: read", "拒否しました"} {
		if !strings.Contains(out2, want) {
			t.Errorf("Japanese approval output missing %q:\n%s", want, out2)
		}
	}
}

func TestANSILineModeStreamingLocalized(t *testing.T) {
	h := &cliStreamFakeHost{streaming: true}
	srv := h.server(t)
	defer srv.Close()
	t.Setenv(LanguageEnvVar, "")
	var out, errOut bytes.Buffer
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", Mode: CLIModeANSI, Lang: "zh-CN",
		In: strings.NewReader("stream\n/quit\n"), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "[思考] plan ") {
		t.Errorf("localized thinking prefix missing: %q", got)
	}
	if !strings.Contains(got, "[1 次工具调用，2 步，5 tokens]") {
		t.Errorf("localized summary missing: %q", got)
	}
	if strings.Contains(got, "\x1b") {
		t.Errorf("localized ANSI stream emitted ESC: %q", got)
	}
	// Sandbox lines and startup hint in the selected language.
	if !strings.Contains(got, "工作区:") && !strings.Contains(got, "已连接到 host") {
		t.Errorf("localized startup lines missing: %q", got[:min(len(got), 500)])
	}
}

func TestLocalizedSlashMenuAndApprovalDetails(t *testing.T) {
	for _, code := range LanguageCodes() {
		u := newVimUI(100, 30, &logView{})
		u.setLanguage(code)
		feedText(u, "/s")
		plain := stripANSI(u.renderFrame())
		for _, key := range []string{"slash.status", "slash.sessions"} {
			want := messageFor(code, key)
			if !strings.Contains(plain, want) {
				t.Errorf("%s: slash menu missing localized %s %q", code, key, want)
			}
		}

		u = newVimUI(100, 30, &logView{})
		u.setLanguage(code)
		u.busy = true
		u.activeSeq = 1
		u.applyApproval(&wire.ApprovalRequest{ID: "a1", Description: "desc", Tool: "read_file", Action: "read", Target: "/x"})
		plain = stripANSI(u.renderFrame())
		for _, want := range []string{
			translate(code, "approval.field.title", "desc"),
			translate(code, "approval.field.toolAction", "read_file", "read"),
			translate(code, "approval.field.target", "/x"),
			translate(code, "approval.field.workspace", "/work"),
		} {
			if want == translate(code, "approval.field.workspace", "/work") && !strings.Contains(translate(code, "approval.field.title", "desc"), "%!") {
				// Workspace is omitted when the request has none.
				continue
			}
			if !strings.Contains(plain, want) {
				t.Errorf("%s: approval card missing localized detail %q", code, want)
			}
		}
	}
}
