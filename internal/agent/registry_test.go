package agent_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/agent"
	"github.com/qeggs-dev/mote/internal/tool"
)

var _ tool.Registry = (*agent.Registry)(nil)

func TestRegistryDefinitionsAndExecute(t *testing.T) {
	a := newFakeTool("alpha", nil)
	b := newFakeTool("beta", nil)
	r := agent.NewRegistry(a, b, nil)

	defs := r.Definitions()
	if len(defs) != 2 {
		t.Fatalf("Definitions() len = %d, want 2: %+v", len(defs), defs)
	}
	if defs[0].Name != "alpha" || defs[1].Name != "beta" {
		t.Errorf("definition order = %q, %q; want alpha, beta", defs[0].Name, defs[1].Name)
	}
	if defs[0].Description != "fake alpha" || string(defs[0].Parameters) != `{"type":"object"}` {
		t.Errorf("definition content = %+v", defs[0])
	}

	out, err := r.Execute(context.Background(), "alpha", json.RawMessage(`{"x":1}`))
	if err != nil {
		t.Fatalf("Execute(alpha): %v", err)
	}
	if out != `alpha:{"x":1}` {
		t.Errorf("Execute(alpha) = %q", out)
	}
	if got := a.callArgs(); len(got) != 1 || got[0] != `{"x":1}` {
		t.Errorf("alpha raw args = %q", got)
	}
	if got := b.callArgs(); len(got) != 0 {
		t.Errorf("beta should not be called, got %q", got)
	}

	_, err = r.Execute(context.Background(), "missing", json.RawMessage(`{}`))
	if err == nil {
		t.Fatal("Execute(missing): want error, got nil")
	}
	if !strings.Contains(err.Error(), "missing") {
		t.Errorf("unknown tool error = %q, want tool name", err)
	}

	if got := r.Definitions(); len(got) != 2 {
		t.Errorf("Definitions changed after Execute: %+v", got)
	}
}

func TestRegistryEmptyAndDuplicateNames(t *testing.T) {
	empty := agent.NewRegistry()
	if defs := empty.Definitions(); len(defs) != 0 {
		t.Errorf("empty registry Definitions() = %+v, want empty", defs)
	}
	if _, err := empty.Execute(context.Background(), "anything", json.RawMessage(`{}`)); err == nil {
		t.Error("empty registry Execute: want error, got nil")
	}

	first := newFakeTool("dup", nil)
	second := newFakeTool("dup", func(ctx context.Context, args json.RawMessage) (string, error) {
		return "second wins", nil
	})
	r := agent.NewRegistry(first, second)
	if defs := r.Definitions(); len(defs) != 1 || defs[0].Name != "dup" {
		t.Errorf("duplicate registry Definitions() = %+v, want one dup", defs)
	}
	out, err := r.Execute(context.Background(), "dup", json.RawMessage(`{}`))
	if err != nil || out != "second wins" {
		t.Errorf("duplicate Execute = %q, %v; want second implementation", out, err)
	}
	if got := first.callArgs(); len(got) != 0 {
		t.Errorf("replaced tool was called: %q", got)
	}
}
