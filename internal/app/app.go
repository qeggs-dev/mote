// Package app dispatches the single mote executable into its role modules.
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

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
  --version       Print application and protocol versions
  -h, --help      Show this help

Starter preflights the database, generates a temporary Host token, starts Host
and passes its loopback URL and token to Clients through environment variables.
`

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
			DBPath:  *dbPath,
			Clients: clients,
			Stdin:   streams.Stdin,
			Stdout:  streams.Stdout,
			Stderr:  streams.Stderr,
			Env:     os.Environ(),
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
