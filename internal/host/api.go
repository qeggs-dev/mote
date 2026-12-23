package host

import (
	"encoding/json"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/qeggs-dev/mote/internal/auth"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

type api struct {
	token        string
	store        *store.Store
	startedAt    time.Time
	shutdownCh   chan struct{}
	shutdownOnce sync.Once
}

func newAPI(st *store.Store, token string, startedAt time.Time) *api {
	return &api{token: token, store: st, startedAt: startedAt, shutdownCh: make(chan struct{})}
}

func (a *api) requestShutdown() {
	a.shutdownOnce.Do(func() { close(a.shutdownCh) })
}

// Handler returns the complete Host HTTP API. /version is public; every
// other endpoint requires a bearer token and a compatible protocol header.
func (a *api) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set(wire.ProtocolHeader, version.Current.String())
		switch r.URL.Path {
		case "/version":
			if r.Method != http.MethodGet {
				methodNotAllowed(w, http.MethodGet)
				return
			}
			a.handleVersion(w)
		case "/api/v1/status":
			if r.Method != http.MethodGet {
				methodNotAllowed(w, http.MethodGet)
				return
			}
			a.protect(a.handleStatus).ServeHTTP(w, r)
		case "/api/v1/shutdown":
			if r.Method != http.MethodPost {
				methodNotAllowed(w, http.MethodPost)
				return
			}
			a.protect(a.handleShutdown).ServeHTTP(w, r)
		default:
			writeError(w, http.StatusNotFound, failure.New(failure.NotFound, "no such endpoint: %s", r.URL.Path))
		}
	})
}

func methodNotAllowed(w http.ResponseWriter, allowed string) {
	w.Header().Set("Allow", allowed)
	writeError(w, http.StatusMethodNotAllowed, failure.New(failure.MethodNotAllowed, "method not allowed; use %s", allowed))
}

func (a *api) protect(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := auth.ParseBearer(r.Header.Get("Authorization"))
		if !ok || !auth.Equal(token, a.token) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, failure.New(failure.Unauthorized, "missing or invalid bearer token"))
			return
		}
		hdr := r.Header.Get(wire.ProtocolHeader)
		if hdr == "" {
			writeError(w, http.StatusBadRequest, failure.New(failure.ProtocolIncompatible, "%s header is required", wire.ProtocolHeader))
			return
		}
		client, err := version.ParseProtocol(hdr)
		if err != nil {
			writeError(w, http.StatusBadRequest, failure.New(failure.ProtocolIncompatible, "invalid %s: %v", wire.ProtocolHeader, err))
			return
		}
		if err := version.Compatible(version.Current, client); err != nil {
			writeError(w, http.StatusUpgradeRequired, failure.New(failure.ProtocolIncompatible, "%v", err))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *api) handleVersion(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, wire.VersionResponse{Version: version.App, Protocol: version.Current})
}

func (a *api) handleStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, wire.StatusResponse{
		Status:        "ok",
		PID:           os.Getpid(),
		StartedAt:     a.startedAt.Format(time.RFC3339),
		Version:       version.App,
		Protocol:      version.Current,
		SchemaVersion: a.store.SchemaVersion(),
	})
}

func (a *api) handleShutdown(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusAccepted, wire.ShutdownResponse{Status: "shutting_down"})
	a.requestShutdown()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = failure.WriteJSON(w, err)
}
