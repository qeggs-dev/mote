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
		commands = []string{
			"dir /s /b",
			"echo hello",
			"echo hello > out.txt",
			"cd sub && type ..\\inside.txt",
			"cmd /c echo workspace-local",
			"echo hi 2>&1",
			"echo hello > nul",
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
			"type C:\\Windows\\win.ini",
			"type \\\\server\\share\\file.txt",
			"type C:foo.txt",
			"type ..\\..\\outside.txt",
			"cd .. && dir",
			"cd",
			"echo %USERPROFILE%",
			"type ~\\x.txt",
			"echo --output=C:\\Windows\\x",
			"cmd /c type C:\\Windows\\win.ini",
			"dir \\Windows",
			"type /tmp/other",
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
		if f := analyzeCommand(root, root, "cd a && cd b && type c.txt", runtime.GOOS); len(f) != 0 {
			t.Errorf("nested workspace cd = %v, want none", f)
		}
		if f := analyzeCommand(root, root, "cd a && cd .. && type C:\\outside", runtime.GOOS); len(f) == 0 {
			t.Error("absolute path after workspace cd was not flagged")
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
		cmd = "type link\\secret.txt"
	}
	findings := analyzeCommand(root, root, cmd, runtime.GOOS)
	if len(findings) == 0 || !strings.Contains(strings.Join(findings, "; "), "outside the workspace") {
		t.Fatalf("symlink escape findings = %v, want outside reference", findings)
	}
}

func TestLexCommandKeepsQuotedWordsAndOperators(t *testing.T) {
	if runtime.GOOS == "windows" {
		toks := lexCommand("type \"C:\\\\Program Files\\\\x.txt\" && echo ok", true)
		var texts []string
		for _, tok := range toks {
			if !tok.op {
				texts = append(texts, tok.text)
			}
		}
		if len(texts) != 4 || texts[1] != "C:\\\\Program Files\\\\x.txt" || texts[0] != "type" || texts[2] != "echo" || texts[3] != "ok" {
			t.Fatalf("windows tokens = %#v", texts)
		}
		return
	}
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
}
