package clientcli

import (
	"bufio"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// keyKind identifies a decoded keypress. Printable text arrives as keyRune;
// modified function keys that cannot be represented by a control byte (for
// example Shift+Enter via a CSI-u sequence) get their own kind.
type keyKind int

const (
	keyUnknown keyKind = iota
	keyRune
	keyEnter
	keyNewline // Shift+Enter, Ctrl+J, Alt/Option+Enter
	keyEsc
	keyBackspace
	keyDelete
	keyTab
	keyUp
	keyDown
	keyLeft
	keyRight
	keyHome
	keyEnd
	keyPageUp
	keyPageDown
	keyWheelUp
	keyWheelDown
	keyCtrl // key with Rune set to the lowercase letter (or '\', ']', '^', '_')
	keyCtrlLeft
	keyCtrlRight
	keyCtrlBackspace
	keyAlt   // key with Rune set to b/f/d (only from CSI-u sequences)
	keyPaste // bracketed paste; text carries the pasted content
	// Mouse selection events decoded from SGR 1006 reports. col/row are 1-based
	// terminal cells. The wheel keeps its own kinds so existing scrolling
	// bindings are unaffected; only the left button produces these.
	keyMouseDown
	keyMouseDrag
	keyMouseUp
)

type keyEvent struct {
	kind     keyKind
	r        rune
	text     string
	col, row int  // 1-based mouse cell for keyMouseDown/Drag/Up
	ctrl     bool // Ctrl modifier held on a mouse report (SGR bit 16)
}

const defaultEscTimeout = 40 * time.Millisecond

// keySource decodes raw terminal bytes (including UTF-8 and ANSI escape
// sequences) into key events. It runs one reader goroutine and exposes events
// on a channel so the UI loop can also listen for spinner ticks and results.
type keySource struct {
	events     chan keyEvent
	err        error
	bytes      chan byte
	escTimeout time.Duration
	pending    []byte
}

func newKeySource(r io.Reader, escTimeout time.Duration) *keySource {
	if escTimeout <= 0 {
		escTimeout = defaultEscTimeout
	}
	ks := &keySource{
		events:     make(chan keyEvent, 64),
		bytes:      make(chan byte, 256),
		escTimeout: escTimeout,
	}
	go ks.readBytes(r)
	go ks.decode()
	return ks
}

func (ks *keySource) readBytes(r io.Reader) {
	defer close(ks.bytes)
	br := bufio.NewReader(r)
	for {
		b, err := br.ReadByte()
		if err != nil {
			if err != io.EOF {
				ks.err = err
			}
			return
		}
		ks.bytes <- b
	}
}

// readByte reads the next byte, optionally waiting up to timeout for it. A
// non-positive timeout waits indefinitely. The boolean is false on timeout or
// EOF.
func (ks *keySource) readByte(timeout time.Duration) (byte, bool) {
	if n := len(ks.pending); n > 0 {
		b := ks.pending[n-1]
		ks.pending = ks.pending[:n-1]
		return b, true
	}
	if timeout <= 0 {
		b, ok := <-ks.bytes
		return b, ok
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case b, ok := <-ks.bytes:
		return b, ok
	case <-timer.C:
		return 0, false
	}
}

func (ks *keySource) pushback(b byte) {
	ks.pending = append(ks.pending, b)
}

func (ks *keySource) emit(ev keyEvent) {
	if ev.kind == keyUnknown {
		return
	}
	ks.events <- ev
}

func (ks *keySource) decode() {
	defer close(ks.events)
	for {
		b, ok := ks.readByte(0)
		if !ok {
			return
		}
		switch {
		case b == 0x1b:
			ks.emit(ks.escape())
		case b >= 0x80:
			ks.emit(ks.decodeUTF8(b))
		default:
			ks.emit(decodeControlByte(b))
		}
	}
}

func decodeControlByte(b byte) keyEvent {
	switch b {
	case 0x09:
		return keyEvent{kind: keyTab}
	case 0x0a:
		return keyEvent{kind: keyNewline}
	case 0x0d:
		return keyEvent{kind: keyEnter}
	case 0x08, 0x7f:
		return keyEvent{kind: keyBackspace}
	case 0x1c:
		return keyEvent{kind: keyCtrl, r: '\\'}
	case 0x1d:
		return keyEvent{kind: keyCtrl, r: ']'}
	case 0x1e:
		return keyEvent{kind: keyCtrl, r: '^'}
	case 0x1f:
		return keyEvent{kind: keyCtrl, r: '_'}
	case 0:
		return keyEvent{}
	}
	if b >= 0x01 && b <= 0x1a {
		return keyEvent{kind: keyCtrl, r: rune('a' + b - 1)}
	}
	if b >= 0x20 && b < 0x7f {
		return keyEvent{kind: keyRune, r: rune(b)}
	}
	return keyEvent{}
}

func (ks *keySource) decodeUTF8(lead byte) keyEvent {
	need := 0
	switch {
	case lead >= 0xf0:
		need = 3
	case lead >= 0xe0:
		need = 2
	case lead >= 0xc0:
		need = 1
	default:
		return keyEvent{}
	}
	buf := []byte{lead}
	for i := 0; i < need; i++ {
		b, ok := ks.readByte(0)
		if !ok {
			return keyEvent{}
		}
		buf = append(buf, b)
	}
	r, _ := utf8.DecodeRune(buf)
	if r == utf8.RuneError {
		return keyEvent{}
	}
	return keyEvent{kind: keyRune, r: r}
}

// escape parses what follows an ESC byte. To keep Esc reliable when typing
// quickly, historical Alt+letter bindings (ESC followed by a printable key) are
// NOT guessed here: the byte is pushed back and Esc is emitted. Alt shortcuts
// are recognised when a terminal sends unambiguous CSI-u sequences instead.
func (ks *keySource) escape() keyEvent {
	b, ok := ks.readByte(ks.escTimeout)
	if !ok {
		return keyEvent{kind: keyEsc}
	}
	switch b {
	case '[':
		return ks.parseCSI()
	case 'O':
		nb, ok := ks.readByte(ks.escTimeout)
		if !ok {
			return keyEvent{}
		}
		return ss3Key(nb)
	case 0x1b:
		ks.pushback(b)
		return keyEvent{kind: keyEsc}
	default:
		ks.pushback(b)
		return keyEvent{kind: keyEsc}
	}
}

// readBracketedPaste consumes the body between ESC[200~ and ESC[201~. The
// terminal only sends these markers after screenEnter enables bracketed paste.
func (ks *keySource) readBracketedPaste() keyEvent {
	const maxPaste = 1 << 22
	end := []byte{0x1b, '[', '2', '0', '1', '~'}
	var data []byte
	for {
		b, ok := ks.readByte(0)
		if !ok {
			return keyEvent{}
		}
		data = append(data, b)
		if len(data) >= len(end) && string(data[len(data)-len(end):]) == string(end) {
			data = data[:len(data)-len(end)]
			if len(data) > maxPaste {
				data = data[:maxPaste]
			}
			return keyEvent{kind: keyPaste, text: string(data)}
		}
	}
}

func ss3Key(b byte) keyEvent {
	switch b {
	case 'A':
		return keyEvent{kind: keyUp}
	case 'B':
		return keyEvent{kind: keyDown}
	case 'C':
		return keyEvent{kind: keyRight}
	case 'D':
		return keyEvent{kind: keyLeft}
	case 'H':
		return keyEvent{kind: keyHome}
	case 'F':
		return keyEvent{kind: keyEnd}
	}
	return keyEvent{}
}

func (ks *keySource) parseCSI() keyEvent {
	var b strings.Builder
	for {
		c, ok := ks.readByte(ks.escTimeout)
		if !ok {
			return keyEvent{}
		}
		if c >= 0x40 && c <= 0x7e {
			if c == '~' && b.String() == "200" {
				return ks.readBracketedPaste()
			}
			if c == 'M' && b.Len() == 0 {
				return ks.parseX10Mouse()
			}
			return decodeCSI(b.String(), c)
		}
		if b.Len() < 64 {
			b.WriteByte(c)
		}
	}
}

// parseX10Mouse decodes the three raw bytes that follow the legacy X10 mouse
// introducer ESC [ M. Terminals without SGR (1006) support fall back to this
// protocol after DECSET 1000 is enabled; only wheel buttons are mapped.
func (ks *keySource) parseX10Mouse() keyEvent {
	var buf [3]byte
	for i := range buf {
		b, ok := ks.readByte(ks.escTimeout)
		if !ok {
			return keyEvent{}
		}
		buf[i] = b
	}
	button := int(buf[0]) - 32
	col := int(buf[1]) - 32
	row := int(buf[2]) - 32
	if col < 1 || row < 1 {
		return keyEvent{}
	}
	return keyEvent{kind: mouseWheelKind(button, true)}
}

// mouseWheelKind classifies the button field shared by SGR (1006) and X10
// mouse reports. Bits 0-1 identify the button, bit 6 marks a wheel event, and
// shift (4), meta (8), ctrl (16) and motion (32) bits are masked away so a
// modified wheel still scrolls. Clicks, drags, other buttons and releases
// (pressed=false) produce keyUnknown.
func mouseWheelKind(button int, pressed bool) keyKind {
	if !pressed || button < 0 || button&^0x7f != 0 || button&0x40 == 0 {
		return keyUnknown
	}
	switch button & 3 {
	case 0:
		return keyWheelUp
	case 1:
		return keyWheelDown
	}
	return keyUnknown
}

// decodeSGRMouse decodes an SGR (1006) mouse report:
// ESC [ < button ; column ; row M (press/motion) or m (release). The wheel
// buttons 64/65 (plus optional modifier/motion bits) map to the existing
// wheel kinds. With button-event tracking (1002) the left button also maps:
// press -> keyMouseDown, motion with the left button held -> keyMouseDrag,
// release -> keyMouseUp, each carrying the 1-based column and row. Shift/meta
// bits are ignored; the ctrl bit (16) is preserved so the UI can distinguish
// Ctrl+click link activation from plain selection. Wheel modifiers are still
// ignored.
// Middle/right buttons, no-button motion, horizontal wheel, extended buttons
// and malformed reports are ignored.
func decodeSGRMouse(params string, final byte) keyEvent {
	if !strings.HasPrefix(params, "<") {
		return keyEvent{}
	}
	fields := strings.Split(params[1:], ";")
	if len(fields) != 3 {
		return keyEvent{}
	}
	button, errButton := strconv.Atoi(fields[0])
	col, errCol := strconv.Atoi(fields[1])
	row, errRow := strconv.Atoi(fields[2])
	if errButton != nil || errCol != nil || errRow != nil || col < 1 || row < 1 {
		return keyEvent{}
	}
	if wheel := mouseWheelKind(button, final == 'M'); wheel != keyUnknown {
		return keyEvent{kind: wheel}
	}
	if button&0x40 != 0 || button&0x80 != 0 {
		return keyEvent{} // wheel (incl. horizontal) or extended button
	}
	if button&0x03 != 0 {
		return keyEvent{} // middle/right button, or legacy release code
	}
	motion := button&0x20 != 0
	ctrl := button&16 != 0
	if final == 'm' {
		return keyEvent{kind: keyMouseUp, col: col, row: row, ctrl: ctrl}
	}
	if final != 'M' {
		return keyEvent{}
	}
	if motion {
		return keyEvent{kind: keyMouseDrag, col: col, row: row, ctrl: ctrl}
	}
	return keyEvent{kind: keyMouseDown, col: col, row: row, ctrl: ctrl}
}

func csiModifier(params string) int {
	if params == "" {
		return 1
	}
	parts := strings.Split(params, ";")
	last := parts[len(parts)-1]
	if i := strings.IndexByte(last, ':'); i >= 0 {
		last = last[:i]
	}
	n, err := strconv.Atoi(last)
	if err != nil || n <= 0 {
		return 1
	}
	return n
}

// decodeCSI is a pure decoder for a CSI sequence's parameter bytes and final
// byte. It understands xterm arrow/Home/End/Page/Delete sequences, modifyOtherKeys
// (CSI 27;mod;code~) and the CSI-u keyboard protocol used for Shift+Enter.
func decodeCSI(params string, final byte) keyEvent {
	switch final {
	case 'A':
		return keyEvent{kind: keyUp}
	case 'B':
		return keyEvent{kind: keyDown}
	case 'C':
		if mod := csiModifier(params); mod == 5 || mod == 6 {
			return keyEvent{kind: keyCtrlRight}
		}
		return keyEvent{kind: keyRight}
	case 'D':
		if mod := csiModifier(params); mod == 5 || mod == 6 {
			return keyEvent{kind: keyCtrlLeft}
		}
		return keyEvent{kind: keyLeft}
	case 'H':
		return keyEvent{kind: keyHome}
	case 'F':
		return keyEvent{kind: keyEnd}
	case 'M', 'm':
		return decodeSGRMouse(params, final)
	case '~':
		fields := strings.Split(params, ";")
		code, err := strconv.Atoi(fields[0])
		if err != nil {
			return keyEvent{}
		}
		switch code {
		case 1, 7:
			return keyEvent{kind: keyHome}
		case 4, 8:
			return keyEvent{kind: keyEnd}
		case 3:
			return keyEvent{kind: keyDelete}
		case 5:
			return keyEvent{kind: keyPageUp}
		case 6:
			return keyEvent{kind: keyPageDown}
		case 27:
			if len(fields) >= 3 {
				mod, e1 := strconv.Atoi(fields[1])
				key, e2 := strconv.Atoi(fields[2])
				if e1 == nil && e2 == nil {
					return decodeKittyCode(key, mod, "")
				}
			}
		}
		return keyEvent{}
	case 'u':
		fields := strings.Split(params, ";")
		codeField := fields[0]
		if i := strings.IndexByte(codeField, ':'); i >= 0 {
			codeField = codeField[:i]
		}
		code, err := strconv.Atoi(codeField)
		if err != nil {
			return keyEvent{}
		}
		mod := 1
		if len(fields) >= 2 {
			mf := fields[1]
			if i := strings.IndexByte(mf, ':'); i >= 0 {
				mf = mf[:i]
			}
			if n, e := strconv.Atoi(mf); e == nil && n > 0 {
				mod = n
			}
		}
		text := ""
		if len(fields) >= 3 {
			text = fields[2]
		}
		return decodeKittyCode(code, mod, text)
	}
	return keyEvent{}
}

// decodeKittyCode decodes a CSI-u / modifyOtherKeys key code and xterm
// modifier parameter (1 + shift(1) + alt(2) + ctrl(4) + super(8)).
func decodeKittyCode(code, mod int, text string) keyEvent {
	if mod < 1 {
		mod = 1
	}
	m := mod - 1
	shift := m&1 != 0
	alt := m&2 != 0
	ctrl := m&4 != 0

	switch code {
	case 13:
		if ctrl {
			return keyEvent{kind: keyEnter}
		}
		if shift || alt {
			return keyEvent{kind: keyNewline}
		}
		return keyEvent{kind: keyEnter}
	case 27:
		return keyEvent{kind: keyEsc}
	case 9:
		return keyEvent{kind: keyTab}
	case 127, 8:
		if ctrl {
			return keyEvent{kind: keyCtrlBackspace}
		}
		return keyEvent{kind: keyBackspace}
	case 32:
		if ctrl {
			return keyEvent{}
		}
		return keyEvent{kind: keyRune, r: ' '}
	}
	if ctrl && ((code >= 'a' && code <= 'z') || (code >= 'A' && code <= 'Z')) {
		r := unicode.ToLower(rune(code))
		switch r {
		case 'j':
			return keyEvent{kind: keyNewline}
		case 'm':
			return keyEvent{kind: keyEnter}
		case 'h':
			return keyEvent{kind: keyBackspace}
		case 'i':
			return keyEvent{kind: keyTab}
		}
		return keyEvent{kind: keyCtrl, r: r}
	}
	if alt && code >= 32 && code < 127 {
		r := unicode.ToLower(rune(code))
		if r == 'b' || r == 'f' || r == 'd' {
			return keyEvent{kind: keyAlt, r: r}
		}
		return keyEvent{}
	}
	if text != "" {
		if rs := []rune(text); len(rs) > 0 {
			return keyEvent{kind: keyRune, r: rs[0]}
		}
	}
	if code >= 32 {
		return keyEvent{kind: keyRune, r: rune(code)}
	}
	return keyEvent{}
}
