package host

import "io"

// hostBanner is printed to the Host's stderr after it has successfully bound
// its loopback listener and emitted the ready line. Startup logs are flushed
// through Starter's switchWriter after /version succeeds, so the banner shows
// up in the interactive console without touching the machine-readable stdout.
const hostBanner = `
 __  __    ___    _____   _____ 
|  \/  |  / _ \  |_   _| | ____|
| |\/| | | | | |   | |   |  _|  
| |  | | | |_| |   | |   | |___ 
|_|  |_|  \___/    |_|   |_____|

    mote - a small local coding agent

`

func writeHostBanner(w io.Writer) {
	if w == nil {
		return
	}
	_, _ = io.WriteString(w, hostBanner)
}
