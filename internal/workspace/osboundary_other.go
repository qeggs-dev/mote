//go:build !windows && !linux

package workspace

import (
	"errors"
	"os"
	"os/exec"
)

type osBoundaryState struct{}

func newPlatformOSBoundary(root string) (*osBoundaryState, error) {
	return nil, newOSBoundaryError("unsupported platform", "OS-level workspace sandbox is implemented only for Windows (WRITE_RESTRICTED token) and Linux (Landlock); ordinary workspace tools fail closed on this platform")
}

func (s *osBoundaryState) mechanism() string                        { return "OS sandbox unavailable" }
func (s *osBoundaryState) close()                                   {}
func (s *osBoundaryState) prepareHelperCommand(cmd *exec.Cmd) error { return nil }
func (s *osBoundaryState) wrapShellCommand(orig *exec.Cmd) (*exec.Cmd, error) {
	return nil, errors.New("OS-level workspace sandbox is not implemented on this platform")
}
func applySelfOSBoundary(root string) error {
	return errors.New("OS-level workspace sandbox is not implemented on this platform")
}
func runShellHelperAndExit() {
	_ = os.Stderr
	os.Exit(126)
}
