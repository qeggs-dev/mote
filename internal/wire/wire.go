// Package wire defines the JSON documents exchanged by mote processes.
package wire

import "github.com/qeggs-dev/mote/internal/version"

// ProtocolHeader carries the client's required protocol triple on protected requests.
const ProtocolHeader = "X-Mote-Protocol"

// VersionResponse is the unauthenticated GET /version body.
type VersionResponse struct {
	Version  string           `json:"version"`
	Protocol version.Protocol `json:"protocol"`
}

// ReadyMessage is the first stdout line of a Host process.
type ReadyMessage struct {
	Type string `json:"type"`
	URL  string `json:"url"`
	PID  int    `json:"pid"`
}

// StatusResponse is the authenticated GET /api/v1/status body.
type StatusResponse struct {
	Status        string           `json:"status"`
	PID           int              `json:"pid"`
	StartedAt     string           `json:"started_at"`
	Version       string           `json:"version"`
	Protocol      version.Protocol `json:"protocol"`
	SchemaVersion int              `json:"schema_version"`
	Locked        bool             `json:"locked"`
	Workspace     string           `json:"workspace"`
	// SandboxMode is the Host workspace sandbox state: "pending" (consent has
	// not been asked yet), "workspace" (sandbox enforced) or "none" (the user
	// declined the sandbox; file and shell tools are unrestricted).
	SandboxMode string `json:"sandbox_mode"`
}

// ShutdownResponse is the POST /api/v1/shutdown body.
type ShutdownResponse struct {
	Status string `json:"status"`
}
