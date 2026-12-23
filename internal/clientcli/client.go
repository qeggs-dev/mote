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

	// Show whether the endpoint is ready without ever printing the API key.
	// Only a lost Host aborts startup here; other config errors are warnings so
	// the user can still use /config, /status or /help.
	cfg, cfgErr := api.GetConfig(ctx)
	switch {
	case cfgErr == nil:
		printConfigSummary(opts.Out, cfg)
	case ctx.Err() != nil:
		return nil
	case failure.CodeOf(cfgErr) == failure.HostUnreachable:
		return cfgErr
	default:
		fmt.Fprintf(opts.Err, "warning: could not read LLM config: %v\n", cfgErr)
	}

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
				quit, err := r.command(line)
				if err != nil {
					if ctx.Err() != nil {
						return nil
					}
					fmt.Fprintf(opts.Err, "error: %v\n", err)
				} else if quit {
					return nil
				}
				continue
			}
			quit, err := r.chat(line)
			if err != nil {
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

// printConfigSummary prints one friendly configuration line without secrets.
func printConfigSummary(w io.Writer, cfg wire.ConfigResponse) {
	baseURL := oneLine(cfg.BaseURL)
	model := oneLine(cfg.Model)
	if baseURL == "" || model == "" {
		fmt.Fprintln(w, "config: model not configured; run /config set URL MODEL [KEY] to configure an endpoint.")
		return
	}
	fmt.Fprintf(w, "config: model %s configured (base_url: %s, api_key_set: %t)\n", model, baseURL, cfg.APIKeySet)
	if !cfg.APIKeySet {
		fmt.Fprintln(w, "hint: api_key_set is false; run /config set api_key VALUE if your endpoint requires a key.")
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
