package transfer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"os"
	"time"

	"ethershare/backend/files"
	"ethershare/backend/protocol"
)

// Receiver writes incoming FILE_DATA frames to temporary files, verifies SHA-256
// checksums, and atomically publishes verified files to the destination directory.
type Receiver struct {
	destDir         string
	tempDir         string
	overwritePolicy string
	logger          *slog.Logger

	// LocalStop, if set, reports why this side asked the sender to stop: ErrTransferPaused,
	// ErrTransferCancelled, or nil. It is consulted when the stream ends early.
	LocalStop func() error

	// BeginFinish, if set, is called when the sender's final frame arrives. It returns the
	// pause or cancel this side already asked for, which then wins over completing; if it
	// returns nil, the transfer completes and can no longer be stopped.
	BeginFinish func() error
}

// NewReceiver creates a Receiver for destDir and tempDir.
func NewReceiver(destDir, tempDir, overwritePolicy string, logger *slog.Logger) *Receiver {
	if overwritePolicy == "" {
		overwritePolicy = "rename"
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Receiver{
		destDir:         destDir,
		tempDir:         tempDir,
		overwritePolicy: overwritePolicy,
		logger:          logger.With("component", "transfer.receiver"),
	}
}

type openReceiveFile struct {
	entry     protocol.ManifestEntry
	tempFile  *files.TempFile
	hasher    hash.Hash
	written   int64
	finalized bool
	savedPath string
}

// ComputeResumeOffsets inspects tempDir for valid partial files matching offer.
func (rc *Receiver) ComputeResumeOffsets(offer *protocol.FileOfferMessage) map[uint32]int64 {
	writer, err := files.NewSafeWriter(rc.destDir, rc.tempDir, rc.logger)
	if err != nil {
		return nil
	}
	offsets := make(map[uint32]int64)
	for _, entry := range offer.Files {
		if off := writer.PartialOffset(offer.TransferID, entry.FileID, entry.RelativePath, entry.SizeBytes); off > 0 {
			offsets[entry.FileID] = off
		}
	}
	return offsets
}

// Receive reads LFTP frames from r for the validated offer and writes files to disk.
// Temp files are opened lazily per FileID and finalized as each file completes to bound open file handles.
func (rc *Receiver) Receive(ctx context.Context, r io.Reader, offer *protocol.FileOfferMessage, resumeOffsets map[uint32]int64, progressCh chan<- TransferProgress) (*TransferResult, error) {
	return rc.ReceiveWithCompleted(ctx, r, offer, resumeOffsets, nil, progressCh)
}

// ReceiveWithCompleted resumes partial files and skips verified files already published for this transfer.
func (rc *Receiver) ReceiveWithCompleted(ctx context.Context, r io.Reader, offer *protocol.FileOfferMessage, resumeOffsets map[uint32]int64, completedPaths map[uint32]string, progressCh chan<- TransferProgress) (*TransferResult, error) {
	if err := files.ValidateManifest(offer); err != nil {
		return nil, fmt.Errorf("invalid manifest: %w", err)
	}

	writer, err := files.NewSafeWriter(rc.destDir, rc.tempDir, rc.logger)
	if err != nil {
		return nil, err
	}

	started := time.Now()
	tracker := NewProgressTracker()
	fileMap := make(map[uint32]*openReceiveFile, len(offer.Files))

	var totalReceived int64
	for _, entry := range offer.Files {
		var off int64
		if resumeOffsets != nil {
			off = resumeOffsets[entry.FileID]
		}
		totalReceived += off
		rf := &openReceiveFile{entry: entry, written: off}
		if path := completedPaths[entry.FileID]; path != "" {
			rf.finalized = true
			rf.savedPath = path
			rf.written = entry.SizeBytes
			totalReceived += entry.SizeBytes - off
		}
		fileMap[entry.FileID] = rf
	}

	cleanupAll := func() {
		for _, rf := range fileMap {
			if rf.tempFile != nil && !rf.finalized {
				_ = rf.tempFile.Abort()
				rf.tempFile = nil
			}
		}
	}

	ensureOpen := func(rf *openReceiveFile) error {
		if rf.tempFile != nil {
			return nil
		}
		resume := rf.written > 0
		tf, offset, err := writer.CreateTempFile(offer.TransferID, rf.entry.FileID, rf.entry.RelativePath, resume)
		if err != nil {
			return err
		}
		h := sha256.New()
		if resume && offset > 0 {
			if existing, err := os.Open(tf.Path()); err == nil {
				buf := make([]byte, 32*1024)
				_, _ = io.CopyBuffer(h, io.LimitReader(existing, offset), buf)
				_ = existing.Close()
			}
			rf.written = offset
		}
		rf.tempFile = tf
		rf.hasher = h
		return nil
	}

	finalizeEntry := func(rf *openReceiveFile) error {
		if rf.finalized {
			return nil
		}
		if err := ensureOpen(rf); err != nil {
			return err
		}
		if rf.written != rf.entry.SizeBytes {
			_ = rf.tempFile.Abort()
			rf.tempFile = nil
			return fmt.Errorf("incomplete file: got %d of %d bytes", rf.written, rf.entry.SizeBytes)
		}
		actualHash := hex.EncodeToString(rf.hasher.Sum(nil))
		if actualHash != rf.entry.SHA256 {
			_ = rf.tempFile.Abort()
			rf.tempFile = nil
			return fmt.Errorf("SHA-256 checksum mismatch")
		}
		savedPath, err := rf.tempFile.Finalize(rc.overwritePolicy)
		rf.tempFile = nil
		if err != nil {
			return err
		}
		rf.finalized = true
		rf.savedPath = savedPath
		return nil
	}

	result := &TransferResult{TransferID: offer.TransferID}
	for _, rf := range fileMap {
		if rf.finalized {
			result.FilesReceived++
			result.TotalBytes += rf.entry.SizeBytes
			result.SavedPaths = append(result.SavedPaths, rf.savedPath)
		}
	}

	for {
		select {
		case <-ctx.Done():
			for _, rf := range fileMap {
				if rf.tempFile != nil && !rf.finalized {
					_ = rf.tempFile.Preserve()
					rf.tempFile = nil
				}
			}
			return result, ctx.Err()
		default:
		}

		frame, err := protocol.ReadFrame(r)
		if err != nil {
			var stop error
			if rc.LocalStop != nil {
				stop = rc.LocalStop()
			}
			if errors.Is(stop, ErrTransferCancelled) {
				cleanupAll()
				return nil, ErrTransferCancelled
			}
			for _, rf := range fileMap {
				if rf.tempFile != nil && !rf.finalized {
					_ = rf.tempFile.Preserve()
					rf.tempFile = nil
				}
			}
			if stop != nil {
				return nil, stop
			}
			return result, fmt.Errorf("read frame: %w", err)
		}

		// Frames the sender had already queued keep arriving after we asked it to stop;
		// honour our own pause or cancel now instead of finishing (and publishing) files.
		if rc.LocalStop != nil {
			if stop := rc.LocalStop(); stop != nil {
				if errors.Is(stop, ErrTransferCancelled) {
					cleanupAll()
					return nil, ErrTransferCancelled
				}
				for _, rf := range fileMap {
					if rf.tempFile != nil && !rf.finalized {
						_ = rf.tempFile.Preserve()
						rf.tempFile = nil
					}
				}
				return nil, stop
			}
		}

		switch frame.MsgType {
		case protocol.MsgTransferStart:
			continue

		case protocol.MsgFileData:
			rf, ok := fileMap[frame.FileID]
			if !ok {
				cleanupAll()
				return nil, fmt.Errorf("received data for unknown file_id %d", frame.FileID)
			}
			if rf.finalized {
				cleanupAll()
				return nil, fmt.Errorf("received extra data for already completed file_id %d", frame.FileID)
			}
			if err := ensureOpen(rf); err != nil {
				cleanupAll()
				return nil, err
			}
			if frame.Offset != rf.written {
				cleanupAll()
				return nil, fmt.Errorf("unexpected chunk offset %d (expected %d) for %s", frame.Offset, rf.written, rf.entry.RelativePath)
			}
			if rf.written+int64(len(frame.Payload)) > rf.entry.SizeBytes {
				cleanupAll()
				return nil, fmt.Errorf("received data exceeds declared file size for %s", rf.entry.RelativePath)
			}

			n, err := rf.tempFile.Write(frame.Payload)
			if err != nil {
				cleanupAll()
				return nil, fmt.Errorf("write temp file: %w", err)
			}
			_, _ = rf.hasher.Write(frame.Payload[:n])
			rf.written += int64(n)
			totalReceived += int64(n)
			tracker.Update(int64(n))

			// Close and publish immediately once this file reaches its full size
			if rf.written == rf.entry.SizeBytes {
				if err := finalizeEntry(rf); err != nil {
					cleanupAll()
					return nil, err
				}
				result.FilesReceived++
				result.TotalBytes += rf.written
				result.SavedPaths = append(result.SavedPaths, rf.savedPath)
			}

			if progressCh != nil {
				state := StateActive
				completedPath := ""
				if rf.finalized {
					state = StateCompleted
					completedPath = rf.savedPath
				}
				p := TransferProgress{TransferID: offer.TransferID, FileID: frame.FileID, BytesTransferred: totalReceived, TotalBytes: offer.TotalSize, SpeedBps: tracker.GetSpeed(), ETASeconds: tracker.GetETA(offer.TotalSize, totalReceived), Percentage: tracker.GetPercentage(offer.TotalSize, totalReceived), State: state, SavedPath: completedPath}
				if rf.finalized {
					progressCh <- p
				} else {
					select {
					case progressCh <- p:
					default:
					}
				}
			}

		case protocol.MsgTransferCancel:
			cleanupAll()
			return nil, fmt.Errorf("%w by sender", ErrTransferCancelled)

		case protocol.MsgTransferPause:
			for _, rf := range fileMap {
				if rf.tempFile != nil && !rf.finalized {
					if err := rf.tempFile.Preserve(); err != nil {
						cleanupAll()
						return nil, err
					}
					rf.tempFile = nil
				}
			}
			return nil, ErrTransferPaused

		case protocol.MsgTransferComplete:
			if rc.BeginFinish != nil {
				if stop := rc.BeginFinish(); stop != nil {
					if errors.Is(stop, ErrTransferCancelled) {
						cleanupAll()
						return nil, ErrTransferCancelled
					}
					for _, rf := range fileMap {
						if rf.tempFile != nil && !rf.finalized {
							_ = rf.tempFile.Preserve()
							rf.tempFile = nil
						}
					}
					return nil, stop
				}
			}
			for _, rf := range fileMap {
				if rf.finalized {
					continue
				}
				if err := finalizeEntry(rf); err != nil {
					result.Errors = append(result.Errors, FileError{
						FileID:       rf.entry.FileID,
						RelativePath: rf.entry.RelativePath,
						Error:        err.Error(),
					})
					continue
				}
				result.FilesReceived++
				result.TotalBytes += rf.written
				result.SavedPaths = append(result.SavedPaths, rf.savedPath)
				if progressCh != nil {
					progressCh <- TransferProgress{TransferID: offer.TransferID, FileID: rf.entry.FileID, BytesTransferred: totalReceived, TotalBytes: offer.TotalSize, Percentage: 100, State: StateCompleted, SavedPath: rf.savedPath}
				}
			}

			result.Duration = time.Since(started)
			if len(result.Errors) > 0 {
				return result, fmt.Errorf("%d file(s) failed verification", len(result.Errors))
			}

			if progressCh != nil {
				progressCh <- TransferProgress{
					TransferID:       offer.TransferID,
					BytesTransferred: offer.TotalSize,
					TotalBytes:       offer.TotalSize,
					SpeedBps:         tracker.GetSpeed(),
					ETASeconds:       0,
					Percentage:       100,
					State:            StateCompleted,
				}
			}
			return result, nil

		case protocol.MsgPing:
			continue

		default:
			if !protocol.IsKnownMessageType(frame.MsgType) {
				rc.logger.Debug("ignoring unknown message type", "msg_type", frame.MsgType)
				continue
			}
		}
	}
}
