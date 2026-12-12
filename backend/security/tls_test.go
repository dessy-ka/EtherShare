package security

import (
	"crypto/x509"
	"testing"
)

func TestVerifyPeerCertificateForID(t *testing.T) {
	alice, err := GenerateIdentity("Alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := GenerateIdentity("Bob")
	if err != nil {
		t.Fatal(err)
	}
	eve, err := GenerateIdentity("Eve")
	if err != nil {
		t.Fatal(err)
	}

	aliceCert, err := GenerateSelfSignedCert(alice)
	if err != nil {
		t.Fatal(err)
	}
	bobCert, err := GenerateSelfSignedCert(bob)
	if err != nil {
		t.Fatal(err)
	}
	eveCert, err := GenerateSelfSignedCert(eve)
	if err != nil {
		t.Fatal(err)
	}

	trusted := []TrustedPeer{
		{DeviceID: alice.DeviceID, DeviceName: alice.DisplayName, Fingerprint: alice.Fingerprint},
		{DeviceID: bob.DeviceID, DeviceName: bob.DisplayName, Fingerprint: bob.Fingerprint},
	}

	verifyBob := VerifyPeerCertificateForID(trusted, bob.DeviceID)

	if err := verifyBob(bobCert.Certificate, [][]*x509.Certificate{}); err != nil {
		t.Fatalf("expected Bob's cert to pass verification: %v", err)
	}
	if err := verifyBob(aliceCert.Certificate, [][]*x509.Certificate{}); err == nil {
		t.Fatal("expected Alice's cert to fail when expecting Bob")
	}
	if err := verifyBob(eveCert.Certificate, [][]*x509.Certificate{}); err == nil {
		t.Fatal("expected untrusted Eve's cert to fail verification")
	}
}
