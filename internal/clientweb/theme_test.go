package clientweb

import (
	"regexp"
	"strings"
	"testing"
)

// TestThemeUsesDSHPalette pins the light theme to DSH's white canvas, cool grey
// chrome and blue accent, and the dark theme to DSH's near-black layers. These
// are the values used by the DSH appearance tokens on 2026-12-24; a future
// theme edit should update this test deliberately.
func TestThemeUsesDSHPalette(t *testing.T) {
	darkAt := strings.Index(appCSS, "@media (prefers-color-scheme: dark)")
	if darkAt < 0 {
		t.Fatal("app.css must keep a prefers-color-scheme: dark block")
	}
	light, dark := appCSS[:darkAt], appCSS[darkAt:]
	if !strings.Contains(light, "color-scheme: light dark") {
		t.Error("light block must declare color-scheme: light dark")
	}
	if !strings.Contains(appCSS, "--font-sans: -apple-system") || !strings.Contains(appCSS, "--font-mono:") {
		t.Error("theme must use the DSH system font stack and a mono stack")
	}

	wantLight := map[string]string{
		"--bg":            "#ffffff",
		"--surface":       "#f9fafb",
		"--ink":           "#0f1115",
		"--ink-secondary": "#61666b",
		"--muted":         "#81858c",
		"--accent":        "#4176e6",
		"--accent-soft":   "#e4edfd",
		"--user":          "#edf3fe",
		"--ok":            "#22c55e",
		"--err":           "#ec1313",
	}
	for name, want := range wantLight {
		if got := cssDecl(light, name); !strings.EqualFold(got, want) {
			t.Errorf("light %s = %q, want DSH-token value %q", name, got, want)
		}
	}
	wantDark := map[string]string{
		"--bg":            "#151517",
		"--surface":       "#1b1b1c",
		"--card":          "#232324",
		"--ink":           "#f9fafb",
		"--ink-secondary": "#cfd3d6",
		"--muted":         "#adb2b8",
		"--accent":        "#7aaaff",
		"--accent-soft":   "#34415b",
		"--ok":            "#22c55e",
		"--err":           "#f25a5a",
	}
	for name, want := range wantDark {
		if got := cssDecl(dark, name); !strings.EqualFold(got, want) {
			t.Errorf("dark %s = %q, want DSH-token value %q", name, got, want)
		}
	}

	// Guard against a regression back to the old warm-beige palette.
	for _, old := range []string{"#f5f2ea", "#fffdf8", "#181614", "#23201c", "#8b5e34", "#d6a46c"} {
		if strings.Contains(strings.ToLower(appCSS), old) {
			t.Errorf("app.css still contains the retired warm palette color %s", old)
		}
	}
	// Both themes must explicitly color the chrome surfaces, and the page must
	// surrender its own controls to the browser's light/dark form styling.
	if !strings.Contains(appCSS, "background: var(--surface)") {
		t.Error("sidebar must sit on the light DSH surface token")
	}
	if !strings.Contains(appCSS, "background: var(--card)") {
		t.Error("dark modal/card surfaces must use the dark DSH card token")
	}
}

var cssDeclReCache = map[string]*regexp.Regexp{}

func cssDecl(block, name string) string {
	re := cssDeclReCache[name]
	if re == nil {
		re = regexp.MustCompile("(?m)^\\s*" + regexp.QuoteMeta(name) + ":\\s*([^;]+);")
		cssDeclReCache[name] = re
	}
	m := re.FindStringSubmatch(block)
	if len(m) != 2 {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// TestThemeExplicitDataThemeOverrides verifies that the persisted app.js
// preference (html[data-theme]) truly overrides the OS media query in both
// directions: an explicit dark choice repeats the whole DSH dark token set and
// an explicit light choice blocks the dark media query while forcing light
// browser controls. The system media rule must not apply to explicit choices.
func TestThemeExplicitDataThemeOverrides(t *testing.T) {
	darkSelector := `html[data-theme="dark"] {`
	darkAt := strings.Index(appCSS, darkSelector)
	if darkAt < 0 {
		t.Fatal("app.css missing the explicit html[data-theme=dark] token block")
	}
	explicitDark := appCSS[darkAt:]
	wantDark := map[string]string{
		"--bg":            "#151517",
		"--surface":       "#1b1b1c",
		"--card":          "#232324",
		"--ink":           "#f9fafb",
		"--ink-secondary": "#cfd3d6",
		"--muted":         "#adb2b8",
		"--accent":        "#7aaaff",
		"--accent-soft":   "#34415b",
		"--ok":            "#22c55e",
		"--err":           "#f25a5a",
	}
	for name, want := range wantDark {
		if got := cssDecl(explicitDark, name); !strings.EqualFold(got, want) {
			t.Errorf("explicit dark %s = %q, want %q", name, got, want)
		}
	}
	if !strings.Contains(explicitDark, "color-scheme: dark;") {
		t.Error("explicit dark theme must force color-scheme: dark")
	}
	if !strings.Contains(appCSS, `html[data-theme="light"] { color-scheme: light; }`) {
		t.Error("explicit light theme must override color-scheme: light")
	}
	mediaAt := strings.Index(appCSS, "@media (prefers-color-scheme: dark)")
	if mediaAt < 0 || mediaAt > darkAt {
		t.Fatal("dark media block must precede the explicit data-theme override block")
	}
	mediaBlock := appCSS[mediaAt:darkAt]
	if !strings.Contains(mediaBlock, `html:not([data-theme="light"]):not([data-theme="dark"])`) {
		t.Error("system dark media rule must skip html nodes with an explicit light/dark data-theme")
	}
	if strings.Contains(mediaBlock, "  :root {") {
		t.Error("system dark media rule must not clobber explicit data-theme choices via :root")
	}
}
