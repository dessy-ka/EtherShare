package storage

import (
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// SettingsStore provides typed access to key-value application settings in SQLite.
type SettingsStore struct {
	db *Database
}

// NewSettingsStore creates a SettingsStore backed by db.
func NewSettingsStore(db *Database) *SettingsStore {
	return &SettingsStore{db: db}
}

func (s *SettingsStore) Get(key string) (string, error) {
	var val sql.NullString
	err := s.db.DB().QueryRow(`SELECT setting_value FROM settings WHERE setting_key = ?`, key).Scan(&val)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return val.String, nil
}

func (s *SettingsStore) GetWithDefault(key, def string) string {
	val, err := s.Get(key)
	if err != nil || val == "" {
		return def
	}
	return val
}

func (s *SettingsStore) Set(key, value string) error {
	_, err := s.db.DB().Exec(`
		INSERT INTO settings (setting_key, setting_value, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(setting_key) DO UPDATE SET
			setting_value = excluded.setting_value,
			updated_at = excluded.updated_at
	`, key, value, time.Now().UTC())
	return err
}

func (s *SettingsStore) GetAll() (map[string]string, error) {
	rows, err := s.db.DB().Query(`SELECT setting_key, COALESCE(setting_value,'') FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *SettingsStore) GetDeviceName() string {
	if v, err := s.Get("device_name"); err == nil && v != "" {
		return v
	}
	if host, err := os.Hostname(); err == nil && host != "" {
		return host
	}
	return "EtherShare-PC"
}

func (s *SettingsStore) GetReceiveDirectory() string {
	if v, err := s.Get("receive_directory"); err == nil && v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", "Downloads", "EtherShare")
	}
	return filepath.Join(home, "Downloads", "EtherShare")
}

func (s *SettingsStore) GetMaxConcurrentTransfers() int {
	v := s.GetWithDefault("max_concurrent_transfers", "2")
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		return n
	}
	return 2
}

func (s *SettingsStore) GetChunkSize() int {
	v := s.GetWithDefault("chunk_size_bytes", "1048576")
	if n, err := strconv.Atoi(v); err == nil && n >= 262144 && n <= 4194304 {
		return n
	}
	return 1048576
}

func (s *SettingsStore) GetPairingTimeout() time.Duration {
	v := s.GetWithDefault("pairing_timeout_seconds", "120")
	if n, err := strconv.Atoi(v); err == nil && n >= 30 && n <= 600 {
		return time.Duration(n) * time.Second
	}
	return 120 * time.Second
}

func (s *SettingsStore) GetOverwritePolicy() string {
	return s.GetWithDefault("overwrite_policy", "rename")
}
