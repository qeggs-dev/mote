// Package store owns mote's SQLite database, its schema metadata and its
// single-instance exclusive access.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/qeggs-dev/mote/internal/failure"
)

const (
	// AppID labels a mote database in its meta table.
	AppID = "mote"
	// ApplicationID is PRAGMA application_id for mote: the ASCII bytes "mote".
	ApplicationID = 0x6d6f7465
	// SchemaVersion is the newest schema this binary can open or migrate to.
	SchemaVersion = 4
	// MinSchemaVersion is the oldest schema this binary can still migrate.
	MinSchemaVersion = 1
)

// Info describes a database found by Inspect without changing it.
type Info struct {
	Path          string
	New           bool
	SchemaVersion int
}

// Store is an opened, exclusively owned mote database connection.
type Store struct {
	path   string
	db     *sql.DB
	schema int
}

// Path returns the canonical database path.
func (s *Store) Path() string { return s.path }

// SchemaVersion returns the schema version currently in force.
func (s *Store) SchemaVersion() int { return s.schema }

// Close releases the database connection and therefore the exclusive lock.
func (s *Store) Close() error {
	if err := s.db.Close(); err != nil {
		return failure.Wrap(failure.Internal, err, "close database")
	}
	return nil
}

func fileDSN(path string, q url.Values) string {
	p := filepath.ToSlash(path)
	if runtime.GOOS == "windows" && !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: q.Encode()}
	return u.String()
}

func readOnlyDSN(path string) string {
	q := url.Values{}
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(0)")
	q.Add("_pragma", "query_only(ON)")
	return fileDSN(path, q)
}

func ownerDSN(path string) string {
	q := url.Values{}
	q.Set("_txlock", "immediate")
	q.Add("_pragma", "busy_timeout(0)")
	q.Add("_pragma", "locking_mode(EXCLUSIVE)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "synchronous(NORMAL)")
	return fileDSN(path, q)
}

// Open opens path as the sole owner of a mote database. It creates and
// initializes a new database when the file is absent or empty. Existing
// databases are validated and, when an older supported schema is found,
// migrated inside a transaction.
func Open(path string) (*Store, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, failure.Wrap(failure.DBPathInvalid, err, "resolve database path")
	}

	info, statErr := os.Stat(abs)
	isNew := errors.Is(statErr, os.ErrNotExist) || (statErr == nil && info.Size() == 0)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		if os.IsPermission(statErr) {
			return nil, failure.Wrap(failure.DBPermission, statErr, "inspect database path")
		}
		return nil, failure.Wrap(failure.DBPathInvalid, statErr, "inspect database path")
	}
	if statErr == nil && info.IsDir() {
		return nil, failure.New(failure.DBPathInvalid, "database path is a directory: %s", abs)
	}
	if !isNew {
		if _, err := Inspect(abs); err != nil {
			return nil, err
		}
	}

	db, err := sql.Open("sqlite", ownerDSN(abs))
	if err != nil {
		return nil, failure.Wrap(failure.DBPathInvalid, err, "open database")
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, classify(err, failure.DBPathInvalid)
	}

	s := &Store{path: abs, db: db, schema: SchemaVersion}
	if isNew {
		if err := s.initialize(ctx); err != nil {
			_ = db.Close()
			return nil, err
		}
		return s, nil
	}

	if err := s.claim(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	current, err := readInfo(ctx, db, abs)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.migrate(ctx, current.SchemaVersion); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// claim starts an immediate write transaction and touches a row so SQLite
// acquires the exclusive lock. With locking_mode=EXCLUSIVE that lock stays
// held by this connection until Close. A competing instance fails with BUSY.
func (s *Store) claim(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return classify(err, failure.DBCorrupt)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE meta SET value = value WHERE key = 'app_id'`); err != nil {
		return classify(err, failure.DBCorrupt)
	}
	if err := tx.Commit(); err != nil {
		return classify(err, failure.DBCorrupt)
	}
	return nil
}

func (s *Store) initialize(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return classify(err, failure.DBPathInvalid)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID`); err != nil {
		return classify(err, failure.DBCorrupt)
	}
	created := time.Now().UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES ('app_id', ?), ('schema_version', ?), ('created_at', ?)`,
		AppID, fmt.Sprintf("%d", SchemaVersion), created); err != nil {
		return classify(err, failure.DBCorrupt)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA application_id = %d", ApplicationID)); err != nil {
		return classify(err, failure.DBCorrupt)
	}
	if err := applySchemaV2(ctx, tx); err != nil {
		return err
	}
	if err := migrateMessagesToLog(ctx, tx); err != nil {
		return err
	}
	if err := applySchemaV4(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", SchemaVersion)); err != nil {
		return classify(err, failure.DBCorrupt)
	}
	if err := tx.Commit(); err != nil {
		return classify(err, failure.DBCorrupt)
	}
	s.schema = SchemaVersion
	return nil
}

// applySchemaV2 creates the schema objects introduced by schema version 2.
// The caller owns the surrounding transaction.
func applySchemaV2(ctx context.Context, tx *sql.Tx) error {
	stmts := []string{
		`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID`,
		`CREATE TABLE sessions (id TEXT PRIMARY KEY, title TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL) WITHOUT ROWID`,
		`CREATE TABLE messages (seq INTEGER PRIMARY KEY AUTOINCREMENT, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, role TEXT NOT NULL, content TEXT NOT NULL, tool_calls TEXT NOT NULL, tool_call_id TEXT NOT NULL, name TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE INDEX idx_messages_session_seq ON messages(session_id, seq)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return classify(err, failure.DBCorrupt)
		}
	}
	return nil
}

// migrate applies schema migrations newer than from, in order, each inside a
// single transaction together with its metadata update.
func (s *Store) migrate(ctx context.Context, from int) error {
	if from == SchemaVersion {
		s.schema = from
		return nil
	}
	if from > SchemaVersion {
		return failure.New(failure.DBSchemaTooNew, "database schema %d is newer than this binary supports (%d)", from, SchemaVersion)
	}
	if from < MinSchemaVersion {
		return failure.New(failure.DBSchemaTooOld, "database schema %d is older than the oldest migratable schema (%d)", from, MinSchemaVersion)
	}
	for v := from + 1; v <= SchemaVersion; v++ {
		if err := s.migrateTo(ctx, v); err != nil {
			return err
		}
	}
	s.schema = SchemaVersion
	return nil
}

// migrateTo upgrades the database to version v in one transaction.
func (s *Store) migrateTo(ctx context.Context, v int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return classify(err, failure.DBCorrupt)
	}
	defer func() { _ = tx.Rollback() }()
	switch v {
	case 2:
		if err := applySchemaV2(ctx, tx); err != nil {
			return err
		}
	case 3:
		if err := migrateMessagesToLog(ctx, tx); err != nil {
			return err
		}
	case 4:
		if err := applySchemaV4(ctx, tx); err != nil {
			return err
		}
	default:
		return failure.New(failure.DBSchemaTooNew, "no migration path to schema version %d", v)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE meta SET value = ? WHERE key = 'schema_version'`, fmt.Sprintf("%d", v)); err != nil {
		return classify(err, failure.DBCorrupt)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", v)); err != nil {
		return classify(err, failure.DBCorrupt)
	}
	if err := tx.Commit(); err != nil {
		return classify(err, failure.DBCorrupt)
	}
	return nil
}

// Inspect reads a database without creating or changing it. A missing or
// empty file is reported as New; its parent directory must exist.
func Inspect(path string) (Info, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Info{}, failure.Wrap(failure.DBPathInvalid, err, "resolve database path")
	}
	st, err := os.Stat(abs)
	if errors.Is(err, os.ErrNotExist) {
		parent := filepath.Dir(abs)
		pst, perr := os.Stat(parent)
		if perr != nil {
			if os.IsPermission(perr) {
				return Info{}, failure.Wrap(failure.DBPermission, perr, "inspect database directory")
			}
			return Info{}, failure.Wrap(failure.DBParentMissing, perr, "database directory does not exist: %s", parent)
		}
		if !pst.IsDir() {
			return Info{}, failure.New(failure.DBParentMissing, "database parent is not a directory: %s", parent)
		}
		return Info{Path: abs, New: true}, nil
	}
	if err != nil {
		if os.IsPermission(err) {
			return Info{}, failure.Wrap(failure.DBPermission, err, "inspect database")
		}
		return Info{}, failure.Wrap(failure.DBPathInvalid, err, "inspect database")
	}
	if st.IsDir() {
		return Info{}, failure.New(failure.DBPathInvalid, "database path is a directory: %s", abs)
	}
	if st.Size() == 0 {
		return Info{Path: abs, New: true}, nil
	}

	f, err := os.Open(abs)
	if err != nil {
		if os.IsPermission(err) {
			return Info{}, failure.Wrap(failure.DBPermission, err, "read database")
		}
		return Info{}, failure.Wrap(failure.DBPathInvalid, err, "read database")
	}
	header := make([]byte, 16)
	_, readErr := f.Read(header)
	_ = f.Close()
	if readErr != nil && len(header) < 16 {
		return Info{}, failure.New(failure.DBNotSQLite, "file is too short to be a SQLite database")
	}
	if string(header) != "SQLite format 3\x00" {
		return Info{}, failure.New(failure.DBNotSQLite, "file is not a SQLite database")
	}

	db, err := sql.Open("sqlite", readOnlyDSN(abs))
	if err != nil {
		return Info{}, failure.Wrap(failure.DBPathInvalid, err, "open database read-only")
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		return Info{}, classify(err, failure.DBCorrupt)
	}
	return readInfo(ctx, db, abs)
}

func readInfo(ctx context.Context, db *sql.DB, abs string) (Info, error) {
	var appID int64
	if err := db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&appID); err != nil {
		return Info{}, classify(err, failure.DBCorrupt)
	}
	if appID != ApplicationID {
		return Info{}, failure.New(failure.DBNotMote, "not a mote database (application_id=%d)", appID)
	}
	var userVersion int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&userVersion); err != nil {
		return Info{}, classify(err, failure.DBCorrupt)
	}
	var metaApp string
	if err := db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'app_id'`).Scan(&metaApp); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Info{}, failure.New(failure.DBMetadataMismatch, "meta app_id is missing")
		}
		return Info{}, classify(err, failure.DBMetadataMismatch)
	}
	if metaApp != AppID {
		return Info{}, failure.New(failure.DBMetadataMismatch, "meta app_id %q does not match application id", metaApp)
	}
	var metaSchemaRaw string
	if err := db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&metaSchemaRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Info{}, failure.New(failure.DBMetadataMismatch, "meta schema_version is missing")
		}
		return Info{}, classify(err, failure.DBMetadataMismatch)
	}
	metaSchema, err := strconvAtoi(metaSchemaRaw)
	if err != nil {
		return Info{}, failure.New(failure.DBMetadataMismatch, "meta schema_version is not a number: %q", metaSchemaRaw)
	}
	if metaSchema != userVersion {
		return Info{}, failure.New(failure.DBMetadataMismatch, "schema_version mismatch: meta=%d user_version=%d", metaSchema, userVersion)
	}
	if userVersion > SchemaVersion {
		return Info{}, failure.New(failure.DBSchemaTooNew, "database schema %d is newer than this binary supports (%d)", userVersion, SchemaVersion)
	}
	if userVersion < MinSchemaVersion {
		return Info{}, failure.New(failure.DBSchemaTooOld, "database schema %d is older than the oldest migratable schema (%d)", userVersion, MinSchemaVersion)
	}
	return Info{Path: abs, SchemaVersion: userVersion}, nil
}

func strconvAtoi(s string) (int, error) {
	n := 0
	if s == "" {
		return 0, errors.New("empty integer")
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, errors.New("not a non-negative integer")
		}
		n = n*10 + int(r-'0')
		if n > 1<<30 {
			return 0, errors.New("integer too large")
		}
	}
	return n, nil
}

func classify(err error, fallback failure.Code) error {
	if err == nil {
		return nil
	}
	var fe *failure.Error
	if errors.As(err, &fe) {
		return fe
	}
	if os.IsPermission(err) {
		return failure.Wrap(failure.DBPermission, err, "")
	}
	code := 0
	var coder interface{ Code() int }
	if errors.As(err, &coder) {
		code = coder.Code() & 0xff
	}
	switch code {
	case 5, 6:
		return failure.Wrap(failure.DBLocked, err, "database is locked by another instance")
	case 26:
		return failure.Wrap(failure.DBNotSQLite, err, "file is not a SQLite database")
	case 11:
		return failure.Wrap(failure.DBCorrupt, err, "database is corrupt")
	case 14:
		return failure.Wrap(failure.DBPermission, err, "cannot open database")
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "database is locked") || strings.Contains(lower, "sqlite_busy"):
		return failure.Wrap(failure.DBLocked, err, "database is locked by another instance")
	case strings.Contains(lower, "file is not a database") || strings.Contains(lower, "not a database"):
		return failure.Wrap(failure.DBNotSQLite, err, "file is not a SQLite database")
	case strings.Contains(lower, "malformed"):
		return failure.Wrap(failure.DBCorrupt, err, "database is corrupt")
	case strings.Contains(lower, "permission denied") || strings.Contains(lower, "access is denied"):
		return failure.Wrap(failure.DBPermission, err, "")
	}
	return failure.Wrap(fallback, err, "")
}
