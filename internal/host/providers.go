package host

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/wire"
)

const (
	// settingLLMProviders stores the JSON array of full provider profiles. It is
	// the source of truth for LLM endpoints; the legacy llm.* settings below are
	// kept as a mirror of the active provider for old callers and downgrades.
	settingLLMProviders        = "llm.providers"
	settingLLMActiveProviderID = "llm.active_provider_id"

	defaultProviderID    = "default"
	defaultProviderName  = "Default"
	maxProviderNameRunes = 80
)

// providerProfile is the persisted, unredacted form of one provider profile.
// APIKey is stored only in the Host database and is never serialized back to
// clients (wire.LLMProvider reports only APIKeySet).
type providerProfile struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Protocol        string `json:"protocol"`
	BaseURL         string `json:"base_url"`
	Model           string `json:"model"`
	APIKey          string `json:"api_key"`
	ReasoningEffort string `json:"reasoning_effort"`
}

// providerState is the complete persisted provider selection.
type providerState struct {
	Providers []providerProfile
	ActiveID  string
}

// readProviderState loads (and, for legacy settings, lazily migrates) the
// provider state under the provider mutex.
func (a *api) readProviderState(ctx context.Context) (providerState, error) {
	a.providerMu.Lock()
	defer a.providerMu.Unlock()
	return a.loadProviderStateLocked(ctx)
}

// loadProviderStateLocked reads providers and the active id. When no provider
// is stored yet and legacy llm.base_url / llm.model contain a configuration,
// it migrates that configuration to the reserved id "default". An empty old
// configuration creates nothing. Callers must hold providerMu.
func (a *api) loadProviderStateLocked(ctx context.Context) (providerState, error) {
	raw, ok, err := a.store.GetSetting(ctx, settingLLMProviders)
	if err != nil {
		return providerState{}, err
	}
	var providers []providerProfile
	if ok && strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &providers); err != nil {
			return providerState{}, failure.Wrap(failure.Internal, err, "stored llm.providers is invalid")
		}
		if providers == nil {
			providers = []providerProfile{}
		}
	}
	activeID, _, err := a.store.GetSetting(ctx, settingLLMActiveProviderID)
	if err != nil {
		return providerState{}, err
	}
	if len(providers) > 0 {
		if providerIndex(providers, activeID) < 0 {
			// Repair a missing/stale selection to the first saved profile so
			// every stored provider remains reachable.
			activeID = providers[0].ID
			if err := a.store.SetSetting(ctx, settingLLMActiveProviderID, activeID); err != nil {
				return providerState{}, err
			}
			if err := a.writeLegacyMirrorLocked(ctx, providers, activeID); err != nil {
				return providerState{}, err
			}
		}
		return providerState{Providers: providers, ActiveID: activeID}, nil
	}

	base, _, err := a.store.GetSetting(ctx, store.SettingLLMBaseURL)
	if err != nil {
		return providerState{}, err
	}
	model, _, err := a.store.GetSetting(ctx, store.SettingLLMModel)
	if err != nil {
		return providerState{}, err
	}
	if strings.TrimSpace(base) == "" && strings.TrimSpace(model) == "" {
		if activeID != "" {
			if err := a.store.SetSetting(ctx, settingLLMActiveProviderID, ""); err != nil {
				return providerState{}, err
			}
		}
		return providerState{Providers: []providerProfile{}, ActiveID: ""}, nil
	}

	key, _, err := a.store.GetSetting(ctx, store.SettingLLMAPIKey)
	if err != nil {
		return providerState{}, err
	}
	protocol, _, err := a.store.GetSetting(ctx, store.SettingLLMProtocol)
	if err != nil {
		return providerState{}, err
	}
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	if protocol == "" {
		protocol = llmProtocolOpenAI
	}
	effort, _, err := a.store.GetSetting(ctx, store.SettingLLMReasoningEffort)
	if err != nil {
		return providerState{}, err
	}
	migrated := providerProfile{
		ID:              defaultProviderID,
		Name:            defaultProviderName,
		Protocol:        protocol,
		BaseURL:         base,
		Model:           model,
		APIKey:          key,
		ReasoningEffort: effort,
	}
	state := providerState{Providers: []providerProfile{migrated}, ActiveID: defaultProviderID}
	if err := a.saveProviderStateLocked(ctx, state); err != nil {
		return providerState{}, err
	}
	return state, nil
}

// saveProviderStateLocked writes the provider list, active id and the legacy
// llm.* mirror of the active profile in one place. Callers must hold providerMu.
func (a *api) saveProviderStateLocked(ctx context.Context, state providerState) error {
	if state.Providers == nil {
		state.Providers = []providerProfile{}
	}
	activeID := state.ActiveID
	if providerIndex(state.Providers, activeID) < 0 {
		if len(state.Providers) > 0 {
			activeID = state.Providers[0].ID
		} else {
			activeID = ""
		}
	}
	data, err := json.Marshal(state.Providers)
	if err != nil {
		return failure.Wrap(failure.Internal, err, "encode llm.providers")
	}
	if err := a.store.SetSetting(ctx, settingLLMProviders, string(data)); err != nil {
		return err
	}
	if err := a.store.SetSetting(ctx, settingLLMActiveProviderID, activeID); err != nil {
		return err
	}
	return a.writeLegacyMirrorLocked(ctx, state.Providers, activeID)
}

// writeLegacyMirrorLocked mirrors the active profile into the single-provider
// settings used by older releases. With no active profile every mirror field
// is cleared, so clearing all providers cannot re-trigger legacy migration.
func (a *api) writeLegacyMirrorLocked(ctx context.Context, providers []providerProfile, activeID string) error {
	base, model, key, protocol, effort := "", "", "", "", ""
	if idx := providerIndex(providers, activeID); idx >= 0 {
		p := providers[idx]
		base, model, key, protocol, effort = p.BaseURL, p.Model, p.APIKey, p.Protocol, p.ReasoningEffort
	}
	for _, kv := range []struct{ key, value string }{
		{store.SettingLLMBaseURL, base},
		{store.SettingLLMModel, model},
		{store.SettingLLMAPIKey, key},
		{store.SettingLLMProtocol, protocol},
		{store.SettingLLMReasoningEffort, effort},
	} {
		if err := a.store.SetSetting(ctx, kv.key, kv.value); err != nil {
			return err
		}
	}
	return nil
}

// providerIndex returns the index of id in providers, or -1.
func providerIndex(providers []providerProfile, id string) int {
	if id == "" {
		return -1
	}
	for i := range providers {
		if providers[i].ID == id {
			return i
		}
	}
	return -1
}

// redactProvider converts one persisted profile into its client-facing view.
func redactProvider(p providerProfile, activeID string) wire.LLMProvider {
	protocol := strings.ToLower(strings.TrimSpace(p.Protocol))
	if protocol == "" {
		protocol = llmProtocolOpenAI
	}
	return wire.LLMProvider{
		ID:              p.ID,
		Name:            p.Name,
		Protocol:        protocol,
		BaseURL:         p.BaseURL,
		Model:           p.Model,
		APIKeySet:       p.APIKey != "",
		ReasoningEffort: p.ReasoningEffort,
		Active:          p.ID == activeID,
	}
}

// redactProviderProfiles returns the full redacted list (never nil, so JSON
// responses carry [] rather than null for an empty list).
func redactProviderProfiles(state providerState) []wire.LLMProvider {
	out := make([]wire.LLMProvider, 0, len(state.Providers))
	for _, p := range state.Providers {
		out = append(out, redactProvider(p, state.ActiveID))
	}
	return out
}

func providerListResponseOf(state providerState) wire.ProviderListResponse {
	return wire.ProviderListResponse{
		Providers:        redactProviderProfiles(state),
		ActiveProviderID: state.ActiveID,
	}
}

func providerResponseOf(state providerState, p providerProfile) wire.ProviderResponse {
	return wire.ProviderResponse{
		Provider:         redactProvider(p, state.ActiveID),
		Providers:        redactProviderProfiles(state),
		ActiveProviderID: state.ActiveID,
	}
}

// newProviderID returns a fresh URL-safe id from crypto/rand. "default" is
// reserved for the migrated legacy profile; generated ids use the p_ prefix.
func newProviderID(providers []providerProfile) (string, error) {
	for attempt := 0; attempt < 16; attempt++ {
		var buf [16]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return "", failure.Wrap(failure.Internal, err, "generate provider id")
		}
		id := "p_" + hex.EncodeToString(buf[:])
		if providerIndex(providers, id) < 0 {
			return id, nil
		}
	}
	return "", failure.New(failure.Internal, "could not generate a unique provider id")
}

// validateProviderName trims and validates a provider name and enforces the
// case-insensitive uniqueness rule, excluding excludeID (the profile being
// renamed in place).
func validateProviderName(name string, providers []providerProfile, excludeID string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxProviderNameRunes {
		return "", failure.New(failure.BadRequest, "name must be 1-%d characters", maxProviderNameRunes)
	}
	for _, p := range providers {
		if p.ID == excludeID {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(p.Name), name) {
			return "", failure.New(failure.Conflict, "provider name %q is already in use", name)
		}
	}
	return name, nil
}

func normalizeProviderProtocol(raw string) (string, error) {
	protocol := strings.ToLower(strings.TrimSpace(raw))
	if protocol == "" {
		protocol = llmProtocolOpenAI
	}
	if !validLLMProtocol(protocol) {
		return "", failure.New(failure.BadRequest, "protocol must be openai, anthropic or gemini")
	}
	return protocol, nil
}

func validateProviderBaseURL(raw string) (string, error) {
	base := strings.TrimSpace(raw)
	if base == "" {
		return "", failure.New(failure.BadRequest, "base_url is required")
	}
	if !validLLMBaseURL(base) {
		return "", failure.New(failure.BadRequest, "base_url must be an http(s) URL with a host")
	}
	return base, nil
}

func validateProviderModel(raw string) (string, error) {
	model := strings.TrimSpace(raw)
	if model == "" {
		return "", failure.New(failure.BadRequest, "model is required")
	}
	return model, nil
}

func normalizeProviderEffort(raw string) (string, error) {
	effort := strings.ToLower(strings.TrimSpace(raw))
	if !validReasoningEffort(effort) {
		return "", failure.New(failure.BadRequest, "reasoning_effort must be empty, low, medium or high")
	}
	return effort, nil
}

// validateProviderRequest validates the common full-replacement payload used
// by provider create and update.
func validateProviderRequest(in wire.ProviderRequest, providers []providerProfile, excludeID string) (providerProfile, error) {
	name, err := validateProviderName(in.Name, providers, excludeID)
	if err != nil {
		return providerProfile{}, err
	}
	protocol, err := normalizeProviderProtocol(in.Protocol)
	if err != nil {
		return providerProfile{}, err
	}
	baseURL, err := validateProviderBaseURL(in.BaseURL)
	if err != nil {
		return providerProfile{}, err
	}
	model, err := validateProviderModel(in.Model)
	if err != nil {
		return providerProfile{}, err
	}
	effort, err := normalizeProviderEffort(in.ReasoningEffort)
	if err != nil {
		return providerProfile{}, err
	}
	return providerProfile{
		Name:            name,
		Protocol:        protocol,
		BaseURL:         baseURL,
		Model:           model,
		APIKey:          strings.TrimSpace(in.APIKey),
		ReasoningEffort: effort,
	}, nil
}

func (a *api) handleListProviders(w http.ResponseWriter, r *http.Request) {
	state, err := a.readProviderState(r.Context())
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, providerListResponseOf(state))
}

func (a *api) handleCreateProvider(w http.ResponseWriter, r *http.Request) {
	var in wire.ProviderRequest
	if err := decodeJSON(r, &in); err != nil {
		writeFailure(w, err)
		return
	}
	ctx := r.Context()
	a.providerMu.Lock()
	defer a.providerMu.Unlock()
	state, err := a.loadProviderStateLocked(ctx)
	if err != nil {
		writeFailure(w, err)
		return
	}
	p, err := validateProviderRequest(in, state.Providers, "")
	if err != nil {
		writeFailure(w, err)
		return
	}
	id, err := newProviderID(state.Providers)
	if err != nil {
		writeFailure(w, err)
		return
	}
	p.ID = id
	state.Providers = append(state.Providers, p)
	if state.ActiveID == "" || in.Activate {
		state.ActiveID = id
	}
	if err := a.saveProviderStateLocked(ctx, state); err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, providerResponseOf(state, p))
}

func (a *api) handleUpdateProvider(id string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in wire.ProviderRequest
		if err := decodeJSON(r, &in); err != nil {
			writeFailure(w, err)
			return
		}
		ctx := r.Context()
		a.providerMu.Lock()
		defer a.providerMu.Unlock()
		state, err := a.loadProviderStateLocked(ctx)
		if err != nil {
			writeFailure(w, err)
			return
		}
		idx := providerIndex(state.Providers, id)
		if idx < 0 {
			writeError(w, http.StatusNotFound, failure.New(failure.NotFound, "provider %q not found", id))
			return
		}
		existing := state.Providers[idx]
		updated, err := validateProviderRequest(in, state.Providers, id)
		if err != nil {
			writeFailure(w, err)
			return
		}
		updated.ID = existing.ID
		// Empty APIKey preserves the stored secret; ClearAPIKey clears it.
		// A non-empty APIKey always replaces the stored key.
		updated.APIKey = existing.APIKey
		if strings.TrimSpace(in.APIKey) != "" {
			updated.APIKey = strings.TrimSpace(in.APIKey)
		} else if in.ClearAPIKey {
			updated.APIKey = ""
		}
		// in.Activate is intentionally ignored on update.
		state.Providers[idx] = updated
		if err := a.saveProviderStateLocked(ctx, state); err != nil {
			writeFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, providerResponseOf(state, updated))
	}
}

func (a *api) handleDeleteProvider(id string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		a.providerMu.Lock()
		defer a.providerMu.Unlock()
		state, err := a.loadProviderStateLocked(ctx)
		if err != nil {
			writeFailure(w, err)
			return
		}
		idx := providerIndex(state.Providers, id)
		if idx < 0 {
			writeError(w, http.StatusNotFound, failure.New(failure.NotFound, "provider %q not found", id))
			return
		}
		remaining := make([]providerProfile, 0, len(state.Providers)-1)
		remaining = append(remaining, state.Providers[:idx]...)
		remaining = append(remaining, state.Providers[idx+1:]...)
		state.Providers = remaining
		if state.ActiveID == id {
			if len(state.Providers) > 0 {
				state.ActiveID = state.Providers[0].ID
			} else {
				state.ActiveID = ""
			}
		}
		if err := a.saveProviderStateLocked(ctx, state); err != nil {
			writeFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, providerListResponseOf(state))
	}
}

func (a *api) handleActivateProvider(id string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		a.providerMu.Lock()
		defer a.providerMu.Unlock()
		state, err := a.loadProviderStateLocked(ctx)
		if err != nil {
			writeFailure(w, err)
			return
		}
		idx := providerIndex(state.Providers, id)
		if idx < 0 {
			writeError(w, http.StatusNotFound, failure.New(failure.NotFound, "provider %q not found", id))
			return
		}
		state.ActiveID = id
		if err := a.saveProviderStateLocked(ctx, state); err != nil {
			writeFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, providerResponseOf(state, state.Providers[idx]))
	}
}

// applyConfigUpdateToProviders implements the legacy PUT /api/v1/config
// provider semantics: update the active profile in place, or create and
// activate the reserved "default" profile when none exists. Protocol and
// reasoning effort validation happens here so callers can apply the update
// only after every other config field has also passed validation.
func (a *api) applyConfigUpdateToProviders(ctx context.Context, in wire.ConfigUpdateRequest) error {
	a.providerMu.Lock()
	defer a.providerMu.Unlock()
	state, err := a.loadProviderStateLocked(ctx)
	if err != nil {
		return err
	}
	idx := providerIndex(state.Providers, state.ActiveID)

	protocol := ""
	effort := ""
	if idx >= 0 {
		protocol = state.Providers[idx].Protocol
		effort = state.Providers[idx].ReasoningEffort
	}
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	if protocol == "" {
		protocol = llmProtocolOpenAI
	}
	if p := strings.ToLower(strings.TrimSpace(in.Protocol)); p != "" {
		if !validLLMProtocol(p) {
			return failure.New(failure.BadRequest, "protocol must be openai, anthropic or gemini")
		}
		protocol = p
	}
	effortChanged := false
	if in.ReasoningEffort != nil {
		candidate := strings.ToLower(strings.TrimSpace(*in.ReasoningEffort))
		if !validReasoningEffort(candidate) {
			return failure.New(failure.BadRequest, "reasoning_effort must be empty, low, medium or high")
		}
		effort = candidate
		effortChanged = true
	}

	if idx < 0 {
		name := defaultProviderName
		if in.ProviderName != nil {
			candidate := strings.TrimSpace(*in.ProviderName)
			if candidate != "" {
				validated, err := validateProviderName(candidate, state.Providers, "")
				if err != nil {
					return err
				}
				name = validated
			}
		}
		created := providerProfile{
			ID:              defaultProviderID,
			Name:            name,
			Protocol:        protocol,
			BaseURL:         in.BaseURL,
			Model:           in.Model,
			APIKey:          in.APIKey,
			ReasoningEffort: effort,
		}
		state.Providers = append(state.Providers, created)
		state.ActiveID = created.ID
		return a.saveProviderStateLocked(ctx, state)
	}

	updated := state.Providers[idx]
	updated.Protocol = protocol
	updated.BaseURL = in.BaseURL
	updated.Model = in.Model
	if in.APIKey != "" {
		updated.APIKey = in.APIKey
	}
	if effortChanged {
		updated.ReasoningEffort = effort
	}
	if in.ProviderName != nil {
		name, err := validateProviderName(*in.ProviderName, state.Providers, updated.ID)
		if err != nil {
			return err
		}
		updated.Name = name
	}
	state.Providers[idx] = updated
	return a.saveProviderStateLocked(ctx, state)
}
