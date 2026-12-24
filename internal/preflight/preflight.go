// Package preflight performs cheap, read-only checks before mote starts Host
// or Client processes. It never creates, migrates or locks a database; Host
// repeats every authoritative check after taking ownership.
package preflight

import (
	"path/filepath"
	"strings"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
)

// Report describes what Starter learned about the target database.
type Report struct {
	Path          string
	New           bool
	SchemaVersion int
	Encrypted     bool
}

// Inspect resolves dbPath and performs read-only database checks. It returns
// a stable failure code that upstream callers can act on without starting
// any child process.
func Inspect(dbPath string) (Report, error) {
	if strings.TrimSpace(dbPath) == "" {
		return Report{}, failure.New(failure.Usage, "database path is empty")
	}
	abs, err := filepath.Abs(dbPath)
	if err != nil {
		return Report{}, failure.Wrap(failure.DBPathInvalid, err, "resolve database path")
	}
	// An encrypted database cannot be inspected without its password. Host will
	// start in the locked state and wait for an unlock request.
	encrypted, err := store.IsEncryptedFile(abs)
	if err != nil {
		return Report{}, failure.Wrap(failure.DBPathInvalid, err, "inspect database encryption")
	}
	if encrypted {
		return Report{Path: abs, Encrypted: true}, nil
	}
	info, err := store.Inspect(abs)
	if err != nil {
		return Report{}, err
	}
	return Report{Path: info.Path, New: info.New, SchemaVersion: info.SchemaVersion}, nil
}
