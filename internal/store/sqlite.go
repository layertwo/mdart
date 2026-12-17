package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type sqlite struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS docs (
  id            TEXT PRIMARY KEY,
  title         TEXT NOT NULL DEFAULT '',
  markdown      TEXT NOT NULL,
  password_hash TEXT NOT NULL DEFAULT '',
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL,
  expires_at    INTEGER NOT NULL DEFAULT 0,
  view_count    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_docs_created ON docs(created_at);
`

const cols = `id, title, markdown, password_hash, created_at, updated_at, expires_at, view_count`
const metaCols = `id, title, '', password_hash, created_at, updated_at, expires_at, view_count`

// openSQLite opens (creating if needed) the database at path and runs the schema.
func openSQLite(path string) (Store, error) {
	if path != "" && path != ":memory:" && !strings.HasPrefix(path, "file:") {
		// Pre-create with 0600 so published docs and password hashes are not world-readable.
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, fmt.Errorf("open sqlite file: %w", err)
		}
		if err := f.Close(); err != nil {
			return nil, fmt.Errorf("close sqlite file: %w", err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Keep one persistent connection so per-connection pragmas stay active and
	// writes serialize cleanly via WAL + busy_timeout.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA synchronous=NORMAL",
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("pragma %q: %w", pragma, err)
		}
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	return &sqlite{db: db}, nil
}

// Ping reports whether the database is reachable.
func (s *sqlite) Ping() error { return s.db.Ping() }

// Close closes the underlying database.
func (s *sqlite) Close() error { return s.db.Close() }

// Count returns the number of stored documents.
func (s *sqlite) Count() (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM docs`).Scan(&n)
	return n, err
}

// Create inserts a new document. The caller supplies a unique ID.
func (s *sqlite) Create(d Doc) error {
	_, err := s.db.Exec(
		`INSERT INTO docs (`+cols+`) VALUES (?,?,?,?,?,?,?,?)`,
		d.ID, d.Title, d.Markdown, d.PasswordHash,
		d.CreatedAt, d.UpdatedAt, d.ExpiresAt, d.ViewCount)
	return err
}

// Get returns the document with the given id.
func (s *sqlite) Get(id string) (Doc, error) {
	row := s.db.QueryRow(`SELECT `+cols+` FROM docs WHERE id = ?`, id)
	d, err := scanDoc(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Doc{}, ErrNotFound
	}
	return d, err
}

// List returns metadata for all documents ordered newest-first (omitting markdown bodies).
func (s *sqlite) List() ([]Doc, error) {
	rows, err := s.db.Query(`SELECT ` + metaCols + ` FROM docs ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Doc
	for rows.Next() {
		d, err := scanDoc(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Update replaces the editable fields of a document (title, markdown, expiry).
// The password gate is managed separately via SetPassword/ClearPassword.
func (s *sqlite) Update(id, title, markdown string, expiresAt int64) error {
	res, err := s.db.Exec(
		`UPDATE docs SET title=?, markdown=?, expires_at=?, updated_at=? WHERE id=?`,
		title, markdown, expiresAt, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	return affected(res)
}

// SetPassword installs (or replaces) the password gate hash.
func (s *sqlite) SetPassword(id, hash string) error {
	res, err := s.db.Exec(`UPDATE docs SET password_hash=?, updated_at=? WHERE id=?`,
		hash, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	return affected(res)
}

// ClearPassword removes the password gate.
func (s *sqlite) ClearPassword(id string) error {
	res, err := s.db.Exec(`UPDATE docs SET password_hash='', updated_at=? WHERE id=?`,
		time.Now().Unix(), id)
	if err != nil {
		return err
	}
	return affected(res)
}

// Rotate moves a document to a new id; the old id stops resolving.
func (s *sqlite) Rotate(oldID, newID string) error {
	res, err := s.db.Exec(`UPDATE docs SET id=?, updated_at=? WHERE id=?`,
		newID, time.Now().Unix(), oldID)
	if err != nil {
		return err
	}
	return affected(res)
}

// Touch increments the view counter.
func (s *sqlite) Touch(id string) {
	_, _ = s.db.Exec(`UPDATE docs SET view_count = view_count + 1 WHERE id = ?`, id)
}

// Delete removes a document.
func (s *sqlite) Delete(id string) error {
	res, err := s.db.Exec(`DELETE FROM docs WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return affected(res)
}

// DeleteExpired removes every document whose expiry has passed. Returns count.
func (s *sqlite) DeleteExpired(now time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM docs WHERE expires_at > 0 AND expires_at <= ?`, now.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteOlderThan removes documents created before cutoff. Returns count.
func (s *sqlite) DeleteOlderThan(cutoff time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM docs WHERE created_at < ?`, cutoff.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
