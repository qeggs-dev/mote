package clientcli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/wire"
)

func parityRun(t *testing.T, srvURL, input string) (string, string) {
	t.Helper()
	t.Setenv(LanguageEnvVar, "")
	out, errOut, err := runCLIForTest(t, Options{HostURL: srvURL, Token: "tok"}, input)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return out, errOut
}

func newParityRepl(srvURL string, streaming bool, lang string) (*repl, *bytes.Buffer) {
	var buf bytes.Buffer
	r := &repl{
		ctx: context.Background(), api: apiclient.New(srvURL, "tok"),
		out: &buf, errOut: &buf, streaming: streaming, lang: lang, sessionPage: 1,
	}
	return r, &buf
}

func configStrPtr(s string) *string { return &s }
func configIntPtr(n int) *int       { return &n }
func configBoolPtr(b bool) *bool    { return &b }

func decodeRecordedBody(t *testing.T, body string, out any) {
	t.Helper()
	if err := json.Unmarshal([]byte(body), out); err != nil {
		t.Fatalf("decode recorded request body %q: %v", body, err)
	}
}

// --- argument tokenizer ----------------------------------------------------

func TestSplitConfigArgsQuotesAndEscapes(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"plain", "a b c", []string{"a", "b", "c"}},
		{"quoted spaces", "system_prompt \"hello world\"", []string{"system_prompt", "hello world"}},
		{"empty quoted clears", "system_prompt \"\"", []string{"system_prompt", ""}},
		{"escapes", "system_prompt \"line1\\nline2\\t\\\"q\\\" \\\\ end\"", []string{"system_prompt", "line1\nline2\t\"q\" \\ end"}},
		{"escaped space outside quotes", "a\\ b c", []string{"a b", "c"}},
		{"adjacent quoted segments", "ab\"cd ef\"gh", []string{"abcd efgh"}},
		{"two quoted args", "\"a b\" \"c d\"", []string{"a b", "c d"}},
		{"single quote is literal", "don't stop", []string{"don't", "stop"}},
		{"unknown escape drops backslash", "a\\qb", []string{"aqb"}},
		{"carriage return escape", "\"a\\rb\"", []string{"a\rb"}},
		{"tabs separate args", "a\tb", []string{"a", "b"}},
		{"only empty quote", "\"\"", []string{""}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := splitConfigArgs(tc.in)
			if err != nil {
				t.Fatalf("splitConfigArgs(%q): %v", tc.in, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("splitConfigArgs(%q) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}
	for _, bad := range []string{"\"abc", "abc\\", "abc \"def", "\"a\\\"", "x \"y\\"} {
		if _, err := splitConfigArgs(bad); err == nil {
			t.Errorf("splitConfigArgs(%q) should fail for an unterminated quote/escape", bad)
		}
	}
}

// --- /config show ----------------------------------------------------------

func TestConfigShowPrintsActiveProviderGlobalsAndProviders(t *testing.T) {
	srv, st := newParityHost(t)
	st.seedParityProvider(wire.LLMProvider{ID: "default", Name: "Default", Protocol: "openai", BaseURL: "https://api.example.test/v1", Model: "gpt-main", ReasoningEffort: "high"}, "sk-show-secret-one", true)
	st.seedParityProvider(wire.LLMProvider{ID: "p_alt", Name: "Claude Backup", Protocol: "anthropic", BaseURL: "https://claude.example.test", Model: "claude-backup", ReasoningEffort: "low"}, "sk-show-secret-two", false)
	st.systemPrompt = "You are a careful assistant.\nNever print secrets."
	st.contextLimit = 200000
	st.compactAfter = 150000
	st.keepRecent = 16
	st.sendReasoning = false
	st.streaming = true
	st.passwordSet = true
	st.cliLanguage = "fr"

	out, errOut := parityRun(t, srv.URL, "/config\n/config show\n/quit\n")
	if errOut != "" {
		t.Fatalf("stderr = %q", errOut)
	}
	for _, want := range []string{
		"base_url: https://api.example.test/v1",
		"model: gpt-main",
		"api_key_set: true",
		"streaming: true",
		"language: fr",
		"provider_id: default",
		"provider_name: Default",
		"protocol: openai",
		"reasoning_effort: high",
		"system_prompt: \"You are a careful assistant.\\nNever print secrets.\"",
		"context_limit_tokens: 200000",
		"compact_after_tokens: 150000",
		"keep_recent_messages: 16",
		"send_reasoning: false",
		"password_set: true",
		"providers:",
		"* id: default  name: Default  protocol: openai  base_url: https://api.example.test/v1  model: gpt-main  reasoning_effort: high  api_key_set: true  active: true",
		"  id: p_alt  name: Claude Backup  protocol: anthropic  base_url: https://claude.example.test  model: claude-backup  reasoning_effort: low  api_key_set: true  active: false",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("/config output missing %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "provider_id: default"); n != 2 {
		t.Errorf("both /config and /config show should print the active provider, got %d occurrences:\n%s", n, out)
	}
	if n := strings.Count(out, "providers:"); n != 2 {
		t.Errorf("both /config forms should print the provider list, got %d occurrences", n)
	}
	for _, secret := range []string{"sk-show-secret-one", "sk-show-secret-two"} {
		if strings.Contains(out+errOut, secret) {
			t.Fatalf("/config leaked an API key %q", secret)
		}
	}
	assertProtectedRequests(t, st.logs(), "tok")

	// No providers at all: show still prints the globals and an explicit empty
	// provider list without inventing a fake provider.
	emptySrv, _ := newParityHost(t)
	emptyOut, emptyErr := parityRun(t, emptySrv.URL, "/config\n/quit\n")
	if emptyErr != "" {
		t.Fatalf("stderr for empty config = %q", emptyErr)
	}
	for _, want := range []string{"provider_id: (none)", "provider_name: (none)", "providers:\n  (none)", "api_key_set: false"} {
		if !strings.Contains(emptyOut, want) {
			t.Errorf("empty /config missing %q:\n%s", want, emptyOut)
		}
	}
}

// --- /config set FIELD VALUE ------------------------------------------------

func TestConfigSetAllSupportedFields(t *testing.T) {
	srv, st := newParityHost(t)
	oldBase, oldModel := "https://old.example.test/v1", "old-model"
	st.seedParityProvider(wire.LLMProvider{ID: "default", Name: "Default", Protocol: "openai", BaseURL: oldBase, Model: oldModel, ReasoningEffort: "low"}, "sk-old-secret", true)
	st.systemPrompt = "old prompt"
	st.contextLimit, st.compactAfter, st.keepRecent = 10000, 8000, 5
	st.sendReasoning, st.streaming, st.cliLanguage = true, true, "en"

	prompt := "You are a \"very\" helpful assistant.\nBe concise.\tThanks"
	promptLine := "/config set system_prompt \"You are a \\\"very\\\" helpful assistant.\\nBe concise.\\tThanks\""
	input := strings.Join([]string{
		"/config set provider_name \"My Provider\"",
		"/config set protocol anthropic",
		"/config set base_url https://new.example.test/v1",
		"/config set model new-model",
		"/config set api_key sk-new-secret",
		"/config set reasoning_effort high",
		promptLine,
		"/config set context_limit_tokens 128000",
		"/config set compact_after_tokens 96000",
		"/config set keep_recent_messages 12",
		"/config set send_reasoning false",
		"/config set streaming 0",
		"/config set streaming 1",
		"/config set language zh_cn",
		"/config set system_prompt \"\"",
		"/config set reasoning_effort \"\"",
		"/config show",
		"/quit",
	}, "\n") + "\n"

	out, errOut := parityRun(t, srv.URL, input)
	if errOut != "" {
		t.Fatalf("stderr = %q\noutput:\n%s", errOut, out)
	}

	ups := st.updatesList()
	want := []wire.ConfigUpdateRequest{
		{BaseURL: oldBase, Model: oldModel, ProviderName: configStrPtr("My Provider")},
		{BaseURL: oldBase, Model: oldModel, Protocol: "anthropic"},
		{BaseURL: "https://new.example.test/v1", Model: oldModel},
		{BaseURL: "https://new.example.test/v1", Model: "new-model"},
		{BaseURL: "https://new.example.test/v1", Model: "new-model", APIKey: "sk-new-secret"},
		{BaseURL: "https://new.example.test/v1", Model: "new-model", ReasoningEffort: configStrPtr("high")},
		{BaseURL: "https://new.example.test/v1", Model: "new-model", SystemPrompt: configStrPtr(prompt)},
		{BaseURL: "https://new.example.test/v1", Model: "new-model", ContextLimitTokens: configIntPtr(128000)},
		{BaseURL: "https://new.example.test/v1", Model: "new-model", CompactAfterTokens: configIntPtr(96000)},
		{BaseURL: "https://new.example.test/v1", Model: "new-model", KeepRecentMessages: configIntPtr(12)},
		{BaseURL: "https://new.example.test/v1", Model: "new-model", SendReasoning: configBoolPtr(false)},
		{BaseURL: "https://new.example.test/v1", Model: "new-model", Streaming: configBoolPtr(false)},
		{BaseURL: "https://new.example.test/v1", Model: "new-model", Streaming: configBoolPtr(true)},
		{CLILanguage: configStrPtr("zh-CN")},
		{BaseURL: "https://new.example.test/v1", Model: "new-model", SystemPrompt: configStrPtr("")},
		{BaseURL: "https://new.example.test/v1", Model: "new-model", ReasoningEffort: configStrPtr("")},
	}
	if len(ups) != len(want) {
		t.Fatalf("config updates = %d, want %d:\n%+v", len(ups), len(want), ups)
	}
	for i := range want {
		if !reflect.DeepEqual(ups[i], want[i]) {
			t.Errorf("update %d = %+v, want %+v", i, ups[i], want[i])
		}
	}

	// Final Host state after all updates.
	st.mu.Lock()
	p := st.providers[0]
	gotState := []any{p.Name, p.Protocol, p.BaseURL, p.Model, p.ReasoningEffort, st.keys["default"], st.systemPrompt, st.contextLimit, st.compactAfter, st.keepRecent, st.sendReasoning, st.streaming, st.cliLanguage, st.activeID}
	st.mu.Unlock()
	wantState := []any{"My Provider", "anthropic", "https://new.example.test/v1", "new-model", "", "sk-new-secret", "", 128000, 96000, 12, false, true, "zh-CN", "default"}
	if !reflect.DeepEqual(gotState, wantState) {
		t.Errorf("final host state = %#v, want %#v", gotState, wantState)
	}
	for _, wantOut := range []string{
		"provider_name: My Provider",
		"protocol: anthropic",
		"base_url: https://new.example.test/v1",
		"model: new-model",
		"reasoning_effort: (none)",
		"system_prompt: \"\"",
		"context_limit_tokens: 128000",
		"compact_after_tokens: 96000",
		"keep_recent_messages: 12",
		"send_reasoning: false",
		"streaming: true",
		"language: zh-CN",
		"* id: default  name: My Provider  protocol: anthropic  base_url: https://new.example.test/v1  model: new-model  reasoning_effort: (none)  api_key_set: true  active: true",
	} {
		if !strings.Contains(out, wantOut) {
			t.Errorf("final show missing %q:\n%s", wantOut, out)
		}
	}
	if strings.Contains(out+errOut, "sk-old-secret") || strings.Contains(out+errOut, "sk-new-secret") {
		t.Fatal("a config API key leaked into CLI output")
	}
	assertProtectedRequests(t, st.logs(), "tok")
	var putSecrets []string
	for _, rec := range st.logs() {
		if rec.Path == "/api/v1/config" && rec.Method == http.MethodPut {
			putSecrets = append(putSecrets, rec.Body)
		}
	}
	if len(putSecrets) != len(want) {
		t.Fatalf("PUT /config bodies = %d, want %d", len(putSecrets), len(want))
	}
	if strings.Count(putSecrets[4], "\"api_key\":\"sk-new-secret\"") != 1 {
		t.Errorf("field-form api_key PUT body missing api_key: %s", putSecrets[4])
	}
	for i, body := range putSecrets {
		if i == 4 || i == 13 {
			continue
		}
		if strings.Contains(body, "\"api_key\"") {
			t.Errorf("PUT %d unexpectedly carried api_key: %s", i, body)
		}
	}
	// The language-only PUT keeps its original shape: empty base_url/model and
	// only the cli_language pointer set.
	var langPut wire.ConfigUpdateRequest
	decodeRecordedBody(t, putSecrets[13], &langPut)
	if langPut.BaseURL != "" || langPut.Model != "" || langPut.CLILanguage == nil || *langPut.CLILanguage != "zh-CN" {
		t.Errorf("language-only PUT shape = %+v body=%s", langPut, putSecrets[13])
	}
	if langPut.ProviderName != nil || langPut.ReasoningEffort != nil || langPut.SystemPrompt != nil || langPut.ContextLimitTokens != nil || langPut.CompactAfterTokens != nil || langPut.KeepRecentMessages != nil || langPut.SendReasoning != nil || langPut.Streaming != nil || langPut.Protocol != "" || langPut.APIKey != "" {
		t.Errorf("language-only PUT carried unrelated fields: %s", putSecrets[13])
	}
}

func TestConfigSetUpdatesReplStreamingAndKeepsCurrentLanguage(t *testing.T) {
	srv, st := newParityHost(t)
	st.seedParityProvider(wire.LLMProvider{ID: "default", Name: "Default", Protocol: "openai", BaseURL: "https://api.example.test/v1", Model: "gpt-main"}, "sk-stream-secret", true)
	st.streaming = true

	r, buf := newParityRepl(srv.URL, true, "en")
	if err := r.config("set streaming 0"); err != nil {
		t.Fatalf("set streaming 0: %v", err)
	}
	if r.streaming {
		t.Fatal("repl.streaming was not updated to false after /config set streaming 0")
	}
	if !strings.Contains(buf.String(), "streaming: false") {
		t.Errorf("update output did not show streaming: false:\n%s", buf.String())
	}

	buf.Reset()
	if err := r.config("set language ja"); err != nil {
		t.Fatalf("set language ja: %v", err)
	}
	if r.lang != "en" {
		t.Errorf("current session language changed to %q; a saved language must only affect the next CLI start", r.lang)
	}
	st.mu.Lock()
	savedLang := st.cliLanguage
	st.mu.Unlock()
	if savedLang != "ja" {
		t.Errorf("host cli_language = %q, want ja", savedLang)
	}
	if !strings.Contains(buf.String(), "language: ja") {
		t.Errorf("/config output after setting language did not show the new value:\n%s", buf.String())
	}

	buf.Reset()
	if err := r.config("set streaming true"); err != nil {
		t.Fatalf("set streaming true: %v", err)
	}
	if !r.streaming {
		t.Fatal("repl.streaming was not updated back to true")
	}
	if strings.Contains(buf.String(), "sk-stream-secret") {
		t.Fatal("streaming output leaked the API key")
	}
}

func TestConfigSetQuotedValuesAndValidationErrors(t *testing.T) {
	srv, st := newParityHost(t)
	st.seedParityProvider(wire.LLMProvider{ID: "default", Name: "Default", Protocol: "openai", BaseURL: "https://api.example.test/v1", Model: "gpt-main"}, "sk-validate-secret", true)

	out, errOut := parityRun(t, srv.URL, strings.Join([]string{
		"/config set system_prompt hello world",
		"/config set system_prompt \"unterminated",
		"/config set streaming maybe",
		"/config set send_reasoning yes",
		"/config set context_limit_tokens 12x",
		"/config set compact_after_tokens 1.5",
		"/config set keep_recent_messages nope",
		"/config set",
		"/config set model",
		"/status",
		"/quit",
	}, "\n")+"\n")
	if len(st.updatesList()) != 0 {
		t.Fatalf("invalid /config set lines reached the Host: %+v", st.updatesList())
	}
	for _, want := range []string{
		"unexpected extra arguments after system_prompt",
		"unterminated double quote",
		"streaming must be true or false",
		"send_reasoning must be true or false",
		"context_limit_tokens must be an integer",
		"compact_after_tokens must be an integer",
		"keep_recent_messages must be an integer",
		"missing fields",
		"missing value for model",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr missing %q:\n%s", want, errOut)
		}
	}
	if !strings.Contains(out, "status: ok") {
		t.Errorf("CLI did not continue after config validation errors:\n%s", out)
	}
	if strings.Contains(out+errOut, "sk-validate-secret") {
		t.Fatal("API key leaked through a validation error")
	}

	// Friendly error code and localized text for a numeric parse failure.
	zhRepl, zhBuf := newParityRepl(srv.URL, true, "zh-CN")
	err := zhRepl.config("set context_limit_tokens nope")
	if failure.CodeOf(err) != failure.Usage {
		t.Fatalf("invalid numeric error code = %q, want usage", failure.CodeOf(err))
	}
	if !strings.Contains(err.Error(), "context_limit_tokens") || !strings.Contains(err.Error(), "整数") {
		t.Errorf("localized numeric error = %q", err.Error())
	}
	_ = zhBuf
}

func TestConfigSetQuotedValuesClearAndLegacyShortcut(t *testing.T) {
	srv, st := newParityHost(t)
	const legacyBase = "https://legacy.example.test/v1"
	st.seedParityProvider(wire.LLMProvider{ID: "default", Name: "Default", Protocol: "openai", BaseURL: legacyBase, Model: "legacy-model"}, "sk-legacy-secret", true)
	st.systemPrompt = "old prompt"
	st.streaming = true

	out, errOut := parityRun(t, srv.URL, strings.Join([]string{
		"/config set system_prompt \"hello world\"",
		"/config set system_prompt \"\"",
		"/config set reasoning_effort \"\"",
		"/config set model \"new model\"",
		"/config set send_reasoning 0",
		"/config set streaming TRUE",
		"/config set base_url \"https://quoted.example.test/v1\"",
		"/config set https://shortcut.example.test/v1 shortcut-model",
		"/config set https://shortcut.example.test/v1 shortcut-model sk-shortcut-secret",
		"/config set onlyurl",
		"/status",
		"/quit",
	}, "\n")+"\n")
	if !strings.Contains(errOut, "missing MODEL") {
		t.Errorf("stderr missing legacy missing MODEL message: %q", errOut)
	}
	if !strings.Contains(out, "status: ok") {
		t.Errorf("CLI did not continue after legacy validation error:\n%s", out)
	}
	ups := st.updatesList()
	if len(ups) != 9 {
		t.Fatalf("config updates = %d, want 9: %+v", len(ups), ups)
	}
	if ups[0].SystemPrompt == nil || *ups[0].SystemPrompt != "hello world" {
		t.Errorf("quoted system_prompt = %+v", ups[0].SystemPrompt)
	}
	if ups[1].SystemPrompt == nil || *ups[1].SystemPrompt != "" {
		t.Errorf("empty quoted system_prompt did not clear: %+v", ups[1].SystemPrompt)
	}
	if ups[2].ReasoningEffort == nil || *ups[2].ReasoningEffort != "" {
		t.Errorf("empty quoted reasoning_effort did not clear: %+v", ups[2].ReasoningEffort)
	}
	if ups[3].Model != "new model" {
		t.Errorf("quoted model = %q", ups[3].Model)
	}
	if ups[4].SendReasoning == nil || *ups[4].SendReasoning {
		t.Errorf("send_reasoning 0 = %+v, want false", ups[4].SendReasoning)
	}
	if ups[5].Streaming == nil || !*ups[5].Streaming {
		t.Errorf("streaming TRUE = %+v, want true", ups[5].Streaming)
	}
	if ups[6].BaseURL != "https://quoted.example.test/v1" {
		t.Errorf("quoted base_url = %q", ups[6].BaseURL)
	}
	if ups[7].BaseURL != "https://shortcut.example.test/v1" || ups[7].Model != "shortcut-model" || ups[7].APIKey != "" {
		t.Errorf("legacy shortcut without key = %+v", ups[7])
	}
	if ups[8].APIKey != "sk-shortcut-secret" {
		t.Errorf("legacy shortcut key = %+v", ups[8])
	}
	st.mu.Lock()
	finalBase, finalModel, finalKey := st.providers[0].BaseURL, st.providers[0].Model, st.keys["default"]
	st.mu.Unlock()
	if finalBase != "https://shortcut.example.test/v1" || finalModel != "shortcut-model" || finalKey != "sk-shortcut-secret" {
		t.Errorf("final state = base %q model %q key %q", finalBase, finalModel, finalKey)
	}
	if strings.Contains(out+errOut, "sk-shortcut-secret") || strings.Contains(out+errOut, "sk-legacy-secret") {
		t.Fatal("an API key leaked into CLI output")
	}
}

func TestConfigSetErrorsRedactQuotedAPIKey(t *testing.T) {
	srv, st := newParityHost(t)
	st.seedParityProvider(wire.LLMProvider{ID: "default", Name: "Default", Protocol: "openai", BaseURL: "https://api.example.test/v1", Model: "gpt-main"}, "sk-start-secret", true)
	st.configUpdateError = "upstream rejected {{key}}"
	const secret = "sk-quoted secret-key"
	out, errOut := parityRun(t, srv.URL, strings.Join([]string{
		"/config set api_key \"" + secret + "\"",
		"/config set https://bad.example.test/v1 m \"" + secret + "\"",
		"/status",
		"/quit",
	}, "\n")+"\n")
	combined := out + errOut
	if strings.Contains(combined, secret) {
		t.Fatal("quoted API key leaked through an update error")
	}
	if strings.Count(errOut, "[redacted]") < 2 {
		t.Errorf("stderr should contain two redacted errors:\n%s", errOut)
	}
	if !strings.Contains(out, "status: ok") {
		t.Errorf("CLI did not continue after redacted config errors:\n%s", out)
	}
	if len(st.updatesList()) != 2 {
		t.Errorf("expected two updates to reach the Host, got %d", len(st.updatesList()))
	}
	assertProtectedRequests(t, st.logs(), "tok")
}

// --- /config models ---------------------------------------------------------

func TestConfigModelsUsesActiveProviderWithoutSendingKey(t *testing.T) {
	srv, st := newParityHost(t)
	const secret = "sk-models-secret"
	st.seedParityProvider(wire.LLMProvider{ID: "default", Name: "Default", Protocol: "anthropic", BaseURL: "https://models.example.test/v1", Model: "model-a"}, secret, true)
	st.models = []string{"model-a", "model-b"}

	out, errOut := parityRun(t, srv.URL, "/config models\n/quit\n")
	if errOut != "" {
		t.Fatalf("stderr = %q", errOut)
	}
	for _, want := range []string{"models (2):", "  - model-a", "  - model-b"} {
		if !strings.Contains(out, want) {
			t.Errorf("models output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out+errOut, secret) {
		t.Fatal("models output leaked the API key")
	}
	calls := st.modelsCalls()
	if len(calls) != 1 {
		t.Fatalf("ListModels calls = %d, want 1", len(calls))
	}
	if calls[0].BaseURL != "https://models.example.test/v1" || calls[0].Protocol != "anthropic" || calls[0].APIKey != "" {
		t.Errorf("ListModels request = %+v, want saved base_url/protocol and empty api_key", calls[0])
	}
	for _, rec := range st.logs() {
		if rec.Path == "/api/v1/config/models" && strings.Contains(rec.Body, secret) {
			t.Fatalf("ListModels request body leaked the stored key: %s", rec.Body)
		}
	}
	assertProtectedRequests(t, st.logs(), "tok")

	// Empty catalog is a successful, explicit message.
	st.models = nil
	out, errOut = parityRun(t, srv.URL, "/config models\n/quit\n")
	if errOut != "" {
		t.Fatalf("stderr for empty models = %q", errOut)
	}
	if !strings.Contains(out, messageFor("en", "cmd.config.modelsEmpty")) {
		t.Errorf("empty catalog output = %q", out)
	}

	// Host failure is shown without the stored key and the CLI keeps going.
	st.models = nil
	st.modelsError = "catalog endpoint failed"
	out, errOut = parityRun(t, srv.URL, "/config models\n/status\n/quit\n")
	if !strings.Contains(errOut, "catalog endpoint failed") {
		t.Errorf("stderr missing Host models error: %q", errOut)
	}
	if !strings.Contains(out, "status: ok") {
		t.Errorf("CLI did not continue after models error:\n%s", out)
	}
	if strings.Contains(out+errOut, secret) {
		t.Fatal("models error leaked the stored API key")
	}

	// Extra arguments are rejected locally without another Host call.
	st.modelsError = ""
	before := len(st.modelsCalls())
	_, errOut = parityRun(t, srv.URL, "/config models extra\n/quit\n")
	if !strings.Contains(errOut, "usage: /config") {
		t.Errorf("models extra args stderr = %q", errOut)
	}
	if len(st.modelsCalls()) != before {
		t.Errorf("models extra args still called ListModels")
	}

	// No configured endpoint: local missing-field error, no models request.
	emptySrv, emptySt := newParityHost(t)
	_, errOut = parityRun(t, emptySrv.URL, "/config models\n/quit\n")
	if !strings.Contains(errOut, "missing base_url") {
		t.Errorf("unconfigured models stderr = %q", errOut)
	}
	if len(emptySt.modelsCalls()) != 0 {
		t.Errorf("unconfigured /config models reached ListModels: %+v", emptySt.modelsCalls())
	}
}

// --- /config provider ... ---------------------------------------------------

func TestConfigProviderListAddUseRenameRemove(t *testing.T) {
	srv, st := newParityHost(t)
	st.seedParityProvider(wire.LLMProvider{ID: "default", Name: "Default", Protocol: "openai", BaseURL: "https://default.example.test/v1", Model: "gpt-default", ReasoningEffort: "low"}, "sk-default-secret", true)

	// list (both "/config provider" and "... list")
	out, errOut := parityRun(t, srv.URL, "/config provider\n/config provider list\n/quit\n")
	if errOut != "" {
		t.Fatalf("stderr = %q", errOut)
	}
	for _, want := range []string{"providers:", "* id: default  name: Default", "api_key_set: true  active: true"} {
		if !strings.Contains(out, want) {
			t.Errorf("provider list missing %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "providers:"); n != 2 {
		t.Errorf("provider list occurrences = %d, want 2", n)
	}
	assertProtectedRequests(t, st.logs(), "tok")

	// add with quoted name, key, and --activate
	out, errOut = parityRun(t, srv.URL, "/config provider add \"Work Claude\" anthropic https://claude.example.test/v1 claude-x sk-add-secret --activate\n/quit\n")
	if errOut != "" {
		t.Fatalf("add stderr = %q", errOut)
	}
	calls := st.providerCalls()
	if len(calls) != 1 {
		t.Fatalf("CreateProvider calls = %d, want 1", len(calls))
	}
	if calls[0] != (wire.ProviderRequest{Name: "Work Claude", Protocol: "anthropic", BaseURL: "https://claude.example.test/v1", Model: "claude-x", APIKey: "sk-add-secret", Activate: true}) {
		t.Errorf("CreateProvider request = %+v", calls[0])
	}
	st.mu.Lock()
	activeAfterAdd := st.activeID
	addedKey := st.keys["p_1"]
	st.mu.Unlock()
	if activeAfterAdd != "p_1" || addedKey != "sk-add-secret" {
		t.Errorf("after add: active=%q key=%q", activeAfterAdd, addedKey)
	}
	for _, want := range []string{
		"added provider Work Claude (p_1)",
		"* id: p_1  name: Work Claude  protocol: anthropic  base_url: https://claude.example.test/v1  model: claude-x  reasoning_effort: (none)  api_key_set: true  active: true",
		"  id: default  name: Default  protocol: openai  base_url: https://default.example.test/v1  model: gpt-default  reasoning_effort: low  api_key_set: true  active: false",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("add output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out+errOut, "sk-add-secret") || strings.Contains(out+errOut, "sk-default-secret") {
		t.Fatal("provider add leaked an API key")
	}

	// add without --activate and without a key: active stays p_1; new provider
	// reports api_key_set: false.
	out, errOut = parityRun(t, srv.URL, "/config provider add Local openai https://local.example.test/v1 local-model\n/quit\n")
	if errOut != "" {
		t.Fatalf("add Local stderr = %q", errOut)
	}
	calls = st.providerCalls()
	last := calls[len(calls)-1]
	if last.Name != "Local" || last.Activate || last.APIKey != "" || last.Protocol != "openai" || last.Model != "local-model" || last.BaseURL != "https://local.example.test/v1" {
		t.Errorf("Local add request = %+v", last)
	}
	st.mu.Lock()
	activeAfterLocal := st.activeID
	st.mu.Unlock()
	if activeAfterLocal != "p_1" {
		t.Errorf("adding without --activate changed active to %q", activeAfterLocal)
	}
	if !strings.Contains(out, "added provider Local (p_2)") || !strings.Contains(out, "  id: p_2  name: Local  protocol: openai  base_url: https://local.example.test/v1  model: local-model  reasoning_effort: (none)  api_key_set: false  active: false") {
		t.Errorf("Local add output unexpected:\n%s", out)
	}

	// Duplicate name: Host 409 surfaces as a readable error; nothing is added.
	_, errOut = parityRun(t, srv.URL, "/config provider add \"work claude\" openai https://dup.example.test/v1 dup-model\n/status\n/quit\n")
	if !strings.Contains(errOut, "already exists") {
		t.Errorf("duplicate add stderr = %q", errOut)
	}
	st.mu.Lock()
	countAfterDup := len(st.providers)
	st.mu.Unlock()
	if countAfterDup != 3 {
		t.Errorf("duplicate add changed provider count to %d", countAfterDup)
	}

	// use by id
	out, _ = parityRun(t, srv.URL, "/config provider use default\n/quit\n")
	st.mu.Lock()
	activeAfterUse := st.activeID
	st.mu.Unlock()
	if activeAfterUse != "default" {
		t.Errorf("use default active = %q", activeAfterUse)
	}
	if !strings.Contains(out, "active provider: Default (default)") {
		t.Errorf("use output missing active line:\n%s", out)
	}
	if !strings.Contains(out, "* id: default  name: Default  protocol: openai") || !strings.Contains(out, "  id: p_1  name: Work Claude  protocol: anthropic") {
		t.Errorf("use output did not mark the new active provider:\n%s", out)
	}

	// use by case-insensitive name with a space
	out, errOut = parityRun(t, srv.URL, "/config provider use \"WORK CLAUDE\"\n/quit\n")
	if errOut != "" {
		t.Fatalf("use by name stderr = %q", errOut)
	}
	st.mu.Lock()
	activeAfterNamedUse := st.activeID
	activateCalls := st.activateCalls
	st.mu.Unlock()
	if activeAfterNamedUse != "p_1" || activateCalls != 2 {
		t.Errorf("use by name: active=%q activateCalls=%d", activeAfterNamedUse, activateCalls)
	}
	if !strings.Contains(out, "active provider: Work Claude (p_1)") {
		t.Errorf("use-by-name output = %q", out)
	}

	// rename by id: preserves protocol/base_url/model/reasoning_effort and sends
	// an empty APIKey so the stored key stays intact.
	st.mu.Lock()
	st.providers[1].ReasoningEffort = "medium"
	st.mu.Unlock()
	out, errOut = parityRun(t, srv.URL, "/config provider rename p_1 \"Renamed Claude\"\n/quit\n")
	if errOut != "" {
		t.Fatalf("rename stderr = %q", errOut)
	}
	calls = st.providerCalls()
	renameCall := calls[len(calls)-1]
	wantRename := wire.ProviderRequest{Name: "Renamed Claude", Protocol: "anthropic", BaseURL: "https://claude.example.test/v1", Model: "claude-x", ReasoningEffort: "medium"}
	if renameCall != wantRename {
		t.Errorf("rename request = %+v, want %+v", renameCall, wantRename)
	}
	st.mu.Lock()
	renamedKey := st.keys["p_1"]
	renamedName := st.providers[1].Name
	renamedEffort := st.providers[1].ReasoningEffort
	renamedProto := st.providers[1].Protocol
	st.mu.Unlock()
	if renamedKey != "sk-add-secret" || renamedName != "Renamed Claude" || renamedEffort != "medium" || renamedProto != "anthropic" {
		t.Errorf("after rename: key=%q name=%q effort=%q proto=%q", renamedKey, renamedName, renamedEffort, renamedProto)
	}
	if !strings.Contains(out, "renamed provider Work Claude to Renamed Claude") {
		t.Errorf("rename output missing message:\n%s", out)
	}

	// rename by case-insensitive name with quoted new name
	out, errOut = parityRun(t, srv.URL, "/config provider rename \"renamed claude\" \"Final Claude\"\n/quit\n")
	if errOut != "" {
		t.Fatalf("rename by name stderr = %q", errOut)
	}
	if !strings.Contains(out, "renamed provider Renamed Claude to Final Claude") || !strings.Contains(out, "name: Final Claude") {
		t.Errorf("rename by name output unexpected:\n%s", out)
	}

	// remove the active provider by name: the Host auto-activates the first
	// remaining provider, and the printed list marks it.
	out, errOut = parityRun(t, srv.URL, "/config provider remove \"FINAL claude\"\n/quit\n")
	if errOut != "" {
		t.Fatalf("remove stderr = %q", errOut)
	}
	st.mu.Lock()
	activeAfterRemove := st.activeID
	remaining := append([]wire.LLMProvider(nil), st.providers...)
	st.mu.Unlock()
	if activeAfterRemove != "default" || len(remaining) != 2 {
		t.Errorf("after active remove: active=%q providers=%+v", activeAfterRemove, remaining)
	}
	if !strings.Contains(out, "removed provider Final Claude") {
		t.Errorf("remove output missing message:\n%s", out)
	}
	if !strings.Contains(out, "* id: default  name: Default  protocol: openai") {
		t.Errorf("remove output does not mark fallback active provider:\n%s", out)
	}
	if strings.Contains(out, "id: p_1") {
		t.Errorf("removed provider still listed:\n%s", out)
	}

	// Remove remaining providers: active moves to the first remaining, then is
	// empty with no providers left.
	out, errOut = parityRun(t, srv.URL, "/config provider remove default\n/quit\n")
	if errOut != "" {
		t.Fatalf("remove default stderr = %q", errOut)
	}
	st.mu.Lock()
	activeAfterSecond := st.activeID
	st.mu.Unlock()
	if activeAfterSecond != "p_2" || !strings.Contains(out, "* id: p_2  name: Local") {
		t.Errorf("after removing default: active=%q\n%s", activeAfterSecond, out)
	}
	out, errOut = parityRun(t, srv.URL, "/config provider remove local\n/quit\n")
	if errOut != "" {
		t.Fatalf("remove last stderr = %q", errOut)
	}
	st.mu.Lock()
	activeAfterLast, remainingAfterLast := st.activeID, len(st.providers)
	st.mu.Unlock()
	if activeAfterLast != "" || remainingAfterLast != 0 {
		t.Errorf("after removing last provider: active=%q count=%d", activeAfterLast, remainingAfterLast)
	}
	if !strings.Contains(out, "removed provider Local") || !strings.Contains(out, "providers:\n  (none)") {
		t.Errorf("remove-last output unexpected:\n%s", out)
	}
	if strings.Contains(out+errOut, "sk-default-secret") || strings.Contains(out+errOut, "sk-add-secret") {
		t.Fatal("provider management leaked an API key")
	}
	assertProtectedRequests(t, st.logs(), "tok")
}

func TestRedactSecretsReplacesLongestFirst(t *testing.T) {
	// A shorter password that is a substring of a longer one must not leave the
	// tail of the longer password visible after redaction.
	err := failure.New(failure.BadRequest, "rejected password and password-longer")
	got := redactSecrets(err, "password", "password-longer")
	if failure.CodeOf(got) != failure.BadRequest {
		t.Errorf("redacted error code = %q, want BAD_REQUEST", failure.CodeOf(got))
	}
	msg := failure.As(got).Message
	if strings.Contains(msg, "longer") || strings.Contains(msg, "password") {
		t.Errorf("redacted message left secret fragments: %q", msg)
	}
	if n := strings.Count(msg, "[redacted]"); n != 2 {
		t.Errorf("[redacted] count = %d, want 2: %q", n, msg)
	}
	// No matching secret: the original error is returned unchanged.
	plain := failure.New(failure.BadRequest, "nothing secret here")
	if got := redactSecrets(plain, "absent-secret"); got != plain {
		t.Errorf("redactSecrets changed an error without a secret: %v", got)
	}
}

func TestConfigProviderErrorsAmbiguityAndRedaction(t *testing.T) {
	srv, st := newParityHost(t)
	st.seedParityProvider(wire.LLMProvider{ID: "default", Name: "Default", Protocol: "openai", BaseURL: "https://default.example.test/v1", Model: "gpt-default"}, "sk-def-secret", true)
	st.seedParityProvider(wire.LLMProvider{ID: "p_a", Name: "Dup", Protocol: "openai", BaseURL: "https://a.example.test/v1", Model: "ma"}, "", false)
	st.seedParityProvider(wire.LLMProvider{ID: "p_b", Name: "Dup", Protocol: "openai", BaseURL: "https://b.example.test/v1", Model: "mb"}, "", false)

	out, errOut := parityRun(t, srv.URL, strings.Join([]string{
		"/config provider use Dup",
		"/config provider remove Dup",
		"/config provider rename Dup Something",
		"/config provider use ghost",
		"/config provider remove ghost",
		"/config provider rename ghost New",
		"/config provider add OnlyName openai",
		"/config provider add Bad openai https://x.example.test/v1 m --bogus",
		"/config provider frobnicate",
		"/config provider use",
		"/config provider rename default",
		"/config provider list extra",
		"/status",
		"/quit",
	}, "\n")+"\n")
	if !strings.Contains(out, "status: ok") {
		t.Errorf("CLI did not continue after provider errors:\n%s", out)
	}
	for _, want := range []string{
		"provider \"Dup\" is ambiguous",
		"p_a",
		"p_b",
		"provider \"ghost\" not found",
		"usage: /config provider",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr missing %q:\n%s", want, errOut)
		}
	}
	if strings.Count(errOut, "is ambiguous") != 3 {
		t.Errorf("expected 3 ambiguity errors, got:\n%s", errOut)
	}
	if strings.Count(errOut, "not found") != 3 {
		t.Errorf("expected 3 not-found errors, got:\n%s", errOut)
	}
	if st.activateCalls != 0 || st.deleteCalls != 0 {
		t.Errorf("ambiguous/not-found commands reached mutation endpoints: activate=%d delete=%d", st.activateCalls, st.deleteCalls)
	}
	if len(st.providerCalls()) != 0 {
		t.Errorf("invalid provider add reached CreateProvider: %+v", st.providerCalls())
	}
	st.mu.Lock()
	count := len(st.providers)
	active := st.activeID
	st.mu.Unlock()
	if count != 3 || active != "default" {
		t.Errorf("provider state changed after failed commands: count=%d active=%q", count, active)
	}

	// Host error that echoes the API key must be scrubbed.
	st.mu.Lock()
	st.providerError = "provider rejected key {{key}}"
	st.mu.Unlock()
	out, errOut = parityRun(t, srv.URL, "/config provider add \"Bad Key\" openai https://badkey.example.test/v1 m sk-provider-secret\n/quit\n")
	combined := out + errOut
	if strings.Contains(combined, "sk-provider-secret") {
		t.Fatal("provider add error leaked the API key")
	}
	if !strings.Contains(errOut, "provider rejected key [redacted]") {
		t.Errorf("provider add error was not redacted: %q", errOut)
	}
	st.mu.Lock()
	st.providerError = ""
	st.mu.Unlock()
}

// --- /config lock / unlock / password ---------------------------------------

func TestConfigPasswordLockUnlockFullFlow(t *testing.T) {
	srv, st := newParityHost(t)
	st.seedParityProvider(wire.LLMProvider{ID: "default", Name: "Default", Protocol: "openai", BaseURL: "https://api.example.test/v1", Model: "gpt-main"}, "sk-lock-secret", true)

	out, errOut := parityRun(t, srv.URL, strings.Join([]string{
		"/config password set \"pass word 1\"",
		"/config show",
		"/config password set wrong-current \"new pass 2\"",
		"/config password set \"pass word 1\" \"new pass 2\"",
		"/config lock",
		"/config show",
		"/config password set x y",
		"/config unlock wrong-password",
		"/config unlock \"new pass 2\"",
		"/config show",
		"/config password remove wrong-current",
		"/config password remove \"new pass 2\"",
		"/config show",
		"/config password remove",
		"/config password set",
		"/quit",
	}, "\n")+"\n")

	for _, want := range []string{
		"host password updated",
		"password_set: true",
		"host locked; the database is encrypted.",
		"host unlocked",
		"host password removed",
		"password_set: false",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q:\n%s", want, out)
		}
	}
	for _, want := range []string{
		"invalid current password",
		"host is locked: use /config unlock PASS",
		"invalid password",
		"no password is set",
		"usage: /config password",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr missing %q:\n%s", want, errOut)
		}
	}
	// After lock, a password update is rejected locally with the unlock hint and
	// never sent to the Host.
	if strings.Count(errOut, "host is locked: use /config unlock PASS") != 2 {
		t.Errorf("expected locked hints for show and password set while locked:\n%s", errOut)
	}

	pcalls := st.passwordCalls()
	wantPassword := []wire.PasswordUpdateRequest{
		{NewPassword: "pass word 1"},
		{CurrentPassword: "wrong-current", NewPassword: "new pass 2"},
		{CurrentPassword: "pass word 1", NewPassword: "new pass 2"},
		{CurrentPassword: "wrong-current"},
		{CurrentPassword: "new pass 2"},
	}
	if len(pcalls) != len(wantPassword) {
		t.Fatalf("UpdatePassword calls = %d, want %d:\n%+v", len(pcalls), len(wantPassword), pcalls)
	}
	for i := range wantPassword {
		if pcalls[i] != wantPassword[i] {
			t.Errorf("UpdatePassword call %d = %+v, want %+v", i, pcalls[i], wantPassword[i])
		}
	}
	if st.lockCalls != 1 || st.unlockCalls != 2 {
		t.Errorf("lockCalls=%d unlockCalls=%d, want 1 and 2", st.lockCalls, st.unlockCalls)
	}
	st.mu.Lock()
	locked, passwordSet, password := st.locked, st.passwordSet, st.password
	st.mu.Unlock()
	if locked || passwordSet || password != "" {
		t.Errorf("final host security state: locked=%v passwordSet=%v password=%q", locked, passwordSet, password)
	}
	for _, secret := range []string{"pass word 1", "new pass 2", "wrong-current", "wrong-password"} {
		if strings.Contains(out+errOut, secret) {
			t.Fatalf("password %q leaked into CLI output", secret)
		}
	}
	if strings.Contains(out+errOut, "sk-lock-secret") {
		t.Fatal("lock/unlock output leaked the LLM API key")
	}
	assertProtectedRequests(t, st.logs(), "tok")
}

func TestConfigPasswordErrorsRedactSecrets(t *testing.T) {
	srv, st := newParityHost(t)
	st.seedParityProvider(wire.LLMProvider{ID: "default", Name: "Default", Protocol: "openai", BaseURL: "https://api.example.test/v1", Model: "gpt-main"}, "sk-pw-secret", true)
	st.passwordSet = true
	st.password = "current-secret-pw"
	st.echoPassword = true

	out, errOut := parityRun(t, srv.URL, strings.Join([]string{
		"/config password set bad-current-secret new-secret-pw",
		"/config password remove bad-remove-secret",
		"/config lock",
		"/config unlock bad-unlock-secret",
		"/quit",
	}, "\n")+"\n")
	combined := out + errOut
	for _, secret := range []string{"bad-current-secret", "new-secret-pw", "bad-remove-secret", "bad-unlock-secret", "current-secret-pw"} {
		if strings.Contains(combined, secret) {
			t.Fatalf("password %q leaked through an error", secret)
		}
	}
	if n := strings.Count(errOut, "[redacted]"); n < 3 {
		t.Errorf("expected at least 3 redacted secret errors, got %d:\n%s", n, errOut)
	}
	if len(st.passwordCalls()) != 2 || st.unlockCalls != 1 {
		t.Errorf("calls: password=%d unlock=%d", len(st.passwordCalls()), st.unlockCalls)
	}
	st.mu.Lock()
	stillSet, stillLocked, current := st.passwordSet, st.locked, st.password
	st.mu.Unlock()
	if !stillSet || current != "current-secret-pw" || !stillLocked {
		t.Errorf("failed attempts changed security state: set=%v current=%q locked=%v", stillSet, current, stillLocked)
	}

	// A host error that echoes both passwords is redacted for both.
	srv2, st2 := newParityHost(t)
	st2.seedParityProvider(wire.LLMProvider{ID: "default", Name: "Default", Protocol: "openai", BaseURL: "https://api.example.test/v1", Model: "gpt-main"}, "", true)
	st2.passwordSet = true
	st2.password = "cur-pw"
	st2.passwordError = "rejected current {{current}} and new {{new}}"
	out2, errOut2 := parityRun(t, srv2.URL, "/config password set wrong-cur-secret wrong-new-secret\n/quit\n")
	if strings.Contains(out2+errOut2, "wrong-cur-secret") || strings.Contains(out2+errOut2, "wrong-new-secret") {
		t.Fatal("password update error leaked a password")
	}
	if strings.Count(errOut2, "[redacted]") < 2 {
		t.Errorf("expected both passwords redacted: %q", errOut2)
	}
}

func TestConfigPasswordAndLockUsageAndPreconditions(t *testing.T) {
	// No password set yet: two-argument set and remove are rejected locally.
	noPwSrv, noPw := newParityHost(t)
	st := noPw
	st.seedParityProvider(wire.LLMProvider{ID: "default", Name: "Default", Protocol: "openai", BaseURL: "https://api.example.test/v1", Model: "gpt-main"}, "", true)
	_, errOut := parityRun(t, noPwSrv.URL, "/config password set one two\n/config password remove\n/config password remove one\n/config lock\n/status\n/quit\n")
	for _, want := range []string{
		messageFor("en", "cmd.config.passwordNotSet"),
		"set a password before locking the host",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr missing %q:\n%s", want, errOut)
		}
	}
	if len(noPw.passwordCalls()) != 0 {
		t.Errorf("precondition failures reached UpdatePassword: %+v", noPw.passwordCalls())
	}
	if noPw.lockCalls != 1 {
		t.Errorf("lock attempt should reach the Host even without a password, lockCalls=%d", noPw.lockCalls)
	}
	if noPw.locked {
		t.Error("host became locked without a password")
	}

	// Password is already set.
	srv, st2 := newParityHost(t)
	st2.seedParityProvider(wire.LLMProvider{ID: "default", Name: "Default", Protocol: "openai", BaseURL: "https://api.example.test/v1", Model: "gpt-main"}, "", true)
	st2.passwordSet = true
	st2.password = "stored-pass-99"
	out, errOut := parityRun(t, srv.URL, strings.Join([]string{
		"/config password",
		"/config password bogus",
		"/config password set",
		"/config password set only-new",
		"/config password remove",
		"/config password remove a b",
		"/config password set a b c",
		"/config lock extra",
		"/config unlock",
		"/config unlock a b",
		"/status",
		"/quit",
	}, "\n")+"\n")
	if !strings.Contains(out, "status: ok") {
		t.Errorf("CLI did not continue after usage errors:\n%s", out)
	}
	if strings.Count(errOut, "usage: /config password") != 5 {
		t.Errorf("expected password usage errors:\n%s", errOut)
	}
	if !strings.Contains(errOut, messageFor("en", "cmd.config.passwordCurrentRequired")) {
		t.Errorf("stderr missing current-password-required guidance:\n%s", errOut)
	}
	if strings.Count(errOut, "usage: /config [show]") < 3 {
		t.Errorf("expected config usage errors for lock/unlock:\n%s", errOut)
	}
	if len(st2.passwordCalls()) != 0 || st2.lockCalls != 0 || st2.unlockCalls != 0 {
		t.Errorf("usage errors reached Host mutators: password=%d lock=%d unlock=%d", len(st2.passwordCalls()), st2.lockCalls, st2.unlockCalls)
	}
	if strings.Contains(out+errOut, "stored-pass-99") {
		t.Fatal("password leaked in usage output")
	}
}

func TestConfigLockedErrorsAreLocalized(t *testing.T) {
	srv, st := newParityHost(t)
	st.seedParityProvider(wire.LLMProvider{ID: "default", Name: "Default", Protocol: "openai", BaseURL: "https://api.example.test/v1", Model: "gpt-main"}, "", true)
	st.passwordSet = true
	st.password = "localized-pw"
	st.locked = true

	t.Setenv(LanguageEnvVar, "")
	out, errOut, err := runCLIForTest(t, Options{HostURL: srv.URL, Token: "tok", Lang: "zh-CN"}, "/config\n/config provider list\n/config models\n/config unlock localized-pw\n/quit\n")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	lockedHint := messageFor("zh-CN", "cmd.config.hostLocked")
	if n := strings.Count(errOut, lockedHint); n != 3 {
		t.Errorf("localized locked hint count = %d, want 3 (show/provider list/models); stderr:\n%s", n, errOut)
	}
	if !strings.Contains(out, messageFor("zh-CN", "cmd.config.unlocked")) {
		t.Errorf("unlock success message not localized (zh-CN):\n%s", out)
	}
	if strings.Contains(out+errOut, "localized-pw") {
		t.Fatal("password leaked from localized locked flow")
	}
	st.mu.Lock()
	stillLocked := st.locked
	st.mu.Unlock()
	if stillLocked {
		t.Error("host still locked after localized unlock")
	}
}

// --- help, slash descriptions, locales, TUI colon mapping -------------------

func TestConfigHelpSlashAndAllLocaleCatalogs(t *testing.T) {
	required := []string{
		"/config set FIELD VALUE",
		"/config set URL MODEL [KEY]",
		"/config models",
		"/config provider [list]",
		"/config provider add NAME PROTOCOL URL MODEL [KEY] [--activate]",
		"/config provider use NAME|ID",
		"/config provider remove NAME|ID",
		"/config provider rename NAME|ID NEW_NAME",
		"/config lock",
		"/config unlock PASSWORD",
		"/config password set NEW | set CURRENT NEW | remove [CURRENT]",
	}
	for _, code := range LanguageCodes() {
		help := translate(code, "cmd.help") + translate(code, "cmd.config.help")
		for _, want := range required {
			if !strings.Contains(help, want) {
				t.Errorf("%s: /help missing config command text %q", code, want)
			}
		}
		if !strings.Contains(help, "--activate") {
			t.Errorf("%s: /help missing --activate usage", code)
		}
		foundConfig := false
		for _, c := range slashCommandsFor(code) {
			if c.name == "/config" {
				foundConfig = true
				if c.summary != messageFor(code, "slash.config") {
					t.Errorf("%s: /config slash summary = %q, want slash.config %q", code, c.summary, messageFor(code, "slash.config"))
				}
				for _, want := range []string{"provider", "models", "lock", "password"} {
					if !strings.Contains(c.summary, want) {
						t.Errorf("%s: /config slash description %q missing %q", code, c.summary, want)
					}
				}
			}
		}
		if !foundConfig {
			t.Errorf("%s: slash menu missing /config", code)
		}
		note := messageFor(code, "help.note.config")
		foundNote := false
		for _, e := range helpCatalogFor(code) {
			if e.left == note {
				foundNote = true
				break
			}
		}
		if !foundNote {
			t.Errorf("%s: interactive ? help catalog missing help.note.config", code)
		}
		if !strings.Contains(note, ":config") || !strings.Contains(note, "provider") || !strings.Contains(note, "password") {
			t.Errorf("%s: help.note.config = %q", code, note)
		}
		for _, width := range []int{40, 56, 79} {
			for i, line := range buildHelpLinesLang(code, width) {
				if displayWidth(line.plain) > width {
					t.Errorf("%s: help width %d line %d exceeds width: %q", code, width, i, line.plain)
				}
			}
		}
	}
	for _, want := range []string{
		"/config models",
		"/config provider add NAME PROTOCOL URL MODEL [KEY] [--activate]",
		"/config lock",
		"/config unlock PASSWORD",
		"/config password set NEW | set CURRENT NEW | remove [CURRENT]",
		"Configuration commands:",
	} {
		if !strings.Contains(helpText, want) {
			t.Errorf("English helpText missing %q", want)
		}
	}
	if len(slashCommands) != len(slashCommandNames) {
		t.Errorf("slash menu length = %d, want %d", len(slashCommands), len(slashCommandNames))
	}

	// The /help command actually prints the config reference block.
	srv, _ := newParityHost(t)
	out, errOut := parityRun(t, srv.URL, "/help\n/quit\n")
	if errOut != "" {
		t.Fatalf("/help stderr = %q", errOut)
	}
	if !strings.Contains(out, "Configuration commands:") || !strings.Contains(out, "/config provider add NAME PROTOCOL URL MODEL [KEY] [--activate]") {
		t.Errorf("/help output missing config command reference:\n%s", out)
	}

	// Localized help block (Chinese) is printed when the CLI language is set.
	t.Setenv(LanguageEnvVar, "")
	outZh, _, err := runCLIForTest(t, Options{HostURL: srv.URL, Token: "tok", Lang: "zh-CN"}, "/help\n/quit\n")
	if err != nil {
		t.Fatalf("zh /help Run: %v", err)
	}
	if !strings.Contains(outZh, "配置命令：") || !strings.Contains(outZh, "/config password set NEW") {
		t.Errorf("zh-CN /help missing localized config block:\n%s", outZh)
	}
}

func TestConfigColonCommandsRouteToSameDispatcher(t *testing.T) {
	cases := []struct{ in, want string }{
		{"config", "/config"},
		{"config show", "/config show"},
		{"config models", "/config models"},
		{"config set streaming false", "/config set streaming false"},
		{"config set system_prompt \"hello world\"", "/config set system_prompt \"hello world\""},
		{"config provider list", "/config provider list"},
		{"config provider add Work anthropic https://x.example.test/v1 m", "/config provider add Work anthropic https://x.example.test/v1 m"},
		{"config provider use default", "/config provider use default"},
		{"config provider remove default", "/config provider remove default"},
		{"config provider rename default New", "/config provider rename default New"},
		{"config lock", "/config lock"},
		{"config unlock secret", "/config unlock secret"},
		{"config password set newpass", "/config password set newpass"},
		{"config password remove currentpass", "/config password remove currentpass"},
	}
	for _, tc := range cases {
		u := testUI(100, 30)
		pressKey(u, keyEsc)
		eff := enterColon(t, u, tc.in)
		if eff.kind != effectCommand || eff.text != tc.want {
			t.Errorf("colon %q => %+v, want effectCommand %q", tc.in, eff, tc.want)
		}
		if u.colon {
			t.Errorf("colon %q left command input open", tc.in)
		}
	}
}
