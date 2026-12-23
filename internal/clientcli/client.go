// Package clientcli implements mote's built-in terminal Client.
package clientcli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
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
  /status   show Host status
  /version  show Host application and protocol versions
  /help     show this help
  /quit     exit this Client (other Clients keep running)
`

// Run connects to a Host, prints its status and reads commands from In until
// /quit, /exit or EOF. This milestone exposes the Host status only; the agent
// loop is not part of this build yet.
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
	fmt.Fprintln(opts.Out, "Type /help for commands.")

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
			switch strings.ToLower(line) {
			case "/help", "help":
				fmt.Fprint(opts.Out, helpText)
			case "/status", "status":
				st, err := api.Status(ctx)
				if err != nil {
					return err
				}
				fmt.Fprintf(opts.Out, "status: %s\nhost version: %s\nprotocol: %s\nschema version: %d\nhost pid: %d\nstarted at: %s\n", st.Status, st.Version, st.Protocol, st.SchemaVersion, st.PID, st.StartedAt)
			case "/version", "version":
				v, err := api.Version(ctx)
				if err != nil {
					return err
				}
				fmt.Fprintf(opts.Out, "host version: %s\nprotocol: %s\n", v.Version, v.Protocol)
			case "/quit", "/exit", "quit", "exit":
				return nil
			default:
				if strings.HasPrefix(line, "/") {
					fmt.Fprintf(opts.Err, "unknown command: %s (try /help)\n", line)
				} else {
					fmt.Fprintln(opts.Out, "The agent loop is not available in this build; only Host status commands are implemented.")
				}
			}
		}
	}
}
func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
