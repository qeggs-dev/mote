// Command mote is a single executable that dispatches into starter, host or
// client role modules.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/qeggs-dev/mote/internal/app"
	"github.com/qeggs-dev/mote/internal/failure"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := app.Run(ctx, os.Args[1:], app.Streams{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr})
	stop()
	if err != nil {
		_ = failure.WriteJSON(os.Stderr, err)
		switch failure.CodeOf(err) {
		case failure.Usage, failure.ClientUnknown:
			os.Exit(2)
		}
		os.Exit(1)
	}
}
