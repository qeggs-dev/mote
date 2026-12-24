package agent

import (
	"reflect"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

func TestResolveContextBudgetDefaultsAndValidation(t *testing.T) {
	cases := []struct {
		name         string
		limit, after int
		wantLimit    int
		wantAfter    int
		wantErr      bool
	}{
		{name: "defaults", limit: 0, after: 0, wantLimit: DefaultContextLimitTokens, wantAfter: DefaultCompactAfterTokens},
		{name: "negative defaults", limit: -1, after: -5, wantLimit: DefaultContextLimitTokens, wantAfter: DefaultCompactAfterTokens},
		{name: "limit only", limit: 1000, after: 0, wantLimit: 1000, wantAfter: 750},
		{name: "after only", limit: 0, after: 100, wantLimit: DefaultContextLimitTokens, wantAfter: 100},
		{name: "after larger than default limit", limit: 0, after: 200000, wantLimit: 200000, wantAfter: 200000},
		{name: "tiny limit", limit: 1, after: 0, wantLimit: 1, wantAfter: 1},
		{name: "explicit pair", limit: 500, after: 400, wantLimit: 500, wantAfter: 400},
		{name: "invalid pair", limit: 500, after: 501, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			limit, after, err := resolveContextBudget(tc.limit, tc.after)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("resolveContextBudget(%d, %d) accepted invalid pair", tc.limit, tc.after)
				}
				return
			}
			if err != nil || limit != tc.wantLimit || after != tc.wantAfter {
				t.Fatalf("resolveContextBudget(%d, %d) = %d, %d, %v; want %d, %d, nil", tc.limit, tc.after, limit, after, err, tc.wantLimit, tc.wantAfter)
			}
		})
	}
}

func TestClipTranscriptTokensRespectsBudget(t *testing.T) {
	s := "GOAL " + strings.Repeat("abc中文 ", 100) + "TAIL"
	if got := clipTranscriptTokens(s, 100000); got != s {
		t.Fatal("a transcript already within budget was modified")
	}
	for _, budget := range []int{1, 5, 20, 50, 200} {
		got := clipTranscriptTokens(s, budget)
		if n := estimateTextTokens(got); n > budget {
			t.Errorf("budget %d produced estimated %d tokens: %q", budget, n, got)
		}
		if budget >= 50 && !strings.Contains(got, "middle of transcript omitted") {
			t.Errorf("budget %d did not mark omitted middle: %q", budget, got)
		}
		if budget >= 50 && (!strings.HasPrefix(got, "GOAL ") || !strings.HasSuffix(got, "TAIL")) {
			t.Errorf("budget %d did not preserve head and tail: %q", budget, got)
		}
	}
}

func TestEstimateAndCalibration(t *testing.T) {
	if got := estimateTextTokens(""); got != 0 {
		t.Errorf("empty estimate = %d", got)
	}
	if got := estimateTextTokens(strings.Repeat("a", 300)); got != 100 {
		t.Errorf("300 ASCII chars estimate = %d, want 100", got)
	}
	if got := estimateTextTokens("中文"); got != 2 {
		t.Errorf("two CJK runes estimate = %d, want 2", got)
	}
	if got := calibratedPromptTokens(100, 0, 80); got != 100 {
		t.Errorf("no-usage fallback = %d, want estimate 100", got)
	}
	if got := calibratedPromptTokens(120, 1000, 100); got != 1020 {
		t.Errorf("calibrated usage = %d, want 1000 + 20 growth = 1020", got)
	}
	if got := calibratedPromptTokens(1200, 1000, 1200); got != 1200 {
		t.Errorf("estimate floor = %d, want 1200", got)
	}
}

func TestBuildSummaryRequestWithLargeHistoryStaysWithinConfiguredBudget(t *testing.T) {
	a := &Agent{contextLimitTokens: 2048}
	huge := llm.Message{Role: llm.RoleUser, Content: "START " + strings.Repeat("x", 20000) + " END"}
	req := a.buildSummaryRequest([]llm.Message{huge})
	if len(req.Tools) != 0 {
		t.Fatalf("summary request has tools: %+v", req.Tools)
	}
	if req.MaxOutputTokens != 256 {
		t.Fatalf("summary MaxOutputTokens = %d, want 2048/8 = 256", req.MaxOutputTokens)
	}
	if got := estimateRequestTokens(req) + req.MaxOutputTokens; got > a.contextLimitTokens {
		t.Fatalf("clipped summary request estimate + output = %d, want <= %d", got, a.contextLimitTokens)
	}
	text := req.Messages[1].Content
	if !strings.Contains(text, "middle of transcript omitted") || !strings.Contains(text, "START") || !strings.Contains(text, "END") {
		t.Fatalf("clipped summary transcript lost marker/head/tail: %q", text)
	}
	if len(text) >= len(huge.Content) {
		t.Fatalf("summary transcript was not shortened: %d >= %d", len(text), len(huge.Content))
	}
}

func TestResolveKeepRecentMessagesDefaultsAndRange(t *testing.T) {
	if got, err := resolveKeepRecentMessages(nil); err != nil || got != DefaultKeepRecentMessages {
		t.Fatalf("nil keep-recent = %d, %v; want default 100", got, err)
	}
	for _, value := range []int{0, 1, 2, 50, 100, 1000} {
		v := value
		got, err := resolveKeepRecentMessages(&v)
		if err != nil || got != value {
			t.Errorf("resolveKeepRecentMessages(%d) = %d, %v", value, got, err)
		}
	}
	for _, value := range []int{-1, 1001} {
		v := value
		if _, err := resolveKeepRecentMessages(&v); err == nil {
			t.Errorf("resolveKeepRecentMessages(%d) accepted out-of-range value", value)
		}
	}
}

func TestSplitMessagesForCompactionSafeTailBoundaries(t *testing.T) {
	u := func(text string) llm.Message { return llm.Message{Role: llm.RoleUser, Content: text} }
	a := func(text string) llm.Message { return llm.Message{Role: llm.RoleAssistant, Content: text} }
	tool := func(id string) llm.Message {
		return llm.Message{Role: llm.RoleTool, ToolCallID: id, Name: "read_file", Content: "result " + id}
	}
	call := func(ids ...string) llm.Message {
		m := llm.Message{Role: llm.RoleAssistant, Content: "calling"}
		for _, id := range ids {
			m.ToolCalls = append(m.ToolCalls, llm.ToolCall{ID: id, Name: "read_file", Arguments: "{}"})
		}
		return m
	}
	fn := func() []llm.Message {
		return []llm.Message{u("U1"), a("A1"), u("U2"), call("t1", "t2"), tool("t1"), tool("t2"), u("U3"), a("A3")}
	}

	t.Run("keep zero summarizes all", func(t *testing.T) {
		h := fn()
		old, kept, ok := splitMessagesForCompaction(h, 0)
		if !ok || len(old) != len(h) || len(kept) != 0 {
			t.Fatalf("keep0: old=%d kept=%d ok=%v", len(old), len(kept), ok)
		}
	})
	t.Run("nothing older when len <= keep", func(t *testing.T) {
		if _, _, ok := splitMessagesForCompaction(fn(), 50); ok {
			t.Fatal("keep=50 on 8-message history should have nothing to summarize")
		}
		if _, _, ok := splitMessagesForCompaction(nil, 0); ok {
			t.Fatal("empty history should not compact")
		}
	})
	t.Run("plain suffix of last two", func(t *testing.T) {
		h := []llm.Message{u("U1"), a("A1"), u("U2"), a("A2"), u("U3")}
		old, kept, ok := splitMessagesForCompaction(h, 2)
		if !ok || !reflect.DeepEqual(old, h[:3]) || !reflect.DeepEqual(kept, h[3:]) {
			t.Fatalf("keep2: old=%+v kept=%+v ok=%v", old, kept, ok)
		}
	})
	t.Run("cut inside tool results expands back to assistant owner", func(t *testing.T) {
		// Last 3 would be [tool t2, U3, A3]; move back to assistant call so both
		// t1 and t2 results and the complete tool_calls are retained.
		old, kept, ok := splitMessagesForCompaction(fn(), 3)
		if !ok {
			t.Fatal("expected safe tail")
		}
		if len(old) != 3 || len(kept) != 5 || kept[0].Role != llm.RoleAssistant || len(kept[0].ToolCalls) != 2 {
			t.Fatalf("safe tail: old=%d kept=%d first=%+v", len(old), len(kept), kept[0])
		}
		if kept[1].Role != llm.RoleTool || kept[1].ToolCallID != "t1" || kept[2].Role != llm.RoleTool || kept[2].ToolCallID != "t2" {
			t.Fatalf("paired results not kept: %+v", kept[:3])
		}
		if !validToolTail(kept) {
			t.Fatal("retained tail is not structurally valid")
		}
	})
	t.Run("cut at complete assistant tool call is valid", func(t *testing.T) {
		// Last 5 is [call(t1,t2), tool t1, tool t2, U3, A3].
		old, kept, ok := splitMessagesForCompaction(fn(), 5)
		if !ok || len(old) != 3 || len(kept) != 5 || kept[0].Role != llm.RoleAssistant || !validToolTail(kept) {
			t.Fatalf("keep5: old=%d kept=%d first=%+v ok=%v", len(old), len(kept), kept[0], ok)
		}
	})
	t.Run("orphan leading tool is skipped", func(t *testing.T) {
		h := []llm.Message{u("U1"), tool("orphan"), a("A1")}
		old, kept, ok := splitMessagesForCompaction(h, 2)
		if !ok || len(kept) != 1 || kept[0].Role != llm.RoleAssistant || len(old) != 2 {
			t.Fatalf("orphan: old=%+v kept=%+v ok=%v", old, kept, ok)
		}
	})
	t.Run("leading system note moves to old prefix", func(t *testing.T) {
		h := []llm.Message{u("U1"), {Role: llm.RoleSystem, Content: "note"}, a("A1")}
		old, kept, ok := splitMessagesForCompaction(h, 2)
		if !ok || len(old) != 2 || len(kept) != 1 || kept[0].Role != llm.RoleAssistant {
			t.Fatalf("system-start tail: old=%+v kept=%+v ok=%v", old, kept, ok)
		}
	})
	t.Run("extension consuming all history falls back to summarize all", func(t *testing.T) {
		h := []llm.Message{call("t1"), tool("t1"), u("U2")}
		old, kept, ok := splitMessagesForCompaction(h, 2)
		if !ok || len(old) != 3 || len(kept) != 0 {
			t.Fatalf("fallback: old=%d kept=%d ok=%v", len(old), len(kept), ok)
		}
	})
	t.Run("incomplete tool pairing keeps only a later safe suffix", func(t *testing.T) {
		h := []llm.Message{u("U1"), a("A1"), u("U2"), call("t1", "t2"), tool("t1"), u("U3")}
		old, kept, ok := splitMessagesForCompaction(h, 4)
		if !ok || len(kept) != 1 || kept[0].Role != llm.RoleUser || kept[0].Content != "U3" || len(old) != 5 {
			t.Fatalf("incomplete pairing should shrink tail to [U3]: old=%+v kept=%+v ok=%v", old, kept, ok)
		}
	})
}
