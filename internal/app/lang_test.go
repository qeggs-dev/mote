package app

import (
	"context"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/clientcli"
	"github.com/qeggs-dev/mote/internal/failure"
)

func TestClientCLILanguageFlagEnvPrecedence(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		env     string
		want    string
		wantErr bool
	}{
		{name: "default leaves language to host setting", args: nil, env: "", want: ""},
		{name: "lang flag", args: []string{"--lang", "zh-CN"}, want: "zh-CN"},
		{name: "lang flag normalizes", args: []string{"--lang=zh_cn"}, want: "zh-CN"},
		{name: "language alias", args: []string{"--language", "ja"}, want: "ja"},
		{name: "language alias region variant", args: []string{"--language=fr-CA"}, want: "fr"},
		{name: "env only", env: "JA", want: "ja"},
		{name: "env alias pt", env: "pt", want: "pt-BR"},
		{name: "flag beats env", args: []string{"--lang", "es"}, env: "fr", want: "es"},
		{name: "flag beats invalid env", args: []string{"--lang", "es"}, env: "bogus", want: "es"},
		{name: "invalid flag", args: []string{"--lang", "klingon"}, wantErr: true},
		{name: "empty flag", args: []string{"--lang="}, wantErr: true},
		{name: "invalid env", env: "klingon", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MOTE_CLI_MODE", "")
			t.Setenv("MOTE_CLI_VIM", "")
			t.Setenv(clientcli.LanguageEnvVar, tc.env)
			old := runClientCLI
			called := false
			var got clientcli.Options
			runClientCLI = func(ctx context.Context, opts clientcli.Options) error {
				called = true
				got = opts
				return nil
			}
			defer func() { runClientCLI = old }()
			args := append([]string{"--role", "client-cli"}, tc.args...)
			_, _, err := runApp(t, args...)
			if tc.wantErr {
				if err == nil || failure.CodeOf(err) != failure.Usage {
					t.Fatalf("want Usage error, got %v", err)
				}
				if !strings.Contains(err.Error(), "supported locales") || !strings.Contains(err.Error(), "zh-CN") {
					t.Fatalf("invalid language error must list locales: %v", err)
				}
				if called {
					t.Fatal("invalid language still ran the CLI client")
				}
				return
			}
			if err != nil {
				t.Fatalf("runApp: %v", err)
			}
			if !called {
				t.Fatal("client-cli Run was not invoked")
			}
			if got.Lang != tc.want {
				t.Fatalf("clientcli.Options.Lang = %q, want %q", got.Lang, tc.want)
			}
		})
	}
}

func TestLangFlagValidatedForEveryRole(t *testing.T) {
	t.Setenv(clientcli.LanguageEnvVar, "")
	_, _, err := runApp(t, "--role", "host", "--lang", "klingon")
	if failure.CodeOf(err) != failure.Usage || !strings.Contains(err.Error(), "supported locales") {
		t.Fatalf("host role with invalid --lang: %s (%v)", failure.CodeOf(err), err)
	}
}

func TestHelpTextMentionsLanguageAndFollowsLang(t *testing.T) {
	t.Setenv(clientcli.LanguageEnvVar, "")
	out, _, err := runApp(t, "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--lang CODE", "--language", "Supported:", "zh-CN", "pt-BR", "MOTE_CLI_LANG"} {
		if !strings.Contains(out, want) {
			t.Errorf("--help missing %q: %s", want, out)
		}
	}
	// --lang before --help selects the localization of the usage text.
	out, _, err = runApp(t, "--lang", "ja", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "使い方") || !strings.Contains(out, "--lang") {
		t.Errorf("ja --help was not localized: %s", out[:min(len(out), 500)])
	}
	out, _, err = runApp(t, "--language", "zh-CN", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "CLI 界面语言") {
		t.Errorf("zh-CN --help was not localized: %s", out[:min(len(out), 500)])
	}
	// Environment selects the help language when no flag is present.
	t.Setenv(clientcli.LanguageEnvVar, "es")
	out, _, err = runApp(t, "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Uso:") {
		t.Errorf("env-selected Spanish --help was not localized: %s", out[:min(len(out), 500)])
	}
}
