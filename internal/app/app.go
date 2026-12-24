// Package app dispatches the single mote executable into its role modules.
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/qeggs-dev/mote/internal/clientcli"
	"github.com/qeggs-dev/mote/internal/clientweb"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/host"
	"github.com/qeggs-dev/mote/internal/starter"
	"github.com/qeggs-dev/mote/internal/version"
)

// Streams are the standard streams injected into all modules for testability.
type Streams struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

const usageText = `mote — a small single-binary agent host

Usage:
  mote [flags]

Flags:
  --db PATH       SQLite database file (default "mote.db", relative to cwd)
  --workspace DIR Workspace sandbox root. Operations inside it run freely; anything
                  outside needs user approval. Omit it (or give an invalid path) and
                  the Host asks for consent before the first file/shell/search
                  call: approve creates the sandbox, reject runs in NO-SANDBOX
                  mode (unrestricted file and shell access).
  --client LIST   Clients to start: cli, web, cli,web, or none (default "cli")
  --role ROLE     Module to load: starter (default), host, client-cli, client-web
  --cli-mode MODE  CLI interface: tui (default full-screen conversational prompt
                   on TTYs) or ansi (old-terminal compatibility: classic
                   line-oriented mode, no ANSI Escape, no Markdown styling;
                   works on TTYs and pipes). Takes precedence over MOTE_CLI_MODE.
  --cli-vim BOOL  legacy alias: --cli-vim=false is equivalent to --cli-mode=ansi
                   (default true). Conflicting explicit --cli-mode/--cli-vim
                   values are rejected as a usage error.
  --version       Print application and protocol versions
  -h, --help      Show this help

  Environment: MOTE_CLI_MODE=tui|ansi (and legacy MOTE_CLI_VIM=0 for ansi) is
  read when --cli-mode is not given; starter passes its resolved mode to the CLI
  child. Flags win over the environment; MOTE_CLI_MODE wins over MOTE_CLI_VIM.

Interactive prompt (TTY, default tui):
  Type and press Enter to send. A line starting with / runs a slash command
  instead (/help lists commands; Tab completes, Tab again cycles matches).
  Shift+Enter / Ctrl+J / \ then Enter   insert a newline (Shift+Enter works
                                       where the terminal reports it; Ctrl+J
                                       and backslash+Enter work everywhere)
  Up/Down, Ctrl+P/Ctrl+N               move in multiline input, then history
  PgUp/PgDn                            scroll the conversation
  Esc                                  enter NORMAL modal editing, or interrupt a reply
  Ctrl+C                               clear input (Up recalls), again exits;
                                       interrupts a running reply
  Ctrl+D                               delete char at cursor; twice on empty exits
  Ctrl+A/E, Ctrl+K/U/W, Ctrl+Y         line start/end, kill, paste killed text
  Tab                                  complete / slash commands; ? (empty) shortcuts
  NORMAL modal: i a I A o O insert · h j k l move · 0 ^ $ w b e · gg/G
              x X D dd yy p P C S cc s r{char} u undo · Enter sends · / command
  NORMAL ':': :sessions :new [title] :use ID :history :export [file] :config
              :status :version :help :quit :tools :expand N|all :collapse N|all :toggle N|all
  Tool calls fold to "→ [N] tool · description"; :expand N shows full args/result.
  Workspace: outside-workspace operations pause for approval in the input area
  (type y/yes or n/no, case-insensitive, then Enter; Esc/Ctrl+C cancels the turn).
  Full keymap and details: docs/cli.md

ANSI mode (--cli-mode=ansi / --cli-vim=false / MOTE_CLI_MODE=ansi):
  For old terminals and plain-text model output. Always uses the classic line loop
  (a mote> prompt when stdin is a TTY), even on interactive terminals: no
  full-screen UI, raw mode, alternate screen, cursor control, spinner, bracketed
  paste, colours or Markdown SGR. Model text is printed verbatim.

Starter preflights the database, generates a temporary Host token, starts Host
and passes its loopback URL and token to Clients through environment variables.
`

// cliVimFromEnv interprets the MOTE_CLI_VIM value Starter passes to the CLI
// child. Empty/unset means the new interactive prompt; 0/false/off/classic
// keeps the classic line interface.
func cliVimFromEnv(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "0", "false", "off", "no", "classic":
		return false
	}
	return true
}

const (
	cliModeTUI  = clientcli.CLIModeTUI
	cliModeANSI = clientcli.CLIModeANSI
)

// normalizeCLIMode validates a mode spelling. Accepted values are case-insensitive
// and whitespace-trimmed; anything else is rejected.
func normalizeCLIMode(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case cliModeTUI:
		return cliModeTUI, true
	case cliModeANSI:
		return cliModeANSI, true
	default:
		return "", false
	}
}

// resolveCLIMode applies the CLI mode rules shared by the starter and the
// direct client-cli role:
//   - explicit flags win over environment values;
//   - explicit --cli-mode and --cli-vim must agree when both are given;
//   - without flags, MOTE_CLI_MODE wins over the legacy MOTE_CLI_VIM alias;
//   - the default is tui (existing behavior).
//
// Both the starter and the direct client-cli role use the same rule. The starter
// passes its resolved mode to the CLI child explicitly; the child receives it
// through MOTE_CLI_MODE (and the legacy MOTE_CLI_VIM value).
func resolveCLIMode(flagMode string, modeSet bool, flagVim bool, vimSet bool, envMode, envVim string) (string, error) {
	m, ok := normalizeCLIMode(flagMode)
	if !ok {
		return "", failure.New(failure.Usage, "invalid --cli-mode %q (want tui or ansi)", flagMode)
	}
	legacyMode := cliModeTUI
	if !flagVim {
		legacyMode = cliModeANSI
	}
	if modeSet && vimSet && m != legacyMode {
		return "", failure.New(failure.Usage, "conflicting CLI mode flags: --cli-mode=%s conflicts with --cli-vim=%t; use matching values (--cli-mode=ansi with --cli-vim=false, or --cli-mode=tui with --cli-vim=true)", m, flagVim)
	}
	if modeSet {
		return m, nil
	}
	if vimSet {
		return legacyMode, nil
	}
	if s := strings.TrimSpace(envMode); s != "" {
		if em, ok := normalizeCLIMode(s); ok {
			return em, nil
		}
		return "", failure.New(failure.Usage, "invalid MOTE_CLI_MODE %q (want tui or ansi)", envMode)
	}
	if s := strings.TrimSpace(envVim); s != "" {
		if cliVimFromEnv(s) {
			return cliModeTUI, nil
		}
		return cliModeANSI, nil
	}
	return cliModeTUI, nil
}

// runClientCLI is a test seam for checking the options app hands to the CLI
// client without starting a Host round-trip.
var runClientCLI = clientcli.Run

func defaultStreams(s Streams) Streams {
	if s.Stdin == nil {
		s.Stdin = os.Stdin
	}
	if s.Stdout == nil {
		s.Stdout = os.Stdout
	}
	if s.Stderr == nil {
		s.Stderr = os.Stderr
	}
	return s
}

// Run parses args and runs the selected role module until it returns.
func Run(ctx context.Context, args []string, streams Streams) error {
	streams = defaultStreams(streams)
	fs := flag.NewFlagSet("mote", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	role := fs.String("role", "starter", "module to load")
	dbPath := fs.String("db", "mote.db", "SQLite database file")
	workspace := fs.String("workspace", "", "Host workspace directory (default: current directory)")
	clientList := fs.String("client", "cli", "clients to launch")
	showVersion := fs.Bool("version", false, "print version")
	cliVim := fs.Bool("cli-vim", true, "interactive conversational prompt with normal/insert modal editing (false = classic line mode)")
	cliMode := fs.String("cli-mode", cliModeTUI, "CLI interface: tui (full-screen prompt) or ansi (classic line mode, no ANSI escapes)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(streams.Stdout, usageText)
			return nil
		}
		return failure.New(failure.Usage, "%v", err)
	}
	if fs.NArg() != 0 {
		return failure.New(failure.Usage, "unexpected argument %q", fs.Arg(0))
	}
	if _, ok := normalizeCLIMode(*cliMode); !ok {
		return failure.New(failure.Usage, "invalid --cli-mode %q (want tui or ansi)", *cliMode)
	}
	cliModeSet, cliVimSet := false, false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "cli-mode":
			cliModeSet = true
		case "cli-vim":
			cliVimSet = true
		}
	})
	if *showVersion {
		fmt.Fprintf(streams.Stdout, "mote %s\nprotocol %s\n", version.App, version.Current)
		return nil
	}

	switch *role {
	case "starter":
		clients, err := starter.ParseClients(*clientList)
		if err != nil {
			return err
		}
		mode, err := resolveCLIMode(*cliMode, cliModeSet, *cliVim, cliVimSet, os.Getenv("MOTE_CLI_MODE"), os.Getenv("MOTE_CLI_VIM"))
		if err != nil {
			return err
		}
		return starter.Run(ctx, starter.Options{
			DBPath:        *dbPath,
			Workspace:     *workspace,
			Clients:       clients,
			Stdin:         streams.Stdin,
			Stdout:        streams.Stdout,
			Stderr:        streams.Stderr,
			Env:           os.Environ(),
			CLIMode:       mode,
			DisableCLIVim: mode == cliModeANSI,
		})
	case "host":
		return host.Run(ctx, host.Options{
			DBPath:    *dbPath,
			Workspace: *workspace,
			Token:     os.Getenv("MOTE_HOST_TOKEN"),
			Stdout:    streams.Stdout,
			Stderr:    streams.Stderr,
		})
	case "client-cli":
		mode, err := resolveCLIMode(*cliMode, cliModeSet, *cliVim, cliVimSet, os.Getenv("MOTE_CLI_MODE"), os.Getenv("MOTE_CLI_VIM"))
		if err != nil {
			return err
		}
		return runClientCLI(ctx, clientcli.Options{
			HostURL: os.Getenv("MOTE_HOST_URL"),
			Token:   os.Getenv("MOTE_HOST_TOKEN"),
			In:      streams.Stdin,
			Out:     streams.Stdout,
			Err:     streams.Stderr,
			Classic: mode == cliModeANSI,
			Mode:    mode,
		})
	case "client-web":
		return clientweb.Run(ctx, clientweb.Options{
			HostURL: os.Getenv("MOTE_HOST_URL"),
			Token:   os.Getenv("MOTE_HOST_TOKEN"),
			Out:     streams.Stdout,
		})
	default:
		return failure.New(failure.Usage, "unknown role %q (want starter, host, client-cli or client-web)", *role)
	}
}
