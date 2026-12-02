//go:build windows

package windows

import (
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DPAPIKeyStore protects private key material at rest using Windows DPAPI
// (CryptProtectData / CryptUnprotectData) bound to the current Windows user.
type DPAPIKeyStore struct {
	dir string
}

// NewDPAPIKeyStore initializes a DPAPI-backed key store in dir.
func NewDPAPIKeyStore(dir string) (*DPAPIKeyStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create keystore dir: %w", err)
	}
	return &DPAPIKeyStore{dir: dir}, nil
}

// SavePrivateKey encrypts key with Windows DPAPI and writes it to disk.
func (k *DPAPIKeyStore) SavePrivateKey(id string, key []byte) error {
	if len(key) == 0 {
		return fmt.Errorf("empty key")
	}
	in := windows.DataBlob{
		Size: uint32(len(key)),
		Data: &key[0],
	}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return fmt.Errorf("CryptProtectData: %w", err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))

	protected := unsafe.Slice(out.Data, out.Size)
	return os.WriteFile(k.keyPath(id), protected, 0o600)
}

// LoadPrivateKey reads and decrypts the DPAPI-protected key from disk.
func (k *DPAPIKeyStore) LoadPrivateKey(id string) ([]byte, error) {
	data, err := os.ReadFile(k.keyPath(id))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("empty key file")
	}

	in := windows.DataBlob{
		Size: uint32(len(data)),
		Data: &data[0],
	}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, fmt.Errorf("CryptUnprotectData: %w", err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))

	plain := make([]byte, out.Size)
	copy(plain, unsafe.Slice(out.Data, out.Size))
	return plain, nil
}

// DeletePrivateKey removes a stored key file.
func (k *DPAPIKeyStore) DeletePrivateKey(id string) error {
	err := os.Remove(k.keyPath(id))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// Exists checks whether a key file exists for id.
func (k *DPAPIKeyStore) Exists(id string) bool {
	_, err := os.Stat(k.keyPath(id))
	return err == nil
}

func (k *DPAPIKeyStore) keyPath(id string) string {
	return filepath.Join(k.dir, id+".dpapi")
}
