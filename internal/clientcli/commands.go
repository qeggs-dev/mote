package clientcli

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/wire"
)

const helpText = `Commands:
  /status                       show Host status
  /version                      show Host application and protocol versions
  /config                       show LLM configuration (API key stays redacted)
  /config set URL MODEL [KEY]   configure an OpenAI-compatible endpoint
  /config set model VALUE       change only one field (base_url|model|api_key)
  /config set streaming BOOL    enable/disable streaming output (true|false)
  /sessions                     list sessions
  /new [title]                  create and select a session
  /use SESSION-ID               select an existing session
  /history                      show the selected session's messages
  /export [file]                write Session Log JSON (default mote-session-<id>.json)
  /help                         show this help
  /quit, /exit                  exit this Client (other Clients keep running)

Any other non-empty text is sent to the Agent; the selected session is created
automatically on the first message. File tools and the shell tool can read,
write, edit and run commands inside the Host workspace (shown at startup as
"workspace: ..."). Accessing anything outside the workspace pauses the turn for
approval: the input area becomes an approval input. Type y/yes to approve or
n/no to reject (case-insensitive) and press Enter; Esc/Ctrl+C cancels the turn.

Interactive prompt (TTY, --cli-vim=true):
  Type and press Enter to send. A line starting with / runs a command instead;
  Tab completes / commands (repeat Tab cycles). Shift+Enter, Ctrl+J, or a trailing
  \ then Enter inserts a newline. Up/Down move in multiline input, then history.
  Esc enters NORMAL modal editing or interrupts a reply; Ctrl+C clears input (again exits);
  Ctrl+D deletes the char after the cursor (twice on empty exits); ? on empty
  input shows the shortcut panel. Full keymap: docs/cli.md.
NORMAL mode: i a I A o O insert; h j k l move; 0 ^ $ w b e; gg G; x X D dd;
  yy p P; C S cc s; r{char}; J; u undo; / inserts / in INSERT; Enter sends.

NORMAL commands (press : in NORMAL; Enter executes, Esc cancels):
  :sessions    :new [title]    :use SESSION-ID    :history    :export [file]
  :config      :status         :version   :help       :quit    :tools
  :expand <N|all>   :collapse <N|all>   :toggle <N|all>
  In the ':' prompt the leading ':' or '/' is optional. Tool calls are folded
  by default to "→ [N] tool · description" lines. :expand N shows the full
  arguments and result; :collapse N folds it again; :tools lists numbers and
  states. A tool entry never expands automatically, even on an error.
`

const configUsage = "usage: /config [show] | /config set URL MODEL [KEY] | /config set FIELD VALUE"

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
		fmt.Fprint(r.out, helpText)
		return false, nil
	case "/status":
		st, err := r.api.Status(r.ctx)
		if err != nil {
			return false, err
		}
		fmt.Fprintf(r.out, "status: %s\nhost version: %s\nprotocol: %s\nschema version: %d\nhost pid: %d\nstarted at: %s\n", st.Status, st.Version, st.Protocol, st.SchemaVersion, st.PID, st.StartedAt)
		for _, line := range sandboxSummaryLines(st) {
			fmt.Fprintln(r.out, line)
		}
		return false, nil
	case "/version":
		v, err := r.api.Version(r.ctx)
		if err != nil {
			return false, err
		}
		fmt.Fprintf(r.out, "host version: %s\nprotocol: %s\n", v.Version, v.Protocol)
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
		return false, failure.New(failure.Usage, "unknown command %s (try /help)", cmd)
	}
}

func (r *repl) config(rest string) error {
	fields := strings.Fields(rest)
	if len(fields) == 0 || strings.EqualFold(fields[0], "show") {
		if len(fields) > 1 {
			return failure.New(failure.Usage, configUsage)
		}
		cfg, err := r.api.GetConfig(r.ctx)
		if err != nil {
			return err
		}
		printConfig(r.out, cfg)
		return nil
	}
	if !strings.EqualFold(fields[0], "set") {
		return failure.New(failure.Usage, configUsage)
	}
	args := fields[1:]
	if len(args) == 0 {
		return failure.New(failure.Usage, "missing fields: %s", configUsage)
	}
	cur, err := r.api.GetConfig(r.ctx)
	if err != nil {
		return err
	}
	change := wire.ConfigUpdateRequest{BaseURL: cur.BaseURL, Model: cur.Model}
	secret := ""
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
				return failure.New(failure.Usage, "streaming must be true or false")
			}
			change.Streaming = &flag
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
			return failure.New(failure.Usage, "missing value for %s: /config set %s VALUE", name, name)
		}
		return failure.New(failure.Usage, "missing MODEL: usage: /config set URL MODEL [KEY]")
	} else {
		return failure.New(failure.Usage, configUsage)
	}
	if change.BaseURL == "" || change.Model == "" {
		missing := "base_url"
		if change.BaseURL != "" {
			missing = "model"
		}
		return failure.New(failure.Usage, "missing %s: run /config set URL MODEL [KEY] to configure the endpoint", missing)
	}
	cfg, err := r.api.UpdateConfig(r.ctx, change)
	if err != nil {
		return redactSecret(err, secret)
	}
	r.streaming = cfg.Streaming
	printConfig(r.out, cfg)
	return nil
}

func isConfigField(s string) bool {
	switch strings.ToLower(s) {
	case "base_url", "model", "api_key", "streaming":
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

func printConfig(w io.Writer, cfg wire.ConfigResponse) {
	fmt.Fprintf(w, "base_url: %s\nmodel: %s\napi_key_set: %t\nstreaming: %t\n", cfg.BaseURL, cfg.Model, cfg.APIKeySet, cfg.Streaming)
}

func (r *repl) sessions() error {
	sessions, err := r.api.ListSessions(r.ctx)
	if err != nil {
		return err
	}
	if len(sessions) == 0 {
		fmt.Fprintln(r.out, "no sessions")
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
		title = "New chat"
	}
	sess, err := r.api.CreateSession(r.ctx, title)
	if err != nil {
		return err
	}
	r.current = sess.ID
	fmt.Fprintf(r.out, "created session %s (%s)\n", sess.ID, sess.Title)
	return nil
}

func (r *repl) useSession(id string) error {
	if id == "" {
		return failure.New(failure.Usage, "usage: /use SESSION-ID")
	}
	hist, err := r.api.ListMessages(r.ctx, id)
	if err != nil {
		return err
	}
	r.current = id
	fmt.Fprintf(r.out, "current session: %s (%s), %d message(s)\n", id, hist.Session.Title, len(hist.Messages))
	return nil
}

func (r *repl) history() error {
	if r.current == "" {
		return failure.New(failure.Usage, "no current session; use /new or send a message first")
	}
	hist, err := r.api.ListMessages(r.ctx, r.current)
	if err != nil {
		return err
	}
	if len(hist.Messages) == 0 {
		fmt.Fprintln(r.out, "(no messages)")
		return nil
	}
	names := make(map[string]string)
	for _, m := range hist.Messages {
		printMessage(r.out, m, names)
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
	sess, err := r.api.CreateSession(r.ctx, titleFromText(text))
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
		fmt.Fprintf(r.out, "(new session %s)\n", id)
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
		fmt.Fprintf(r.out, "(new session %s)\n", id)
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
