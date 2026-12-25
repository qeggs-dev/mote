package workspace

import (
	"errors"
	"strings"
	"testing"
)

func TestSandboxUnavailableErrorIsExplicitAndActionable(t *testing.T) {
	inner := &OSBoundaryError{Mechanism: "Windows WRITE_RESTRICTED token", Reason: "CreateRestrictedToken failed: access is denied"}
	err := SandboxUnavailableError("read_file", inner)
	msg := err.Error()
	for _, want := range []string{
		"sandbox unavailable",
		"OS-level workspace isolation",
		"read_file",
		"fail closed",
		"will NOT fall back to path checks",
		"read_file_elevated",
		"no-sandbox",
		"Windows WRITE_RESTRICTED token",
		"CreateRestrictedToken failed",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("SandboxUnavailableError missing %q: %s", want, msg)
		}
	}
	if !errors.Is(inner, ErrOSBoundaryUnavailable) {
		t.Fatal("OSBoundaryError does not unwrap to ErrOSBoundaryUnavailable")
	}
}

func TestTestEnvironmentUsesSimulatedBoundary(t *testing.T) {
	root := t.TempDir()
	b, err := NewOSBoundary(root)
	if err != nil {
		t.Fatalf("NewOSBoundary in test binary: %v", err)
	}
	defer b.Close()
	if !b.Simulated() || !strings.Contains(b.Mechanism(), "simulated test") {
		t.Fatalf("test binary boundary = simulated %v mechanism %q; want test simulation", b.Simulated(), b.Mechanism())
	}
	if b.Root() == "" {
		t.Fatal("boundary root is empty")
	}
}
