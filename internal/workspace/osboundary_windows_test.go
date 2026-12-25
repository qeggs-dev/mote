//go:build windows

package workspace

import (
	"strings"
	"testing"
)

func TestWorkspaceWriteSIDDeterministicAndPathScoped(t *testing.T) {
	a, err := workspaceWriteSID("C:\\Work\\Project")
	if err != nil {
		t.Fatal(err)
	}
	b, err := workspaceWriteSID("c:\\work\\project\\")
	if err != nil {
		t.Fatal(err)
	}
	c, err := workspaceWriteSID("C:\\Work\\Other")
	if err != nil {
		t.Fatal(err)
	}
	if !a.Equals(b) {
		t.Fatalf("SID not stable across case/trailing slash: %s vs %s", a, b)
	}
	if a.Equals(c) {
		t.Fatalf("distinct workspaces share write SID %s", a)
	}
	if !strings.HasPrefix(a.String(), "S-1-5-21-") {
		t.Fatalf("unexpected workspace write SID %s", a)
	}
}
