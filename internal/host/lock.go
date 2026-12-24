package host

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/tasks"
	"github.com/qeggs-dev/mote/internal/wire"
)

func newLockedAPI(dbPath, token string, startedAt time.Time) *api {
	a := newAPIWithWorkdir(nil, token, startedAt, ".")
	if abs, err := filepath.Abs(dbPath); err == nil {
		dbPath = abs
	}
	a.dbPath = dbPath
	a.locked = true
	return a
}

// shutdownStorage closes the open database and, when a Host password is set,
// re-encrypts the database file before the process exits. A locked Host is
// already encrypted and has no open store, so this is a no-op for it.
func (a *api) shutdownStorage() error {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	// Cancel every queued/running background task before the database closes so
	// no task outlives the Host or writes to a closed store.
	a.shutdownTaskPool()
	if a.store == nil {
		return nil
	}
	st := a.store
	a.store = nil
	if err := st.Close(); err != nil {
		return err
	}
	if a.passwordSet && a.password != "" {
		if err := store.EncryptDatabaseFile(a.dbPath, a.password); err != nil {
			return failure.Wrap(failure.Internal, err, "encrypt database on shutdown")
		}
	}
	return nil
}

func (a *api) handlePasswordUpdate(w http.ResponseWriter, r *http.Request) {
	var in wire.PasswordUpdateRequest
	if err := decodeJSON(r, &in); err != nil {
		writeFailure(w, err)
		return
	}
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if a.locked {
		writeError(w, http.StatusLocked, failure.New(failure.Locked, "host is locked; unlock first"))
		return
	}
	if a.passwordSet {
		if subtle.ConstantTimeCompare([]byte(in.CurrentPassword), []byte(a.password)) != 1 {
			writeError(w, http.StatusUnauthorized, failure.New(failure.Unauthorized, "invalid current password"))
			return
		}
	}
	if len(in.NewPassword) > 512 {
		writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "new_password must be at most 512 bytes"))
		return
	}
	if in.NewPassword == "" {
		if !a.passwordSet {
			writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "no password is set"))
			return
		}
		a.password = ""
		a.passwordSet = false
		writeJSON(w, http.StatusOK, wire.PasswordResponse{PasswordSet: false})
		return
	}
	a.password = in.NewPassword
	a.passwordSet = true
	writeJSON(w, http.StatusOK, wire.PasswordResponse{PasswordSet: true})
}

func (a *api) handleLock(w http.ResponseWriter, r *http.Request) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if a.locked {
		writeJSON(w, http.StatusOK, wire.LockResponse{Locked: true})
		return
	}
	if !a.passwordSet || a.password == "" {
		writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "set a password before locking the host"))
		return
	}
	if a.store == nil {
		writeError(w, http.StatusInternalServerError, failure.New(failure.Internal, "database is not open"))
		return
	}
	password := a.password
	path := a.dbPath
	st := a.store
	a.store = nil
	if err := st.Close(); err != nil {
		// Try to restore the open store so the Host remains usable.
		if reopened, openErr := store.Open(path); openErr == nil {
			a.store = reopened
		}
		writeFailure(w, failure.Wrap(failure.Internal, err, "close database for locking"))
		return
	}
	if err := store.EncryptDatabaseFile(path, password); err != nil {
		if reopened, openErr := store.Open(path); openErr == nil {
			a.store = reopened
		}
		writeFailure(w, failure.Wrap(failure.Internal, err, "encrypt database for lock"))
		return
	}
	a.locked = true
	a.password = ""
	// Locking drops in-memory task state together with the closed store: queued
	// and running tasks are cancelled and the pool is recreated on unlock.
	a.shutdownTaskPool()
	a.pool = nil
	writeJSON(w, http.StatusOK, wire.LockResponse{Locked: true})
}

func (a *api) handleUnlock(w http.ResponseWriter, r *http.Request) {
	var in wire.UnlockRequest
	if err := decodeJSON(r, &in); err != nil {
		writeFailure(w, err)
		return
	}
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if !a.locked {
		writeJSON(w, http.StatusOK, wire.UnlockResponse{Locked: false})
		return
	}
	if in.Password == "" {
		writeError(w, http.StatusUnauthorized, failure.New(failure.Unauthorized, "invalid password"))
		return
	}
	if err := store.DecryptDatabaseFile(a.dbPath, in.Password); err != nil {
		if errors.Is(err, store.ErrInvalidPassword) {
			writeError(w, http.StatusUnauthorized, failure.New(failure.Unauthorized, "invalid password"))
			return
		}
		writeFailure(w, failure.Wrap(failure.Internal, err, "decrypt database"))
		return
	}
	st, err := store.Open(a.dbPath)
	if err != nil {
		// Put the database back into its encrypted state if it cannot be opened.
		_ = store.EncryptDatabaseFile(a.dbPath, in.Password)
		writeFailure(w, err)
		return
	}
	a.store = st
	a.locked = false
	a.password = in.Password
	a.passwordSet = true
	if a.pool == nil {
		a.pool = tasks.New(a.poolOptions)
	}
	a.applyWorkspaceOnStoreOpen(r.Context())
	writeJSON(w, http.StatusOK, wire.UnlockResponse{Locked: false})
}
