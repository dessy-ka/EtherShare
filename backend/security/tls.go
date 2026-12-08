package security

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"time"
)

var ErrUntrustedPeerCert = errors.New("peer certificate fingerprint is not trusted")

// TrustedPeer represents a paired peer whose cryptographic identity has been pinned.
type TrustedPeer struct {
	DeviceID    string            `json:"device_id"`
	DeviceName  string            `json:"device_name"`
	Fingerprint string            `json:"fingerprint"`
	PublicKey   ed25519.PublicKey `json:"public_key,omitempty"`
	TrustedAt   time.Time         `json:"trusted_at"`
}

// GenerateSelfSignedCert creates an X.509 certificate backed by the device's Ed25519 identity.
func GenerateSelfSignedCert(identity *DeviceIdentity) (tls.Certificate, error) {
	if identity == nil || len(identity.PrivateKey) == 0 {
		return tls.Certificate{}, errors.New("device identity has no private key")
	}

	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, err
	}

	now := time.Now().UTC()
	tmpl := x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName: identity.DeviceID,
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, identity.PublicKey, identity.PrivateKey)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("create self-signed certificate: %w", err)
	}

	return tls.Certificate{
		Certificate: [][]byte{derBytes},
		PrivateKey:  identity.PrivateKey,
	}, nil
}

// NewTLSConfig returns a TLS 1.3 config for initial connection (prior to or during pairing).
// When requireTrusted is true, peer certificates are verified against trustedPeers.
func NewTLSConfig(identity *DeviceIdentity, requireTrusted bool, trustedPeers []TrustedPeer) (*tls.Config, error) {
	cert, err := GenerateSelfSignedCert(identity)
	if err != nil {
		return nil, err
	}

	cfg := &tls.Config{
		Certificates:       []tls.Certificate{cert},
		MinVersion:         tls.VersionTLS13,
		MaxVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, // We verify raw Ed25519 public key fingerprint below
	}

	if requireTrusted {
		cfg.ClientAuth = tls.RequireAnyClientCert
		cfg.VerifyPeerCertificate = VerifyPeerCertificate(trustedPeers)
	} else {
		cfg.ClientAuth = tls.RequestClientCert
	}

	return cfg, nil
}

// VerifyPeerCertificate verifies that the presented certificate's Ed25519 public key
// matches one of the pinned TrustedPeers.
func VerifyPeerCertificate(trustedPeers []TrustedPeer) func(rawCerts [][]byte, verifiedChains [][]*x509.Certificate) error {
	return VerifyPeerCertificateForID(trustedPeers, "")
}

// VerifyPeerCertificateForID verifies that the presented certificate's Ed25519 public key
// matches a pinned TrustedPeer (and if expectedDeviceID is non-empty, matches that specific peer).
func VerifyPeerCertificateForID(trustedPeers []TrustedPeer, expectedDeviceID string) func(rawCerts [][]byte, verifiedChains [][]*x509.Certificate) error {
	pinned := make(map[string]string, len(trustedPeers))
	for _, p := range trustedPeers {
		pinned[p.Fingerprint] = p.DeviceID
	}

	return func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		if len(rawCerts) == 0 {
			return ErrUntrustedPeerCert
		}
		cert, err := x509.ParseCertificate(rawCerts[0])
		if err != nil {
			return fmt.Errorf("parse peer certificate: %w", err)
		}
		pub, ok := cert.PublicKey.(ed25519.PublicKey)
		if !ok {
			return fmt.Errorf("%w: expected Ed25519 public key", ErrUntrustedPeerCert)
		}
		sum := sha256.Sum256(pub)
		fp := hex.EncodeToString(sum[:])
		pinnedID, trusted := pinned[fp]
		if !trusted {
			return fmt.Errorf("%w: %s", ErrUntrustedPeerCert, fp)
		}
		if expectedDeviceID != "" && pinnedID != expectedDeviceID {
			return fmt.Errorf("%w: certificate belongs to %s, expected %s", ErrUntrustedPeerCert, pinnedID, expectedDeviceID)
		}
		return nil
	}
}
