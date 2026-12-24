package clientcli

import "strings"

// slashCommand is one entry in the interactive "/" completion menu.
type slashCommand struct {
	name    string
	summary string
}

// slashCommands mirrors /help and is used only for completion and hints. The
// actual execution still goes through repl.command, so the two never diverge
// in behaviour.
var slashCommands = []slashCommand{
	{name: "/status", summary: "show Host status"},
	{name: "/version", summary: "show Host and protocol versions"},
	{name: "/config", summary: "show LLM configuration; /config set URL MODEL [KEY]"},
	{name: "/sessions", summary: "list sessions"},
	{name: "/new", summary: "create and select a session (/new [title])"},
	{name: "/use", summary: "select an existing session (/use SESSION-ID)"},
	{name: "/history", summary: "show the selected session's messages"},
	{name: "/export", summary: "write the selected session log JSON (/export [file])"},
	{name: "/help", summary: "show help and the keymap"},
	{name: "/quit", summary: "exit this Client (/exit is an alias)"},
	{name: "/exit", summary: "exit this Client"},
}

// slashMatches returns the commands whose name starts with text. Suggestions
// apply only while the user is still typing the command name (no whitespace
// yet, so "/config set ..." and ordinary multi-word prompts do not match).
func slashMatches(text string) []slashCommand {
	if len(text) == 0 || text[0] != '/' {
		return nil
	}
	if strings.ContainsAny(text, " \t\n") {
		return nil
	}
	var out []slashCommand
	for _, c := range slashCommands {
		if strings.HasPrefix(c.name, text) {
			out = append(out, c)
		}
	}
	return out
}
