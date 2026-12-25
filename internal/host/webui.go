package host

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/qeggs-dev/mote/internal/auth"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/wire"
)

const (
	// maxWebUIURLLength bounds the complete browser link kept in memory.
	maxWebUIURLLength = 2048
	// maxWebUIBrowserKeyLength bounds the decoded ?key= value.
	maxWebUIBrowserKeyLength = 512
)

// validateWebUIURL accepts only the exact browser login link shape emitted by
// the built-in WebUI Client: http://127.0.0.1:<port>/?key=<non-empty key>.
// Anything else (other schemes, hosts, ports, paths, query parameters, URL
// credentials or fragments) is rejected so the Host never stores an arbitrary
// URL or leaks it to a later browser-facing redirect.
func validateWebUIURL(raw string) error {
	if raw == "" {
		return fmt.Errorf("url is required")
	}
	if len(raw) > maxWebUIURLLength {
		return fmt.Errorf("url exceeds %d bytes", maxWebUIURLLength)
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c <= 0x20 || c == 0x7f || c == '\\' {
			return fmt.Errorf("url contains whitespace, control characters or backslashes")
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("url is not valid")
	}
	// Require the literal lowercase scheme prefix: url.Parse lowercases the
	// parsed Scheme, but the stored string must remain the canonical form.
	if !strings.HasPrefix(raw, "http://") || u.Scheme != "http" {
		return fmt.Errorf("url scheme must be http")
	}
	if u.Opaque != "" || u.User != nil {
		return fmt.Errorf("url must not use opaque or credential components")
	}
	if u.Fragment != "" || strings.Contains(raw, "#") {
		return fmt.Errorf("url must not contain a fragment")
	}
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		return fmt.Errorf("url must include an explicit host and port")
	}
	if host != "127.0.0.1" {
		return fmt.Errorf("url host must be 127.0.0.1")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return fmt.Errorf("url port must be a canonical port number between 1 and 65535")
	}
	if u.Path != "/" || (u.RawPath != "" && u.RawPath != "/") {
		return fmt.Errorf("url path must be /")
	}
	if u.RawQuery == "" {
		return fmt.Errorf("url must include a non-empty key query parameter")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return fmt.Errorf("url query is not valid")
	}
	if len(q) != 1 {
		return fmt.Errorf("url must only carry the key query parameter")
	}
	keys, ok := q["key"]
	if !ok || len(keys) != 1 {
		return fmt.Errorf("url must include exactly one key query parameter")
	}
	key := keys[0]
	if key == "" {
		return fmt.Errorf("url key query parameter must not be empty")
	}
	if len(key) > maxWebUIBrowserKeyLength {
		return fmt.Errorf("url key query parameter exceeds %d bytes", maxWebUIBrowserKeyLength)
	}
	for i := 0; i < len(key); i++ {
		if c := key[i]; c <= 0x20 || c == 0x7f {
			return fmt.Errorf("url key query parameter contains whitespace or control characters")
		}
	}
	return nil
}

// currentWebUIURL returns the currently registered browser URL (empty when no
// WebUI Client has registered one for this Host instance).
func (a *api) currentWebUIURL() string {
	a.webuiMu.RLock()
	defer a.webuiMu.RUnlock()
	return a.webuiURL
}

// handleGetWebUI reports the current in-memory WebUI link. It never persists
// the link and never reveals any other secret.
func (a *api) handleGetWebUI(w http.ResponseWriter, _ *http.Request) {
	u := a.currentWebUIURL()
	writeJSON(w, http.StatusOK, wire.WebUIResponse{Available: u != "", URL: u})
}

// handlePutWebUI registers or replaces the current WebUI browser link after
// strict validation. The previous link simply becomes unreachable; the Host
// keeps no history.
func (a *api) handlePutWebUI(w http.ResponseWriter, r *http.Request) {
	var in wire.WebUIURLRequest
	if err := decodeJSON(r, &in); err != nil {
		writeFailure(w, err)
		return
	}
	if err := validateWebUIURL(in.URL); err != nil {
		writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid WebUI url: %v", err))
		return
	}
	a.webuiMu.Lock()
	a.webuiURL = in.URL
	a.webuiMu.Unlock()
	writeJSON(w, http.StatusOK, wire.WebUIResponse{Available: true, URL: in.URL})
}

// handleDeleteWebUI clears the registration only when the caller presents the
// exact URL that is currently registered (compare-and-delete). A WebUI Client
// shutting down therefore cannot remove a newer WebUI that already replaced
// its link. Mismatches are a successful no-op that reports the current state.
func (a *api) handleDeleteWebUI(w http.ResponseWriter, r *http.Request) {
	var in wire.WebUIURLRequest
	if err := decodeJSON(r, &in); err != nil {
		writeFailure(w, err)
		return
	}
	if err := validateWebUIURL(in.URL); err != nil {
		writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid WebUI url: %v", err))
		return
	}
	a.webuiMu.Lock()
	if a.webuiURL != "" && auth.Equal(a.webuiURL, in.URL) {
		a.webuiURL = ""
	}
	u := a.webuiURL
	a.webuiMu.Unlock()
	writeJSON(w, http.StatusOK, wire.WebUIResponse{Available: u != "", URL: u})
}
