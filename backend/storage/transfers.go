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
	TransferID       string `json:"transfer_id"`
	FileName         string `json:"file_name"`
	RelativePath     string `json:"relative_path"`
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

func (s *TransferStore) CreateTransfer(t TransferRecord) error {
	_, err := s.db.DB().Exec(`
		INSERT INTO transfers (transfer_id, sender_id, receiver_id, direction, total_bytes, transferred_bytes, file_count, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, t.TransferID, t.SenderID, t.ReceiverID, t.Direction, t.TotalBytes, t.TransferredBytes, t.FileCount, t.Status)
	return err
}

func (s *TransferStore) UpdateTransferStatus(transferID, status string, transferredBytes int64) error {
	_, err := s.db.DB().Exec(`
		UPDATE transfers SET status = ?, transferred_bytes = ? WHERE transfer_id = ?
	`, status, transferredBytes, transferID)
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
		UPDATE transfers SET status = 'failed', error_message = ? WHERE transfer_id = ?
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
		INSERT INTO transfer_files (transfer_id, file_name, relative_path, file_size, sha256, transferred_bytes, status)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, f.TransferID, f.FileName, f.RelativePath, f.FileSize, f.SHA256, f.TransferredBytes, f.Status)
	return err
}

func (s *TransferStore) GetTransferFiles(transferID string) ([]TransferFileRecord, error) {
	rows, err := s.db.DB().Query(`
		SELECT id, transfer_id, file_name, relative_path, file_size, COALESCE(sha256,''),
		       transferred_bytes, status, COALESCE(error_message,'')
		FROM transfer_files WHERE transfer_id = ?
	`, transferID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TransferFileRecord
	for rows.Next() {
		var f TransferFileRecord
		if err := rows.Scan(&f.ID, &f.TransferID, &f.FileName, &f.RelativePath, &f.FileSize,
			&f.SHA256, &f.TransferredBytes, &f.Status, &f.ErrorMessage); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *TransferStore) ClearHistory() error {
	_, err := s.db.DB().Exec(`DELETE FROM transfers WHERE status IN ('completed', 'failed', 'cancelled')`)
	return err
}
