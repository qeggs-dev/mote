package clientcli

import (
	"strconv"
	"strings"
)

// ---- CSS / presentational attribute whitelist for the HTML->ANSI layer ----
//
// Raw style attributes are never passed to a browser or terminal. They are
// tokenised here, each declaration is validated against a strict whitelist, and
// only normalised "property:value" pairs are kept on the sanitised HTML tree.
// Values containing url()/expression()/javascript:/data:, braces, semicolons,
// backslashes, quotes-like CSS escapes or control characters are rejected.
// Supported properties cover the ANSI character-format set:
//
//   color, background-color, background        16/256/TrueColor fg/bg
//   font-weight, font-style                    bold(1), italic(3) on/off
//   text-decoration[-line]                     underline, line-through, overline, blink
//   text-decoration-style                      underline 4 / double 4:2 / wavy 4:3
//   text-decoration-color                      underline colour SGR 58
//   opacity, visibility                        dim(2)/conceal(8)
//   filter: invert(1)                           reverse(7)
//   -mote-blink: slow|rapid|none                blink(5)/rapid blink(6)
//   -mote-underline-style: single|double|wavy   underline variants
//   -mote-reverse / -mote-conceal / -mote-overline: true|false
//   text-align                                  table-cell alignment only
//
// Anything else is ignored. Shape attributes on tags (b, strong, i, em, u, s,
// del, strike, overline, blink, mark, code, kbd, small...) are applied before
// the style attribute, so inline CSS overrides the tag default.

const mdHTMLMaxStyleLen = 4096
const mdHTMLMaxCSSDecls = 64
const mdHTMLMaxCSSValueLen = 512

func trimMarkdownCSSImportant(v string) string {
	t := strings.TrimSpace(v)
	if len(t) >= len("!important") && strings.EqualFold(t[len(t)-len("!important"):], "!important") {
		t = strings.TrimSpace(t[:len(t)-len("!important")])
	}
	return t
}

func markdownCSSValueUnsafe(v string) bool {
	if len(v) == 0 || len(v) > mdHTMLMaxCSSValueLen {
		return true
	}
	for _, r := range v {
		switch {
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			return true
		case r == '{' || r == '}' || r == ';' || r == '<' || r == '>' || r == '\\' || r == '@' || r == '!':
			return true
		}
	}
	lower := strings.ToLower(v)
	for _, bad := range []string{"url(", "expression(", "javascript:", "vbscript:", "data:", "var(", "@import", "behavior:", "-moz-binding"} {
		if strings.Contains(lower, bad) {
			return true
		}
	}
	return false
}

// sanitizeMarkdownCSSValue validates one declaration value for the given
// lower-case property and returns its canonical (lower-case) spelling.
func sanitizeMarkdownCSSValue(prop, raw string) (string, bool) {
	v := trimMarkdownCSSImportant(raw)
	if markdownCSSValueUnsafe(v) {
		return "", false
	}
	lower := strings.ToLower(strings.TrimSpace(v))
	switch prop {
	case "color", "background-color", "text-decoration-color", "-mote-underline-color":
		switch lower {
		case "inherit", "currentcolor", "initial", "unset":
			return lower, true
		}
		if _, _, ok := parseHTMLColor(lower); !ok {
			return "", false
		}
		return lower, true
	case "background":
		switch lower {
		case "none", "inherit", "currentcolor", "initial", "unset":
			return lower, true
		}
		if _, _, ok := parseHTMLColor(lower); !ok {
			return "", false
		}
		return lower, true
	case "font-weight":
		switch lower {
		case "normal", "bold", "bolder", "lighter":
			return lower, true
		}
		n, err := strconv.Atoi(lower)
		if err != nil || n < 1 || n > 1000 {
			return "", false
		}
		return lower, true
	case "font-style":
		switch lower {
		case "normal", "italic", "oblique":
			return lower, true
		}
		return "", false
	case "text-decoration", "text-decoration-line":
		tokens := strings.Fields(lower)
		if len(tokens) == 0 || len(tokens) > 8 {
			return "", false
		}
		for _, tok := range tokens {
			switch tok {
			case "none", "underline", "overline", "line-through", "blink", "rapid-blink", "double", "wavy", "curly", "solid", "dotted", "dashed":
				continue
			}
			if _, _, ok := parseHTMLColor(tok); !ok {
				return "", false
			}
		}
		return strings.Join(tokens, " "), true
	case "text-decoration-style":
		switch lower {
		case "solid", "double", "wavy", "curly", "dotted", "dashed":
			return lower, true
		}
		return "", false
	case "opacity":
		t := lower
		if strings.HasSuffix(t, "%") {
			f, ok := htmlFloat(strings.TrimSuffix(t, "%"))
			if !ok {
				return "", false
			}
			f = clampUnit(f / 100)
			return strconv.FormatFloat(f, 'g', -1, 64), true
		}
		f, ok := htmlFloat(t)
		if !ok {
			return "", false
		}
		return strconv.FormatFloat(clampUnit(f), 'g', -1, 64), true
	case "visibility":
		switch lower {
		case "visible", "hidden", "collapse":
			return lower, true
		}
		return "", false
	case "filter":
		compact := strings.ReplaceAll(lower, " ", "")
		if compact == "none" {
			return compact, true
		}
		if !strings.HasPrefix(compact, "invert(") || !strings.HasSuffix(compact, ")") {
			return "", false
		}
		arg := strings.TrimSuffix(strings.TrimPrefix(compact, "invert("), ")")
		f, ok := 0.0, false
		if strings.HasSuffix(arg, "%") {
			f, ok = htmlFloat(strings.TrimSuffix(arg, "%"))
			f /= 100
		} else {
			f, ok = htmlFloat(arg)
		}
		if !ok {
			return "", false
		}
		f = clampUnit(f)
		return "invert(" + strconv.FormatFloat(f, 'g', -1, 64) + ")", true
	case "text-align":
		switch lower {
		case "left", "right", "center", "start", "end":
			return lower, true
		}
		return "", false
	case "-mote-blink":
		switch lower {
		case "slow", "rapid", "none":
			return lower, true
		}
		return "", false
	case "-mote-underline-style":
		switch lower {
		case "single", "double", "wavy", "curly", "none":
			return lower, true
		}
		return "", false
	case "-mote-reverse", "-mote-conceal", "-mote-overline":
		switch lower {
		case "1", "true", "on", "yes":
			return "true", true
		case "0", "false", "off", "no":
			return "false", true
		}
		return "", false
	}
	return "", false
}

// sanitizeHTMLStyle turns a raw style attribute into a sequence of whitelisted,
// normalised declarations. Any control byte, comment, brace/backslash/at-rule
// or unlisted property/value is dropped; an oversized attribute is ignored.
func sanitizeHTMLStyle(raw string) string {
	if raw == "" || len(raw) > mdHTMLMaxStyleLen {
		return ""
	}
	for _, r := range raw {
		if r == '\t' || r == '\n' || r == '\r' || r == '\f' {
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return ""
		}
	}
	if strings.Contains(raw, "/*") || strings.Contains(raw, "*/") || strings.ContainsAny(raw, "{}") {
		return ""
	}
	decls := strings.Split(raw, ";")
	if len(decls) > mdHTMLMaxCSSDecls {
		decls = decls[:mdHTMLMaxCSSDecls]
	}
	clean := make([]string, 0, len(decls))
	for _, decl := range decls {
		decl = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(decl, "\n", " "), "\t", " "))
		if decl == "" {
			continue
		}
		colon := strings.IndexByte(decl, ':')
		if colon <= 0 {
			continue
		}
		prop := strings.ToLower(strings.TrimSpace(decl[:colon]))
		val, ok := sanitizeMarkdownCSSValue(prop, decl[colon+1:])
		if !ok {
			continue
		}
		clean = append(clean, prop+":"+val)
	}
	return strings.Join(clean, "; ")
}

// applyMarkdownHTMLAttrs applies legacy presentational attributes (color,
// bgcolor) and the sanitised style attribute to an inherited style. Attributes
// win over inherited styles, and inline CSS wins over the attributes/tag default.
func applyMarkdownHTMLAttrs(st mdStyle, attrs map[string]string) mdStyle {
	if attrs == nil {
		return st
	}
	if v, ok := attrs["color"]; ok {
		if c, transparent, valid := parseHTMLColor(v); valid {
			if transparent {
				st.fg = mdColor{}
				st.conceal = true
			} else {
				st.fg = c
			}
		}
	}
	if v, ok := attrs["bgcolor"]; ok {
		if c, transparent, valid := parseHTMLColor(v); valid {
			if transparent {
				st.bg = mdColor{}
			} else {
				st.bg = c
			}
		}
	}
	if style, ok := attrs["style"]; ok && style != "" {
		st = applyMarkdownCSS(st, style)
	}
	return st
}

// applyMarkdownCSS applies already-sanitised declarations sequentially. The
// input is copied by value so a child never mutates the parent style; after a
// child returns, sibling spans simply use the parent value again (correct SGR
// close/restore with the renderer emitting a fresh absolute sequence).
func applyMarkdownCSS(st mdStyle, style string) mdStyle {
	for _, decl := range strings.Split(style, ";") {
		decl = strings.TrimSpace(decl)
		colon := strings.IndexByte(decl, ':')
		if colon <= 0 {
			continue
		}
		prop := strings.ToLower(strings.TrimSpace(decl[:colon]))
		val := strings.ToLower(strings.TrimSpace(decl[colon+1:]))
		if val == "" {
			continue
		}
		switch prop {
		case "color":
			switch val {
			case "inherit", "currentcolor":
			case "initial", "unset":
				st.fg = mdColor{}
			default:
				if c, transparent, ok := parseHTMLColor(val); ok {
					if transparent {
						st.fg = mdColor{}
						st.conceal = true
					} else {
						st.fg = c
					}
				}
			}
		case "background-color", "background":
			switch val {
			case "none", "transparent":
				st.bg = mdColor{}
			case "inherit", "currentcolor":
			case "initial", "unset":
				st.bg = mdColor{}
			default:
				if c, transparent, ok := parseHTMLColor(val); ok {
					if transparent {
						st.bg = mdColor{}
					} else {
						st.bg = c
					}
				}
			}
		case "font-weight":
			switch val {
			case "normal", "lighter":
				st.bold = false
			case "bold", "bolder":
				st.bold = true
			default:
				if n, err := strconv.Atoi(val); err == nil {
					st.bold = n >= 600
				}
			}
		case "font-style":
			switch val {
			case "normal":
				st.italic = false
			case "italic", "oblique":
				st.italic = true
			}
		case "text-decoration", "text-decoration-line":
			// The shorthand replaces the decoration line set. Tag defaults were
			// applied before the style attribute, so <u style="text-decoration:none">
			// clears the underline while <s> keeps strike when a child sets underline.
			st.underline = false
			st.underlineKind = 0
			st.strike = false
			st.overline = false
			st.blink = false
			st.rapidBlink = false
			for _, tok := range strings.Fields(val) {
				switch tok {
				case "none":
				case "underline":
					st.underline = true
				case "overline":
					st.overline = true
				case "line-through":
					st.strike = true
				case "blink":
					st.blink = true
				case "rapid-blink":
					st.rapidBlink = true
				case "double":
					st.underlineKind = 2
				case "wavy", "curly":
					st.underlineKind = 3
				case "solid", "dotted", "dashed":
					st.underlineKind = 1
				default:
					if c, transparent, ok := parseHTMLColor(tok); ok {
						if transparent {
							st.underlineColor = mdColor{}
						} else {
							st.underlineColor = c
						}
					}
				}
			}
		case "text-decoration-style":
			switch val {
			case "double":
				st.underlineKind = 2
			case "wavy", "curly":
				st.underlineKind = 3
			default:
				st.underlineKind = 1
			}
		case "text-decoration-color", "-mote-underline-color":
			switch val {
			case "inherit", "currentcolor":
			case "transparent", "initial", "unset":
				st.underlineColor = mdColor{}
			default:
				if c, transparent, ok := parseHTMLColor(val); ok {
					if transparent {
						st.underlineColor = mdColor{}
					} else {
						st.underlineColor = c
					}
				}
			}
		case "opacity":
			if f, ok := htmlFloat(val); ok {
				switch {
				case f <= 0:
					st.conceal = true
					st.dim = true
				case f < 1:
					st.dim = true
				}
			}
		case "visibility":
			switch val {
			case "hidden", "collapse":
				st.conceal = true
			case "visible":
				st.conceal = false
			}
		case "filter":
			if val == "none" {
				st.reverse = false
			} else if strings.HasPrefix(val, "invert(") && strings.HasSuffix(val, ")") {
				if f, ok := htmlFloat(strings.TrimSuffix(strings.TrimPrefix(val, "invert("), ")")); ok {
					st.reverse = f > 0
				}
			}
		case "-mote-blink":
			switch val {
			case "slow":
				st.blink, st.rapidBlink = true, false
			case "rapid":
				st.blink, st.rapidBlink = false, true
			case "none":
				st.blink, st.rapidBlink = false, false
			}
		case "-mote-underline-style":
			switch val {
			case "single":
				st.underlineKind = 1
			case "double":
				st.underlineKind = 2
			case "wavy", "curly":
				st.underlineKind = 3
			case "none":
				st.underline = false
				st.underlineKind = 0
			}
		case "-mote-reverse":
			st.reverse = val == "true" || val == "1" || val == "on" || val == "yes"
		case "-mote-conceal":
			st.conceal = val == "true" || val == "1" || val == "on" || val == "yes"
		case "-mote-overline":
			st.overline = val == "true" || val == "1" || val == "on" || val == "yes"
		}
	}
	return st
}
