//go:build !windows

package shell

import (
	"os/exec"
	"syscall"
)

// newShellCommand runs /bin/sh -c in its own process group so a timeout can
// terminate the shell and every descendant it spawned. Unix command execution
// is unchanged; the encoding argument is applied by the shared run path when
// captured stdout/stderr are decoded to UTF-8.
func newShellCommand(command string, _ *outputEncoding) *exec.Cmd {
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

// validateShellCommand is a no-op on Unix: /bin/sh -c takes the command as a
// normal argv string with no Windows command-line transport limit beyond the
// operating system's own ARG_MAX.
func validateShellCommand(_ string, _ *outputEncoding) error { return nil }

type processTree struct {
	cmd *exec.Cmd
}

func startProcessTree(cmd *exec.Cmd) (*processTree, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &processTree{cmd: cmd}, nil
}

func (p *processTree) Kill() {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	_ = p.cmd.Process.Kill()
}

func (p *processTree) Close() {}
