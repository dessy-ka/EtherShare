package protocol

// LFTP protocol message types (Section 5.3).
const (
	MsgHello            uint8 = 0x01
	MsgPairRequest      uint8 = 0x02
	MsgPairResponse     uint8 = 0x03
	MsgSessionReady     uint8 = 0x04
	MsgPairInvite       uint8 = 0x05
	MsgFileOffer        uint8 = 0x10
	MsgFileAccept       uint8 = 0x11
	MsgFileReject       uint8 = 0x12
	MsgTransferStart    uint8 = 0x20
	MsgFileData         uint8 = 0x21
	MsgTransferPause    uint8 = 0x22
	MsgTransferResume   uint8 = 0x23
	MsgTransferCancel   uint8 = 0x24
	MsgTransferComplete uint8 = 0x25
	MsgTransferError    uint8 = 0x26
	MsgPing             uint8 = 0xF0
	MsgPong             uint8 = 0xF1
)

// HelloMessage exchanges identity and protocol capabilities on session setup.
type HelloMessage struct {
	ProtocolVersion uint16 `json:"protocol_version"`
	DeviceID        string `json:"device_id"`
	DeviceName      string `json:"device_name"`
	Fingerprint     string `json:"fingerprint"`
	Capabilities    uint32 `json:"capabilities"`
}

// PairMessage carries SPAKE2+ handshake steps without ever exposing the raw pairing code.
type PairMessage struct {
	Step         uint8  `json:"step"` // 1 = share, 2 = confirm
	Payload      []byte `json:"payload"`
	DeviceID     string `json:"device_id"`
	DeviceName   string `json:"device_name"`
	Fingerprint  string `json:"fingerprint"`
	ErrorMessage string `json:"error_message,omitempty"`
}

// PairInviteMessage notifies a peer that the sender opened a pairing session.
// It never contains the pairing code itself.
type PairInviteMessage struct {
	DeviceID    string `json:"device_id"`
	DeviceName  string `json:"device_name"`
	Fingerprint string `json:"fingerprint"`
	ExpiresAt   string `json:"expires_at"`
}

// Replies to a pair invite. The receiving computer answers every invite so the sender can
// tell the user what happened instead of waiting on a dialog nobody will see.
const (
	PairInviteOK       = "ok"
	PairInviteBusy     = "busy"     // already pairing with another device
	PairInviteDeclined = "declined" // the user dismissed an earlier invite from this device
	PairInviteUnknown  = "unknown"  // not a device this computer currently sees
)

// PairInviteReply is sent back over the same connection, as a MsgPairInvite frame.
type PairInviteReply struct {
	Status string `json:"status"`
}

// ManifestEntry describes one file or directory in a transfer offer.
type ManifestEntry struct {
	FileID       uint32 `json:"file_id"`
	RelativePath string `json:"relative_path"`
	SizeBytes    int64  `json:"size_bytes"`
	SHA256       string `json:"sha256"`
	Type         string `json:"type"` // "file" or "directory"
}

// FileOfferMessage proposes a file/folder transfer to the receiving peer.
type FileOfferMessage struct {
	TransferID      string          `json:"transfer_id"`
	SenderID        string          `json:"sender_id"`
	SenderName      string          `json:"sender_name"`
	ProtocolVersion uint16          `json:"protocol_version"`
	Files           []ManifestEntry `json:"files"`
	TotalSize       int64           `json:"total_size"`
}

// FileAcceptMessage confirms acceptance of an offer, optionally with resume offsets.
type FileAcceptMessage struct {
	TransferID    string           `json:"transfer_id"`
	ResumeOffsets map[uint32]int64 `json:"resume_offsets,omitempty"`
}

// TransferStatusMessage communicates pause, resume, cancel, complete, or structured errors.
type TransferStatusMessage struct {
	TransferID   string `json:"transfer_id"`
	FileID       uint32 `json:"file_id,omitempty"`
	Status       string `json:"status"`
	Offset       int64  `json:"offset,omitempty"`
	ErrorCode    string `json:"error_code,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
}

// PingPongMessage carries a Unix nanosecond timestamp for connection health checks.
type PingPongMessage struct {
	Timestamp int64 `json:"timestamp"`
}
