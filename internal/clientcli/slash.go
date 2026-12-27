package clientcli

import "strings"

// slashCommand is one entry in the interactive "/" completion menu.
type slashCommand struct {
	name    string
	summary string
}

// slashCommandNames lists the commands in completion order. The summary for
// each name comes from the selected CLI language catalog (see slashCommandsFor).
var slashCommandNames = []string{
	"/status", "/version", "/config", "/sessions", "/chos", "/new", "/use",
	"/history", "/export", "/help", "/web", "/openlink", "/quit", "/exit",
}

// slashSummaryKey maps a slash command name to its locale message key.
var slashSummaryKey = map[string]string{
	"/status":   "slash.status",
	"/version":  "slash.version",
	"/config":   "slash.config",
	"/sessions": "slash.sessions",
	"/chos":     "slash.chos",
	"/openlink": "slash.openlink",
	"/new":      "slash.new",
	"/use":      "slash.use",
	"/history":  "slash.history",
	"/export":   "slash.export",
	"/web":      "slash.web",
	"/help":     "slash.help",
	"/quit":     "slash.quit",
	"/exit":     "slash.exit",
}

// slashCommandsFor returns the completion menu with summaries localized to
// lang. Command names themselves are never translated.
func slashCommandsFor(lang string) []slashCommand {
	out := make([]slashCommand, 0, len(slashCommandNames))
	for _, name := range slashCommandNames {
		out = append(out, slashCommand{name: name, summary: translate(lang, slashSummaryKey[name])})
	}
	return out
}

// slashCommands is the English completion menu, kept for tests and default
// callers. slashMatchesFor is the language-aware form.
var slashCommands = slashCommandsFor(DefaultLanguage)

// slashMatches returns the English commands whose name starts with text.
func slashMatches(text string) []slashCommand {
	return slashMatchesFor(DefaultLanguage, text)
}

// slashMatchesFor returns the commands whose name starts with text, with
// summaries in lang. Suggestions apply only while the user is still typing the
// command name (no whitespace yet, so "/config set ..." and ordinary
// multi-word prompts do not match).
func slashMatchesFor(lang, text string) []slashCommand {
	if len(text) == 0 || text[0] != '/' {
		return nil
	}
	if strings.ContainsAny(text, " 	\n") {
		return nil
	}
	var out []slashCommand
	for _, c := range slashCommandsFor(lang) {
		if strings.HasPrefix(c.name, text) {
			out = append(out, c)
		}
	}
	return out
}
