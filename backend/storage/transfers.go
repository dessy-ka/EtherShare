package storage

import (
	"database/sql"
	"time"
)

// TransferRecord represents a persisted transfer row in SQLite.
type TransferRecord struct {
	ID               int64      `json:"id"`
	TransferID       string     `json:"transfer_id"`
	SenderID         string     `json:"sender_id"`
	ReceiverID       string     `json:"receiver_id"`
	Direction        string     `json:"direction"`
	TotalBytes       int64      `json:"total_bytes"`
	TransferredBytes int64      `json:"transferred_bytes"`
	FileCount        int        `json:"file_count"`
	Status           string     `json:"status"`
	ErrorMessage     string     `json:"error_message,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	CompletedAt      *time.Time `json:"completed_at,omitempty"`
}

// TransferFileRecord represents a persisted file row in SQLite.
type TransferFileRecord struct {
	ID               int64  `json:"id"`
	FileID           uint32 `json:"file_id"`
	TransferID       string `json:"transfer_id"`
	FileName         string `json:"file_name"`
	RelativePath     string `json:"relative_path"`
	SourcePath       string `json:"source_path,omitempty"`
	DestPath         string `json:"dest_path,omitempty"`
	FileSize         int64  `json:"file_size"`
	SHA256           string `json:"sha256"`
	TransferredBytes int64  `json:"transferred_bytes"`
	Status           string `json:"status"`
	ErrorMessage     string `json:"error_message,omitempty"`
}

// TransferStore persists transfer records and history in SQLite.
type TransferStore struct {
	db *Database
}

// NewTransferStore creates a TransferStore backed by db.
func NewTransferStore(db *Database) *TransferStore {
	return &TransferStore{db: db}
}

// InterruptOpenTransfers marks work that was active when the prior process exited.
func (s *TransferStore) InterruptOpenTransfers() error {
	_, err := s.db.DB().Exec(`UPDATE transfers SET status = 'interrupted' WHERE status IN ('active', 'paused', 'pending')`)
	return err
}

// StartTransfer atomically persists transfer metadata and its ordered file manifest.
// Existing completed receiver files are preserved when the same transfer is retried.
func (s *TransferStore) StartTransfer(t TransferRecord, files []TransferFileRecord) error {
	tx, err := s.db.DB().Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	status := t.Status
	if status == "queued" {
		status = "pending"
	}
	_, err = tx.Exec(`INSERT INTO transfers (transfer_id, sender_id, receiver_id, direction, total_bytes, transferred_bytes, file_count, status)
		VALUES (?, ?, ?, ?, ?, 0, ?, ?) ON CONFLICT(transfer_id) DO UPDATE SET sender_id=excluded.sender_id, receiver_id=excluded.receiver_id,
		direction=excluded.direction, total_bytes=excluded.total_bytes, transferred_bytes=0, file_count=excluded.file_count,
		status=excluded.status, error_message=NULL, completed_at=NULL`, t.TransferID, t.SenderID, t.ReceiverID, t.Direction, t.TotalBytes, t.FileCount, status)
	if err != nil {
		return err
	}
	var maxID uint32
	for _, f := range files {
		if f.FileID > maxID {
			maxID = f.FileID
		}
	}
	_, err = tx.Exec(`DELETE FROM transfer_files WHERE transfer_id = ? AND file_id > ?`, t.TransferID, maxID)
	if err != nil {
		return err
	}
	for _, f := range files {
		_, err = tx.Exec(`INSERT INTO transfer_files (transfer_id, file_id, file_name, relative_path, source_path, dest_path, file_size, sha256, transferred_bytes, status)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(transfer_id, file_id) DO UPDATE SET
			file_name=excluded.file_name, relative_path=excluded.relative_path, source_path=excluded.source_path, file_size=excluded.file_size, sha256=excluded.sha256,
			dest_path=CASE WHEN transfer_files.status='completed' AND excluded.dest_path<>'' AND transfer_files.sha256=excluded.sha256 AND transfer_files.relative_path=excluded.relative_path THEN transfer_files.dest_path ELSE '' END,
			transferred_bytes=CASE WHEN transfer_files.status='completed' AND excluded.dest_path<>'' AND transfer_files.sha256=excluded.sha256 AND transfer_files.relative_path=excluded.relative_path THEN transfer_files.transferred_bytes ELSE 0 END,
			status=CASE WHEN transfer_files.status='completed' AND excluded.dest_path<>'' AND transfer_files.sha256=excluded.sha256 AND transfer_files.relative_path=excluded.relative_path THEN 'completed' ELSE excluded.status END`,
			f.TransferID, f.FileID, f.FileName, f.RelativePath, f.SourcePath, f.DestPath, f.FileSize, f.SHA256, f.TransferredBytes, f.Status)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *TransferStore) MarkTransferFileCompleted(transferID string, fileID uint32, destPath string) error {
	_, err := s.db.DB().Exec(`UPDATE transfer_files SET status='completed', dest_path=?, transferred_bytes=file_size WHERE transfer_id=? AND file_id=?`, destPath, transferID, fileID)
	return err
}

func (s *TransferStore) GetTransfer(transferID string) (*TransferRecord, error) {
	var r TransferRecord
	var completed sql.NullTime
	err := s.db.DB().QueryRow(`SELECT id, transfer_id, sender_id, receiver_id, direction, total_bytes, transferred_bytes, file_count, status, COALESCE(error_message,''), created_at, completed_at FROM transfers WHERE transfer_id=?`, transferID).Scan(&r.ID, &r.TransferID, &r.SenderID, &r.ReceiverID, &r.Direction, &r.TotalBytes, &r.TransferredBytes, &r.FileCount, &r.Status, &r.ErrorMessage, &r.CreatedAt, &completed)
	if err != nil {
		return nil, err
	}
	if completed.Valid {
		r.CompletedAt = &completed.Time
	}
	return &r, nil
}

func (s *TransferStore) ResumableReceiveIDs() ([]string, error) {
	rows, err := s.db.DB().Query(`SELECT transfer_id FROM transfers WHERE direction='receive' AND status IN ('failed','interrupted','paused')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *TransferStore) CreateTransfer(t TransferRecord) error {
	_, err := s.db.DB().Exec(`
		INSERT INTO transfers (transfer_id, sender_id, receiver_id, direction, total_bytes, transferred_bytes, file_count, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, t.TransferID, t.SenderID, t.ReceiverID, t.Direction, t.TotalBytes, t.TransferredBytes, t.FileCount, t.Status)
	return err
}

func (s *TransferStore) UpdateTransferStatus(transferID, status string, transferredBytes int64) error {
	if status == "queued" {
		status = "pending"
	}
	_, err := s.db.DB().Exec(`
		UPDATE transfers SET status = ?, transferred_bytes = ?, error_message = NULL,
			completed_at = CASE WHEN ? IN ('failed', 'cancelled') THEN CURRENT_TIMESTAMP ELSE completed_at END
		WHERE transfer_id = ?
	`, status, transferredBytes, status, transferID)
	return err
}

func (s *TransferStore) CompleteTransfer(transferID string) error {
	_, err := s.db.DB().Exec(`
		UPDATE transfers SET status = 'completed', transferred_bytes = total_bytes, completed_at = ?
		WHERE transfer_id = ?
	`, time.Now().UTC(), transferID)
	return err
}

func (s *TransferStore) FailTransfer(transferID, errorMsg string) error {
	_, err := s.db.DB().Exec(`
		UPDATE transfers SET status = 'failed', error_message = ?, completed_at = CURRENT_TIMESTAMP WHERE transfer_id = ?
	`, errorMsg, transferID)
	return err
}

func (s *TransferStore) GetTransferHistory(limit, offset int) ([]TransferRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.DB().Query(`
		SELECT id, transfer_id, sender_id, receiver_id, direction, total_bytes, transferred_bytes,
		       file_count, status, COALESCE(error_message,''), created_at, completed_at
		FROM transfers ORDER BY created_at DESC LIMIT ? OFFSET ?
	`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TransferRecord
	for rows.Next() {
		var r TransferRecord
		var comp sql.NullTime
		if err := rows.Scan(&r.ID, &r.TransferID, &r.SenderID, &r.ReceiverID, &r.Direction,
			&r.TotalBytes, &r.TransferredBytes, &r.FileCount, &r.Status, &r.ErrorMessage,
			&r.CreatedAt, &comp); err != nil {
			return nil, err
		}
		if comp.Valid {
			t := comp.Time
			r.CompletedAt = &t
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *TransferStore) AddTransferFile(f TransferFileRecord) error {
	_, err := s.db.DB().Exec(`
		INSERT INTO transfer_files (transfer_id, file_id, file_name, relative_path, source_path, dest_path, file_size, sha256, transferred_bytes, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(transfer_id, file_id) DO UPDATE SET
		file_name=excluded.file_name, relative_path=excluded.relative_path, source_path=excluded.source_path, dest_path=excluded.dest_path,
		file_size=excluded.file_size, sha256=excluded.sha256, transferred_bytes=excluded.transferred_bytes, status=excluded.status
	`, f.TransferID, f.FileID, f.FileName, f.RelativePath, f.SourcePath, f.DestPath, f.FileSize, f.SHA256, f.TransferredBytes, f.Status)
	return err
}

func (s *TransferStore) GetTransferFiles(transferID string) ([]TransferFileRecord, error) {
	rows, err := s.db.DB().Query(`
		SELECT id, file_id, transfer_id, file_name, relative_path, COALESCE(source_path,''), COALESCE(dest_path,''), file_size, COALESCE(sha256,''),
		       transferred_bytes, status, COALESCE(error_message,'')
		FROM transfer_files WHERE transfer_id = ? ORDER BY id
	`, transferID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TransferFileRecord
	for rows.Next() {
		var f TransferFileRecord
		if err := rows.Scan(&f.ID, &f.FileID, &f.TransferID, &f.FileName, &f.RelativePath, &f.SourcePath, &f.DestPath, &f.FileSize,
			&f.SHA256, &f.TransferredBytes, &f.Status, &f.ErrorMessage); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// finishedStates are transfers that are over for good. Paused and interrupted
// transfers can still be resumed, so they are never treated as history.
const finishedStates = `('completed', 'failed', 'cancelled')`

// ClearHistory deletes every finished transfer (and, by cascade, its file
// names and paths) and returns their IDs. Resumable and running transfers are kept.
func (s *TransferStore) ClearHistory() ([]string, error) {
	return s.deleteFinished(`SELECT transfer_id FROM transfers WHERE status IN `+finishedStates, nil)
}

// DeleteFinishedBefore deletes finished transfers that ended before cutoff.
func (s *TransferStore) DeleteFinishedBefore(cutoff time.Time) ([]string, error) {
	return s.deleteFinished(
		`SELECT transfer_id FROM transfers
		 WHERE status IN `+finishedStates+`
		   AND datetime(COALESCE(completed_at, created_at)) < datetime(?)`,
		[]any{cutoff.UTC().Format("2006-01-02 15:04:05")})
}

func (s *TransferStore) deleteFinished(selectIDs string, args []any) ([]string, error) {
	rows, err := s.db.DB().Query(selectIDs, args...)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	for _, id := range ids {
		if _, err := s.db.DB().Exec(`DELETE FROM transfers WHERE transfer_id = ?`, id); err != nil {
			return ids, err
		}
	}
	return ids, nil
}
