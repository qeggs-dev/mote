package clientcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

type cliStreamFakeHost struct {
	mu        sync.Mutex
	streaming bool
	requests  []string
	texts     []string
}

func (h *cliStreamFakeHost) sawRequest(method, path string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range h.requests {
		if r == method+" "+path {
			return true
		}
	}
	return false
}

func (h *cliStreamFakeHost) server(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.requests = append(h.requests, r.Method+" "+r.URL.Path)
		h.mu.Unlock()
		path := r.URL.Path
		writeJSON := func(v any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}
		switch {
		case path == "/version":
			writeJSON(wire.VersionResponse{Version: "0.1.0-test", Protocol: version.Current})
		case path == "/api/v1/status":
			writeJSON(wire.StatusResponse{Status: "ok", PID: 42, Version: "0.1.0-test", Protocol: version.Current, SchemaVersion: 2, Workspace: "/workspace", SandboxMode: "workspace"})
		case path == "/api/v1/config" && r.Method == http.MethodGet:
			h.mu.Lock()
			streaming := h.streaming
			h.mu.Unlock()
			writeJSON(wire.ConfigResponse{BaseURL: "https://llm.example.test/v1", Model: "model-stream", APIKeySet: true, Streaming: streaming})
		case path == "/api/v1/sessions" && r.Method == http.MethodPost:
			writeJSON(wire.SessionResponse{Session: store.Session{ID: "ses_stream", Title: "stream test", CreatedAt: "2026-01-02T03:04:05Z", UpdatedAt: "2026-01-02T03:04:05Z"}})
		case path == "/api/v1/sessions/ses_stream/messages" && r.Method == http.MethodPost:
			var in wire.SendMessageRequest
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &in)
			h.mu.Lock()
			h.texts = append(h.texts, in.Text)
			h.mu.Unlock()
			writeJSON(wire.SendMessageResponse{
				Content: "nonstream reply", Steps: 1, Usage: llm.Usage{TotalTokens: 3},
				Messages: []llm.Message{{Role: llm.RoleUser, Content: in.Text}, {Role: llm.RoleAssistant, Content: "nonstream reply"}},
			})
		case path == "/api/v1/sessions/ses_stream/messages/stream" && r.Method == http.MethodPost:
			var in wire.SendMessageRequest
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &in)
			h.mu.Lock()
			h.texts = append(h.texts, in.Text)
			h.mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			fl, _ := w.(http.Flusher)
			send := func(ev wire.StreamEvent) {
				data, _ := json.Marshal(ev)
				_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, data)
				if fl != nil {
					fl.Flush()
				}
			}
			_, _ = io.WriteString(w, ": stream-open\n\n")
			if in.Text == "plain" {
				send(wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 1})
				send(wire.StreamEvent{Type: wire.StreamEventStepCompleted, Step: 1})
				resp := wire.SendMessageResponse{
					Content: "plain reply", Steps: 1,
					Messages: []llm.Message{{Role: llm.RoleUser, Content: in.Text}, {Role: llm.RoleAssistant, Content: "plain reply"}},
				}
				send(wire.StreamEvent{Type: wire.StreamEventDone, Response: &resp})
				return
			}
			if in.Text == "error" {
				send(wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 1})
				send(wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: "partial"})
				send(wire.StreamEvent{Type: wire.StreamEventError, Error: failure.New(failure.Internal, "stream boom")})
				return
			}
			send(wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 1})
			send(wire.StreamEvent{Type: wire.StreamEventReasoningDelta, Step: 1, Delta: "plan "})
			send(wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: "Hel"})
			send(wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: "lo"})
			send(wire.StreamEvent{Type: wire.StreamEventToolCallStarted, Step: 1, Index: 0, CallID: "c1", Name: "echo"})
			send(wire.StreamEvent{Type: wire.StreamEventToolCallCompleted, Step: 1, Index: 0, CallID: "c1", Name: "echo", Arguments: `{"text":"hi"}`})
			send(wire.StreamEvent{Type: wire.StreamEventToolResult, Step: 1, Index: 0, CallID: "c1", Name: "echo", Content: "echo:hi"})
			send(wire.StreamEvent{Type: wire.StreamEventStepCompleted, Step: 1})
			send(wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 2})
			send(wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 2, Delta: " done"})
			send(wire.StreamEvent{Type: wire.StreamEventStepCompleted, Step: 2})
			resp := wire.SendMessageResponse{
				Content: "Hello done", Steps: 2, ToolCalls: 1, Usage: llm.Usage{TotalTokens: 5},
				Messages: []llm.Message{
					{Role: llm.RoleUser, Content: in.Text},
					{Role: llm.RoleAssistant, Content: "Hello", ToolCalls: []llm.ToolCall{{ID: "c1", Name: "echo", Arguments: `{"text":"hi"}`}}},
					{Role: llm.RoleTool, Name: "echo", ToolCallID: "c1", Content: "echo:hi"},
					{Role: llm.RoleAssistant, Content: " done"},
				},
			}
			send(wire.StreamEvent{Type: wire.StreamEventDone, Response: &resp})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestANSILineModeStreamsIncrementallyWithoutEscapes(t *testing.T) {
	h := &cliStreamFakeHost{streaming: true}
	srv := h.server(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", Mode: CLIModeANSI,
		In: strings.NewReader("stream\n/quit\n"), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if strings.Contains(got, "\x1b") {
		t.Fatalf("ANSI stream mode emitted an escape byte: %q", got)
	}
	if !strings.Contains(got, "[thinking] plan ") {
		t.Errorf("reasoning delta not streamed: %q", got)
	}
	if !strings.Contains(got, "Hello done") {
		t.Errorf("streamed text missing: %q", got)
	}
	if strings.Count(got, "Hello done") != 1 {
		t.Errorf("assistant content duplicated: %q", got)
	}
	// Tool calls and results are printed from the final response, not skipped.
	if !strings.Contains(got, "→ echo") || !strings.Contains(got, "← echo: echo:hi") {
		t.Errorf("tool call/result lines missing: %q", got)
	}
	if !strings.Contains(got, "[1 tool call(s), 2 step(s), 5 tokens]") {
		t.Errorf("summary line missing: %q", got)
	}
	if !h.sawRequest(http.MethodPost, "/api/v1/sessions/ses_stream/messages/stream") {
		t.Error("streaming endpoint was not used")
	}
	if h.sawRequest(http.MethodPost, "/api/v1/sessions/ses_stream/messages") {
		t.Error("non-streaming endpoint was used while streaming was enabled")
	}
	if errOut.Len() != 0 {
		t.Errorf("unexpected stderr: %s", errOut.String())
	}
}

func TestLineModeFallsBackToFinalResponseWhenNoDeltas(t *testing.T) {
	h := &cliStreamFakeHost{streaming: true}
	srv := h.server(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok",
		In: strings.NewReader("plain\n/quit\n"), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if strings.Count(got, "plain reply") != 1 {
		t.Errorf("expected final rendering exactly once without deltas: %q", got)
	}
	if !h.sawRequest(http.MethodPost, "/api/v1/sessions/ses_stream/messages/stream") {
		t.Error("stream endpoint should still be used (Chat-only providers yield a done-only stream)")
	}
}

func TestLineModeStreamingErrorPrintsPartialThenError(t *testing.T) {
	h := &cliStreamFakeHost{streaming: true}
	srv := h.server(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok",
		In: strings.NewReader("error\n/quit\n"), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "partial") {
		t.Errorf("partial delta missing before error: %q", out.String())
	}
	if !strings.Contains(errOut.String(), "stream boom") {
		t.Errorf("error not reported to stderr: %q", errOut.String())
	}
}

func TestStreamingDisabledUsesOriginalNonStreamingEndpoint(t *testing.T) {
	h := &cliStreamFakeHost{streaming: false}
	srv := h.server(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok",
		In: strings.NewReader("hey\n/quit\n"), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "nonstream reply") {
		t.Errorf("non-stream reply missing: %q", out.String())
	}
	if h.sawRequest(http.MethodPost, "/api/v1/sessions/ses_stream/messages/stream") {
		t.Error("stream endpoint used while config streaming=false")
	}
	if !h.sawRequest(http.MethodPost, "/api/v1/sessions/ses_stream/messages") {
		t.Error("legacy non-streaming endpoint not used")
	}
}

// --- TUI live rendering unit tests -----------------------------------------

func newStreamingVimUI() *vimUI {
	u := newVimUI(80, 24, &logView{})
	u.setLanguage("zh-CN")
	u.busy = true
	u.activeSeq = 7
	u.nextSeq = 7
	u.spin = 0
	return u
}

func TestTUIStreamEventsRenderLiveThenConvergeWithoutDuplication(t *testing.T) {
	u := newStreamingVimUI()
	if u.applyStreamEvent(99, wire.StreamEvent{Type: wire.StreamEventTextDelta, Delta: "stale"}) {
		t.Fatal("stale event accepted")
	}
	if u.live.active {
		t.Fatal("stale event activated live block")
	}
	events := []wire.StreamEvent{
		{Type: wire.StreamEventStepStarted, Step: 1},
		{Type: wire.StreamEventReasoningDelta, Step: 1, Delta: "think about it"},
		{Type: wire.StreamEventTextDelta, Step: 1, Delta: "Hel"},
		{Type: wire.StreamEventTextDelta, Step: 1, Delta: "lo"},
		{Type: wire.StreamEventToolCallStarted, Step: 1, Index: 0, CallID: "c1", Name: "read_file"},
		{Type: wire.StreamEventToolCallCompleted, Step: 1, Index: 0, CallID: "c1", Name: "read_file", Arguments: `{"path":"a.txt"}`},
	}
	for _, ev := range events {
		if !u.applyStreamEvent(7, ev) {
			t.Fatalf("event %s rejected for active sequence", ev.Type)
		}
	}
	frame := u.renderFrame()
	for _, want := range []string{"流式输出", "第 1 步", "思考中", "think about it", "Hello", "→ read_file", "运行中"} {
		if !strings.Contains(frame, want) {
			t.Errorf("live frame missing %q", want)
		}
	}
	if len(u.log.blocks) != 0 {
		t.Errorf("live deltas must not be appended to the transcript log: %d blocks", len(u.log.blocks))
	}
	if !u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventToolResult, Step: 1, Index: 0, CallID: "c1", Name: "read_file", Content: "contents"}) {
		t.Fatal("tool_result rejected")
	}
	if !strings.Contains(u.renderFrame(), "完成") {
		t.Error("tool result did not switch live tool state to completed")
	}

	// finishChat clears the live block and renders the final entries once.
	turn := wire.SendMessageResponse{Content: "Hello final", Steps: 1, ToolCalls: 1, Usage: llm.Usage{TotalTokens: 9},
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: "hi"},
			{Role: llm.RoleAssistant, Content: "Hello final"},
		}}
	if !u.finishChat(chatResult{seq: 7, current: "ses_stream", turn: &turn}) {
		t.Fatal("finishChat rejected active result")
	}
	if u.live.active {
		t.Fatal("live block still active after finishChat")
	}
	finalFrame := u.renderFrame()
	if strings.Contains(finalFrame, "流式输出") {
		t.Error("live block marker still rendered after finish")
	}
	if strings.Count(finalFrame, "Hello final") != 1 {
		t.Errorf("final assistant content rendered %d times, want 1", strings.Count(finalFrame, "Hello final"))
	}
	if strings.Contains(finalFrame, "think about it") {
		t.Error("transient reasoning leaked into final transcript")
	}
}

func TestTUIInterruptAndErrorClearLiveBlock(t *testing.T) {
	u := newStreamingVimUI()
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: "partial words"})
	if !u.live.active || !strings.Contains(u.renderFrame(), "partial words") {
		t.Fatal("live text not rendered before interrupt")
	}
	u.interrupt()
	if u.live.active {
		t.Fatal("interrupt did not clear live block")
	}
	if strings.Contains(u.renderFrame(), "partial words") {
		t.Error("interrupted partial text still rendered as live block")
	}
	if !strings.Contains(u.renderFrame(), "已中断回复") {
		t.Error("interrupt message missing from transcript")
	}

	u2 := newStreamingVimUI()
	u2.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: "will fail"})
	if !u2.finishChat(chatResult{seq: 7, err: errors.New("boom")}) {
		t.Fatal("finishChat with error rejected")
	}
	if u2.live.active {
		t.Fatal("error finish did not clear live block")
	}
	frame := u2.renderFrame()
	if strings.Contains(frame, "will fail") {
		t.Error("failed partial text still rendered after error cleanup")
	}
	if !strings.Contains(frame, "boom") {
		t.Error("error message missing after failed turn")
	}
}

func TestStreamEventsAfterInterruptAreIgnored(t *testing.T) {
	u := newStreamingVimUI()
	u.interrupt()
	if u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: "late"}) {
		t.Fatal("late event accepted after interrupt cleared active sequence")
	}
	if u.live.active {
		t.Fatal("late event created a live block")
	}
}
