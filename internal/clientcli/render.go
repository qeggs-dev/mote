package clientcli

import (
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/wire"
)

const (
	maxArgumentPreview = 160
	maxResultPreview   = 200
)

// titleFromText is titleFromTextLang for the default (English) language.
func titleFromText(text string) string {
	return titleFromTextLang(DefaultLanguage, text)
}

// titleFromTextLang collapses whitespace and keeps auto-generated session
// titles short enough to fit in a sidebar. An empty prompt uses the localized
// "New chat" default title.
func titleFromTextLang(lang, text string) string {
	fields := strings.FieldsFunc(text, unicode.IsSpace)
	s := strings.Join(fields, " ")
	r := []rune(s)
	if len(r) == 0 {
		return translate(lang, "cmd.session.defaultTitle")
	}
	if len(r) > 48 {
		return string(r[:47]) + "…"
	}
	return s
}

// oneLine collapses all whitespace (including newlines) into single spaces.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// truncateRunes bounds a single-line preview and tells the user how much was
// omitted, so large tool output never floods the terminal.
func truncateRunes(lang, s string, max int) string {
	if max <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + translate(lang, "render.moreChars", len(r)-max)
}

func summarizeArguments(lang, raw string) string {
	s := oneLine(raw)
	if s == "" {
		return ""
	}
	return truncateRunes(lang, s, maxArgumentPreview)
}

func summarizeResult(lang, content string) string {
	s := strings.TrimSpace(content)
	if s == "" {
		return translate(lang, "render.emptyResult")
	}
	lines := strings.Split(s, "\n")
	out := truncateRunes(lang, oneLine(lines[0]), maxResultPreview)
	if len(lines) > 1 {
		out += translate(lang, "render.moreLines", len(lines)-1)
	}
	return out
}

func formatToolCall(lang string, tc llm.ToolCall) string {
	name := oneLine(tc.Name)
	if name == "" {
		name = translate(lang, "render.unnamedTool")
	}
	args := summarizeArguments(lang, tc.Arguments)
	if args == "" {
		return "→ " + name
	}
	return "→ " + name + " " + args
}

func formatToolResult(lang string, m llm.Message, names map[string]string) string {
	name := names[m.ToolCallID]
	if name == "" {
		name = m.Name
	}
	preview := summarizeResult(lang, m.Content)
	if name != "" {
		return "← " + oneLine(name) + ": " + preview
	}
	if m.ToolCallID != "" {
		return "← " + m.ToolCallID + ": " + preview
	}
	return "← " + preview
}

// renderTurn draws only the messages added by this turn: everything from the
// last user message in the returned history onward. Older turns, tool calls
// and tool results are never reprinted.
func (r *repl) renderTurn(res wire.SendMessageResponse) {
	start := -1
	for i := len(res.Messages) - 1; i >= 0; i-- {
		if res.Messages[i].Role == llm.RoleUser {
			start = i
			break
		}
	}
	printed := false
	if start >= 0 {
		names := make(map[string]string)
		for _, m := range res.Messages[start+1:] {
			if r.printTurnMessage(m, names) {
				printed = true
			}
		}
	}
	if !printed && res.Content != "" {
		fmt.Fprintln(r.out, res.Content)
		printed = true
	}
	if !printed {
		fmt.Fprintln(r.out, r.t("render.emptyResponse"))
	}
	if res.ToolCalls > 0 {
		fmt.Fprintln(r.out, r.t("render.toolSummary", res.ToolCalls, res.Steps, res.Usage.TotalTokens))
	}
}

func (r *repl) printTurnMessage(m llm.Message, names map[string]string) bool {
	switch m.Role {
	case llm.RoleAssistant:
		printed := false
		if strings.TrimSpace(m.Content) != "" {
			fmt.Fprintln(r.out, m.Content)
			printed = true
		}
		for _, tc := range m.ToolCalls {
			if tc.ID != "" {
				names[tc.ID] = tc.Name
			}
			fmt.Fprintln(r.out, formatToolCall(r.lang, tc))
			printed = true
		}
		return printed
	case llm.RoleTool:
		fmt.Fprintln(r.out, formatToolResult(r.lang, m, names))
		return true
	case llm.RoleUser:
		// The prompt the user just typed is already on screen.
		return false
	default:
		if m.Content != "" {
			fmt.Fprintf(r.out, "[%s] %s\n", m.Role, m.Content)
			return true
		}
	}
	return false
}

func printMessage(lang string, w io.Writer, m llm.Message, names map[string]string) {
	switch m.Role {
	case llm.RoleTool:
		label := m.ToolCallID
		if name := names[m.ToolCallID]; name != "" {
			label = name + " " + m.ToolCallID
		} else if m.Name != "" {
			label = m.Name + " " + m.ToolCallID
		}
		label = strings.TrimSpace(label)
		if label == "" {
			label = translate(lang, "render.toolResultLabel")
		}
		fmt.Fprintf(w, "[tool %s] %s\n", label, summarizeResult(lang, m.Content))
	case llm.RoleAssistant:
		if m.Content != "" {
			fmt.Fprintf(w, "[assistant] %s\n", m.Content)
		}
		for _, tc := range m.ToolCalls {
			if tc.ID != "" {
				names[tc.ID] = tc.Name
			}
			fmt.Fprintf(w, translate(lang, "render.assistantToolCall")+"\n", tc.Name, summarizeArguments(lang, tc.Arguments))
		}
	case llm.RoleUser:
		fmt.Fprintf(w, "[user] %s\n", m.Content)
	default:
		fmt.Fprintf(w, "[%s] %s\n", m.Role, m.Content)
	}
}

// renderTurnStreamed finishes a turn whose visible assistant text was already
// written incrementally by the streaming printer. It prints only the parts not
// streamed (tool calls, tool results and the summary) so the assistant content
// is not duplicated. When wroteText is false (e.g. the provider is Chat-only
// and the stream carried no deltas) it falls back to the normal renderer.
func (r *repl) renderTurnStreamed(res wire.SendMessageResponse, wroteText bool) {
	if !wroteText {
		r.renderTurn(res)
		return
	}
	start := -1
	for i := len(res.Messages) - 1; i >= 0; i-- {
		if res.Messages[i].Role == llm.RoleUser {
			start = i
			break
		}
	}
	names := make(map[string]string)
	if start >= 0 {
		for _, m := range res.Messages[start+1:] {
			switch m.Role {
			case llm.RoleAssistant:
				for _, tc := range m.ToolCalls {
					if tc.ID != "" {
						names[tc.ID] = tc.Name
					}
					fmt.Fprintln(r.out, formatToolCall(r.lang, tc))
				}
			case llm.RoleTool:
				fmt.Fprintln(r.out, formatToolResult(r.lang, m, names))
			case llm.RoleUser:
				// Already displayed by the streamed text deltas.
			default:
				if m.Content != "" {
					fmt.Fprintf(r.out, "[%s] %s\n", m.Role, m.Content)
				}
			}
		}
	}
	if res.ToolCalls > 0 {
		fmt.Fprintln(r.out, r.t("render.toolSummary", res.ToolCalls, res.Steps, res.Usage.TotalTokens))
	}
}
