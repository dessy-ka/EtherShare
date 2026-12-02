package security

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// DeviceIdentity holds this installation's unique cryptographic identity.
// PrivateKey is never serialized into JSON or discovery advertisements.
type DeviceIdentity struct {
	DeviceID    string             `json:"device_id"`
	DisplayName string             `json:"display_name"`
	PublicKey   ed25519.PublicKey  `json:"public_key"`
	PrivateKey  ed25519.PrivateKey `json:"-"`
	Fingerprint string             `json:"fingerprint"`
	CreatedAt   time.Time          `json:"created_at"`
}

// GenerateIdentity creates a new random 16-byte DeviceID and Ed25519 keypair.
func GenerateIdentity(displayName string) (*DeviceIdentity, error) {
	var idBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return nil, fmt.Errorf("generate device ID: %w", err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate Ed25519 keypair: %w", err)
	}

	return &DeviceIdentity{
		DeviceID:    hex.EncodeToString(idBytes[:]),
		DisplayName: displayName,
		PublicKey:   pub,
		PrivateKey:  priv,
		Fingerprint: FingerprintFromPublicKey(pub),
		CreatedAt:   time.Now().UTC(),
	}, nil
}

// FingerprintFromPublicKey computes the SHA-256 hex digest of an Ed25519 public key.
func FingerprintFromPublicKey(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])
}

// MarshalPublicJSON serializes only public identity fields (never PrivateKey).
func (d *DeviceIdentity) MarshalPublicJSON() ([]byte, error) {
	type publicAlias struct {
		DeviceID    string            `json:"device_id"`
		DisplayName string            `json:"display_name"`
		PublicKey   ed25519.PublicKey `json:"public_key"`
		Fingerprint string            `json:"fingerprint"`
		CreatedAt   time.Time         `json:"created_at"`
	}
	return json.Marshal(publicAlias{
		DeviceID:    d.DeviceID,
		DisplayName: d.DisplayName,
		PublicKey:   d.PublicKey,
		Fingerprint: d.Fingerprint,
		CreatedAt:   d.CreatedAt,
	})
}
