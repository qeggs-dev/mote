// Package version holds mote's readable build version and the HTTP wire protocol version.
package version

import (
	"fmt"
	"strconv"
	"strings"
)

// App is the human-readable application version. Override it at link time:
//
//	go build -ldflags "-X github.com/qeggs-dev/mote/internal/version.App=0.2.0" ./cmd/mote
var App = "0.1.0-dev"

// Protocol is the version of the language spoken over HTTP. It is deliberately
// independent from App: a UI copy change must not change wire compatibility.
type Protocol struct {
	Major int `json:"major"`
	Minor int `json:"minor"`
	Patch int `json:"patch"`
}

// Current is the protocol version implemented by this build.
var Current = Protocol{Major: 0, Minor: 1, Patch: 0}

// String renders the protocol as MAJOR.MINOR.PATCH.
func (p Protocol) String() string {
	return fmt.Sprintf("%d.%d.%d", p.Major, p.Minor, p.Patch)
}

// ParseProtocol parses a strict MAJOR.MINOR.PATCH triple.
func ParseProtocol(s string) (Protocol, error) {
	s = strings.TrimSpace(s)
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return Protocol{}, fmt.Errorf("protocol version %q must be MAJOR.MINOR.PATCH", s)
	}
	var out [3]int
	for i, part := range parts {
		if part == "" {
			return Protocol{}, fmt.Errorf("protocol version %q has an empty component", s)
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return Protocol{}, fmt.Errorf("protocol version %q has a non-numeric component", s)
		}
		out[i] = n
	}
	return Protocol{Major: out[0], Minor: out[1], Patch: out[2]}, nil
}

// Compatible reports whether a host at version host can serve a client that
// requires client. Within one major version compatibility is additive: a
// newer host minor may add fields, a newer client must find a host whose
// minor is at least as high. Patch differences never affect compatibility.
func Compatible(host, client Protocol) error {
	if host.Major != client.Major {
		return fmt.Errorf("incompatible protocol: host %s, client requires %s (major versions differ)", host, client)
	}
	if host.Minor < client.Minor {
		return fmt.Errorf("incompatible protocol: host %s is older than client requires %s", host, client)
	}
	return nil
}
