// Package store is the persistence layer for mdart. Documents live either in
// SQLite (default, pure Go via modernc.org/sqlite) or Postgres (pgx stdlib),
// chosen by MDART_DB_BACKEND.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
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

// Store is the persistence contract shared by the SQLite and Postgres backends.
type Store interface {
	Ping() error
	Create(Doc) error
	Get(string) (Doc, error)
	List() ([]Doc, error)
	Count() (int64, error)
	Update(id, title, markdown string, expiresAt int64) error
	SetPassword(id, hash string) error
	ClearPassword(id string) error
	Rotate(oldID, newID string) error
	Touch(id string)
	Delete(id string) error
	DeleteExpired(now time.Time) (int64, error)
	DeleteOlderThan(cutoff time.Time) (int64, error)
	Close() error
}

// Config selects and configures a backend.
type Config struct {
	Backend     string // "sqlite" (default) or "postgres" (MDART_DB_BACKEND)
	DBPath      string // sqlite database file (MDART_DB)
	DatabaseURL string // postgres DSN (MDART_DATABASE_URL)
}

// Open opens the configured backend.
func Open(cfg Config) (Store, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Backend)) {
	case "", "sqlite":
		if cfg.DatabaseURL != "" {
			return nil, errors.New("sqlite backend (-db-backend sqlite / MDART_DB_BACKEND=sqlite) ignores MDART_DATABASE_URL; unset it or select postgres")
		}
		return openSQLite(cfg.DBPath)
	case "postgres":
		if cfg.DatabaseURL == "" {
			return nil, errors.New("postgres backend (-db-backend postgres / MDART_DB_BACKEND=postgres) requires MDART_DATABASE_URL")
		}
		return openPostgres(cfg.DatabaseURL)
	default:
		return nil, fmt.Errorf("unknown MDART_DB_BACKEND %q (use sqlite or postgres)", cfg.Backend)
	}
}

func scanDoc(row interface{ Scan(...any) error }) (Doc, error) {
	var d Doc
	err := row.Scan(&d.ID, &d.Title, &d.Markdown, &d.PasswordHash,
		&d.CreatedAt, &d.UpdatedAt, &d.ExpiresAt, &d.ViewCount)
	return d, err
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
