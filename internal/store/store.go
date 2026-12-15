// Package store is the SQLite persistence layer for mdart.
// It uses modernc.org/sqlite (pure Go, no cgo) so the whole tool ships as a
// single static binary over one database file.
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

// ErrNotFound is returned when a document id does not exist.
var ErrNotFound = errors.New("document not found")

// Doc is a published markdown document.
type Doc struct {
	ID           string
	Title        string
	Markdown     string
	PasswordHash string // "" when the document is public
	CreatedAt    int64  // unix seconds
	UpdatedAt    int64  // unix seconds
	ExpiresAt    int64  // unix seconds; 0 means never
	ViewCount    int
}

// Expired reports whether the document has passed its expiry (if any).
func (d Doc) Expired(now time.Time) bool {
	return d.ExpiresAt > 0 && d.ExpiresAt <= now.Unix()
}

// Protected reports whether the document carries a password gate.
func (d Doc) Protected() bool { return d.PasswordHash != "" }

type Store struct{ db *sql.DB }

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

// Open opens (creating if needed) the database at path and runs the schema.
func Open(path string) (*Store, error) {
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
	return &Store{db: db}, nil
}

// Close closes the underlying database.
func (s *Store) Close() error { return s.db.Close() }

func scanDoc(row interface{ Scan(...any) error }) (Doc, error) {
	var d Doc
	err := row.Scan(&d.ID, &d.Title, &d.Markdown, &d.PasswordHash,
		&d.CreatedAt, &d.UpdatedAt, &d.ExpiresAt, &d.ViewCount)
	return d, err
}

const cols = `id, title, markdown, password_hash, created_at, updated_at, expires_at, view_count`
const metaCols = `id, title, '', password_hash, created_at, updated_at, expires_at, view_count`

// Create inserts a new document. The caller supplies a unique ID.
func (s *Store) Create(d Doc) error {
	_, err := s.db.Exec(
		`INSERT INTO docs (`+cols+`) VALUES (?,?,?,?,?,?,?,?)`,
		d.ID, d.Title, d.Markdown, d.PasswordHash,
		d.CreatedAt, d.UpdatedAt, d.ExpiresAt, d.ViewCount)
	return err
}

// Get returns the document with the given id.
func (s *Store) Get(id string) (Doc, error) {
	row := s.db.QueryRow(`SELECT `+cols+` FROM docs WHERE id = ?`, id)
	d, err := scanDoc(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Doc{}, ErrNotFound
	}
	return d, err
}

// List returns metadata for all documents ordered newest-first (omitting markdown bodies).
func (s *Store) List() ([]Doc, error) {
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
func (s *Store) Update(id, title, markdown string, expiresAt int64) error {
	res, err := s.db.Exec(
		`UPDATE docs SET title=?, markdown=?, expires_at=?, updated_at=? WHERE id=?`,
		title, markdown, expiresAt, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	return affected(res)
}

// SetPassword installs (or replaces) the password gate hash.
func (s *Store) SetPassword(id, hash string) error {
	res, err := s.db.Exec(`UPDATE docs SET password_hash=?, updated_at=? WHERE id=?`,
		hash, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	return affected(res)
}

// ClearPassword removes the password gate.
func (s *Store) ClearPassword(id string) error {
	res, err := s.db.Exec(`UPDATE docs SET password_hash='', updated_at=? WHERE id=?`,
		time.Now().Unix(), id)
	if err != nil {
		return err
	}
	return affected(res)
}

// Rotate moves a document to a new id; the old id stops resolving.
func (s *Store) Rotate(oldID, newID string) error {
	res, err := s.db.Exec(`UPDATE docs SET id=?, updated_at=? WHERE id=?`,
		newID, time.Now().Unix(), oldID)
	if err != nil {
		return err
	}
	return affected(res)
}

// Touch increments the view counter.
func (s *Store) Touch(id string) {
	_, _ = s.db.Exec(`UPDATE docs SET view_count = view_count + 1 WHERE id = ?`, id)
}

// Delete removes a document.
func (s *Store) Delete(id string) error {
	res, err := s.db.Exec(`DELETE FROM docs WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return affected(res)
}

// DeleteExpired removes every document whose expiry has passed. Returns count.
func (s *Store) DeleteExpired(now time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM docs WHERE expires_at > 0 AND expires_at <= ?`, now.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteOlderThan removes documents created before cutoff. Returns count.
func (s *Store) DeleteOlderThan(cutoff time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM docs WHERE created_at < ?`, cutoff.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func affected(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
