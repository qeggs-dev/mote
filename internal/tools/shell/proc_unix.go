//go:build !windows

package shell

import (
	"os/exec"
	"syscall"
)

// newShellCommand runs /bin/sh -c in its own process group so a timeout can
// terminate the shell and every descendant it spawned.
func newShellCommand(command string) *exec.Cmd {
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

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
