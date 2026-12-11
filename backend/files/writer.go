package files

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

const TempFileSuffix = ".ethershare.tmp"

// SafeWriter writes incoming files to a managed temporary location and atomically
// moves them to their validated final destination after SHA-256 verification.
type SafeWriter struct {
	destDir string
	tempDir string
	logger  *slog.Logger
}

// NewSafeWriter creates a SafeWriter and ensures destDir and tempDir exist.
func NewSafeWriter(destDir, tempDir string, logger *slog.Logger) (*SafeWriter, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return nil, fmt.Errorf("create destination dir: %w", err)
	}
	if err := os.MkdirAll(tempDir, 0o700); err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	return &SafeWriter{
		destDir: destDir,
		tempDir: tempDir,
		logger:  logger.With("component", "files.writer"),
	}, nil
}

// TempFile represents an open partial/temporary file on disk.
type TempFile struct {
	file         *os.File
	tempPath     string
	destRoot     string
	relativePath string
	destPath     string
}

// CreateTempFile opens or resumes a temporary file for transferID, fileID, and relativePath.
// Uses a collision-free name incorporating fileID and a hash of relativePath.
func (w *SafeWriter) CreateTempFile(transferID string, fileID uint32, relativePath string, resume bool) (*TempFile, int64, error) {
	finalPath, err := ValidateDestination(w.destDir, relativePath)
	if err != nil {
		return nil, 0, err
	}

	tempPath := w.TempPathFor(transferID, fileID, relativePath)
	flags := os.O_CREATE | os.O_RDWR
	if !resume {
		flags |= os.O_TRUNC
	}

	f, err := os.OpenFile(tempPath, flags, 0o600)
	if err != nil {
		return nil, 0, fmt.Errorf("create temp file: %w", err)
	}

	var offset int64
	if resume {
		if info, statErr := f.Stat(); statErr == nil {
			offset = info.Size()
			if _, seekErr := f.Seek(offset, io.SeekStart); seekErr != nil {
				_ = f.Close()
				return nil, 0, seekErr
			}
		}
	}

	return &TempFile{
		file:         f,
		tempPath:     tempPath,
		destRoot:     w.destDir,
		relativePath: relativePath,
		destPath:     finalPath,
	}, offset, nil
}

// TempPathFor returns the deterministic, collision-free temp file path for a transfer entry.
func (w *SafeWriter) TempPathFor(transferID string, fileID uint32, relativePath string) string {
	pathSum := sha256.Sum256([]byte(relativePath))
	safeTID := SanitizeFileName(transferID)
	name := fmt.Sprintf("%s_%d_%s%s", safeTID, fileID, hex.EncodeToString(pathSum[:8]), TempFileSuffix)
	return filepath.Join(w.tempDir, name)
}

// PartialOffset returns the existing partial byte size for a file if a valid temp file exists.
func (w *SafeWriter) PartialOffset(transferID string, fileID uint32, relativePath string, maxSize int64) int64 {
	info, err := os.Stat(w.TempPathFor(transferID, fileID, relativePath))
	if err != nil || info.IsDir() {
		return 0
	}
	sz := info.Size()
	if sz <= 0 || sz > maxSize {
		return 0
	}
	return sz
}

// Write writes bytes to the temporary file.
func (t *TempFile) Write(p []byte) (int, error) {
	return t.file.Write(p)
}

// Path returns the temporary file's path on disk.
func (t *TempFile) Path() string {
	return t.tempPath
}

// DestPath returns the validated final destination path.
func (t *TempFile) DestPath() string {
	return t.destPath
}

// Finalize closes the temp file, creates destination parent directories, and atomically
// renames it to the final destination (or handles conflict policy).
func (t *TempFile) Finalize(overwritePolicy string) (string, error) {
	if err := t.file.Sync(); err != nil {
		_ = t.file.Close()
		return "", err
	}
	if err := t.file.Close(); err != nil {
		return "", err
	}

	if err := os.MkdirAll(filepath.Dir(t.destPath), 0o755); err != nil {
		return "", fmt.Errorf("create destination parent dir: %w", err)
	}

	// Re-validate after creating parent directories to ensure no symlink/junction escape.
	validatedTarget, err := ValidateDestination(t.destRoot, t.relativePath)
	if err != nil {
		return "", err
	}

	target := validatedTarget
	if info, err := os.Lstat(target); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", ErrDestinationEscape
		}
		switch overwritePolicy {
		case "skip":
			_ = os.Remove(t.tempPath)
			return target, nil
		case "rename":
			target = uniquePath(target)
		case "overwrite":
			// Replaced atomically by the rename below; removing first would lose
			// the existing file if the publish then fails.
		default:
			target = uniquePath(target)
		}
	}

	if err := os.Rename(t.tempPath, target); err != nil {
		// The temp dir (app data) and the destination can live on different
		// volumes, where rename fails; fall back to copy-then-replace.
		if cerr := copyAcrossVolumes(t.tempPath, target); cerr != nil {
			return "", fmt.Errorf("publish final file: %w (copy fallback: %v)", err, cerr)
		}
		_ = os.Remove(t.tempPath)
	}
	return target, nil
}

// copyAcrossVolumes copies src next to dst under a temporary name, syncs it and
// renames it into place so dst is never observed half-written.
func copyAcrossVolumes(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	part := dst + TempFileSuffix
	out, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(part)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(part)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(part)
		return err
	}
	if err := os.Rename(part, dst); err != nil {
		_ = os.Remove(part)
		return err
	}
	return nil
}

// Preserve flushes and closes a partial file while leaving it available for resume.
func (t *TempFile) Preserve() error {
	if t.file == nil {
		return nil
	}
	if err := t.file.Sync(); err != nil {
		_ = t.file.Close()
		t.file = nil
		return err
	}
	err := t.file.Close()
	t.file = nil
	return err
}

// Abort closes and deletes the temporary file.
func (t *TempFile) Abort() error {
	if t.file != nil {
		_ = t.file.Close()
	}
	if t.tempPath != "" {
		return os.Remove(t.tempPath)
	}
	return nil
}

// CleanupOrphans removes abandoned .ethershare.tmp files in tempDir.
func CleanupOrphans(tempDir string, keepTransferIDs ...string) error {
	entries, err := os.ReadDir(tempDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	keep := make(map[string]struct{}, len(keepTransferIDs))
	for _, id := range keepTransferIDs {
		keep[SanitizeFileName(id)+"_"] = struct{}{}
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), TempFileSuffix) {
			continue
		}
		preserve := false
		for prefix := range keep {
			if strings.HasPrefix(e.Name(), prefix) {
				preserve = true
				break
			}
		}
		if !preserve {
			_ = os.Remove(filepath.Join(tempDir, e.Name()))
		}
	}
	return nil
}

func uniquePath(p string) string {
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 1; i < 10000; i++ {
		cand := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			return cand
		}
	}
	return p
}

// RemoveTransferTemps deletes every partial file belonging to one transfer.
func RemoveTransferTemps(tempDir, transferID string) {
	prefix := SanitizeFileName(transferID) + "_"
	entries, err := os.ReadDir(tempDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), TempFileSuffix) {
			_ = os.Remove(filepath.Join(tempDir, e.Name()))
		}
	}
}
