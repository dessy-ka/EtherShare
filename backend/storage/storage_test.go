package storage

import (
	"path/filepath"
	"testing"
	"time"
)

func TestSQLiteStoresCRUD(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := NewDatabase(dbPath, nil)
	if err != nil {
		t.Fatalf("NewDatabase failed: %v", err)
	}
	defer db.Close()

	if err := db.Migrate(""); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}

	ds := NewDeviceStore(db)
	if err := ds.AddTrustedDevice("peer-1", "PC-B", "fp-abc", "Office"); err != nil {
		t.Fatalf("AddTrustedDevice failed: %v", err)
	}
	if !ds.IsTrusted("peer-1") {
		t.Fatal("expected peer-1 to be trusted")
	}
	trusted, err := ds.GetTrustedDevices()
	if err != nil || len(trusted) != 1 {
		t.Fatalf("expected 1 trusted device, got %d (%v)", len(trusted), err)
	}

	ts := NewTransferStore(db)
	if err := ts.CreateTransfer(TransferRecord{
		TransferID: "tr-1",
		SenderID:   "self",
		ReceiverID: "peer-1",
		Direction:  "send",
		TotalBytes: 1024,
		FileCount:  1,
		Status:     "active",
		CreatedAt:  time.Now(),
	}); err != nil {
		t.Fatalf("CreateTransfer failed: %v", err)
	}
	if err := ts.AddTransferFile(TransferFileRecord{
		TransferID:   "tr-1",
		FileName:     "doc.pdf",
		RelativePath: "doc.pdf",
		FileSize:     1024,
		SHA256:       "deadbeef",
		Status:       "completed",
	}); err != nil {
		t.Fatalf("AddTransferFile failed: %v", err)
	}
	if err := ts.CompleteTransfer("tr-1"); err != nil {
		t.Fatalf("CompleteTransfer failed: %v", err)
	}
	hist, err := ts.GetTransferHistory(10, 0)
	if err != nil || len(hist) != 1 || hist[0].Status != "completed" {
		t.Fatalf("unexpected transfer history: %+v (%v)", hist, err)
	}

	ss := NewSettingsStore(db)
	if err := ss.Set("auto_accept_trusted", "1"); err != nil {
		t.Fatal(err)
	}
	if got := ss.GetWithDefault("auto_accept_trusted", "0"); got != "1" {
		t.Fatalf("expected setting '1', got %q", got)
	}
}
