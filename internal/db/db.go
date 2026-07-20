// Package db is the SQLite persistence layer for the file catalogue. It mirrors
// the schema of the original C++/Qt rollus files.db so an existing database
// remains usable, and exposes typed DAO methods for the UI and scanner.
package db

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite" // pure-Go SQLite driver (no cgo)
)

// DB wraps the SQLite connection and the file catalogue operations.
type DB struct {
	sql *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS files (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    directory TEXT NOT NULL,
    extension TEXT,
    size_mb REAL,
    duplicates_count INTEGER DEFAULT 1,
    hash TEXT NOT NULL,
    file_type TEXT NOT NULL DEFAULT 'file',
    preview_string TEXT,
    creation_time DATETIME,
    scan_time TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);`

var indexes = []string{
	"CREATE INDEX IF NOT EXISTS idx_hash ON files(hash)",
	"CREATE INDEX IF NOT EXISTS idx_extension ON files(extension)",
	"CREATE INDEX IF NOT EXISTS idx_directory ON files(directory)",
	"CREATE INDEX IF NOT EXISTS idx_name ON files(name)",
	"CREATE INDEX IF NOT EXISTS idx_size ON files(size_mb)",
	"CREATE INDEX IF NOT EXISTS idx_duplicates ON files(duplicates_count)",
	"CREATE INDEX IF NOT EXISTS idx_file_type ON files(file_type)",
}

var pragmas = []string{
	"PRAGMA journal_mode = WAL",
	"PRAGMA synchronous = NORMAL",
	"PRAGMA cache_size = 10000",
	"PRAGMA foreign_keys = ON",
}

// Open opens (or creates) the database at path and ensures the schema exists.
func Open(path string) (*DB, error) {
	sqlDB, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite tolerates a single writer; WAL allows concurrent readers. Keep one
	// connection to serialise writes from the scanner and UI cleanly.
	sqlDB.SetMaxOpenConns(1)

	for _, p := range pragmas {
		if _, err := sqlDB.Exec(p); err != nil {
			sqlDB.Close()
			return nil, fmt.Errorf("pragma %q: %w", p, err)
		}
	}
	if _, err := sqlDB.Exec(schema); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	for _, idx := range indexes {
		if _, err := sqlDB.Exec(idx); err != nil {
			sqlDB.Close()
			return nil, fmt.Errorf("create index: %w", err)
		}
	}
	return &DB{sql: sqlDB}, nil
}

// Close closes the underlying connection.
func (d *DB) Close() error { return d.sql.Close() }

// Clear removes every row from the files table.
func (d *DB) Clear() error {
	_, err := d.sql.Exec("DELETE FROM files")
	return err
}
