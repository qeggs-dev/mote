package host

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/sse"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

// fakeStreamingOpenAI serves both request shapes. When the request asks for
// stream:true it writes SSE frames; otherwise it writes the classic JSON body.
func fakeStreamingOpenAI(t *testing.T, text string, seen *[]bool, mu *sync.Mutex) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		stream, _ := decoded["stream"].(bool)
		mu.Lock()
		*seen = append(*seen, stream)
		mu.Unlock()
		if !stream {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(fakeOpenAITextResponse(text, 11, 3))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		send := func(v any) {
			data, _ := json.Marshal(v)
			_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
			if fl != nil {
				fl.Flush()
			}
		}
		mid := len(text) / 2
		send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"reasoning_content": "thought-"}}}})
		send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": text[:mid]}}}})
		send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": text[mid:]}}}})
		send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "stop"}}})
		send(map[string]any{"choices": []any{}, "usage": map[string]any{"prompt_tokens": 11, "completion_tokens": 3, "total_tokens": 14}})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if fl != nil {
			fl.Flush()
		}
	}))
}

func decodeSSE(t *testing.T, body string) []wire.StreamEvent {
	t.Helper()
	reader := sse.NewReader(strings.NewReader(body))
	var out []wire.StreamEvent
	for {
		ev, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("parse SSE: %v", err)
		}
		if ev.Data == "" {
			continue
		}
		var se wire.StreamEvent
		if err := json.Unmarshal([]byte(ev.Data), &se); err != nil {
			t.Fatalf("decode SSE event %q: %v", ev.Data, err)
		}
		if ev.Name != se.Type {
			t.Errorf("SSE event name %q != payload type %q", ev.Name, se.Type)
		}
		out = append(out, se)
	}
	return out
}

func configureStreamTest(t *testing.T, h http.Handler, llmSrv *httptest.Server) (sessionID string) {
	t.Helper()
	w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: llmSrv.URL + "/v1", Model: "stream-model", APIKey: "sk-stream",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	}
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "stream test"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create session = %d %s", w.Code, w.Body.String())
	}
	var created wire.SessionResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	return created.Session.ID
}

func TestStreamEndpointEmitsDeltasAndDoneWhileLegacyStaysNonStreaming(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()
	var mu sync.Mutex
	var seen []bool
	llmSrv := fakeStreamingOpenAI(t, "Hello stream", &seen, &mu)
	defer llmSrv.Close()
	sid := configureStreamTest(t, h, llmSrv)

	// Config default is streaming on.
	w := jsonCall(t, h, http.MethodGet, "/api/v1/config", nil)
	var cfg wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if !cfg.Streaming {
		t.Fatal("default config streaming = false, want true")
	}

	// Legacy endpoint: complete JSON and a non-streaming provider request.
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+sid+"/messages", wire.SendMessageRequest{Text: "legacy"})
	if w.Code != http.StatusOK {
		t.Fatalf("legacy send = %d %s", w.Code, w.Body.String())
	}
	var legacy wire.SendMessageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &legacy); err != nil || legacy.Content != "Hello stream" {
		t.Fatalf("legacy response = %+v (%v)", legacy, err)
	}

	// Streaming endpoint: SSE events, final response identical in shape.
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+sid+"/messages/stream", wire.SendMessageRequest{Text: "stream"})
	if w.Code != http.StatusOK {
		t.Fatalf("stream send = %d %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	events := decodeSSE(t, w.Body.String())
	counts := map[string]int{}
	var text, reasoning string
	var done *wire.SendMessageResponse
	for _, ev := range events {
		counts[ev.Type]++
		switch ev.Type {
		case wire.StreamEventTextDelta:
			text += ev.Delta
		case wire.StreamEventReasoningDelta:
			reasoning += ev.Delta
		case wire.StreamEventDone:
			if ev.Response == nil {
				t.Fatal("done event missing response")
			}
			done = ev.Response
		}
	}
	if text != "Hello stream" || reasoning != "thought-" {
		t.Errorf("deltas text=%q reasoning=%q", text, reasoning)
	}
	if counts[wire.StreamEventStepStarted] != 1 || counts[wire.StreamEventStepCompleted] != 1 || counts[wire.StreamEventDone] != 1 {
		t.Errorf("event counts = %v", counts)
	}
	if done == nil || done.Content != "Hello stream" || done.Steps != 1 || done.Usage.TotalTokens != 14 {
		t.Fatalf("done response = %+v", done)
	}
	if len(done.Entries) == 0 || len(done.Messages) == 0 {
		t.Errorf("done response missing final entries/messages")
	}
	// done is emitted last.
	if events[len(events)-1].Type != wire.StreamEventDone {
		t.Errorf("last event = %s, want done", events[len(events)-1].Type)
	}

	mu.Lock()
	gotFlags := append([]bool{}, seen...)
	mu.Unlock()
	if len(gotFlags) != 2 || gotFlags[0] != false || gotFlags[1] != true {
		t.Errorf("provider stream flags = %v, want [false true]", gotFlags)
	}
}

func TestStreamingPerModelSettingTogglePersists(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()
	var mu sync.Mutex
	var seen []bool
	llmSrv := fakeStreamingOpenAI(t, "off-path", &seen, &mu)
	defer llmSrv.Close()
	sid := configureStreamTest(t, h, llmSrv)

	off := false
	w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: llmSrv.URL + "/v1", Model: "stream-model", Streaming: &off,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("disable streaming = %d %s", w.Code, w.Body.String())
	}
	var cfg wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if cfg.Streaming {
		t.Fatal("streaming remains true after disabling")
	}

	// The stream endpoint still works when the setting is off, but the turn
	// uses the non-streaming provider path and emits no text/reasoning deltas;
	// the terminal done event still carries the full response.
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+sid+"/messages/stream", wire.SendMessageRequest{Text: "off"})
	if w.Code != http.StatusOK {
		t.Fatalf("stream-off send = %d %s", w.Code, w.Body.String())
	}
	events := decodeSSE(t, w.Body.String())
	for _, ev := range events {
		if ev.Type == wire.StreamEventTextDelta || ev.Type == wire.StreamEventReasoningDelta {
			t.Errorf("non-streaming setting emitted a delta event: %+v", ev)
		}
	}
	if events[len(events)-1].Type != wire.StreamEventDone || events[len(events)-1].Response == nil || events[len(events)-1].Response.Content != "off-path" {
		t.Fatalf("stream-off events = %+v", events)
	}
	mu.Lock()
	if len(seen) != 1 || seen[0] != false {
		t.Errorf("provider stream flags with setting off = %v", seen)
	}
	mu.Unlock()

	// Switching to another model gets that model's own default (streaming on)
	// and does not overwrite the first model's explicit false.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: llmSrv.URL + "/v1", Model: "other-model"})
	if w.Code != http.StatusOK {
		t.Fatalf("switch model = %d %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if !cfg.Streaming {
		t.Error("new model should default to streaming on")
	}
	// Omit streaming when switching back: the stored false is retained.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: llmSrv.URL + "/v1", Model: "stream-model"})
	if w.Code != http.StatusOK {
		t.Fatalf("switch back = %d %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if cfg.Streaming {
		t.Error("omitting streaming must retain the model's stored false")
	}
	// Legacy endpoint still runs non-streaming regardless.
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+sid+"/messages", wire.SendMessageRequest{Text: "legacy-off"})
	if w.Code != http.StatusOK {
		t.Fatalf("legacy send = %d %s", w.Code, w.Body.String())
	}
	mu.Lock()
	if len(seen) != 2 || seen[1] != false {
		t.Errorf("legacy request should not stream: %v", seen)
	}
	mu.Unlock()
}

func TestStreamEndpointReportsProviderErrorAsSSEEvent(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "provider down sk-bad", http.StatusBadGateway)
	}))
	defer llmSrv.Close()
	sid := configureStreamTest(t, h, llmSrv)
	w := jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+sid+"/messages/stream", wire.SendMessageRequest{Text: "fail"})
	if w.Code != http.StatusOK {
		t.Fatalf("stream status = %d %s", w.Code, w.Body.String())
	}
	events := decodeSSE(t, w.Body.String())
	if len(events) == 0 || events[len(events)-1].Type != wire.StreamEventError {
		t.Fatalf("events = %+v, want terminal error", events)
	}
	last := events[len(events)-1]
	if last.Error == nil || !strings.Contains(last.Error.Message, "HTTP 502") {
		t.Errorf("error payload = %+v", last.Error)
	}
	for _, ev := range events {
		if ev.Type == wire.StreamEventDone {
			t.Error("done must not follow an error")
		}
	}
	// Validation errors before the stream starts remain ordinary JSON errors.
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+sid+"/messages/stream", wire.SendMessageRequest{Text: "  "})
	if w.Code != http.StatusBadRequest {
		t.Errorf("blank text stream status = %d", w.Code)
	}
}

func TestStreamDisconnectCancelsTurnAndUnregisters(t *testing.T) {
	a, st := newTestAPI(t)
	h := a.Handler()
	_ = st
	started := make(chan struct{})
	llmCanceled := make(chan struct{})
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		if decoded["stream"] != true {
			http.Error(w, "unexpected non-stream request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"first"}}]}`+"\n\n")
		if fl != nil {
			fl.Flush()
		}
		close(started)
		<-r.Context().Done()
		close(llmCanceled)
	}))
	defer llmSrv.Close()
	// Configure and create the session via the API handler.
	w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: llmSrv.URL + "/v1", Model: "m", APIKey: "k"})
	if w.Code != http.StatusOK {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	}
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "disconnect"})
	var created wire.SessionResponse
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	sid := created.Session.ID

	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/api/v1/sessions/"+sid+"/messages/stream", strings.NewReader(`{"text":"go"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set(wire.ProtocolHeader, version.Current.String())
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	reader := sse.NewReader(resp.Body)
	gotDelta := false
	for {
		ev, err := reader.Next()
		if err != nil {
			break
		}
		if strings.Contains(ev.Data, `"text_delta"`) {
			gotDelta = true
			break
		}
	}
	if !gotDelta {
		t.Fatal("did not receive first text delta before disconnect")
	}
	<-started
	cancel()
	_ = resp.Body.Close()
	select {
	case <-llmCanceled:
	case <-time.After(5 * time.Second):
		t.Fatal("provider request was not cancelled after client disconnect")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if a.currentTurn(sid) == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("active turn still registered after client disconnect")
}
