package agent

import (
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
