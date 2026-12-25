package shell

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func mustLookupEncoding(t *testing.T, name string) *outputEncoding {
	t.Helper()
	enc, err := lookupOutputEncoding(name)
	if err != nil {
		t.Fatalf("lookupOutputEncoding(%q): %v", name, err)
	}
	return enc
}

func TestLookupOutputEncodingAliases(t *testing.T) {
	cases := []struct{ input, want string }{
		{"", "utf-8"},
		{"utf-8", "utf-8"},
		{"UTF8", "utf-8"},
		{" utf_8 ", "utf-8"},
		{"utf-16le", "utf-16le"},
		{"UTF16LE", "utf-16le"},
		{"utf-16", "utf-16le"},
		{"unicode", "utf-16le"},
		{"utf-16be", "utf-16be"},
		{"utf-32le", "utf-32le"},
		{"utf-32be", "utf-32be"},
		{"ascii", "us-ascii"},
		{"US-ASCII", "us-ascii"},
		{"latin1", "iso-8859-1"},
		{"ISO_8859-1", "iso-8859-1"},
		{"windows-1252", "windows-1252"},
		{"CP1252", "windows-1252"},
		{"gbk", "gbk"},
		{"GB2312", "gbk"},
		{"cp936", "gbk"},
		{"gb18030", "gb18030"},
		{"big5", "big5"},
		{"shift_jis", "shift_jis"},
		{"SJIS", "shift_jis"},
		{"windows-31j", "shift_jis"},
		{"euc-jp", "euc-jp"},
		{"euc-kr", "euc-kr"},
		{"windows-1251", "windows-1251"},
		{"koi8-r", "koi8-r"},
	}
	for _, tc := range cases {
		enc := mustLookupEncoding(t, tc.input)
		if enc.Name != tc.want {
			t.Errorf("lookupOutputEncoding(%q) = %q, want %q", tc.input, enc.Name, tc.want)
		}
		if strings.TrimSpace(enc.PSEncoding) == "" {
			t.Errorf("encoding %q has no PowerShell expression", enc.Name)
		}
	}
	for _, bad := range []string{"bogus", "utf-9", "windows-9999", "---"} {
		_, err := lookupOutputEncoding(bad)
		if err == nil {
			t.Errorf("lookupOutputEncoding(%q) succeeded, want error", bad)
			continue
		}
		if !strings.Contains(err.Error(), "unsupported encoding") || !strings.Contains(err.Error(), "utf-8") || !strings.Contains(err.Error(), "gbk") {
			t.Errorf("lookupOutputEncoding(%q) error = %v, want a clear English list of supported encodings", bad, err)
		}
	}
}

func TestDecodeCapturedOutputEncodings(t *testing.T) {
	cases := []struct{ enc, hexBytes, want string }{
		{"utf-8", "e4b8ade69687", "中文"},
		{"utf-16le", "2d4e8765", "中文"},
		{"utf-16le", "fffe2d4e8765", "中文"},
		{"utf-16be", "4e2d6587", "中文"},
		{"utf-16be", "feff4e2d6587", "中文"},
		{"utf-16be", "fffe2d4e8765", "中文"}, // a BOM overrides the default endianness
		{"utf-32le", "2d4e0000", "中"},
		{"utf-32be", "00004e2d", "中"},
		{"utf-32le", "fffe00002d4e0000", "中"},
		{"utf-32be", "0000feff00004e2d", "中"},
		{"us-ascii", "63616665", "cafe"},
		{"iso-8859-1", "636166e9", "café"},
		{"windows-1252", "636166e92080", "café €"},
		{"gbk", "d6d0cec4", "中文"},
		{"gb18030", "d6d0cec4", "中文"},
		{"big5", "a4a4a4e5", "中文"},
		{"shift_jis", "93fa967b8cea", "日本語"},
		{"euc-jp", "c6fccbdcb8ec", "日本語"},
		{"euc-kr", "c7d1b1b9beee", "한국어"},
	}
	for _, tc := range cases {
		enc := mustLookupEncoding(t, tc.enc)
		raw, err := hex.DecodeString(tc.hexBytes)
		if err != nil {
			t.Fatal(err)
		}
		if got := string(decodeCaptured(raw, enc)); got != tc.want {
			t.Errorf("decode %s %s = %q, want %q", tc.enc, tc.hexBytes, got, tc.want)
		}
	}
	// The default UTF-8 path is the identity, so POSIX output bytes are not
	// altered (including invalid UTF-8 bytes from arbitrary programs).
	raw := []byte{0xff, 'a', 0x00, 0xfe}
	if got := decodeCaptured(raw, mustLookupEncoding(t, "utf-8")); !bytes.Equal(got, raw) {
		t.Errorf("utf-8 decode changed bytes: %x -> %x", raw, got)
	}
	// Invalid sequences in legacy encodings are replaced rather than failing.
	if got := string(decodeCaptured([]byte{'A', 0xff, 'B'}, mustLookupEncoding(t, "us-ascii"))); got != "A\uFFFDB" {
		t.Errorf("us-ascii invalid byte decode = %q, want replacement rune", got)
	}
	if got := string(decodeCaptured([]byte{0xff}, mustLookupEncoding(t, "utf-16be"))); got != "\uFFFD" {
		t.Errorf("truncated utf-16 decode = %q, want a replacement rune", got)
	}
	if got := string(decodeCaptured([]byte{0x00, 0x00}, mustLookupEncoding(t, "utf-32be"))); got != "\uFFFD" {
		t.Errorf("truncated utf-32 decode = %q, want a replacement rune", got)
	}
}

func TestUTF8PrefixKeepsRuneBoundaries(t *testing.T) {
	data := []byte("中文test")
	for limit := 1; limit <= len(data); limit++ {
		got := utf8Prefix(data, limit)
		if !utf8.Valid(got) {
			t.Fatalf("utf8Prefix(%d) = %x is not valid UTF-8", limit, got)
		}
		if len(got) > limit {
			t.Fatalf("utf8Prefix(%d) returned %d bytes", limit, len(got))
		}
	}
	if got := string(utf8Prefix(data, 4)); got != "中" {
		t.Errorf("utf8Prefix(4) = %q, want 中 without a split rune", got)
	}
	if got := utf8Prefix(data, 1); len(got) != 0 {
		t.Errorf("utf8Prefix(1) = %q, want empty", got)
	}
	if got := utf8Prefix(data, len(data)+10); !bytes.Equal(got, data) {
		t.Errorf("utf8Prefix(large) = %q, want the whole data", got)
	}
	if got := utf8Prefix(data, 0); !bytes.Equal(got, data) {
		t.Errorf("utf8Prefix(0) = %q, want no truncation", got)
	}
}

func TestEncodingSchemaOnShellAndElevated(t *testing.T) {
	ordinary := New(t.TempDir()).Definition()
	elevated := New(t.TempDir()).Elevated().Definition()
	descs := map[string]string{}
	for _, spec := range []struct {
		name string
		raw  json.RawMessage
	}{{ordinary.Name, ordinary.Parameters}, {elevated.Name, elevated.Parameters}} {
		var doc map[string]any
		if err := json.Unmarshal(spec.raw, &doc); err != nil {
			t.Fatalf("%s schema: %v", spec.name, err)
		}
		if additional, ok := doc["additionalProperties"].(bool); !ok || additional {
			t.Errorf("%s additionalProperties must remain false", spec.name)
		}
		props, _ := doc["properties"].(map[string]any)
		encProp, ok := props["encoding"].(map[string]any)
		if !ok {
			t.Fatalf("%s schema is missing encoding", spec.name)
		}
		if typ, _ := encProp["type"].(string); typ != "string" {
			t.Errorf("%s encoding type = %q, want string", spec.name, typ)
		}
		desc, _ := encProp["description"].(string)
		if strings.TrimSpace(desc) == "" || strings.ContainsAny(desc, "中文测试") {
			t.Errorf("%s encoding description must be non-empty English: %q", spec.name, desc)
		}
		for _, want := range []string{"utf-8", "utf-16", "gbk", "stdin"} {
			if !strings.Contains(strings.ToLower(desc), want) {
				t.Errorf("%s encoding description lacks %q: %q", spec.name, want, desc)
			}
		}
		if req, ok := doc["required"].([]any); ok {
			for _, r := range req {
				if s, _ := r.(string); s == "encoding" {
					t.Errorf("%s must not require encoding", spec.name)
				}
			}
		}
		descs[spec.name] = desc
	}
	if descs["shell"] != descs["shell_elevated"] {
		t.Error("shell and shell_elevated encoding descriptions differ")
	}
}

func TestUnsupportedEncodingFailsBeforeStartOrApproval(t *testing.T) {
	root := t.TempDir()
	marker := filepath.Join(root, "should-not-exist.txt")
	for _, tc := range []struct {
		name string
		tl   *Tool
	}{
		{"shell", New(root)},
		{"shell_elevated", New(root).Elevated()},
	} {
		rec := recordsApproving()
		out, err := callShell(t, tc.tl, ctxWith(rec), map[string]any{
			"description": "Reject an unsupported encoding",
			"command":     "echo bad > \"" + marker + "\"",
			"encoding":    "no-such-encoding",
		})
		if err == nil || out != "" {
			t.Fatalf("%s invalid encoding = %q, %v; want an error", tc.name, out, err)
		}
		if !strings.Contains(err.Error(), "unsupported encoding") || !strings.Contains(err.Error(), "utf-8") {
			t.Fatalf("%s invalid encoding err = %v, want clear unsupported-encoding error", tc.name, err)
		}
		if reqs := rec.requests(); len(reqs) != 0 {
			t.Fatalf("%s invalid encoding requested approval: %+v", tc.name, reqs)
		}
		if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
			t.Fatalf("%s invalid encoding started the command and created %q (stat err %v)", tc.name, marker, statErr)
		}
	}
}

func TestShellDefaultEncodingIsUTF8AndLogsAreReadable(t *testing.T) {
	st := newLogStore(t)
	root := t.TempDir()
	tl := NewWithLogStore(root, st)
	var cmd string
	if runtime.GOOS == "windows" {
		cmd = "Write-Output '中文你好'; [Console]::Error.WriteLine('错误信息')"
	} else {
		cmd = "printf '中文你好\n'; printf '错误信息\n' >&2"
	}
	out, err := callShell(t, tl, context.Background(), map[string]any{
		"description": "Print Chinese text with the default encoding",
		"command":     cmd,
	})
	if err != nil {
		t.Fatalf("default UTF-8 shell: %v", err)
	}
	for _, want := range []string{"exit_code: 0", "encoding: utf-8", "中文你好", "错误信息"} {
		if !strings.Contains(out, want) {
			t.Errorf("result missing %q:\n%s", want, out)
		}
	}
	entry, err := st.GetShellLog(context.Background(), logIDFromOutput(t, out))
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(entry.Stdout) || !utf8.Valid(entry.Stderr) {
		t.Fatalf("stored default-encoding log is not valid UTF-8: %q / %q", entry.Stdout, entry.Stderr)
	}
	if !strings.Contains(string(entry.Stdout), "中文你好") || !strings.Contains(string(entry.Stderr), "错误信息") {
		t.Fatalf("stored UTF-8 log = %q / %q", entry.Stdout, entry.Stderr)
	}
	lt := NewLogTool(st)
	rawArgs, _ := json.Marshal(map[string]any{"description": "Read the UTF-8 shell log", "id": entry.ID, "stream": "both"})
	got, err := lt.Execute(context.Background(), rawArgs)
	if err != nil || !strings.Contains(got, "中文你好") || !strings.Contains(got, "错误信息") {
		t.Fatalf("read_shell_log UTF-8 = %q, %v", got, err)
	}
}

func TestShellExplicitEncodingDecodesCapturedStreams(t *testing.T) {
	if runtime.GOOS == "windows" {
		cases := []struct {
			enc, text, stderr string
		}{
			{"utf-8", "中文-UTF8", "错误-UTF8"},
			{"utf-16le", "中文-UTF16LE", "错误-UTF16LE"},
			{"utf-16be", "中文-UTF16BE", "错误-UTF16BE"},
			{"utf-32le", "中文-UTF32LE", ""},
			{"utf-32be", "中文-UTF32BE", ""},
			{"gbk", "中文-GBK", "错误-GBK"},
			{"gb2312", "中文-GB2312", ""},
			{"gb18030", "中文-GB18030", ""},
			{"big5", "中文-Big5", ""},
			{"shift_jis", "日本語-SJIS", ""},
			{"sjis", "日本語-SJIS2", ""},
			{"euc-jp", "日本語-EUCJP", ""},
			{"euc-kr", "한국어-EUCKR", ""},
			{"iso-8859-1", "café-Latin1", ""},
			{"windows-1252", "café-€-1252", ""},
			{"windows-1251", "Привет-1251", ""},
			{"us-ascii", "plain-ASCII", ""},
		}
		for _, tc := range cases {
			root := t.TempDir()
			tl := New(root)
			cmd := "Write-Output '" + tc.text + "'"
			if tc.stderr != "" {
				cmd += "; [Console]::Error.WriteLine('" + tc.stderr + "')"
			}
			out, err := callShell(t, tl, context.Background(), map[string]any{
				"description": "Print text encoded as " + tc.enc, "command": cmd, "encoding": tc.enc,
			})
			if err != nil {
				t.Fatalf("encoding %s: %v", tc.enc, err)
			}
			canonical := mustLookupEncoding(t, tc.enc).Name
			for _, want := range []string{"exit_code: 0", "encoding: " + canonical + "\n", tc.text} {
				if !strings.Contains(out, want) {
					t.Errorf("encoding %s result missing %q:\n%s", tc.enc, want, out)
				}
			}
			if tc.stderr != "" && !strings.Contains(out, tc.stderr) {
				t.Errorf("encoding %s stderr missing %q:\n%s", tc.enc, tc.stderr, out)
			}
		}
		return
	}

	// Unix: feed raw bytes for the selected encoding through cat. The shared
	// decoder converts them to UTF-8; POSIX command execution is unchanged.
	cases := []struct{ enc, hexBytes, want string }{
		{"gbk", "d6d0cec4", "中文"},
		{"gb18030", "d6d0cec4", "中文"},
		{"big5", "a4a4a4e5", "中文"},
		{"shift_jis", "93fa967b8cea", "日本語"},
		{"euc-jp", "c6fccbdcb8ec", "日本語"},
		{"euc-kr", "c7d1b1b9beee", "한국어"},
		{"iso-8859-1", "636166e9", "café"},
		{"windows-1252", "636166e92080", "café €"},
		{"utf-16le", "2d4e8765", "中文"},
		{"utf-16be", "4e2d6587", "中文"},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		payload, err := hex.DecodeString(tc.hexBytes)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "payload.bin"), payload, 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := callShell(t, New(dir), context.Background(), map[string]any{
			"description": "Decode raw " + tc.enc + " bytes from a file", "command": "cat payload.bin", "encoding": tc.enc,
		})
		if err != nil {
			t.Fatalf("encoding %s: %v", tc.enc, err)
		}
		canonical := mustLookupEncoding(t, tc.enc).Name
		for _, want := range []string{"exit_code: 0", "encoding: " + canonical + "\n", tc.want} {
			if !strings.Contains(out, want) {
				t.Errorf("encoding %s result missing %q:\n%s", tc.enc, want, out)
			}
		}
	}
}

func TestShellEncodedLogsAreUTF8AndReadable(t *testing.T) {
	st := newLogStore(t)
	root := t.TempDir()
	tl := NewWithLogStore(root, st)
	var cmd string
	if runtime.GOOS == "windows" {
		cmd = "Write-Output '中文日志'; [Console]::Error.WriteLine('错误日志')"
	} else {
		// GBK bytes: 中文日志 / 错误日志.
		outBytes, _ := hex.DecodeString("d6d0cec4c8d5d6be")
		errBytes, _ := hex.DecodeString("b4edcef3c8d5d6be")
		if err := os.WriteFile(filepath.Join(root, "out.bin"), outBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "err.bin"), errBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		cmd = "cat out.bin; cat err.bin >&2"
	}
	out, err := callShell(t, tl, context.Background(), map[string]any{
		"description": "Log GBK output and store it as UTF-8", "command": cmd, "encoding": "gbk",
	})
	if err != nil {
		t.Fatalf("GBK logged shell: %v", err)
	}
	for _, want := range []string{"exit_code: 0", "encoding: gbk", "中文日志", "错误日志"} {
		if !strings.Contains(out, want) {
			t.Errorf("GBK result missing %q:\n%s", want, out)
		}
	}
	entry, err := st.GetShellLog(context.Background(), logIDFromOutput(t, out))
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(entry.Stdout) || !utf8.Valid(entry.Stderr) {
		t.Fatalf("stored GBK log is not valid UTF-8: %q / %q", entry.Stdout, entry.Stderr)
	}
	if !strings.Contains(string(entry.Stdout), "中文日志") || !strings.Contains(string(entry.Stderr), "错误日志") {
		t.Fatalf("stored decoded log = %q / %q", entry.Stdout, entry.Stderr)
	}
	if strings.Contains(string(entry.Stdout), "错误日志") || strings.Contains(string(entry.Stderr), "中文日志") {
		t.Fatalf("stdout/stderr got mixed: %q / %q", entry.Stdout, entry.Stderr)
	}
	lt := NewLogTool(st)
	rawArgs, _ := json.Marshal(map[string]any{"description": "Read the decoded GBK shell log", "id": entry.ID, "stream": "both"})
	got, err := lt.Execute(context.Background(), rawArgs)
	if err != nil || !strings.Contains(got, "中文日志") || !strings.Contains(got, "错误日志") {
		t.Fatalf("read_shell_log decoded GBK = %q, %v", got, err)
	}
}

func TestShellPreviewTruncationKeepsValidUTF8(t *testing.T) {
	root := t.TempDir()
	tl := New(root)
	tl.previewBytes = 4
	cmd := "printf '中文测试\\n'"
	if runtime.GOOS == "windows" {
		cmd = "Write-Output '中文测试'"
	}
	out, err := callShell(t, tl, context.Background(), map[string]any{
		"description": "Truncate a multibyte preview", "command": cmd,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(out) {
		t.Fatalf("preview truncated result is not valid UTF-8: %q", out)
	}
	if !strings.Contains(out, "preview truncated") || !strings.Contains(out, "中") || strings.Contains(out, "文测试") {
		t.Fatalf("preview did not stop at a rune boundary: %q", out)
	}
}
