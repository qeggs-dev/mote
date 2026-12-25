package clientcli

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/wire"
)

// helpText is the English /help body, kept for tests and default callers. The
// command uses translate(r.lang, "cmd.help") so each locale gets its own text.
var helpText = translate(DefaultLanguage, "cmd.help")

// command handles one slash command. quit=true means the CLI should exit.
func (r *repl) command(line string) (quit bool, err error) {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return false, nil
	}
	cmd := strings.ToLower(fields[0])
	rest := strings.TrimSpace(strings.TrimPrefix(line, fields[0]))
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
		return false, r.sessions()
	case "/new":
		return false, r.newSession(rest)
	case "/use":
		return false, r.useSession(strings.TrimSpace(rest))
	case "/history":
		return false, r.history()
	case "/export":
		return false, r.exportSession(rest)
	case "/quit", "/exit":
		return true, nil
	default:
		return false, failure.New(failure.Usage, "%s", r.t("cmd.unknown", cmd))
	}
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

func (r *repl) sessions() error {
	sessions, err := r.api.ListSessions(r.ctx)
	if err != nil {
		return err
	}
	if len(sessions) == 0 {
		fmt.Fprintln(r.out, r.t("cmd.sessions.empty"))
		return nil
	}
	for _, s := range sessions {
		mark := " "
		if s.ID == r.current {
			mark = "*"
		}
		fmt.Fprintf(r.out, "%s %s  %s  %s\n", mark, s.ID, s.Title, s.UpdatedAt)
	}
	return nil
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

func (r *repl) useSession(id string) error {
	if id == "" {
		return failure.New(failure.Usage, "%s", r.t("cmd.use.usage"))
	}
	hist, err := r.api.ListMessages(r.ctx, id)
	if err != nil {
		return err
	}
	r.current = id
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
