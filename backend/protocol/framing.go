package protocol

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/google/uuid"
)

const (
	// HeaderSize: msg_type(1) + transfer_id(16) + file_id(4) + offset(8) + payload_len(4) = 33 bytes
	HeaderSize        = 33
	MaxControlPayload = 65536   // 64 KiB for control messages
	MaxDataPayload    = 4194304 // 4 MiB for FILE_DATA chunks
	// MaxManifestPayload bounds FILE_OFFER and FILE_ACCEPT, which grow with the file count.
	// It is sized for 10,000 entries with long paths.
	MaxManifestPayload = 16 << 20
)

var (
	ErrPayloadTooLarge = errors.New("frame payload exceeds maximum allowed size")
	ErrUnknownMsgType  = errors.New("unknown protocol message type")
	ErrTruncatedFrame  = errors.New("truncated protocol frame")
)

// Frame represents one LFTP wire frame (Section 5.5).
type Frame struct {
	MsgType    uint8
	TransferID [16]byte
	FileID     uint32
	Offset     int64
	Payload    []byte
}

// IsControlMessage reports whether msgType is a control message.
func IsControlMessage(msgType uint8) bool {
	return msgType != MsgFileData
}

// IsDataMessage reports whether msgType is a binary data chunk message.
func IsDataMessage(msgType uint8) bool {
	return msgType == MsgFileData
}

// IsKnownMessageType reports whether msgType is defined in LFTP v1.
func IsKnownMessageType(msgType uint8) bool {
	switch msgType {
	case MsgHello, MsgPairRequest, MsgPairResponse, MsgSessionReady, MsgPairInvite,
		MsgFileOffer, MsgFileAccept, MsgFileReject,
		MsgTransferStart, MsgFileData, MsgTransferPause,
		MsgTransferResume, MsgTransferCancel, MsgTransferComplete,
		MsgTransferError, MsgPing, MsgPong:
		return true
	default:
		return false
	}
}

func maxPayloadFor(msgType uint8) int {
	switch msgType {
	case MsgFileData:
		return MaxDataPayload
	case MsgFileOffer, MsgFileAccept:
		return MaxManifestPayload
	default:
		return MaxControlPayload
	}
}

// WriteFrame encodes and writes a single Frame in big-endian byte order.
func WriteFrame(w io.Writer, frame *Frame) error {
	if frame == nil {
		return errors.New("cannot write nil frame")
	}
	maxLen := maxPayloadFor(frame.MsgType)
	if len(frame.Payload) > maxLen {
		return fmt.Errorf("%w: %d > %d", ErrPayloadTooLarge, len(frame.Payload), maxLen)
	}

	var hdr [HeaderSize]byte
	hdr[0] = frame.MsgType
	copy(hdr[1:17], frame.TransferID[:])
	binary.BigEndian.PutUint32(hdr[17:21], frame.FileID)
	binary.BigEndian.PutUint64(hdr[21:29], uint64(frame.Offset))
	binary.BigEndian.PutUint32(hdr[29:33], uint32(len(frame.Payload)))

	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(frame.Payload) > 0 {
		if _, err := w.Write(frame.Payload); err != nil {
			return err
		}
	}
	return nil
}

// ReadFrame reads and validates one Frame from r.
func ReadFrame(r io.Reader) (*Frame, error) {
	var hdr [HeaderSize]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, ErrTruncatedFrame
		}
		return nil, err
	}

	msgType := hdr[0]
	var transferID [16]byte
	copy(transferID[:], hdr[1:17])
	fileID := binary.BigEndian.Uint32(hdr[17:21])
	offset := int64(binary.BigEndian.Uint64(hdr[21:29]))
	payloadLen := binary.BigEndian.Uint32(hdr[29:33])

	maxLen := uint32(maxPayloadFor(msgType))
	if payloadLen > maxLen {
		return nil, fmt.Errorf("%w: %d > %d", ErrPayloadTooLarge, payloadLen, maxLen)
	}

	var payload []byte
	if payloadLen > 0 {
		payload = make([]byte, payloadLen)
		if _, err := io.ReadFull(r, payload); err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
				return nil, ErrTruncatedFrame
			}
			return nil, err
		}
	}

	return &Frame{
		MsgType:    msgType,
		TransferID: transferID,
		FileID:     fileID,
		Offset:     offset,
		Payload:    payload,
	}, nil
}

// NewJSONFrame marshals v as JSON into a control Frame.
func NewJSONFrame(msgType uint8, transferID string, v any) (*Frame, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var tid [16]byte
	if parsed, err := uuid.Parse(transferID); err == nil {
		tid = parsed
	}
	return &Frame{
		MsgType:    msgType,
		TransferID: tid,
		Payload:    payload,
	}, nil
}

// ParseTransferID converts a 16-byte TransferID into a UUID string.
func ParseTransferID(tid [16]byte) string {
	u, err := uuid.FromBytes(tid[:])
	if err != nil {
		return ""
	}
	return u.String()
}

// EncodeTransferID parses a UUID string into 16 bytes.
func EncodeTransferID(id string) [16]byte {
	var tid [16]byte
	if u, err := uuid.Parse(id); err == nil {
		tid = u
	}
	return tid
}
