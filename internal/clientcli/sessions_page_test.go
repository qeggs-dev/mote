package clientcli

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
)

// seedSessions fills the fake Host session list with n deterministic sessions
// in the exact order the fake ListSessions endpoint returns them.
func seedSessions(st *fakeState, n int) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sessions = nil
	for i := 1; i <= n; i++ {
		st.sessions = append(st.sessions, store.Session{
			ID:        fmt.Sprintf("ses_%02d", i),
			Title:     fmt.Sprintf("Title %02d", i),
			UpdatedAt: fmt.Sprintf("upd-%02d", i),
		})
	}
}

func TestSessionPagingHelpers(t *testing.T) {
	if sessionPageSize != 10 {
		t.Fatalf("sessionPageSize = %d, want 10", sessionPageSize)
	}
	for _, tc := range []struct{ n, want int }{{-1, 1}, {0, 1}, {1, 1}, {10, 1}, {11, 2}, {20, 2}, {21, 3}, {25, 3}} {
		if got := sessionPages(tc.n); got != tc.want {
			t.Errorf("sessionPages(%d) = %d, want %d", tc.n, got, tc.want)
		}
	}
	for _, tc := range []struct {
		in   string
		want int
		ok   bool
	}{
		{"1", 1, true}, {"11", 11, true}, {"#2", 2, true}, {"007", 7, true}, {"0", 0, true},
		{"", 0, false}, {"#", 0, false}, {"abc", 0, false}, {"1a", 0, false}, {"#-1", 0, false},
		{" 2", 0, false}, {"ses_01", 0, false}, {"99999999999999999999999999999999", int(^uint(0) >> 1), true},
	} {
		got, ok := parseSessionIndex(tc.in)
		if ok != tc.ok || (tc.ok && got != tc.want) {
			t.Errorf("parseSessionIndex(%q) = %d, %v; want %d, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
	all := make([]store.Session, 25)
	for i := range all {
		all[i] = store.Session{ID: fmt.Sprintf("ses_%02d", i+1)}
	}
	page, out, count := sessionPageSlice(all, 0)
	if len(page) != 10 || out != 1 || count != 3 || page[0].ID != "ses_01" || page[9].ID != "ses_10" {
		t.Fatalf("page 0 slice = %d items, page %d/%d, first %q", len(page), out, count, page[0].ID)
	}
	page, out, count = sessionPageSlice(all, 3)
	if len(page) != 5 || out != 3 || count != 3 || page[0].ID != "ses_21" || page[4].ID != "ses_25" {
		t.Fatalf("page 3 slice = %d items, page %d/%d, first %q", len(page), out, count, page[0].ID)
	}
	page, out, _ = sessionPageSlice(all, 99)
	if out != 3 || len(page) != 5 {
		t.Fatalf("oversized page should clamp to last page, got %d with %d items", out, len(page))
	}
	page, out, count = sessionPageSlice(nil, 5)
	if len(page) != 0 || out != 1 || count != 1 {
		t.Fatalf("empty list page = %d, %d/%d", len(page), out, count)
	}
}

func TestSessionsPageDefaultFirstPage(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 25)
	r, out := newTestRepl(t, srv.URL)
	r.lang = "en"
	r.current = "ses_03"
	if err := r.sessions(""); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"  ses_01 [1]  Title 01  upd-01",
		"* ses_03 [3]  Title 03  upd-03",
		"  ses_10 [10]  Title 10  upd-10",
		"page 1/3 · 25 session(s) · /sessions <page> | next | prev turns pages · /use <index> selects from this page",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("page 1 output missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "ses_11") {
		t.Errorf("page 1 leaked a page 2 session:\n%s", got)
	}
	if n := strings.Count(got, "ses_"); n != 10 {
		t.Errorf("page 1 session lines = %d, want 10:\n%s", n, got)
	}
	if r.sessionPage != 1 {
		t.Errorf("sessionPage = %d, want 1", r.sessionPage)
	}
}

func TestSessionsPageSecondAndCurrentMarker(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 25)
	r, out := newTestRepl(t, srv.URL)
	r.lang = "en"
	if err := r.sessions("2"); err != nil {
		t.Fatal(err)
	}
	if r.sessionPage != 2 {
		t.Fatalf("sessionPage = %d, want 2", r.sessionPage)
	}
	got := out.String()
	for _, want := range []string{
		"  ses_11 [1]  Title 11  upd-11",
		"  ses_20 [10]  Title 20  upd-20",
		"page 2/3 · 25 session(s)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("page 2 output missing %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"ses_10 ", "ses_21", "[11]"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("page 2 output leaked %q:\n%s", unwanted, got)
		}
	}
	if n := strings.Count(got, "ses_"); n != 10 {
		t.Errorf("page 2 session lines = %d, want 10", n)
	}

	// Redisplaying with no argument keeps page 2 and marks the current session
	// at its page-relative number.
	out.Reset()
	r.current = "ses_13"
	if err := r.sessions(""); err != nil {
		t.Fatal(err)
	}
	got = out.String()
	if !strings.Contains(got, "* ses_13 [3]  Title 13  upd-13") {
		t.Errorf("current marker missing on redisplay:\n%s", got)
	}
	if !strings.Contains(got, "  ses_11 [1]  Title 11  upd-11") || !strings.Contains(got, "page 2/3") {
		t.Errorf("redisplay did not keep page 2:\n%s", got)
	}
	if r.sessionPage != 2 {
		t.Errorf("sessionPage after redisplay = %d, want 2", r.sessionPage)
	}
}

func TestSessionsPageLastPartialAndExactBoundaries(t *testing.T) {
	t.Run("last partial page", func(t *testing.T) {
		srv, st := newFakeHost(t)
		defer srv.Close()
		seedSessions(st, 25)
		r, out := newTestRepl(t, srv.URL)
		r.lang = "en"
		if err := r.sessions("3"); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		for _, want := range []string{"  ses_21 [1]  Title 21  upd-21", "  ses_25 [5]  Title 25  upd-25", "page 3/3 · 25 session(s)"} {
			if !strings.Contains(got, want) {
				t.Errorf("last page missing %q:\n%s", want, got)
			}
		}
		if strings.Contains(got, "ses_20") || strings.Contains(got, "[6]") {
			t.Errorf("last page leaked extra items:\n%s", got)
		}
		if n := strings.Count(got, "ses_"); n != 5 {
			t.Errorf("last page session lines = %d, want 5", n)
		}
	})
	t.Run("exact ten per page", func(t *testing.T) {
		srv, st := newFakeHost(t)
		defer srv.Close()
		seedSessions(st, 20)
		r, out := newTestRepl(t, srv.URL)
		r.lang = "en"
		if err := r.sessions("2"); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		for _, want := range []string{"  ses_11 [1]  Title 11  upd-11", "  ses_20 [10]  Title 20  upd-20", "page 2/2 · 20 session(s)"} {
			if !strings.Contains(got, want) {
				t.Errorf("exact-boundary page missing %q:\n%s", want, got)
			}
		}
		if n := strings.Count(got, "ses_"); n != 10 {
			t.Errorf("session lines = %d, want 10", n)
		}
	})
	t.Run("single session", func(t *testing.T) {
		srv, st := newFakeHost(t)
		defer srv.Close()
		seedSessions(st, 1)
		r, out := newTestRepl(t, srv.URL)
		r.lang = "en"
		if err := r.sessions(""); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		for _, want := range []string{"  ses_01 [1]  Title 01  upd-01", "page 1/1 · 1 session(s)"} {
			if !strings.Contains(got, want) {
				t.Errorf("single-session page missing %q:\n%s", want, got)
			}
		}
	})
}

func TestSessionsPageEmpty(t *testing.T) {
	srv, _ := newFakeHost(t)
	defer srv.Close()
	for _, lang := range []string{"en", "zh-CN"} {
		r, out := newTestRepl(t, srv.URL)
		r.lang = lang
		r.sessionPage = 3
		if err := r.sessions(""); err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		want := map[string]string{"en": "no sessions", "zh-CN": "还没有会话"}[lang]
		if got := strings.TrimSpace(out.String()); got != want {
			t.Errorf("%s: empty output = %q, want %q", lang, got, want)
		}
		if r.sessionPage != 1 {
			t.Errorf("%s: empty list should clamp page to 1, got %d", lang, r.sessionPage)
		}
	}
}

func TestSessionsPageInvalidAndOutOfRangeKeepPage(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 25)
	r, out := newTestRepl(t, srv.URL)
	r.lang = "en"
	if err := r.sessions("2"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ arg, want string }{
		{"abc", `invalid page "abc": use a page number or next/prev`},
		{"0", `invalid page "0": use a page number or next/prev`},
		{"-1", `invalid page "-1": use a page number or next/prev`},
		{"1.5", `invalid page "1.5": use a page number or next/prev`},
		{"4", "page 4 is out of range: this list has 3 page(s)"},
	} {
		out.Reset()
		err := r.sessions(tc.arg)
		if err == nil || failure.CodeOf(err) != failure.Usage {
			t.Errorf("sessions(%q) error = %v, want usage error", tc.arg, err)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("sessions(%q) error = %q, want it to contain %q", tc.arg, err.Error(), tc.want)
		}
		if r.sessionPage != 2 {
			t.Errorf("sessions(%q) changed page to %d, want it to stay 2", tc.arg, r.sessionPage)
		}
		if out.Len() != 0 {
			t.Errorf("sessions(%q) wrote output on error: %q", tc.arg, out.String())
		}
	}

	// next / prev move one page and fail at the ends without moving.
	if err := r.sessions("next"); err != nil || r.sessionPage != 3 {
		t.Fatalf("next from page 2 = page %d, err %v", r.sessionPage, err)
	}
	if err := r.sessions("next"); err == nil || !strings.Contains(err.Error(), "page 4 is out of range") || r.sessionPage != 3 {
		t.Fatalf("next at last page = page %d, err %v", r.sessionPage, err)
	}
	if err := r.sessions("prev"); err != nil || r.sessionPage != 2 {
		t.Fatalf("prev from page 3 = page %d, err %v", r.sessionPage, err)
	}
	if err := r.sessions("PREV"); err != nil || r.sessionPage != 1 {
		t.Fatalf("uppercase PREV from page 2 = page %d, err %v", r.sessionPage, err)
	}
	if err := r.sessions("prev"); err == nil || !strings.Contains(err.Error(), "page 0 is out of range") || r.sessionPage != 1 {
		t.Fatalf("prev at first page = page %d, err %v", r.sessionPage, err)
	}
	// Arguments are trimmed and case-insensitive; explicit N moves the page.
	if err := r.sessions("  Next  "); err != nil || r.sessionPage != 2 {
		t.Fatalf("trimmed Next = page %d, err %v", r.sessionPage, err)
	}
	if err := r.sessions(" previous "); err != nil || r.sessionPage != 1 {
		t.Fatalf("trimmed previous = page %d, err %v", r.sessionPage, err)
	}
}

func TestSessionsPageClampsWhenListShrinks(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 25)
	r, out := newTestRepl(t, srv.URL)
	r.lang = "en"
	if err := r.sessions("3"); err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	st.sessions = append([]store.Session(nil), st.sessions[:15]...)
	st.mu.Unlock()
	out.Reset()
	if err := r.sessions(""); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if r.sessionPage != 2 {
		t.Errorf("shrunk list page = %d, want clamped 2", r.sessionPage)
	}
	for _, want := range []string{"  ses_11 [1]  Title 11  upd-11", "  ses_15 [5]  Title 15  upd-15", "page 2/2 · 15 session(s)"} {
		if !strings.Contains(got, want) {
			t.Errorf("clamped page missing %q:\n%s", want, got)
		}
	}
}

func TestUseSessionSelectsByCurrentPageIndex(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 25)
	r, out := newTestRepl(t, srv.URL)
	r.lang = "en"

	if err := r.useSession("1"); err != nil {
		t.Fatal(err)
	}
	if r.current != "ses_01" {
		t.Fatalf("use 1 on page 1 = %q, want ses_01", r.current)
	}
	for _, want := range []string{"current session: ses_01 (Title 01), 0 message(s)"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("use 1 output missing %q:\n%s", want, out.String())
		}
	}
	// 11 is out of range for a 10-item page and must not switch.
	out.Reset()
	err := r.useSession("11")
	if err == nil || failure.CodeOf(err) != failure.Usage || !strings.Contains(err.Error(), "session index 11 is out of range: page 1 has 10 session(s)") {
		t.Fatalf("use 11 on page 1 error = %v", err)
	}
	if r.current != "ses_01" || out.Len() != 0 {
		t.Fatalf("out-of-range index changed state: current=%q out=%q", r.current, out.String())
	}

	// Switch to page 2: indices are now relative to that page, so 1 selects
	// ses_11 (the first item on page 2).
	if err := r.sessions("2"); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := r.useSession("1"); err != nil {
		t.Fatal(err)
	}
	if r.current != "ses_11" {
		t.Fatalf("use 1 on page 2 = %q, want ses_11", r.current)
	}
	if !strings.Contains(out.String(), "current session: ses_11 (Title 11), 0 message(s)") {
		t.Errorf("use 1 page 2 output = %q", out.String())
	}
	if r.sessionPage != 2 {
		t.Errorf("use index changed page to %d, want 2", r.sessionPage)
	}
	if err := r.useSession("#2"); err != nil || r.current != "ses_12" {
		t.Fatalf("use #2 on page 2 = %q, err %v", r.current, err)
	}
	if err := r.useSession("  #3  "); err != nil || r.current != "ses_13" {
		t.Fatalf("use trimmed #3 on page 2 = %q, err %v", r.current, err)
	}
	if err := r.useSession("10"); err != nil || r.current != "ses_20" {
		t.Fatalf("use 10 on page 2 = %q, err %v", r.current, err)
	}
	err = r.useSession("11")
	if err == nil || !strings.Contains(err.Error(), "session index 11 is out of range: page 2 has 10 session(s)") {
		t.Fatalf("use 11 on page 2 error = %v", err)
	}
	if r.current != "ses_20" {
		t.Errorf("failed use 11 changed current to %q", r.current)
	}
	// The third page has only 5 entries: index 5 works, 6 does not.
	if err := r.sessions("3"); err != nil {
		t.Fatal(err)
	}
	if err := r.useSession("#5"); err != nil || r.current != "ses_25" {
		t.Fatalf("use #5 on last page = %q, err %v", r.current, err)
	}
	err = r.useSession("6")
	if err == nil || !strings.Contains(err.Error(), "session index 6 is out of range: page 3 has 5 session(s)") {
		t.Fatalf("use 6 on last page error = %v", err)
	}
	if r.current != "ses_25" {
		t.Errorf("failed use 6 changed current to %q", r.current)
	}
}

func TestUseSessionFullIDAndTrimStillWork(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 25)
	r, out := newTestRepl(t, srv.URL)
	r.lang = "en"
	if err := r.sessions("2"); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := r.useSession("  ses_25  "); err != nil {
		t.Fatal(err)
	}
	if r.current != "ses_25" {
		t.Fatalf("full session ID selection = %q, want ses_25", r.current)
	}
	if !strings.Contains(out.String(), "current session: ses_25 (Title 25), 0 message(s)") {
		t.Errorf("full ID output = %q", out.String())
	}
	if r.sessionPage != 2 {
		t.Errorf("full ID selection changed page to %d, want 2", r.sessionPage)
	}
	if err := r.useSession("ses_05"); err != nil || r.current != "ses_05" {
		t.Fatalf("second full ID selection = %q, err %v", r.current, err)
	}
	// A hash-prefixed non-number is not an index; it is treated as an ID and
	// the Host reports not found without changing the current session.
	err := r.useSession("#not-a-number")
	if err == nil {
		t.Fatal("use #not-a-number unexpectedly succeeded")
	}
	if r.current != "ses_05" {
		t.Errorf("failed ID selection changed current to %q", r.current)
	}
}

func TestUseSessionEmptyAndOverflowErrors(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 25)
	r, out := newTestRepl(t, srv.URL)
	r.lang = "en"
	r.current = "ses_07"
	for _, tc := range []struct{ arg, want string }{
		{"   ", "usage: /use SESSION-ID | INDEX on the current page (e.g. /use 2 or /use #2)"},
		{"99999999999999999999999999999999", "session index "},
		{"0", "session index 0 is out of range: page 1 has 10 session(s)"},
	} {
		err := r.useSession(tc.arg)
		if err == nil || failure.CodeOf(err) != failure.Usage || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("useSession(%q) error = %v, want usage containing %q", tc.arg, err, tc.want)
		}
		if r.current != "ses_07" {
			t.Errorf("useSession(%q) changed current to %q", tc.arg, r.current)
		}
	}
	if out.Len() != 0 {
		t.Errorf("failed useSession calls wrote output: %q", out.String())
	}
}

func TestSessionsNewSessionKeepsCurrentPageConsistent(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 20)
	r, out := newTestRepl(t, srv.URL)
	r.lang = "en"
	if err := r.sessions("2"); err != nil {
		t.Fatal(err)
	}
	if err := r.newSession("Fresh"); err != nil {
		t.Fatal(err)
	}
	// The fake Host prepends the new session, shifting the list by one item.
	out.Reset()
	if err := r.sessions(""); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if r.sessionPage != 2 {
		t.Errorf("new session reset the page to %d, want it kept at 2", r.sessionPage)
	}
	for _, want := range []string{
		"  ses_10 [1]  Title 10  upd-10",
		"  ses_19 [10]  Title 19  upd-19",
		"page 2/3 · 21 session(s)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("page 2 after /new missing %q:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "ses_"); n != 10 {
		t.Errorf("page 2 after /new session lines = %d, want 10", n)
	}
	// The page-relative index follows the fresh list as well.
	out.Reset()
	if err := r.useSession("1"); err != nil {
		t.Fatal(err)
	}
	if r.current != "ses_10" {
		t.Fatalf("use 1 on refreshed page 2 = %q, want ses_10", r.current)
	}
	if r.sessionPage != 2 {
		t.Errorf("page after indexed use = %d, want 2", r.sessionPage)
	}
}

func TestSessionsPagingClassicLineMode(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 12)
	var out, errOut bytes.Buffer
	input := "/sessions\n/sessions 2\n/sessions\n/use 2\n/sessions 1\n/sessions nope\n/use 10\n/use #11\n/sessions\n/use ses_03\n/quit\n"
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", Lang: "en", In: strings.NewReader(input), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"  ses_01 [1]  Title 01  upd-01",
		"page 1/2 · 12 session(s)",
		"  ses_11 [1]  Title 11  upd-11",
		"  ses_12 [2]  Title 12  upd-12",
		"page 2/2 · 12 session(s)",
		"current session: ses_12 (Title 12), 0 message(s)",
		"current session: ses_10 (Title 10), 0 message(s)",
		"* ses_10 [10]  Title 10  upd-10",
		"current session: ses_03 (Title 03), 0 message(s)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("classic output missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "current session: ses_02") {
		t.Errorf("page 2 /use 2 selected a page 1 item:\n%s", got)
	}
	se := errOut.String()
	for _, want := range []string{
		`invalid page "nope": use a page number or next/prev`,
		"session index 11 is out of range: page 1 has 10 session(s)",
	} {
		if !strings.Contains(se, want) {
			t.Errorf("classic stderr missing %q:\n%s", want, se)
		}
	}
	if strings.Contains(out.String()+se, "\x1b") {
		t.Errorf("classic paging output emitted ESC: out=%q err=%q", out.String(), se)
	}
}

func TestSessionsAndUseIndexInTUI(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 12)
	r, _ := newTestRepl(t, srv.URL)
	r.lang = "en"
	u := testUI(100, 30)
	u.setLanguage("en")
	pressKey(u, keyEsc) // enter NORMAL so : commands can be typed
	run := func(cmd string) {
		t.Helper()
		eff := enterColon(t, u, cmd)
		if eff.kind != effectCommand {
			t.Fatalf(":%s effect = %+v, want effectCommand", cmd, eff)
		}
		if quit := u.runCommand(r, eff.text); quit {
			t.Fatalf(":%s unexpectedly quit", cmd)
		}
	}

	run("sessions 2")
	if r.sessionPage != 2 {
		t.Fatalf(":sessions 2 page = %d, want 2", r.sessionPage)
	}
	for _, want := range []string{"  ses_11 [1]  Title 11  upd-11", "  ses_12 [2]  Title 12  upd-12", "page 2/2 · 12 session(s)"} {
		if !logContains(u, want) {
			t.Errorf("TUI :sessions 2 transcript missing %q", want)
		}
	}
	run("use 1")
	if r.current != "ses_11" {
		t.Fatalf("TUI :use 1 on page 2 = %q, want ses_11", r.current)
	}
	if !logContains(u, "current session: ses_11 (Title 11), 0 message(s)") {
		t.Error("TUI :use 1 success line missing")
	}
	run("use #2")
	if r.current != "ses_12" {
		t.Fatalf("TUI :use #2 = %q, want ses_12", r.current)
	}
	run("use 12") // page 2 has only two entries: must fail and stay on ses_12
	if r.current != "ses_12" {
		t.Fatalf("TUI failed :use 12 changed current to %q", r.current)
	}
	if !logContains(u, "session index 12 is out of range: page 2 has 2 session(s)") {
		t.Error("TUI out-of-range error line missing from transcript")
	}
	run("sessions")
	if !logContains(u, "* ses_12 [2]  Title 12  upd-12") {
		t.Error("TUI :sessions redisplay did not mark the current page-2 item")
	}
	if !logContains(u, "* ses_12") || r.sessionPage != 2 {
		t.Errorf("TUI current/page mismatch: page=%d", r.sessionPage)
	}

	// A fresh :use 1 before any :sessions still indexes page 1.
	r2, _ := newTestRepl(t, srv.URL)
	r2.lang = "en"
	u2 := testUI(100, 30)
	u2.setLanguage("en")
	pressKey(u2, keyEsc)
	eff := enterColon(t, u2, "use 1")
	if eff.kind != effectCommand || eff.text != "/use 1" {
		t.Fatalf(":use 1 effect = %+v", eff)
	}
	u2.runCommand(r2, eff.text)
	if r2.current != "ses_01" {
		t.Fatalf("fresh TUI :use 1 = %q, want ses_01", r2.current)
	}
}

func TestSessionPagingCatalogAllLocales(t *testing.T) {
	newKeys := []string{
		"cmd.sessions.item", "cmd.sessions.footer", "cmd.sessions.invalidPage",
		"cmd.sessions.pageOutOfRange", "cmd.use.indexOutOfRange", "help.note.paging",
	}
	for _, code := range LanguageCodes() {
		for _, key := range newKeys {
			msg := messageFor(code, key)
			if msg == key || strings.TrimSpace(msg) == "" {
				t.Errorf("%s: missing localized key %q", code, key)
			}
		}
		help := messageFor(code, "cmd.help")
		for _, want := range []string{
			"/sessions [page|next|prev]", "/use SESSION-ID|INDEX",
			":sessions [page]", ":use SESSION-ID|N",
		} {
			if !strings.Contains(help, want) {
				t.Errorf("%s: cmd.help missing %q", code, want)
			}
		}
		if !strings.Contains(messageFor(code, "slash.sessions"), "/sessions") {
			t.Errorf("%s: /sessions slash summary not updated", code)
		}
		if !strings.Contains(messageFor(code, "slash.use"), "/use") {
			t.Errorf("%s: /use slash summary not updated", code)
		}
		foundPaging := false
		wantPaging := messageFor(code, "help.note.paging")
		for _, e := range helpCatalogFor(code) {
			if e.kind == helpRowNote && e.left == wantPaging {
				foundPaging = true
			}
		}
		if !foundPaging {
			t.Errorf("%s: ? panel catalog lacks the paging/index note", code)
		}
	}
}

func TestSessionPagingLocalizedEnglishAndChinese(t *testing.T) {
	t.Run("en", func(t *testing.T) {
		srv, st := newFakeHost(t)
		defer srv.Close()
		seedSessions(st, 12)
		r, out := newTestRepl(t, srv.URL)
		r.lang = "en"
		if err := r.sessions(""); err != nil {
			t.Fatal(err)
		}
		if got := out.String(); !strings.Contains(got, "page 1/2 · 12 session(s)") || !strings.Contains(got, "turns pages") {
			t.Errorf("English footer = %q", got)
		}
		if err := r.sessions("bogus"); err == nil || !strings.Contains(err.Error(), "invalid page") {
			t.Errorf("English invalid page error = %v", err)
		}
		if err := r.sessions("9"); err == nil || !strings.Contains(err.Error(), "page 9 is out of range") {
			t.Errorf("English out-of-range error = %v", err)
		}
		if err := r.useSession("0"); err == nil || !strings.Contains(err.Error(), "session index 0 is out of range") {
			t.Errorf("English index error = %v", err)
		}
	})
	t.Run("zh-CN", func(t *testing.T) {
		srv, st := newFakeHost(t)
		defer srv.Close()
		seedSessions(st, 12)
		r, out := newTestRepl(t, srv.URL)
		r.lang = "zh-CN"
		if err := r.sessions(""); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		for _, want := range []string{"第 1/2 页 · 共 12 个会话", "  ses_01 [1]  Title 01  upd-01"} {
			if !strings.Contains(got, want) {
				t.Errorf("zh-CN output missing %q:\n%s", want, got)
			}
		}
		if err := r.sessions("x"); err == nil || !strings.Contains(err.Error(), "无效页码") {
			t.Errorf("zh-CN invalid page error = %v", err)
		}
		if err := r.sessions("9"); err == nil || !strings.Contains(err.Error(), "页码 9 超出范围：列表共 2 页") {
			t.Errorf("zh-CN out-of-range error = %v", err)
		}
		if err := r.useSession("0"); err == nil || !strings.Contains(err.Error(), "会话编号 0 超出范围：第 1 页共有 10 个会话") {
			t.Errorf("zh-CN index error = %v", err)
		}
		if err := r.useSession(""); err == nil || !strings.Contains(err.Error(), "用法: /use SESSION-ID 或当前页编号") {
			t.Errorf("zh-CN usage error = %v", err)
		}
		if err := r.sessions("2"); err != nil {
			t.Fatal(err)
		}
		out.Reset()
		if err := r.sessions(""); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "第 2/2 页 · 共 12 个会话") {
			t.Errorf("zh-CN page 2 footer = %q", out.String())
		}
	})
}
