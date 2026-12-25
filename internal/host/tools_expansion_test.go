package host

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/wire"
)

// TestHostWiresSearchChunkMemoryAndShellLogTools drives a real Host turn with
// a fake OpenAI-compatible endpoint: every newly registered tool family is
// invoked through the ordinary agent loop and its result is checked against
// the SQLite store / workspace afterward.
func TestHostWiresSearchChunkMemoryAndShellLogTools(t *testing.T) {
	a, st := newTestAPI(t)
	root := t.TempDir()
	a.workdir = root
	initialNotes := "alpha\nneedle one\nbeta\nneedle two\n"
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte(initialNotes), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "other.go"), []byte("package sub\n// needle in go\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var requests []map[string]any
	shellIDRe := regexp.MustCompile(`shell_log_id: (\d+)`)
	shellID := int64(0)
	shellCmd := "Write-Output 'shell-out'; [Console]::Error.WriteLine('shell-err')"
	if runtime.GOOS != "windows" {
		shellCmd = "printf 'shell-out\n'; printf 'shell-err\n' >&2"
	}

	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		if err := json.Unmarshal(body, &decoded); err != nil {
			t.Errorf("provider request JSON: %v", err)
			return
		}
		mu.Lock()
		requests = append(requests, decoded)
		n := len(requests)
		mu.Unlock()

		msgs := openAIRequestMessages(decoded)
		lastTool := ""
		if len(msgs) > 0 && msgs[len(msgs)-1]["role"] == "tool" {
			lastTool = openAIRequestMessageText(msgs[len(msgs)-1])
		}
		call := func(id, name string, args map[string]any) {
			raw, _ := json.Marshal(args)
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse(id, name, string(raw), 20, 5))
		}
		check := func(label string, wants ...string) {
			for _, want := range wants {
				if !strings.Contains(lastTool, want) {
					t.Errorf("%s: previous tool result missing %q:\n%s", label, want, lastTool)
				}
			}
		}

		switch n {
		case 1:
			call("call_glob", "glob", map[string]any{"description": "Find Go files in the workspace", "pattern": "**/*.go"})
		case 2:
			check("glob", "sub/other.go", "1 match(es)")
			call("call_grep", "grep", map[string]any{"description": "Search Go files for needle", "pattern": "needle", "include": "*.go"})
		case 3:
			check("grep", "sub/other.go:2:4: // needle in go")
			call("call_read_chunk", "read_file", map[string]any{"description": "Read the middle lines of notes.txt", "path": "notes.txt", "offset": 2, "limit": 2})
		case 4:
			check("read_file chunk", "[read_file chunk]", "lines=2-3", "next_offset=4", "needle one\nbeta\n")
			call("call_append", "write_file", map[string]any{"description": "Append a trailing notes line", "path": "notes.txt", "content": "needle appended\n", "append": true})
		case 5:
			check("write_file append", "Appended 16 bytes", "total 49 bytes")
			call("call_shell", "shell", map[string]any{"description": "Run a shell command with both streams", "command": shellCmd})
		case 6:
			check("shell", "shell_log_id: ", "shell_log_view: use read_shell_log(", "shell-out", "shell-err")
			m := shellIDRe.FindStringSubmatch(lastTool)
			if len(m) != 2 {
				t.Errorf("shell result did not contain a parseable shell_log_id:\n%s", lastTool)
				writeFakeOpenAIResponse(w, fakeOpenAITextResponse("missing shell log id", 1, 1))
				return
			}
			id, err := strconv.ParseInt(m[1], 10, 64)
			if err != nil {
				t.Errorf("parse shell_log_id %q: %v", m[1], err)
			}
			shellID = id
			call("call_read_log", "read_shell_log", map[string]any{"description": "Page the stored shell stdout", "id": id, "stream": "stdout", "offset": 0, "limit": 4})
		case 7:
			check("read_shell_log", "shell_log_id: "+strconv.FormatInt(shellID, 10), "stream: stdout", "has_more: true", "stdout (offset 0, 4 of ", "shel")
			call("call_mem_write", "memory_write", map[string]any{"description": "Remember the integration fact", "content": "Host integration memory: use grep for code search", "tags": []string{"host", "integration"}})
		case 8:
			check("memory_write", "memory_id: 1", "Saved memory 1")
			call("call_mem_search", "memory_search", map[string]any{"description": "Find the integration memory", "query": "integration"})
		case 9:
			check("memory_search", "- id: 1 | tags: host, integration", "Host integration memory")
			call("call_mem_read", "memory_read", map[string]any{"description": "Read memory 1 in full", "id": 1})
		case 10:
			check("memory_read", "content:\nHost integration memory: use grep for code search", "tags: host, integration")
			call("call_mem_list", "memory_list", map[string]any{"description": "List stored memories", "limit": 5})
		case 11:
			check("memory_list", "memory_list: 1 memories", "- id: 1 | tags: host, integration")
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("All tool families work", 30, 5))
		case 12:
			call("call_mem_search_again", "memory_search", map[string]any{"description": "Recall from the previous session", "query": "integration"})
		case 13:
			check("memory_search across sessions", "- id: 1 | tags: host, integration", "Host integration memory")
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("Found memory 1 across sessions", 30, 5))
		default:
			t.Errorf("unexpected provider request #%d", n)
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	}))
	defer provider.Close()

	h := a.Handler()
	w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: provider.URL + "/v1", Model: "fake-model", APIKey: "sk-test",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	}
	created := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "tools expansion"})
	if created.Code != http.StatusCreated {
		t.Fatalf("create session = %d %s", created.Code, created.Body.String())
	}
	var createdBody wire.SessionResponse
	if err := json.Unmarshal(created.Body.Bytes(), &createdBody); err != nil {
		t.Fatal(err)
	}
	sid := createdBody.Session.ID

	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+sid+"/messages", wire.SendMessageRequest{Text: "Exercise all new tools"})
	if w.Code != http.StatusOK {
		t.Fatalf("send message = %d %s", w.Code, w.Body.String())
	}
	var first wire.SendMessageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if first.Content != "All tool families work" {
		t.Fatalf("final content = %q", first.Content)
	}
	if first.Steps != 11 || first.ToolCalls != 10 {
		t.Fatalf("steps=%d tool_calls=%d, want 11 and 10", first.Steps, first.ToolCalls)
	}
	toolMsgs := 0
	for _, m := range first.Messages {
		if m.Role == "tool" {
			toolMsgs++
			if !strings.HasPrefix(m.Content, "Purpose: ") {
				t.Errorf("tool message lacks Purpose prefix: %q", m.Content)
			}
		}
	}
	if toolMsgs != 10 {
		t.Fatalf("model-visible tool messages = %d, want 10", toolMsgs)
	}

	// The append really changed the workspace file and preserved the earlier chunks.
	got, err := os.ReadFile(filepath.Join(root, "notes.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != initialNotes+"needle appended\n" {
		t.Fatalf("notes.txt after append = %q", got)
	}

	ctx := context.Background()
	list, err := st.ListShellLogs(ctx, 10)
	if err != nil || len(list) != 1 || list[0].ID != shellID {
		t.Fatalf("shell logs = %+v, %v; want id %d", list, err, shellID)
	}
	entry, err := st.GetShellLog(ctx, shellID)
	if err != nil {
		t.Fatal(err)
	}
	if entry.ExitCode != 0 || entry.TimedOut || entry.Truncated || entry.Command != shellCmd || entry.Cwd == "" || entry.CreatedAt == "" {
		t.Fatalf("stored shell log = %+v", entry)
	}
	if !strings.Contains(string(entry.Stdout), "shell-out") || !strings.Contains(string(entry.Stderr), "shell-err") {
		t.Fatalf("stored streams = stdout %q stderr %q", entry.Stdout, entry.Stderr)
	}
	mems, err := st.SearchMemories(ctx, "integration", 10)
	if err != nil || len(mems) != 1 {
		t.Fatalf("stored memories = %+v, %v", mems, err)
	}
	if mems[0].Content != "Host integration memory: use grep for code search" || strings.Join(mems[0].Tags, ",") != "host,integration" {
		t.Fatalf("stored memory = %+v", mems[0])
	}

	// A brand-new session can recall the memory written in the first session.
	created2 := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "recall"})
	if created2.Code != http.StatusCreated {
		t.Fatalf("create second session = %d %s", created2.Code, created2.Body.String())
	}
	var created2Body wire.SessionResponse
	if err := json.Unmarshal(created2.Body.Bytes(), &created2Body); err != nil {
		t.Fatal(err)
	}
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+created2Body.Session.ID+"/messages", wire.SendMessageRequest{Text: "Recall an earlier memory"})
	if w.Code != http.StatusOK {
		t.Fatalf("second send message = %d %s", w.Code, w.Body.String())
	}
	var second wire.SendMessageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &second); err != nil {
		t.Fatal(err)
	}
	if second.Content != "Found memory 1 across sessions" || second.ToolCalls != 1 {
		t.Fatalf("second turn = %q, tool_calls=%d", second.Content, second.ToolCalls)
	}
	foundRecall := false
	for _, m := range second.Messages {
		if m.Role == "tool" && strings.Contains(m.Content, "Host integration memory: use grep for code search") {
			foundRecall = true
		}
	}
	if !foundRecall {
		t.Fatalf("second session did not receive the memory content: %+v", second.Messages)
	}

	mu.Lock()
	total := len(requests)
	firstReq := requests[0]
	firstToolNames := openAIRequestToolNames(firstReq)
	mu.Unlock()
	if total != 13 {
		t.Fatalf("provider saw %d requests, want 13", total)
	}
	allNames := []string{
		"list_dir", "read_file", "write_file", "edit_file", "glob", "grep", "shell", "read_shell_log",
		"memory_write", "memory_search", "memory_read", "memory_list", "subagent", "title",
		"async_run", "wait_task", "task_status", "task_list", "cancel_task",
		"list_dir_elevated", "read_file_elevated", "write_file_elevated", "edit_file_elevated",
		"glob_elevated", "grep_elevated", "shell_elevated",
	}
	if len(firstToolNames) != len(allNames) {
		t.Fatalf("first provider request exposes %d tools, want %d: %v", len(firstToolNames), len(allNames), firstToolNames)
	}
	for _, want := range allNames {
		if !requestToolNamesContain(firstToolNames, want) {
			t.Errorf("first provider request lacks tool %q: %v", want, firstToolNames)
		}
	}
	rawTools, _ := firstReq["tools"].([]any)
	for _, raw := range rawTools {
		m, _ := raw.(map[string]any)
		fn, _ := m["function"].(map[string]any)
		name, _ := fn["name"].(string)
		params, _ := fn["parameters"].(map[string]any)
		if params == nil {
			t.Errorf("%s: missing parameters schema", name)
			continue
		}
		apRaw, hasAP := params["additionalProperties"]
		ap, _ := apRaw.(bool)
		if !hasAP || ap {
			t.Errorf("%s: additionalProperties must be present and false", name)
		}
		required, _ := params["required"].([]any)
		hasDescription := false
		for _, entry := range required {
			if s, _ := entry.(string); s == "description" {
				hasDescription = true
			}
		}
		if !hasDescription {
			t.Errorf("%s: description is not listed as required in the registered schema", name)
		}
	}
}
