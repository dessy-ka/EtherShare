package storage

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func historyFixture(t *testing.T) (*Database, *TransferStore, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "h.db")
	db, err := NewDatabase(dbPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(""); err != nil {
		t.Fatal(err)
	}
	return db, NewTransferStore(db), dbPath
}

func addTransfer(t *testing.T, db *Database, ts *TransferStore, id, status, file string, age time.Duration) {
	t.Helper()
	rec := TransferRecord{TransferID: id, SenderID: "a", ReceiverID: "b", Direction: "send", FileCount: 1, Status: status}
	if err := ts.CreateTransfer(rec); err != nil {
		t.Fatal(err)
	}
	if err := ts.AddTransferFile(TransferFileRecord{TransferID: id, FileName: file, RelativePath: file, Status: "pending"}); err != nil {
		t.Fatal(err)
	}
	// CreateTransfer always stamps "now"; back-date it directly.
	when := time.Now().UTC().Add(-age).Format("2006-01-02 15:04:05")
	if _, err := db.DB().Exec(`UPDATE transfers SET created_at = ?, completed_at = ? WHERE transfer_id = ?`, when, when, id); err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, ts *TransferStore) map[string]bool {
	t.Helper()
	rows, err := ts.GetTransferHistory(100, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, r := range rows {
		out[r.TransferID] = true
	}
	return out
}

func TestClearHistoryKeepsResumableAndRunningTransfers(t *testing.T) {
	db, ts, _ := historyFixture(t)
	for id, st := range map[string]string{"done": "completed", "bad": "failed", "off": "cancelled",
		"run": "active", "hold": "paused", "cut": "interrupted", "wait": "pending"} {
		addTransfer(t, db, ts, id, st, id+".txt", time.Minute)
	}
	ids, err := ts.ClearHistory()
	if err != nil || len(ids) != 3 {
		t.Fatalf("expected 3 cleared, got %v (%v)", ids, err)
	}
	left := count(t, ts)
	for _, id := range []string{"run", "hold", "cut", "wait"} {
		if !left[id] {
			t.Fatalf("%s should have been kept", id)
		}
	}
	for _, id := range []string{"done", "bad", "off"} {
		if left[id] {
			t.Fatalf("%s should have been cleared", id)
		}
	}
	if files, _ := ts.GetTransferFiles("done"); len(files) != 0 {
		t.Fatal("file rows of a cleared transfer must go too")
	}
}

func TestDeleteFinishedBeforeUsesAge(t *testing.T) {
	db, ts, _ := historyFixture(t)
	addTransfer(t, db, ts, "old", "completed", "old.txt", 40*24*time.Hour)
	addTransfer(t, db, ts, "new", "completed", "new.txt", time.Hour)
	addTransfer(t, db, ts, "oldpaused", "paused", "p.txt", 40*24*time.Hour)
	ids, err := ts.DeleteFinishedBefore(time.Now().AddDate(0, 0, -30))
	if err != nil || len(ids) != 1 || ids[0] != "old" {
		t.Fatalf("expected only 'old' deleted, got %v (%v)", ids, err)
	}
	left := count(t, ts)
	if !left["new"] || !left["oldpaused"] || left["old"] {
		t.Fatalf("unexpected rows left: %v", left)
	}
}

func TestClearedFileNamesAreGoneFromTheDatabaseFile(t *testing.T) {
	db, ts, dbPath := historyFixture(t)
	const secret = "tax-return-2026-SECRETNAME.pdf"
	addTransfer(t, db, ts, "x", "completed", secret, time.Minute)
	if _, err := ts.ClearHistory(); err != nil {
		t.Fatal(err)
	}
	if err := db.Compact(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dbPath, dbPath + "-wal"} {
		b, err := os.ReadFile(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte(secret)) {
			t.Fatalf("%s still contains the deleted file name", filepath.Base(p))
		}
	}
}
