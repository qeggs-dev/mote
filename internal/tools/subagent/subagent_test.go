package subagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/qeggs-dev/mote/internal/tools/subagent"
)

func args(t *testing.T, in map[string]any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestDefinitionRequiresDescriptionAndPrompt(t *testing.T) {
	def := subagent.New(nil).Definition()
	if def.Name != "subagent" {
		t.Fatalf("name = %q, want subagent", def.Name)
	}
	if strings.TrimSpace(def.Description) == "" {
		t.Fatal("tool description is empty")
	}
	var schema struct {
		Type                 string                     `json:"type"`
		Properties           map[string]json.RawMessage `json:"properties"`
		Required             []string                   `json:"required"`
		AdditionalProperties *bool                      `json:"additionalProperties"`
	}
	if err := json.Unmarshal(def.Parameters, &schema); err != nil {
		t.Fatalf("parameters schema: %v", err)
	}
	if schema.Type != "object" {
		t.Errorf("schema type = %q, want object", schema.Type)
	}
	for _, key := range []string{"description", "prompt", "name"} {
		raw, ok := schema.Properties[key]
		if !ok || len(raw) == 0 {
			t.Errorf("schema missing property %q", key)
		}
	}
	wantRequired := map[string]bool{"description": true, "prompt": true}
	if len(schema.Required) != len(wantRequired) {
		t.Fatalf("required = %v, want description and prompt", schema.Required)
	}
	for _, key := range schema.Required {
		if !wantRequired[key] {
			t.Errorf("unexpected required parameter %q", key)
		}
	}
	if schema.AdditionalProperties == nil || *schema.AdditionalProperties {
		t.Error("additionalProperties must be false")
	}
	var desc struct {
		Description string `json:"description"`
		Type        string `json:"type"`
	}
	if err := json.Unmarshal(schema.Properties["description"], &desc); err != nil {
		t.Fatal(err)
	}
	if desc.Type != "string" || !strings.Contains(desc.Description, "Required") || !strings.Contains(desc.Description, "purpose") {
		t.Errorf("description schema = %+v, want required purpose explanation", desc)
	}
	var prompt struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(schema.Properties["prompt"], &prompt); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt.Description, "Required") || !strings.Contains(prompt.Description, "task") {
		t.Errorf("prompt schema = %+v, want required task explanation", prompt)
	}
}

func TestExecuteRejectsInvalidDescriptionBeforeCallingRunner(t *testing.T) {
	cases := []struct {
		name string
		args json.RawMessage
		want string
	}{
		{name: "missing", args: args(t, map[string]any{"prompt": "do it"}), want: "description is required"},
		{name: "whitespace", args: args(t, map[string]any{"description": "  \t", "prompt": "do it"}), want: "description is required"},
		{name: "newline", args: args(t, map[string]any{"description": "two\nlines", "prompt": "do it"}), want: "without control characters"},
		{name: "too long", args: args(t, map[string]any{"description": strings.Repeat("d", 501), "prompt": "do it"}), want: "at most 500 characters"},
		{name: "wrong type", args: args(t, map[string]any{"description": 7, "prompt": "do it"}), want: "description must be a string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			tl := subagent.New(func(ctx context.Context, req subagent.Request) (subagent.Result, error) {
				calls++
				return subagent.Result{SessionID: "ses_child", Content: "ok"}, nil
			})
			_, err := tl.Execute(context.Background(), tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want text %q", err, tc.want)
			}
			if calls != 0 {
				t.Fatalf("runner called %d times for invalid description", calls)
			}
		})
	}
}

func TestExecuteValidatesPromptAndNameBeforeCallingRunner(t *testing.T) {
	cases := []struct {
		name string
		args json.RawMessage
		want string
	}{
		{name: "missing prompt", args: args(t, map[string]any{"description": "delegate work"}), want: "prompt is required"},
		{name: "blank prompt", args: args(t, map[string]any{"description": "delegate work", "prompt": " \n\t"}), want: "prompt is required"},
		{name: "prompt wrong type", args: args(t, map[string]any{"description": "delegate work", "prompt": 12}), want: "invalid arguments"},
		{name: "name newline", args: args(t, map[string]any{"description": "delegate work", "prompt": "do it", "name": "line\nbreak"}), want: "name must be a single line without control characters"},
		{name: "name tab", args: args(t, map[string]any{"description": "delegate work", "prompt": "do it", "name": "a\tb"}), want: "name must be a single line without control characters"},
		{name: "name too long", args: args(t, map[string]any{"description": "delegate work", "prompt": "do it", "name": strings.Repeat("名", subagent.MaxNameLength+1)}), want: "name must be at most 64 characters"},
		{name: "name wrong type", args: args(t, map[string]any{"description": "delegate work", "prompt": "do it", "name": []string{"x"}}), want: "invalid arguments"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			tl := subagent.New(func(ctx context.Context, req subagent.Request) (subagent.Result, error) {
				calls++
				return subagent.Result{SessionID: "ses_child", Content: "ok"}, nil
			})
			_, err := tl.Execute(context.Background(), tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want text %q", err, tc.want)
			}
			if calls != 0 {
				t.Fatalf("runner called %d times for invalid arguments", calls)
			}
		})
	}
	badJSON := json.RawMessage(`{"description":"delegate work","prompt":`)
	if _, err := subagent.New(nil).Execute(context.Background(), badJSON); err == nil || !strings.Contains(err.Error(), "invalid arguments") {
		t.Fatalf("malformed JSON error = %v", err)
	}
}

func TestExecuteValidatesDescriptionMalformedJSONFirst(t *testing.T) {
	_, err := subagent.New(nil).Execute(context.Background(), json.RawMessage(`{bad`))
	if err == nil || !strings.Contains(err.Error(), "invalid arguments") {
		t.Fatalf("malformed JSON with no description error = %v", err)
	}
}

func TestExecutePassesTrimmedRequestAndReturnsChildSessionAndReport(t *testing.T) {
	type ctxKey struct{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "marker")
	var got subagent.Request
	var gotCtx context.Context
	tl := subagent.New(func(ctx context.Context, req subagent.Request) (subagent.Result, error) {
		got, gotCtx = req, ctx
		return subagent.Result{SessionID: "  ses_child_123  ", Content: "  Child report: all good.\n"}, nil
	})
	out, err := tl.Execute(ctx, args(t, map[string]any{
		"description": "  Delegate note review  ",
		"prompt":      "  Read notes.txt and report what it says.\n  ",
		"name":        "  note-reader  ",
	}))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got.Prompt != "Read notes.txt and report what it says." || got.Name != "note-reader" {
		t.Errorf("runner request = %+v, want trimmed prompt and name", got)
	}
	if gotCtx != ctx {
		t.Error("runner did not receive the Execute context")
	}
	if !strings.Contains(out, "ses_child_123") || !strings.Contains(out, "Child report: all good.") {
		t.Fatalf("result = %q, want child session id and final report", out)
	}
	if !strings.HasPrefix(out, "Subagent session: ses_child_123\n") {
		t.Errorf("result prefix = %q", out)
	}
	if strings.Contains(out, "Delegated") || strings.Contains(out, "delegate note") {
		t.Errorf("result unexpectedly includes description instead of Agent's Purpose prefix: %q", out)
	}
}

func TestExecuteAllowsEmptyNameAndMaxLengthName(t *testing.T) {
	for _, name := range []string{"", "  ", strings.Repeat("名", subagent.MaxNameLength)} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			tl := subagent.New(func(ctx context.Context, req subagent.Request) (subagent.Result, error) {
				calls++
				return subagent.Result{SessionID: "ses_ok", Content: "done"}, nil
			})
			if _, err := tl.Execute(context.Background(), args(t, map[string]any{"description": "delegate work", "prompt": "do it", "name": name})); err != nil {
				t.Fatalf("valid name %q rejected: %v", name, err)
			}
			if calls != 1 {
				t.Fatalf("runner calls = %d, want 1", calls)
			}
		})
	}
}

func TestExecuteWrapsRunnerError(t *testing.T) {
	sentinel := errors.New("child provider failed")
	tl := subagent.New(func(ctx context.Context, req subagent.Request) (subagent.Result, error) {
		return subagent.Result{SessionID: "ses_partial"}, sentinel
	})
	_, err := tl.Execute(context.Background(), args(t, map[string]any{"description": "delegate work", "prompt": "do it"}))
	if !errors.Is(err, sentinel) {
		t.Fatalf("error = %v, want wrapped sentinel", err)
	}
	if !strings.Contains(err.Error(), "ses_partial") {
		t.Errorf("error = %v, want child session ID for recovery", err)
	}

	tl = subagent.New(func(ctx context.Context, req subagent.Request) (subagent.Result, error) {
		return subagent.Result{}, errors.New("could not create session")
	})
	if _, err := tl.Execute(context.Background(), args(t, map[string]any{"description": "delegate work", "prompt": "do it"})); err == nil || !strings.Contains(err.Error(), "subagent") {
		t.Fatalf("runner error without session = %v, want context", err)
	}
}

func TestExecuteRejectsUnconfiguredRunnerAndMissingSessionID(t *testing.T) {
	valid := args(t, map[string]any{"description": "delegate work", "prompt": "do it"})
	if _, err := subagent.New(nil).Execute(context.Background(), valid); err == nil || !strings.Contains(err.Error(), "runner is not configured") {
		t.Fatalf("nil runner error = %v", err)
	}
	tl := subagent.New(func(ctx context.Context, req subagent.Request) (subagent.Result, error) {
		return subagent.Result{Content: "report without a session"}, nil
	})
	if _, err := tl.Execute(context.Background(), valid); err == nil || !strings.Contains(err.Error(), "no child session id") {
		t.Fatalf("missing session id error = %v", err)
	}
	tl = subagent.New(func(ctx context.Context, req subagent.Request) (subagent.Result, error) {
		return subagent.Result{SessionID: "ses_ok", Content: "  "}, nil
	})
	out, err := tl.Execute(context.Background(), valid)
	if err != nil || !strings.Contains(out, "ses_ok") || !strings.Contains(out, "no final response") {
		t.Fatalf("empty report result = %q, %v; want session id + placeholder", out, err)
	}
}

func TestExecuteHonorsCanceledContextBeforeRunner(t *testing.T) {
	calls := 0
	tl := subagent.New(func(ctx context.Context, req subagent.Request) (subagent.Result, error) {
		calls++
		return subagent.Result{SessionID: "ses_child", Content: "ok"}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := tl.Execute(ctx, args(t, map[string]any{"description": "delegate work", "prompt": "do it"}))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if calls != 0 {
		t.Fatalf("runner called %d times after cancellation", calls)
	}
}

func TestTitleFor(t *testing.T) {
	if got := subagent.TitleFor("  note-reader  ", "anything"); got != "Subagent: note-reader" {
		t.Errorf("named title = %q", got)
	}
	if got := subagent.TitleFor("", "  Read notes.txt\n\nand report\tthe result  "); got != "Subagent: Read notes.txt and report the result" {
		t.Errorf("prompt title = %q", got)
	}
	long := strings.Repeat("长任务描述", 40)
	title := subagent.TitleFor("", long)
	label := strings.TrimPrefix(title, subagent.TitlePrefix)
	if !strings.HasPrefix(title, subagent.TitlePrefix) || !strings.HasSuffix(label, "…") {
		t.Fatalf("long title = %q, want prefix and ellipsis", title)
	}
	if n := utf8.RuneCountInString(label); n != subagent.MaxTitlePromptRunes {
		t.Errorf("long title label runes = %d, want %d", n, subagent.MaxTitlePromptRunes)
	}
	if got := subagent.TitleFor("", "  "); got != "Subagent: task" {
		t.Errorf("empty title fallback = %q", got)
	}
}
