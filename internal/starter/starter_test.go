package starter

import (
	"bytes"
	"reflect"
	"testing"
)

func TestParseClients(t *testing.T) {
	cases := []struct {
		in   string
		want []Client
	}{
		{"", nil},
		{"none", nil},
		{"cli", []Client{ClientCLI}},
		{"web", []Client{ClientWeb}},
		{"web,cli", []Client{ClientWeb, ClientCLI}},
		{" CLI , web , cli ", []Client{ClientCLI, ClientWeb}},
	}
	for _, tc := range cases {
		got, err := ParseClients(tc.in)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ParseClients(%q) = %v, %v; want %v", tc.in, got, err, tc.want)
		}
	}
	if _, err := ParseClients("cli,spaceship"); err == nil {
		t.Fatal("unknown client was accepted")
	}
}

func TestSwitchWriterCapturesThenPasses(t *testing.T) {
	w := newSwitchWriter(3)
	if n, err := w.Write([]byte("abcd")); n != 4 || err != nil {
		t.Fatalf("write = %d, %v", n, err)
	}
	if got := string(w.Captured()); got != "abc" {
		t.Fatalf("captured = %q", got)
	}
	var dst bytes.Buffer
	w.PassTo(&dst)
	_, _ = w.Write([]byte("live"))
	if dst.String() != "abclive" || string(w.Captured()) != "abc" {
		t.Fatalf("pass-through = %q captured = %q", dst.String(), w.Captured())
	}
}

func TestValidateLoopbackURL(t *testing.T) {
	if err := validateLoopbackURL("http://127.0.0.1:43210"); err != nil {
		t.Fatalf("loopback URL rejected: %v", err)
	}
	for _, in := range []string{"http://example.com:80", "https://127.0.0.1:80", "http://127.0.0.1", "::not-a-url"} {
		if err := validateLoopbackURL(in); err == nil {
			t.Errorf("validateLoopbackURL(%q) accepted", in)
		}
	}
}
