package files

import (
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
