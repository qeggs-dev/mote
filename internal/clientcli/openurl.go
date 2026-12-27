package clientcli

import (
	"fmt"
	"os/exec"
)

// validatedOpenTarget accepts only the http(s)/mailto URLs the Markdown
// sanitizer already allows. The same check guards both Ctrl+click link targets
// and explicit /openlink URLs before anything reaches the OS launcher.
func validatedOpenTarget(raw string) (string, error) {
	target, ok := safeMarkdownHref(raw)
	if !ok {
		return "", fmt.Errorf("unsupported or unsafe URL")
	}
	return target, nil
}

// openURLArgvFor returns the platform launcher argv for a validated URL. It is
// separated from process start so every OS branch stays unit-testable without
// actually opening a browser.
func openURLArgvFor(goos, raw string) ([]string, error) {
	target, err := validatedOpenTarget(raw)
	if err != nil {
		return nil, err
	}
	switch goos {
	case "windows":
		// FileProtocolHandler handles http/https/mailto without a shell, so URL
		// characters are never re-parsed as cmd.exe metacharacters.
		return []string{"rundll32.exe", "url.dll,FileProtocolHandler", target}, nil
	case "darwin":
		return []string{"open", target}, nil
	default:
		return []string{"xdg-open", target}, nil
	}
}

// launchOpenCommand starts the launcher without blocking the TUI and reaps it
// in the background so a long-lived browser handoff never leaves a zombie.
func launchOpenCommand(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}
