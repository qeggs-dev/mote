package clientcli

import (
	"math"
	"strconv"
	"strings"
)

// ---- extended ANSI SGR style model ----
//
// mdStyle is the complete "character format" state the CLI Markdown/HTML
// renderer can emit. Structural attributes (bold, dim, italic, underline and
// its variants, blink, reverse, conceal, strike, overline) stay active under
// NO_COLOR / useColor=false; only colour (legacy fg, 16/256/TrueColor fg and
// bg, underline colour) is suppressed in that case. Every span carries the
// absolute combined style, so nested tags never need SGR state pushing and a
// child closes by simply returning to the parent span style.

type mdColorKind uint8

const (
	mdColorNone  mdColorKind = iota
	mdColorBasic             // n in 0..15: classic 30-37/90-97 (40-47/100-107 for bg)
	mdColor256               // n in 0..255: 38;5;n / 48;5;n
	mdColorRGB               // r,g,b: 38;2;r;g;b / 48;2;r;g;b
)

// mdColor is a comparable value type so mdStyle stays comparable (spans with
// identical styles are merged and wrap re-opens styles on every row).
type mdColor struct {
	kind    mdColorKind
	n       uint16
	r, g, b uint8
}

func mdBasicColor(n uint8) mdColor { return mdColor{kind: mdColorBasic, n: uint16(n)} }
func md256Color(n uint8) mdColor   { return mdColor{kind: mdColor256, n: uint16(n)} }
func mdRGBColor(r, g, b uint8) mdColor {
	return mdColor{kind: mdColorRGB, r: r, g: g, b: b}
}

// foregroundSGR returns the SGR parameter list (without ESC[ / m) for a
// foreground colour. Classic 16-colour names map to 30-37/90-97.
func (c mdColor) foregroundSGR() string {
	switch c.kind {
	case mdColorBasic:
		if c.n < 8 {
			return strconv.Itoa(30 + int(c.n))
		}
		if c.n < 16 {
			return strconv.Itoa(90 + int(c.n-8))
		}
	case mdColor256:
		return "38;5;" + strconv.Itoa(int(c.n))
	case mdColorRGB:
		return "38;2;" + strconv.Itoa(int(c.r)) + ";" + strconv.Itoa(int(c.g)) + ";" + strconv.Itoa(int(c.b))
	}
	return ""
}

func (c mdColor) backgroundSGR() string {
	switch c.kind {
	case mdColorBasic:
		if c.n < 8 {
			return strconv.Itoa(40 + int(c.n))
		}
		if c.n < 16 {
			return strconv.Itoa(100 + int(c.n-8))
		}
	case mdColor256:
		return "48;5;" + strconv.Itoa(int(c.n))
	case mdColorRGB:
		return "48;2;" + strconv.Itoa(int(c.r)) + ";" + strconv.Itoa(int(c.g)) + ";" + strconv.Itoa(int(c.b))
	}
	return ""
}

// underlineColorSGR emits the optional underline colour (SGR 58). The
// classic palette is expressed as 58;5;n (n 0..255 covers the 16-colour
// entries too); TrueColor uses 58;2;r;g;b.
func (c mdColor) underlineColorSGR() string {
	switch c.kind {
	case mdColorBasic:
		return "58;5;" + strconv.Itoa(int(c.n))
	case mdColor256:
		return "58;5;" + strconv.Itoa(int(c.n))
	case mdColorRGB:
		return "58;2;" + strconv.Itoa(int(c.r)) + ";" + strconv.Itoa(int(c.g)) + ";" + strconv.Itoa(int(c.b))
	}
	return ""
}

// ---- named CSS colours ----
//
// The base 16 names use the classic ANSI palette (so <font color="red"> is
// SGR 31, gray is the bright-black slot 90, and bright* names use 90-97).
// The wider CSS name set maps to exact TrueColor values. "transparent" and
// zero-alpha values are handled by parseHTMLColor instead of this table.
var markdownNamedColors = map[string]mdColor{
	"black":         mdBasicColor(0),
	"red":           mdBasicColor(1),
	"green":         mdBasicColor(2),
	"yellow":        mdBasicColor(3),
	"blue":          mdBasicColor(4),
	"magenta":       mdBasicColor(5),
	"fuchsia":       mdBasicColor(5),
	"cyan":          mdBasicColor(6),
	"aqua":          mdBasicColor(6),
	"white":         mdBasicColor(7),
	"gray":          mdBasicColor(8),
	"grey":          mdBasicColor(8),
	"brightblack":   mdBasicColor(8),
	"brightred":     mdBasicColor(9),
	"brightgreen":   mdBasicColor(10),
	"brightyellow":  mdBasicColor(11),
	"brightblue":    mdBasicColor(12),
	"brightmagenta": mdBasicColor(13),
	"brightcyan":    mdBasicColor(14),
	"brightwhite":   mdBasicColor(15),
	// legacy "light*" aliases often used in terminal documentation
	"lightred":     mdBasicColor(9),
	"lightgreen":   mdBasicColor(10),
	"lightyellow":  mdBasicColor(11),
	"lightblue":    mdBasicColor(12),
	"lightmagenta": mdBasicColor(13),
	"lightcyan":    mdBasicColor(14),
	"lightgray":    mdRGBColor(211, 211, 211),
	"lightgrey":    mdRGBColor(211, 211, 211),
	"silver":       mdRGBColor(192, 192, 192),
	"maroon":       mdRGBColor(128, 0, 0),
	"olive":        mdRGBColor(128, 128, 0),
	"lime":         mdRGBColor(0, 255, 0),
	"teal":         mdRGBColor(0, 128, 128),
	"navy":         mdRGBColor(0, 0, 128),
	"purple":       mdRGBColor(128, 0, 128),
	"orange":       mdRGBColor(255, 165, 0),
	"pink":         mdRGBColor(255, 192, 203),
	"brown":        mdRGBColor(165, 42, 42),
	"gold":         mdRGBColor(255, 215, 0),
	"violet":       mdRGBColor(238, 130, 238),
	"indigo":       mdRGBColor(75, 0, 130),
	"coral":        mdRGBColor(255, 127, 80),
	"salmon":       mdRGBColor(250, 128, 114),
	"tan":          mdRGBColor(210, 180, 140),
	"beige":        mdRGBColor(245, 245, 220),
	"ivory":        mdRGBColor(255, 255, 240),
	"lavender":     mdRGBColor(230, 230, 250),
	"turquoise":    mdRGBColor(64, 224, 208),
	"khaki":        mdRGBColor(240, 230, 140),
	"crimson":      mdRGBColor(220, 20, 60),
	"chartreuse":   mdRGBColor(127, 255, 0),
	"aquamarine":   mdRGBColor(127, 255, 212),
	"plum":         mdRGBColor(221, 160, 221),
	"orchid":       mdRGBColor(218, 112, 214),
	"wheat":        mdRGBColor(245, 222, 179),
	"tomato":       mdRGBColor(255, 99, 71),
	"chocolate":    mdRGBColor(210, 105, 30),
	"darkred":      mdRGBColor(139, 0, 0),
	"darkgreen":    mdRGBColor(0, 100, 0),
	"darkblue":     mdRGBColor(0, 0, 139),
	"darkgray":     mdRGBColor(169, 169, 169),
	"darkgrey":     mdRGBColor(169, 169, 169),
}

func clampUnit(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func htmlFloat(token string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(token), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// parseHTMLAlpha accepts a CSS alpha number (0..1) or percentage (0..100).
func parseHTMLAlpha(token string) (float64, bool) {
	t := strings.TrimSpace(token)
	if strings.HasSuffix(t, "%") {
		f, ok := htmlFloat(strings.TrimSuffix(t, "%"))
		if !ok {
			return 0, false
		}
		return clampUnit(f / 100), true
	}
	f, ok := htmlFloat(t)
	if !ok {
		return 0, false
	}
	return clampUnit(f), true
}

// parseHTMLChannel accepts 0..255 (numeric) or a 0..100% percentage.
func parseHTMLChannel(token string) (uint8, bool) {
	t := strings.TrimSpace(token)
	if strings.HasSuffix(t, "%") {
		f, ok := htmlFloat(strings.TrimSuffix(t, "%"))
		if !ok {
			return 0, false
		}
		f = clampUnit(f/100) * 255
		return uint8(math.Round(f)), true
	}
	f, ok := htmlFloat(t)
	if !ok {
		return 0, false
	}
	if f < 0 {
		f = 0
	}
	if f > 255 {
		f = 255
	}
	return uint8(math.Round(f)), true
}

// parseHTMLPercent reads a 0..100 percentage, rejecting bare/negative junk.
func parseHTMLPercent(token string) (float64, bool) {
	t := strings.TrimSpace(token)
	if !strings.HasSuffix(t, "%") {
		return 0, false
	}
	f, ok := htmlFloat(strings.TrimSuffix(t, "%"))
	if !ok {
		return 0, false
	}
	if f < 0 {
		f = 0
	}
	if f > 100 {
		f = 100
	}
	return f, true
}

func htmlFields(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f'
	})
}

// splitHTMLColorFunctionBody splits RGB/HSL arguments into the three channel
// tokens and an optional alpha token. Both legacy comma syntax and the modern
// "a b c / alpha" syntax are accepted.
func splitHTMLColorFunctionBody(inner string) (channels []string, alpha string, ok bool) {
	main := strings.TrimSpace(inner)
	if i := strings.IndexByte(main, '/'); i >= 0 {
		if strings.IndexByte(main[i+1:], '/') >= 0 {
			return nil, "", false
		}
		alpha = strings.TrimSpace(main[i+1:])
		main = strings.TrimSpace(main[:i])
	}
	parts := htmlFields(main)
	if len(parts) == 4 && alpha == "" {
		alpha = parts[3]
		parts = parts[:3]
	}
	if len(parts) != 3 {
		return nil, "", false
	}
	return parts, alpha, true
}

func parseHTMLRGBFunction(inner string) (mdColor, bool, bool) {
	parts, alpha, ok := splitHTMLColorFunctionBody(inner)
	if !ok {
		return mdColor{}, false, false
	}
	r, ok1 := parseHTMLChannel(parts[0])
	g, ok2 := parseHTMLChannel(parts[1])
	b, ok3 := parseHTMLChannel(parts[2])
	if !ok1 || !ok2 || !ok3 {
		return mdColor{}, false, false
	}
	a := 1.0
	if alpha != "" {
		a, ok = parseHTMLAlpha(alpha)
		if !ok {
			return mdColor{}, false, false
		}
	}
	if a <= 0 {
		return mdColor{}, true, true
	}
	return mdRGBColor(r, g, b), false, true
}

func parseHTMLAngle(token string) (float64, bool) {
	t := strings.ToLower(strings.TrimSpace(token))
	switch {
	case strings.HasSuffix(t, "deg"):
		return htmlFloat(strings.TrimSuffix(t, "deg"))
	case strings.HasSuffix(t, "grad"):
		f, ok := htmlFloat(strings.TrimSuffix(t, "grad"))
		return f * 0.9, ok
	case strings.HasSuffix(t, "rad"):
		f, ok := htmlFloat(strings.TrimSuffix(t, "rad"))
		return f * 180 / math.Pi, ok
	case strings.HasSuffix(t, "turn"):
		f, ok := htmlFloat(strings.TrimSuffix(t, "turn"))
		return f * 360, ok
	default:
		return htmlFloat(t)
	}
}

func hueToRGB(p, q, t float64) float64 {
	if t < 0 {
		t++
	}
	if t > 1 {
		t--
	}
	switch {
	case t < 1.0/6.0:
		return p + (q-p)*6*t
	case t < 0.5:
		return q
	case t < 2.0/3.0:
		return p + (q-p)*(2.0/3.0-t)*6
	default:
		return p
	}
}

func parseHTMLHSLFunction(inner string) (mdColor, bool, bool) {
	parts, alpha, ok := splitHTMLColorFunctionBody(inner)
	if !ok {
		return mdColor{}, false, false
	}
	h, ok1 := parseHTMLAngle(parts[0])
	s, ok2 := parseHTMLPercent(parts[1])
	l, ok3 := parseHTMLPercent(parts[2])
	if !ok1 || !ok2 || !ok3 {
		return mdColor{}, false, false
	}
	a := 1.0
	if alpha != "" {
		a, ok = parseHTMLAlpha(alpha)
		if !ok {
			return mdColor{}, false, false
		}
	}
	if a <= 0 {
		return mdColor{}, true, true
	}
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	h /= 360
	s /= 100
	l /= 100
	if s == 0 {
		v := uint8(math.Round(l * 255))
		return mdRGBColor(v, v, v), false, true
	}
	q := l * (1 + s)
	if l >= 0.5 {
		q = l + s - l*s
	}
	p := 2*l - q
	r := hueToRGB(p, q, h+1.0/3.0)
	g := hueToRGB(p, q, h)
	b := hueToRGB(p, q, h-1.0/3.0)
	return mdRGBColor(uint8(math.Round(r*255)), uint8(math.Round(g*255)), uint8(math.Round(b*255))), false, true
}

func parseHTMLHexColor(v string) (mdColor, bool, bool) {
	hex := strings.TrimPrefix(v, "#")
	if len(hex) != 3 && len(hex) != 4 && len(hex) != 6 && len(hex) != 8 {
		return mdColor{}, false, false
	}
	for _, r := range hex {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return mdColor{}, false, false
		}
	}
	var rgb [4]uint8
	switch len(hex) {
	case 3, 4:
		for i := 0; i < len(hex); i++ {
			n, _ := strconv.ParseUint(string([]byte{hex[i], hex[i]}), 16, 8)
			rgb[i] = uint8(n)
		}
	case 6:
		for i := 0; i < 3; i++ {
			n, _ := strconv.ParseUint(hex[i*2:i*2+2], 16, 8)
			rgb[i] = uint8(n)
		}
		rgb[3] = 255
	case 8:
		for i := 0; i < 4; i++ {
			n, _ := strconv.ParseUint(hex[i*2:i*2+2], 16, 8)
			rgb[i] = uint8(n)
		}
	}
	if len(hex) == 3 || len(hex) == 6 {
		rgb[3] = 255
	}
	if rgb[3] == 0 {
		return mdColor{}, true, true
	}
	return mdRGBColor(rgb[0], rgb[1], rgb[2]), false, true
}

// parseHTMLColor parses the whitelisted CSS colour syntaxes: named colours,
// #rgb/#rgba/#rrggbb/#rrggbbaa, rgb()/rgba(), hsl()/hsla(), and the explicit
// terminal palette syntaxes ansi(n) (0..15) / ansi256(n) (0..255). The second
// result reports transparent/zero alpha; ok is false for anything else.
func parseHTMLColor(raw string) (mdColor, bool, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return mdColor{}, false, false
	}
	if v == "transparent" {
		return mdColor{}, true, true
	}
	if c, ok := markdownNamedColors[v]; ok {
		return c, false, true
	}
	if strings.HasPrefix(v, "#") {
		return parseHTMLHexColor(v)
	}
	open := strings.IndexByte(v, '(')
	if open <= 0 || !strings.HasSuffix(v, ")") {
		return mdColor{}, false, false
	}
	name := strings.TrimSpace(v[:open])
	inner := v[open+1 : len(v)-1]
	switch name {
	case "rgb", "rgba":
		return parseHTMLRGBFunction(inner)
	case "hsl", "hsla":
		return parseHTMLHSLFunction(inner)
	case "ansi", "ansi256":
		t := strings.TrimSpace(inner)
		n, err := strconv.Atoi(t)
		if err != nil || n < 0 || n > 255 {
			return mdColor{}, false, false
		}
		if name == "ansi" {
			if n > 15 {
				return mdColor{}, false, false
			}
			return mdBasicColor(uint8(n)), false, true
		}
		return md256Color(uint8(n)), false, true
	}
	return mdColor{}, false, false
}
