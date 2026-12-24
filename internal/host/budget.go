package host

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	envContextLimitTokens = "MOTE_CONTEXT_LIMIT_TOKENS"
	envCompactAfterTokens = "MOTE_COMPACT_AFTER_TOKENS"
)

type contextBudget struct {
	ContextLimitTokens int
	CompactAfterTokens int
	KeepRecentMessages int
	SendReasoning      bool
	Streaming          bool
}

// contextBudgetFromEnv reads optional positive-integer overrides. Empty or
// unset values mean "use the agent defaults". Invalid values are configuration
// errors rather than silently ignored overrides.
func contextBudgetFromEnv(lookup func(string) (string, bool)) (contextBudget, error) {
	read := func(name string) (int, error) {
		raw, ok := lookup(name)
		if !ok || strings.TrimSpace(raw) == "" {
			return 0, nil
		}
		value := strings.TrimSpace(raw)
		n, err := strconv.Atoi(value)
		if err != nil || n <= 0 || n > maxContextLimitTokens {
			return 0, fmt.Errorf("invalid %s=%q: must be a positive integer up to %d", name, raw, maxContextLimitTokens)
		}
		return n, nil
	}
	limit, err := read(envContextLimitTokens)
	if err != nil {
		return contextBudget{}, err
	}
	after, err := read(envCompactAfterTokens)
	if err != nil {
		return contextBudget{}, err
	}
	if limit > 0 && after > 0 && after > limit {
		return contextBudget{}, fmt.Errorf("invalid %s=%d: must not exceed %s=%d", envCompactAfterTokens, after, envContextLimitTokens, limit)
	}
	return contextBudget{ContextLimitTokens: limit, CompactAfterTokens: after}, nil
}

func contextBudgetFromOS() (contextBudget, error) {
	return contextBudgetFromEnv(os.LookupEnv)
}

// contextBudgetFromMap is a tiny adapter for tests and alternate env sources.
func contextBudgetFromMap(env map[string]string) (contextBudget, error) {
	return contextBudgetFromEnv(func(key string) (string, bool) {
		value, ok := env[key]
		return value, ok
	})
}
