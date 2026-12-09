package security

import (
	"io"
	"net"
	"testing"
	"time"

	"ethershare/backend/protocol"
)

func TestSPAKE2PlusPairingHandshake(t *testing.T) {
	alice, err := GenerateIdentity("Alice-PC")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := GenerateIdentity("Bob-PC")
	if err != nil {
		t.Fatal(err)
	}

	alicePairing := NewPairingService(alice, nil)
	bobPairing := NewPairingService(bob, nil)

	code, _, err := bobPairing.GenerateCode(2 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	errCh := make(chan error, 2)
	var bobRes, aliceRes *PairingResult

	go func() {
		initFrame, err := protocol.ReadFrame(c2)
		if err != nil {
			errCh <- err
			return
		}
		res, err := bobPairing.AcceptPairing(c2, "peer-alice", initFrame, []byte("same-connection"))
		bobRes = res
		errCh <- err
	}()

	go func() {
		res, err := alicePairing.InitiatePairing(c1, "peer-bob", bob.DeviceID, code, []byte("same-connection"))
		aliceRes = res
		errCh <- err
	}()

	for i := 0; i < 2; i++ {
		if err := <-errCh; err != nil && err != io.EOF {
			t.Fatalf("pairing failed: %v", err)
		}
	}

	if !aliceRes.Success || !bobRes.Success {
		t.Fatal("expected both sides to succeed")
	}
	if string(aliceRes.SharedSecret) != string(bobRes.SharedSecret) {
		t.Fatal("derived shared secrets do not match")
	}
}
