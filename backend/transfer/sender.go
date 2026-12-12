package transfer

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"ethershare/backend/protocol"
)

const (
	DefaultChunkSize = 1024 * 1024     // 1 MiB
	MinChunkSize     = 256 * 1024      // 256 KiB
	MaxChunkSize     = 4 * 1024 * 1024 // 4 MiB
)

// Sender streams file chunks over an authenticated LFTP connection without loading full files into memory.
type Sender struct {
	chunkSize int
	logger    *slog.Logger
}

// NewSender creates a Sender with the configured chunk size (clamped to 256 KiB..4 MiB).
func NewSender(chunkSize int, logger *slog.Logger) *Sender {
	if chunkSize < MinChunkSize || chunkSize > MaxChunkSize {
		chunkSize = DefaultChunkSize
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Sender{
		chunkSize: chunkSize,
		logger:    logger.With("component", "transfer.sender"),
	}
}

// Send streams all files in t to w, emitting TransferProgress updates and honoring pause/cancel via ctx.
func (s *Sender) Send(ctx context.Context, w io.Writer, t *Transfer, resumeOffsets map[uint32]int64, progressCh chan<- TransferProgress) error {
	return s.send(ctx, func(frame *protocol.Frame) error { return protocol.WriteFrame(w, frame) }, t, resumeOffsets, progressCh)
}

// SendSession serializes every protocol frame through the authenticated session writer.
// Control messages such as pause can then safely share the connection with FILE_DATA.
func (s *Sender) SendSession(ctx context.Context, session interface{ Send(*protocol.Frame) error }, t *Transfer, resumeOffsets map[uint32]int64, progressCh chan<- TransferProgress) error {
	return s.send(ctx, session.Send, t, resumeOffsets, progressCh)
}

func (s *Sender) send(ctx context.Context, writeFrame func(*protocol.Frame) error, t *Transfer, resumeOffsets map[uint32]int64, progressCh chan<- TransferProgress) error {
	tid := protocol.EncodeTransferID(t.ID)
	tracker := NewProgressTracker()
	buf := make([]byte, s.chunkSize)

	startFrame, err := protocol.NewJSONFrame(protocol.MsgTransferStart, t.ID, protocol.TransferStatusMessage{
		TransferID: t.ID,
		Status:     string(StateActive),
	})
	if err != nil {
		return err
	}
	if err := writeFrame(startFrame); err != nil {
		return fmt.Errorf("write TRANSFER_START: %w", err)
	}

	var totalSent int64
	for i := range t.Files {
		f := &t.Files[i]
		startOffset := int64(0)
		if resumeOffsets != nil {
			if off, ok := resumeOffsets[f.ID]; ok && off > 0 && off <= f.Size {
				startOffset = off
				totalSent += off
			}
		}
		f.TransferredBytes = startOffset

		src, err := os.Open(f.SourcePath)
		if err != nil {
			return fmt.Errorf("open source file %s: %w", f.SourcePath, err)
		}
		if startOffset > 0 {
			if _, err := src.Seek(startOffset, io.SeekStart); err != nil {
				_ = src.Close()
				return fmt.Errorf("seek source file %s: %w", f.SourcePath, err)
			}
		}

		offset := startOffset
		f.State = StateActive

		for {
			select {
			case <-ctx.Done():
				_ = src.Close()
				return ctx.Err()
			default:
			}

			n, readErr := src.Read(buf)
			if n > 0 {
				frame := &protocol.Frame{
					MsgType:    protocol.MsgFileData,
					TransferID: tid,
					FileID:     f.ID,
					Offset:     offset,
					Payload:    buf[:n],
				}
				if err := writeFrame(frame); err != nil {
					_ = src.Close()
					return fmt.Errorf("write FILE_DATA: %w", err)
				}

				offset += int64(n)
				totalSent += int64(n)
				f.TransferredBytes = offset
				tracker.Update(int64(n))

				if progressCh != nil {
					select {
					case progressCh <- TransferProgress{
						TransferID:       t.ID,
						FileID:           f.ID,
						BytesTransferred: totalSent,
						TotalBytes:       t.TotalBytes,
						SpeedBps:         tracker.GetSpeed(),
						ETASeconds:       tracker.GetETA(t.TotalBytes, totalSent),
						Percentage:       tracker.GetPercentage(t.TotalBytes, totalSent),
						State:            StateActive,
					}:
					default:
					}
				}
			}

			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				_ = src.Close()
				return fmt.Errorf("read source file %s: %w", f.SourcePath, readErr)
			}
		}

		_ = src.Close()
		f.State = StateCompleted
	}

	doneFrame, err := protocol.NewJSONFrame(protocol.MsgTransferComplete, t.ID, protocol.TransferStatusMessage{
		TransferID: t.ID,
		Status:     string(StateCompleted),
	})
	if err != nil {
		return err
	}
	if err := writeFrame(doneFrame); err != nil {
		return fmt.Errorf("write TRANSFER_COMPLETE: %w", err)
	}

	if progressCh != nil {
		progressCh <- TransferProgress{
			TransferID:       t.ID,
			BytesTransferred: t.TotalBytes,
			TotalBytes:       t.TotalBytes,
			SpeedBps:         tracker.GetSpeed(),
			ETASeconds:       0,
			Percentage:       100,
			State:            StateCompleted,
		}
	}

	t.CompletedAt = time.Now()
	// State belongs to the Queue, which guards it; the receiver may be changing it right now.
	return nil
}
