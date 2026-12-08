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
