package failure

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestWrapAndCodeOf(t *testing.T) {
	root := errors.New("boom")
	err := Wrap(DBLocked, root, "database busy")
	if CodeOf(err) != DBLocked {
		t.Fatalf("CodeOf = %q", CodeOf(err))
	}
	if !errors.Is(err, root) {
		t.Fatal("Wrap must preserve the underlying error")
	}
	if !strings.Contains(err.Error(), "database busy: boom") {
		t.Fatalf("Error() = %q", err.Error())
	}
	if CodeOf(errors.New("plain")) != Internal {
		t.Fatal("plain errors must map to INTERNAL")
	}
}

func TestWriteAndParseJSON(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteJSON(&buf, New(DBLocked, "locked")); err != nil {
		t.Fatal(err)
	}
	if strings.Count(strings.TrimSpace(buf.String()), "\n") != 0 {
		t.Fatalf("WriteJSON must produce one line: %q", buf.String())
	}
	got, ok := ParseJSON(buf.Bytes())
	if !ok || got.Code != DBLocked || got.Message != "locked" {
		t.Fatalf("ParseJSON = %+v, %v", got, ok)
	}
	if _, ok := ParseJSON([]byte("not json")); ok {
		t.Fatal("ParseJSON accepted garbage")
	}
	if e, ok := ParseJSON([]byte("log line\n{\"error\":{\"code\":\"USAGE\",\"message\":\"bad\"}}\n")); !ok || e.Code != Usage {
		t.Fatalf("ParseJSON failed on trailing envelope: %+v, %v", e, ok)
	}
}
