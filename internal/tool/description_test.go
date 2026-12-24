package tool

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateDescription(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr string
	}{
		{"trimmed", "  read notes.txt  ", "read notes.txt", ""},
		{"empty", "", "", "required"},
		{"spaces", "   \t", "", "required"},
		{"newline", "line one\nline two", "", "control"},
		{"tab inside", "a\tb", "", "control"},
		{"nul", "a\x00b", "", "control"},
		{"500 runes", strings.Repeat("a", 500), strings.Repeat("a", 500), ""},
		{"501 runes", strings.Repeat("a", 501), "", "500"},
		{"500 CJK runes", strings.Repeat("测", 500), strings.Repeat("测", 500), ""},
		{"501 CJK runes", strings.Repeat("测", 501), "", "500"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateDescription(tc.in)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestRequireDescription(t *testing.T) {
	cases := []struct {
		name string
		args string
		want string
	}{
		{"valid", `{"description":" audit read ","path":"a.txt"}`, "audit read"},
		{"null", `{"description":null}`, ""},
		{"number", `{"description":7}`, ""},
		{"missing", `{"path":"a.txt"}`, ""},
		{"empty", `{}`, ""},
		{"malformed", `{bad`, ""},
		{"newline", `{"description":"a\nb"}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			desc, err := RequireDescription(json.RawMessage(tc.args))
			if tc.want == "" {
				if err == nil {
					t.Fatalf("RequireDescription(%s) = %q, nil; want error", tc.args, desc)
				}
				if Purpose(json.RawMessage(tc.args)) != "" {
					t.Fatal("Purpose returned a value for invalid args")
				}
				return
			}
			if err != nil || desc != tc.want {
				t.Fatalf("got %q, %v; want %q", desc, err, tc.want)
			}
		})
	}
	if _, err := RequireDescription(nil); err == nil {
		t.Fatal("nil args accepted")
	}
	if desc, err := RequireDescription(json.RawMessage(` {"description":" ok "} `)); err != nil || desc != "ok" {
		t.Fatalf("whitespace JSON: %q, %v", desc, err)
	}
}
