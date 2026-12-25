package starter

import (
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/clientcli"
	"github.com/qeggs-dev/mote/internal/failure"
)

func TestStarterLanguageResolution(t *testing.T) {
	cases := []struct {
		name    string
		lang    string
		env     []string
		want    string
		wantErr bool
	}{
		{name: "default defers to host setting", lang: "", env: nil, want: ""},
		{name: "explicit normalizes", lang: "zh_cn", want: "zh-CN"},
		{name: "explicit region variant", lang: "ja-JP", want: "ja"},
		{name: "explicit alias pt", lang: "pt", want: "pt-BR"},
		{name: "env fallback", env: []string{"MOTE_CLI_LANG=fr"}, want: "fr"},
		{name: "env normalizes", env: []string{"MOTE_CLI_LANG=zh_TW"}, want: "zh-TW"},
		{name: "explicit beats env", lang: "de", env: []string{"MOTE_CLI_LANG=fr"}, want: "de"},
		{name: "explicit beats invalid env", lang: "de", env: []string{"MOTE_CLI_LANG=bogus"}, want: "de"},
		{name: "invalid explicit", lang: "klingon", wantErr: true},
		{name: "invalid env", env: []string{"MOTE_CLI_LANG=klingon"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := Options{Executable: "mote-test", Lang: tc.lang, Env: tc.env}
			if o.Env == nil {
				o.Env = []string{}
			}
			err := o.withDefaults()
			if tc.wantErr {
				if err == nil || failure.CodeOf(err) != failure.Usage {
					t.Fatalf("withDefaults() error = %v, want Usage error", err)
				}
				if !strings.Contains(err.Error(), "supported locales") && !strings.Contains(err.Error(), "supported") && !strings.Contains(err.Error(), "ja") {
					t.Fatalf("language error should list locales: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("withDefaults(): %v", err)
			}
			if o.Lang != tc.want {
				t.Fatalf("Options.Lang = %q, want %q", o.Lang, tc.want)
			}
		})
	}
}

func TestClientEnvironmentCarriesCLILanguage(t *testing.T) {
	base := []string{"KEEP=1", "MOTE_CLI_LANG=stale", "MOTE_CLI_MODE=stale", "MOTE_HOST_TOKEN=stale", "MOTE_HOST_URL=http://old"}
	env := clientEnvironmentWithLang(base, "http://127.0.0.1:43210", "tok", "tui", "ja")
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "MOTE_CLI_LANG=ja") {
		t.Errorf("language did not reach CLI child env: %v", env)
	}
	if strings.Contains(joined, "stale") || !strings.Contains(joined, "KEEP=1") {
		t.Errorf("sanitization failed with language: %v", env)
	}
	// No explicit language: do not set MOTE_CLI_LANG, so the CLI child can use
	// the Host's saved cli.language setting.
	none := strings.Join(clientEnvironmentWithLang(base, "http://127.0.0.1:43210", "tok", "ansi", ""), "\n")
	if strings.Contains(none, "MOTE_CLI_LANG=") {
		t.Errorf("empty Lang must not set MOTE_CLI_LANG: %v", none)
	}
	if !strings.Contains(none, "MOTE_CLI_MODE=ansi") || !strings.Contains(none, "MOTE_CLI_VIM=0") {
		t.Errorf("mode env lost when language absent: %v", none)
	}
	if legacy := strings.Join(clientEnvironmentMode(base, "http://127.0.0.1:43210", "tok", "tui"), "\n"); strings.Contains(legacy, "MOTE_CLI_LANG=") {
		t.Errorf("legacy helper unexpectedly set MOTE_CLI_LANG: %v", legacy)
	}
	if clientcli.LanguageEnvVar != "MOTE_CLI_LANG" {
		t.Fatalf("LanguageEnvVar = %q", clientcli.LanguageEnvVar)
	}
}
