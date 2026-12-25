package gemini

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestListModelsBaseURLRules(t *testing.T) {
	for _, tc := range []struct {
		base     string
		wantPath string
	}{
		{"", "/v1beta/models"},
		{"/v1beta", "/v1beta/models"},
		{"/v1", "/v1/models"},
	} {
		var gotPath, gotKey, gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotKey = r.Header.Get("x-goog-api-key")
			gotAuth = r.Header.Get("Authorization")
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-x"}]}`))
		}))
		got, err := ListModels(context.Background(), Config{BaseURL: srv.URL + tc.base + "/", APIKey: "AIza-direct-test"})
		srv.Close()
		if err != nil {
			t.Fatalf("base %q: %v", tc.base, err)
		}
		if gotPath != tc.wantPath {
			t.Errorf("base %q: path = %q, want %q", tc.base, gotPath, tc.wantPath)
		}
		if gotKey != "AIza-direct-test" || gotAuth != "" {
			t.Errorf("base %q: key header = %q, authorization = %q", tc.base, gotKey, gotAuth)
		}
		if strings.Join(got, ",") != "gemini-x" {
			t.Errorf("base %q: models = %v", tc.base, got)
		}
	}
}
