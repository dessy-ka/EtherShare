package files

import (
	"fmt"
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
	file     *os.File
	tempPath string
	destPath string
}

// CreateTempFile opens a temporary file for transferID and relativePath.
func (w *SafeWriter) CreateTempFile(transferID, relativePath string) (*TempFile, error) {
	finalPath, err := ValidateDestination(w.destDir, relativePath)
	if err != nil {
		return nil, err
	}

	safeName := SanitizeFileName(transferID + "_" + strings.ReplaceAll(relativePath, "/", "_"))
	tempPath := filepath.Join(w.tempDir, safeName+TempFileSuffix)

	f, err := os.OpenFile(tempPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create temp file: %w", err)
	}

	return &TempFile{
		file:     f,
		tempPath: tempPath,
		destPath: finalPath,
	}, nil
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

	target := t.destPath
	if _, err := os.Stat(target); err == nil {
		switch overwritePolicy {
		case "skip":
			_ = os.Remove(t.tempPath)
			return target, nil
		case "rename":
			target = uniquePath(target)
		case "overwrite":
			_ = os.Remove(target)
		default:
			target = uniquePath(target)
		}
	}

	if err := os.Rename(t.tempPath, target); err != nil {
		return "", fmt.Errorf("publish final file: %w", err)
	}
	return target, nil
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
func CleanupOrphans(tempDir string) error {
	entries, err := os.ReadDir(tempDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), TempFileSuffix) {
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
