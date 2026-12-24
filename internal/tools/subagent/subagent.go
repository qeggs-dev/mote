// Package subagent provides the one-level delegation tool exposed to mote's
// parent agent. The tool validates its arguments and calls a host-supplied
// runner; the host owns session creation and the child agent loop.
package subagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/tool"
)

const (
	// ToolName is the model-visible tool name.
	ToolName = "subagent"
	// MaxNameLength is the maximum rune length of the optional child label.
	MaxNameLength = 64
	// MaxTitlePromptRunes is how much of the prompt is used as a session title
	// when the optional name is omitted.
	MaxTitlePromptRunes = 48
	// TitlePrefix starts every child session title.
	TitlePrefix = "Subagent: "
)

// Request is the validated task passed to the runner.
type Request struct {
	Prompt string
	Name   string
}

// Result is what the runner reports back from the child session.
type Result struct {
	SessionID string
	Content   string
}

// Runner runs one synchronous child turn. The host supplies this callback so
// the tool package does not depend on the host, store or agent loop.
type Runner func(ctx context.Context, req Request) (Result, error)

// Tool implements tool.Tool.
type Tool struct {
	run Runner
}

// New returns the subagent tool backed by run.
func New(run Runner) *Tool { return &Tool{run: run} }

// Definition exposes the subagent function schema to the parent model.
func (t *Tool) Definition() llm.ToolSpec {
	return llm.ToolSpec{
		Name:        ToolName,
		Description: "Delegate a self-contained task to a fresh subagent session in the same workspace. The subagent starts with an empty context, has only the file tools (it cannot delegate further), and runs synchronously. Use it when a subtask can be completed independently; include every needed fact and constraint in prompt. Returns the child session id and the subagent's final report.",
		Parameters:  json.RawMessage(subagentSchema),
	}
}

// Execute validates description, prompt and name before invoking the runner.
// The returned text always includes the child session id and final content.
func (t *Tool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if _, err := tool.RequireDescription(args); err != nil {
		return "", err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if t == nil || t.run == nil {
		return "", errors.New("subagent: runner is not configured")
	}
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	var in struct {
		Prompt string `json:"prompt"`
		Name   string `json:"name"`
	}
	if err := json.Unmarshal(trimmed, &in); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}
	prompt, err := validatePrompt(in.Prompt)
	if err != nil {
		return "", err
	}
	name, err := validateName(in.Name)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	res, err := t.run(ctx, Request{Prompt: prompt, Name: name})
	if err != nil {
		if res.SessionID != "" {
			return "", fmt.Errorf("subagent session %s: %w", res.SessionID, err)
		}
		return "", fmt.Errorf("subagent: %w", err)
	}
	sessionID := strings.TrimSpace(res.SessionID)
	if sessionID == "" {
		return "", errors.New("subagent: runner returned no child session id")
	}
	content := strings.TrimSpace(res.Content)
	if content == "" {
		content = "(the subagent returned no final response)"
	}
	return fmt.Sprintf("Subagent session: %s\n\n%s", sessionID, content), nil
}

func validatePrompt(raw string) (string, error) {
	prompt := strings.TrimSpace(raw)
	if prompt == "" {
		return "", errors.New("prompt is required and must not be empty")
	}
	return prompt, nil
}

func validateName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", nil
	}
	if utf8.RuneCountInString(name) > MaxNameLength {
		return "", fmt.Errorf("name must be at most %d characters", MaxNameLength)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", errors.New("name must be a single line without control characters")
		}
	}
	return name, nil
}

// TitleFor builds the child session title from the validated name, or from a
// short whitespace-collapsed prompt brief when name is empty.
func TitleFor(name, prompt string) string {
	label := strings.TrimSpace(name)
	if label == "" {
		label = promptBrief(prompt, MaxTitlePromptRunes)
	}
	if label == "" {
		label = "task"
	}
	return TitlePrefix + label
}

func promptBrief(prompt string, maxRunes int) string {
	joined := strings.Join(strings.Fields(prompt), " ")
	if maxRunes <= 0 || utf8.RuneCountInString(joined) <= maxRunes {
		return joined
	}
	if maxRunes == 1 {
		return "…"
	}
	runes := []rune(joined)
	return string(runes[:maxRunes-1]) + "…"
}

const subagentSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this subagent call is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "prompt": {
      "type": "string",
      "description": "Required. The complete task for the subagent. Include all relevant context and constraints; the subagent starts with a fresh context, cannot ask follow-up questions, and runs synchronously. Must not be empty."
    },
    "name": {
      "type": "string",
      "description": "Optional short display label for the child session title. Single line, no control characters, at most 64 characters. When omitted, a short brief is taken from prompt."
    }
  },
  "required": ["description", "prompt"],
  "additionalProperties": false
}`
