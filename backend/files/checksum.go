package files

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
)

const checksumBufSize = 32 * 1024 // 32 KiB bounded buffer

// ComputeSHA256 incrementally computes the hex-encoded SHA-256 digest of a file.
func ComputeSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	return ComputeSHA256Reader(f)
}

// ComputeSHA256Reader incrementally hashes data from r using a bounded 32 KiB buffer.
func ComputeSHA256Reader(r io.Reader) (string, error) {
	h := sha256.New()
	buf := make([]byte, checksumBufSize)
	if _, err := io.CopyBuffer(h, r, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// VerifyChecksum computes the file's SHA-256 digest and compares it against expected.
func VerifyChecksum(path string, expected string) (bool, error) {
	actual, err := ComputeSHA256(path)
	if err != nil {
		return false, err
	}
	return actual == expected, nil
}
