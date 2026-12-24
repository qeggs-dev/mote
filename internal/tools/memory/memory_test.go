package memory

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/store"
)

func newMemoryToolkit(t *testing.T) (*Toolkit, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return New(st), st
}

func callMem(t *testing.T, tk *Toolkit, name string, args any) (string, error) {
	t.Helper()
	var raw json.RawMessage
	switch v := args.(type) {
	case nil:
		raw = json.RawMessage(`{"description":"test memory operation"}`)
	case string:
		raw = json.RawMessage(v)
	case json.RawMessage:
		raw = v
	default:
		m, ok := v.(map[string]any)
		if ok {
			if _, exists := m["description"]; !exists {
				copy := make(map[string]any, len(m)+1)
				for k, val := range m {
					copy[k] = val
				}
				copy["description"] = "test memory operation"
				m = copy
			}
		}
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		raw = b
	}
	for _, tl := range tk.Tools() {
		if tl.Definition().Name == name {
			return tl.Execute(context.Background(), raw)
		}
	}
	t.Fatalf("unknown tool %q", name)
	return "", nil
}

func mustMem(t *testing.T, tk *Toolkit, name string, args any) string {
	t.Helper()
	out, err := callMem(t, tk, name, args)
	if err != nil {
		t.Fatalf("%s(%v): %v", name, args, err)
	}
	return out
}

func memoryIDFromOutput(t *testing.T, out string) int64 {
	t.Helper()
	const prefix = "memory_id: "
	i := strings.Index(out, prefix)
	if i < 0 {
		t.Fatalf("output lacks memory_id: %q", out)
	}
	rest := out[i+len(prefix):]
	if j := strings.IndexByte(rest, '\n'); j >= 0 {
		rest = rest[:j]
	}
	id, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
	if err != nil || id <= 0 {
		t.Fatalf("memory_id %q: %v", rest, err)
	}
	return id
}

func TestMemoryToolDefinitions(t *testing.T) {
	tk := New(nil)
	tools := tk.Tools()
	want := map[string]struct {
		required []string
		props    []string
	}{
		"memory_write":  {[]string{"description", "content"}, []string{"description", "content", "tags"}},
		"memory_search": {[]string{"description", "query"}, []string{"description", "query", "limit"}},
		"memory_read":   {[]string{"description", "id"}, []string{"description", "id"}},
		"memory_list":   {[]string{"description"}, []string{"description", "limit"}},
	}
	if len(tools) != len(want) {
		t.Fatalf("Tools() returned %d, want %d", len(tools), len(want))
	}
	for _, tl := range tools {
		def := tl.Definition()
		w, ok := want[def.Name]
		if !ok {
			t.Fatalf("unexpected tool %q", def.Name)
		}
		delete(want, def.Name)
		if def.Description == "" {
			t.Fatalf("%s: empty description", def.Name)
		}
		var schema struct {
			Type       string                    `json:"type"`
			Properties map[string]map[string]any `json:"properties"`
			Required   []string                  `json:"required"`
			Additional *bool                     `json:"additionalProperties"`
		}
		if err := json.Unmarshal(def.Parameters, &schema); err != nil {
			t.Fatalf("%s: invalid schema: %v", def.Name, err)
		}
		if schema.Type != "object" || schema.Additional == nil || *schema.Additional {
			t.Fatalf("%s: schema type or additionalProperties wrong", def.Name)
		}
		if strings.Join(schema.Required, ",") != strings.Join(w.required, ",") {
			t.Errorf("%s: required = %v, want %v", def.Name, schema.Required, w.required)
		}
		for _, p := range w.props {
			if _, ok := schema.Properties[p]; !ok {
				t.Errorf("%s: missing property %q", def.Name, p)
			}
		}
		for name := range schema.Properties {
			if strings.Contains(strings.ToLower(name), "sql") {
				t.Errorf("%s exposes a SQL parameter %q", def.Name, name)
			}
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing tools: %v", want)
	}
}

func TestMemoryToolsRequireDescription(t *testing.T) {
	tk, st := newMemoryToolkit(t)
	calls := map[string]string{
		"memory_write":  `{"content":"must not be stored"}`,
		"memory_search": `{"query":"anything"}`,
		"memory_read":   `{"id":1}`,
		"memory_list":   `{}`,
	}
	for name, raw := range calls {
		if _, err := callMem(t, tk, name, raw); err == nil || !strings.Contains(err.Error(), "description is required") {
			t.Errorf("%s without description: err = %v", name, err)
		}
		if _, err := callMem(t, tk, name, `{"description":"bad\nline"}`); err == nil || !strings.Contains(err.Error(), "control") {
			t.Errorf("%s control in description: err = %v", name, err)
		}
	}
	if all, err := st.ListMemories(context.Background(), 10); err != nil || len(all) != 0 {
		t.Fatalf("description-less calls changed storage: %+v, %v", all, err)
	}
}

func TestMemoryWriteSearchReadListRoundTrip(t *testing.T) {
	tk, _ := newMemoryToolkit(t)
	firstContent := "Use go test for Go packages.\nPrefer table-driven tests."
	out := mustMem(t, tk, "memory_write", map[string]any{
		"content": firstContent, "tags": []string{"go", "testing"},
	})
	if !strings.Contains(out, "Saved memory 1") || !strings.Contains(out, "tags: go, testing") {
		t.Fatalf("write output = %q", out)
	}
	id1 := memoryIDFromOutput(t, out)
	if id1 != 1 {
		t.Fatalf("first id = %d", id1)
	}
	out = mustMem(t, tk, "memory_write", map[string]any{
		"content": "SQLite notes survive restarts.", "tags": "sqlite, notes, sqlite ",
	})
	id2 := memoryIDFromOutput(t, out)
	if id2 != 2 || !strings.Contains(out, "tags: sqlite, notes") {
		t.Fatalf("string tags write = %q", out)
	}
	id3 := memoryIDFromOutput(t, mustMem(t, tk, "memory_write", map[string]any{"content": "plain alpha note"}))
	if id3 != 3 {
		t.Fatalf("third id = %d", id3)
	}
	for i := 0; i < 3; i++ {
		mustMem(t, tk, "memory_write", map[string]any{"content": "bulk note " + strconv.Itoa(i)})
	}

	// Search returns ids + bounded summaries; content and tags are both searched.
	out = mustMem(t, tk, "memory_search", map[string]any{"query": "table-driven"})
	if !strings.Contains(out, "results=1") || !strings.Contains(out, "- id: 1 | tags: go, testing | updated_at: ") ||
		!strings.Contains(out, "Use go test for Go packages. Prefer table-driven tests.") {
		t.Fatalf("search table-driven = %q", out)
	}
	out = mustMem(t, tk, "memory_search", map[string]any{"query": "SQLITE"})
	if !strings.Contains(out, "results=1") || !strings.Contains(out, "- id: 2 | tags: sqlite, notes") {
		t.Fatalf("search case-insensitive tag/content = %q", out)
	}
	out = mustMem(t, tk, "memory_search", map[string]any{"query": "sqlite notes"})
	if !strings.Contains(out, "results=1") || !strings.Contains(out, "- id: 2") {
		t.Fatalf("multi-term AND search = %q", out)
	}
	out = mustMem(t, tk, "memory_search", map[string]any{"query": "sqlite missingterm"})
	if !strings.Contains(out, "No memories matched query") {
		t.Fatalf("no-match search = %q", out)
	}
	// limit and truncation.
	out = mustMem(t, tk, "memory_search", map[string]any{"query": "bulk", "limit": 2})
	if !strings.Contains(out, "results=2") || !strings.Contains(out, "[truncated: reached limit 2") {
		t.Fatalf("search limit = %q", out)
	}
	if strings.Count(out, "- id: ") != 2 {
		t.Fatalf("search limit returned wrong count: %q", out)
	}
	out = mustMem(t, tk, "memory_search", map[string]any{"query": "bulk"})
	if !strings.Contains(out, "results=3") || strings.Contains(out, "[truncated:") {
		t.Fatalf("search default limit should show all 3: %q", out)
	}

	// Read returns the full content, tags and both timestamps.
	out = mustMem(t, tk, "memory_read", map[string]any{"id": id1})
	for _, want := range []string{"memory_id: 1", "created_at: ", "updated_at: ", "tags: go, testing", "content:\n" + firstContent} {
		if !strings.Contains(out, want) {
			t.Errorf("memory_read missing %q: %q", want, out)
		}
	}
	if _, err := callMem(t, tk, "memory_read", map[string]any{"id": 999}); err == nil || !strings.Contains(err.Error(), "memory 999 not found") {
		t.Fatalf("memory_read missing err = %v", err)
	}
	for _, raw := range []string{`{"description":"missing id"}`, `{"description":"zero id","id":0}`, `{"description":"bad id","id":"1"}`} {
		if _, err := callMem(t, tk, "memory_read", raw); err == nil {
			t.Errorf("memory_read(%s) succeeded, want error", raw)
		}
	}

	// List is newest-first metadata + summaries, with limit/truncation.
	out = mustMem(t, tk, "memory_list", map[string]any{})
	if !strings.Contains(out, "memory_list: 6 memories") {
		t.Fatalf("memory_list header = %q", out)
	}
	if strings.Index(out, "- id: 6 ") > strings.Index(out, "- id: 3 ") || strings.Index(out, "- id: 3 ") > strings.Index(out, "- id: 2 ") {
		t.Fatalf("memory_list is not newest first: %q", out)
	}
	out = mustMem(t, tk, "memory_list", map[string]any{"limit": 2})
	if !strings.Contains(out, "memory_list: 2 memories") || !strings.Contains(out, "[truncated: reached limit 2") || strings.Count(out, "- id: ") != 2 {
		t.Fatalf("memory_list limit = %q", out)
	}
}

func TestMemorySummaryIsBounded(t *testing.T) {
	tk, _ := newMemoryToolkit(t)
	long := strings.Repeat("word ", 2000)
	out := mustMem(t, tk, "memory_write", map[string]any{"content": long})
	id := memoryIDFromOutput(t, out)
	out = mustMem(t, tk, "memory_search", map[string]any{"query": "word"})
	if !strings.Contains(out, "- id: 1") || !strings.Contains(out, "…") {
		t.Fatalf("search summary missing id/ellipsis: %q", out)
	}
	if len(out) > 2*MaxMemorySnippetRunes*4 {
		t.Fatalf("search summary is not bounded: %d bytes", len(out))
	}
	if strings.Contains(out, strings.Repeat("word ", 300)) {
		t.Fatal("search result leaked unbounded memory content")
	}
	full := mustMem(t, tk, "memory_read", map[string]any{"id": id})
	if !strings.Contains(full, long) {
		t.Fatal("memory_read did not return the complete content")
	}
}

func TestMemoryWriteValidation(t *testing.T) {
	tk, _ := newMemoryToolkit(t)
	bad := []string{
		`{"description":"missing content"}`,
		`{"description":"empty content","content":""}`,
		`{"description":"blank content","content":"   \n\t "}`,
		`{"description":"numeric content","content":7}`,
		`{"description":"tags number","content":"x","tags":7}`,
		`{"description":"tags mixed","content":"x","tags":["ok",3]}`,
		`{"description":"tag control","content":"x","tags":["a\nb"]}`,
		`{"description":"too many tags","content":"x","tags":["1","2","3","4","5","6","7","8","9","10","11","12","13","14","15","16","17"]}`,
	}
	for _, raw := range bad {
		if _, err := callMem(t, tk, "memory_write", raw); err == nil {
			t.Errorf("memory_write(%s) succeeded, want error", raw)
		}
	}
	longTag, _ := json.Marshal(map[string]any{"description": "long tag", "content": "x", "tags": []string{strings.Repeat("t", MaxMemoryTagRunes+1)}})
	if _, err := callMem(t, tk, "memory_write", string(longTag)); err == nil || !strings.Contains(err.Error(), "longer than") {
		t.Errorf("long tag err = %v", err)
	}
	tooBig, _ := json.Marshal(map[string]any{"description": "too big", "content": strings.Repeat("x", MaxMemoryContentBytes+1)})
	if _, err := callMem(t, tk, "memory_write", string(tooBig)); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("oversized content err = %v", err)
	}
	nul, _ := json.Marshal(map[string]any{"description": "nul content", "content": "a\x00b"})
	if _, err := callMem(t, tk, "memory_write", string(nul)); err == nil || !strings.Contains(err.Error(), "NUL") {
		t.Errorf("NUL content err = %v", err)
	}
	// Limits on search/list.
	for _, raw := range []string{
		`{"description":"empty query","query":"  "}`,
		`{"description":"limit zero","query":"x","limit":0}`,
		`{"description":"limit high","query":"x","limit":51}`,
	} {
		if _, err := callMem(t, tk, "memory_search", raw); err == nil {
			t.Errorf("memory_search(%s) succeeded, want error", raw)
		}
	}
	for _, raw := range []string{
		`{"description":"list zero","limit":0}`,
		`{"description":"list high","limit":51}`,
		`{"description":"list type","limit":"3"}`,
	} {
		if _, err := callMem(t, tk, "memory_list", raw); err == nil {
			t.Errorf("memory_list(%s) succeeded, want error", raw)
		}
	}
	// All rejected writes left the store empty.
	if out := mustMem(t, tk, "memory_list", map[string]any{}); !strings.Contains(out, "No memories stored.") {
		t.Fatalf("rejected writes changed storage: %q", out)
	}
}

func TestMemorySearchUsesLiteralWildcardsNotSQL(t *testing.T) {
	tk, st := newMemoryToolkit(t)
	for _, content := range []string{
		"progress 100% done",
		"progress 100x done",
		"snake_case name",
		"snakeXcase name",
		"bang! now",
		"sql injection: '; DROP TABLE memories; --",
	} {
		mustMem(t, tk, "memory_write", map[string]any{"content": content})
	}
	out := mustMem(t, tk, "memory_search", map[string]any{"query": "100%"})
	if !strings.Contains(out, "results=1") || !strings.Contains(out, "progress 100% done") || strings.Contains(out, "100x done") {
		t.Fatalf("literal %% search = %q", out)
	}
	out = mustMem(t, tk, "memory_search", map[string]any{"query": "_"})
	if !strings.Contains(out, "results=1") || !strings.Contains(out, "snake_case") || strings.Contains(out, "snakeXcase") {
		t.Fatalf("literal _ search = %q", out)
	}
	out = mustMem(t, tk, "memory_search", map[string]any{"query": "!"})
	if !strings.Contains(out, "results=1") || !strings.Contains(out, "bang! now") {
		t.Fatalf("literal ! search = %q", out)
	}
	out = mustMem(t, tk, "memory_search", map[string]any{"query": "DROP TABLE"})
	if !strings.Contains(out, "results=1") || !strings.Contains(out, "sql injection") {
		t.Fatalf("SQL-looking query should be matched as data: %q", out)
	}
	all, err := st.ListMemories(context.Background(), 100)
	if err != nil || len(all) != 6 {
		t.Fatalf("memories after SQL-looking search = %d, %v; want 6 intact", len(all), err)
	}
	out = mustMem(t, tk, "memory_search", map[string]any{"query": "%"})
	if !strings.Contains(out, "results=1") || !strings.Contains(out, "100%") {
		t.Fatalf("bare %% must be literal: %q", out)
	}
}

func TestMemoryPersistsAcrossStoreReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mote.db")
	s1, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	tk1 := New(s1)
	id := memoryIDFromOutput(t, mustMem(t, tk1, "memory_write", map[string]any{"content": "persistent memory body", "tags": []string{"persist"}}))
	if id != 1 {
		t.Fatalf("id = %d", id)
	}
	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	tk2 := New(s2)
	out := mustMem(t, tk2, "memory_search", map[string]any{"query": "persistent"})
	if !strings.Contains(out, "- id: 1") || !strings.Contains(out, "persistent memory body") {
		t.Fatalf("search after reopen = %q", out)
	}
	out = mustMem(t, tk2, "memory_read", map[string]any{"id": id})
	if !strings.Contains(out, "persistent memory body") || !strings.Contains(out, "tags: persist") {
		t.Fatalf("read after reopen = %q", out)
	}
	next := memoryIDFromOutput(t, mustMem(t, tk2, "memory_write", map[string]any{"content": "second after reopen"}))
	if next != 2 {
		t.Fatalf("id after reopen = %d, want 2", next)
	}
	// A fresh file read confirms the row is in the shared SQLite database.
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database file missing: %v", err)
	}
}

func TestMemoryToolkitWithoutStore(t *testing.T) {
	tk := New(nil)
	for _, name := range []string{"memory_write", "memory_search", "memory_read", "memory_list"} {
		var args string
		switch name {
		case "memory_write":
			args = `{"description":"x","content":"x"}`
		case "memory_search":
			args = `{"description":"x","query":"x"}`
		case "memory_read":
			args = `{"description":"x","id":1}`
		default:
			args = `{"description":"x"}`
		}
		if _, err := callMem(t, tk, name, args); err == nil || !strings.Contains(err.Error(), "not configured") {
			t.Errorf("%s with nil store err = %v", name, err)
		}
	}
}
