package clientcli

import (
	"strings"
	"time"
)

// openColon starts the NORMAL-mode ":" command line. The chat draft in u.buf
// (and its cursor) is left untouched while the command is edited in u.cmd.
func (u *vimUI) openColon() {
	u.colon = true
	u.cmd = editBuffer{}
	u.colonHistIdx = -1
	u.colonHistDraft = ""
	u.pending = ""
	u.flash = ""
}

func (u *vimUI) closeColon() {
	u.colon = false
	u.cmd = editBuffer{}
	u.colonHistIdx = -1
	u.colonHistDraft = ""
}

// handleColonKey edits the single-line ":" command. Enter executes and Esc or
// Ctrl+C cancels. History is the separate : command history.
func (u *vimUI) handleColonKey(ev keyEvent) cliEffect {
	u.flash = ""
	u.lastCtrlC = time.Time{}
	u.lastCtrlD = time.Time{}
	switch ev.kind {
	case keyEsc:
		u.closeColon()
	case keyEnter:
		return u.submitColon()
	case keyRune:
		u.cmd.insertRune(ev.r)
	case keyBackspace:
		u.cmd.backspace()
	case keyDelete:
		u.cmd.deleteForward()
	case keyLeft:
		u.cmd.moveLeft()
	case keyRight:
		u.cmd.moveRight()
	case keyHome:
		u.cmd.home()
	case keyEnd:
		u.cmd.end()
	case keyUp:
		u.colonHistoryPrev()
	case keyDown:
		u.colonHistoryNext()
	case keyPageUp:
		u.scrollBy(u.pageStep())
	case keyPageDown:
		u.scrollBy(-u.pageStep())
	case keyWheelUp:
		u.scrollBy(wheelScrollStep)
	case keyWheelDown:
		u.scrollBy(-wheelScrollStep)
	case keyCtrlLeft:
		u.cmd.pos = prevWord(u.cmd.text, u.cmd.pos)
	case keyCtrlRight:
		u.cmd.pos = nextWord(u.cmd.text, u.cmd.pos)
	case keyCtrlBackspace:
		if k := u.cmd.deleteWordBack(); k != "" {
			u.killRing = k
		}
	case keyAlt:
		switch ev.r {
		case 'b':
			u.cmd.pos = prevWord(u.cmd.text, u.cmd.pos)
		case 'f':
			u.cmd.pos = nextWord(u.cmd.text, u.cmd.pos)
		case 'd':
			if k := u.cmd.deleteWordForward(); k != "" {
				u.killRing = k
			}
		}
	case keyPaste:
		text := strings.ReplaceAll(ev.text, "\r\n", " ")
		text = strings.ReplaceAll(text, "\r", " ")
		text = strings.ReplaceAll(text, "\n", " ")
		var b strings.Builder
		for _, r := range text {
			if r == '\t' || (r >= 0x20 && r != 0x7f) {
				b.WriteRune(r)
			}
		}
		u.cmd.insertText(b.String())
	case keyCtrl:
		switch ev.r {
		case 'c':
			u.closeColon()
		case 'a':
			u.cmd.home()
		case 'e':
			u.cmd.end()
		case 'k':
			if k := u.cmd.deleteToLineEnd(); k != "" {
				u.killRing = k
			}
		case 'u':
			if k := u.cmd.deleteToLineStart(); k != "" {
				u.killRing = k
			}
		case 'w':
			if k := u.cmd.deleteWordBack(); k != "" {
				u.killRing = k
			}
		case 'y':
			if u.killRing != "" {
				u.cmd.insertText(u.killRing)
			}
		}
	}
	return cliEffect{}
}

// splitColonCommand splits one command line into a lowercase command name and
// its argument text. Leading ':' and '/' prefixes are accepted so both
// "sessions", ":sessions" and "/sessions" work inside the ':' prompt.
func splitColonCommand(line string) (name, rest string) {
	line = strings.TrimSpace(line)
	for len(line) > 0 && (line[0] == ':' || line[0] == '/') {
		line = strings.TrimSpace(line[1:])
	}
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return "", ""
	}
	name = strings.ToLower(fields[0])
	rest = strings.TrimSpace(strings.TrimPrefix(line, fields[0]))
	return name, rest
}

// submitColon executes the ":" command. Most names map directly to the existing
// slash commands through effectCommand; tool expansion commands are handled
// locally; :export is served by the new /export command which shares the
// existing apiclient.ExportSession call.
func (u *vimUI) submitColon() cliEffect {
	raw := strings.TrimSpace(u.cmd.String())
	u.closeColon()
	if raw == "" {
		return cliEffect{}
	}
	u.pushColonHistory(raw)
	name, rest := splitColonCommand(raw)
	if name == "" {
		return cliEffect{}
	}
	switch name {
	case "expand", "collapse", "toggle":
		u.commandToolState(name, rest)
		return cliEffect{}
	case "tools":
		u.commandListTools()
		return cliEffect{}
	case "history":
		return cliEffect{kind: effectHistory}
	case "q", "qa", "q!":
		return cliEffect{kind: effectCommand, text: "/quit"}
	}
	text := "/" + name
	if rest != "" {
		text += " " + rest
	}
	return cliEffect{kind: effectCommand, text: text}
}

func (u *vimUI) pushColonHistory(text string) {
	if text == "" {
		return
	}
	if len(u.colonHist) == 0 || u.colonHist[len(u.colonHist)-1] != text {
		u.colonHist = append(u.colonHist, text)
	}
	if len(u.colonHist) > maxHistory {
		u.colonHist = append([]string(nil), u.colonHist[len(u.colonHist)-maxHistory:]...)
	}
}

func (u *vimUI) colonHistoryPrev() {
	if len(u.colonHist) == 0 {
		return
	}
	if u.colonHistIdx == -1 {
		u.colonHistDraft = u.cmd.String()
		u.colonHistIdx = len(u.colonHist) - 1
	} else if u.colonHistIdx > 0 {
		u.colonHistIdx--
	} else {
		return
	}
	u.cmd = editBufferFromString(u.colonHist[u.colonHistIdx])
}

func (u *vimUI) colonHistoryNext() {
	if u.colonHistIdx == -1 {
		return
	}
	if u.colonHistIdx < len(u.colonHist)-1 {
		u.colonHistIdx++
		u.cmd = editBufferFromString(u.colonHist[u.colonHistIdx])
		return
	}
	u.colonHistIdx = -1
	u.cmd = editBufferFromString(u.colonHistDraft)
	u.colonHistDraft = ""
}
