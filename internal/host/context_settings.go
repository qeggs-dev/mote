package host

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/qeggs-dev/mote/internal/agent"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
)

const maxContextLimitTokens = 4_000_000

// modelContextProfile stores only fields explicitly configured for one model;
// nil means that field falls back to env/default resolution. A non-nil zero
// compact_after_tokens explicitly requests the automatic 75% threshold.
type modelContextProfile struct {
	ContextLimitTokens *int  `json:"context_limit_tokens,omitempty"`
	CompactAfterTokens *int  `json:"compact_after_tokens,omitempty"`
	KeepRecentMessages *int  `json:"keep_recent_messages,omitempty"`
	SendReasoning      *bool `json:"send_reasoning,omitempty"`
	Streaming          *bool `json:"streaming,omitempty"`
}

type modelContextProfiles map[string]modelContextProfile

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }

func cloneModelContextProfile(p modelContextProfile) modelContextProfile {
	out := modelContextProfile{}
	if p.ContextLimitTokens != nil {
		out.ContextLimitTokens = intPtr(*p.ContextLimitTokens)
	}
	if p.CompactAfterTokens != nil {
		out.CompactAfterTokens = intPtr(*p.CompactAfterTokens)
	}
	if p.KeepRecentMessages != nil {
		out.KeepRecentMessages = intPtr(*p.KeepRecentMessages)
	}
	if p.SendReasoning != nil {
		out.SendReasoning = boolPtr(*p.SendReasoning)
	}
	if p.Streaming != nil {
		out.Streaming = boolPtr(*p.Streaming)
	}
	return out
}

func decodeModelContextProfiles(raw string) (modelContextProfiles, error) {
	profiles := modelContextProfiles{}
	if strings.TrimSpace(raw) == "" {
		return profiles, nil
	}
	if err := json.Unmarshal([]byte(raw), &profiles); err != nil {
		return nil, fmt.Errorf("decode per-model context settings: %w", err)
	}
	if profiles == nil {
		profiles = modelContextProfiles{}
	}
	return profiles, nil
}

func (a *api) readModelContextProfiles(ctx context.Context) (modelContextProfiles, error) {
	raw, ok, err := a.store.GetSetting(ctx, store.SettingModelContextProfiles)
	if err != nil {
		return nil, err
	}
	if !ok {
		return modelContextProfiles{}, nil
	}
	profiles, err := decodeModelContextProfiles(raw)
	if err != nil {
		return nil, failure.Wrap(failure.DBCorrupt, err, "read per-model context settings")
	}
	return profiles, nil
}

func (a *api) writeModelContextProfiles(ctx context.Context, profiles modelContextProfiles) error {
	if profiles == nil {
		profiles = modelContextProfiles{}
	}
	data, err := json.Marshal(profiles)
	if err != nil {
		return failure.Wrap(failure.Internal, err, "encode per-model context settings")
	}
	return a.store.SetSetting(ctx, store.SettingModelContextProfiles, string(data))
}

func validateModelContextProfile(profile modelContextProfile) error {
	if profile.ContextLimitTokens != nil {
		v := *profile.ContextLimitTokens
		if v < 1 || v > maxContextLimitTokens {
			return fmt.Errorf("context_limit_tokens must be an integer between 1 and %d", maxContextLimitTokens)
		}
	}
	if profile.CompactAfterTokens != nil {
		v := *profile.CompactAfterTokens
		if v < 0 || v > maxContextLimitTokens {
			return fmt.Errorf("compact_after_tokens must be 0 or a positive integer up to %d", maxContextLimitTokens)
		}
	}
	if profile.KeepRecentMessages != nil {
		v := *profile.KeepRecentMessages
		if v < 0 || v > agent.MaxKeepRecentMessages {
			return fmt.Errorf("keep_recent_messages must be an integer between 0 and %d", agent.MaxKeepRecentMessages)
		}
	}
	return nil
}

func automaticCompactThreshold(limit int) int {
	threshold := limit * 3 / 4
	if threshold < 1 {
		threshold = 1
	}
	if threshold > limit {
		threshold = limit
	}
	return threshold
}

// resolveContextSettings applies per-model explicit fields first, then the
// existing env fallback for fields without an explicit value, then built-in
// defaults. A non-nil zero compact_after_tokens overrides env and selects 75%
// of the resolved context limit. When env supplied only a threshold larger than
// the default limit, that threshold also raises the env-derived limit (the
// compatibility behavior of the previous agent budget resolver).
func resolveContextSettings(profile modelContextProfile, env contextBudget) (contextBudget, error) {
	if err := validateModelContextProfile(profile); err != nil {
		return contextBudget{}, err
	}
	limit := agent.DefaultContextLimitTokens
	if env.ContextLimitTokens > 0 {
		limit = env.ContextLimitTokens
	} else if env.CompactAfterTokens > limit {
		limit = env.CompactAfterTokens
	}
	if profile.ContextLimitTokens != nil {
		limit = *profile.ContextLimitTokens
	}
	if limit < 1 || limit > maxContextLimitTokens {
		return contextBudget{}, fmt.Errorf("context_limit_tokens must be an integer between 1 and %d", maxContextLimitTokens)
	}
	threshold := 0
	switch {
	case profile.CompactAfterTokens != nil:
		if *profile.CompactAfterTokens == 0 {
			threshold = automaticCompactThreshold(limit)
		} else {
			threshold = *profile.CompactAfterTokens
		}
	case env.CompactAfterTokens > 0:
		threshold = env.CompactAfterTokens
	default:
		threshold = automaticCompactThreshold(limit)
	}
	if threshold > limit {
		return contextBudget{}, fmt.Errorf("compact_after_tokens (%d) must not exceed context_limit_tokens (%d)", threshold, limit)
	}
	keep := agent.DefaultKeepRecentMessages
	if profile.KeepRecentMessages != nil {
		keep = *profile.KeepRecentMessages
	}
	sendReasoning := false
	if profile.SendReasoning != nil {
		sendReasoning = *profile.SendReasoning
	}
	// Streaming is on by default for every model; an explicit false switches
	// the whole turn back to the non-streaming code path.
	streaming := true
	if profile.Streaming != nil {
		streaming = *profile.Streaming
	}
	return contextBudget{ContextLimitTokens: limit, CompactAfterTokens: threshold, KeepRecentMessages: keep, SendReasoning: sendReasoning, Streaming: streaming}, nil
}

func (a *api) effectiveContextForModel(ctx context.Context, model string) (contextBudget, error) {
	env, err := contextBudgetFromOS()
	if err != nil {
		return contextBudget{}, failure.New(failure.ConfigurationRequired, "invalid context budget environment: %v", err)
	}
	profiles, err := a.readModelContextProfiles(ctx)
	if err != nil {
		return contextBudget{}, err
	}
	budget, err := resolveContextSettings(profiles[model], env)
	if err != nil {
		return contextBudget{}, failure.New(failure.ConfigurationRequired, "invalid context settings for model %q: %v", model, err)
	}
	return budget, nil
}
