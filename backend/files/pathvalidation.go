package files

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	MaxPathLength   = 260
	MaxNestingDepth = 20
)

var (
	ErrInvalidPath       = errors.New("invalid relative file path")
	ErrPathTraversal     = errors.New("path traversal not permitted")
	ErrReservedFilename  = errors.New("platform-reserved filename")
	ErrDestinationEscape = errors.New("resolved path escapes destination root")
)

var windowsReservedNames = map[string]struct{}{
	"CON": {}, "PRN": {}, "AUX": {}, "NUL": {},
	"COM1": {}, "COM2": {}, "COM3": {}, "COM4": {}, "COM5": {},
	"COM6": {}, "COM7": {}, "COM8": {}, "COM9": {},
	"LPT1": {}, "LPT2": {}, "LPT3": {}, "LPT4": {}, "LPT5": {},
	"LPT6": {}, "LPT7": {}, "LPT8": {}, "LPT9": {},
}

// ValidatePath enforces safe relative path rules (Section 5.6):
// rejects absolute paths, drive letters, UNC paths, traversal segments,
// invalid characters, Windows reserved names, and excessive depth/length.
func ValidatePath(relativePath string) error {
	if relativePath == "" {
		return fmt.Errorf("%w: empty path", ErrInvalidPath)
	}
	if len(relativePath) > MaxPathLength {
		return fmt.Errorf("%w: path exceeds %d characters", ErrInvalidPath, MaxPathLength)
	}
	if strings.ContainsRune(relativePath, '\x00') {
		return fmt.Errorf("%w: null byte in path", ErrInvalidPath)
	}

	// Reject UNC paths or leading slashes
	if strings.HasPrefix(relativePath, "/") || strings.HasPrefix(relativePath, "\\") {
		return fmt.Errorf("%w: absolute or UNC path", ErrInvalidPath)
	}
	// Reject Windows drive-qualified paths (e.g. C:\foo or C:foo)
	if len(relativePath) >= 2 && relativePath[1] == ':' &&
		((relativePath[0] >= 'a' && relativePath[0] <= 'z') || (relativePath[0] >= 'A' && relativePath[0] <= 'Z')) {
		return fmt.Errorf("%w: drive-qualified path", ErrInvalidPath)
	}

	// Normalize separators to forward slash for segment inspection
	normalized := strings.ReplaceAll(relativePath, "\\", "/")
	if path.IsAbs(normalized) {
		return fmt.Errorf("%w: absolute path", ErrInvalidPath)
	}

	segments := strings.Split(normalized, "/")
	if len(segments) > MaxNestingDepth {
		return fmt.Errorf("%w: nesting depth %d exceeds %d", ErrInvalidPath, len(segments), MaxNestingDepth)
	}

	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%w: disallowed segment %q", ErrPathTraversal, seg)
		}
		if strings.ContainsAny(seg, `<>:"|?*`) {
			return fmt.Errorf("%w: invalid character in %q", ErrInvalidPath, seg)
		}
		if strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
			return fmt.Errorf("%w: trailing space or dot in %q", ErrInvalidPath, seg)
		}
		base := seg
		if dot := strings.IndexByte(seg, '.'); dot >= 0 {
			base = seg[:dot]
		}
		if _, reserved := windowsReservedNames[strings.ToUpper(base)]; reserved {
			return fmt.Errorf("%w: %q", ErrReservedFilename, seg)
		}
	}

	return nil
}

// ValidateDestination resolves destRoot and relativePath canonically (including symlinks
// and junctions on any existing ancestors) and ensures the resulting path stays strictly inside destRoot.
func ValidateDestination(destRoot string, relativePath string) (string, error) {
	if err := ValidatePath(relativePath); err != nil {
		return "", err
	}

	absRoot, err := filepath.Abs(destRoot)
	if err != nil {
		return "", fmt.Errorf("resolve destination root: %w", err)
	}
	cleanRoot := filepath.Clean(absRoot)
	if evalRoot, err := filepath.EvalSymlinks(cleanRoot); err == nil {
		cleanRoot = evalRoot
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("resolve destination root symlinks: %w", err)
	}

	relOS := filepath.FromSlash(strings.ReplaceAll(relativePath, "\\", "/"))
	cleanTarget := filepath.Clean(filepath.Join(cleanRoot, relOS))

	if !isWithinRoot(cleanRoot, cleanTarget) {
		return "", ErrDestinationEscape
	}

	// Walk each existing intermediate path component under cleanRoot and reject symlinks/reparse points.
	cur := cleanRoot
	parts := strings.Split(relOS, string(filepath.Separator))
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				break
			}
			return "", fmt.Errorf("inspect destination path: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", ErrDestinationEscape
		}
		if evalCur, err := filepath.EvalSymlinks(cur); err == nil {
			if !isWithinRoot(cleanRoot, evalCur) {
				return "", ErrDestinationEscape
			}
		}
	}

	return cleanTarget, nil
}

func isWithinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// SanitizeFileName replaces characters invalid on Windows with underscores.
func SanitizeFileName(name string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			return '_'
		default:
			if r < 32 {
				return '_'
			}
			return r
		}
	}, name)
}
