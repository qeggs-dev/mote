//go:build darwin

package clientcli

import (
	"os/exec"
	"syscall"
)

// openExternalURL opens raw with the operating system's default handler.
func openExternalURL(raw string) error {
	argv, err := openURLArgvFor("darwin", raw)
	if err != nil {
		return err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return launchOpenCommand(cmd)
}
