package host

import "strings"

// settingCLILanguage is the Host-wide (not per-model) settings key holding the
// default locale used by the CLI client. The Host stores the canonical spelling
// of one of the 12 WebUI locale codes.
const (
	settingCLILanguage = "cli.language"
	defaultCLILanguage = "en"
)

var cliLanguageCodes = map[string]string{
	"zh-cn": "zh-CN",
	"zh-tw": "zh-TW",
	"en":    "en",
	"ja":    "ja",
	"ko":    "ko",
	"es":    "es",
	"fr":    "fr",
	"de":    "de",
	"it":    "it",
	"pt-br": "pt-BR",
	"ru":    "ru",
	"vi":    "vi",
}

const cliLanguageList = "zh-CN, zh-TW, en, ja, ko, es, fr, de, it, pt-BR, ru, vi"

// normalizeCLILanguage canonicalizes a locale code case-insensitively. Only the
// 12 supported codes are accepted; anything else (including an empty string) is
// invalid.
func normalizeCLILanguage(raw string) (string, bool) {
	code, ok := cliLanguageCodes[strings.ToLower(strings.TrimSpace(raw))]
	return code, ok
}

// storedCLILanguage returns the canonical stored value or the default when the
// setting is missing or unreadable as a supported code.
func storedCLILanguage(raw string) string {
	if code, ok := normalizeCLILanguage(raw); ok {
		return code
	}
	return defaultCLILanguage
}

// canonicalCLILanguageInput validates a PUT cli_language value. An explicitly
// blank value resets the global setting to the default locale; every other
// value must be one of the 12 supported codes (case-insensitive).
func canonicalCLILanguageInput(raw string) (string, bool) {
	if strings.TrimSpace(raw) == "" {
		return defaultCLILanguage, true
	}
	return normalizeCLILanguage(raw)
}
