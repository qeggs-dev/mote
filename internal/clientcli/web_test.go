package clientcli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

func TestWebCommandPrintsRegisteredURL(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	const browserURL = "http://127.0.0.1:43210/?key=abc123def456"
	st.mu.Lock()
	st.webuiURL = browserURL
	st.mu.Unlock()

	r, out := newTestRepl(t, srv.URL)
	r.lang = DefaultLanguage
	quit, err := r.command("/web")
	if err != nil {
		t.Fatalf("/web: %v", err)
	}
	if quit {
		t.Fatal("/web must not quit the CLI")
	}
	want := "mote web: " + browserURL + "\n"
	if out.String() != want {
		t.Fatalf("/web output = %q, want %q", out.String(), want)
	}
	if strings.Contains(out.String(), "Bearer") || strings.Contains(out.String(), "tok") {
		t.Fatalf("/web output leaked Host bearer material: %q", out.String())
	}
	reqs := st.requestLog()
	if len(reqs) == 0 {
		t.Fatal("CLI /web did not call the Host")
	}
	last := reqs[len(reqs)-1]
	if last.Method != http.MethodGet || last.Path != "/api/v1/webui" {
		t.Fatalf("/web requested %s %s, want GET /api/v1/webui", last.Method, last.Path)
	}
	if last.Authorization != "Bearer tok" || last.Protocol != version.Current.String() {
		t.Fatalf("/web headers auth=%q protocol=%q", last.Authorization, last.Protocol)
	}
}

func TestWebCommandUnavailableIsLocalized(t *testing.T) {
	srv, _ := newFakeHost(t)
	defer srv.Close()
	const english = "WebUI is not running in this instance. Start mote with --client web or --client cli,web."
	if got := messageFor("en", "cmd.web.unavailable"); got != english {
		t.Fatalf("English unavailable message = %q, want %q", got, english)
	}
	for _, code := range LanguageCodes() {
		t.Run(code, func(t *testing.T) {
			r, out := newTestRepl(t, srv.URL)
			r.lang = code
			quit, err := r.command("/web")
			if err != nil {
				t.Fatalf("/web without WebUI returned error: %v", err)
			}
			if quit {
				t.Fatal("/web without WebUI must not quit")
			}
			want := messageFor(code, "cmd.web.unavailable") + "\n"
			if out.String() != want {
				t.Fatalf("unavailable output = %q, want %q", out.String(), want)
			}
			if strings.TrimSpace(out.String()) == "" {
				t.Fatal("empty unavailable message")
			}
			if strings.Contains(strings.ToLower(out.String()), "unknown command") {
				t.Fatalf("unavailable message looks like an unknown-command error: %q", out.String())
			}
			if strings.Contains(out.String(), "tok") || strings.Contains(out.String(), "Bearer") {
				t.Fatalf("unavailable output leaked Host bearer material: %q", out.String())
			}
		})
	}
}

func TestWebCommandHostErrorIsReturned(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/webui" {
			t.Errorf("request = %s %s, want GET /api/v1/webui", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get(wire.ProtocolHeader) != version.Current.String() {
			t.Errorf("request headers auth=%q protocol=%q", r.Header.Get("Authorization"), r.Header.Get(wire.ProtocolHeader))
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = failure.WriteJSON(w, failure.New(failure.Internal, "webui registry unavailable"))
	}))
	defer srv.Close()
	r, out := newTestRepl(t, srv.URL)
	r.lang = DefaultLanguage
	quit, err := r.command("/web")
	if quit {
		t.Fatal("/web error must not quit")
	}
	if err == nil || failure.CodeOf(err) != failure.Internal || !strings.Contains(err.Error(), "webui registry unavailable") {
		t.Fatalf("/web Host error = %v (code %s), want INTERNAL with registry message", err, failure.CodeOf(err))
	}
	if out.Len() != 0 {
		t.Fatalf("/web error wrote output: %q", out.String())
	}
}

func TestWebCommandTUIAndColonRouting(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	const browserURL = "http://127.0.0.1:43211/?key=tui-browser-key"
	st.mu.Lock()
	st.webuiURL = browserURL
	st.mu.Unlock()
	r, out := newTestRepl(t, srv.URL)
	r.lang = DefaultLanguage

	u := testUI(80, 24)
	u.setLanguage(DefaultLanguage)
	pressKey(u, keyEsc)
	eff := enterColon(t, u, "web")
	if eff.kind != effectCommand || eff.text != "/web" {
		t.Fatalf(":web effect = %+v, want effectCommand /web", eff)
	}
	if quit := u.runCommand(r, eff.text); quit {
		t.Fatal(":web must not quit")
	}
	if !logContains(u, "mote web: "+browserURL) {
		t.Fatalf("TUI transcript missing /web URL,\nblocks=%+v", u.log.blocks)
	}
	if out.Len() != 0 {
		t.Fatalf("TUI runCommand leaked captured /web output to the classic stream: %q", out.String())
	}

	// The slash entry is offered by completion with the localized summary.
	matches := slashMatchesFor(DefaultLanguage, "/w")
	if len(matches) != 1 || matches[0].name != "/web" || matches[0].summary != messageFor(DefaultLanguage, "slash.web") {
		t.Fatalf("slashMatches(\"/w\") = %+v, want the /web entry", matches)
	}
	u2 := testUI(80, 24)
	u2.setLanguage(DefaultLanguage)
	feedText(u2, "/we")
	if names := u2.suggestionMatches(); len(names) != 1 || names[0].name != "/web" {
		t.Fatalf("TUI suggestions for /we = %+v, want /web", names)
	}
}

func TestWebSlashHelpAndI18nCoverage(t *testing.T) {
	all := slashCommandsFor(DefaultLanguage)
	foundWeb := false
	for _, c := range all {
		if c.name == "/web" {
			foundWeb = true
			if c.summary != messageFor(DefaultLanguage, "slash.web") || strings.TrimSpace(c.summary) == "" {
				t.Errorf("English /web summary = %q", c.summary)
			}
		}
	}
	if !foundWeb {
		t.Fatal("English slash command list is missing /web")
	}
	if !strings.Contains(helpText, "/web") {
		t.Fatal("English /help text is missing /web")
	}
	if !strings.Contains(messageFor(DefaultLanguage, "help.note.commands2"), ":web") {
		t.Fatal("English ? command table is missing :web")
	}
	for _, code := range LanguageCodes() {
		t.Run(code, func(t *testing.T) {
			matches := slashMatchesFor(code, "/w")
			if len(matches) != 1 || matches[0].name != "/web" {
				t.Fatalf("slashMatchesFor(%s, /w) = %+v, want /web", code, matches)
			}
			if matches[0].summary == "" || matches[0].summary != messageFor(code, "slash.web") {
				t.Fatalf("%s /web summary = %q, want localized slash.web", code, matches[0].summary)
			}
			help := messageFor(code, "cmd.help")
			if !strings.Contains(help, "/web") {
				t.Errorf("%s /help is missing /web", code)
			}
			if !strings.Contains(help, messageFor(code, "slash.web")) {
				t.Errorf("%s /help missing the localized /web description", code)
			}
			note := messageFor(code, "help.note.commands2")
			if !strings.Contains(note, ":web") {
				t.Errorf("%s ? command table is missing :web: %q", code, note)
			}
			joined := ""
			for _, line := range buildHelpLinesLang(code, 200) {
				joined += line.plain + "\n"
			}
			if !strings.Contains(joined, ":web") {
				t.Errorf("%s rendered ? help is missing :web", code)
			}
			msg := messageFor(code, "cmd.web.unavailable")
			if strings.TrimSpace(msg) == "" || strings.Contains(msg, "%!") {
				t.Errorf("%s cmd.web.unavailable = %q", code, msg)
			}
			urlLine := messageFor(code, "cmd.web.url")
			if got := translate(code, "cmd.web.url", "http://127.0.0.1:1/?key=k"); got != "mote web: http://127.0.0.1:1/?key=k" {
				t.Errorf("%s cmd.web.url rendered %q (template %q)", code, got, urlLine)
			}
		})
	}
}

func TestWebCommandClassicAndANSIOutput(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	const browserURL = "http://127.0.0.1:43212/?key=classic-key"
	st.mu.Lock()
	st.webuiURL = browserURL
	st.mu.Unlock()
	for _, mode := range []string{"", CLIModeANSI} {
		t.Run("mode="+mode, func(t *testing.T) {
			var out bytes.Buffer
			err := Run(context.Background(), Options{
				HostURL: srv.URL, Token: "tok", In: strings.NewReader("/web\n"), Out: &out, Err: io.Discard, Lang: DefaultLanguage, Mode: mode,
			})
			if err != nil {
				t.Fatalf("Run(%q): %v", mode, err)
			}
			if got := out.String(); !strings.Contains(got, "mote web: "+browserURL+"\n") {
				t.Fatalf("mode %q output missing exact URL line:\n%s", mode, got)
			} else if strings.Contains(got, "unknown command") {
				t.Fatalf("mode %q treated /web as unknown:\n%s", mode, got)
			}
		})
	}
}
