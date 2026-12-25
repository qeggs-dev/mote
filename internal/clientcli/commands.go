package clientcli

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/wire"
)

// helpText is the English /help body, kept for tests and default callers. The
// command uses translate(r.lang, "cmd.help") so each locale gets its own text.
var helpText = translate(DefaultLanguage, "cmd.help")

// splitCommandLine returns the lower-cased command name and its argument
// text. It is shared by the classic command dispatcher and the TUI command
// runner so both route the same words identically.
func splitCommandLine(line string) (cmd, rest string) {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return "", ""
	}
	cmd = strings.ToLower(fields[0])
	rest = strings.TrimSpace(strings.TrimPrefix(line, fields[0]))
	return cmd, rest
}

// command handles one slash command. quit=true means the CLI should exit.
func (r *repl) command(line string) (quit bool, err error) {
	cmd, rest := splitCommandLine(line)
	if cmd == "" {
		return false, nil
	}
	switch cmd {
	case "/help":
		fmt.Fprint(r.out, r.t("cmd.help"))
		return false, nil
	case "/status":
		st, err := r.api.Status(r.ctx)
		if err != nil {
			return false, err
		}
		fmt.Fprintf(r.out, r.t("cmd.status"), st.Status, st.Version, st.Protocol, st.SchemaVersion, st.PID, st.StartedAt)
		for _, line := range sandboxSummaryLinesLang(r.lang, st) {
			fmt.Fprintln(r.out, line)
		}
		return false, nil
	case "/version":
		v, err := r.api.Version(r.ctx)
		if err != nil {
			return false, err
		}
		fmt.Fprintf(r.out, r.t("cmd.version"), v.Version, v.Protocol)
		return false, nil
	case "/config":
		return false, r.config(rest)
	case "/sessions":
		return false, r.sessions(rest)
	case "/new":
		return false, r.newSession(rest)
	case "/use":
		return false, r.useSession(strings.TrimSpace(rest))
	case "/chos":
		// The interactive picker lives in the TUI (runCommand intercepts it
		// there). Line-oriented and ANSI clients never wait for arrow keys:
		// they get a one-line hint pointing at /sessions and /use instead.
		fmt.Fprintln(r.out, r.t("cmd.chos.classic"))
		return false, nil
	case "/history":
		return false, r.history()
	case "/export":
		return false, r.exportSession(rest)
	case "/web":
		return false, r.web()
	case "/quit", "/exit":
		// An explicit quit command ends the whole mote instance: ask the Host
		// to shut down gracefully; its Starter will then stop sibling clients.
		r.requestHostShutdown()
		return true, nil
	default:
		return false, failure.New(failure.Usage, "%s", r.t("cmd.unknown", cmd))
	}
}

// requestHostShutdown asks the Host to stop after an explicit /quit or /exit.
// It is best-effort and bounded: the CLI still exits if the Host is already
// gone or unreachable.
func (r *repl) requestHostShutdown() {
	if r.api == nil {
		return
	}
	parent := r.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	_ = r.api.Shutdown(ctx)
}

// web prints this instance's browser-facing WebUI link, including the browser
// login key. The Host keeps the link only in memory and publishes it under
// bearer authentication, so /web never reveals the Host bearer token. Without
// a running WebUI it prints a localized hint and succeeds.
func (r *repl) web() error {
	web, err := r.api.GetWebUI(r.ctx)
	if err != nil {
		return err
	}
	if !web.Available || web.URL == "" {
		fmt.Fprintln(r.out, r.t("cmd.web.unavailable"))
		return nil
	}
	fmt.Fprintf(r.out, r.t("cmd.web.url")+"\n", web.URL)
	return nil
}

func (r *repl) config(rest string) error {
	fields := strings.Fields(rest)
	if len(fields) == 0 || strings.EqualFold(fields[0], "show") {
		if len(fields) > 1 {
			return failure.New(failure.Usage, "%s", r.t("cmd.configUsage"))
		}
		cfg, err := r.api.GetConfig(r.ctx)
		if err != nil {
			return err
		}
		printConfig(r.lang, r.out, cfg)
		return nil
	}
	if !strings.EqualFold(fields[0], "set") {
		return failure.New(failure.Usage, "%s", r.t("cmd.configUsage"))
	}
	args := fields[1:]
	if len(args) == 0 {
		return failure.New(failure.Usage, "%s", r.t("cmd.config.missingFields", r.t("cmd.configUsage")))
	}
	cur, err := r.api.GetConfig(r.ctx)
	if err != nil {
		return err
	}
	change := wire.ConfigUpdateRequest{BaseURL: cur.BaseURL, Model: cur.Model}
	secret := ""
	languageOnly := false
	if len(args) == 2 && isConfigField(args[0]) {
		switch strings.ToLower(args[0]) {
		case "base_url":
			change.BaseURL = args[1]
		case "model":
			change.Model = args[1]
		case "api_key":
			change.APIKey = args[1]
			secret = args[1]
		case "streaming":
			flag, parseErr := strconv.ParseBool(strings.ToLower(args[1]))
			if parseErr != nil {
				return failure.New(failure.Usage, "%s", r.t("cmd.config.streamingBool"))
			}
			change.Streaming = &flag
		case "language":
			code, valid := NormalizeLanguage(args[1])
			if !valid {
				return failure.New(failure.Usage, "%s", r.t("cmd.config.invalidLanguage", args[1], LanguageList()))
			}
			change.CLILanguage = &code
			// The Host accepts a language-only update without base_url/model, so
			// the CLI language can be set before any endpoint is configured.
			languageOnly = true
		}
	} else if len(args) == 2 || len(args) == 3 {
		change.BaseURL, change.Model = args[0], args[1]
		if len(args) == 3 {
			change.APIKey = args[2]
			secret = args[2]
		}
	} else if len(args) == 1 {
		if isConfigField(args[0]) {
			name := strings.ToLower(args[0])
			return failure.New(failure.Usage, "%s", r.t("cmd.config.missingValue", name, name))
		}
		return failure.New(failure.Usage, "%s", r.t("cmd.config.missingModel"))
	} else {
		return failure.New(failure.Usage, "%s", r.t("cmd.configUsage"))
	}
	if !languageOnly && (change.BaseURL == "" || change.Model == "") {
		missing := "base_url"
		if change.BaseURL != "" {
			missing = "model"
		}
		return failure.New(failure.Usage, "%s", r.t("cmd.config.missingField", missing))
	}
	cfg, err := r.api.UpdateConfig(r.ctx, change)
	if err != nil {
		return redactSecret(err, secret)
	}
	r.streaming = cfg.Streaming
	printConfig(r.lang, r.out, cfg)
	return nil
}

func isConfigField(s string) bool {
	switch strings.ToLower(s) {
	case "base_url", "model", "api_key", "streaming", "language":
		return true
	}
	return false
}

// redactSecret defensively keeps a submitted API key out of error text even
// when a Host or proxy echoes the request body back in its error message.
func redactSecret(err error, secret string) error {
	if err == nil || secret == "" {
		return err
	}
	fe := failure.As(err)
	if fe == nil || !strings.Contains(fe.Message, secret) {
		return err
	}
	return failure.New(fe.Code, "%s", strings.ReplaceAll(fe.Message, secret, "[redacted]"))
}

func printConfig(lang string, w io.Writer, cfg wire.ConfigResponse) {
	fmt.Fprintf(w, translate(lang, "cmd.config.print"), cfg.BaseURL, cfg.Model, cfg.APIKeySet, cfg.Streaming, languageOrDefault(cfg.CLILanguage))
}

// sessionPageSize is the fixed number of sessions shown on one /sessions page.
const sessionPageSize = 10

// currentSessionPage returns the stored 1-based page, defaulting to the first.
func (r *repl) currentSessionPage() int {
	if r.sessionPage < 1 {
		return 1
	}
	return r.sessionPage
}

// sessionPages returns the total number of pages for n sessions (at least 1).
func sessionPages(n int) int {
	if n <= 0 {
		return 1
	}
	return (n + sessionPageSize - 1) / sessionPageSize
}

// sessionPageSlice returns the sessions visible on page and the clamped page.
// The page is clamped to the available pages when the list has shrunk.
func sessionPageSlice(sessions []store.Session, page int) (pageSessions []store.Session, pageOut, pageCount int) {
	pageCount = sessionPages(len(sessions))
	if page < 1 {
		page = 1
	}
	if page > pageCount {
		page = pageCount
	}
	start := (page - 1) * sessionPageSize
	if start > len(sessions) {
		start = len(sessions)
	}
	end := start + sessionPageSize
	if end > len(sessions) {
		end = len(sessions)
	}
	return sessions[start:end], page, pageCount
}

// sessionPageInfo describes the page rendered by sessionsPage. The TUI keeps
// it so mouse-wheel paging can advance in place and keep /use indexes aligned
// with the page currently on screen.
type sessionPageInfo struct {
	total, page, pageCount int
}

// sessions renders one page of the session list. With no argument it redraws
// the stored current page; N selects a 1-based page and next/prev move one
// page. Invalid or out-of-range pages report a localized error and leave the
// current page untouched.
func (r *repl) sessions(rest string) error {
	_, err := r.sessionsPage(rest)
	return err
}

// sessionsPage is the shared paging implementation for the classic command and
// the TUI. It renders the page to r.out and reports which page was shown.
func (r *repl) sessionsPage(rest string) (sessionPageInfo, error) {
	sessions, err := r.api.ListSessions(r.ctx)
	if err != nil {
		return sessionPageInfo{}, err
	}
	page := r.currentSessionPage()
	pageCount := sessionPages(len(sessions))
	if arg := strings.TrimSpace(rest); arg != "" {
		target := 0
		switch strings.ToLower(arg) {
		case "next":
			target = page + 1
		case "prev", "previous":
			target = page - 1
		default:
			n, parseErr := strconv.Atoi(arg)
			if parseErr != nil || n < 1 {
				return sessionPageInfo{}, failure.New(failure.Usage, "%s", r.t("cmd.sessions.invalidPage", arg))
			}
			target = n
		}
		if target < 1 || target > pageCount {
			return sessionPageInfo{}, failure.New(failure.Usage, "%s", r.t("cmd.sessions.pageOutOfRange", target, pageCount))
		}
		page = target
	}
	if page > pageCount {
		page = pageCount
	}
	r.sessionPage = page
	if len(sessions) == 0 {
		fmt.Fprintln(r.out, r.t("cmd.sessions.empty"))
		return sessionPageInfo{total: 0, page: page, pageCount: pageCount}, nil
	}
	pageSessions, page, pageCount := sessionPageSlice(sessions, page)
	for i, s := range pageSessions {
		mark := " "
		if s.ID == r.current {
			mark = "*"
		}
		fmt.Fprintln(r.out, r.t("cmd.sessions.item", mark, oneLine(s.ID), i+1, oneLine(s.Title), oneLine(s.UpdatedAt)))
	}
	fmt.Fprintln(r.out, r.t("cmd.sessions.footer", page, pageCount, len(sessions)))
	return sessionPageInfo{total: len(sessions), page: page, pageCount: pageCount}, nil
}

// parseSessionIndex reports whether arg is a 1-based index on the current
// session page: decimal digits, optionally prefixed with '#'. Atoi failures
// on all-digit input (overflow) still count as an index and select nothing.
func parseSessionIndex(arg string) (int, bool) {
	s := arg
	if strings.HasPrefix(s, "#") {
		s = s[1:]
	}
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return int(^uint(0) >> 1), true
	}
	return n, true
}

func (r *repl) newSession(title string) error {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		title = r.t("cmd.session.defaultTitle")
	}
	sess, err := r.api.CreateSession(r.ctx, title)
	if err != nil {
		return err
	}
	r.current = sess.ID
	fmt.Fprintln(r.out, r.t("cmd.session.created", sess.ID, sess.Title))
	return nil
}

// useSession selects a session by full session id, or by a 1-based index into
// the page last shown by /sessions (plain N or #N). An out-of-range index
// reports a localized usage error and never changes the current session.
func (r *repl) useSession(arg string) error {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return failure.New(failure.Usage, "%s", r.t("cmd.use.usage"))
	}
	id := arg
	page := r.currentSessionPage()
	if index, ok := parseSessionIndex(arg); ok {
		sessions, err := r.api.ListSessions(r.ctx)
		if err != nil {
			return err
		}
		pageSessions, pageOut, _ := sessionPageSlice(sessions, page)
		if index < 1 || index > len(pageSessions) {
			return failure.New(failure.Usage, "%s", r.t("cmd.use.indexOutOfRange", index, pageOut, len(pageSessions)))
		}
		id = pageSessions[index-1].ID
		page = pageOut
	}
	hist, err := r.api.ListMessages(r.ctx, id)
	if err != nil {
		return err
	}
	r.current = id
	r.sessionPage = page
	fmt.Fprintln(r.out, r.t("cmd.use.current", id, hist.Session.Title, len(hist.Messages)))
	return nil
}

func (r *repl) history() error {
	if r.current == "" {
		return failure.New(failure.Usage, "%s", r.t("cmd.history.noSession"))
	}
	hist, err := r.api.ListMessages(r.ctx, r.current)
	if err != nil {
		return err
	}
	if len(hist.Messages) == 0 {
		fmt.Fprintln(r.out, r.t("cmd.history.empty"))
		return nil
	}
	names := make(map[string]string)
	for _, m := range hist.Messages {
		printMessage(r.lang, r.out, m, names)
	}
	return nil
}

// makeSessionIfNeeded creates the current session when none is selected yet
// and returns the new session id (empty when one already exists). It does not
// print; callers write the "(new session ...)" note to the right stream.
func (r *repl) makeSessionIfNeeded(text string) (string, error) {
	if r.current != "" {
		return "", nil
	}
	sess, err := r.api.CreateSession(r.ctx, titleFromTextLang(r.lang, text))
	if err != nil {
		return "", err
	}
	r.current = sess.ID
	return sess.ID, nil
}

// sendTurn posts one Agent turn and returns the structured response without
// rendering it. Interactive clients build folded tool entries from Messages.
func (r *repl) sendTurn(text string) (wire.SendMessageResponse, error) {
	if id, err := r.makeSessionIfNeeded(text); err != nil {
		return wire.SendMessageResponse{}, err
	} else if id != "" {
		fmt.Fprintln(r.out, r.t("cmd.newSessionNotice", id))
	}
	return r.api.SendMessage(r.ctx, r.current, text)
}

// sendTurnStreaming posts one Agent turn through the streaming endpoint and
// forwards each non-terminal SSE event to onEvent. With streaming disabled it
// uses the original non-streaming SendMessage path.
func (r *repl) sendTurnStreaming(text string, onEvent func(wire.StreamEvent)) (wire.SendMessageResponse, error) {
	if id, err := r.makeSessionIfNeeded(text); err != nil {
		return wire.SendMessageResponse{}, err
	} else if id != "" {
		fmt.Fprintln(r.out, r.t("cmd.newSessionNotice", id))
	}
	if !r.streaming {
		return r.api.SendMessage(r.ctx, r.current, text)
	}
	return r.api.SendMessageStream(r.ctx, r.current, text, func(ev wire.StreamEvent) error {
		if onEvent != nil {
			onEvent(ev)
		}
		return nil
	})
}

func (r *repl) chat(text string) (bool, error) {
	res, err := r.sendTurn(text)
	if err != nil {
		return false, err
	}
	r.renderTurn(res)
	return false, nil
}
