package apiclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

func TestProviderMethodsUseContractRoutes(t *testing.T) {
	type seenRequest struct {
		method      string
		path        string
		auth        string
		protocol    string
		contentType string
		body        string
	}
	var mu sync.Mutex
	var seen []seenRequest
	active := wire.LLMProvider{
		ID: "p_1", Name: "Alpha", Protocol: "openai", BaseURL: "https://a.test/v1",
		Model: "m", APIKeySet: true, ReasoningEffort: "high", Active: true,
	}
	other := wire.LLMProvider{
		ID: "p_2", Name: "Beta", Protocol: "anthropic", BaseURL: "https://b.test/v1",
		Model: "m2", ReasoningEffort: "low",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, seenRequest{
			method: r.Method, path: r.URL.Path, auth: r.Header.Get("Authorization"),
			protocol: r.Header.Get(wire.ProtocolHeader), contentType: r.Header.Get("Content-Type"), body: string(body),
		})
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get(wire.ProtocolHeader) != version.Current.String() {
			w.WriteHeader(http.StatusUnauthorized)
			_ = failure.WriteJSON(w, failure.New(failure.Unauthorized, "bad credentials"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/providers":
			_ = json.NewEncoder(w).Encode(wire.ProviderListResponse{Providers: []wire.LLMProvider{active, other}, ActiveProviderID: active.ID})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/providers":
			var in wire.ProviderRequest
			if err := json.Unmarshal(body, &in); err != nil {
				t.Errorf("create body decode: %v", err)
			}
			if in.Name == "conflict" {
				w.WriteHeader(http.StatusConflict)
				_ = failure.WriteJSON(w, failure.New(failure.Conflict, "provider name is already in use"))
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(wire.ProviderResponse{Provider: active, Providers: []wire.LLMProvider{active}, ActiveProviderID: active.ID})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/providers/p_1":
			if !strings.Contains(string(body), "Alpha Renamed") {
				t.Errorf("update body = %s", body)
			}
			_ = json.NewEncoder(w).Encode(wire.ProviderResponse{Provider: active, Providers: []wire.LLMProvider{active, other}, ActiveProviderID: active.ID})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/providers/p_1":
			_ = json.NewEncoder(w).Encode(wire.ProviderListResponse{Providers: []wire.LLMProvider{other}, ActiveProviderID: other.ID})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/providers/p_1/activate":
			_ = json.NewEncoder(w).Encode(wire.ProviderResponse{Provider: active, Providers: []wire.LLMProvider{active, other}, ActiveProviderID: active.ID})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	take := func() seenRequest {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if len(seen) == 0 {
			t.Fatal("no request reached the fake host")
		}
		return seen[len(seen)-1]
	}
	checkCommon := func(got seenRequest, method, path string) {
		t.Helper()
		if got.method != method || got.path != path {
			t.Fatalf("request = %s %s, want %s %s", got.method, got.path, method, path)
		}
		if got.auth != "Bearer tok" || got.protocol != version.Current.String() {
			t.Fatalf("request auth=%q protocol=%q", got.auth, got.protocol)
		}
	}

	c := New(srv.URL, "tok")
	ctx := context.Background()
	list, err := c.ListProviders(ctx)
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	if len(list.Providers) != 2 || list.ActiveProviderID != "p_1" || list.Providers[0].ID != "p_1" ||
		list.Providers[0].Active != true || list.Providers[1].ID != "p_2" || list.Providers[1].Active {
		t.Fatalf("ListProviders = %+v", list)
	}
	got := take()
	checkCommon(got, http.MethodGet, "/api/v1/providers")
	if got.body != "" {
		t.Fatalf("GET providers body = %q, want empty", got.body)
	}

	createReq := wire.ProviderRequest{
		Name: "Alpha", Protocol: "openai", BaseURL: "https://a.test/v1", Model: "m",
		APIKey: "sk-create-secret", ReasoningEffort: "high", Activate: true,
	}
	created, err := c.CreateProvider(ctx, createReq)
	if err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}
	if created.Provider.ID != "p_1" || created.Provider.Name != "Alpha" || created.ActiveProviderID != "p_1" ||
		len(created.Providers) != 1 || !created.Provider.Active {
		t.Fatalf("CreateProvider = %+v", created)
	}
	got = take()
	checkCommon(got, http.MethodPost, "/api/v1/providers")
	if got.contentType != "application/json" {
		t.Fatalf("create content-type = %q", got.contentType)
	}
	var gotCreate wire.ProviderRequest
	if err := json.Unmarshal([]byte(got.body), &gotCreate); err != nil {
		t.Fatalf("decode create request body: %v", err)
	}
	if gotCreate != createReq {
		t.Fatalf("create request body = %+v, want %+v", gotCreate, createReq)
	}

	updateReq := wire.ProviderRequest{
		Name: "Alpha Renamed", Protocol: "anthropic", BaseURL: "https://b.test/v1", Model: "m2",
		APIKey: "sk-update-secret", ClearAPIKey: true, ReasoningEffort: "low", Activate: true,
	}
	updated, err := c.UpdateProvider(ctx, "p_1", updateReq)
	if err != nil {
		t.Fatalf("UpdateProvider: %v", err)
	}
	if updated.Provider.ID != "p_1" || updated.ActiveProviderID != "p_1" {
		t.Fatalf("UpdateProvider = %+v", updated)
	}
	got = take()
	checkCommon(got, http.MethodPut, "/api/v1/providers/p_1")
	if got.contentType != "application/json" {
		t.Fatalf("update content-type = %q", got.contentType)
	}
	var gotUpdate wire.ProviderRequest
	if err := json.Unmarshal([]byte(got.body), &gotUpdate); err != nil {
		t.Fatalf("decode update request body: %v", err)
	}
	if gotUpdate != updateReq {
		t.Fatalf("update request body = %+v, want %+v", gotUpdate, updateReq)
	}

	deleted, err := c.DeleteProvider(ctx, "p_1")
	if err != nil {
		t.Fatalf("DeleteProvider: %v", err)
	}
	if len(deleted.Providers) != 1 || deleted.Providers[0].ID != "p_2" || deleted.ActiveProviderID != "p_2" {
		t.Fatalf("DeleteProvider = %+v", deleted)
	}
	got = take()
	checkCommon(got, http.MethodDelete, "/api/v1/providers/p_1")
	if got.body != "" {
		t.Fatalf("DELETE provider body = %q, want empty", got.body)
	}

	activated, err := c.ActivateProvider(ctx, "p_1")
	if err != nil {
		t.Fatalf("ActivateProvider: %v", err)
	}
	if activated.Provider.ID != "p_1" || !activated.Provider.Active || activated.ActiveProviderID != "p_1" {
		t.Fatalf("ActivateProvider = %+v", activated)
	}
	got = take()
	checkCommon(got, http.MethodPost, "/api/v1/providers/p_1/activate")
	if got.body != "" {
		t.Fatalf("activate body = %q, want empty", got.body)
	}

	// A host failure envelope is surfaced with its stable failure code.
	_, err = c.CreateProvider(ctx, wire.ProviderRequest{Name: "conflict"})
	if failure.CodeOf(err) != failure.Conflict {
		t.Fatalf("conflict error = %v (code %s), want CONFLICT", err, failure.CodeOf(err))
	}
}
