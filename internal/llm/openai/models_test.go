package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestListModelsTrailingSlashAndBearer(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path == "/custom/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"model-b"},{"id":"model-a"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	got, err := ListModels(context.Background(), Config{BaseURL: srv.URL + "/custom/v1///", APIKey: "sk-direct-test"})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/custom/v1/models" || gotAuth != "Bearer sk-direct-test" {
		t.Fatalf("path=%q auth=%q", gotPath, gotAuth)
	}
	if strings.Join(got, ",") != "model-a,model-b" {
		t.Fatalf("models = %v", got)
	}
	if _, err := ListModels(context.Background(), Config{}); err == nil {
		t.Fatal("empty base URL should fail")
	}
}
