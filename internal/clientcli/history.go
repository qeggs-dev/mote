package clientcli

import (
	"fmt"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/llm"
)

func (u *vimUI) findToolByCallID(callID string) *toolEntry {
	if callID == "" {
		return nil
	}
	for _, e := range u.tools {
		if e.CallID == callID {
			return e
		}
	}
	return nil
}

// runHistory renders the selected session with the same folded tool grouping
// as live turns (WebUI-like), instead of the old printer's result previews.
// Existing entries are reused by call id so numbers and expansion state stay
// stable when :history is issued more than once.
func (u *vimUI) runHistory(r *repl) {
	if r.current == "" {
		u.log.append("error: no current session; use /new or send a message first", logError)
		u.scroll = 0
		return
	}
	hist, err := r.api.ListMessages(r.ctx, r.current)
	if err != nil {
		u.log.append("error: "+err.Error(), logError)
		u.scroll = 0
		return
	}
	if len(hist.Messages) == 0 {
		u.log.append("(no messages)", logMeta)
		u.scroll = 0
		return
	}
	u.applyHistory(hist.Messages)
	u.scroll = 0
	u.goalX = -1
	u.resetCompletion()
	u.lastCtrlC = time.Time{}
	u.lastCtrlD = time.Time{}
}

// applyHistory renders a whole session's structured messages into the
// transcript. Tool call/result pairs become folded toolEntry blocks; user and
// assistant text keeps the [user] / [assistant] prefixes used by /history.
func (u *vimUI) applyHistory(messages []llm.Message) {
	entries := make([]*toolEntry, 0, 4)
	byCall := make(map[string]*toolEntry)
	for _, m := range messages {
		switch m.Role {
		case llm.RoleUser:
			u.log.append("[user] "+m.Content, logPlain)
		case llm.RoleAssistant:
			if strings.TrimSpace(m.Content) != "" {
				u.log.append("[assistant]", logMeta)
				u.log.appendMarkdown(m.Content)
			}
			for _, tc := range m.ToolCalls {
				e := u.findToolByCallID(tc.ID)
				if e == nil {
					e = &toolEntry{
						ID:          u.nextToolID,
						Name:        tc.Name,
						CallID:      tc.ID,
						Description: toolDescriptionFromArgs(tc.Arguments),
						Args:        tc.Arguments,
						HasCall:     true,
						HasArgs:     strings.TrimSpace(tc.Arguments) != "",
					}
					u.nextToolID++
					u.tools = append(u.tools, e)
				}
				entries = append(entries, e)
				if tc.ID != "" {
					byCall[tc.ID] = e
				}
				u.log.appendToolEntry(e)
			}
		case llm.RoleTool:
			e := byCall[m.ToolCallID]
			if e == nil && m.ToolCallID == "" {
				for _, cand := range entries {
					if !cand.HasResult {
						e = cand
						break
					}
				}
			}
			if e == nil && m.ToolCallID != "" {
				e = u.findToolByCallID(m.ToolCallID)
			}
			if e == nil {
				name := m.Name
				if name == "" {
					name = m.ToolCallID
				}
				e = &toolEntry{ID: u.nextToolID, Name: name, CallID: m.ToolCallID}
				u.nextToolID++
				u.tools = append(u.tools, e)
				entries = append(entries, e)
				if m.ToolCallID != "" {
					byCall[m.ToolCallID] = e
				}
				u.log.appendToolEntry(e)
			}
			if e.Name == "" {
				e.Name = m.Name
			}
			e.Result = m.Content
			e.HasResult = true
			if m.ToolCallID != "" {
				byCall[m.ToolCallID] = e
			}
		default:
			if m.Content != "" {
				u.log.append(fmt.Sprintf("[%s] %s", m.Role, m.Content), logPlain)
			}
		}
	}
}
