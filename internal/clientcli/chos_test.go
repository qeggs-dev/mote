package clientcli

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/store"
)

func TestChosPickerDefaultSelectionAndMarkers(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 25)

	t.Run("current session selected and marked", func(t *testing.T) {
		r, _ := newTestRepl(t, srv.URL)
		r.lang = "en"
		r.current = "ses_12"
		u := testUI(80, 24)
		u.setLanguage("en")
		u.runCommand(r, "/chos")
		if u.sessionChooser == nil {
			t.Fatal("/chos did not open the picker on the TUI command path")
		}
		p := u.sessionChooser
		if p.selected != 11 || p.sessions[p.selected].ID != "ses_12" {
			t.Fatalf("default selection = %d (%+v), want index 11 ses_12", p.selected, p.sessions[p.selected])
		}
		plain := stripANSI(u.renderFrame())
		for _, want := range []string{
			translate("en", "picker.header", 25),
			translate("en", "picker.hint"),
			translate("en", "picker.range", 1, 18, 25),
			"❯ * ses_12 [12]  Title 12  upd-12",
			"Title 13",
		} {
			if !strings.Contains(plain, want) {
				t.Errorf("picker frame missing %q:\n%s", want, plain)
			}
		}
		assertFrameShape(t, u)

		// Moving the cursor leaves the * on the current session while the
		// highlighted row moves to the next session.
		pressKey(u, keyDown)
		if p.selected != 12 || p.sessions[p.selected].ID != "ses_13" {
			t.Fatalf("Down selection = %d (%+v), want index 12 ses_13", p.selected, p.sessions[p.selected])
		}
		plain = stripANSI(u.renderFrame())
		if !strings.Contains(plain, "* ses_12") || !strings.Contains(plain, "ses_13") || !strings.Contains(plain, "❯") {
			t.Fatalf("picker after Down lacks current mark, selection cursor or ses_13:\n%s", plain)
		}
	})

	t.Run("deep current session starts scrolled into view", func(t *testing.T) {
		r, _ := newTestRepl(t, srv.URL)
		r.lang = "en"
		r.current = "ses_22"
		u := testUI(80, 24)
		u.setLanguage("en")
		u.runCommand(r, "/chos")
		p := u.sessionChooser
		if p == nil {
			t.Fatal("/chos did not open")
		}
		if p.selected != 21 || p.sessions[p.selected].ID != "ses_22" {
			t.Fatalf("deep current selection = %d, want 21", p.selected)
		}
		if p.scroll != 4 {
			t.Fatalf("deep current scroll = %d, want 4", p.scroll)
		}
		plain := stripANSI(u.renderFrame())
		if !strings.Contains(plain, "❯ * ses_22 [22]") || !strings.Contains(plain, translate("en", "picker.range", 5, 22, 25)) {
			t.Fatalf("deep current row/range missing:\n%s", plain)
		}
		if strings.Contains(plain, "ses_01") {
			t.Fatalf("initial viewport did not auto-scroll to the selected session:\n%s", plain)
		}
	})

	t.Run("current absent from list picks first", func(t *testing.T) {
		r, _ := newTestRepl(t, srv.URL)
		r.lang = "en"
		r.current = "ses_missing"
		u := testUI(80, 24)
		u.setLanguage("en")
		u.runCommand(r, "/chos")
		p := u.sessionChooser
		if p == nil {
			t.Fatal("/chos did not open")
		}
		if p.selected != 0 || p.sessions[0].ID != "ses_01" {
			t.Fatalf("missing current selection = %d (%+v), want first ses_01", p.selected, p.sessions[0])
		}
		plain := stripANSI(u.renderFrame())
		if !strings.Contains(plain, "ses_01") || !strings.Contains(plain, "❯") {
			t.Fatalf("fallback picker frame missing ses_01 or cursor:\n%s", plain)
		}
	})
}

func TestChosPickerUpDownEnterSwitchesAndPreservesDraft(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 12)
	r, _ := newTestRepl(t, srv.URL)
	r.lang = "en"
	r.current = "ses_05"
	u := testUI(80, 24)
	u.setLanguage("en")

	feedText(u, "draft message")
	pressKey(u, keyEsc)
	if u.mode != modeNormal {
		t.Fatal("Esc did not enter NORMAL before opening :chos")
	}
	eff := enterColon(t, u, "chos")
	if eff.kind != effectCommand || eff.text != "/chos" {
		t.Fatalf(":chos effect = %+v, want effectCommand /chos", eff)
	}
	if quit := u.runCommand(r, eff.text); quit {
		t.Fatal(":chos unexpectedly quit")
	}
	if u.sessionChooser == nil {
		t.Fatal(":chos did not open the picker")
	}
	if u.buf.String() != "draft message" || u.mode != modeNormal {
		t.Fatalf("opening the picker disturbed the draft: buf=%q mode=%v", u.buf.String(), u.mode)
	}
	p := u.sessionChooser
	if p.selected != 4 || p.sessions[p.selected].ID != "ses_05" {
		t.Fatalf("initial selection = %d (%+v), want ses_05", p.selected, p.sessions[p.selected])
	}
	pressKey(u, keyDown)
	if p.sessions[p.selected].ID != "ses_06" {
		t.Fatalf("Down selected %q, want ses_06", p.sessions[p.selected].ID)
	}
	pressKey(u, keyUp)
	pressKey(u, keyUp)
	if p.sessions[p.selected].ID != "ses_04" {
		t.Fatalf("two Ups selected %q, want ses_04", p.sessions[p.selected].ID)
	}
	eff = pressKey(u, keyEnter)
	if eff.kind != effectCommand || eff.text != "/use ses_04" {
		t.Fatalf("Enter effect = %+v, want effectCommand /use ses_04", eff)
	}
	if u.sessionChooser != nil {
		t.Fatal("Enter did not close the picker")
	}
	if r.current != "ses_05" {
		t.Fatalf("Enter changed current before /use ran: %q", r.current)
	}
	if quit := u.runCommand(r, eff.text); quit {
		t.Fatal("/use unexpectedly quit")
	}
	if r.current != "ses_04" {
		t.Fatalf("after Enter + /use current = %q, want ses_04", r.current)
	}
	if u.buf.String() != "draft message" || u.mode != modeNormal {
		t.Fatalf("switching lost the draft: buf=%q mode=%v", u.buf.String(), u.mode)
	}
	if r.sessionPage != 1 {
		t.Fatalf("full-session-ID switch changed sessionPage to %d", r.sessionPage)
	}
	if !logContains(u, "current session: ses_04 (Title 04), 0 message(s)") {
		t.Fatal("/use confirmation missing from transcript after picker switch")
	}
}

func TestChosPickerCancelDoesNotSwitchAndKeepsDraft(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 6)
	r, _ := newTestRepl(t, srv.URL)
	r.lang = "en"
	r.current = "ses_03"
	u := testUI(80, 24)
	u.setLanguage("en")
	feedText(u, "keep draft")
	pressKey(u, keyEsc)
	eff := enterColon(t, u, "chos")
	if quit := u.runCommand(r, eff.text); quit {
		t.Fatal(":chos unexpectedly quit")
	}
	p := u.sessionChooser
	if p == nil {
		t.Fatal(":chos did not open")
	}
	pressKey(u, keyDown)
	pressKey(u, keyDown)
	if p.selected != 4 || p.sessions[p.selected].ID != "ses_05" {
		t.Fatalf("two Downs selected %d %q, want ses_05", p.selected, p.sessions[p.selected].ID)
	}
	// Other keys are ignored while the picker owns input; the draft is safe.
	feedText(u, "x")
	pressCtrl(u, 'a')
	if u.sessionChooser == nil || p.sessions[p.selected].ID != "ses_05" {
		t.Fatal("unrelated keys changed or closed the picker")
	}
	if u.buf.String() != "keep draft" || u.mode != modeNormal {
		t.Fatalf("picker keys edited the draft: buf=%q mode=%v", u.buf.String(), u.mode)
	}
	pressKey(u, keyEsc)
	if u.sessionChooser != nil || r.current != "ses_03" {
		t.Fatalf("Esc did not cancel: chooser=%v current=%q", u.sessionChooser != nil, r.current)
	}
	if u.buf.String() != "keep draft" || u.mode != modeNormal {
		t.Fatalf("Esc cancel lost the draft: buf=%q mode=%v", u.buf.String(), u.mode)
	}

	// Ctrl+C also cancels without switching or clearing the draft.
	u.runCommand(r, "/chos")
	if u.sessionChooser == nil {
		t.Fatal("second /chos did not open")
	}
	pressKey(u, keyDown)
	pressCtrl(u, 'c')
	if u.sessionChooser != nil || r.current != "ses_03" {
		t.Fatalf("Ctrl+C did not cancel: chooser=%v current=%q", u.sessionChooser != nil, r.current)
	}
	if u.buf.String() != "keep draft" || u.mode != modeNormal {
		t.Fatalf("Ctrl+C cancel lost the draft: buf=%q mode=%v", u.buf.String(), u.mode)
	}
}

func TestChosPickerScrollsWindow(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 25)
	r, _ := newTestRepl(t, srv.URL)
	r.lang = "en"
	r.current = "ses_01"
	u := testUI(80, 24)
	u.setLanguage("en")
	u.runCommand(r, "/chos")
	p := u.sessionChooser
	if p == nil {
		t.Fatal("/chos did not open")
	}
	visible := chosVisibleRows(u.layout().logRows)
	if visible != 18 {
		t.Fatalf("visible picker rows = %d, want 18", visible)
	}
	pageStep := u.chosPageStep()
	if pageStep != visible-1 {
		t.Fatalf("picker page step = %d, want %d", pageStep, visible-1)
	}
	pressKey(u, keyWheelDown)
	if p.selected != wheelScrollStep || p.scroll != 0 {
		t.Fatalf("wheel down selection=%d scroll=%d", p.selected, p.scroll)
	}
	pressKey(u, keyWheelUp)
	if p.selected != 0 || p.scroll != 0 {
		t.Fatalf("wheel up selection=%d scroll=%d", p.selected, p.scroll)
	}
	pressKey(u, keyWheelUp)
	if p.selected != 0 {
		t.Fatalf("wheel up at top moved selection to %d", p.selected)
	}
	for i := 0; i < 18; i++ {
		pressKey(u, keyDown)
	}
	if p.selected != 18 || p.scroll != 1 {
		t.Fatalf("18 Downs: selected=%d scroll=%d, want 18/1", p.selected, p.scroll)
	}
	plain := stripANSI(u.renderFrame())
	if !strings.Contains(plain, "ses_19") || !strings.Contains(plain, translate("en", "picker.range", 2, 19, 25)) {
		t.Fatalf("auto-scrolled window missing ses_19 or range:\n%s", plain)
	}
	if strings.Contains(plain, "ses_01") {
		t.Fatalf("window did not drop the first session after scrolling:\n%s", plain)
	}
	assertFrameShape(t, u)

	pressKey(u, keyPageDown)
	if p.selected != 24 || p.scroll != 7 {
		t.Fatalf("PageDown: selected=%d scroll=%d, want 24/7", p.selected, p.scroll)
	}
	plain = stripANSI(u.renderFrame())
	if !strings.Contains(plain, "ses_25") || !strings.Contains(plain, translate("en", "picker.range", 8, 25, 25)) {
		t.Fatalf("last picker page missing ses_25 or range:\n%s", plain)
	}
	pressKey(u, keyPageUp)
	if p.selected != 24-pageStep || p.scroll > p.selected || p.selected >= p.scroll+visible {
		t.Fatalf("PageUp: selected=%d scroll=%d visible=%d, want selected %d kept in view", p.selected, p.scroll, visible, 24-pageStep)
	}
	pressKey(u, keyPageUp)
	if p.selected != 0 || p.scroll != 0 {
		t.Fatalf("second PageUp: selected=%d scroll=%d, want 0/0", p.selected, p.scroll)
	}
	pressKey(u, keyUp)
	if p.selected != 0 {
		t.Fatalf("Up at first row moved selection to %d", p.selected)
	}
	// Six wheel notches move 18 rows and drag the window along.
	for i := 0; i < 6; i++ {
		pressKey(u, keyWheelDown)
	}
	if p.selected != 18 || p.scroll != 1 {
		t.Fatalf("wheel scrolling: selected=%d scroll=%d, want 18/1", p.selected, p.scroll)
	}
}

func TestChosPickerRefreshesAndHandlesStaleResults(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 25)
	r, _ := newTestRepl(t, srv.URL)
	r.lang = "en"
	r.current = "ses_05"
	u := testUI(80, 24)
	u.setLanguage("en")
	u.runCommand(r, "/chos")
	p := u.sessionChooser
	if p == nil {
		t.Fatal("/chos did not open")
	}
	pressKey(u, keyDown)
	pressKey(u, keyDown)
	if p.sessions[p.selected].ID != "ses_07" {
		t.Fatalf("selection before refresh = %q, want ses_07", p.sessions[p.selected].ID)
	}
	refreshed := []store.Session{{ID: "ses_new", Title: "Newest", UpdatedAt: "upd-new"}}
	for _, s := range p.sessions {
		if s.ID == "ses_01" {
			continue
		}
		if s.ID == "ses_07" {
			s.Title = "Renamed 07"
		}
		refreshed = append(refreshed, s)
	}
	if !u.applyChosPollResult(chosPollResult{picker: p, sessions: refreshed}) {
		t.Fatal("refresh result was not applied to the open picker")
	}
	if u.sessionChooser != p {
		t.Fatal("refresh replaced the picker pointer")
	}
	if p.sessions[p.selected].ID != "ses_07" || p.selected != 6 {
		t.Fatalf("refresh did not preserve selected session by ID: selected=%d id=%q", p.selected, p.sessions[p.selected].ID)
	}
	if p.sessions[p.selected].Title != "Renamed 07" {
		t.Fatalf("refresh did not update the selected title: %q", p.sessions[p.selected].Title)
	}
	if r.current != "ses_05" {
		t.Fatalf("refresh changed current session to %q", r.current)
	}
	plain := stripANSI(u.renderFrame())
	if !strings.Contains(plain, "Renamed 07") || !strings.Contains(plain, "ses_new") {
		t.Fatalf("refreshed picker frame missing new title/session:\n%s", plain)
	}

	// If the highlighted session vanished, the current session is preferred.
	withoutSelected := make([]store.Session, 0, len(refreshed))
	for _, s := range refreshed {
		if s.ID != "ses_07" {
			withoutSelected = append(withoutSelected, s)
		}
	}
	if !u.applyChosPollResult(chosPollResult{picker: p, sessions: withoutSelected}) {
		t.Fatal("refresh after selected removal was not applied")
	}
	if p.sessions[p.selected].ID != "ses_05" {
		t.Fatalf("removed selection did not fall back to current ses_05: %q", p.sessions[p.selected].ID)
	}

	// A late poll reply for a closed picker is ignored.
	stale := p
	pressKey(u, keyEsc)
	beforeBlocks := len(u.log.blocks)
	if u.applyChosPollResult(chosPollResult{picker: stale, sessions: refreshed}) {
		t.Fatal("stale poll result was reported as applied after Esc")
	}
	if u.sessionChooser != nil || len(u.log.blocks) != beforeBlocks {
		t.Fatal("stale poll result changed the closed picker or transcript")
	}

	// An empty refresh closes the picker with the localized empty message.
	u.runCommand(r, "/chos")
	p = u.sessionChooser
	if p == nil {
		t.Fatal("reopen for empty refresh failed")
	}
	if !u.applyChosPollResult(chosPollResult{picker: p}) {
		t.Fatal("empty refresh result was not applied")
	}
	if u.sessionChooser != nil || !logContains(u, messageFor("en", "cmd.chos.empty")) {
		t.Fatal("empty refresh did not close with the localized empty message")
	}

	// A failed refresh closes the picker with a friendly localized error.
	u.runCommand(r, "/chos")
	p = u.sessionChooser
	if p == nil {
		t.Fatal("reopen for error refresh failed")
	}
	if !u.applyChosPollResult(chosPollResult{picker: p, err: errors.New("list exploded")}) {
		t.Fatal("error refresh result was not applied")
	}
	if u.sessionChooser != nil || !logContains(u, "error: could not load sessions: list exploded") {
		t.Fatal("error refresh did not close with the localized friendly error")
	}
}

func TestChosPollFetchesHostList(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 25)
	r, _ := newTestRepl(t, srv.URL)
	r.lang = "en"
	r.current = "ses_05"
	u := testUI(80, 24)
	u.setLanguage("en")
	u.runCommand(r, "/chos")
	p := u.sessionChooser
	if p == nil {
		t.Fatal("/chos did not open")
	}
	st.mu.Lock()
	st.sessions = append([]store.Session{{ID: "ses_poll", Title: "Polled session", UpdatedAt: "upd-poll"}}, st.sessions...)
	st.mu.Unlock()
	ch := make(chan chosPollResult, 1)
	startChosPoll(context.Background(), r, p, ch)
	select {
	case res := <-ch:
		if res.picker != p || res.err != nil {
			t.Fatalf("poll result = picker %p err %v, want picker %p err nil", res.picker, res.err, p)
		}
		if !u.applyChosPollResult(res) {
			t.Fatal("poll result was not applied")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("poll request did not return")
	}
	if p.sessions[p.selected].ID != "ses_05" {
		t.Fatalf("poll changed the selected ID to %q", p.sessions[p.selected].ID)
	}
	if !logContains(u, "Polled session") && !strings.Contains(stripANSI(u.renderFrame()), "Polled session") {
		t.Fatal("polled session was not rendered in the picker")
	}
}

func TestChosEmptyAndFetchError(t *testing.T) {
	t.Run("empty list", func(t *testing.T) {
		srv, _ := newFakeHost(t)
		defer srv.Close()
		r, _ := newTestRepl(t, srv.URL)
		r.lang = "en"
		u := testUI(80, 24)
		u.setLanguage("en")
		u.runCommand(r, "/chos")
		if u.sessionChooser != nil {
			t.Fatal("empty session list opened a picker")
		}
		if !logContains(u, messageFor("en", "cmd.chos.empty")) {
			t.Fatal("empty session list did not append the localized friendly message")
		}
		if r.current != "" {
			t.Fatalf("empty /chos changed current to %q", r.current)
		}
	})

	t.Run("list fetch failure", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("{\"error\":{\"code\":\"INTERNAL\",\"message\":\"list exploded\"}}\n"))
		}))
		defer srv.Close()
		r, _ := newTestRepl(t, srv.URL)
		r.lang = "en"
		u := testUI(80, 24)
		u.setLanguage("en")
		u.runCommand(r, "/chos")
		if u.sessionChooser != nil {
			t.Fatal("failed session fetch opened a picker")
		}
		if !logContains(u, "error: could not load sessions: ") || !logContains(u, "list exploded") {
			t.Fatalf("fetch failure did not append the localized friendly error: %+v", u.log.blocks)
		}
	})
}

func TestChosClassicHintAndLocaleCoverage(t *testing.T) {
	// The line-mode text command must return immediately with a hint instead
	// of waiting for arrow keys.
	var out bytes.Buffer
	r := &repl{lang: "en", out: &out}
	quit, err := r.command("/chos")
	if quit || err != nil {
		t.Fatalf("classic /chos = quit %v err %v, want immediate hint", quit, err)
	}
	if got, want := out.String(), messageFor("en", "cmd.chos.classic")+"\n"; got != want {
		t.Fatalf("classic /chos output = %q, want %q", got, want)
	}
	if strings.ContainsRune(out.String(), '\x1b') {
		t.Fatal("classic /chos hint contains ESC")
	}

	keys := []string{
		"slash.chos", "cmd.chos.classic", "cmd.chos.empty", "cmd.chos.error",
		"picker.header", "picker.range", "picker.hint", "help.note.chos",
	}
	for _, code := range LanguageCodes() {
		for _, key := range keys {
			msg := messageFor(code, key)
			if msg == key || strings.TrimSpace(msg) == "" {
				t.Errorf("%s: missing localized key %q", code, key)
			}
			if strings.Contains(msg, "%!") {
				t.Errorf("%s.%s contains a malformed format verb: %q", code, key, msg)
			}
		}
		if help := messageFor(code, "cmd.help"); !strings.Contains(help, "/chos") {
			t.Errorf("%s: cmd.help does not mention /chos", code)
		}
		if summary := messageFor(code, "slash.chos"); !strings.Contains(summary, "/chos") {
			t.Errorf("%s: slash.chos summary does not mention /chos: %q", code, summary)
		}
		note := messageFor(code, "help.note.chos")
		foundNote := false
		for _, e := range helpCatalogFor(code) {
			if e.kind == helpRowNote && e.left == note {
				foundNote = true
			}
		}
		if !foundNote {
			t.Errorf("%s: ? help catalog lacks the /chos note", code)
		}
		foundCmd := false
		for _, c := range slashCommandsFor(code) {
			if c.name == "/chos" && c.summary == messageFor(code, "slash.chos") {
				foundCmd = true
			}
		}
		if !foundCmd {
			t.Errorf("%s: slash command list lacks localized /chos", code)
		}

		u := newVimUI(160, 30, &logView{})
		u.setLanguage(code)
		u.startChos([]store.Session{
			{ID: "ses_a", Title: "Alpha", UpdatedAt: "then"},
			{ID: "ses_b", Title: "Beta", UpdatedAt: "then"},
		}, "ses_a")
		plain := stripANSI(u.renderFrame())
		for _, want := range []string{
			translate(code, "picker.header", 2),
			translate(code, "picker.hint"),
			translate(code, "picker.range", 1, 2, 2),
			"Alpha", "Beta", "ses_a", "ses_b",
		} {
			if !strings.Contains(plain, want) {
				t.Errorf("%s: picker frame missing %q:\n%s", code, want, plain)
			}
		}
		assertFrameShape(t, u)
	}
}
