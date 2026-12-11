package security_test

import (
	"context"
	"net"
	"testing"

	"ethershare/backend/connection"
	"ethershare/backend/protocol"
	"ethershare/backend/security"
)

// tlsPair returns the two ends of one TLS connection between the given identities.
func tlsPair(t *testing.T, client, server *security.Manager) (*connection.Session, *connection.Session) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan *connection.Session, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			accepted <- nil
			return
		}
		s := connection.NewSession(conn, "inbound", nil)
		cfg, err := server.GetTLSConfig(false)
		if err == nil {
			err = s.UpgradeToTLS(context.Background(), cfg, true)
		}
		if err != nil {
			s = nil
		}
		accepted <- s
	}()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c := connection.NewSession(conn, "outbound", nil)
	cfg, err := client.GetTLSConfig(false)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.UpgradeToTLS(context.Background(), cfg, false); err != nil {
		t.Fatal(err)
	}
	s := <-accepted
	if s == nil {
		t.Fatal("server handshake failed")
	}
	t.Cleanup(func() { _ = c.Close(); _ = s.Close() })
	return c, s
}

func manager(t *testing.T) *security.Manager {
	t.Helper()
	m, err := security.NewManager(t.TempDir(), "pc", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// A device in the middle terminates TLS on both sides and forwards every pairing frame.
func TestPairingFailsThroughRelay(t *testing.T) {
	alice, bob, mallory := manager(t), manager(t), manager(t)
	code, _, err := bob.GeneratePairingCode(0)
	if err != nil {
		t.Fatal(err)
	}
	aliceConn, fromAlice := tlsPair(t, alice, mallory)
	toBob, bobConn := tlsPair(t, mallory, bob)

	forward := func(from, to *connection.Session) {
		for {
			frame, err := from.Receive()
			if err != nil || to.Send(frame) != nil {
				_ = from.Close()
				_ = to.Close()
				return
			}
		}
	}
	go forward(fromAlice, toBob)
	go forward(toBob, fromAlice)

	bobErr := make(chan error, 1)
	go func() {
		frame, err := protocol.ReadFrame(bobConn.Conn())
		if err == nil {
			var binding []byte
			if binding, err = bobConn.ChannelBinding(); err == nil {
				_, err = bob.AcceptPairing(bobConn.Conn(), "mallory", frame, binding, "")
			}
		}
		bobErr <- err
	}()

	binding, err := aliceConn.ChannelBinding()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := alice.InitiatePairing(aliceConn.Conn(), "bob", bob.GetIdentity().DeviceID, code, binding, ""); err == nil {
		t.Fatal("initiator paired through a relay")
	}
	_ = aliceConn.Close()
	if err := <-bobErr; err == nil {
		t.Fatal("responder paired through a relay")
	}
}

func TestWrongGuessesInvalidateCode(t *testing.T) {
	bob := manager(t)
	code, _, err := bob.GeneratePairingCode(0)
	if err != nil {
		t.Fatal(err)
	}
	wrong := "00000000"
	if code == wrong {
		wrong = "11111111"
	}

	// Each attempt uses a new identity and source address, so only the per-code limit applies.
	try := func(guess, from string) error {
		alice := manager(t)
		c, s := tlsPair(t, alice, bob)
		done := make(chan error, 1)
		go func() {
			frame, err := protocol.ReadFrame(s.Conn())
			if err == nil {
				binding, _ := s.ChannelBinding()
				_, err = bob.AcceptPairing(s.Conn(), from, frame, binding, "")
			}
			_ = s.Close()
			done <- err
		}()
		binding, _ := c.ChannelBinding()
		_, err := alice.InitiatePairing(c.Conn(), "bob", bob.GetIdentity().DeviceID, guess, binding, "")
		_ = c.Close()
		<-done
		return err
	}

	for i, from := range []string{"a", "b", "c"} {
		if try(wrong, from) == nil {
			t.Fatalf("wrong guess %d succeeded", i+1)
		}
	}
	if try(code, "d") == nil {
		t.Fatal("code still usable after the guess limit")
	}
}

func TestPairingNotPinnedOnFingerprintMismatch(t *testing.T) {
	alice, bob := manager(t), manager(t)
	code, _, err := bob.GeneratePairingCode(0)
	if err != nil {
		t.Fatal(err)
	}
	aliceConn, bobConn := tlsPair(t, alice, bob)
	bobErr := make(chan error, 1)
	go func() {
		frame, err := protocol.ReadFrame(bobConn.Conn())
		if err == nil {
			var binding []byte
			if binding, err = bobConn.ChannelBinding(); err == nil {
				_, err = bob.AcceptPairing(bobConn.Conn(), "alice", frame, binding, "not-alices-cert")
			}
		}
		bobErr <- err
	}()
	binding, _ := aliceConn.ChannelBinding()
	_, _ = alice.InitiatePairing(aliceConn.Conn(), "bob", bob.GetIdentity().DeviceID, code, binding, "")
	if err := <-bobErr; err != security.ErrPairingIdentityMismatch {
		t.Fatalf("got %v, want ErrPairingIdentityMismatch", err)
	}
	if peers, _ := bob.GetTrustedPeers(); len(peers) != 0 {
		t.Fatalf("peer pinned despite mismatch: %v", peers)
	}
}
