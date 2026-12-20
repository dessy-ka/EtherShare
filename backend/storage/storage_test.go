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
	if err := ds.AddTrustedDevice("peer-1", "PC-B", "fp-abc"); err != nil {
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
		SourcePath:   filepath.Join(t.TempDir(), "doc.pdf"),
		FileSize:     1024,
		SHA256:       "deadbeef",
		Status:       "completed",
	}); err != nil {
		t.Fatalf("AddTransferFile failed: %v", err)
	}
	if err := ts.CompleteTransfer("tr-1"); err != nil {
		t.Fatalf("CompleteTransfer failed: %v", err)
	}
	files, err := ts.GetTransferFiles("tr-1")
	if err != nil || len(files) != 1 || files[0].SourcePath == "" {
		t.Fatalf("source path did not persist: %+v (%v)", files, err)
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

func TestMigrateAddsSourcePathToExistingDatabase(t *testing.T) {
	db, err := NewDatabase(filepath.Join(t.TempDir(), "old.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.DB().Exec(`CREATE TABLE transfers (transfer_id TEXT PRIMARY KEY); CREATE TABLE transfer_files (id INTEGER PRIMARY KEY, transfer_id TEXT, file_name TEXT, relative_path TEXT, file_size INTEGER, sha256 TEXT, transferred_bytes INTEGER, status TEXT, error_message TEXT);`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(""); err != nil {
		t.Fatalf("upgrade old database: %v", err)
	}
	if err := db.Migrate(""); err != nil {
		t.Fatalf("second migration should be idempotent: %v", err)
	}
	var found int
	if err := db.DB().QueryRow(`SELECT COUNT(*) FROM pragma_table_info('transfer_files') WHERE name='source_path'`).Scan(&found); err != nil {
		t.Fatal(err)
	}
	if found != 1 {
		t.Fatal("source_path column was not added")
	}
}

func TestStartTransferRetryUpsertsFilesAndPreservesCompletedDestination(t *testing.T) {
	db, err := NewDatabase(filepath.Join(t.TempDir(), "retry.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(""); err != nil {
		t.Fatal(err)
	}
	store := NewTransferStore(db)
	record := TransferRecord{TransferID: "retry-1", SenderID: "sender", ReceiverID: "receiver", Direction: "receive", TotalBytes: 8, FileCount: 2, Status: "active"}
	completedPath := filepath.Join(t.TempDir(), "one.txt")
	files := []TransferFileRecord{
		{TransferID: "retry-1", FileID: 1, FileName: "one.txt", RelativePath: "folder/one.txt", DestPath: completedPath, FileSize: 3, SHA256: "hash-one", TransferredBytes: 3, Status: "completed"},
		{TransferID: "retry-1", FileID: 2, FileName: "two.txt", RelativePath: "folder/two.txt", FileSize: 5, SHA256: "hash-two", Status: "pending"},
	}
	if err := store.StartTransfer(record, files); err != nil {
		t.Fatal(err)
	}
	if err := store.StartTransfer(record, files); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetTransferFiles("retry-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("retry rows = %d, want exactly 2", len(got))
	}
	if got[0].Status != "completed" || got[0].DestPath != completedPath {
		t.Fatalf("completed file state was lost across retry: %+v", got[0])
	}
}

func TestMigrationDeduplicatesLegacyRetryRows(t *testing.T) {
	db, err := NewDatabase(filepath.Join(t.TempDir(), "legacy-retry.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(""); err != nil {
		t.Fatal(err)
	}
	store := NewTransferStore(db)
	if err := store.CreateTransfer(TransferRecord{TransferID: "legacy-retry", SenderID: "sender", ReceiverID: "receiver", Direction: "receive", TotalBytes: 3, FileCount: 1, Status: "interrupted"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB().Exec(`DROP INDEX idx_transfer_files_transfer_file_id`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB().Exec(`INSERT INTO transfer_files (transfer_id,file_id,file_name,relative_path,file_size,sha256,transferred_bytes,status,dest_path) VALUES
		('legacy-retry',1,'same.txt','same.txt',3,'hash',3,'completed','C:/received/same.txt'),
		('legacy-retry',1,'same.txt','same.txt',3,'hash',0,'failed','')`); err != nil {
		t.Fatal(err)
	}
	if err := db.ensureTransferRetryColumns(); err != nil {
		t.Fatalf("upgrade duplicate retry history: %v", err)
	}
	got, err := store.GetTransferFiles("legacy-retry")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Status != "completed" || got[0].DestPath != "C:/received/same.txt" {
		t.Fatalf("migration did not retain the completed file row: %+v", got)
	}
}

func TestOldDatabaseWithNicknameColumnIsUpgraded(t *testing.T) {
	db, err := NewDatabase(filepath.Join(t.TempDir(), "old.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// A database created by an earlier version, with the nickname column and a trusted device.
	if _, err := db.DB().Exec(`
		CREATE TABLE devices (id INTEGER PRIMARY KEY AUTOINCREMENT, device_id TEXT UNIQUE NOT NULL,
			device_name TEXT NOT NULL, platform TEXT DEFAULT 'windows', public_key_fingerprint TEXT,
			last_seen DATETIME, created_at DATETIME DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE trusted_devices (id INTEGER PRIMARY KEY AUTOINCREMENT,
			device_id TEXT UNIQUE NOT NULL REFERENCES devices(device_id) ON DELETE CASCADE,
			trusted_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, nickname TEXT,
			auto_accept BOOLEAN DEFAULT 0, status TEXT DEFAULT 'active' CHECK(status IN ('active','revoked')));
		INSERT INTO devices (device_id, device_name, public_key_fingerprint, last_seen) VALUES ('peer-1','PC-B','fp', CURRENT_TIMESTAMP);
		INSERT INTO trusted_devices (device_id, nickname) VALUES ('peer-1','Office');
	`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // twice: the upgrade must be safe to repeat
		if err := db.Migrate(""); err != nil {
			t.Fatalf("Migrate run %d: %v", i+1, err)
		}
	}
	if _, err := db.DB().Exec(`SELECT nickname FROM trusted_devices`); err == nil {
		t.Fatal("nickname column should have been dropped")
	}
	ds := NewDeviceStore(db)
	got, err := ds.GetTrustedDevices()
	if err != nil || len(got) != 1 || got[0].DeviceID != "peer-1" {
		t.Fatalf("trusted device lost in upgrade: %v (%v)", got, err)
	}
}
