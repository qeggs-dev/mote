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
	lang := ""
	fs.StringVar(&lang, "lang", "", "CLI interface language code (default en; also reads MOTE_CLI_LANG)")
	fs.StringVar(&lang, "language", "", "alias for --lang")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			helpLang := clientcli.DefaultLanguage
			if value, ok := flagValue(fs, "lang", "language"); ok {
				if code, valid := clientcli.NormalizeLanguage(value); valid {
					helpLang = code
				}
			} else if code, rerr := clientcli.RequestedLanguage("", false, os.Getenv(clientcli.LanguageEnvVar)); rerr == nil && code != "" {
				helpLang = code
			}
			fmt.Fprint(streams.Stdout, clientcli.UsageText(helpLang))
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
	cliModeSet, cliVimSet, langSet := false, false, false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "cli-mode":
			cliModeSet = true
		case "cli-vim":
			cliVimSet = true
		case "lang", "language":
			langSet = true
		}
	})
	// Validate an explicit --lang even for roles that do not use a CLI
	// language, so an unsupported value is always a clear usage error listing
	// the supported locales. The environment is validated in the CLI paths
	// below (like MOTE_CLI_MODE, --version/--role host ignore it).
	if langSet {
		if _, lerr := clientcli.RequestedLanguage(lang, true, ""); lerr != nil {
			return lerr
		}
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
		mode, err := resolveCLIMode(*cliMode, cliModeSet, *cliVim, cliVimSet, os.Getenv("MOTE_CLI_MODE"), os.Getenv("MOTE_CLI_VIM"))
		if err != nil {
			return err
		}
		langPref, err := clientcli.RequestedLanguage(lang, langSet, os.Getenv(clientcli.LanguageEnvVar))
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
			Lang:          langPref,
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
		langPref, err := clientcli.RequestedLanguage(lang, langSet, os.Getenv(clientcli.LanguageEnvVar))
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
			Lang:    langPref,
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

// flagValue returns the final value of the first explicitly set flag among
// names (they share one variable for --lang/--language).
func flagValue(fs *flag.FlagSet, names ...string) (string, bool) {
	want := make(map[string]bool, len(names))
	for _, name := range names {
		want[name] = true
	}
	found, value := false, ""
	fs.Visit(func(f *flag.Flag) {
		if want[f.Name] {
			found = true
			value = f.Value.String()
		}
	})
	return value, found
}
