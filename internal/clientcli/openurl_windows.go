//go:build windows

package clientcli

import (
	"os/exec"
	"syscall"
)

// createNoWindow keeps the launcher from flashing a console window while the
// system opens the URL with the user's default browser or mail client.
const createNoWindow = 0x08000000

// openExternalURL opens raw with the operating system's default handler.
func openExternalURL(raw string) error {
	target, err := validatedOpenTarget(raw)
	if err != nil {
		return err
	}
	cmd := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", target)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return launchOpenCommand(cmd)
}

// startExternalURLForTestArgv documents the Windows launcher argv through the
// shared helper used by openURLArgvFor.
