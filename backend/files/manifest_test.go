package files

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"ethershare/backend/protocol"
)

func TestBuildManifestFolderSourcePaths(t *testing.T) {
	tmp := t.TempDir()
	folder := filepath.Join(tmp, "Project")
	sub := filepath.Join(folder, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(folder, "a.txt")
	f2 := filepath.Join(sub, "b.txt")
	if err := os.WriteFile(f1, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("world!"), 0o644); err != nil {
		t.Fatal(err)
	}

	m, err := BuildManifest("sender-1", "PC-A", []string{folder})
	if err != nil {
		t.Fatalf("BuildManifest failed: %v", err)
	}
	if len(m.Files) != 2 {
		t.Fatalf("expected 2 files, got %d", len(m.Files))
	}
	for _, entry := range m.Files {
		src, ok := m.SourcePaths[entry.FileID]
		if !ok {
			t.Fatalf("missing SourcePath for FileID %d", entry.FileID)
		}
		info, err := os.Stat(src)
		if err != nil || info.IsDir() {
			t.Fatalf("expected SourcePath %q to be a regular file, err=%v", src, err)
		}
	}
}

func TestValidateManifestRejectsDuplicateFileID(t *testing.T) {
	offer := &protocol.FileOfferMessage{
		TransferID:      "tr-1",
		SenderID:        "peer-1",
		ProtocolVersion: 1,
		TotalSize:       20,
		Files: []protocol.ManifestEntry{
			{FileID: 1, RelativePath: "a.txt", SizeBytes: 10, Type: "file"},
			{FileID: 1, RelativePath: "b.txt", SizeBytes: 10, Type: "file"},
		},
	}
	if err := ValidateManifest(offer); err == nil {
		t.Fatal("expected ValidateManifest to reject duplicate FileID")
	}
}

func TestBuildManifestDeduplicatesIdenticalSelectedBasenames(t *testing.T) {
	first, second := makeDuplicateNamedFiles(t, []byte("same content"), []byte("same content"))
	manifest, err := BuildManifest("sender", "PC", []string{first, second})
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Files) != 1 {
		t.Fatalf("identical same-name files produced %d entries, want 1", len(manifest.Files))
	}
	if manifest.TotalSize != int64(len("same content")) {
		t.Fatalf("total size = %d, want one file's size", manifest.TotalSize)
	}
	if got := manifest.SourcePaths[manifest.Files[0].FileID]; got != first {
		t.Fatalf("kept source %q, want first selected file %q", got, first)
	}
}

func TestBuildManifestRenamesDifferentContentWithSameBasename(t *testing.T) {
	first, second := makeDuplicateNamedFiles(t, []byte("first"), []byte("different second content"))
	manifest, err := BuildManifest("sender", "PC", []string{first, second})
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Files) != 2 {
		t.Fatalf("got %d entries, want 2", len(manifest.Files))
	}
	if got, want := manifest.Files[0].RelativePath, "duplicate.txt"; got != want {
		t.Fatalf("first path = %q, want %q", got, want)
	}
	if got, want := manifest.Files[1].RelativePath, "duplicate (2).txt"; got != want {
		t.Fatalf("second path = %q, want %q", got, want)
	}
	if got := manifest.SourcePaths[manifest.Files[0].FileID]; got != first {
		t.Fatalf("first source = %q, want %q", got, first)
	}
	if got := manifest.SourcePaths[manifest.Files[1].FileID]; got != second {
		t.Fatalf("second source = %q, want %q", got, second)
	}
}

func makeDuplicateNamedFiles(t *testing.T, leftData, rightData []byte) (string, string) {
	t.Helper()
	root := t.TempDir()
	left, right := filepath.Join(root, "left"), filepath.Join(root, "right")
	if err := os.MkdirAll(left, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(right, 0o755); err != nil {
		t.Fatal(err)
	}
	first, second := filepath.Join(left, "duplicate.txt"), filepath.Join(right, "duplicate.txt")
	if err := os.WriteFile(first, leftData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, rightData, 0o600); err != nil {
		t.Fatal(err)
	}
	return first, second
}

func TestValidateManifestRejectsOverflowAndBadHash(t *testing.T) {
	good := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mk := func(sizes ...int64) *protocol.FileOfferMessage {
		o := &protocol.FileOfferMessage{TransferID: "t", SenderID: "s", ProtocolVersion: 1}
		for i, sz := range sizes {
			o.Files = append(o.Files, protocol.ManifestEntry{FileID: uint32(i + 1), RelativePath: string(rune('a'+i)) + ".bin", SizeBytes: sz, SHA256: good, Type: "file"})
		}
		return o
	}
	// Four files of 2^62 wrap int64 to 0, matching TotalSize 0.
	if err := ValidateManifest(mk(1<<62, 1<<62, 1<<62, 1<<62)); err == nil {
		t.Fatal("overflowing sizes accepted")
	}
	o := mk(5)
	o.TotalSize = 5
	if err := ValidateManifest(o); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
	for _, h := range []string{"", "zz", good[:63], good[:63] + "g"} {
		o.Files[0].SHA256 = h
		if err := ValidateManifest(o); err == nil {
			t.Fatalf("hash %q accepted", h)
		}
	}
}

func TestPlanManifestDoesNotReadContentsAndHashingCanBeCancelled(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.bin")
	if err := os.WriteFile(p, bytes.Repeat([]byte("z"), 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := PlanManifest("s", "S", []string{p})
	if err != nil {
		t.Fatal(err)
	}
	if m.Files[0].SHA256 != "" || m.TotalSize != 1<<20 {
		t.Fatalf("plan hashed or mis-sized: %+v", m.Files[0])
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := m.ComputeHashes(ctx, nil); err == nil {
		t.Fatal("hashing ignored a cancelled context")
	}
	if err := m.ComputeHashes(context.Background(), nil); err != nil || len(m.Files[0].SHA256) != 64 {
		t.Fatalf("hashing failed: %v", err)
	}
}
