//go:build windows

package windows

import (
	"bytes"
	"testing"
)

func TestDPAPIKeyStoreRoundTrip(t *testing.T) {
	store, err := NewDPAPIKeyStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := []byte("test private key material")
	if err := store.SavePrivateKey("roundtrip", key); err != nil {
		t.Fatalf("save key: %v", err)
	}
	if !store.Exists("roundtrip") {
		t.Fatal("saved key should exist")
	}
	got, err := store.LoadPrivateKey("roundtrip")
	if err != nil {
		t.Fatalf("load key: %v", err)
	}
	if !bytes.Equal(got, key) {
		t.Fatalf("loaded key %q differs from saved key", got)
	}
	if err := store.DeletePrivateKey("roundtrip"); err != nil {
		t.Fatalf("delete key: %v", err)
	}
	if store.Exists("roundtrip") {
		t.Fatal("deleted key should not exist")
	}
}
