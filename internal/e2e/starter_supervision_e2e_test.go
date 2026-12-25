package e2e_test

import (
	"context"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestCLIQuitShutsDownHostAndSiblingClients verifies that an explicit CLI
// /quit asks the Host to shut down gracefully; the Starter then stops the
// sibling WebUI client and exits successfully.
func TestCLIQuitShutsDownHostAndSiblingClients(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, moteBin, "--client", "cli,web", "--workspace", dir)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader("/quit\n")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start)
	if ctx.Err() != nil {
		t.Fatalf("mote did not exit after CLI /quit; sibling clients/Host kept it alive: %v (elapsed=%s)", err, elapsed)
	}
	if err != nil {
		t.Fatalf("mote exited with error after CLI /quit: %v (elapsed=%s)", err, elapsed)
	}
	if elapsed > 12*time.Second {
		t.Fatalf("mote took too long to stop after CLI /quit: %s", elapsed)
	}
}
