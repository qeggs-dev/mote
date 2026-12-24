package files

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rawToolCall(t *testing.T, tk *Toolkit, name, raw string) (string, error) {
	t.Helper()
	for _, tl := range append(tk.Tools(), tk.ElevatedTools()...) {
		if tl.Definition().Name == name {
			return tl.Execute(context.Background(), json.RawMessage(raw))
		}
	}
	t.Fatalf("unknown tool %q", name)
	return "", nil
}

func TestEveryToolRequiresValidDescription(t *testing.T) {
	tk, root := newToolkit(t)
	file := filepath.Join(root, "doc.txt")
	if err := os.WriteFile(file, []byte("hello world"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := []struct{ tool, args string }{
		{"list_dir", `{"path":"."}`},
		{"read_file", `{"path":"doc.txt"}`},
		{"write_file", `{"path":"new.txt","content":"new"}`},
		{"edit_file", `{"path":"doc.txt","old_text":"hello","new_text":"bye"}`},
		{"list_dir_elevated", `{"path":"."}`},
		{"read_file_elevated", `{"path":"doc.txt"}`},
		{"write_file_elevated", `{"path":"new.txt","content":"new"}`},
		{"edit_file_elevated", `{"path":"doc.txt","old_text":"hello","new_text":"bye"}`},
	}
	for _, tc := range missing {
		_, err := rawToolCall(t, tk, tc.tool, tc.args)
		if err == nil || !strings.Contains(err.Error(), "description is required") {
			t.Errorf("%s without description: err = %v, want description is required", tc.tool, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("write_file without description created a file: %v", err)
	}
	if got := readRaw(t, file); got != "hello world" {
		t.Fatalf("edit_file without description changed the file: %q", got)
	}

	badDescriptions := []string{
		"   ",
		"line one\nline two",
		"tab\there",
		strings.Repeat("a", 501),
		strings.Repeat("测", 501),
	}
	for _, desc := range badDescriptions {
		raw, _ := json.Marshal(map[string]any{"description": desc, "path": "."})
		if _, err := rawToolCall(t, tk, "list_dir", string(raw)); err == nil {
			t.Errorf("description %q was accepted", desc)
		}
	}
	if _, err := rawToolCall(t, tk, "list_dir", `{"description":7,"path":"."}`); err == nil || !strings.Contains(err.Error(), "must be a string") {
		t.Errorf("numeric description err = %v, want must be a string", err)
	}

	valid := []struct{ tool, args string }{
		{"list_dir", `{"description":"List workspace root","path":"."}`},
		{"read_file", `{"description":"Read doc.txt for the task","path":"doc.txt"}`},
		{"write_file", `{"description":"Write output.txt with results","path":"out.txt","content":"ok"}`},
		{"edit_file", `{"description":"Replace greeting","path":"out.txt","old_text":"ok","new_text":"done"}`},
		{"list_dir", `{"description":"` + "§" + `","path":"."}`},
	}
	valid[4].args = strings.Replace(valid[4].args, "§", strings.Repeat("测", 500), 1)
	for _, tc := range valid {
		if _, err := rawToolCall(t, tk, tc.tool, tc.args); err != nil {
			t.Errorf("%s rejected valid description: %v", tc.tool, err)
		}
	}
	if got := readRaw(t, filepath.Join(root, "out.txt")); got != "done" {
		t.Fatalf("out.txt = %q, want done after edit", got)
	}
}

func TestElevatedFileToolDefinitions(t *testing.T) {
	tk := New(t.TempDir())
	ordinary := map[string]string{}
	for _, tl := range tk.Tools() {
		ordinary[tl.Definition().Name] = string(tl.Definition().Parameters)
	}
	elevated := tk.ElevatedTools()
	if len(elevated) != 4 {
		t.Fatalf("ElevatedTools() returned %d tools, want 4", len(elevated))
	}
	wantNames := map[string]string{
		"list_dir_elevated": "list_dir", "read_file_elevated": "read_file",
		"write_file_elevated": "write_file", "edit_file_elevated": "edit_file",
	}
	for _, tl := range elevated {
		def := tl.Definition()
		base, ok := wantNames[def.Name]
		if !ok {
			t.Fatalf("unexpected elevated tool name %q", def.Name)
		}
		if strings.TrimSpace(def.Description) == "" || strings.ContainsAny(def.Description, "中文测试") || !strings.Contains(def.Description, "unsandboxed") || !strings.Contains(def.Description, "approval") {
			t.Errorf("%s description must be non-empty English explaining unsandboxed approval: %q", def.Name, def.Description)
		}
		var schema struct {
			Properties map[string]map[string]any `json:"properties"`
			Required   []string                  `json:"required"`
			Additional *bool                     `json:"additionalProperties"`
		}
		if err := json.Unmarshal(def.Parameters, &schema); err != nil {
			t.Fatalf("%s: invalid schema: %v", def.Name, err)
		}
		if schema.Additional == nil || *schema.Additional {
			t.Errorf("%s: additionalProperties must be false", def.Name)
		}
		hasDescription := false
		for _, r := range schema.Required {
			if r == "description" {
				hasDescription = true
			}
		}
		if !hasDescription {
			t.Errorf("%s: description is not required", def.Name)
		}
		// Same argument surface as the matching ordinary tool.
		if got, want := string(def.Parameters), ordinary[base]; got != want {
			t.Errorf("%s schema differs from %s; args must be identical", def.Name, base)
		}
	}
}
