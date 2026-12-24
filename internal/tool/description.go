package tool

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxDescriptionLength is the maximum rune length accepted for a tool call's
// required description parameter.
const MaxDescriptionLength = 500

// ValidateDescription checks the model-supplied operation description required
// for every tool call. It returns the trimmed description. Descriptions must be
// a single line without control characters and no longer than 500 characters.
func ValidateDescription(raw string) (string, error) {
	desc := strings.TrimSpace(raw)
	if desc == "" {
		return "", errors.New("description is required")
	}
	if utf8.RuneCountInString(desc) > MaxDescriptionLength {
		return "", fmt.Errorf("description must be at most %d characters", MaxDescriptionLength)
	}
	for _, r := range desc {
		if unicode.IsControl(r) {
			return "", errors.New("description must be a single line without control characters")
		}
	}
	return desc, nil
}

// RequireDescription extracts and validates the required description field from
// raw tool arguments. Every registered tool must call it (directly or through a
// wrapper) so compliance metadata cannot be silently dropped.
func RequireDescription(args json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	var probe struct {
		Description json.RawMessage `json:"description"`
	}
	if err := json.Unmarshal(trimmed, &probe); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}
	raw := bytes.TrimSpace(probe.Description)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", errors.New("description is required")
	}
	var description string
	if err := json.Unmarshal(raw, &description); err != nil {
		return "", errors.New("description must be a string")
	}
	return ValidateDescription(description)
}

// Purpose returns the valid description carried by args, or an empty string when
// the arguments are malformed or the description is missing/invalid. It is used
// by the agent to prefix tool results with a Purpose line when available.
func Purpose(args json.RawMessage) string {
	desc, err := RequireDescription(args)
	if err != nil {
		return ""
	}
	return desc
}

// WithPurpose prefixes a model-visible tool result with the compliance Purpose
// line carried by the call's validated description. An empty purpose leaves
// content unchanged.
func WithPurpose(purpose, content string) string {
	if purpose == "" {
		return content
	}
	return "Purpose: " + purpose + "\n" + content
}
