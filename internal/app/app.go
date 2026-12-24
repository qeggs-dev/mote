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
  --client LIST   Clients to start: cli, web, cli,web, or none (default "cli")
  --role ROLE     Module to load: starter (default), host, client-cli, client-web
  --cli-vim BOOL  conversational prompt with normal/insert modal editing on TTYs
                  (default true); --cli-vim=false keeps the classic line mode.
                  Pipes and tests always use line mode.
  --version       Print application and protocol versions
  -h, --help      Show this help

Interactive prompt (TTY, default):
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
  Full keymap and details: docs/cli.md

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
	clientList := fs.String("client", "cli", "clients to launch")
	showVersion := fs.Bool("version", false, "print version")
	cliVim := fs.Bool("cli-vim", true, "interactive conversational prompt with normal/insert modal editing (false = classic line mode)")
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
		return starter.Run(ctx, starter.Options{
			DBPath:        *dbPath,
			Clients:       clients,
			Stdin:         streams.Stdin,
			Stdout:        streams.Stdout,
			Stderr:        streams.Stderr,
			Env:           os.Environ(),
			DisableCLIVim: !*cliVim,
		})
	case "host":
		return host.Run(ctx, host.Options{
			DBPath: *dbPath,
			Token:  os.Getenv("MOTE_HOST_TOKEN"),
			Stdout: streams.Stdout,
			Stderr: streams.Stderr,
		})
	case "client-cli":
		return clientcli.Run(ctx, clientcli.Options{
			HostURL: os.Getenv("MOTE_HOST_URL"),
			Token:   os.Getenv("MOTE_HOST_TOKEN"),
			In:      streams.Stdin,
			Out:     streams.Stdout,
			Err:     streams.Stderr,
			Classic: !*cliVim || !cliVimFromEnv(os.Getenv("MOTE_CLI_VIM")),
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
