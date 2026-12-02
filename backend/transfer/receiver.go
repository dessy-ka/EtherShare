package transfer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"log/slog"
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
	entry    protocol.ManifestEntry
	tempFile *files.TempFile
	hasher   hash.Hash
	written  int64
}

// Receive reads LFTP frames from r for the validated offer and writes files to disk.
func (rc *Receiver) Receive(ctx context.Context, r io.Reader, offer *protocol.FileOfferMessage, progressCh chan<- TransferProgress) (*TransferResult, error) {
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

	cleanupAll := func() {
		for _, rf := range fileMap {
			if rf.tempFile != nil {
				_ = rf.tempFile.Abort()
			}
		}
	}

	for _, entry := range offer.Files {
		tf, err := writer.CreateTempFile(offer.TransferID, entry.RelativePath)
		if err != nil {
			cleanupAll()
			return nil, err
		}
		fileMap[entry.FileID] = &openReceiveFile{
			entry:    entry,
			tempFile: tf,
			hasher:   sha256.New(),
		}
	}

	var totalReceived int64
	result := &TransferResult{
		TransferID: offer.TransferID,
	}

	for {
		select {
		case <-ctx.Done():
			cleanupAll()
			return nil, ctx.Err()
		default:
		}

		frame, err := protocol.ReadFrame(r)
		if err != nil {
			cleanupAll()
			return nil, fmt.Errorf("read frame: %w", err)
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

			if progressCh != nil {
				select {
				case progressCh <- TransferProgress{
					TransferID:       offer.TransferID,
					FileID:           frame.FileID,
					BytesTransferred: totalReceived,
					TotalBytes:       offer.TotalSize,
					SpeedBps:         tracker.GetSpeed(),
					ETASeconds:       tracker.GetETA(offer.TotalSize, totalReceived),
					Percentage:       tracker.GetPercentage(offer.TotalSize, totalReceived),
					State:            StateActive,
				}:
				default:
				}
			}

		case protocol.MsgTransferCancel:
			cleanupAll()
			return nil, fmt.Errorf("transfer cancelled by sender")

		case protocol.MsgTransferPause:
			return nil, fmt.Errorf("transfer paused")

		case protocol.MsgTransferComplete:
			// Verify SHA-256 of every file before publishing
			for _, rf := range fileMap {
				if rf.written != rf.entry.SizeBytes {
					_ = rf.tempFile.Abort()
					result.Errors = append(result.Errors, FileError{
						FileID:       rf.entry.FileID,
						RelativePath: rf.entry.RelativePath,
						Error:        fmt.Sprintf("incomplete file: got %d of %d bytes", rf.written, rf.entry.SizeBytes),
					})
					continue
				}
				actualHash := hex.EncodeToString(rf.hasher.Sum(nil))
				if rf.entry.SHA256 != "" && actualHash != rf.entry.SHA256 {
					_ = rf.tempFile.Abort()
					result.Errors = append(result.Errors, FileError{
						FileID:       rf.entry.FileID,
						RelativePath: rf.entry.RelativePath,
						Error:        "SHA-256 checksum mismatch",
					})
					continue
				}
				savedPath, err := rf.tempFile.Finalize(rc.overwritePolicy)
				if err != nil {
					result.Errors = append(result.Errors, FileError{
						FileID:       rf.entry.FileID,
						RelativePath: rf.entry.RelativePath,
						Error:        err.Error(),
					})
					continue
				}
				result.FilesReceived++
				result.TotalBytes += rf.written
				result.SavedPaths = append(result.SavedPaths, savedPath)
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
