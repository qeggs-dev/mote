package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/store"
)

// TestAgentEditsWorkspaceFileThroughCLI proves the second-phase acceptance
// criterion with the real binary: configure an OpenAI-compatible endpoint,
// chat through the CLI, and let the Agent call edit_file inside its cwd.
func TestAgentEditsWorkspaceFileThroughCLI(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "greeting.txt")
	if err := os.WriteFile(target, []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	toolCall := `{"id":"chatcmpl-tool","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"","reasoning_content":"CLI test reasoning: edit greeting.txt.","tool_calls":[{"id":"call_edit_1","type":"function","function":{"name":"edit_file","arguments":"{\"description\":\"Update greeting.txt to say hello mote using edit_file\",\"path\":\"greeting.txt\",\"old_text\":\"hello world\",\"new_text\":\"hello mote\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`
	final := `{"id":"chatcmpl-final","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"I edited greeting.txt.","reasoning_content":"CLI test reasoning: confirm edit."},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":3,"total_tokens":23}}`

	var mu sync.Mutex
	var bodies []map[string]any
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		mu.Lock()
		bodies = append(bodies, decoded)
		n := len(bodies)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = io.WriteString(w, toolCall)
		} else {
			_, _ = io.WriteString(w, final)
		}
	}))
	defer llmSrv.Close()

	input := fmt.Sprintf("/config set %s/v1 model-edit sk-e2e-test\nplease edit greeting.txt\n/quit\n", llmSrv.URL)
	res := runMote(t, dir, input, "--workspace", dir)
	if res.code != 0 {
		t.Fatalf("mote exit=%d\nstdout=%s\nstderr=%s", res.code, res.stdout, res.stderr)
	}
	if !strings.Contains(res.stdout, "I edited greeting.txt.") {
		t.Fatalf("CLI did not show final assistant message:\n%s", res.stdout)
	}
	if strings.Contains(res.stdout, "sk-e2e-test") || strings.Contains(res.stderr, "sk-e2e-test") {
		t.Fatal("CLI output leaked the API key")
	}
	if !strings.Contains(res.stderr, "__  __") || !strings.Contains(res.stderr, "mote - a small local coding agent") {
		t.Fatalf("Host startup banner missing from stderr: %s", res.stderr)
	}
	after, err := os.ReadFile(target)
	if err != nil || string(after) != "hello mote\n" {
		t.Fatalf("greeting.txt = %q, %v; want edited content", after, err)
	}

	mu.Lock()
	n := len(bodies)
	mu.Unlock()
	if n != 2 {
		t.Fatalf("provider was called %d times, want 2", n)
	}
	// The turn is persisted in the same single SQLite file.
	s, err := store.Open(filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("open database after exit: %v", err)
	}
	defer s.Close()
	sessions, err := s.ListSessions(context.Background())
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions = %+v, %v", sessions, err)
	}
	msgs, err := s.ListMessages(context.Background(), sessions[0].ID)
	if err != nil || len(msgs) != 4 {
		t.Fatalf("messages = %d, %v", len(msgs), err)
	}
	if msgs[2].ToolCallID != "call_edit_1" || msgs[3].Content != "I edited greeting.txt." {
		t.Fatalf("persisted messages = %+v", msgs)
	}
	if !strings.HasPrefix(msgs[2].Content, "Purpose: Update greeting.txt to say hello mote using edit_file\n") {
		t.Fatalf("persisted tool result missing Purpose line: %q", msgs[2].Content)
	}
	if msgs[1].Reasoning != "" || msgs[3].Reasoning != "" {
		t.Fatalf("model-visible messages leaked reasoning: %+v", msgs)
	}
	entries, err := s.ListLog(context.Background(), sessions[0].ID)
	if err != nil || len(entries) != 5 {
		t.Fatalf("session log entries = %d, %v", len(entries), err)
	}
	var first sessionlog.AssistantMessageData
	if err := sessionlog.DecodeData(entries[1], &first); err != nil || first.Reasoning != "CLI test reasoning: edit greeting.txt." || len(first.ToolCalls) != 1 {
		t.Fatalf("persisted reasoning log = %+v, %v", first, err)
	}
}
