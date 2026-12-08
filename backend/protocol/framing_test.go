package protocol

import (
	"bytes"
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestFrameRoundTripAndLimits(t *testing.T) {
	id := uuid.NewString()
	frame, err := NewJSONFrame(MsgHello, id, HelloMessage{
		ProtocolVersion: ProtocolVersion,
		DeviceID:        "dev-1",
		DeviceName:      "PC-A",
		Fingerprint:     "fp-1",
		Capabilities:    1,
	})
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := WriteFrame(&buf, frame); err != nil {
		t.Fatalf("WriteFrame failed: %v", err)
	}

	got, err := ReadFrame(&buf)
	if err != nil {
		t.Fatalf("ReadFrame failed: %v", err)
	}
	if got.MsgType != MsgHello || ParseTransferID(got.TransferID) != id {
		t.Fatalf("frame mismatch: %+v", got)
	}

	// Oversized control payload must be rejected
	oversized := &Frame{
		MsgType: MsgFileOffer,
		Payload: make([]byte, MaxControlPayload+1),
	}
	if err := WriteFrame(&buf, oversized); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("expected ErrPayloadTooLarge, got %v", err)
	}

	// Truncated frame must return ErrTruncatedFrame
	trunc := bytes.NewBuffer(buf.Bytes()[:10])
	if _, err := ReadFrame(trunc); !errors.Is(err, ErrTruncatedFrame) {
		t.Fatalf("expected ErrTruncatedFrame, got %v", err)
	}
}

func TestNegotiateVersion(t *testing.T) {
	v, err := NegotiateVersion(ProtocolVersion, ProtocolVersion)
	if err != nil || v != ProtocolVersion {
		t.Fatalf("expected version %d, got %d (%v)", ProtocolVersion, v, err)
	}
	if _, err := NegotiateVersion(ProtocolVersion, 99); err == nil {
		t.Fatal("expected version mismatch error")
	}
}
