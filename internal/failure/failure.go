// Package failure defines mote's stable machine-readable error codes and
// the single-line JSON error document written to stderr and HTTP responses.
package failure

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Code is a stable, machine-readable error kind.
type Code string

const (
	Usage                 Code = "USAGE"
	Internal              Code = "INTERNAL"
	EnvMissing            Code = "ENV_MISSING"
	ConfigurationRequired Code = "CONFIG_REQUIRED"
	DBPathInvalid         Code = "DB_PATH_INVALID"
	DBParentMissing       Code = "DB_PARENT_MISSING"
	DBPermission          Code = "DB_PERMISSION"
	DBNotSQLite           Code = "DB_NOT_SQLITE"
	DBNotMote             Code = "DB_NOT_MOTE"
	DBLocked              Code = "DB_LOCKED"
	DBSchemaTooNew        Code = "DB_SCHEMA_TOO_NEW"
	DBSchemaTooOld        Code = "DB_SCHEMA_TOO_OLD"
	DBMetadataMismatch    Code = "DB_METADATA_MISMATCH"
	DBCorrupt             Code = "DB_CORRUPT"
	ClientUnknown         Code = "CLIENT_UNKNOWN"
	ClientNotFound        Code = "CLIENT_NOT_FOUND"
	ClientFailed          Code = "CLIENT_FAILED"
	ProtocolIncompatible  Code = "PROTOCOL_INCOMPATIBLE"
	HostStartFailed       Code = "HOST_START_FAILED"
	HostTimeout           Code = "HOST_TIMEOUT"
	HostExited            Code = "HOST_EXITED"
	HostShutdownFailed    Code = "HOST_SHUTDOWN_FAILED"
	HostUnreachable       Code = "HOST_UNREACHABLE"
	Unauthorized          Code = "UNAUTHORIZED"
	BadRequest            Code = "BAD_REQUEST"
	NotFound              Code = "NOT_FOUND"
	MethodNotAllowed      Code = "METHOD_NOT_ALLOWED"
	Conflict              Code = "CONFLICT"
	Locked                Code = "HOST_LOCKED"
)

// Error is a mote failure. Message is for humans; Code is for programs.
type Error struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
	cause   error
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message == "" {
		return string(e.Code)
	}
	return string(e.Code) + ": " + e.Message
}

// Unwrap exposes the underlying error for errors.Is/errors.As.
func (e *Error) Unwrap() error { return e.cause }

// New builds an Error with a formatted message.
func New(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Wrap builds an Error whose message ends with err.Error(). An empty format
// uses the underlying error text alone.
func Wrap(code Code, err error, format string, args ...any) *Error {
	msg := strings.TrimSpace(fmt.Sprintf(format, args...))
	if err != nil {
		if msg == "" {
			msg = err.Error()
		} else {
			msg = msg + ": " + err.Error()
		}
	}
	return &Error{Code: code, Message: msg, cause: err}
}

// As extracts a *Error, wrapping arbitrary errors as INTERNAL.
func As(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return New(Internal, "%v", err)
}

// CodeOf returns the stable code of err.
func CodeOf(err error) Code {
	if err == nil {
		return ""
	}
	return As(err).Code
}

// Envelope is the JSON shape used by stderr and HTTP error responses.
type Envelope struct {
	Error *Error `json:"error"`
}

// WriteJSON writes exactly one JSON line for err to w.
func WriteJSON(w io.Writer, err error) error {
	return json.NewEncoder(w).Encode(Envelope{Error: As(err)})
}

// ParseJSON extracts an error envelope from raw bytes. It accepts a single
// JSON document or scans lines for the last parseable error envelope.
func ParseJSON(data []byte) (*Error, bool) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil, false
	}
	if e, ok := parseOne([]byte(trimmed)); ok {
		return e, true
	}
	lines := strings.Split(trimmed, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if e, ok := parseOne([]byte(strings.TrimSpace(lines[i]))); ok {
			return e, true
		}
	}
	return nil, false
}
func parseOne(data []byte) (*Error, bool) {
	var env Envelope
	if err := json.Unmarshal(data, &env); err != nil || env.Error == nil || env.Error.Code == "" {
		return nil, false
	}
	return env.Error, true
}
