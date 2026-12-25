package shell

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAnalyzeCommandAllowsNormalWorkspaceCommands(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "inside.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var commands []string
	if runtime.GOOS == "windows" {
		// Windows runs commands in Windows PowerShell 5.1, not cmd.exe.
		commands = []string{
			"Get-ChildItem -Recurse -File",
			"Write-Output 'hello'",
			"Write-Output 'hello' > out.txt",
			"Set-Location sub; Get-Content -LiteralPath '..\\inside.txt'",
			"cmd /c echo workspace-local",
			"Write-Output hi 2>&1",
			"Write-Output 'hello' > nul",
			"Write-Output 'a;b|c&d''e'",
			"1..5 | ForEach-Object { Write-Output 'loop' }",
			"Get-ChildItem | Select-Object -First 3",
			"Write-Output \"literal `$HOME\"",
			"Write-Output '$env:USERPROFILE'",
			"# comment mentioning C:\\Windows\\win.ini\nWrite-Output ok",
		}
	} else {
		commands = []string{
			"ls -la",
			"echo hello",
			"go test ./...",
			"echo hello > out.txt",
			"cd sub && cat ../inside.txt",
			"cat ./inside.txt",
			"echo hi 2>&1",
			"echo hello > /dev/null 2>&1",
			"echo $(printf hi) > ./out.txt",
			"gcc -I./include -o ./a.out main.c",
		}
	}
	commands = append(commands, "curl https://example.com/a/b", "echo x > sub/out.txt")
	for _, cmd := range commands {
		if findings := analyzeCommand(root, root, cmd, runtime.GOOS); len(findings) != 0 {
			t.Errorf("analyzeCommand(%q) = %v, want no findings", cmd, findings)
		}
	}
}

func TestAnalyzeCommandFlagsExternalReferences(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "inside.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var commands []string
	if runtime.GOOS == "windows" {
		commands = []string{
			"Get-Content -LiteralPath C:\\Windows\\win.ini",
			"Get-Content -LiteralPath \\\\server\\share\\file.txt",
			"Get-Content -LiteralPath C:foo.txt",
			"Get-Content -LiteralPath ..\\..\\outside.txt",
			"Set-Location ..; Get-ChildItem",
			"Set-Location",
			"Set-Location -Path C:\\Windows",
			"Set-Location ~",
			"Write-Output $env:USERPROFILE",
			"Write-Output ${env:USERPROFILE}",
			"Write-Output $HOME",
			"Write-Output \"$HOME\\x\"",
			"Write-Output \"prefix-$env:USERPROFILE\"",
			"Get-Content -LiteralPath ~\\x.txt",
			"Write-Output --output=C:\\Windows\\x",
			"cmd /c type C:\\Windows\\win.ini",
			"Get-ChildItem \\Windows",
			"Get-Content /tmp/other",
			"& 'C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe' -NoProfile",
			"if (Test-Path .) { Set-Location C:\\Windows }",
			"Write-Output \"$(Get-Content C:\\Windows\\win.ini)\"",
		}
	} else {
		commands = []string{
			"cat /etc/hosts",
			"cat ../../outside.txt",
			"cd .. && ls",
			"cd",
			"echo $HOME",
			"cat ~/x.txt",
			"echo x > /tmp/out.txt",
			"gcc -I/usr/include main.c",
			"cat /dev/zero",
		}
	}
	// Prefix-sibling trick and a quoted path with a space.
	commands = append(commands,
		"cat \""+filepath.Join(parent, "root-evil", "x.txt")+"\"",
		"cat \""+filepath.Join(parent, "outside file.txt")+"\"",
	)
	for _, cmd := range commands {
		if findings := analyzeCommand(root, root, cmd, runtime.GOOS); len(findings) == 0 {
			t.Errorf("analyzeCommand(%q) = no findings, want an outside reference", cmd)
		}
	}
}

func TestAnalyzeCommandTracksCDInsideWorkspace(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"a", filepath.Join("a", "b")} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "a", "b", "c.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if f := analyzeCommand(root, root, "Set-Location a; Set-Location -Path b; Get-Content -LiteralPath c.txt", runtime.GOOS); len(f) != 0 {
			t.Errorf("nested workspace Set-Location = %v, want none", f)
		}
		if f := analyzeCommand(root, root, "Set-Location a; Get-Content -LiteralPath ..\\a\\b\\c.txt", runtime.GOOS); len(f) != 0 {
			t.Errorf("relative Set-Location inside workspace = %v", f)
		}
		if f := analyzeCommand(root, root, "Set-Location a; cd ..; Get-Content C:\\outside", runtime.GOOS); len(f) == 0 {
			t.Error("absolute path after workspace cd was not flagged")
		}
		if f := analyzeCommand(root, root, "if (Test-Path a) { Set-Location a; Set-Location b; Get-Content c.txt }", runtime.GOOS); len(f) != 0 {
			t.Errorf("PowerShell block Set-Location = %v, want none", f)
		}
	} else {
		if f := analyzeCommand(root, root, "cd a && cd b && cat c.txt", runtime.GOOS); len(f) != 0 {
			t.Errorf("nested workspace cd = %v, want none", f)
		}
		if f := analyzeCommand(root, root, "cd a && cat ../a/b/c.txt", runtime.GOOS); len(f) != 0 {
			t.Errorf("relative cd inside workspace = %v", f)
		}
		if f := analyzeCommand(root, root, "cd a && cat ../../../etc/hosts", runtime.GOOS); len(f) == 0 {
			t.Error("traversal after cd was not flagged")
		}
	}
}

func TestAnalyzeCommandFlagsSymlinkEscape(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	cmd := "cat link/secret.txt"
	if runtime.GOOS == "windows" {
		cmd = "Get-Content -LiteralPath 'link\\secret.txt'"
	}
	findings := analyzeCommand(root, root, cmd, runtime.GOOS)
	if len(findings) == 0 || !strings.Contains(strings.Join(findings, "; "), "outside the workspace") {
		t.Fatalf("symlink escape findings = %v, want outside reference", findings)
	}
}

func TestLexCommandKeepsQuotedWordsAndOperators(t *testing.T) {
	toks := lexCommand("cat \"/tmp/a b\" && echo x", false)
	var texts []string
	for _, tok := range toks {
		if !tok.op {
			texts = append(texts, tok.text)
		}
	}
	if len(texts) != 4 || texts[1] != "/tmp/a b" || texts[0] != "cat" || texts[2] != "echo" || texts[3] != "x" {
		t.Fatalf("posix tokens = %#v", texts)
	}

	// PowerShell: backslash is a path separator, not an escape; quotes are
	// stripped, operators outside quotes split words.
	toks = lexCommand("Get-Content \"C:\\Program Files\\x.txt\" && echo ok", true)
	texts = nil
	for _, tok := range toks {
		if !tok.op {
			texts = append(texts, tok.text)
		}
	}
	want := []string{"Get-Content", "C:\\Program Files\\x.txt", "echo", "ok"}
	if len(texts) != len(want) {
		t.Fatalf("powershell tokens = %#v, want %#v", texts, want)
	}
	for i := range want {
		if texts[i] != want[i] {
			t.Fatalf("powershell token %d = %q, want %q (all %#v)", i, texts[i], want[i], texts)
		}
	}

	// PowerShell: '' inside single quotes is a literal quote, backtick escapes
	// the next character (including a double quote), and quoted ; | & do not
	// split words.
	toks = lexCommand("Write-Output 'a;b|c&d''e' \"x `\"q`\" ;y\" ; echo done", true)
	texts = nil
	for _, tok := range toks {
		if !tok.op {
			texts = append(texts, tok.text)
		}
	}
	want = []string{"Write-Output", "a;b|c&d'e", "x \"q\" ;y", "echo", "done"}
	if len(texts) != len(want) {
		t.Fatalf("powershell quoted tokens = %#v, want %#v", texts, want)
	}
	for i := range want {
		if texts[i] != want[i] {
			t.Fatalf("powershell quoted token %d = %q, want %q", i, texts[i], want[i])
		}
	}

	// PowerShell: a backtick-escaped dollar or single-quoted dollar is literal;
	// double-quoted and unquoted dollars are expandable.
	toks = lexCommand("Write-Output '$env:HOME' \"$env:HOME\" \"`$HOME\" $x", true)
	texts = nil
	var expandables []string
	for _, tok := range toks {
		if !tok.op {
			texts = append(texts, tok.text)
			expandables = append(expandables, tok.expandable)
		}
	}
	if len(texts) != 5 || texts[1] != "$env:HOME" || expandables[1] != "" {
		t.Fatalf("literal single-quoted token = %#v expandable %#v", texts, expandables)
	}
	if texts[2] != "$env:HOME" || expandables[2] != "$env:HOME" {
		t.Fatalf("double-quoted token = %#v expandable %#v", texts, expandables)
	}
	if texts[3] != "$HOME" || hasEnvRef(texts[3], expandables[3], true) {
		t.Fatalf("backtick-escaped token = %#v expandable %#v", texts, expandables)
	}
	if texts[4] != "$x" || expandables[4] != "$x" {
		t.Fatalf("unquoted variable token = %#v expandable %#v", texts, expandables)
	}
}

func TestPowerShellEnvRefDetection(t *testing.T) {
	cases := []struct {
		refs string
		want bool
	}{
		{"$env:USERPROFILE", true},
		{"$Env:Path", true},
		{"${env:PATH}", true},
		{"$HOME", true},
		{"${HOME}", true},
		{"$global:HOME", true},
		{"$USERPROFILE", true},
		{"$PSHOME", true},
		{"$env:ProgramFiles(x86)", true},
		{"$PWD", false},
		{"$_", false},
		{"$i", false},
		{"$null", false},
		{"$true", false},
		{"plain", false},
	}
	for _, tc := range cases {
		if got := hasPowerShellEnvRef(tc.refs); got != tc.want {
			t.Errorf("hasPowerShellEnvRef(%q) = %v, want %v", tc.refs, got, tc.want)
		}
	}
	// Quoted or escaped dollars never reach expandable, so they are not
	// findings even though the decoded word contains the dollar text.
	for _, refs := range []string{"", "literal", "$x", "$null"} {
		if hasEnvRef("$env:USERPROFILE", refs, true) {
			t.Errorf("hasEnvRef with expandable %q flagged a literal word", refs)
		}
	}
	if !hasEnvRef("Write-Output $env:USERPROFILE", "Write-Output $env:USERPROFILE", true) {
		t.Error("expanded $env: reference was not flagged")
	}
	// POSIX behavior is unchanged: any dollar variable reference is a finding.
	if !hasEnvRef("echo $HOME", "echo $HOME", false) {
		t.Error("POSIX $HOME reference was not flagged")
	}
	if hasEnvRef("dollar only: $", "dollar only: $", false) {
		t.Error("bare dollar on POSIX should not be flagged")
	}
}
