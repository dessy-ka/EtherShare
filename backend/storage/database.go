package storage

import (
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	_ "modernc.org/sqlite"
)

// Database wraps the SQLite connection and handles schema migrations.
type Database struct {
	db     *sql.DB
	path   string
	logger *slog.Logger
}

// NewDatabase opens or creates the SQLite database at dbPath with WAL mode and foreign keys enabled.
func NewDatabase(dbPath string, logger *slog.Logger) (*Database, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("create database dir: %w", err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite database: %w", err)
	}

	// Single-writer pool avoids SQLITE_BUSY under concurrent goroutines
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("configure sqlite pragmas: %w", err)
	}

	return &Database{
		db:     db,
		path:   dbPath,
		logger: logger.With("component", "storage.database"),
	}, nil
}

// DB returns the underlying *sql.DB.
func (d *Database) DB() *sql.DB {
	return d.db
}

// Migrate executes all .sql files in migrationsDir in lexical order, or falls back
// to the embedded baseline schema when running as a standalone executable.
func (d *Database) Migrate(migrationsDir string) error {
	if migrationsDir != "" {
		entries, err := os.ReadDir(migrationsDir)
		if err == nil {
			var files []string
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
					files = append(files, e.Name())
				}
			}
			sort.Strings(files)
			for _, name := range files {
				content, err := os.ReadFile(filepath.Join(migrationsDir, name))
				if err != nil {
					return fmt.Errorf("read migration %s: %w", name, err)
				}
				if _, err := d.db.Exec(string(content)); err != nil {
					return fmt.Errorf("apply migration %s: %w", name, err)
				}
			}
			if len(files) > 0 {
				return nil
			}
		}
	}

	// Fallback baseline schema for standalone portable .exe
	if _, err := d.db.Exec(baselineSchemaSQL); err != nil {
		return fmt.Errorf("apply baseline schema: %w", err)
	}
	return nil
}

// Close closes the database connection.
func (d *Database) Close() error {
	if d.db != nil {
		return d.db.Close()
	}
	return nil
}

const baselineSchemaSQL = `
CREATE TABLE IF NOT EXISTS devices (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    device_id TEXT UNIQUE NOT NULL,
    device_name TEXT NOT NULL,
    platform TEXT DEFAULT 'windows',
    public_key_fingerprint TEXT,
    last_seen DATETIME,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS trusted_devices (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    device_id TEXT UNIQUE NOT NULL REFERENCES devices(device_id) ON DELETE CASCADE,
    trusted_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    nickname TEXT,
    auto_accept BOOLEAN DEFAULT 0,
    status TEXT DEFAULT 'active' CHECK(status IN ('active', 'revoked'))
);
CREATE TABLE IF NOT EXISTS transfers (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    transfer_id TEXT UNIQUE NOT NULL,
    sender_id TEXT NOT NULL,
    receiver_id TEXT NOT NULL,
    direction TEXT NOT NULL CHECK(direction IN ('send', 'receive')),
    total_bytes INTEGER NOT NULL DEFAULT 0,
    transferred_bytes INTEGER NOT NULL DEFAULT 0,
    file_count INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK(status IN ('pending', 'active', 'paused', 'completed', 'failed', 'cancelled', 'interrupted')),
    error_message TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    completed_at DATETIME
);
CREATE TABLE IF NOT EXISTS transfer_files (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    transfer_id TEXT NOT NULL REFERENCES transfers(transfer_id) ON DELETE CASCADE,
    file_name TEXT NOT NULL,
    relative_path TEXT NOT NULL,
    file_size INTEGER NOT NULL DEFAULT 0,
    sha256 TEXT,
    transferred_bytes INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK(status IN ('pending', 'active', 'completed', 'failed', 'skipped')),
    error_message TEXT
);
CREATE TABLE IF NOT EXISTS settings (
    setting_key TEXT PRIMARY KEY,
    setting_value TEXT,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
`
