//go:build !windows && !darwin

package clientcli

import (
	"os/exec"
	"syscall"
)

// openExternalURL opens raw with the operating system's default handler.
func openExternalURL(raw string) error {
	argv, err := openURLArgvFor("linux", raw)
	if err != nil {
		return err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	// A new session detaches the launcher from the terminal's process group so
	// closing the TUI cannot hang the browser handoff.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return launchOpenCommand(cmd)
}
