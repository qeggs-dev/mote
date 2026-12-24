package anthropic

import "github.com/qeggs-dev/mote/internal/llm"

type promptTokensDetails struct {
	CachedTokens int `json:"cached_tokens"`
}

type cacheCreationUsage struct {
	Ephemeral5mInputTokens int `json:"ephemeral_5m_input_tokens"`
	Ephemeral1hInputTokens int `json:"ephemeral_1h_input_tokens"`
}

// apiUsage captures the Anthropic usage shape and a few common compatible
// shapes. Anthropic input_tokens excludes tokens served from or written to the
// prompt cache, so those counts are added back into the effective prompt size.
type apiUsage struct {
	InputTokens              int                  `json:"input_tokens"`
	OutputTokens             int                  `json:"output_tokens"`
	CacheReadInputTokens     int                  `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int                  `json:"cache_creation_input_tokens"`
	CacheCreation            *cacheCreationUsage  `json:"cache_creation"`
	PromptTokens             int                  `json:"prompt_tokens"`
	CompletionTokens         int                  `json:"completion_tokens"`
	TotalTokens              int                  `json:"total_tokens"`
	PromptCacheHitTokens     int                  `json:"prompt_cache_hit_tokens"`
	PromptTokensDetails      *promptTokensDetails `json:"prompt_tokens_details"`
}

func (u apiUsage) llmUsage() llm.Usage {
	cacheCreation := u.CacheCreationInputTokens
	if cacheCreation == 0 && u.CacheCreation != nil {
		cacheCreation = u.CacheCreation.Ephemeral5mInputTokens + u.CacheCreation.Ephemeral1hInputTokens
	}
	anthropicShape := u.InputTokens != 0 || u.OutputTokens != 0 ||
		u.CacheReadInputTokens != 0 || u.CacheCreationInputTokens != 0 || u.CacheCreation != nil
	if anthropicShape {
		cacheRead := u.CacheReadInputTokens
		if cacheRead == 0 && u.PromptTokensDetails != nil {
			cacheRead = u.PromptTokensDetails.CachedTokens
		}
		prompt := u.InputTokens + cacheRead + cacheCreation
		completion := u.OutputTokens
		total := prompt + completion
		if total == 0 && u.TotalTokens > 0 {
			total = u.TotalTokens
		}
		return llm.Usage{
			PromptTokens:     prompt,
			CompletionTokens: completion,
			TotalTokens:      total,
			CacheHitTokens:   cacheRead,
		}
	}

	cacheHit := u.PromptCacheHitTokens
	if cacheHit == 0 && u.PromptTokensDetails != nil {
		cacheHit = u.PromptTokensDetails.CachedTokens
	}
	total := u.TotalTokens
	if total == 0 {
		total = u.PromptTokens + u.CompletionTokens
	}
	return llm.Usage{
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
		TotalTokens:      total,
		CacheHitTokens:   cacheHit,
	}
}
