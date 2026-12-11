package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func TestWriteReadFrameRoundTrip(t *testing.T) {
	want := &Frame{MsgType: MsgTransferPause, FileID: 7, Offset: 123, Payload: []byte(`{"status":"paused"}`)}
	var wire bytes.Buffer
	if err := WriteFrame(&wire, want); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFrame(&wire)
	if err != nil {
		t.Fatal(err)
	}
	if got.MsgType != want.MsgType || got.FileID != want.FileID || got.Offset != want.Offset || !bytes.Equal(got.Payload, want.Payload) {
		t.Fatalf("round-trip frame mismatch: got %+v, want %+v", got, want)
	}
}

func TestReadFrameRejectsTruncatedHeader(t *testing.T) {
	_, err := ReadFrame(bytes.NewReader([]byte{MsgFileData, 1, 2}))
	if !errors.Is(err, ErrTruncatedFrame) {
		t.Fatalf("ReadFrame error = %v, want ErrTruncatedFrame", err)
	}
}

func TestReadFrameRejectsOversizedControlPayload(t *testing.T) {
	wire := make([]byte, HeaderSize)
	wire[0] = MsgTransferPause
	binary.BigEndian.PutUint32(wire[29:33], uint32(MaxControlPayload+1))
	_, err := ReadFrame(bytes.NewReader(wire))
	if !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("ReadFrame error = %v, want ErrPayloadTooLarge", err)
	}
}

func TestOnlyManifestFramesMayExceedControlLimit(t *testing.T) {
	payload := make([]byte, MaxControlPayload+1)
	for _, msgType := range []uint8{MsgFileOffer, MsgFileAccept} {
		var buf bytes.Buffer
		if err := WriteFrame(&buf, &Frame{MsgType: msgType, Payload: payload}); err != nil {
			t.Fatalf("type 0x%x: %v", msgType, err)
		}
		if frame, err := ReadFrame(&buf); err != nil || len(frame.Payload) != len(payload) {
			t.Fatalf("type 0x%x round trip: %v", msgType, err)
		}
	}
	if err := WriteFrame(&bytes.Buffer{}, &Frame{MsgType: MsgHello, Payload: payload}); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("oversized HELLO: %v", err)
	}
}
