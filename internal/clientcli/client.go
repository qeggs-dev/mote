// Package clientcli implements mote's built-in terminal Client.
package clientcli

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

// CLI interface mode names accepted by Options.Mode, --cli-mode and
// MOTE_CLI_MODE.
const (
	CLIModeTUI  = "tui"
	CLIModeANSI = "ansi"
)

// Options holds the CLI Client's injected environment and streams.
type Options struct {
	HostURL string
	Token   string
	In      io.Reader
	Out     io.Writer
	Err     io.Writer

	// Lang is the CLI interface language requested by --lang/--language or
	// MOTE_CLI_LANG (already resolved by the app). Empty means no explicit
	// request: Run consults MOTE_CLI_LANG (for direct callers), then the Host's
	// saved cli_language setting, then DefaultLanguage (en).
	Lang string

	// Classic disables the interactive conversational prompt (with its
	// NORMAL modal editing) and keeps the original line-oriented interface.
	// Streams that are not interactive TTYs always use line mode regardless
	// of this flag.
	Classic bool

	// Mode selects the interface: "tui" (the interactive full-screen prompt on
	// TTYs) or "ansi" (the classic line-oriented compatibility mode). "ansi"
	// never enters raw mode / the alternate screen, never emits ANSI Escape, and
	// does not Markdown-render assistant text, even when stdin and stdout are
	// terminals. Empty keeps legacy behavior: Classic or ForceClassic select
	// line mode, otherwise TTY detection does.
	Mode string

	// ForceClassic forces the classic line-oriented interface even when TTY
	// detection reports an interactive terminal. It is the explicit, testable
	// override for callers that must never enter the full-screen prompt.
	ForceClassic bool
}

// forcedClassic resolves the requested mode and reports whether the caller
// explicitly opted into the classic line interface.
func (o Options) forcedClassic() (bool, error) {
	switch strings.ToLower(strings.TrimSpace(o.Mode)) {
	case CLIModeANSI:
		return true, nil
	case CLIModeTUI, "":
		return o.Classic || o.ForceClassic, nil
	default:
		return false, failure.New(failure.Usage, "%s", translate(DefaultLanguage, "error.invalidMode", o.Mode))
	}
}

type repl struct {
	ctx       context.Context
	api       *apiclient.Client
	out       io.Writer
	errOut    io.Writer
	current   string
	streaming bool
	lang      string

	// sessionPage is the 1-based page shown by /sessions; /use N indexes the same
	// page. Zero means page 1.
	sessionPage int
}

// t translates one CLI message key in the repl's selected language.
func (r *repl) t(key string, args ...any) string {
	return translate(r.lang, key, args...)
}

// Run connects to a Host, prints its status and reads commands or chat input
// from In until /quit, /exit or EOF. On interactive terminals the default
// interface is the full-screen conversational prompt with NORMAL modal
// editing (unless Classic is set); pipes and tests keep the classic line loop.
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
	forcedClassic, err := opts.forcedClassic()
	if err != nil {
		return err
	}
	// Resolve an explicitly requested language first (flag value handed over
	// by the app, then MOTE_CLI_LANG for direct callers). Without one, the
	// Host's saved cli_language setting decides after the config is fetched.
	lang, err := runLanguage(opts.Lang)
	if err != nil {
		return err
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
		return failure.New(failure.EnvMissing, "%s", translate(DefaultLanguage, "error.envMissing"))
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

	// Show whether the endpoint is ready without ever printing the API key.
	// Only a lost Host aborts startup here; other config errors are warnings so
	// the user can still use /config, /status or /help. The config response is
	// fetched before the startup summary so a saved CLI language can be used
	// for the whole interface (the setting is host-provided; the CLI never
	// opens the database itself).
	cfg, cfgErr := api.GetConfig(ctx)
	if cfgErr != nil && ctx.Err() != nil {
		return nil
	}
	if cfgErr != nil && failure.CodeOf(cfgErr) == failure.HostUnreachable {
		return cfgErr
	}
	if lang == "" {
		lang = savedLanguage(cfg, cfgErr)
	}

	useVim := !forcedClassic && isInteractiveTTY(opts.In, opts.Out)
	startupOut := opts.Out
	var startup bytes.Buffer
	if useVim {
		startupOut = &startup
	}
	flushStartup := func() {
		if useVim {
			_, _ = opts.Out.Write(startup.Bytes())
		}
	}

	fmt.Fprintln(startupOut, translate(lang, "startup.connected", version.App, v.Version, v.Protocol, st.SchemaVersion, st.PID))
	for _, line := range sandboxSummaryLinesLang(lang, st) {
		fmt.Fprintln(startupOut, line)
	}
	fmt.Fprintln(startupOut, translate(lang, "startup.hint"))

	switch {
	case cfgErr == nil:
		printConfigSummary(lang, startupOut, cfg)
	default:
		warning := translate(lang, "startup.configWarning", cfgErr) + "\n"
		fmt.Fprint(opts.Err, warning)
		if useVim {
			fmt.Fprint(&startup, warning)
		}
	}

	// Streaming defaults to on; when /api/v1/config advertises streaming=false
	// (the per-model opt-out), or an older Host omits the field, the client
	// keeps the original synchronous SendMessage path.
	r := &repl{ctx: ctx, api: api, out: opts.Out, errOut: opts.Err, streaming: true, lang: lang, sessionPage: 1}
	if cfgErr == nil {
		r.streaming = cfg.Streaming
	}
	if useVim {
		handled, vimErr := runVimSession(ctx, r, opts, startup.String())
		if handled {
			return vimErr
		}
		// Terminal setup failed before the UI drew anything: behave exactly
		// like the classic client.
		flushStartup()
	}
	return runLineSession(ctx, r, opts)
}

// savedLanguage picks the language from the Host config response when neither
// a flag nor MOTE_CLI_LANG requested one. An unset or unknown saved value
// falls back to DefaultLanguage (en).
func savedLanguage(cfg wire.ConfigResponse, cfgErr error) string {
	if cfgErr != nil {
		return DefaultLanguage
	}
	return languageOrDefault(cfg.CLILanguage)
}

// languageOrDefault normalizes a stored language value, falling back to the
// default (en) for empty or unknown values.
func languageOrDefault(raw string) string {
	if code, ok := NormalizeLanguage(raw); ok {
		return code
	}
	return DefaultLanguage
}

// runLineSession is the original line-oriented interface: one line is either a
// slash command or a chat message. It is also the automatic fallback for
// non-TTY streams and for --cli-vim=false.
func runLineSession(ctx context.Context, r *repl, opts Options) error {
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
				quit, err := r.command(line)
				if err != nil {
					if ctx.Err() != nil {
						return nil
					}
					fmt.Fprintln(opts.Err, r.t("error.line", err))
				} else if quit {
					return nil
				}
				continue
			}
			quit, err := r.chatWithApproval(ctx, line, lines, opts.Out, opts.Err)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				fmt.Fprintln(opts.Err, r.t("error.line", err))
			} else if quit {
				return nil
			}
		}
	}
}

// printConfigSummary prints one friendly configuration line without secrets.
func printConfigSummary(lang string, w io.Writer, cfg wire.ConfigResponse) {
	baseURL := oneLine(cfg.BaseURL)
	model := oneLine(cfg.Model)
	if baseURL == "" || model == "" {
		fmt.Fprintln(w, translate(lang, "config.summary.missing"))
		return
	}
	fmt.Fprintln(w, translate(lang, "config.summary.configured", model, baseURL, cfg.APIKeySet))
	if !cfg.APIKeySet {
		fmt.Fprintln(w, translate(lang, "config.summary.hintKey"))
	}
}

// isTerminal is a variable so tests can exercise the line-mode prompt
// without a real console.
var isTerminal = func(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
