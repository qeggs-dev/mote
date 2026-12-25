package clientcli

// beginInsert switches to the default typing mode; callers may take an undo
// snapshot and move the cursor first (i, a, I, A, o, O).
func (u *vimUI) beginInsert() {
	u.mode = modeInsert
	u.pending = ""
	u.goalX = -1
}

func (u *vimUI) pushUndo() {
	u.undo = append(u.undo, u.buf.clone())
	u.trimUndo()
}

func (u *vimUI) pushUndoCopy(before editBuffer) {
	u.undo = append(u.undo, before)
	u.trimUndo()
}

func (u *vimUI) trimUndo() {
	if len(u.undo) > maxUndo {
		u.undo = append([]editBuffer(nil), u.undo[len(u.undo)-maxUndo:]...)
	}
}

func (u *vimUI) handleNormalKey(ev keyEvent) cliEffect {
	if u.pending != "" {
		p := u.pending
		u.pending = ""
		return u.handleNormalPending(p, ev)
	}
	switch ev.kind {
	case keyEnter:
		return u.submit()
	case keyEsc:
		if u.pendingQuote != "" || u.hasSel {
			u.clearPendingQuote()
			u.flash = u.t("flash.quoteCleared")
		}
	case keyNewline:
		// Ctrl+J / Shift+Enter from NORMAL opens a new line at the cursor and
		// continues editing in INSERT.
		u.pushUndo()
		u.beginInsert()
		u.buf.insertRune('\n')
		return cliEffect{}
	case keyLeft:
		u.moveNormalLeft()
	case keyRight:
		u.moveNormalRight()
	case keyUp:
		u.moveVertical(-1)
	case keyDown:
		u.moveVertical(1)
	case keyHome:
		u.buf.home()
		u.goalX = -1
	case keyEnd:
		u.buf.end()
		u.goalX = -1
	case keyBackspace:
		u.moveNormalLeft()
	case keyDelete:
		u.deleteCharForwardOp()
	case keyTab:
		u.completeSlash()
	case keyCtrl:
		switch ev.r {
		case 'p':
			u.historyPrev()
		case 'n':
			u.historyNext()
		case 'a':
			u.buf.home()
			u.goalX = -1
		case 'e':
			u.buf.end()
			u.goalX = -1
		}
	case keyRune:
		u.handleNormalRune(ev.r)
	}
	return cliEffect{}
}

func (u *vimUI) handleNormalPending(p string, ev keyEvent) cliEffect {
	if ev.kind == keyEsc {
		return cliEffect{}
	}
	if ev.kind != keyRune {
		u.flash = u.t("normal.pendingCancelled")
		return cliEffect{}
	}
	r := ev.r
	switch p {
	case "g":
		if r == 'g' {
			u.buf.pos = 0
			u.goalX = -1
		} else {
			u.flash = u.t("normal.unboundG", r)
		}
	case "d":
		switch r {
		case 'd':
			u.deleteCurrentLine()
		case 'w':
			u.deleteWordOperator()
		case '$':
			u.deleteToEndOp()
		case '0':
			u.deleteToStartOp()
		default:
			u.flash = u.t("normal.unboundD", r)
		}
	case "y":
		if r == 'y' {
			u.yankCurrentLine()
		} else {
			u.flash = u.t("normal.unboundY", r)
		}
	case "c":
		if r == 'c' {
			u.changeCurrentLine()
		} else {
			u.flash = u.t("normal.unboundC", r)
		}
	case "r":
		u.replaceChar(r)
	}
	return cliEffect{}
}

func (u *vimUI) handleNormalRune(r rune) cliEffect {
	switch r {
	case 'h':
		u.moveNormalLeft()
	case 'l':
		u.moveNormalRight()
	case 'j':
		u.moveVertical(1)
	case 'k':
		u.moveVertical(-1)
	case 'i':
		u.pushUndo()
		u.beginInsert()
	case 'a':
		u.pushUndo()
		if u.buf.pos < len(u.buf.text) && u.buf.text[u.buf.pos] != '\n' {
			u.buf.pos++
		}
		u.beginInsert()
	case 'I':
		u.pushUndo()
		u.buf.firstNonBlank()
		u.beginInsert()
	case 'A':
		u.pushUndo()
		u.buf.end()
		u.beginInsert()
	case 'o':
		u.pushUndo()
		_, le := u.buf.lineBounds()
		u.buf.pos = le
		u.buf.insertRune('\n')
		u.beginInsert()
	case 'O':
		u.pushUndo()
		ls, _ := u.buf.lineBounds()
		u.buf.pos = ls
		u.buf.insertRune('\n')
		u.buf.pos = ls
		u.beginInsert()
	case 'x':
		u.deleteCharForwardOp()
	case 'X':
		u.deleteCharBackwardOp()
	case 'D':
		u.deleteToEndOp()
	case 'C':
		u.changeToEnd()
	case 'S':
		u.substituteLine()
	case 's':
		u.substituteChar()
	case 'J':
		u.joinNextLine()
	case '0':
		u.buf.home()
		u.goalX = -1
	case '^':
		u.buf.firstNonBlank()
		u.goalX = -1
	case '$':
		u.buf.end()
		u.goalX = -1
	case 'G':
		u.gotoLastLine()
	case 'g':
		u.pending = "g"
	case 'd':
		u.pending = "d"
	case 'y':
		u.pending = "y"
	case 'c':
		u.pending = "c"
	case 'r':
		u.pending = "r"
	case 'p':
		u.pasteAfter()
	case 'P':
		u.pasteBefore()
	case 'w':
		u.buf.pos = nextWord(u.buf.text, u.buf.pos)
		u.goalX = -1
	case 'b':
		u.buf.pos = prevWord(u.buf.text, u.buf.pos)
		u.goalX = -1
	case 'e':
		u.buf.pos = wordEnd(u.buf.text, u.buf.pos)
		u.goalX = -1
	case 'u':
		u.undoOnce()
	case ' ':
		u.moveNormalRight()
	case '/':
		u.pushUndo()
		u.beginInsert()
		u.buf.insertRune('/')
		u.flash = u.t("normal.slashHint")
	case ':':
		u.openColon()
	case 'v':
		u.beginVisualSelection()
	default:
		u.flash = u.t("normal.unboundKey", r)
	}
	return cliEffect{}
}

func (u *vimUI) moveNormalLeft() {
	if u.buf.pos > 0 && u.buf.text[u.buf.pos-1] != '\n' {
		u.buf.pos--
	}
	u.goalX = -1
}

func (u *vimUI) moveNormalRight() {
	if u.buf.pos < len(u.buf.text) && u.buf.text[u.buf.pos] != '\n' {
		u.buf.pos++
	}
	u.goalX = -1
}

func (u *vimUI) deleteCharForwardOp() {
	if u.buf.pos >= len(u.buf.text) || u.buf.text[u.buf.pos] == '\n' {
		return
	}
	before := u.buf.clone()
	u.buf.deleteForward()
	u.pushUndoCopy(before)
	u.killRing = ""
	u.goalX = -1
}

func (u *vimUI) deleteCharBackwardOp() {
	if u.buf.pos == 0 || u.buf.text[u.buf.pos-1] == '\n' {
		return
	}
	before := u.buf.clone()
	u.buf.pos--
	u.buf.deleteForward()
	u.pushUndoCopy(before)
	u.goalX = -1
}

func (u *vimUI) deleteToEndOp() {
	before := u.buf.clone()
	k := u.buf.deleteToLineEnd()
	if k == "" {
		u.flash = u.t("normal.noCharToDelete")
		return
	}
	u.pushUndoCopy(before)
	u.killRing = k
	u.goalX = -1
}

func (u *vimUI) deleteToStartOp() {
	before := u.buf.clone()
	k := u.buf.deleteToLineStart()
	if k == "" {
		return
	}
	u.pushUndoCopy(before)
	u.killRing = k
	u.goalX = -1
}

func (u *vimUI) deleteWordOperator() {
	before := u.buf.clone()
	k := u.buf.deleteWordForward()
	if k == "" {
		return
	}
	u.pushUndoCopy(before)
	u.killRing = k
	u.goalX = -1
}

func (u *vimUI) deleteCurrentLine() {
	start, end := u.buf.lineBounds()
	if len(u.buf.text) == 0 {
		// Deleting the only (empty) line is a no-op.
		return
	}
	before := u.buf.clone()
	u.yankLine = string(u.buf.text[start:end])
	u.hasYank = true
	delStart, delEnd := start, end
	if end < len(u.buf.text) {
		delEnd = end + 1
	} else if start > 0 {
		delStart = start - 1
	}
	u.buf.text = append(u.buf.text[:delStart], u.buf.text[delEnd:]...)
	u.buf.pos = delStart
	u.buf.clamp()
	u.pushUndoCopy(before)
	u.goalX = -1
	u.flash = u.t("normal.deletedLine")
}

func (u *vimUI) yankCurrentLine() {
	start, end := u.buf.lineBounds()
	u.yankLine = string(u.buf.text[start:end])
	u.hasYank = true
	u.flash = u.t("normal.yankedLine")
}

func (u *vimUI) changeCurrentLine() {
	before := u.buf.clone()
	start, end := u.buf.lineBounds()
	if end > start {
		u.killRing = string(u.buf.text[start:end])
		u.yankLine = u.killRing
		u.hasYank = true
		u.buf.deleteRange(start, end)
	}
	u.pushUndoCopy(before)
	u.beginInsert()
}

func (u *vimUI) replaceChar(r rune) {
	if r == '\n' {
		return
	}
	if u.buf.pos >= len(u.buf.text) || u.buf.text[u.buf.pos] == '\n' {
		u.flash = u.t("normal.noReplaceChar")
		return
	}
	before := u.buf.clone()
	u.buf.text[u.buf.pos] = r
	u.pushUndoCopy(before)
}

func (u *vimUI) changeToEnd() {
	before := u.buf.clone()
	k := u.buf.deleteToLineEnd()
	if k != "" {
		u.killRing = k
	}
	u.pushUndoCopy(before)
	u.beginInsert()
}

func (u *vimUI) substituteLine() {
	before := u.buf.clone()
	start, end := u.buf.lineBounds()
	if end > start {
		u.killRing = string(u.buf.text[start:end])
		u.buf.deleteRange(start, end)
	}
	u.pushUndoCopy(before)
	u.beginInsert()
}

func (u *vimUI) substituteChar() {
	before := u.buf.clone()
	if u.buf.pos < len(u.buf.text) && u.buf.text[u.buf.pos] != '\n' {
		u.killRing = string(u.buf.text[u.buf.pos])
		u.buf.deleteForward()
	}
	u.pushUndoCopy(before)
	u.beginInsert()
}

func (u *vimUI) joinNextLine() {
	_, le := u.buf.lineBounds()
	if le >= len(u.buf.text) {
		u.flash = u.t("normal.noNextLine")
		return
	}
	before := u.buf.clone()
	i := le + 1
	for i < len(u.buf.text) && (u.buf.text[i] == ' ' || u.buf.text[i] == '\t') {
		i++
	}
	joined := append([]rune(nil), u.buf.text[:le]...)
	if i < len(u.buf.text) && u.buf.text[i] != '\n' {
		joined = append(joined, ' ')
	}
	joined = append(joined, u.buf.text[i:]...)
	u.buf.text = joined
	u.buf.pos = le
	u.buf.clamp()
	u.goalX = -1
	u.pushUndoCopy(before)
}

func (u *vimUI) gotoLastLine() {
	i := len(u.buf.text) - 1
	for i >= 0 && u.buf.text[i] != '\n' {
		i--
	}
	u.buf.pos = i + 1
	u.goalX = -1
}

func (u *vimUI) pasteAfter() {
	if !u.hasYank {
		u.flash = u.t("normal.nothingToPaste")
		return
	}
	before := u.buf.clone()
	if len(u.buf.text) == 0 {
		u.buf = editBufferFromString(u.yankLine)
		u.buf.pos = 0
	} else {
		_, le := u.buf.lineBounds()
		u.buf.pos = le
		u.buf.insertText("\n" + u.yankLine)
		u.buf.pos = le + 1
	}
	u.pushUndoCopy(before)
	u.goalX = -1
	u.flash = u.t("normal.pasted")
}

func (u *vimUI) pasteBefore() {
	if !u.hasYank {
		u.flash = u.t("normal.nothingToPaste")
		return
	}
	before := u.buf.clone()
	if len(u.buf.text) == 0 {
		u.buf = editBufferFromString(u.yankLine)
		u.buf.pos = 0
	} else {
		ls, _ := u.buf.lineBounds()
		u.buf.pos = ls
		u.buf.insertText(u.yankLine + "\n")
		u.buf.pos = ls
	}
	u.pushUndoCopy(before)
	u.goalX = -1
	u.flash = u.t("normal.pasted")
}

func (u *vimUI) undoOnce() {
	if len(u.undo) == 0 {
		u.flash = u.t("normal.nothingToUndo")
		return
	}
	last := u.undo[len(u.undo)-1]
	u.undo = u.undo[:len(u.undo)-1]
	u.buf = last
	u.goalX = -1
	u.pending = ""
	u.flash = u.t("normal.undone")
}
