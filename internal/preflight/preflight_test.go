package preflight

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
)

func TestInspectReportsNewWithoutCreatingIt(t *testing.T) {
	p := filepath.Join(t.TempDir(), "new.db")
	r, err := Inspect(p)
	if err != nil || !r.New || r.Path != p {
		t.Fatalf("Inspect = %+v, %v", r, err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("preflight must not create the database")
	}
}

func TestInspectUsesFailureCodes(t *testing.T) {
	if _, err := Inspect("   "); failure.CodeOf(err) != failure.Usage {
		t.Fatalf("empty path code = %s", failure.CodeOf(err))
	}
	p := filepath.Join(t.TempDir(), "bad.db")
	if err := os.WriteFile(p, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Inspect(p)
	if failure.CodeOf(err) != failure.DBNotSQLite {
		t.Fatalf("bad file code = %s (%v)", failure.CodeOf(err), err)
	}
}

func TestInspectValidDatabase(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ok.db")
	s, err := store.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	r, err := Inspect(p)
	if err != nil || r.New || r.SchemaVersion != store.SchemaVersion {
		t.Fatalf("Inspect = %+v, %v", r, err)
	}
}
