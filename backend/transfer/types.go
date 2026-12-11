package transfer

import (
	"errors"
	"time"
)

// TransferState represents the lifecycle state of a file transfer.
type TransferState string

var (
	ErrTransferPaused    = errors.New("transfer paused")
	ErrTransferCancelled = errors.New("transfer cancelled")
)

const (
	StatePreparing   TransferState = "preparing" // hashing the selection; in memory only
	StatePending     TransferState = "pending"
	StateQueued      TransferState = "queued"
	StateActive      TransferState = "active"
	StatePaused      TransferState = "paused"
	StateCompleted   TransferState = "completed"
	StateFailed      TransferState = "failed"
	StateCancelled   TransferState = "cancelled"
	StateInterrupted TransferState = "interrupted"
)

// TransferFile tracks one file within a transfer batch.
type TransferFile struct {
	ID               uint32        `json:"id"`
	Name             string        `json:"name"`
	RelativePath     string        `json:"relative_path"`
	SourcePath       string        `json:"source_path,omitempty"`
	DestPath         string        `json:"dest_path,omitempty"`
	Size             int64         `json:"size"`
	SHA256           string        `json:"sha256"`
	TransferredBytes int64         `json:"transferred_bytes"`
	State            TransferState `json:"state"`
	ErrorMessage     string        `json:"error_message,omitempty"`
}

// Transfer represents an outgoing or incoming transfer session.
type Transfer struct {
	ID               string         `json:"id"`
	PeerID           string         `json:"peer_id"`
	PeerName         string         `json:"peer_name"`
	Direction        string         `json:"direction"` // "send" or "receive"
	Files            []TransferFile `json:"files"`
	TotalBytes       int64          `json:"total_bytes"`
	TransferredBytes int64          `json:"transferred_bytes"`
	State            TransferState  `json:"state"`
	SpeedBps         float64        `json:"speed_bps"`
	ETASeconds       int64          `json:"eta_seconds"`
	Percentage       float64        `json:"percentage"`
	StartedAt        time.Time      `json:"started_at"`
	CompletedAt      time.Time      `json:"completed_at,omitempty"`
	ErrorMessage     string         `json:"error_message,omitempty"`
}

// TransferProgress is emitted during active chunk streaming.
type TransferProgress struct {
	TransferID       string        `json:"transfer_id"`
	FileID           uint32        `json:"file_id"`
	BytesTransferred int64         `json:"bytes_transferred"`
	TotalBytes       int64         `json:"total_bytes"`
	SpeedBps         float64       `json:"speed_bps"`
	ETASeconds       int64         `json:"eta_seconds"`
	Percentage       float64       `json:"percentage"`
	State            TransferState `json:"state"`
	SavedPath        string        `json:"saved_path,omitempty"`
}

// FileError records a per-file failure during transfer.
type FileError struct {
	FileID       uint32 `json:"file_id"`
	RelativePath string `json:"relative_path"`
	Error        string `json:"error"`
}

// TransferResult summarizes a completed or failed receive operation.
type TransferResult struct {
	TransferID    string        `json:"transfer_id"`
	FilesReceived int           `json:"files_received"`
	TotalBytes    int64         `json:"total_bytes"`
	Duration      time.Duration `json:"duration"`
	SavedPaths    []string      `json:"saved_paths"`
	Errors        []FileError   `json:"errors,omitempty"`
}
