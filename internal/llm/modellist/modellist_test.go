package modellist

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCleanSortsDedupesTrimsAndRedacts(t *testing.T) {
	got := Clean([]string{" zeta ", "alpha", "", "alpha", "sk-secret-id", "beta"}, "sk-secret-id")
	want := []string{"[REDACTED]", "alpha", "beta", "zeta"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("Clean = %v, want %v", got, want)
	}
	if empty := Clean([]string{"", "   "}); len(empty) != 0 || empty == nil {
		t.Fatalf("Clean(empty) = %#v, want non-nil empty slice", empty)
	}
}

func TestFetchReturnsRedactedHTTPError(t *testing.T) {
	const secret = "sk-fetch-secret-123"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("denied for " + secret))
	}))
	defer srv.Close()
	_, err := Fetch(context.Background(), nil, srv.URL, map[string]string{"x-test-key": secret}, secret)
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusForbidden {
		t.Fatalf("Fetch err = %v, want HTTPError 403", err)
	}
	if strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("Fetch error not redacted: %v", err)
	}
}

func TestFetchUsesSuppliedHeadersAndRejectsRedirects(t *testing.T) {
	const secret = "sk-redirect-secret-456"
	var secondHits int32
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&secondHits, 1)
		_, _ = w.Write([]byte("should not be reached"))
	}))
	defer second.Close()
	var gotHeader string
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("x-api-key")
		http.Redirect(w, r, second.URL+"/steal", http.StatusFound)
	}))
	defer first.Close()
	_, err := Fetch(context.Background(), nil, first.URL, map[string]string{"x-api-key": secret}, secret)
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusFound {
		t.Fatalf("redirect err = %v, want HTTPError 302 (redirect not followed)", err)
	}
	if gotHeader != secret {
		t.Errorf("first request x-api-key = %q, want supplied secret", gotHeader)
	}
	if atomic.LoadInt32(&secondHits) != 0 {
		t.Fatal("redirect target was reached; credentials could have been replayed")
	}
}
