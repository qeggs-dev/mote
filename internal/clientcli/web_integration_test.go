package clientcli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/clientweb"
	"github.com/qeggs-dev/mote/internal/host"
	"github.com/qeggs-dev/mote/internal/wire"
)

// TestWebCommandEndToEndWithRealHostAndWebUI wires the real Host registry,
// the real WebUI Client registration lifecycle and the real CLI /web command
// together: the CLI must print the exact browser URL (including key) that the
// WebUI announced, and the Host registration must disappear on WebUI exit.
func TestWebCommandEndToEndWithRealHostAndWebUI(t *testing.T) {
	const token = "e2e-host-bearer-token-9f3a0b7c"
	workDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "e2e.db")

	hostOutR, hostOutW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = hostOutR.Close()
		_ = hostOutW.Close()
	})
	hostCtx, cancelHost := context.WithCancel(context.Background())
	hostErr := make(chan error, 1)
	hostDone := make(chan struct{})
	go func() {
		hostErr <- host.Run(hostCtx, host.Options{
			DBPath: dbPath, Token: token, Stdout: hostOutW, Stderr: io.Discard,
			Workspace: workDir, ShutdownTimeout: 3 * time.Second,
		})
		close(hostDone)
	}()
	t.Cleanup(func() {
		cancelHost()
		select {
		case <-hostDone:
		case <-time.After(20 * time.Second):
			t.Errorf("Host did not stop")
		}
	})

	readyLineCh := make(chan []byte, 1)
	go func() {
		line, _ := bufio.NewReader(hostOutR).ReadBytes('\n')
		readyLineCh <- line
	}()
	var ready wire.ReadyMessage
	select {
	case line := <-readyLineCh:
		if err := json.Unmarshal(line, &ready); err != nil {
			t.Fatalf("Host ready line %q: %v", line, err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Host did not print its ready line")
	}
	if ready.Type != "ready" || !strings.HasPrefix(ready.URL, "http://127.0.0.1:") {
		t.Fatalf("Host ready message = %+v", ready)
	}

	webOutR, webOutW := io.Pipe()
	webCtx, cancelWeb := context.WithCancel(context.Background())
	webErr := make(chan error, 1)
	webDone := make(chan struct{})
	go func() {
		webErr <- clientweb.Run(webCtx, clientweb.Options{HostURL: ready.URL, Token: token, Out: webOutW})
		close(webDone)
	}()
	t.Cleanup(func() {
		cancelWeb()
		_ = webOutR.Close()
		_ = webOutW.Close()
		select {
		case <-webDone:
		case <-time.After(20 * time.Second):
			t.Errorf("WebUI did not stop")
		}
	})

	bannerCh := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(webOutR).ReadString('\n')
		bannerCh <- strings.TrimSpace(line)
	}()
	var banner string
	select {
	case banner = <-bannerCh:
	case <-time.After(20 * time.Second):
		t.Fatal("WebUI did not print its URL")
	}
	if !strings.HasPrefix(banner, "mote web: ") {
		t.Fatalf("WebUI banner = %q", banner)
	}
	webURL := strings.TrimPrefix(banner, "mote web: ")
	if !strings.Contains(webURL, "?key=") || !strings.HasPrefix(webURL, "http://127.0.0.1:") {
		t.Fatalf("WebUI banner URL = %q", webURL)
	}

	// WebUI Run registers before printing its banner, so the Host already has
	// the exact same link when the CLI reads /web.
	got, err := apiclient.New(ready.URL, token).GetWebUI(context.Background())
	if err != nil || !got.Available || got.URL != webURL {
		t.Fatalf("Host registration = %+v, %v; want %q", got, err, webURL)
	}

	var cliOut bytes.Buffer
	if err := Run(context.Background(), Options{
		HostURL: ready.URL, Token: token, In: strings.NewReader("/web\n"), Out: &cliOut,
		Err: io.Discard, Lang: DefaultLanguage, Mode: CLIModeANSI,
	}); err != nil {
		t.Fatalf("CLI /web run: %v", err)
	}
	out := cliOut.String()
	if !strings.Contains(out, "mote web: "+webURL+"\n") {
		t.Fatalf("CLI /web output missing the exact WebUI URL %q:\n%s", webURL, out)
	}
	if strings.Count(out, "mote web: ") != 1 {
		t.Fatalf("CLI output printed the WebUI URL more than once:\n%s", out)
	}
	if strings.Contains(out, token) {
		t.Fatalf("CLI output leaked the Host bearer token:\n%s", out)
	}

	// The browser can still log in with that exact URL while WebUI is running.
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	resp, err := client.Get(webURL)
	if err != nil {
		t.Fatalf("browser GET: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("browser GET = %d, want 200", resp.StatusCode)
	}

	// Stopping the WebUI clears the Host registration for later /web calls.
	cancelWeb()
	select {
	case <-webDone:
	case <-time.After(20 * time.Second):
		t.Fatal("WebUI did not stop after cancel")
	}
	if err := <-webErr; err != nil {
		t.Fatalf("WebUI Run returned: %v", err)
	}
	got, err = apiclient.New(ready.URL, token).GetWebUI(context.Background())
	if err != nil || got.Available || got.URL != "" {
		t.Fatalf("Host registration after WebUI exit = %+v, %v; want unavailable", got, err)
	}

	cancelHost()
	select {
	case <-hostDone:
	case <-time.After(20 * time.Second):
		t.Fatal("Host did not stop after cancel")
	}
	if err := <-hostErr; err != nil {
		t.Fatalf("Host Run returned: %v", err)
	}
}
