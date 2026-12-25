package title

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

type recordingStore struct {
	calls int
	id    string
	title string
	err   error
}

func (s *recordingStore) UpdateSessionTitle(_ context.Context, id, title string) error {
	s.calls++
	s.id = id
	s.title = title
	return s.err
}

func TestDefinitionSchema(t *testing.T) {
	def := New(&recordingStore{}, "ses_current").Definition()
	if def.Name != "title" {
		t.Fatalf("tool name = %q, want title", def.Name)
	}
	if !strings.Contains(def.Description, "current conversation") || !strings.Contains(def.Description, "session") {
		t.Fatalf("tool description = %q", def.Description)
	}
	var schema struct {
		Type       string `json:"type"`
		Properties map[string]struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"properties"`
		Required             []string `json:"required"`
		AdditionalProperties *bool    `json:"additionalProperties"`
	}
	if err := json.Unmarshal(def.Parameters, &schema); err != nil {
		t.Fatalf("schema JSON: %v: %s", err, def.Parameters)
	}
	if schema.Type != "object" {
		t.Errorf("schema type = %q, want object", schema.Type)
	}
	if schema.AdditionalProperties == nil || *schema.AdditionalProperties {
		t.Errorf("additionalProperties must be false")
	}
	if len(schema.Properties) != 2 {
		t.Errorf("schema properties = %d, want exactly description and title: %s", len(schema.Properties), def.Parameters)
	}
	if _, ok := schema.Properties["session_id"]; ok {
		t.Error("schema must not expose a session_id argument")
	}
	for _, field := range []string{"description", "title"} {
		prop, ok := schema.Properties[field]
		if !ok || prop.Type != "string" || strings.TrimSpace(prop.Description) == "" {
			t.Errorf("property %s = %+v, want documented string", field, prop)
		}
	}
	if !strings.Contains(schema.Properties["title"].Description, "120") || !strings.Contains(strings.ToLower(schema.Properties["title"].Description), "control") || !strings.Contains(strings.ToLower(schema.Properties["title"].Description), "single line") {
		t.Errorf("title description missing limits: %q", schema.Properties["title"].Description)
	}
	if len(schema.Required) != 2 || !contains(schema.Required, "description") || !contains(schema.Required, "title") {
		t.Errorf("required = %v, want description and title", schema.Required)
	}
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func TestExecuteUpdatesBoundSessionWithNormalizedTitle(t *testing.T) {
	st := &recordingStore{}
	tool := New(st, "ses_current")
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"description":"Name the session after its topic","title":"  Fix login bug  "}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if st.calls != 1 || st.id != "ses_current" || st.title != "Fix login bug" {
		t.Fatalf("store call = %d id=%q title=%q", st.calls, st.id, st.title)
	}
	if out != "Session title updated to: Fix login bug" {
		t.Fatalf("result = %q", out)
	}
}

func TestExecuteCannotAddressAnotherSession(t *testing.T) {
	st := &recordingStore{}
	tool := New(st, "ses_current")
	_, err := tool.Execute(context.Background(), json.RawMessage(`{"description":"Try to rename another session","title":"Hijacked","session_id":"ses_other","id":"ses_other"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if st.calls != 1 || st.id != "ses_current" {
		t.Fatalf("store called with id %q (calls=%d), want bound ses_current", st.id, st.calls)
	}
}

func TestExecuteAcceptsMaximumUnicodeTitle(t *testing.T) {
	st := &recordingStore{}
	maxTitle := strings.Repeat("界", MaxTitleRunes)
	args, _ := json.Marshal(map[string]any{"description": "Set the longest allowed title", "title": maxTitle})
	if _, err := New(st, "ses_current").Execute(context.Background(), args); err != nil {
		t.Fatalf("max-length unicode title rejected: %v", err)
	}
	if st.title != maxTitle {
		t.Fatalf("stored title length = %d, want %d runes", len([]rune(st.title)), MaxTitleRunes)
	}
}

func TestExecuteValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		args string
		want string
	}{
		{"missing description", `{"title":"Valid"}`, "description is required"},
		{"empty description", `{"description":"   ","title":"Valid"}`, "description is required"},
		{"non-string description", `{"description":7,"title":"Valid"}`, "description must be a string"},
		{"missing title", `{"description":"Set the topic title"}`, "title is required"},
		{"null title", `{"description":"Set the topic title","title":null}`, "title is required"},
		{"empty title", `{"description":"Set the topic title","title":""}`, "title must not be empty"},
		{"whitespace with controls title", `{"description":"Set the topic title","title":"  \n\t  "}`, "single line without control characters"},
		{"spaces only title", `{"description":"Set the topic title","title":"   "}`, "title must not be empty"},
		{"trailing newline title", `{"description":"Set the topic title","title":"line one\n"}`, "single line without control characters"},
		{"newline title", `{"description":"Set the topic title","title":"line one\nline two"}`, "single line without control characters"},
		{"tab title", `{"description":"Set the topic title","title":"tab\tseparated"}`, "single line without control characters"},
		{"nul title", `{"description":"Set the topic title","title":"nul\u0000byte"}`, "single line without control characters"},
		{"numeric title", `{"description":"Set the topic title","title":42}`, "title must be a string"},
		{"boolean title", `{"description":"Set the topic title","title":true}`, "title must be a string"},
		{"object title", `{"description":"Set the topic title","title":{"text":"x"}}`, "title must be a string"},
		{"array title", `{"description":"Set the topic title","title":["x"]}`, "title must be a string"},
		{"non-object arguments", `["not","an","object"]`, "invalid arguments"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &recordingStore{}
			_, err := New(st, "ses_current").Execute(context.Background(), json.RawMessage(tc.args))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
			if st.calls != 0 {
				t.Fatalf("store was called %d times on invalid arguments", st.calls)
			}
		})
	}
	long := strings.Repeat("x", MaxTitleRunes+1)
	args, _ := json.Marshal(map[string]any{"description": "Set an overlong title", "title": long})
	st := &recordingStore{}
	_, err := New(st, "ses_current").Execute(context.Background(), args)
	if err == nil || !strings.Contains(err.Error(), "at most 120 characters") {
		t.Fatalf("overlong title err = %v", err)
	}
	if st.calls != 0 {
		t.Fatal("store was called for an overlong title")
	}
}

func TestExecuteRequiresBoundStoreAndPropagatesStoreErrors(t *testing.T) {
	valid := json.RawMessage(`{"description":"Name the session","title":"Valid title"}`)
	if _, err := New(nil, "ses_current").Execute(context.Background(), valid); err == nil || !strings.Contains(err.Error(), "session store is not configured") {
		t.Fatalf("nil store err = %v", err)
	}
	st := &recordingStore{}
	if _, err := New(st, "   ").Execute(context.Background(), valid); err == nil || !strings.Contains(err.Error(), "no current session is bound") {
		t.Fatalf("blank session err = %v", err)
	}
	if st.calls != 0 {
		t.Fatal("store called without a bound session")
	}
	st = &recordingStore{err: errors.New("session \"ses_current\" not found")}
	if _, err := New(st, "ses_current").Execute(context.Background(), valid); err == nil || !strings.Contains(err.Error(), "update current session title") || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("store error = %v", err)
	}
}

func TestExecuteHonorsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	st := &recordingStore{}
	_, err := New(st, "ses_current").Execute(ctx, json.RawMessage(`{"description":"Name the session","title":"Valid title"}`))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context err = %v", err)
	}
	if st.calls != 0 {
		t.Fatalf("store called %d times after cancellation", st.calls)
	}
}

var _ llm.ToolSpec = New(nil, "").Definition()
