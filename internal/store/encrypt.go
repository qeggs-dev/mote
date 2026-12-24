package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// The encrypted database envelope is:
//
//	[8-byte magic][16-byte salt][12-byte GCM nonce][AES-256-GCM ciphertext+tag]
//
// The key is derived from the user's password with PBKDF2-HMAC-SHA256. The
// plaintext is the complete SQLite database file. A wrong password fails GCM
// authentication and returns ErrInvalidPassword without touching the file.
const (
	encryptedMagic      = "MOTEDB01"
	encryptedSaltLen    = 16
	encryptedNonceLen   = 12
	encryptedKDFIters   = 120000
	encryptedKeyBits    = 256
	encryptedHeaderSize = len(encryptedMagic) + encryptedSaltLen + encryptedNonceLen
)

var (
	// ErrInvalidPassword means the supplied password could not authenticate the
	// encrypted database envelope.
	ErrInvalidPassword = errors.New("store: invalid database password")
	// ErrNotEncrypted means the target file is not a mote encrypted database.
	ErrNotEncrypted = errors.New("store: database file is not encrypted")
)

// IsEncryptedFile reports whether path starts with mote's encrypted-database
// magic. A missing or empty file is reported as unencrypted.
func IsEncryptedFile(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("store: inspect database encryption: %w", err)
	}
	defer f.Close()
	var magic [len(encryptedMagic)]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return false, nil
		}
		return false, fmt.Errorf("store: read database header: %w", err)
	}
	return string(magic[:]) == encryptedMagic, nil
}

func encryptedKey(password string, salt []byte) ([]byte, error) {
	if password == "" {
		return nil, errors.New("store: empty password")
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, encryptedKDFIters, encryptedKeyBits/8)
	if err != nil {
		return nil, fmt.Errorf("store: derive encryption key: %w", err)
	}
	return key, nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".mote-db-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

// EncryptDatabaseFile encrypts the complete file at path with password and
// atomically replaces it with the authenticated envelope. The caller must have
// closed any SQLite connection first.
func EncryptDatabaseFile(path, password string) error {
	plaintext, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("store: read database for encryption: %w", err)
	}
	if len(plaintext) >= len(encryptedMagic) && string(plaintext[:len(encryptedMagic)]) == encryptedMagic {
		return nil // already encrypted
	}
	info, statErr := os.Stat(path)
	mode := os.FileMode(0o600)
	if statErr == nil {
		mode = info.Mode().Perm()
	}
	salt := make([]byte, encryptedSaltLen)
	nonce := make([]byte, encryptedNonceLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return fmt.Errorf("store: generate encryption salt: %w", err)
	}
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return fmt.Errorf("store: generate encryption nonce: %w", err)
	}
	key, err := encryptedKey(password, salt)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return fmt.Errorf("store: create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return fmt.Errorf("store: create GCM: %w", err)
	}
	out := make([]byte, 0, encryptedHeaderSize+len(plaintext)+gcm.Overhead())
	out = append(out, encryptedMagic...)
	out = append(out, salt...)
	out = append(out, nonce...)
	out = gcm.Seal(out, nonce, plaintext, []byte(encryptedMagic))
	if err := writeFileAtomic(path, out, mode); err != nil {
		return fmt.Errorf("store: replace database with encrypted file: %w", err)
	}
	return nil
}

// DecryptDatabaseFile verifies password against the encrypted envelope at path
// and, on success, atomically replaces it with the plaintext SQLite database.
// A wrong password returns ErrInvalidPassword and leaves the file untouched.
func DecryptDatabaseFile(path, password string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("store: read encrypted database: %w", err)
	}
	if len(data) < encryptedHeaderSize || string(data[:len(encryptedMagic)]) != encryptedMagic {
		return ErrNotEncrypted
	}
	salt := data[len(encryptedMagic) : len(encryptedMagic)+encryptedSaltLen]
	nonce := data[len(encryptedMagic)+encryptedSaltLen : encryptedHeaderSize]
	ciphertext := data[encryptedHeaderSize:]
	key, err := encryptedKey(password, salt)
	if err != nil {
		return ErrInvalidPassword
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return fmt.Errorf("store: create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return fmt.Errorf("store: create GCM: %w", err)
	}
	plaintext, err := gcm.Open(nil, nonce, ciphertext, []byte(encryptedMagic))
	if err != nil {
		return ErrInvalidPassword
	}
	if !bytes.HasPrefix(plaintext, []byte("SQLite format 3\x00")) {
		return errors.New("store: decrypted payload is not a SQLite database")
	}
	mode := os.FileMode(0o600)
	if info, statErr := os.Stat(path); statErr == nil {
		mode = info.Mode().Perm()
	}
	if err := writeFileAtomic(path, plaintext, mode); err != nil {
		return fmt.Errorf("store: replace encrypted file with decrypted database: %w", err)
	}
	return nil
}
