package files

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"ethershare/backend/protocol"
	"github.com/google/uuid"
)

const (
	MaxManifestFiles      = 10000
	MaxManifestTotalBytes = int64(100) << 30 // 100 GiB aggregate cap
)

var (
	ErrManifestEmpty     = errors.New("manifest contains no files")
	ErrTooManyFiles      = errors.New("manifest exceeds maximum file count")
	ErrSizeMismatch      = errors.New("manifest total_size does not match sum of file sizes")
	ErrSymlinkNotAllowed = errors.New("symbolic links are not supported in transfers")
)

// Manifest describes a validated outgoing or incoming file/folder transfer.
type Manifest struct {
	TransferID      string                   `json:"transfer_id"`
	SenderID        string                   `json:"sender_id"`
	SenderName      string                   `json:"sender_name"`
	ProtocolVersion uint16                   `json:"protocol_version"`
	Files           []protocol.ManifestEntry `json:"files"`
	TotalSize       int64                    `json:"total_size"`
	SourcePaths     map[uint32]string        `json:"-"`
}

// BuildManifest walks the selected file/folder paths, computes SHA-256 for each file,
// and builds a validated Manifest preserving relative folder structure.
func BuildManifest(senderID, senderName string, selectedPaths []string) (*Manifest, error) {
	if len(selectedPaths) == 0 {
		return nil, ErrManifestEmpty
	}

	var entries []protocol.ManifestEntry
	sourcePaths := make(map[uint32]string)
	var totalSize int64
	var fileID uint32 = 1

	for _, p := range selectedPaths {
		info, err := os.Lstat(p)
		if err != nil {
			return nil, fmt.Errorf("stat %s: %w", p, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: %s", ErrSymlinkNotAllowed, p)
		}

		if !info.IsDir() {
			rel := filepath.Base(p)
			if err := ValidatePath(rel); err != nil {
				return nil, err
			}
			sum, err := ComputeSHA256(p)
			if err != nil {
				return nil, fmt.Errorf("checksum %s: %w", p, err)
			}
			entries = append(entries, protocol.ManifestEntry{
				FileID:       fileID,
				RelativePath: filepath.ToSlash(rel),
				SizeBytes:    info.Size(),
				SHA256:       sum,
				Type:         "file",
			})
			sourcePaths[fileID] = p
			totalSize += info.Size()
			fileID++
			if len(entries) > MaxManifestFiles {
				return nil, ErrTooManyFiles
			}
			continue
		}

		// Directory: preserve root folder name in relative paths
		parentDir := filepath.Dir(p)
		err = filepath.WalkDir(p, func(cur string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: %s", ErrSymlinkNotAllowed, cur)
			}
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(parentDir, cur)
			if err != nil {
				return err
			}
			relSlash := filepath.ToSlash(rel)
			if err := ValidatePath(relSlash); err != nil {
				return err
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			sum, err := ComputeSHA256(cur)
			if err != nil {
				return fmt.Errorf("checksum %s: %w", cur, err)
			}
			entries = append(entries, protocol.ManifestEntry{
				FileID:       fileID,
				RelativePath: relSlash,
				SizeBytes:    fi.Size(),
				SHA256:       sum,
				Type:         "file",
			})
			sourcePaths[fileID] = cur
			totalSize += fi.Size()
			fileID++
			if len(entries) > MaxManifestFiles {
				return ErrTooManyFiles
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	if len(entries) == 0 {
		return nil, ErrManifestEmpty
	}
	if err := ValidateManifest(&protocol.FileOfferMessage{
		SenderID: senderID, SenderName: senderName, ProtocolVersion: protocol.ProtocolVersion,
		Files: entries, TotalSize: totalSize,
	}); err != nil {
		return nil, fmt.Errorf("invalid selection: %w", err)
	}

	return &Manifest{
		TransferID:      uuid.NewString(),
		SenderID:        senderID,
		SenderName:      senderName,
		ProtocolVersion: protocol.ProtocolVersion,
		Files:           entries,
		TotalSize:       totalSize,
		SourcePaths:     sourcePaths,
	}, nil
}

// ValidateManifest validates an untrusted incoming FileOfferMessage.
func ValidateManifest(offer *protocol.FileOfferMessage) error {
	if offer == nil || len(offer.Files) == 0 {
		return ErrManifestEmpty
	}
	if len(offer.Files) > MaxManifestFiles {
		return ErrTooManyFiles
	}
	var sum int64
	seen := make(map[string]struct{}, len(offer.Files))
	seenIDs := make(map[uint32]struct{}, len(offer.Files))
	for _, f := range offer.Files {
		if f.FileID == 0 {
			return fmt.Errorf("%w: zero file_id for %q", ErrInvalidPath, f.RelativePath)
		}
		if _, dupID := seenIDs[f.FileID]; dupID {
			return fmt.Errorf("%w: duplicate file_id %d", ErrInvalidPath, f.FileID)
		}
		seenIDs[f.FileID] = struct{}{}
		if err := ValidatePath(f.RelativePath); err != nil {
			return err
		}
		key := strings.ToLower(f.RelativePath)
		if _, dup := seen[key]; dup {
			return fmt.Errorf("%w: duplicate path %q", ErrInvalidPath, f.RelativePath)
		}
		seen[key] = struct{}{}
		if f.SizeBytes < 0 {
			return fmt.Errorf("%w: negative size for %q", ErrInvalidPath, f.RelativePath)
		}
		sum += f.SizeBytes
	}
	if sum != offer.TotalSize {
		return ErrSizeMismatch
	}
	if sum > MaxManifestTotalBytes {
		return fmt.Errorf("%w: total size %d exceeds maximum %d", ErrInvalidPath, sum, MaxManifestTotalBytes)
	}
	return nil
}
