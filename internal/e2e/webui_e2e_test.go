package e2e_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/childenv"
	"github.com/qeggs-dev/mote/internal/clientweb"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/wire"
)

// TestWebUIBrowserAPIDrivesRealHostAndEditsFile exercises the complete third
// client path: WebUI cookie auth -> same-origin browser API -> real Host
// binary -> Agent loop -> file tool edit -> persisted session.
func TestWebUIBrowserAPIDrivesRealHostAndEditsFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "greeting.txt")
	if err := os.WriteFile(target, []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	toolCall := `{"id":"chatcmpl-web-tool","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"","reasoning_content":"I should change greeting.txt to hello webui.\nIt currently says hello world.\nThen I will replace the line, verify the file, and report the result.\nThis additional sentence makes the single-line preview long enough that the summary must show an ellipsis instead of wrapping onto a second visual line.","tool_calls":[{"id":"call_web_edit","type":"function","function":{"name":"edit_file","arguments":"{\"description\":\"Update greeting.txt to say hello webui\",\"path\":\"greeting.txt\",\"old_text\":\"hello world\",\"new_text\":\"hello webui\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"prompt_cache_hit_tokens":8}}`
	final := `{"id":"chatcmpl-web-final","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"WebUI 已编辑 greeting.txt。","reasoning_content":"The edit succeeded; report it."},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":3,"total_tokens":23,"prompt_cache_hit_tokens":16}}`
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
		time.Sleep(25 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = io.WriteString(w, toolCall)
		} else {
			_, _ = io.WriteString(w, final)
		}
	}))
	defer llmSrv.Close()

	// Start the real compiled Host process directly, using a known temporary token.
	const hostToken = "web-e2e-host-token"
	hostCtx, cancelHost := context.WithCancel(context.Background())
	defer cancelHost()
	host := exec.CommandContext(hostCtx, moteBin, "--role", "host", "--db", filepath.Join(dir, "webui.db"), "--workspace", dir)
	host.Dir = dir
	host.Env = childenv.Sanitized(os.Environ(), map[string]string{"MOTE_HOST_TOKEN": hostToken})
	stdout, err := host.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var hostErr bytes.Buffer
	host.Stderr = &hostErr
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	hostExited := make(chan error, 1)
	go func() { hostExited <- host.Wait() }()
	hostStopped := false
	defer func() {
		_ = host.Process.Kill()
		if !hostStopped {
			select {
			case <-hostExited:
			case <-time.After(2 * time.Second):
			}
		}
	}()

	readyLine := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		readyLine <- strings.TrimSpace(line)
	}()
	var line string
	select {
	case line = <-readyLine:
	case <-time.After(10 * time.Second):
		t.Fatalf("Host never became ready; stderr=%s", hostErr.String())
	}
	var ready wire.ReadyMessage
	if err := json.Unmarshal([]byte(line), &ready); err != nil {
		t.Fatalf("ready line %q: %v", line, err)
	}
	if ready.Type != "ready" || ready.URL == "" {
		t.Fatalf("ready = %+v", ready)
	}

	// Run the real WebUI Client in-process against that Host.
	webCtx, cancelWeb := context.WithCancel(context.Background())
	pr, pw := io.Pipe()
	webErr := make(chan error, 1)
	go func() {
		webErr <- clientweb.Run(webCtx, clientweb.Options{HostURL: ready.URL, Token: hostToken, Out: pw})
	}()
	webLine := make(chan string, 1)
	go func() {
		l, _ := bufio.NewReader(pr).ReadString('\n')
		webLine <- strings.TrimSpace(l)
	}()
	select {
	case line = <-webLine:
	case <-time.After(10 * time.Second):
		t.Fatal("WebUI did not print its URL")
	}
	if !strings.HasPrefix(line, "mote web: ") {
		t.Fatalf("web banner = %q; host stderr=%s", line, hostErr.String())
	}
	webURL := strings.TrimPrefix(line, "mote web: ")
	webLang := os.Getenv("MOTE_WEBUI_LANG")
	if webLang == "" {
		webLang = "zh-CN"
	}
	webURL += "&lang=" + url.QueryEscape(webLang)
	webStopped := false
	defer func() {
		cancelWeb()
		if !webStopped {
			select {
			case <-webErr:
			case <-time.After(5 * time.Second):
			}
		}
	}()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	resp, err := client.Get(webURL)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Contains(page, []byte("message-input")) {
		t.Fatalf("WebUI page = %d: %s", resp.StatusCode, string(page))
	}

	call := func(method, path string, body any) (int, []byte) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			data, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(data)
		}
		req, err := http.NewRequest(method, "http://"+resp.Request.URL.Host+path, reader)
		if err != nil {
			t.Fatal(err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if method != http.MethodGet {
			req.Header.Set("X-Mote-Web", "1")
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		return res.StatusCode, data
	}

	code, data := call(http.MethodGet, "/api/ui/status", nil)
	if code != 200 || !strings.Contains(string(data), `"schema_version":4`) {
		t.Fatalf("WebUI status = %d %s", code, data)
	}
	code, data = call(http.MethodPut, "/api/ui/config", map[string]string{"base_url": llmSrv.URL + "/v1", "model": "web-model", "api_key": "sk-web-secret"})
	if code != 200 || strings.Contains(string(data), "sk-web-secret") {
		t.Fatalf("WebUI config = %d %s", code, data)
	}
	code, data = call(http.MethodPost, "/api/ui/sessions", map[string]string{"title": "web edit"})
	if code != 201 {
		t.Fatalf("WebUI create session = %d %s", code, data)
	}
	var created struct {
		Session struct {
			ID string `json:"id"`
		} `json:"session"`
	}
	if err := json.Unmarshal(data, &created); err != nil || created.Session.ID == "" {
		t.Fatalf("session response = %s (%v)", data, err)
	}
	sid := created.Session.ID
	code, data = call(http.MethodPost, "/api/ui/sessions/"+sid+"/messages", map[string]string{"text": "please edit greeting.txt"})
	if code != 200 {
		t.Fatalf("WebUI send message = %d %s", code, data)
	}
	if strings.Contains(string(data), "sk-web-secret") {
		t.Fatal("WebUI API response leaked API key")
	}
	var sent wire.SendMessageResponse
	if err := json.Unmarshal(data, &sent); err != nil {
		t.Fatal(err)
	}
	if sent.Content != "WebUI 已编辑 greeting.txt。" || sent.ToolCalls != 1 || len(sent.Messages) != 4 {
		t.Fatalf("sent = %+v", sent)
	}

	if !strings.HasPrefix(sent.Messages[2].Content, "Purpose: Update greeting.txt to say hello webui\n") {
		t.Fatalf("WebUI tool result missing Purpose line: %q", sent.Messages[2].Content)
	}
	assertLogEntryTypes(t, sent.Entries)
	var firstReasoning sessionlog.AssistantMessageData
	if err := sessionlog.DecodeData(sent.Entries[1], &firstReasoning); err != nil || firstReasoning.Reasoning != "I should change greeting.txt to hello webui.\nIt currently says hello world.\nThen I will replace the line, verify the file, and report the result.\nThis additional sentence makes the single-line preview long enough that the summary must show an ellipsis instead of wrapping onto a second visual line." || len(firstReasoning.ToolCalls) != 1 {
		t.Fatalf("first assistant log entry = %+v, %v", firstReasoning, err)
	}
	if firstReasoning.Usage == nil || firstReasoning.Usage.CacheHitTokens != 8 || firstReasoning.DurationMs <= 0 {
		t.Fatalf("first assistant usage/duration = %+v / %d, want cache hit 8 and positive duration", firstReasoning.Usage, firstReasoning.DurationMs)
	}
	var finalAssistant sessionlog.AssistantMessageData
	if err := sessionlog.DecodeData(sent.Entries[4], &finalAssistant); err != nil || finalAssistant.Usage == nil || finalAssistant.Usage.CacheHitTokens != 16 || finalAssistant.DurationMs <= 0 {
		t.Fatalf("final assistant usage/duration = %+v / %d, err=%v", finalAssistant.Usage, finalAssistant.DurationMs, err)
	}
	if sent.Usage.CacheHitTokens != 24 {
		t.Fatalf("aggregate CacheHitTokens = %d, want 24", sent.Usage.CacheHitTokens)
	}
	var toolResult sessionlog.ToolResultData
	if err := sessionlog.DecodeData(sent.Entries[3], &toolResult); err != nil || toolResult.CallID != "call_web_edit" || toolResult.IsError {
		t.Fatalf("tool result log entry = %+v, %v", toolResult, err)
	}
	rawMessages, _ := json.Marshal(sent.Messages)
	if strings.Contains(string(rawMessages), "I should change") || strings.Contains(string(rawMessages), "reasoning") {
		t.Fatalf("model-visible messages leaked reasoning: %s", rawMessages)
	}
	mu.Lock()
	secondRequest, _ := json.Marshal(bodies[1])
	mu.Unlock()
	if strings.Contains(string(secondRequest), "reasoning_content") || strings.Contains(string(secondRequest), "I should change greeting.txt") || strings.Contains(string(secondRequest), "It currently says hello world.") {
		t.Fatalf("second provider request replayed reasoning: %s", secondRequest)
	}
	after, err := os.ReadFile(target)
	if err != nil || string(after) != "hello webui\n" {
		t.Fatalf("greeting.txt = %q, %v", after, err)
	}
	code, data = call(http.MethodGet, "/api/ui/sessions/"+sid+"/messages", nil)
	if code != 200 || !strings.Contains(string(data), "WebUI 已编辑 greeting.txt。") {
		t.Fatalf("WebUI history = %d %s", code, data)
	}
	var historyResponse wire.MessageListResponse
	if err := json.Unmarshal(data, &historyResponse); err != nil || len(historyResponse.Entries) != 5 {
		t.Fatalf("WebUI history entries = %d, err=%v", len(historyResponse.Entries), err)
	}
	assertLogEntryTypes(t, historyResponse.Entries)

	mu.Lock()
	totalRequests := len(bodies)
	mu.Unlock()
	if totalRequests != 2 {
		t.Fatalf("fake provider got %d requests, want 2", totalRequests)
	}

	// Optional real-browser smoke: MOTE_EDGE_PATH points to a Chromium-based
	// browser; it loads the page, runs app.js, and must render the persisted
	// assistant answer. MOTE_WEBUI_SCREENSHOT optionally saves a screenshot.
	if edge := os.Getenv("MOTE_EDGE_PATH"); edge != "" {
		profile := filepath.Join(t.TempDir(), "edge-profile")
		baseFlags := []string{"--headless=new", "--disable-gpu", "--no-sandbox", "--no-first-run", "--user-data-dir=" + profile, "--virtual-time-budget=6000"}
		if os.Getenv("MOTE_EDGE_FORCE_DARK") == "1" {
			baseFlags = append(baseFlags, "--force-dark-mode")
		}
		browserCtx, cancelBrowser := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancelBrowser()
		dumpArgs := append(append([]string{}, baseFlags...), "--dump-dom", webURL)
		domOut, err := exec.CommandContext(browserCtx, edge, dumpArgs...).Output()
		if err != nil {
			t.Fatalf("headless browser dump-dom: %v", err)
		}
		dom := string(domOut)
		wants := []string{"WebUI 已编辑 greeting.txt。", "greeting.txt", "Update greeting.txt to say hello webui", "I should change greeting.txt to hello webui.", "I should change greeting.txt to hello webui. It currently says hello world.", "class=\"tool-group\"", "class=\"reasoning\"", "data-call-id=\"call_web_edit\"", "data-state=\"ok\"", "id=\"stats-bar\"", "tok/s", "80%"}
		switch webLang {
		case "zh-CN":
			wants = append(wants, "会话", "配置", "思维链", "工具调用", "调用参数", "操作描述", "编辑文件", "1 轮 2 步", "缓存命中 80%", "总计 38", "上下文 20 tok")
		case "en":
			wants = append(wants, "Sessions", "Settings", "Reasoning", "Tool call", "Arguments", "Operation", "Edit file", "1 turns · 2 steps", "Cache hit 80%", "Total 38", "Context 20 tok")
		case "ja":
			wants = append(wants, "1 ターン · 2 ステップ", "キャッシュヒット 80%", "合計 38", "コンテキスト 20 tok")
		}
		for _, want := range wants {
			if !strings.Contains(dom, want) {
				t.Errorf("browser-rendered DOM missing %q", want)
			}
		}
		if shot := os.Getenv("MOTE_WEBUI_SCREENSHOT"); shot != "" {
			if err := os.MkdirAll(filepath.Dir(shot), 0o755); err != nil {
				t.Fatal(err)
			}
			shotArgs := append(append([]string{}, baseFlags...), "--window-size=1440,1000", "--screenshot="+shot, webURL)
			if out, err := exec.CommandContext(browserCtx, edge, shotArgs...).CombinedOutput(); err != nil {
				t.Fatalf("headless browser screenshot: %v: %s", err, out)
			}
			if st, err := os.Stat(shot); err != nil || st.Size() == 0 {
				t.Fatalf("browser screenshot missing: %v", err)
			}
			t.Logf("WebUI screenshot saved to %s", shot)
		}
	}

	// Clean shutdown: cancel WebUI, then ask the real Host to stop.
	cancelWeb()
	select {
	case err := <-webErr:
		webStopped = true
		if err != nil {
			t.Fatalf("WebUI Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("WebUI did not stop")
	}
	shCtx, cancelSh := context.WithTimeout(context.Background(), 5*time.Second)
	_ = apiclient.New(ready.URL, hostToken).Shutdown(shCtx)
	cancelSh()
	select {
	case err := <-hostExited:
		hostStopped = true
		if err != nil {
			t.Fatalf("Host exit: %v; stderr=%s", err, hostErr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Host did not stop; stderr=%s", hostErr.String())
	}
}

func assertLogEntryTypes(t *testing.T, entries []sessionlog.Entry) {
	t.Helper()
	want := []sessionlog.Type{sessionlog.TypeUser, sessionlog.TypeAssistant, sessionlog.TypeToolCall, sessionlog.TypeToolResult, sessionlog.TypeAssistant}
	if len(entries) != len(want) {
		t.Fatalf("session log entries = %d, want %d: %+v", len(entries), len(want), entries)
	}
	for i, typ := range want {
		if entries[i].Seq != int64(i+1) || entries[i].Type != typ {
			t.Errorf("log[%d] = seq %d type %s, want seq %d type %s", i, entries[i].Seq, entries[i].Type, i+1, typ)
		}
	}
}
