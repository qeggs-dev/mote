package contextinject

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/qeggs-dev/mote/internal/llm"
)

func staticProvider(id string, blocks ...Block) Provider {
	return ProviderFunc{ProviderID: id, Func: func(context.Context, Env) ([]Block, error) {
		return blocks, nil
	}}
}

func mustRegister(t *testing.T, reg *Registry, providers ...Provider) {
	t.Helper()
	for _, p := range providers {
		if err := reg.Register(p); err != nil {
			t.Fatalf("Register(%s): %v", p.ID(), err)
		}
	}
}

func blocksOfKind(blocks []Block, kind Kind) []Block {
	var out []Block
	for _, b := range blocks {
		if b.Kind == kind {
			out = append(out, b)
		}
	}
	return out
}

func TestRegistryRegistrationRules(t *testing.T) {
	reg := NewRegistry()
	a := staticProvider("alpha", Block{Kind: "custom", Text: "a"})
	if err := reg.Register(a); err != nil {
		t.Fatalf("Register(alpha): %v", err)
	}
	if err := reg.Register(a); err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("duplicate Register = %v, want already registered", err)
	}
	if err := reg.Register(nil); err == nil {
		t.Fatal("Register(nil) succeeded")
	}
	if err := reg.Register(staticProvider("  ", Block{Kind: "custom", Text: "x"})); err == nil {
		t.Fatal("Register with blank ID succeeded")
	}
	if err := reg.Register(staticProvider("bad\nid", Block{Kind: "custom", Text: "x"})); err == nil {
		t.Fatal("Register with control character ID succeeded")
	}
	var nilRegistry *Registry
	if err := nilRegistry.Register(a); err == nil {
		t.Fatal("nil registry Register succeeded")
	}
	if got := reg.IDs(); len(got) != 1 || got[0] != "alpha" {
		t.Fatalf("IDs = %v, want [alpha]", got)
	}
	if !reg.Unregister("alpha") {
		t.Fatal("Unregister(alpha) = false")
	}
	if reg.Unregister("alpha") {
		t.Fatal("second Unregister(alpha) = true")
	}
	if got := reg.IDs(); len(got) != 0 {
		t.Fatalf("IDs after unregister = %v", got)
	}
	if err := reg.Register(a); err != nil {
		t.Fatalf("re-register after unregister: %v", err)
	}
}

func TestPipelineDeterministicOrderTieBreakAndDedupe(t *testing.T) {
	blocksA := []Block{
		{Kind: "kind-low", Source: "src-a", Title: "Low", Text: "low priority", Priority: 1},
		{Kind: "kind-high", Source: "src-b", Title: "High", Text: "high priority", Priority: 10},
		{Kind: "kind-tie", Source: "src-b", Text: "same priority, later source", Priority: 5},
	}
	blocksB := []Block{
		{Kind: "kind-tie", Source: "src-a", Text: "same priority, earlier source", Priority: 5},
		{Kind: "kind-high", Source: "src-b", Title: "High", Text: "high priority", Priority: 10}, // duplicate of A
	}
	build := func(first, second []Block) Result {
		reg := NewRegistry()
		mustRegister(t, reg, staticProvider("one", first...), staticProvider("two", second...))
		return NewPipeline(reg, Options{Clock: func() time.Time { return time.Unix(100, 0) }}).Collect(context.Background(), Request{})
	}
	r1 := build(blocksA, blocksB)
	r2 := build(blocksB, blocksA)
	if r1.Text != r2.Text {
		t.Fatalf("rendered text depends on registration order:\n--- r1 ---\n%s\n--- r2 ---\n%s", r1.Text, r2.Text)
	}
	if len(r1.Blocks) != 4 {
		t.Fatalf("retained blocks = %d, want 4 (one duplicate dropped): %+v", len(r1.Blocks), r1.Blocks)
	}
	if r1.Dropped != 1 {
		t.Fatalf("Dropped = %d, want 1", r1.Dropped)
	}
	wantKinds := []Kind{"kind-high", "kind-tie", "kind-tie", "kind-low"}
	for i, want := range wantKinds {
		if r1.Blocks[i].Kind != want {
			t.Fatalf("block %d kind = %q, want %q (blocks=%+v)", i, r1.Blocks[i].Kind, want, r1.Blocks)
		}
	}
	if r1.Blocks[1].Source != "src-a" || r1.Blocks[2].Source != "src-b" {
		t.Fatalf("tie break by source wrong: %+v", r1.Blocks[1:3])
	}
	foundDedupe := false
	for _, d := range r1.Diagnostics {
		if d.Stage == StageDedupe && d.Kind == "kind-high" {
			foundDedupe = true
		}
	}
	if !foundDedupe {
		t.Fatalf("missing dedupe diagnostic: %+v", r1.Diagnostics)
	}
	if got := strings.Count(r1.Text, "<mote-context "); got != 4 {
		t.Fatalf("rendered wrappers = %d, want 4:\n%s", got, r1.Text)
	}
}

func TestPipelineIsolatesProviderErrorsAndPanics(t *testing.T) {
	reg := NewRegistry()
	mustRegister(t,
		reg,
		staticProvider("good-first", Block{Kind: "custom", Source: "good-first", Text: "first good", Priority: 20}),
		ProviderFunc{ProviderID: "broken", Func: func(context.Context, Env) ([]Block, error) {
			return []Block{{Kind: "custom", Source: "broken", Text: "must not appear", Priority: 999}}, errors.New("backend exploded")
		}},
		ProviderFunc{ProviderID: "panicky", Func: func(context.Context, Env) ([]Block, error) {
			panic("kaboom")
		}},
		staticProvider("good-last", Block{Kind: "custom", Source: "good-last", Text: "last good", Priority: 10}),
	)
	var seen []Diagnostic
	p := NewPipeline(reg, Options{
		Clock:        func() time.Time { return time.Unix(1, 0) },
		OnDiagnostic: func(d Diagnostic) { seen = append(seen, d) },
	})
	res := p.Collect(context.Background(), Request{SessionID: "ses_test"})
	if len(res.Blocks) != 2 || !strings.Contains(res.Text, "first good") || !strings.Contains(res.Text, "last good") {
		t.Fatalf("healthy providers lost: %+v\n%s", res.Blocks, res.Text)
	}
	if strings.Contains(res.Text, "must not appear") {
		t.Fatalf("failed provider's blocks leaked into the request: %s", res.Text)
	}
	if len(res.Diagnostics) != 2 {
		t.Fatalf("diagnostics = %+v, want error + panic", res.Diagnostics)
	}
	if res.Diagnostics[0].Provider != "broken" || res.Diagnostics[0].Stage != StageCollect || !strings.Contains(res.Diagnostics[0].Message, "backend exploded") {
		t.Fatalf("error diagnostic = %+v", res.Diagnostics[0])
	}
	if res.Diagnostics[1].Provider != "panicky" || res.Diagnostics[1].Stage != StageCollect || !strings.Contains(res.Diagnostics[1].Message, "panicked") {
		t.Fatalf("panic diagnostic = %+v", res.Diagnostics[1])
	}
	if len(seen) != 2 {
		t.Fatalf("observer saw %d diagnostics, want 2", len(seen))
	}
	msgs, err := p.ContextMessages(context.Background(), "ses_test", nil)
	if err != nil || len(msgs) != 1 || msgs[0].Role != llm.RoleSystem || msgs[0].Content != res.Text {
		t.Fatalf("ContextMessages = %+v, %v; want one system message", msgs, err)
	}
	if msgs[0].ToolCalls != nil || msgs[0].ToolCallID != "" || msgs[0].Reasoning != "" || msgs[0].Name != "" {
		t.Fatalf("injected message carries non-system fields: %+v", msgs[0])
	}
}

func TestPipelineObserverAndEnvironmentPanicsAreIsolated(t *testing.T) {
	reg := NewRegistry()
	mustRegister(t, reg, staticProvider("good", Block{Kind: "custom", Source: "src", Text: "still here"}))
	p := NewPipeline(reg, Options{
		Clock: func() time.Time { return time.Unix(1, 0) },
		Environment: func(context.Context) Env {
			panic("environment unavailable")
		},
		OnDiagnostic: func(Diagnostic) { panic("observer bug") },
	})
	res := p.Collect(context.Background(), Request{})
	if len(res.Blocks) != 1 || !strings.Contains(res.Text, "still here") {
		t.Fatalf("collection failed after environment/observer panic: %+v", res)
	}
	if len(res.Diagnostics) != 1 || res.Diagnostics[0].Stage != StageEnvironment || !strings.Contains(res.Diagnostics[0].Message, "panicked") {
		t.Fatalf("environment diagnostic = %+v", res.Diagnostics)
	}
	var nilPipeline *Pipeline
	if got := nilPipeline.Collect(context.Background(), Request{}); got.Text != "" || len(got.Blocks) != 0 {
		t.Fatalf("nil pipeline result = %+v", got)
	}
	if msgs, err := NewPipeline(NewRegistry(), Options{}).ContextMessages(context.Background(), "s", nil); err != nil || msgs != nil {
		t.Fatalf("empty registry ContextMessages = %+v, %v; want nil, nil", msgs, err)
	}
}

func TestPipelineTotalBudgetPrefersHigherPriority(t *testing.T) {
	big := strings.Repeat("A", 200)
	reg := NewRegistry()
	mustRegister(t, reg,
		staticProvider("p10", Block{Kind: "k", Source: "low", Text: "L" + big, Priority: 10}),
		staticProvider("p30", Block{Kind: "k", Source: "high", Text: "H" + big, Priority: 30}),
		staticProvider("p20", Block{Kind: "k", Source: "mid", Text: "M" + big, Priority: 20}),
	)
	p := NewPipeline(reg, Options{MaxTotalChars: 520, Clock: func() time.Time { return time.Unix(1, 0) }})
	res := p.Collect(context.Background(), Request{})
	if utf8.RuneCountInString(res.Text) > 520 {
		t.Fatalf("rendered text is %d runes, budget 520", utf8.RuneCountInString(res.Text))
	}
	if len(res.Blocks) != 2 {
		t.Fatalf("retained blocks = %d, want 2 (high + truncated mid): %+v", len(res.Blocks), res.Blocks)
	}
	if res.Blocks[0].Source != "high" || res.Blocks[0].Text != "H"+big {
		t.Fatalf("highest priority block was altered: %+v", res.Blocks[0])
	}
	if res.Blocks[1].Source != "mid" || !strings.Contains(res.Blocks[1].Text, "truncated") || !strings.HasPrefix(res.Blocks[1].Text, "M") {
		t.Fatalf("second block = %+v, want truncated mid block", res.Blocks[1])
	}
	if res.Dropped != 1 || res.Truncated != 1 {
		t.Fatalf("Dropped=%d Truncated=%d, want 1/1", res.Dropped, res.Truncated)
	}
	var sawTruncate, sawDrop bool
	for _, d := range res.Diagnostics {
		switch d.Stage {
		case StageTruncate:
			sawTruncate = true
		case StageDrop:
			sawDrop = true
		}
	}
	if !sawTruncate || !sawDrop {
		t.Fatalf("missing truncate/drop diagnostics: %+v", res.Diagnostics)
	}
	// A tiny budget drops everything but never errors or panics.
	tiny := NewPipeline(reg, Options{MaxTotalChars: 20, Clock: func() time.Time { return time.Unix(1, 0) }})
	if got := tiny.Collect(context.Background(), Request{}); got.Text != "" || len(got.Blocks) != 0 || got.Dropped != 3 {
		t.Fatalf("tiny budget result = %+v", got)
	}
}

func TestPipelinePerBlockLimit(t *testing.T) {
	reg := NewRegistry()
	mustRegister(t, reg, staticProvider("long", Block{Kind: "custom", Source: "long", Text: strings.Repeat("x", 500)}))
	res := NewPipeline(reg, Options{MaxBlockChars: 100, Clock: func() time.Time { return time.Unix(1, 0) }}).Collect(context.Background(), Request{})
	if len(res.Blocks) != 1 {
		t.Fatalf("blocks = %+v", res.Blocks)
	}
	got := res.Blocks[0].Text
	if n := utf8.RuneCountInString(got); n > 100 {
		t.Fatalf("clipped text has %d runes, limit 100", n)
	}
	if !strings.Contains(got, "truncated") || !strings.Contains(got, "500 characters total") {
		t.Fatalf("clipped text lacks truncation marker: %q", got)
	}
	if res.Truncated != 1 || len(res.Diagnostics) != 1 || res.Diagnostics[0].Stage != StageTruncate {
		t.Fatalf("truncate bookkeeping = %+v", res)
	}
	if strings.Contains(res.Text, strings.Repeat("x", 400)) {
		t.Fatal("rendered text contains the unclipped body")
	}
}

func TestPipelineBlockValidation(t *testing.T) {
	reg := NewRegistry()
	mustRegister(t, reg, staticProvider("mixed",
		Block{Kind: "", Text: "empty kind must vanish"},
		Block{Kind: "custom", Text: "   \n\t "},
		Block{Kind: "custom", Source: "durable", Text: "durable must vanish", Lifetime: LifetimeDurable},
		Block{Kind: "custom", Source: "weird-life", Text: "unknown lifetime", Lifetime: Lifetime("forever")},
		Block{Kind: "custom", Source: "weird-trust", Text: "unknown trust", Trust: Trust("root")},
		Block{Kind: "custom", Source: "", Title: "kept", Text: "survivor"},
	))
	res := NewPipeline(reg, Options{Clock: func() time.Time { return time.Unix(1, 0) }}).Collect(context.Background(), Request{})
	if len(res.Blocks) != 1 || res.Blocks[0].Text != "survivor" {
		t.Fatalf("blocks = %+v, want only survivor", res.Blocks)
	}
	if res.Blocks[0].Source != "mixed" {
		t.Fatalf("empty source did not default to the provider ID: %q", res.Blocks[0].Source)
	}
	if res.Blocks[0].Lifetime != LifetimeEphemeral {
		t.Fatalf("survivor lifetime = %q", res.Blocks[0].Lifetime)
	}
	if res.Blocks[0].Trust != TrustHost {
		t.Fatalf("survivor trust = %q", res.Blocks[0].Trust)
	}
	if strings.Contains(res.Text, "must vanish") || strings.Contains(res.Text, "durable must vanish") || strings.Contains(res.Text, "unknown lifetime") || strings.Contains(res.Text, "unknown trust") {
		t.Fatalf("invalid blocks reached the rendered text: %s", res.Text)
	}
	stages := map[string]int{}
	for _, d := range res.Diagnostics {
		stages[d.Stage]++
		if d.Message == "" {
			t.Errorf("diagnostic has empty message: %+v", d)
		}
	}
	if stages[StageValidate] != 4 {
		t.Fatalf("validate diagnostics = %d, want 4 (empty kind, durable, lifetime, trust): %+v", stages[StageValidate], res.Diagnostics)
	}
	if strings.Contains(res.Text, "durable") {
		t.Fatalf("durable block leaked: %s", res.Text)
	}
}

func TestPipelineEnvironmentAndClockRefreshPerCollect(t *testing.T) {
	reg, err := NewBuiltinRegistry(BuiltinOptions{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 24, 21, 53, 9, 0, time.FixedZone("Asia/Shanghai", 8*60*60))
	env := Env{OS: "windows", Arch: "amd64", Workspace: "C:\\ws", Cwd: "C:\\ws", Shell: DefaultShell("windows"), SandboxMode: "workspace"}
	p := NewPipeline(reg, Options{
		Clock:       func() time.Time { return now },
		Environment: func(context.Context) Env { return env },
	})
	first := p.Collect(context.Background(), Request{SessionID: "ses_1", Tools: []string{"read_file"}})
	if len(blocksOfKind(first.Blocks, KindTimeContext)) != 1 || !strings.Contains(first.Text, "21:53:09 +08:00") {
		t.Fatalf("first time block missing:\n%s", first.Text)
	}
	if !strings.Contains(first.Text, "Workspace sandbox: workspace (enforced) at C:\\ws") {
		t.Fatalf("first runtime block missing workspace mode:\n%s", first.Text)
	}
	env.SandboxMode = "none"
	env.Workspace = ""
	env.Cwd = "C:\\other"
	now = now.Add(90 * time.Minute)
	second := p.Collect(context.Background(), Request{SessionID: "ses_1", Tools: []string{"read_file"}})
	if strings.Contains(second.Text, "21:53:09") || !strings.Contains(second.Text, "23:23:09 +08:00") {
		t.Fatalf("time context was not refreshed on the second collect:\n%s", second.Text)
	}
	if !strings.Contains(second.Text, "Workspace sandbox: none (NO SANDBOX)") || !strings.Contains(second.Text, "C:\\other") {
		t.Fatalf("runtime context did not pick up the changed environment:\n%s", second.Text)
	}
	if !strings.Contains(second.Text, "kind=\"system-reminder\"") || strings.Contains(second.Text, "workspace (enforced)") {
		t.Fatalf("sandbox transition did not update reminder/runtime blocks:\n%s", second.Text)
	}
}

func TestPipelineNoBlocksMeansNoMessage(t *testing.T) {
	reg := NewRegistry()
	mustRegister(t, reg, staticProvider("blank", Block{Kind: "custom", Text: "  "}))
	p := NewPipeline(reg, Options{Clock: func() time.Time { return time.Unix(1, 0) }})
	res := p.Collect(context.Background(), Request{})
	if res.Text != "" || len(res.Blocks) != 0 || len(res.Diagnostics) != 0 {
		t.Fatalf("blank result = %+v", res)
	}
	if msgs, err := p.ContextMessages(context.Background(), "s", nil); err != nil || len(msgs) != 0 {
		t.Fatalf("ContextMessages = %+v, %v; want none", msgs, err)
	}
}

func TestDiagnosticString(t *testing.T) {
	d := Diagnostic{Provider: "p", Kind: "k", Source: "s", Stage: StageCollect, Message: "boom"}
	if got := d.String(); !strings.Contains(got, "collect") || !strings.Contains(got, "provider=p") || !strings.Contains(got, "boom") {
		t.Fatalf("Diagnostic.String() = %q", got)
	}
	if got := fmt.Sprint(d); got == "" {
		t.Fatal("empty diagnostic fmt")
	}
}
