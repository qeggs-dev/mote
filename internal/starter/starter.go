// Package starter is mote's launcher shell: it preflights the database, owns
// the temporary token and launches Host and the selected Clients.
package starter

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/auth"
	"github.com/qeggs-dev/mote/internal/childenv"
	"github.com/qeggs-dev/mote/internal/clientcli"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/preflight"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

// Client is a built-in Client module that Starter can launch.
type Client string

const (
	ClientCLI Client = "cli"
	ClientWeb Client = "web"
)

// ParseClients parses the --client value: "cli", "web", "cli,web" or "none".
func ParseClients(raw string) ([]Client, error) {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" || raw == "none" {
		return nil, nil
	}
	var out []Client
	seen := map[Client]bool{}
	for _, part := range strings.Split(raw, ",") {
		name := strings.TrimSpace(part)
		if name == "" {
			continue
		}
		c := Client(name)
		switch c {
		case ClientCLI, ClientWeb:
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		default:
			return nil, failure.New(failure.ClientUnknown, "unknown client %q (want cli, web, cli,web or none)", name)
		}
	}
	return out, nil
}

// Options configures a Starter run.
type Options struct {
	DBPath          string
	Clients         []Client
	Executable      string
	Stdin           io.Reader
	Stdout          io.Writer
	Stderr          io.Writer
	Env             []string
	StartupTimeout  time.Duration
	ShutdownTimeout time.Duration

	// CLIMode selects the CLI interface: "tui" (default interactive prompt)
	// or "ansi" (classic line-oriented mode, no ANSI Escape). Empty derives
	// from the legacy DisableCLIVim field; otherwise the resolved value is
	// passed to the CLI child as MOTE_CLI_MODE.
	CLIMode string

	// Workspace is the explicit --workspace path. Empty means no workspace was
	// chosen: the Host starts with the sandbox pending and asks for consent on
	// the first workspace-scoped tool call (rejecting means no-sandbox mode).
	// An explicit path is resolved to an absolute path and passed to the Host
	// child; clients read the resulting state from /api/v1/status.
	Workspace string

	// DisableCLIVim is the legacy switch kept for existing callers: when
	// CLIMode is empty, true selects ansi mode and also passes MOTE_CLI_VIM=0.
	DisableCLIVim bool

	// Lang is the explicit CLI interface language resolved by the app from
	// --lang/--language or MOTE_CLI_LANG. Empty means no explicit request:
	// the CLI child then reads the Host's stored cli.language setting and
	// falls back to en itself, so the Starter does not set MOTE_CLI_LANG.
	Lang string
}

func (o *Options) withDefaults() error {
	if o.Executable == "" {
		exe, err := os.Executable()
		if err != nil {
			return failure.Wrap(failure.HostStartFailed, err, "locate current executable")
		}
		o.Executable = exe
	}
	if o.Stdin == nil {
		o.Stdin = os.Stdin
	}
	if o.Stdout == nil {
		o.Stdout = os.Stdout
	}
	if o.Stderr == nil {
		o.Stderr = os.Stderr
	}
	if o.Env == nil {
		o.Env = os.Environ()
	}
	if o.StartupTimeout <= 0 {
		o.StartupTimeout = 10 * time.Second
	}
	if o.ShutdownTimeout <= 0 {
		o.ShutdownTimeout = 5 * time.Second
	}
	mode, err := normalizeStarterCLIMode(o.CLIMode, o.DisableCLIVim)
	if err != nil {
		return err
	}
	o.CLIMode = mode
	lang, err := resolveStarterLang(o.Lang, o.Env)
	if err != nil {
		return err
	}
	o.Lang = lang
	// --workspace is optional. It is NOT defaulted to the cwd: with no
	// explicit path the Host starts with the workspace sandbox pending and
	// asks the user for consent before the first workspace-scoped tool call.
	// A relative explicit path is resolved against the starter's cwd.
	if ws := strings.TrimSpace(o.Workspace); ws != "" {
		abs, aerr := filepath.Abs(ws)
		if aerr != nil {
			return failure.New(failure.Usage, "invalid workspace %q: %v", ws, aerr)
		}
		o.Workspace = abs
	}
	return nil
}

// resolveStarterLang applies the same language rules the app uses: a non-empty
// explicit Lang is normalized; otherwise MOTE_CLI_LANG from the starter's
// environment is used; otherwise "" is returned so the CLI child consults the
// Host's saved cli.language setting before defaulting to en. Any duplicate
// spelling is normalized to the canonical locale code.
func resolveStarterLang(lang string, env []string) (string, error) {
	if strings.TrimSpace(lang) != "" {
		code, ok := clientcli.NormalizeLanguage(lang)
		if !ok {
			return "", failure.New(failure.Usage, "invalid CLI language %q; supported locales: %s", lang, clientcli.LanguageList())
		}
		return code, nil
	}
	if value, ok := lookupEnvValue(env, clientcli.LanguageEnvVar); ok && strings.TrimSpace(value) != "" {
		code, valid := clientcli.NormalizeLanguage(value)
		if !valid {
			return "", failure.New(failure.Usage, "invalid %s %q; supported locales: %s", clientcli.LanguageEnvVar, value, clientcli.LanguageList())
		}
		return code, nil
	}
	return "", nil
}

// normalizeStarterCLIMode validates CLIMode and maps the legacy DisableCLIVim
// bool onto the new mode when CLIMode was left empty. An explicit CLIMode wins.
func normalizeStarterCLIMode(mode string, disableLegacy bool) (string, error) {
	if strings.TrimSpace(mode) == "" {
		if disableLegacy {
			return "ansi", nil
		}
		return "tui", nil
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "ansi":
		return "ansi", nil
	case "tui":
		return "tui", nil
	}
	return "", failure.New(failure.Usage, "invalid CLI mode %q (want tui or ansi)", mode)
}

type readyResult struct {
	msg wire.ReadyMessage
	err error
}

type hostProcess struct {
	cmd     *exec.Cmd
	url     string
	stderr  *switchWriter
	done    chan error
	exited  bool
	exitErr error
}

type clientProcess struct {
	kind Client
	cmd  *exec.Cmd
}

type clientResult struct {
	proc *clientProcess
	err  error
}

// Run preflights the database, starts an exclusively owning Host, hands the
// temporary token and loopback URL to each selected Client through the child
// environment, and supervises the process group until cleanup is complete.
func Run(ctx context.Context, opts Options) error {
	if err := opts.withDefaults(); err != nil {
		return err
	}
	report, err := preflight.Inspect(opts.DBPath)
	if err != nil {
		return err
	}
	token, err := auth.GenerateToken()
	if err != nil {
		return failure.Wrap(failure.Internal, err, "create host instance token")
	}

	hp, err := startHost(ctx, opts, report.Path, token)
	if err != nil {
		return err
	}

	clientEnv := clientEnvironmentWithLang(opts.Env, hp.url, token, opts.CLIMode, opts.Lang)
	procs := make([]*clientProcess, 0, len(opts.Clients))
	events := make(chan clientResult, len(opts.Clients))
	for _, kind := range opts.Clients {
		cp, err := startClient(opts, kind, clientEnv)
		if err != nil {
			killClients(procs)
			drainEvents(events, len(procs), 3*time.Second)
			_ = shutdownHost(hp, token, opts.ShutdownTimeout)
			return err
		}
		procs = append(procs, cp)
		go func(cp *clientProcess) { events <- clientResult{proc: cp, err: cp.cmd.Wait()} }(cp)
	}

	if len(procs) == 0 {
		select {
		case <-ctx.Done():
			return shutdownHost(hp, token, opts.ShutdownTimeout)
		case waitErr := <-hp.done:
			hp.exited = true
			hp.exitErr = waitErr
			if waitErr != nil {
				return failure.Wrap(failure.HostExited, waitErr, "host exited unexpectedly")
			}
			return failure.New(failure.HostExited, "host exited unexpectedly")
		}
	}

	remaining := len(procs)
	var firstClientErr error
	for remaining > 0 {
		select {
		case <-ctx.Done():
			killClients(procs)
			drainEvents(events, remaining, 3*time.Second)
			_ = shutdownHost(hp, token, opts.ShutdownTimeout)
			return nil
		case waitErr := <-hp.done:
			hp.exited = true
			hp.exitErr = waitErr
			killClients(procs)
			drainEvents(events, remaining, 3*time.Second)
			if waitErr != nil {
				return failure.Wrap(failure.HostExited, waitErr, "host exited before clients finished")
			}
			// A clean Host exit (for example an explicit client /quit asked
			// the Host to shut down) ends the instance gracefully.
			return nil
		case res := <-events:
			remaining--
			if res.err != nil && firstClientErr == nil {
				firstClientErr = clientFailure(res.proc.kind, res.err)
				killClients(procs)
			}
		}
	}
	if firstClientErr != nil {
		_ = shutdownHost(hp, token, opts.ShutdownTimeout)
		return firstClientErr
	}
	return shutdownHost(hp, token, opts.ShutdownTimeout)
}

// clientEnvironment is the legacy helper for callers that only know the old
// bool switch. It maps false -> tui and true -> ansi and still sets
// MOTE_CLI_VIM for compatibility while also setting MOTE_CLI_MODE.
func clientEnvironment(base []string, hostURL, token string, disableCLIVim bool) []string {
	mode := "tui"
	if disableCLIVim {
		mode = "ansi"
	}
	return clientEnvironmentMode(base, hostURL, token, mode)
}

// clientEnvironmentMode is the environment handed to every selected Client
// when the caller has no explicit CLI language (the child then reads the
// Host's saved cli.language setting, defaulting to en).
func clientEnvironmentMode(base []string, hostURL, token, mode string) []string {
	return clientEnvironmentWithLang(base, hostURL, token, mode, "")
}

// clientEnvironmentWithLang is the environment handed to every selected
// Client. MOTE_CLI_MODE is the authoritative mode (tui|ansi); MOTE_CLI_VIM
// remains as the legacy spelling (1 for tui, 0 for ansi). An explicit CLI
// language is forwarded as MOTE_CLI_LANG; when lang is empty the variable is
// omitted so the CLI can use the Host's saved cli.language setting. The token
// never appears in argv.
func clientEnvironmentWithLang(base []string, hostURL, token, mode, lang string) []string {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "ansi" {
		mode = "tui"
	}
	cliVim := "1"
	if mode == "ansi" {
		cliVim = "0"
	}
	overrides := map[string]string{
		"MOTE_HOST_URL":   hostURL,
		"MOTE_HOST_TOKEN": token,
		"MOTE_CLI_MODE":   mode,
		"MOTE_CLI_VIM":    cliVim,
	}
	if strings.TrimSpace(lang) != "" {
		overrides[clientcli.LanguageEnvVar] = lang
	}
	return childenv.Sanitized(base, overrides)
}

// The host's context-budget overrides use MOTE_* names, so childenv would
// normally strip them as inherited internal state. The starter explicitly
// forwards only these two allow-listed operator overrides to the Host;
// Clients never need them.
var hostBudgetEnvNames = []string{"MOTE_CONTEXT_LIMIT_TOKENS", "MOTE_COMPACT_AFTER_TOKENS", "MOTE_TASK_MAX_CONCURRENCY", "MOTE_TASK_MAX_QUEUED"}

func hostEnvironment(base []string, token string) []string {
	overrides := map[string]string{"MOTE_HOST_TOKEN": token}
	for _, key := range hostBudgetEnvNames {
		if value, ok := lookupEnvValue(base, key); ok {
			overrides[key] = value
		}
	}
	return childenv.Sanitized(base, overrides)
}

func lookupEnvValue(environ []string, key string) (string, bool) {
	for i := len(environ) - 1; i >= 0; i-- {
		name, value, ok := strings.Cut(environ[i], "=")
		if ok && strings.EqualFold(name, key) {
			return value, true
		}
	}
	return "", false
}

func clientFailure(kind Client, err error) error {
	if exitErr, ok := err.(*exec.ExitError); ok {
		return failure.New(failure.ClientFailed, "%s client exited with code %d", kind, exitErr.ExitCode())
	}
	return failure.Wrap(failure.ClientFailed, err, "%s client failed", kind)
}

// hostCommandArgs builds the Host child argv. The Host receives the resolved
// absolute workspace directory so every client sees the same boundary in
// /api/v1/status.
func hostCommandArgs(opts Options, dbPath string) []string {
	args := []string{"--role", "host", "--db", dbPath}
	if strings.TrimSpace(opts.Workspace) != "" {
		args = append(args, "--workspace", opts.Workspace)
	}
	return args
}

func startHost(ctx context.Context, opts Options, dbPath, token string) (*hostProcess, error) {
	cmd := exec.Command(opts.Executable, hostCommandArgs(opts, dbPath)...)
	cmd.Env = hostEnvironment(opts.Env, token)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, failure.Wrap(failure.HostStartFailed, err, "capture host stdout")
	}
	sw := newSwitchWriter(64 * 1024)
	cmd.Stderr = sw
	if err := cmd.Start(); err != nil {
		return nil, failure.Wrap(failure.HostStartFailed, err, "start host process")
	}

	readyCh := make(chan readyResult, 1)
	go func() {
		br := bufio.NewReader(stdout)
		line, readErr := br.ReadBytes('\n')
		if readErr != nil {
			readyCh <- readyResult{err: readErr}
			return
		}
		var msg wire.ReadyMessage
		if err := json.Unmarshal(bytes.TrimSpace(line), &msg); err != nil {
			readyCh <- readyResult{err: fmt.Errorf("decode ready line %q: %w", strings.TrimSpace(string(line)), err)}
			return
		}
		readyCh <- readyResult{msg: msg}
		_, _ = io.Copy(io.Discard, br)
	}()

	timer := time.NewTimer(opts.StartupTimeout)
	defer timer.Stop()
	select {
	case <-timer.C:
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, failure.New(failure.HostTimeout, "host did not report ready within %s", opts.StartupTimeout)
	case rr := <-readyCh:
		if rr.err != nil {
			waitErr := cmd.Wait()
			if parsed, ok := failure.ParseJSON(sw.Captured()); ok {
				return nil, parsed
			}
			captured := strings.TrimSpace(string(sw.Captured()))
			if len(captured) > 500 {
				captured = captured[:500]
			}
			if captured != "" {
				return nil, failure.New(failure.HostStartFailed, "host exited before ready: %v (%v): %s", rr.err, waitErr, captured)
			}
			return nil, failure.New(failure.HostStartFailed, "host exited before ready: %v (%v)", rr.err, waitErr)
		}
		if rr.msg.Type != "ready" || rr.msg.URL == "" {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return nil, failure.New(failure.HostStartFailed, "invalid ready message from host")
		}
		if err := validateLoopbackURL(rr.msg.URL); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return nil, err
		}
		hp := &hostProcess{cmd: cmd, url: rr.msg.URL, stderr: sw, done: make(chan error, 1)}
		go func() { hp.done <- cmd.Wait() }()
		vctx, cancel := context.WithTimeout(ctx, opts.StartupTimeout)
		ver, verr := apiclient.New(rr.msg.URL, token).Version(vctx)
		cancel()
		if verr != nil {
			_ = hp.cmd.Process.Kill()
			<-hp.done
			return nil, failure.Wrap(failure.HostStartFailed, verr, "host did not answer /version")
		}
		if verr := version.Compatible(ver.Protocol, version.Current); verr != nil {
			_ = hp.cmd.Process.Kill()
			<-hp.done
			return nil, failure.New(failure.ProtocolIncompatible, "%v", verr)
		}
		sw.PassTo(opts.Stderr)
		return hp, nil
	}
}

func validateLoopbackURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return failure.New(failure.HostStartFailed, "host reported invalid URL %q", raw)
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return failure.New(failure.HostStartFailed, "host reported non-loopback URL %q", raw)
	}
	if u.Port() == "" {
		return failure.New(failure.HostStartFailed, "host reported URL without a port: %q", raw)
	}
	return nil
}

func startClient(opts Options, kind Client, env []string) (*clientProcess, error) {
	role := ""
	switch kind {
	case ClientCLI:
		role = "client-cli"
	case ClientWeb:
		role = "client-web"
	default:
		return nil, failure.New(failure.ClientUnknown, "unknown client %q", kind)
	}
	cmd := exec.Command(opts.Executable, "--role", role)
	cmd.Env = env
	cmd.Stdout = opts.Stdout
	cmd.Stderr = opts.Stderr
	if kind == ClientCLI {
		cmd.Stdin = opts.Stdin
	}
	if err := cmd.Start(); err != nil {
		return nil, failure.Wrap(failure.ClientNotFound, err, "start %s client", kind)
	}
	return &clientProcess{kind: kind, cmd: cmd}, nil
}

func killClients(procs []*clientProcess) {
	for _, p := range procs {
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
	}
}

func drainEvents(events chan clientResult, expected int, timeout time.Duration) {
	if expected <= 0 {
		return
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for i := 0; i < expected; i++ {
		select {
		case <-events:
		case <-deadline.C:
			return
		}
	}
}

func shutdownHost(hp *hostProcess, token string, timeout time.Duration) error {
	if hp.exited {
		if hp.exitErr != nil {
			return failure.Wrap(failure.HostExited, hp.exitErr, "host exited with error")
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	requestErr := apiclient.New(hp.url, token).Shutdown(ctx)
	cancel()
	if requestErr != nil {
		select {
		case waitErr := <-hp.done:
			hp.exited = true
			hp.exitErr = waitErr
			if waitErr == nil {
				return nil
			}
			return failure.Wrap(failure.HostExited, waitErr, "host exited with error")
		default:
		}
		// A client /quit may have already asked the Host to stop, so the
		// shutdown request can race with the Host closing its listener.
		// Give it a brief grace period to finish cleanly before killing it.
		grace := time.NewTimer(min(timeout, time.Second))
		select {
		case waitErr := <-hp.done:
			hp.exited = true
			hp.exitErr = waitErr
			if waitErr == nil {
				return nil
			}
			return failure.Wrap(failure.HostExited, waitErr, "host exited with error")
		case <-grace.C:
		}
		_ = hp.cmd.Process.Kill()
		<-hp.done
		hp.exited = true
		return failure.Wrap(failure.HostShutdownFailed, requestErr, "request host shutdown")
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case waitErr := <-hp.done:
		hp.exited = true
		hp.exitErr = waitErr
		if waitErr != nil {
			return failure.Wrap(failure.HostExited, waitErr, "host exited with error")
		}
		return nil
	case <-timer.C:
		_ = hp.cmd.Process.Kill()
		<-hp.done
		hp.exited = true
		return failure.New(failure.HostShutdownFailed, "host did not exit within %s", timeout)
	}
}
