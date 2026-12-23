// Package childenv builds the environments handed to mote child processes.
package childenv

import (
	"sort"
	"strings"
)

// Sanitized copies environ, removes every MOTE_* entry (including inherited
// stale credentials) and appends overrides. It never mutates the input.
func Sanitized(environ []string, overrides map[string]string) []string {
	out := make([]string, 0, len(environ)+len(overrides))
	for _, entry := range environ {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(strings.ToUpper(name), "MOTE_") {
			continue
		}
		out = append(out, entry)
	}
	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+overrides[k])
	}
	return out
}
