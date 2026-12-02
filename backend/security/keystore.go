package security

import (
	"fmt"
	"os"
	"path/filepath"
)

// KeyStore abstracts OS-protected storage for private key material.
type KeyStore interface {
	SavePrivateKey(id string, key []byte) error
	LoadPrivateKey(id string) ([]byte, error)
	DeletePrivateKey(id string) error
	Exists(id string) bool
}

// FileKeyStore is a fallback KeyStore storing keys in a user-restricted directory.
type FileKeyStore struct {
	dir string
}

// NewFileKeyStore creates a FileKeyStore in dir.
func NewFileKeyStore(dir string) (*FileKeyStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create keystore dir: %w", err)
	}
	return &FileKeyStore{dir: dir}, nil
}

func (f *FileKeyStore) SavePrivateKey(id string, key []byte) error {
	return os.WriteFile(filepath.Join(f.dir, id+".key"), key, 0o600)
}

func (f *FileKeyStore) LoadPrivateKey(id string) ([]byte, error) {
	return os.ReadFile(filepath.Join(f.dir, id+".key"))
}

func (f *FileKeyStore) DeletePrivateKey(id string) error {
	err := os.Remove(filepath.Join(f.dir, id+".key"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (f *FileKeyStore) Exists(id string) bool {
	_, err := os.Stat(filepath.Join(f.dir, id+".key"))
	return err == nil
}
