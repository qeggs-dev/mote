package search

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/approval"
	"github.com/qeggs-dev/mote/internal/workspace"
)

func newSearchToolkit(t *testing.T) (*Toolkit, string) {
	t.Helper()
	root := t.TempDir()
	return New(root), root
}

func callSearch(t *testing.T, tk *Toolkit, name string, args map[string]any) (string, error) {
	t.Helper()
	return callSearchCtx(context.Background(), tk, name, args)
}

func callSearchCtx(ctx context.Context, tk *Toolkit, name string, args map[string]any) (string, error) {
	if args == nil {
		args = map[string]any{}
	}
	if _, ok := args["description"]; !ok {
		copy := make(map[string]any, len(args)+1)
		for k, v := range args {
			copy[k] = v
		}
		copy["description"] = "test search"
		args = copy
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	for _, tl := range append(tk.Tools(), tk.ElevatedTools()...) {
		if tl.Definition().Name == name {
			return tl.Execute(ctx, raw)
		}
	}
	return "", errors.New("unknown tool " + name)
}

func mustSearch(t *testing.T, tk *Toolkit, name string, args map[string]any) string {
	t.Helper()
	out, err := callSearch(t, tk, name, args)
	if err != nil {
		t.Fatalf("%s(%v): %v", name, args, err)
	}
	return out
}

func rawSearch(t *testing.T, tk *Toolkit, name, raw string) (string, error) {
	t.Helper()
	for _, tl := range append(tk.Tools(), tk.ElevatedTools()...) {
		if tl.Definition().Name == name {
			return tl.Execute(context.Background(), json.RawMessage(raw))
		}
	}
	t.Fatalf("unknown tool %q", name)
	return "", nil
}

func putFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

type searchApprover struct {
	mu   sync.Mutex
	reqs []approval.Request
	deny bool
}

func (a *searchApprover) Ask(ctx context.Context, req approval.Request) error {
	a.mu.Lock()
	a.reqs = append(a.reqs, req)
	deny := a.deny
	a.mu.Unlock()
	if deny {
		return &approval.DeniedError{Request: req}
	}
	return nil
}

func (a *searchApprover) requests() []approval.Request {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]approval.Request(nil), a.reqs...)
}

func TestSearchToolDefinitions(t *testing.T) {
	tk := New(t.TempDir())
	tools := tk.Tools()
	if len(tools) != 2 {
		t.Fatalf("Tools() returned %d tools, want 2", len(tools))
	}
	wants := map[string]struct {
		required []string
		props    []string
	}{
		"glob": {required: []string{"description", "pattern"}, props: []string{"description", "pattern", "path", "limit"}},
		"grep": {required: []string{"description", "pattern"}, props: []string{"description", "pattern", "path", "include", "limit", "case_sensitive"}},
	}
	for _, tl := range tools {
		def := tl.Definition()
		w, ok := wants[def.Name]
		if !ok {
			t.Fatalf("unexpected tool name %q", def.Name)
		}
		if def.Description == "" {
			t.Fatalf("%s: empty description", def.Name)
		}
		var schema struct {
			Type       string                    `json:"type"`
			Properties map[string]map[string]any `json:"properties"`
			Required   []string                  `json:"required"`
			Additional *bool                     `json:"additionalProperties"`
		}
		if err := json.Unmarshal(def.Parameters, &schema); err != nil {
			t.Fatalf("%s: invalid parameters JSON: %v", def.Name, err)
		}
		if schema.Type != "object" || schema.Additional == nil || *schema.Additional {
			t.Fatalf("%s: schema type/additionalProperties wrong", def.Name)
		}
		for _, p := range w.props {
			prop, ok := schema.Properties[p]
			if !ok {
				t.Errorf("%s: schema missing property %q", def.Name, p)
				continue
			}
			if desc, _ := prop["description"].(string); strings.TrimSpace(desc) == "" {
				t.Errorf("%s: property %q has no description", def.Name, p)
			}
		}
		if strings.Join(schema.Required, ",") != strings.Join(w.required, ",") {
			t.Errorf("%s: required = %v, want %v", def.Name, schema.Required, w.required)
		}
		delete(wants, def.Name)
	}
	if len(wants) != 0 {
		t.Fatalf("missing tools: %v", wants)
	}
}

func TestSearchToolsRequireDescription(t *testing.T) {
	tk, _ := newSearchToolkit(t)
	for _, name := range []string{"glob", "grep", "glob_elevated", "grep_elevated"} {
		if _, err := rawSearch(t, tk, name, `{"pattern":"*"}`); err == nil || !strings.Contains(err.Error(), "description is required") {
			t.Errorf("%s without description: err = %v, want description is required", name, err)
		}
		if _, err := rawSearch(t, tk, name, `{"description":"line\nbreak","pattern":"*"}`); err == nil || !strings.Contains(err.Error(), "control") {
			t.Errorf("%s bad description: err = %v, want control character error", name, err)
		}
	}
}

func TestSearchElevatedToolDefinitions(t *testing.T) {
	tk := New(t.TempDir())
	ordinary := map[string]string{}
	for _, tl := range tk.Tools() {
		ordinary[tl.Definition().Name] = tl.Definition().Description
	}
	if len(tk.ElevatedTools()) != 2 {
		t.Fatalf("ElevatedTools() returned %d tools, want 2", len(tk.ElevatedTools()))
	}
	wantBase := map[string]string{"glob_elevated": "glob", "grep_elevated": "grep"}
	for _, tl := range tk.ElevatedTools() {
		def := tl.Definition()
		base, ok := wantBase[def.Name]
		if !ok {
			t.Fatalf("unexpected elevated search tool %q", def.Name)
		}
		if !strings.Contains(def.Description, "unsandboxed") || !strings.Contains(def.Description, "approval") || strings.ContainsAny(def.Description, "中文测试") {
			t.Errorf("%s description must explain unsandboxed approval in English: %q", def.Name, def.Description)
		}
		var elev, norm struct {
			Properties map[string]map[string]any `json:"properties"`
			Required   []string                  `json:"required"`
			Additional *bool                     `json:"additionalProperties"`
		}
		if err := json.Unmarshal(def.Parameters, &elev); err != nil {
			t.Fatalf("%s: invalid schema: %v", def.Name, err)
		}
		for _, ntl := range tk.Tools() {
			if ntl.Definition().Name == base {
				_ = json.Unmarshal(ntl.Definition().Parameters, &norm)
			}
		}
		if elev.Additional == nil || *elev.Additional {
			t.Errorf("%s: additionalProperties must be false", def.Name)
		}
		if strings.Join(elev.Required, ",") != strings.Join(norm.Required, ",") || len(elev.Properties) != len(norm.Properties) {
			t.Errorf("%s args differ from %s: required %v/%v props %d/%d", def.Name, base, elev.Required, norm.Required, len(elev.Properties), len(norm.Properties))
		}
		for key := range norm.Properties {
			if _, ok := elev.Properties[key]; !ok {
				t.Errorf("%s missing property %q", def.Name, key)
			}
		}
	}
}

func TestGlobPatternsSortingAndPath(t *testing.T) {
	tk, root := newSearchToolkit(t)
	for rel, content := range map[string]string{
		"main.go":               "package main",
		"README.md":             "readme",
		"internal/a.go":         "a",
		"internal/b.go":         "b",
		"internal/deep/c.go":    "c",
		"pkg/x.go":              "x",
		"pkg/data.json":         `{"ok":true}`,
		".git/config":           "secret git",
		"node_modules/mod/i.js": "module",
		"testdata/notgo.txt":    "text",
	} {
		putFile(t, filepath.Join(root, filepath.FromSlash(rel)), content)
	}

	out := mustSearch(t, tk, "glob", map[string]any{"pattern": "**/*.go"})
	wantList := "internal/a.go\ninternal/b.go\ninternal/deep/c.go\nmain.go\npkg/x.go\n"
	if !strings.Contains(out, "5 match(es) for pattern \"**/*.go\" under \".\".") || !strings.HasSuffix(out, wantList) {
		t.Fatalf("glob **/*.go = %q", out)
	}
	for _, bad := range []string{".git/", "node_modules/", "README.md", "data.json"} {
		if strings.Contains(out, bad) {
			t.Errorf("glob **/*.go included %q: %q", bad, out)
		}
	}
	// A pattern without a slash matches the basename at any depth.
	out = mustSearch(t, tk, "glob", map[string]any{"pattern": "*.go"})
	if !strings.HasSuffix(out, wantList) {
		t.Fatalf("glob *.go = %q", out)
	}
	// A slash anchors the pattern to the search start.
	out = mustSearch(t, tk, "glob", map[string]any{"pattern": "internal/*.go"})
	if !strings.Contains(out, "2 match(es)") || strings.Contains(out, "deep/c.go") || !strings.Contains(out, "internal/a.go") {
		t.Fatalf("glob internal/*.go = %q", out)
	}
	out = mustSearch(t, tk, "glob", map[string]any{"pattern": "internal/**/*.go"})
	if !strings.Contains(out, "3 match(es)") || !strings.Contains(out, "internal/deep/c.go") {
		t.Fatalf("glob internal/**/*.go = %q", out)
	}
	// path narrows the start but results stay relative to the workspace.
	out = mustSearch(t, tk, "glob", map[string]any{"pattern": "**/*.go", "path": "internal"})
	if !strings.Contains(out, "3 match(es)") || !strings.Contains(out, "internal/deep/c.go\n") || strings.Contains(out, "\nmain.go") {
		t.Fatalf("glob path=internal = %q", out)
	}
	// Starting at a single file treats the basename as the match target.
	out = mustSearch(t, tk, "glob", map[string]any{"pattern": "*.go", "path": "pkg/x.go"})
	if !strings.Contains(out, "1 match(es)") || !strings.HasSuffix(out, "pkg/x.go\n") {
		t.Fatalf("glob file start = %q", out)
	}
	if out := mustSearch(t, tk, "glob", map[string]any{"pattern": "*.json", "path": "pkg/x.go"}); !strings.Contains(out, "No files match") {
		t.Fatalf("glob file start no match = %q", out)
	}
	// Explicit .git start is allowed, nested .git directories are skipped.
	out = mustSearch(t, tk, "glob", map[string]any{"pattern": "config", "path": ".git"})
	if !strings.HasSuffix(out, ".git/config\n") {
		t.Fatalf("glob explicit .git = %q", out)
	}
	// No match is stated explicitly.
	out = mustSearch(t, tk, "glob", map[string]any{"pattern": "nothing-*.zzz"})
	if !strings.Contains(out, "No files match pattern \"nothing-*.zzz\" under \".\".") {
		t.Fatalf("glob no-match message = %q", out)
	}
	// limit marks truncation.
	out = mustSearch(t, tk, "glob", map[string]any{"pattern": "**/*.go", "limit": 2})
	if !strings.Contains(out, "2 match(es) shown") || !strings.Contains(out, "truncated=true") || !strings.Contains(out, "showing first 2 of 5 match(es)") {
		t.Fatalf("glob limit truncation = %q", out)
	}
	if strings.Count(out, ".go\n") != 2 {
		t.Fatalf("glob limit returned wrong number of paths: %q", out)
	}

	for _, args := range []map[string]any{
		{"pattern": "["},
		{"pattern": "   "},
		{"pattern": "*", "limit": 0},
		{"pattern": "*", "limit": 2001},
		{"pattern": "*", "path": "no-such-dir"},
	} {
		if _, err := callSearch(t, tk, "glob", args); err == nil {
			t.Errorf("glob(%v) succeeded, want error", args)
		}
	}
}

func TestGlobScanLimitIsMarked(t *testing.T) {
	tk, root := newSearchToolkit(t)
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		putFile(t, filepath.Join(root, name), "x")
	}
	tk.maxScanFiles = 2
	out := mustSearch(t, tk, "glob", map[string]any{"pattern": "*.txt"})
	if !strings.Contains(out, "truncated=true") || !strings.Contains(out, "stopped scanning after 2 files") {
		t.Fatalf("glob scan-limit result = %q", out)
	}
	if strings.Count(out, ".txt\n") != 2 {
		t.Fatalf("glob scan limit returned wrong matches: %q", out)
	}
}

func TestGlobAndGrepDoNotFollowSymlinks(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	putFile(t, filepath.Join(root, "inside.go"), "needle inside")
	putFile(t, filepath.Join(outside, "secret.go"), "needle outside")
	if err := os.Symlink(filepath.Join(outside, "secret.go"), filepath.Join(root, "escape.go")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "linkdir")); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	tk := New(root)
	out := mustSearch(t, tk, "glob", map[string]any{"pattern": "**/*.go"})
	if strings.Contains(out, "escape.go") || strings.Contains(out, "secret.go") || !strings.Contains(out, "inside.go") {
		t.Fatalf("glob followed an escaping symlink: %q", out)
	}
	out = mustSearch(t, tk, "grep", map[string]any{"pattern": "needle"})
	if !strings.Contains(out, "inside.go:1:1: needle inside") || strings.Contains(out, "outside") || strings.Contains(out, "secret") {
		t.Fatalf("grep followed an escaping symlink: %q", out)
	}
}

func TestGrepMatchesCaseIncludeLimitAndNoMatch(t *testing.T) {
	tk, root := newSearchToolkit(t)
	putFile(t, filepath.Join(root, "a.go"), "package a\n\nfunc Alpha() {\n    x := \"needle here\"\n}\n")
	putFile(t, filepath.Join(root, "sub", "b.go"), "// NEEDLE upper\nneedle second\n")
	putFile(t, filepath.Join(root, "sub", "notes.md"), "needle in markdown\n")
	putFile(t, filepath.Join(root, ".git", "config"), "needle in git\n")

	out := mustSearch(t, tk, "grep", map[string]any{"pattern": "needle"})
	if !strings.Contains(out, "3 match(es), truncated=false") {
		t.Fatalf("grep header = %q", out)
	}
	lines := []string{
		"a.go:4:11:     x := \"needle here\"",
		"sub/b.go:2:1: needle second",
	}
	for _, want := range lines {
		if !strings.Contains(out, want) {
			t.Errorf("grep output missing %q:\n%s", want, out)
		}
	}
	if strings.Index(out, lines[0]) > strings.Index(out, lines[1]) {
		t.Errorf("grep results are not sorted by path: %q", out)
	}
	if strings.Contains(out, ".git") || strings.Contains(out, "NEEDLE upper") {
		t.Errorf("grep broke default case-sensitivity or skip rules: %q", out)
	}

	// case_sensitive=false folds ASCII case.
	out = mustSearch(t, tk, "grep", map[string]any{"pattern": "needle", "case_sensitive": false})
	if !strings.Contains(out, "sub/b.go:1:4: // NEEDLE upper") || !strings.Contains(out, "4 match(es), truncated=false") {
		t.Fatalf("grep case-insensitive = %q", out)
	}

	// include is a glob relative to path; output remains workspace-relative.
	out = mustSearch(t, tk, "grep", map[string]any{"pattern": "needle", "include": "*.md"})
	if !strings.Contains(out, "sub/notes.md:1:1: needle in markdown") || strings.Contains(out, "a.go:") {
		t.Fatalf("grep include *.md = %q", out)
	}
	out = mustSearch(t, tk, "grep", map[string]any{"pattern": "needle", "path": "sub", "include": "*.go"})
	if !strings.Contains(out, "1 match(es)") || !strings.Contains(out, "sub/b.go:2:1:") || strings.Contains(out, "notes.md:") {
		t.Fatalf("grep path+include = %q", out)
	}
	// Starting from a single file is supported.
	out = mustSearch(t, tk, "grep", map[string]any{"pattern": "Alpha", "path": "a.go"})
	if !strings.Contains(out, "a.go:3:6: func Alpha() {") {
		t.Fatalf("grep single file = %q", out)
	}
	// limit marks truncation and only emits the allowed matches.
	out = mustSearch(t, tk, "grep", map[string]any{"pattern": "needle", "limit": 1})
	if !strings.Contains(out, "1 match(es), truncated=true") || !strings.Contains(out, "[truncated: reached limit 1") {
		t.Fatalf("grep limit result = %q", out)
	}
	if strings.Contains(out, "sub/b.go:2:1:") {
		t.Fatalf("grep limit emitted too many matches: %q", out)
	}
	// No match is explicit.
	out = mustSearch(t, tk, "grep", map[string]any{"pattern": "zzz-not-there"})
	if !strings.Contains(out, "No matches for pattern \"zzz-not-there\" under \".\"") {
		t.Fatalf("grep no-match message = %q", out)
	}
	// Invalid inputs.
	for _, args := range []map[string]any{
		{"pattern": "("},
		{"pattern": ""},
		{"pattern": "needle", "limit": 0},
		{"pattern": "needle", "limit": 1001},
		{"pattern": "needle", "include": "["},
		{"pattern": "needle", "include": "/etc/*.conf"},
		{"pattern": "needle", "path": "does-not-exist"},
	} {
		if _, err := callSearch(t, tk, "grep", args); err == nil {
			t.Errorf("grep(%v) succeeded, want error", args)
		} else if args["pattern"] == "(" && !strings.Contains(err.Error(), "invalid regular expression") {
			t.Errorf("invalid regex error = %v", err)
		}
	}
}

func TestGrepSkipsBinaryLargeAndLongLines(t *testing.T) {
	tk, root := newSearchToolkit(t)
	putFile(t, filepath.Join(root, "normal.txt"), "needle visible here\n")
	putFile(t, filepath.Join(root, "binary.dat"), "prefix needle\x00binary suffix")
	putFile(t, filepath.Join(root, "large.txt"), strings.Repeat("needle in a big file\n", (MaxGrepFileBytes/21)+10))
	longLine := strings.Repeat("a", MaxGrepLineBytes+10) + "needle\n"
	putFile(t, filepath.Join(root, "longline.txt"), longLine+"needle on a moderately "+strings.Repeat("b", 500)+"\n")
	putFile(t, filepath.Join(root, "far.txt"), strings.Repeat("c", 300)+"needle"+strings.Repeat("d", 300)+"\n")

	out := mustSearch(t, tk, "grep", map[string]any{"pattern": "needle"})
	if !strings.Contains(out, "normal.txt:1:1: needle visible here") {
		t.Fatalf("grep skipped normal file: %q", out)
	}
	if strings.Contains(out, "binary.dat") || strings.Contains(out, "large.txt:") {
		t.Fatalf("grep returned binary/large matches: %q", out)
	}
	if !strings.Contains(out, "skipped 1 binary file(s)") || !strings.Contains(out, "skipped 1 file(s) larger than") || !strings.Contains(out, "skipped 1 line(s) longer than") {
		t.Fatalf("grep skip notes missing: %q", out)
	}
	// Moderate line is shown with an ellipsis because it exceeds the snippet cap.
	if !strings.Contains(out, "longline.txt:2:1: needle on a moderately ") || !strings.Contains(out, "…") {
		t.Fatalf("grep long moderate line = %q", out)
	}
	if strings.Contains(out, strings.Repeat("b", 500)) {
		t.Fatalf("grep emitted an unbounded line: %q", out)
	}
	// Match beyond column 1 on a long line is reported at its byte column and
	// the centered excerpt still contains the match.
	if !strings.Contains(out, "far.txt:1:301: …") || !strings.Contains(out, "needle") {
		t.Fatalf("grep far match excerpt = %q", out)
	}
	if strings.Contains(out, strings.Repeat("c", 300)+"needle") {
		t.Fatalf("grep snippet was not bounded: %q", out)
	}
}

func TestSearchOutsidePathDeniedAndElevatedApproved(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	outside := filepath.Join(parent, "outside")
	for _, d := range []string{root, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	putFile(t, filepath.Join(root, "inside.txt"), "needle inside")
	putFile(t, filepath.Join(outside, "out.txt"), "needle outside")
	tk := New(root)

	for _, name := range []string{"glob", "grep"} {
		elevated := name + "_elevated"
		args := map[string]any{"description": "Search the external directory", "pattern": "needle", "path": outside}
		if name == "glob" {
			args["pattern"] = "*.txt"
		}

		// Ordinary search never asks for approval and never reads outside.
		rec := &searchApprover{}
		ctx := approval.WithApprover(context.Background(), rec)
		_, err := callSearchCtx(ctx, tk, name, args)
		if err == nil || !strings.Contains(err.Error(), "sandbox denied") || !strings.Contains(err.Error(), "outside workspace") || !strings.Contains(err.Error(), elevated) {
			t.Fatalf("%s ordinary outside err = %v, want a sandbox denied error naming %s", name, err, elevated)
		}
		if len(rec.requests()) != 0 {
			t.Fatalf("%s ordinary outside asked for approval: %+v", name, rec.requests())
		}
		if errors.Is(err, approval.ErrDenied) || errors.Is(err, approval.ErrUnavailable) {
			t.Fatalf("%s ordinary outside returned an approval error (%v), want direct sandbox denial", name, err)
		}
		if _, err := callSearch(t, tk, name, args); err == nil || !strings.Contains(err.Error(), "sandbox denied") {
			t.Fatalf("%s ordinary outside without approver err = %v, want sandbox denied", name, err)
		}

		// Elevated without an approver fails closed.
		if _, err := callSearchCtx(context.Background(), tk, elevated, args); !errors.Is(err, approval.ErrUnavailable) {
			t.Fatalf("%s outside without approver err = %v, want ErrUnavailable", name, err)
		}

		// Elevated with approval reads outside with the shared implementation.
		out, err := callSearchCtx(ctx, tk, elevated, args)
		if err != nil {
			t.Fatalf("%s approved elevated outside path: %v", name, err)
		}
		if !strings.Contains(out, "outside") || (name == "grep" && !strings.Contains(out, "needle outside")) {
			t.Fatalf("%s approved elevated outside output = %q", name, out)
		}
		reqs := rec.requests()
		if len(reqs) != 1 || reqs[0].Tool != elevated || reqs[0].Action != "elevated_search" || reqs[0].Description != "Search the external directory" || !strings.HasSuffix(filepath.ToSlash(reqs[0].Target), "/outside") || !workspace.Same(reqs[0].Workspace, root) {
			t.Fatalf("%s elevated approval request = %+v", name, reqs)
		}
		if !strings.Contains(reqs[0].Reason, "Elevation requested") || !strings.Contains(reqs[0].Reason, "unsandboxed") || !strings.Contains(reqs[0].Reason, "outside the workspace") {
			t.Fatalf("%s elevated reason = %q, want explicit unsandboxed elevation explanation", name, reqs[0].Reason)
		}

		// Denied elevated search must not run.
		rec.deny = true
		if _, err := callSearchCtx(ctx, tk, elevated, args); !errors.Is(err, approval.ErrDenied) {
			t.Fatalf("%s denied elevated outside path err = %v, want ErrDenied", name, err)
		}
		if got := rec.requests(); len(got) != 2 || got[1].Tool != elevated {
			t.Fatalf("%s denied elevated approval requests = %+v", name, got)
		}
	}

	// include filters never reach outside the search root.
	putFile(t, filepath.Join(parent, "parent-secret.txt"), "needle secret")
	out := mustSearch(t, tk, "grep", map[string]any{"pattern": "needle", "include": "../*.txt"})
	if strings.Contains(out, "secret") || !strings.Contains(out, "No matches") {
		t.Fatalf("grep include escaped the search root: %q", out)
	}
}

func TestSearchElevatedInsideStillAsks(t *testing.T) {
	root := t.TempDir()
	putFile(t, filepath.Join(root, "inside.txt"), "needle inside")
	tk := New(root)
	rec := &searchApprover{}
	ctx := approval.WithApprover(context.Background(), rec)
	out, err := callSearchCtx(ctx, tk, "grep_elevated", map[string]any{"description": "Search inside with elevated route", "pattern": "needle", "path": "."})
	if err != nil || !strings.Contains(out, "needle inside") {
		t.Fatalf("approved elevated inside grep = %q, %v", out, err)
	}
	if reqs := rec.requests(); len(reqs) != 1 || reqs[0].Tool != "grep_elevated" || reqs[0].Action != "elevated_search" {
		t.Fatalf("elevated inside search approval = %+v", reqs)
	}
	rec.deny = true
	if _, err := callSearchCtx(ctx, tk, "glob_elevated", map[string]any{"description": "Denied elevated inside glob", "pattern": "*.txt", "path": "."}); !errors.Is(err, approval.ErrDenied) {
		t.Fatalf("denied elevated inside glob err = %v, want ErrDenied", err)
	}
}

func TestSearchCancelledContext(t *testing.T) {
	tk, _ := newSearchToolkit(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tl := range tk.Tools() {
		raw := json.RawMessage(`{"description":"cancelled search","pattern":"*"}`)
		if _, err := tl.Execute(ctx, raw); !errors.Is(err, context.Canceled) {
			t.Errorf("%s cancelled err = %v, want context.Canceled", tl.Definition().Name, err)
		}
	}
}
