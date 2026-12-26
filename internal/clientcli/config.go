package clientcli

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/wire"
)

// errConfigUnterminatedQuote reports a value whose double quote was left open.
var errConfigUnterminatedQuote = errors.New("unterminated quote in config arguments")

// splitConfigArgs tokenizes the argument tail of a /config command. Plain
// whitespace separates arguments; double quotes group text containing spaces
// and a backslash escapes the next character. Inside or outside quotes the
// escapes \n, \t and \r produce a newline, tab and carriage return so a
// long or multi-line system_prompt can be typed on one command line. A quoted
// empty string ("") is a real empty argument and clears fields such as
// system_prompt or reasoning_effort.
//
// Single quotes are ordinary characters: values such as "don't" are typed
// inside double quotes or escaped as don't. An unterminated quote or a
// trailing backslash is an error.
func splitConfigArgs(s string) ([]string, error) {
	var args []string
	var cur strings.Builder
	started := false
	inQuote := false
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\\' {
			if i+1 >= len(runes) {
				return nil, errConfigUnterminatedQuote
			}
			i++
			cur.WriteRune(configEscape(runes[i]))
			started = true
			continue
		}
		if r == '"' {
			inQuote = !inQuote
			started = true
			continue
		}
		if !inQuote && (r == ' ' || r == '\t' || r == '\n' || r == '\r') {
			if started {
				args = append(args, cur.String())
				cur.Reset()
				started = false
			}
			continue
		}
		cur.WriteRune(r)
		started = true
	}
	if inQuote {
		return nil, errConfigUnterminatedQuote
	}
	if started {
		args = append(args, cur.String())
	}
	return args, nil
}

// configEscape maps the two-character escape sequences accepted by
// splitConfigArgs. Any other escaped character stands for itself.
func configEscape(r rune) rune {
	switch r {
	case 'n':
		return '\n'
	case 't':
		return '\t'
	case 'r':
		return '\r'
	}
	return r
}

// safeConfigText turns a provider-supplied or user-supplied value into one
// terminal-safe display line (no ESC/control characters, newlines collapsed).
func safeConfigText(s string) string {
	return strings.Join(strings.Fields(sanitizeDisplayLine(s)), " ")
}

// configValueOrNone renders an empty technical field as (none).
func configValueOrNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(none)"
	}
	return safeConfigText(s)
}

// getConfig reads the config and maps the Host's locked error (423) to a
// localized hint telling the user how to unlock.
func (r *repl) getConfig() (wire.ConfigResponse, error) {
	cfg, err := r.api.GetConfig(r.ctx)
	if err != nil {
		return cfg, r.configError(err)
	}
	return cfg, nil
}

// configError maps a locked Host response to the localized unlock hint while
// leaving every other Host error untouched.
func (r *repl) configError(err error) error {
	if err == nil {
		return nil
	}
	if failure.CodeOf(err) == failure.Locked {
		return failure.New(failure.Locked, "%s", r.t("cmd.config.hostLocked"))
	}
	return err
}

// refreshStreaming re-reads just enough of the config to keep repl.streaming
// in sync after a provider command switches the active profile. It is
// best-effort: the command that changed the Host has already succeeded.
func (r *repl) refreshStreaming() {
	if r.api == nil {
		return
	}
	if cfg, err := r.api.GetConfig(r.ctx); err == nil {
		r.streaming = cfg.Streaming
	}
}

// config dispatches the /config command family shared by the classic line
// client, ANSI mode and the TUI's :config mapping.
func (r *repl) config(rest string) error {
	args, err := splitConfigArgs(rest)
	if err != nil {
		return failure.New(failure.Usage, "%s", r.t("cmd.config.unterminatedQuote"))
	}
	if len(args) == 0 || strings.EqualFold(args[0], "show") {
		if len(args) > 1 {
			return failure.New(failure.Usage, "%s", r.t("cmd.configUsage"))
		}
		cfg, err := r.getConfig()
		if err != nil {
			return err
		}
		printConfig(r.lang, r.out, cfg)
		return nil
	}
	switch strings.ToLower(args[0]) {
	case "set":
		return r.configSet(args[1:])
	case "models":
		return r.configModels(args[1:])
	case "provider":
		return r.configProvider(args[1:])
	case "lock":
		return r.configLock(args[1:])
	case "unlock":
		return r.configUnlock(args[1:])
	case "password":
		return r.configPassword(args[1:])
	default:
		return failure.New(failure.Usage, "%s", r.t("cmd.configUsage"))
	}
}

// configSet implements both /config set FIELD VALUE and the legacy
// /config set URL MODEL [KEY] shortcut. Every non-language update sends the
// active endpoint along with the changed field because PUT /api/v1/config
// validates base_url and model together (and applies the rest to the active
// provider). A language-only update keeps its original host-accepted shape.
func (r *repl) configSet(args []string) error {
	if len(args) == 0 {
		return failure.New(failure.Usage, "%s", r.t("cmd.config.missingFields", r.t("cmd.configUsage")))
	}
	cur, err := r.getConfig()
	if err != nil {
		return err
	}
	change := wire.ConfigUpdateRequest{BaseURL: cur.BaseURL, Model: cur.Model}
	secret := ""
	languageOnly := false
	if isConfigField(args[0]) {
		name := strings.ToLower(args[0])
		if len(args) < 2 {
			return failure.New(failure.Usage, "%s", r.t("cmd.config.missingValue", name, name))
		}
		if len(args) > 2 {
			return failure.New(failure.Usage, "%s", r.t("cmd.config.extraArgs", name))
		}
		value := args[1]
		switch name {
		case "base_url":
			change.BaseURL = value
		case "model":
			change.Model = value
		case "api_key":
			change.APIKey = value
			secret = value
		case "protocol":
			change.Protocol = value
		case "provider_name":
			change.ProviderName = &value
		case "reasoning_effort":
			change.ReasoningEffort = &value
		case "system_prompt":
			change.SystemPrompt = &value
		case "context_limit_tokens", "compact_after_tokens", "keep_recent_messages":
			n, convErr := strconv.Atoi(strings.TrimSpace(value))
			if convErr != nil {
				return failure.New(failure.Usage, "%s", r.t("cmd.config.invalidNumber", name, value))
			}
			switch name {
			case "context_limit_tokens":
				change.ContextLimitTokens = &n
			case "compact_after_tokens":
				change.CompactAfterTokens = &n
			default:
				change.KeepRecentMessages = &n
			}
		case "send_reasoning", "streaming":
			flag, parseErr := parseConfigBool(value)
			if !parseErr {
				return failure.New(failure.Usage, "%s", r.t("cmd.config.invalidBool", name))
			}
			if name == "send_reasoning" {
				change.SendReasoning = &flag
			} else {
				change.Streaming = &flag
			}
		case "language":
			code, valid := NormalizeLanguage(value)
			if !valid {
				return failure.New(failure.Usage, "%s", r.t("cmd.config.invalidLanguage", value, LanguageList()))
			}
			change = wire.ConfigUpdateRequest{CLILanguage: &code}
			languageOnly = true
		}
	} else if len(args) == 2 || len(args) == 3 {
		change.BaseURL, change.Model = args[0], args[1]
		if len(args) == 3 {
			change.APIKey = args[2]
			secret = args[2]
		}
	} else if len(args) == 1 {
		return failure.New(failure.Usage, "%s", r.t("cmd.config.missingModel"))
	} else {
		return failure.New(failure.Usage, "%s", r.t("cmd.configUsage"))
	}
	if !languageOnly && (change.BaseURL == "" || change.Model == "") {
		missing := "base_url"
		if change.BaseURL != "" {
			missing = "model"
		}
		return failure.New(failure.Usage, "%s", r.t("cmd.config.missingField", missing))
	}
	cfg, err := r.api.UpdateConfig(r.ctx, change)
	if err != nil {
		return redactSecrets(r.configError(err), secret)
	}
	r.streaming = cfg.Streaming
	printConfig(r.lang, r.out, cfg)
	return nil
}

// parseConfigBool accepts the boolean spellings the CLI has always accepted
// (strconv.ParseBool: true/false, 1/0, t/f and their upper-case forms), with
// surrounding whitespace ignored.
func parseConfigBool(s string) (bool, bool) {
	v, err := strconv.ParseBool(strings.TrimSpace(s))
	if err != nil {
		return false, false
	}
	return v, true
}

func isConfigField(s string) bool {
	switch strings.ToLower(s) {
	case "provider_name", "protocol", "base_url", "model", "api_key",
		"reasoning_effort", "system_prompt", "context_limit_tokens",
		"compact_after_tokens", "keep_recent_messages", "send_reasoning",
		"streaming", "language":
		return true
	}
	return false
}

// redactSecret defensively keeps a submitted secret out of error text even
// when a Host or proxy echoes the request body back in its error message.
func redactSecret(err error, secret string) error {
	return redactSecrets(err, secret)
}

// redactSecrets replaces every non-empty secret in an error's message with
// [redacted], preserving the failure code. It returns the input unchanged when
// no secret appears.
func redactSecrets(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	fe := failure.As(err)
	if fe == nil {
		return err
	}
	// Replace longer secrets first so a short secret that is a prefix/substring
	// of a longer one cannot leave the remainder of the longer secret visible.
	ordered := make([]string, 0, len(secrets))
	for _, s := range secrets {
		if s != "" {
			ordered = append(ordered, s)
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool { return len(ordered[i]) > len(ordered[j]) })
	msg := fe.Message
	changed := false
	for _, secret := range ordered {
		if !strings.Contains(msg, secret) {
			continue
		}
		msg = strings.ReplaceAll(msg, secret, "[redacted]")
		changed = true
	}
	if !changed {
		return err
	}
	return failure.New(fe.Code, "%s", msg)
}

// printConfig renders the active configuration, the global settings and the
// complete provider list. API keys and passwords are never present in the
// response; only their *_set booleans are shown.
func printConfig(lang string, w io.Writer, cfg wire.ConfigResponse) {
	fmt.Fprintf(w, translate(lang, "cmd.config.print"),
		safeConfigText(cfg.BaseURL), safeConfigText(cfg.Model), cfg.APIKeySet, cfg.Streaming, languageOrDefault(cfg.CLILanguage))
	activeID, activeName := activeProviderIdentity(cfg)
	fmt.Fprintf(w, "provider_id: %s\n", configValueOrNone(activeID))
	fmt.Fprintf(w, "provider_name: %s\n", configValueOrNone(activeName))
	fmt.Fprintf(w, "protocol: %s\n", configValueOrNone(cfg.Protocol))
	fmt.Fprintf(w, "reasoning_effort: %s\n", configValueOrNone(cfg.ReasoningEffort))
	fmt.Fprintf(w, "system_prompt: %s\n", strconv.Quote(cfg.SystemPrompt))
	fmt.Fprintf(w, "context_limit_tokens: %d\n", cfg.ContextLimitTokens)
	fmt.Fprintf(w, "compact_after_tokens: %d\n", cfg.CompactAfterTokens)
	fmt.Fprintf(w, "keep_recent_messages: %d\n", cfg.KeepRecentMessages)
	fmt.Fprintf(w, "send_reasoning: %t\n", cfg.SendReasoning)
	fmt.Fprintf(w, "password_set: %t\n", cfg.PasswordSet)
	printProviderList(w, cfg.Providers, cfg.ActiveProviderID)
}

// activeProviderIdentity returns the active provider's id and name, falling
// back to an Active flag when older/alternate responses only set the bool.
func activeProviderIdentity(cfg wire.ConfigResponse) (id, name string) {
	id = cfg.ActiveProviderID
	for _, p := range cfg.Providers {
		if p.ID != "" && p.ID == id {
			return id, p.Name
		}
	}
	if id == "" {
		for _, p := range cfg.Providers {
			if p.Active {
				return p.ID, p.Name
			}
		}
	}
	return id, ""
}

// printProviderList prints the redacted provider profiles, one per line.
// Every required field is labelled: id, name, protocol, base_url, model,
// api_key_set and active (plus reasoning_effort). The active row is marked
// with "*" and active: true.
func printProviderList(w io.Writer, providers []wire.LLMProvider, activeID string) {
	fmt.Fprintln(w, "providers:")
	if len(providers) == 0 {
		fmt.Fprintln(w, "  (none)")
		return
	}
	for _, p := range providers {
		active := p.Active || (activeID != "" && p.ID == activeID)
		if activeID == "" && !p.Active {
			active = p.Active
		}
		marker := " "
		if active {
			marker = "*"
		}
		fmt.Fprintf(w, "  %s id: %s  name: %s  protocol: %s  base_url: %s  model: %s  reasoning_effort: %s  api_key_set: %t  active: %t\n",
			marker, safeConfigText(p.ID), safeConfigText(p.Name), safeConfigText(p.Protocol),
			safeConfigText(p.BaseURL), safeConfigText(p.Model), configValueOrNone(p.ReasoningEffort), p.APIKeySet, active)
	}
}

// configModels asks the Host to list the active provider's model catalog. The
// request carries no API key: an empty APIKey tells the Host to reuse its
// stored key for the matching base_url/protocol. Only model ids are printed.
func (r *repl) configModels(args []string) error {
	if len(args) != 0 {
		return failure.New(failure.Usage, "%s", r.t("cmd.configUsage"))
	}
	cur, err := r.getConfig()
	if err != nil {
		return err
	}
	if cur.BaseURL == "" || cur.Model == "" {
		missing := "base_url"
		if cur.BaseURL != "" {
			missing = "model"
		}
		return failure.New(failure.Usage, "%s", r.t("cmd.config.missingField", missing))
	}
	res, err := r.api.ListModels(r.ctx, wire.ModelListRequest{BaseURL: cur.BaseURL, Protocol: cur.Protocol})
	if err != nil {
		return r.configError(err)
	}
	if len(res.Models) == 0 {
		fmt.Fprintln(r.out, r.t("cmd.config.modelsEmpty"))
		return nil
	}
	fmt.Fprintln(r.out, r.t("cmd.config.modelsHeader", len(res.Models)))
	for _, m := range res.Models {
		fmt.Fprintf(r.out, "  - %s\n", safeConfigText(m))
	}
	return nil
}

// configProvider dispatches provider profile management:
//
//	/config provider [list]
//	/config provider add NAME PROTOCOL URL MODEL [KEY] [--activate]
//	/config provider use NAME|ID
//	/config provider remove NAME|ID
//	/config provider rename NAME|ID NEW_NAME
func (r *repl) configProvider(args []string) error {
	if len(args) == 0 {
		return r.providerList()
	}
	sub, rest := strings.ToLower(args[0]), args[1:]
	switch sub {
	case "list":
		if len(rest) != 0 {
			return failure.New(failure.Usage, "%s", r.t("cmd.config.providerUsage"))
		}
		return r.providerList()
	case "add":
		return r.providerAdd(rest)
	case "use":
		return r.providerUse(rest)
	case "remove":
		return r.providerRemove(rest)
	case "rename":
		return r.providerRename(rest)
	default:
		return failure.New(failure.Usage, "%s", r.t("cmd.config.providerUsage"))
	}
}

func (r *repl) providerList() error {
	res, err := r.api.ListProviders(r.ctx)
	if err != nil {
		return r.configError(err)
	}
	printProviderList(r.out, res.Providers, res.ActiveProviderID)
	return nil
}

// resolveProvider matches a provider reference by exact id (case-insensitive)
// or trim/case-insensitive name. More than one match is an ambiguity error
// listing the candidates so the user can retry with an id.
func (r *repl) resolveProvider(ref string) (wire.LLMProvider, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return wire.LLMProvider{}, failure.New(failure.Usage, "%s", r.t("cmd.config.providerUsage"))
	}
	list, err := r.api.ListProviders(r.ctx)
	if err != nil {
		return wire.LLMProvider{}, r.configError(err)
	}
	var matches []wire.LLMProvider
	for _, p := range list.Providers {
		if strings.EqualFold(strings.TrimSpace(p.ID), ref) || strings.EqualFold(strings.TrimSpace(p.Name), ref) {
			matches = append(matches, p)
		}
	}
	switch len(matches) {
	case 0:
		return wire.LLMProvider{}, failure.New(failure.Usage, "%s", r.t("cmd.config.providerNotFound", safeConfigText(ref)))
	case 1:
		return matches[0], nil
	default:
		labels := make([]string, 0, len(matches))
		for _, p := range matches {
			labels = append(labels, fmt.Sprintf("%s (%s)", safeConfigText(p.Name), safeConfigText(p.ID)))
		}
		return wire.LLMProvider{}, failure.New(failure.Usage, "%s", r.t("cmd.config.providerAmbiguous", safeConfigText(ref), strings.Join(labels, ", ")))
	}
}

func (r *repl) providerAdd(args []string) error {
	activate := false
	var pos []string
	for _, a := range args {
		switch {
		case a == "--activate":
			activate = true
		case strings.HasPrefix(a, "--"):
			return failure.New(failure.Usage, "%s", r.t("cmd.config.providerUsage"))
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) < 4 || len(pos) > 5 {
		return failure.New(failure.Usage, "%s", r.t("cmd.config.providerUsage"))
	}
	in := wire.ProviderRequest{Name: pos[0], Protocol: pos[1], BaseURL: pos[2], Model: pos[3], Activate: activate}
	secret := ""
	if len(pos) == 5 {
		in.APIKey = pos[4]
		secret = pos[4]
	}
	res, err := r.api.CreateProvider(r.ctx, in)
	if err != nil {
		return redactSecrets(r.configError(err), secret)
	}
	fmt.Fprintln(r.out, r.t("cmd.config.providerAdded", safeConfigText(res.Provider.Name), safeConfigText(res.Provider.ID)))
	printProviderList(r.out, res.Providers, res.ActiveProviderID)
	r.refreshStreaming()
	return nil
}

func (r *repl) providerUse(args []string) error {
	if len(args) != 1 {
		return failure.New(failure.Usage, "%s", r.t("cmd.config.providerUsage"))
	}
	p, err := r.resolveProvider(args[0])
	if err != nil {
		return err
	}
	res, err := r.api.ActivateProvider(r.ctx, p.ID)
	if err != nil {
		return r.configError(err)
	}
	fmt.Fprintln(r.out, r.t("cmd.config.providerActive", safeConfigText(res.Provider.Name), safeConfigText(res.Provider.ID)))
	printProviderList(r.out, res.Providers, res.ActiveProviderID)
	r.refreshStreaming()
	return nil
}

func (r *repl) providerRemove(args []string) error {
	if len(args) != 1 {
		return failure.New(failure.Usage, "%s", r.t("cmd.config.providerUsage"))
	}
	p, err := r.resolveProvider(args[0])
	if err != nil {
		return err
	}
	res, err := r.api.DeleteProvider(r.ctx, p.ID)
	if err != nil {
		return r.configError(err)
	}
	fmt.Fprintln(r.out, r.t("cmd.config.providerRemoved", safeConfigText(p.Name)))
	printProviderList(r.out, res.Providers, res.ActiveProviderID)
	r.refreshStreaming()
	return nil
}

func (r *repl) providerRename(args []string) error {
	if len(args) != 2 {
		return failure.New(failure.Usage, "%s", r.t("cmd.config.providerUsage"))
	}
	p, err := r.resolveProvider(args[0])
	if err != nil {
		return err
	}
	// PUT /api/v1/providers/{id} replaces the profile fields wholesale, so the
	// unchanged fields are sent back from the list response (which is already
	// redacted). An empty APIKey preserves the stored key.
	in := wire.ProviderRequest{
		Name:            args[1],
		Protocol:        p.Protocol,
		BaseURL:         p.BaseURL,
		Model:           p.Model,
		ReasoningEffort: p.ReasoningEffort,
	}
	res, err := r.api.UpdateProvider(r.ctx, p.ID, in)
	if err != nil {
		return r.configError(err)
	}
	fmt.Fprintln(r.out, r.t("cmd.config.providerRenamed", safeConfigText(p.Name), safeConfigText(res.Provider.Name)))
	printProviderList(r.out, res.Providers, res.ActiveProviderID)
	r.refreshStreaming()
	return nil
}

// configLock locks the Host (encrypting its database). The Host requires a
// password to have been set first and reports a clear error otherwise.
func (r *repl) configLock(args []string) error {
	if len(args) != 0 {
		return failure.New(failure.Usage, "%s", r.t("cmd.configUsage"))
	}
	if _, err := r.api.Lock(r.ctx); err != nil {
		return r.configError(err)
	}
	fmt.Fprintln(r.out, r.t("cmd.config.locked"))
	return nil
}

// configUnlock unlocks a locked Host with PASSWORD. The attempted password is
// scrubbed from any error text before it is printed. On success the streaming
// flag is refreshed from the now-readable config.
func (r *repl) configUnlock(args []string) error {
	if len(args) != 1 {
		return failure.New(failure.Usage, "%s", r.t("cmd.configUsage"))
	}
	password := args[0]
	if _, err := r.api.Unlock(r.ctx, password); err != nil {
		return redactSecrets(r.configError(err), password)
	}
	fmt.Fprintln(r.out, r.t("cmd.config.unlocked"))
	r.refreshStreaming()
	return nil
}

// configPassword dispatches password management:
//
//	/config password set NEW                  (no password set yet)
//	/config password set CURRENT NEW          (password already set)
//	/config password remove [CURRENT]
func (r *repl) configPassword(args []string) error {
	if len(args) == 0 {
		return failure.New(failure.Usage, "%s", r.t("cmd.config.passwordUsage"))
	}
	switch strings.ToLower(args[0]) {
	case "set":
		return r.configPasswordSet(args[1:])
	case "remove", "unset":
		return r.configPasswordRemove(args[1:])
	default:
		return failure.New(failure.Usage, "%s", r.t("cmd.config.passwordUsage"))
	}
}

func (r *repl) configPasswordSet(args []string) error {
	if len(args) < 1 || len(args) > 2 {
		return failure.New(failure.Usage, "%s", r.t("cmd.config.passwordUsage"))
	}
	cur, err := r.getConfig()
	if err != nil {
		return err
	}
	var in wire.PasswordUpdateRequest
	var secrets []string
	if len(args) == 1 {
		if cur.PasswordSet {
			return failure.New(failure.Usage, "%s", r.t("cmd.config.passwordCurrentRequired"))
		}
		in.NewPassword = args[0]
		secrets = append(secrets, args[0])
	} else {
		if !cur.PasswordSet {
			return failure.New(failure.Usage, "%s", r.t("cmd.config.passwordNotSet"))
		}
		in.CurrentPassword, in.NewPassword = args[0], args[1]
		secrets = append(secrets, args[0], args[1])
	}
	res, err := r.api.UpdatePassword(r.ctx, in)
	if err != nil {
		return redactSecrets(r.configError(err), secrets...)
	}
	if res.PasswordSet {
		fmt.Fprintln(r.out, r.t("cmd.config.passwordSet"))
	} else {
		fmt.Fprintln(r.out, r.t("cmd.config.passwordRemoved"))
	}
	return nil
}

func (r *repl) configPasswordRemove(args []string) error {
	if len(args) > 1 {
		return failure.New(failure.Usage, "%s", r.t("cmd.config.passwordUsage"))
	}
	cur, err := r.getConfig()
	if err != nil {
		return err
	}
	if !cur.PasswordSet {
		return failure.New(failure.Usage, "%s", r.t("cmd.config.passwordNotSet"))
	}
	if len(args) == 0 {
		return failure.New(failure.Usage, "%s", r.t("cmd.config.passwordCurrentRequired"))
	}
	res, err := r.api.UpdatePassword(r.ctx, wire.PasswordUpdateRequest{CurrentPassword: args[0]})
	if err != nil {
		return redactSecrets(r.configError(err), args[0])
	}
	if res.PasswordSet {
		fmt.Fprintln(r.out, r.t("cmd.config.passwordSet"))
	} else {
		fmt.Fprintln(r.out, r.t("cmd.config.passwordRemoved"))
	}
	return nil
}
