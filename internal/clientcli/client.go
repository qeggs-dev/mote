// Package clientcli implements mote's built-in terminal Client.
package clientcli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

// Options holds the CLI Client's injected environment and streams.
type Options struct {
	HostURL string
	Token   string
	In      io.Reader
	Out     io.Writer
	Err     io.Writer
}

const helpText = `Commands:
  /status                       show Host status
  /version                      show Host application and protocol versions
  /config                       show LLM configuration (API key stays redacted)
  /config set URL MODEL [KEY]   configure an OpenAI-compatible endpoint
  /config set model VALUE       change only one field (base_url|model|api_key)
  /sessions                     list sessions
  /new [title]                  create and select a session
  /use SESSION-ID               select an existing session
  /history                      show the selected session's messages
  /help                         show this help
  /quit                         exit this Client (other Clients keep running)

Any other non-empty text is sent to the Agent; the selected session is created
automatically on the first message. File tools can read, write and edit files
inside the Host working directory.
`

type repl struct {
	ctx     context.Context
	api     *apiclient.Client
	out     io.Writer
	errOut  io.Writer
	current string
}

// Run connects to a Host, prints its status and reads commands or chat input
// from In until /quit, /exit or EOF.
func Run(ctx context.Context, opts Options) error {
	if opts.In == nil {
		opts.In = os.Stdin
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.Err == nil {
		opts.Err = os.Stderr
	}
	hostURL := opts.HostURL
	if hostURL == "" {
		hostURL = os.Getenv("MOTE_HOST_URL")
	}
	token := opts.Token
	if token == "" {
		token = os.Getenv("MOTE_HOST_TOKEN")
	}
	if hostURL == "" || token == "" {
		return failure.New(failure.EnvMissing, "MOTE_HOST_URL and MOTE_HOST_TOKEN must be set by Starter")
	}

	api := apiclient.New(hostURL, token)
	v, err := api.Handshake(ctx)
	if err != nil {
		return err
	}
	st, err := api.Status(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(opts.Out, "mote %s connected to host %s (protocol %s, schema %d, pid %d)\n", version.App, v.Version, v.Protocol, st.SchemaVersion, st.PID)
	fmt.Fprintln(opts.Out, "Type /help for commands, or type a message to start chatting.")

	r := &repl{ctx: ctx, api: api, out: opts.Out, errOut: opts.Err}
	interactive := isTerminal(opts.In)
	lines := make(chan string)
	scanErr := make(chan error, 1)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(opts.In)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-ctx.Done():
				return
			}
		}
		if err := scanner.Err(); err != nil {
			scanErr <- err
		}
	}()
	for {
		if interactive {
			fmt.Fprint(opts.Out, "mote> ")
		}
		select {
		case <-ctx.Done():
			return nil
		case text, ok := <-lines:
			if !ok {
				select {
				case err := <-scanErr:
					return failure.Wrap(failure.Internal, err, "read CLI input")
				default:
					return nil
				}
			}
			line := strings.TrimSpace(text)
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "/") {
				if quit, err := r.command(line); err != nil {
					if ctx.Err() != nil {
						return nil
					}
					fmt.Fprintf(opts.Err, "error: %v\n", err)
				} else if quit {
					return nil
				}
				continue
			}
			if quit, err := r.chat(line); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				fmt.Fprintf(opts.Err, "error: %v\n", err)
			} else if quit {
				return nil
			}
		}
	}
}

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
	case "/quit", "/exit":
		return true, nil
	default:
		return false, failure.New(failure.Usage, "unknown command %s (try /help)", cmd)
	}
}

func (r *repl) config(rest string) error {
	fields := strings.Fields(rest)
	if len(fields) == 0 || strings.EqualFold(fields[0], "show") {
		cfg, err := r.api.GetConfig(r.ctx)
		if err != nil {
			return err
		}
		printConfig(r.out, cfg)
		return nil
	}
	if !strings.EqualFold(fields[0], "set") {
		return failure.New(failure.Usage, "usage: /config [show] | /config set URL MODEL [KEY] | /config set FIELD VALUE")
	}
	args := fields[1:]
	if len(args) == 0 {
		return failure.New(failure.Usage, "usage: /config set URL MODEL [KEY] | /config set FIELD VALUE")
	}
	cur, err := r.api.GetConfig(r.ctx)
	if err != nil {
		return err
	}
	change := wire.ConfigUpdateRequest{BaseURL: cur.BaseURL, Model: cur.Model}
	singleField := len(args) == 2 && (args[0] == "base_url" || args[0] == "model" || args[0] == "api_key")
	if singleField {
		switch args[0] {
		case "base_url":
			change.BaseURL = args[1]
		case "model":
			change.Model = args[1]
		case "api_key":
			change.APIKey = args[1]
		}
	} else if len(args) == 2 || len(args) == 3 {
		change.BaseURL, change.Model = args[0], args[1]
		if len(args) == 3 {
			change.APIKey = args[2]
		}
	} else {
		return failure.New(failure.Usage, "usage: /config set URL MODEL [KEY] | /config set FIELD VALUE")
	}
	cfg, err := r.api.UpdateConfig(r.ctx, change)
	if err != nil {
		return err
	}
	printConfig(r.out, cfg)
	return nil
}

func printConfig(w io.Writer, cfg wire.ConfigResponse) {
	fmt.Fprintf(w, "base_url: %s\nmodel: %s\napi_key_set: %t\n", cfg.BaseURL, cfg.Model, cfg.APIKeySet)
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
	title = strings.TrimSpace(title)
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
	for _, m := range hist.Messages {
		printMessage(r.out, m)
	}
	return nil
}

func printMessage(w io.Writer, m llm.Message) {
	switch m.Role {
	case llm.RoleTool:
		fmt.Fprintf(w, "[tool %s] %s\n", m.ToolCallID, m.Content)
	case llm.RoleAssistant:
		if m.Content != "" {
			fmt.Fprintf(w, "[assistant] %s\n", m.Content)
		}
		for _, tc := range m.ToolCalls {
			fmt.Fprintf(w, "[assistant tool call] %s %s\n", tc.Name, tc.Arguments)
		}
	default:
		fmt.Fprintf(w, "[%s] %s\n", m.Role, m.Content)
	}
}

func (r *repl) chat(text string) (bool, error) {
	if r.current == "" {
		sess, err := r.api.CreateSession(r.ctx, titleFromText(text))
		if err != nil {
			return false, err
		}
		r.current = sess.ID
		fmt.Fprintf(r.out, "(new session %s)\n", sess.ID)
	}
	res, err := r.api.SendMessage(r.ctx, r.current, text)
	if err != nil {
		return false, err
	}
	if res.Content != "" {
		fmt.Fprintln(r.out, res.Content)
	} else {
		fmt.Fprintln(r.out, "(empty response)")
	}
	if res.ToolCalls > 0 {
		fmt.Fprintf(r.out, "[%d tool call(s), %d step(s), %d tokens]\n", res.ToolCalls, res.Steps, res.Usage.TotalTokens)
	}
	return false, nil
}

func titleFromText(text string) string {
	fields := strings.FieldsFunc(text, unicode.IsSpace)
	s := strings.Join(fields, " ")
	r := []rune(s)
	if len(r) == 0 {
		return "New chat"
	}
	if len(r) > 48 {
		return string(r[:47]) + "…"
	}
	return s
}

func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
