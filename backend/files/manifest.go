package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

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
	// Stamps record each source file's size and modification time when it was planned,
	// so a later resume can tell whether the file was edited in the meantime.
	Stamps map[uint32]SourceStamp `json:"-"`
}

// SourceStamp identifies one version of a source file.
type SourceStamp struct {
	Size    int64
	ModTime time.Time
}

// VerifySourcesUnchanged reports an error naming the first source file that was
// removed, resized or modified since it was planned.
func (m *Manifest) VerifySourcesUnchanged() error {
	for _, f := range m.Files {
		want, ok := m.Stamps[f.FileID]
		if !ok {
			continue
		}
		path := m.SourcePaths[f.FileID]
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("source %q is unavailable: %w", path, err)
		}
		if info.Size() != want.Size || !info.ModTime().Equal(want.ModTime) {
			return fmt.Errorf("source %q changed since it was selected; select it again", path)
		}
	}
	return nil
}

// BuildManifest plans and fully hashes a manifest in one blocking call.
func BuildManifest(senderID, senderName string, selectedPaths []string) (*Manifest, error) {
	m, err := PlanManifest(senderID, senderName, selectedPaths)
	if err != nil {
		return nil, err
	}
	if err := m.ComputeHashes(context.Background(), nil); err != nil {
		return nil, err
	}
	return m, nil
}

// PlanManifest walks the selected file/folder paths and records names and sizes
// (preserving relative folder structure) without reading file contents, so it is fast
// and reports bad selections immediately. Call ComputeHashes to finish the manifest.
func PlanManifest(senderID, senderName string, selectedPaths []string) (*Manifest, error) {
	if len(selectedPaths) == 0 {
		return nil, ErrManifestEmpty
	}

	var entries []protocol.ManifestEntry
	sourcePaths := make(map[uint32]string)
	stamps := make(map[uint32]SourceStamp)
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
			entries = append(entries, protocol.ManifestEntry{
				FileID:       fileID,
				RelativePath: filepath.ToSlash(rel),
				SizeBytes:    info.Size(),
				Type:         "file",
			})
			sourcePaths[fileID] = p
			stamps[fileID] = SourceStamp{Size: info.Size(), ModTime: info.ModTime()}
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
			entries = append(entries, protocol.ManifestEntry{
				FileID:       fileID,
				RelativePath: relSlash,
				SizeBytes:    fi.Size(),
				Type:         "file",
			})
			sourcePaths[fileID] = cur
			stamps[fileID] = SourceStamp{Size: fi.Size(), ModTime: fi.ModTime()}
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

	if totalSize > MaxManifestTotalBytes {
		return nil, fmt.Errorf("invalid selection: total size exceeds maximum %d bytes", MaxManifestTotalBytes)
	}

	return &Manifest{
		TransferID:      uuid.NewString(),
		SenderID:        senderID,
		SenderName:      senderName,
		ProtocolVersion: protocol.ProtocolVersion,
		Files:           entries,
		TotalSize:       totalSize,
		SourcePaths:     sourcePaths,
		Stamps:          stamps,
	}, nil
}

// ComputeHashes fills in every file's SHA-256 (the slow part for big selections),
// drops duplicate same-path files, and validates the finished manifest. progress, if
// set, receives the bytes hashed so far; ctx aborts hashing between reads.
func (m *Manifest) ComputeHashes(ctx context.Context, progress func(hashed int64)) error {
	var hashed int64
	for i := range m.Files {
		src := m.SourcePaths[m.Files[i].FileID]
		sum, err := ComputeSHA256Ctx(ctx, src, func(n int) {
			hashed += int64(n)
			if progress != nil {
				progress(hashed)
			}
		})
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("checksum %s: %w", src, err)
		}
		m.Files[i].SHA256 = sum
	}
	entries, sources, total := resolveDestinationCollisions(m.Files, m.SourcePaths)
	if err := ValidateManifest(&protocol.FileOfferMessage{
		SenderID: m.SenderID, SenderName: m.SenderName, ProtocolVersion: protocol.ProtocolVersion,
		Files: entries, TotalSize: total,
	}); err != nil {
		return fmt.Errorf("invalid selection: %w", err)
	}
	m.Files, m.SourcePaths, m.TotalSize = entries, sources, total
	// A file edited while it was being hashed would not match its recorded hash.
	return m.VerifySourcesUnchanged()
}

// resolveDestinationCollisions keeps same-path files with identical content once and
// gives differing content a deterministic, non-conflicting filename.
func resolveDestinationCollisions(entries []protocol.ManifestEntry, sources map[uint32]string) ([]protocol.ManifestEntry, map[uint32]string, int64) {
	type selectedFile struct {
		entry  protocol.ManifestEntry
		source string
	}
	resolved := make([]selectedFile, 0, len(entries))
	byPath := make(map[string]int, len(entries))
	for _, entry := range entries {
		source := sources[entry.FileID]
		key := strings.ToLower(entry.RelativePath)
		if existingIndex, exists := byPath[key]; exists {
			existing := resolved[existingIndex].entry
			if existing.SizeBytes == entry.SizeBytes && existing.SHA256 == entry.SHA256 {
				continue
			}
			dir, base := path.Split(entry.RelativePath)
			ext := path.Ext(base)
			stem := strings.TrimSuffix(base, ext)
			for suffix := 2; ; suffix++ {
				candidate := path.Join(dir, fmt.Sprintf("%s (%d)%s", stem, suffix, ext))
				candidateKey := strings.ToLower(candidate)
				if occupiedIndex, occupied := byPath[candidateKey]; occupied {
					occupiedEntry := resolved[occupiedIndex].entry
					if occupiedEntry.SizeBytes == entry.SizeBytes && occupiedEntry.SHA256 == entry.SHA256 {
						entry.RelativePath = candidate
						key = candidateKey
						break
					}
					continue
				}
				entry.RelativePath = candidate
				key = candidateKey
				break
			}
			if existingIndex, exists := byPath[key]; exists {
				existing := resolved[existingIndex].entry
				if existing.SizeBytes == entry.SizeBytes && existing.SHA256 == entry.SHA256 {
					continue
				}
			}
		}
		entry.FileID = uint32(len(resolved) + 1)
		byPath[key] = len(resolved)
		resolved = append(resolved, selectedFile{entry: entry, source: source})
	}
	finalEntries := make([]protocol.ManifestEntry, 0, len(resolved))
	finalSources := make(map[uint32]string, len(resolved))
	var total int64
	for i, selected := range resolved {
		entry := selected.entry
		entry.FileID = uint32(i + 1)
		finalEntries = append(finalEntries, entry)
		finalSources[entry.FileID] = selected.source
		total += entry.SizeBytes
	}
	return finalEntries, finalSources, total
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
		if len(f.SHA256) != sha256.Size*2 {
			return fmt.Errorf("%w: missing or malformed sha256 for %q", ErrInvalidPath, f.RelativePath)
		}
		if _, err := hex.DecodeString(f.SHA256); err != nil {
			return fmt.Errorf("%w: malformed sha256 for %q", ErrInvalidPath, f.RelativePath)
		}
		if f.SizeBytes > MaxManifestTotalBytes-sum {
			return fmt.Errorf("%w: total size exceeds maximum %d", ErrInvalidPath, int64(MaxManifestTotalBytes))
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
