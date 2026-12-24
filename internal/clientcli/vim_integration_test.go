package clientcli

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
)

func TestNonTTYKeepsLineMode(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	in := "/status\nhello from line mode\n/quit\n"
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"status: ok", "echo: hello from line mode", "connected to host"} {
		if !strings.Contains(got, want) {
			t.Errorf("line-mode output missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\x1b[") || strings.Contains(got, "● INSERT") || strings.Contains(got, "Thinking") {
		t.Fatalf("non-TTY run emitted interactive UI output:\n%s", got)
	}
	if len(st.sessionList()) != 1 {
		t.Fatalf("line-mode chat did not create a session: %+v", st.sessionList())
	}
}

func TestClassicOptionKeepsNonTTYLineMode(t *testing.T) {
	srv, _ := newFakeHost(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", Classic: true,
		In: strings.NewReader("/version\n/quit\n"), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "connected to host") {
		t.Fatalf("classic line mode greeting missing: %s", out.String())
	}
	if strings.Contains(out.String(), "\x1b[") {
		t.Fatal("classic mode emitted ANSI escapes")
	}
}

func TestIsInteractiveTTYRejectsBuffersAndPipes(t *testing.T) {
	if isInteractiveTTY(strings.NewReader(""), &bytes.Buffer{}) {
		t.Fatal("strings.Reader/bytes.Buffer reported as an interactive TTY")
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pr.Close()
	defer pw.Close()
	if isInteractiveTTY(pr, pw) {
		t.Fatal("os.Pipe reported as an interactive TTY")
	}
}
