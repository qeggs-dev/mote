package clientcli

import (
	"fmt"
	"os"
	"strings"

	"github.com/qeggs-dev/mote/internal/failure"
)

// LanguageEnvVar is the environment variable that selects the CLI interface
// language when no --lang/--language flag is given. The Starter resolves the
// language once and passes the canonical code to its CLI child through this
// variable.
const LanguageEnvVar = "MOTE_CLI_LANG"

// DefaultLanguage is the CLI interface language when neither a flag nor the
// environment selects one.
const DefaultLanguage = "en"

// LanguageInfo is one selectable CLI interface language. The code list is the
// same 12 locales the WebUI offers; the CLI translation catalog is stored in
// locale_*.go (independent from the WebUI messages).
type LanguageInfo struct {
	Code string
	Name string
}

var languageOrder = []string{
	"en", "zh-CN", "zh-TW", "ja", "ko", "es", "fr", "de", "it", "pt-BR", "ru", "vi",
}

var languageNames = map[string]string{
	"en":    "English",
	"zh-CN": "简体中文",
	"zh-TW": "繁體中文",
	"ja":    "日本語",
	"ko":    "한국어",
	"es":    "Español",
	"fr":    "Français",
	"de":    "Deutsch",
	"it":    "Italiano",
	"pt-BR": "Português (Brasil)",
	"ru":    "Русский",
	"vi":    "Tiếng Việt",
}

// SupportedLanguages returns the selectable locales in display order.
func SupportedLanguages() []LanguageInfo {
	out := make([]LanguageInfo, 0, len(languageOrder))
	for _, code := range languageOrder {
		out = append(out, LanguageInfo{Code: code, Name: languageNames[code]})
	}
	return out
}

// LanguageCodes returns the canonical locale codes in display order.
func LanguageCodes() []string {
	return append([]string(nil), languageOrder...)
}

// LanguageList renders the supported locale codes for help and error text.
func LanguageList() string {
	return strings.Join(languageOrder, ", ")
}

// NormalizeLanguage maps a user-supplied language spelling onto one of the
// canonical locale codes.
//
// Accepted forms (case-insensitive, surrounding whitespace ignored, "_" treated
// like "-"):
//   - an exact supported code: en, zh-CN, zh-TW, ja, ko, es, fr, de, it,
//     pt-BR, ru, vi;
//   - a bare base language when it selects one supported locale: en, ja, ko,
//     es, fr, de, it, ru, vi;
//   - zh, zh-Hans, zh-SG -> zh-CN; zh-Hant, zh-HK, zh-MO -> zh-TW;
//   - pt, pt-PT -> pt-BR (the only Portuguese locale the CLI offers);
//   - any region variant of a supported base language maps to that locale:
//     en-US -> en, ja-JP -> ja, fr-CA -> fr, pt-PT -> pt-BR, ...
//
// The empty string and unknown languages are invalid.
func NormalizeLanguage(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	s = strings.ReplaceAll(s, "_", "-")
	low := strings.ToLower(s)
	// Exact canonical code first (zh-cn matches zh-CN here).
	for _, code := range languageOrder {
		if strings.ToLower(code) == low {
			return code, true
		}
	}
	switch low {
	case "zh", "zh-hans", "zh-cn", "zh-sg", "zh-hans-cn", "zh-hans-sg":
		return "zh-CN", true
	case "zh-hant", "zh-tw", "zh-hk", "zh-mo", "zh-hant-tw", "zh-hant-hk":
		return "zh-TW", true
	case "pt", "pt-br", "pt-pt", "pt-br-br":
		return "pt-BR", true
	}
	base := low
	if i := strings.IndexByte(low, '-'); i > 0 {
		base = low[:i]
	}
	if base != low {
		for _, code := range languageOrder {
			if strings.ToLower(code) == base {
				return code, true
			}
		}
		if base == "zh" {
			return "zh-CN", true
		}
		if base == "pt" {
			return "pt-BR", true
		}
	}
	return "", false
}

func invalidLanguageError(source, raw string) error {
	return failure.New(failure.Usage, "invalid %s %q: unsupported language; supported locales: %s", source, raw, LanguageList())
}

// RequestedLanguage resolves the language requested by an explicit flag or by
// MOTE_CLI_LANG. It returns "" when neither requested a language: the caller
// then consults the Host's stored cli_language setting and finally
// DefaultLanguage (en).
//
// flagSet reports whether the user explicitly passed --lang/--language; a
// value of "" with flagSet true is an invalid language (not "unset"). When a
// flag is given it wins even if the environment variable is invalid. Without
// a flag the environment value is validated and an unsupported value is a
// usage error.
func RequestedLanguage(flagValue string, flagSet bool, envValue string) (string, error) {
	if flagSet {
		code, ok := NormalizeLanguage(flagValue)
		if !ok {
			return "", invalidLanguageError("--lang", flagValue)
		}
		return code, nil
	}
	if s := strings.TrimSpace(envValue); s != "" {
		code, ok := NormalizeLanguage(s)
		if !ok {
			return "", invalidLanguageError(LanguageEnvVar, envValue)
		}
		return code, nil
	}
	return "", nil
}

// ResolveLanguage is RequestedLanguage followed by the default: the result is
// always a canonical locale code (DefaultLanguage when nothing was requested).
func ResolveLanguage(flagValue string, flagSet bool, envValue string) (string, error) {
	code, err := RequestedLanguage(flagValue, flagSet, envValue)
	if err != nil || code != "" {
		return code, err
	}
	return DefaultLanguage, nil
}

// runLanguage resolves the language requested by clientcli.Options.Lang (which
// the app already normalized from --lang/--language and the environment),
// falling back to MOTE_CLI_LANG for direct clientcli.Run callers. "" means no
// explicit request: Run consults the Host's saved setting and then defaults
// to en.
func runLanguage(optionValue string) (string, error) {
	if s := strings.TrimSpace(optionValue); s != "" {
		code, ok := NormalizeLanguage(s)
		if !ok {
			return "", invalidLanguageError("--lang", optionValue)
		}
		return code, nil
	}
	return RequestedLanguage("", false, os.Getenv(LanguageEnvVar))
}

// ValidateLanguage normalizes an already-resolved language code (for example
// Options.Lang handed from the Starter to clientcli.Run). Empty means "not
// specified": the caller consults the environment and then the default.
func ValidateLanguage(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return DefaultLanguage, nil
	}
	code, ok := NormalizeLanguage(raw)
	if !ok {
		return "", invalidLanguageError("language", raw)
	}
	return code, nil
}

// catalogs holds the per-locale message tables. Every locale has a complete
// table; messageFor additionally falls back to English when a key is missing.
var catalogs = map[string]map[string]string{
	"en":    catalogEN,
	"zh-CN": catalogZHHans,
	"zh-TW": catalogZHHant,
	"ja":    catalogJA,
	"ko":    catalogKO,
	"es":    catalogES,
	"fr":    catalogFR,
	"de":    catalogDE,
	"it":    catalogIT,
	"pt-BR": catalogPTBR,
	"ru":    catalogRU,
	"vi":    catalogVI,
}

// messageFor looks a message key up in the selected locale and falls back to
// English (then to the key itself) when the locale or key is absent.
func messageFor(lang, key string) string {
	if table, ok := catalogs[lang]; ok {
		if msg, found := table[key]; found {
			return msg
		}
	}
	if msg, found := catalogEN[key]; found {
		return msg
	}
	return key
}

// translate formats a localized message when args are supplied. Message
// templates use fmt-style verbs (%s, %d, %q, ...); localized text may reorder
// them with indexed verbs such as %[2]s.
func translate(lang, key string, args ...any) string {
	msg := messageFor(lang, key)
	if len(args) == 0 {
		return msg
	}
	return fmt.Sprintf(msg, args...)
}

// isNewSessionNotice reports whether a transcript line starts with the
// localized "(new session ...)" notice in any supported language. logView uses
// it to style those status lines without depending on the English text.
func isNewSessionNotice(s string) bool {
	for _, code := range languageOrder {
		msg := messageFor(code, "cmd.newSessionNotice")
		if i := strings.Index(msg, "%s"); i > 0 && strings.HasPrefix(s, msg[:i]) {
			return true
		}
	}
	return false
}

// UsageText returns the localized top-level mote --help text. The selected
// language is not a host or Agent setting: it only changes this static CLI
// help and the CLI interface strings.
func UsageText(lang string) string {
	return fmt.Sprintf(messageFor(lang, "app.usage"), LanguageList())
}
