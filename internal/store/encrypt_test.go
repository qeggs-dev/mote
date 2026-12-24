package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDatabaseFileEncryptionRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "encrypted.db")
	plaintext := []byte("SQLite format 3\x00" + strings.Repeat("sensitive-session-log ", 200))
	if err := os.WriteFile(path, plaintext, 0o600); err != nil {
		t.Fatal(err)
	}
	enc, err := IsEncryptedFile(path)
	if err != nil || enc {
		t.Fatalf("IsEncryptedFile(plaintext) = %v, %v", enc, err)
	}
	if err := EncryptDatabaseFile(path, "correct horse battery staple"); err != nil {
		t.Fatalf("EncryptDatabaseFile: %v", err)
	}
	enc, err = IsEncryptedFile(path)
	if err != nil || !enc {
		t.Fatalf("IsEncryptedFile(encrypted) = %v, %v", enc, err)
	}
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte("sensitive-session-log")) {
		t.Fatal("encrypted file still contains plaintext data")
	}
	if err := DecryptDatabaseFile(path, "wrong password"); !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("Decrypt wrong password error = %v, want ErrInvalidPassword", err)
	}
	if encNow, _ := IsEncryptedFile(path); !encNow {
		t.Fatal("wrong password modified the encrypted file")
	}
	if err := DecryptDatabaseFile(path, "correct horse battery staple"); err != nil {
		t.Fatalf("DecryptDatabaseFile: %v", err)
	}
	got, _ := os.ReadFile(path)
	if !bytes.Equal(got, plaintext) {
		t.Fatal("decrypted file does not match original plaintext")
	}
	enc, err = IsEncryptedFile(path)
	if err != nil || enc {
		t.Fatalf("IsEncryptedFile(after decrypt) = %v, %v", enc, err)
	}
}

func TestEncryptedFileDetectionAndReencrypt(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.db")
	if enc, err := IsEncryptedFile(missing); err != nil || enc {
		t.Fatalf("missing IsEncryptedFile = %v, %v", enc, err)
	}
	empty := filepath.Join(dir, "empty.db")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if enc, err := IsEncryptedFile(empty); err != nil || enc {
		t.Fatalf("empty IsEncryptedFile = %v, %v", enc, err)
	}
	path := filepath.Join(dir, "roundtrip.db")
	if err := os.WriteFile(path, []byte("SQLite format 3\x00data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EncryptDatabaseFile(path, "pw"); err != nil {
		t.Fatal(err)
	}
	if err := EncryptDatabaseFile(path, "pw"); err != nil {
		t.Fatalf("second EncryptDatabaseFile should be a no-op: %v", err)
	}
	if err := DecryptDatabaseFile(path, "pw"); err != nil {
		t.Fatal(err)
	}
	if err := DecryptDatabaseFile(path, "pw"); !errors.Is(err, ErrNotEncrypted) {
		t.Fatalf("Decrypt plaintext error = %v, want ErrNotEncrypted", err)
	}
}
