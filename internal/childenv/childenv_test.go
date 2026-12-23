package childenv

import (
	"strings"
	"testing"
)

func TestSanitizedRemovesStaleMoteVarsAndOverrides(t *testing.T) {
	base := []string{"KEEP=1", "MOTE_HOST_TOKEN=stale", "MOTE_FUTURE=x", "OTHER=2"}
	got := Sanitized(base, map[string]string{"MOTE_HOST_TOKEN": "fresh", "MOTE_HOST_URL": "http://127.0.0.1:1"})
	joined := strings.Join(got, "\n")
	if strings.Contains(joined, "stale") || strings.Contains(joined, "MOTE_FUTURE") {
		t.Fatalf("stale MOTE_ variables leaked: %v", got)
	}
	if !strings.Contains(joined, "MOTE_HOST_TOKEN=fresh") || !strings.Contains(joined, "KEEP=1") {
		t.Fatalf("overrides or base missing: %v", got)
	}
	if base[1] != "MOTE_HOST_TOKEN=stale" {
		t.Fatal("Sanitized mutated its input")
	}
}
