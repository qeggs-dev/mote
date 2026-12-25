package clientcli

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/wire"
)

const (
	maxToolDescriptionRunes = 160
	maxToolResultRunes      = 20000
)

// toolEntry is one tool call plus its matching tool result. Tool calls are
// folded by default: only the number, tool name and model-supplied description
// are shown until an explicit :expand command marks Expanded.
type toolEntry struct {
	ID          int
	Name        string
	CallID      string
	Description string
	Args        string
	HasCall     bool
	HasArgs     bool
	Result      string
	HasResult   bool
	Expanded    bool
}

// toolDescriptionFromArgs extracts the required model-supplied "description"
// string from a tool call's JSON arguments. Malformed or legacy arguments
// simply yield an empty description.
func toolDescriptionFromArgs(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var probe struct {
		Description json.RawMessage `json:"description"`
	}
	if err := json.Unmarshal([]byte(raw), &probe); err != nil {
		return ""
	}
	if len(probe.Description) == 0 {
		return ""
	}
	var desc string
	if err := json.Unmarshal(probe.Description, &desc); err != nil {
		return ""
	}
	if strings.TrimSpace(desc) == "" {
		return ""
	}
	return desc
}

func summarizeToolDescription(desc string) string {
	s := oneLine(desc)
	rs := []rune(s)
	if len(rs) > maxToolDescriptionRunes {
		return string(rs[:maxToolDescriptionRunes-1]) + "…"
	}
	return s
}

func toolDisplayName(name string) string {
	return toolDisplayNameLang(DefaultLanguage, name)
}

func toolDisplayNameLang(lang, name string) string {
	name = oneLine(name)
	if name == "" {
		return translate(lang, "tool.unnamed")
	}
	return name
}

// toolEntryHeader is the default one-line collapsed view. It carries only the
// stable number, tool name and (summarised) description.
func toolEntryHeader(lang string, e *toolEntry) string {
	desc := summarizeToolDescription(e.Description)
	if desc == "" {
		desc = translate(lang, "tool.noDescription")
	}
	suffix := ""
	if e.Expanded {
		suffix = translate(lang, "tool.expandedSuffix")
	}
	return fmt.Sprintf("→ [%d] %s · %s%s", e.ID, toolDisplayNameLang(lang, e.Name), desc, suffix)
}

func findToolForResult(entries []*toolEntry, callID string) *toolEntry {
	if callID != "" {
		for _, e := range entries {
			if e.CallID == callID && !e.HasResult {
				return e
			}
		}
		return nil
	}
	for _, e := range entries {
		if !e.HasResult {
			return e
		}
	}
	return nil
}

// applyTurn converts one SendMessageResponse's structured messages into
// transcript lines and folded tool entries. Only messages after the last user
// message belong to this turn; older turns are never reprinted. Tool call and
// corresponding tool result messages are merged into a single toolEntry.
func (u *vimUI) applyTurn(res wire.SendMessageResponse) {
	start := -1
	for i := len(res.Messages) - 1; i >= 0; i-- {
		if res.Messages[i].Role == llm.RoleUser {
			start = i
			break
		}
	}
	printed := false
	var entries []*toolEntry
	if start >= 0 {
		entries = make([]*toolEntry, 0, 4)
		for _, m := range res.Messages[start+1:] {
			switch m.Role {
			case llm.RoleAssistant:
				if strings.TrimSpace(m.Content) != "" {
					u.log.appendMarkdown(m.Content)
					printed = true
				}
				for _, tc := range m.ToolCalls {
					e := &toolEntry{
						ID:          u.nextToolID,
						Name:        tc.Name,
						CallID:      tc.ID,
						Description: toolDescriptionFromArgs(tc.Arguments),
						Args:        tc.Arguments,
						HasCall:     true,
						HasArgs:     strings.TrimSpace(tc.Arguments) != "",
					}
					u.nextToolID++
					entries = append(entries, e)
					u.tools = append(u.tools, e)
					u.log.appendToolEntry(e)
					printed = true
				}
			case llm.RoleTool:
				e := findToolForResult(entries, m.ToolCallID)
				if e == nil {
					name := m.Name
					if name == "" {
						name = m.ToolCallID
					}
					e = &toolEntry{ID: u.nextToolID, Name: name, CallID: m.ToolCallID}
					u.nextToolID++
					entries = append(entries, e)
					u.tools = append(u.tools, e)
					u.log.appendToolEntry(e)
				} else if e.Name == "" {
					e.Name = m.Name
				}
				e.Result = m.Content
				e.HasResult = true
				printed = true
			case llm.RoleUser:
				// The submitted prompt was already echoed by the caller.
			default:
				if m.Content != "" {
					u.log.append(fmt.Sprintf("[%s] %s", m.Role, m.Content), logPlain)
					printed = true
				}
			}
		}
	}
	if !printed && res.Content != "" {
		u.log.appendMarkdown(res.Content)
		printed = true
	}
	if !printed {
		u.log.append(u.t("render.emptyResponse"), logPlain)
	}
	if res.ToolCalls > 0 {
		u.log.append(u.t("render.toolSummary", res.ToolCalls, res.Steps, res.Usage.TotalTokens), logMeta)
	}
}

func (u *vimUI) toolByID(id int) *toolEntry {
	for _, e := range u.tools {
		if e.ID == id {
			return e
		}
	}
	return nil
}

func (u *vimUI) commandToolState(op, args string) {
	tokens := strings.Fields(args)
	if len(tokens) == 0 {
		u.log.append(u.t("tool.usage", op), logError)
		return
	}
	all := false
	var ids []int
	for _, tok := range tokens {
		t := strings.ToLower(strings.TrimPrefix(tok, "#"))
		if t == "all" {
			all = true
			continue
		}
		n, err := strconv.Atoi(t)
		if err != nil || n < 1 {
			u.log.append(u.t("tool.invalidNumber", tok, op), logError)
			return
		}
		ids = append(ids, n)
	}
	apply := func(e *toolEntry) {
		switch op {
		case "expand":
			e.Expanded = true
		case "collapse":
			e.Expanded = false
		case "toggle":
			e.Expanded = !e.Expanded
		}
		// Tool rows are rendered from the entry's Expanded flag; invalidate the
		// transcript render cache so the next frame reflects the new fold state.
		u.log.rev++
	}
	if all {
		for _, e := range u.tools {
			apply(e)
		}
		if len(u.tools) == 0 {
			u.flash = u.t("tool.none")
		} else {
			u.flash = u.t("tool.allFlash", op, len(u.tools))
		}
		return
	}
	applied := 0
	for _, id := range ids {
		e := u.toolByID(id)
		if e == nil {
			u.log.append(u.t("tool.noEntry", id), logError)
			continue
		}
		apply(e)
		applied++
	}
	if applied == 1 && len(ids) == 1 {
		state := u.t("tool.state.collapsed")
		if e := u.toolByID(ids[0]); e != nil && e.Expanded {
			state = u.t("tool.state.expanded")
		}
		switch op {
		case "expand":
			u.flash = u.t("tool.flash.expanded", ids[0])
		case "collapse":
			u.flash = u.t("tool.flash.collapsed", ids[0])
		case "toggle":
			u.flash = u.t("tool.flash.state", ids[0], state)
		}
	}
}

func (u *vimUI) commandListTools() {
	if len(u.tools) == 0 {
		u.log.append(u.t("tool.none"), logMeta)
		return
	}
	for _, e := range u.tools {
		state := u.t("tool.state.collapsed")
		if e.Expanded {
			state = u.t("tool.state.expanded")
		}
		desc := summarizeToolDescription(e.Description)
		if desc == "" {
			desc = u.t("tool.noDescription")
		}
		u.log.append(fmt.Sprintf("[%d] %s · %s · %s", e.ID, toolDisplayNameLang(u.lang, e.Name), desc, state), logPlain)
	}
	u.scroll = 0
}
