package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

type postgres struct{ db *sql.DB }

const pgSchema = `
CREATE TABLE IF NOT EXISTS docs (
  id            TEXT PRIMARY KEY,
  title         TEXT NOT NULL DEFAULT '',
  markdown      TEXT NOT NULL,
  password_hash TEXT NOT NULL DEFAULT '',
  created_at    BIGINT NOT NULL,
  updated_at    BIGINT NOT NULL,
  expires_at    BIGINT NOT NULL DEFAULT 0,
  view_count    BIGINT NOT NULL DEFAULT 0
)`

const pgIndex = `CREATE INDEX IF NOT EXISTS idx_docs_created ON docs(created_at)`

const pgCols = `id, title, markdown, password_hash, created_at, updated_at, expires_at, view_count`
const pgMetaCols = `id, title, ''::text, password_hash, created_at, updated_at, expires_at, view_count`

// postgresDSN adds bounded connect/statement timeouts unless the operator set
// them, so a hung database cannot hold requests open indefinitely.
func postgresDSN(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		// url.Error's message embeds the raw DSN, which carries the password.
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return "", fmt.Errorf("parse MDART_DATABASE_URL: %v", err)
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return "", errors.New("MDART_DATABASE_URL must be a postgres:// or postgresql:// URL")
	}
	q := u.Query()
	// shortcut: database/sql, not pgxpool, so pool_* would become a bad startup GUC.
	for k := range q {
		if strings.HasPrefix(k, "pool_") {
			q.Del(k)
		}
	}
	if q.Get("connect_timeout") == "" {
		q.Set("connect_timeout", "5")
	}
	if q.Get("statement_timeout") == "" {
		q.Set("statement_timeout", "10s")
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func openPostgres(raw string) (Store, error) {
	dsn, err := postgresDSN(raw)
	if err != nil {
		return nil, err
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse postgres DSN: %w", err)
	}
	db := stdlib.OpenDB(*cfg)
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(30 * time.Minute)
	db.SetConnMaxIdleTime(5 * time.Minute)
	for _, ddl := range []string{pgSchema, pgIndex} {
		if _, err := db.Exec(ddl); err != nil {
			db.Close()
			return nil, fmt.Errorf("init postgres: %w", err)
		}
	}
	return &postgres{db: db}, nil
}

// Ping reports whether the database is reachable.
func (s *postgres) Ping() error { return s.db.Ping() }

// Close closes the underlying database.
func (s *postgres) Close() error { return s.db.Close() }

// Count returns the number of stored documents.
func (s *postgres) Count() (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM docs`).Scan(&n)
	return n, err
}

// Create inserts a new document. The caller supplies a unique ID.
func (s *postgres) Create(d Doc) error {
	_, err := s.db.Exec(
		`INSERT INTO docs (`+pgCols+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		d.ID, d.Title, d.Markdown, d.PasswordHash,
		d.CreatedAt, d.UpdatedAt, d.ExpiresAt, d.ViewCount)
	return err
}

// Get returns the document with the given id.
func (s *postgres) Get(id string) (Doc, error) {
	row := s.db.QueryRow(`SELECT `+pgCols+` FROM docs WHERE id = $1`, id)
	d, err := scanDoc(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Doc{}, ErrNotFound
	}
	return d, err
}

// List returns metadata for all documents ordered newest-first (omitting markdown bodies).
func (s *postgres) List() ([]Doc, error) {
	rows, err := s.db.Query(`SELECT ` + pgMetaCols + ` FROM docs ORDER BY created_at DESC, id DESC`)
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
func (s *postgres) Update(id, title, markdown string, expiresAt int64) error {
	res, err := s.db.Exec(
		`UPDATE docs SET title=$1, markdown=$2, expires_at=$3, updated_at=$4 WHERE id=$5`,
		title, markdown, expiresAt, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	return affected(res)
}

// SetPassword installs (or replaces) the password gate hash.
func (s *postgres) SetPassword(id, hash string) error {
	res, err := s.db.Exec(`UPDATE docs SET password_hash=$1, updated_at=$2 WHERE id=$3`,
		hash, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	return affected(res)
}

// ClearPassword removes the password gate.
func (s *postgres) ClearPassword(id string) error {
	res, err := s.db.Exec(`UPDATE docs SET password_hash='', updated_at=$1 WHERE id=$2`,
		time.Now().Unix(), id)
	if err != nil {
		return err
	}
	return affected(res)
}

// Rotate moves a document to a new id; the old id stops resolving.
func (s *postgres) Rotate(oldID, newID string) error {
	res, err := s.db.Exec(`UPDATE docs SET id=$1, updated_at=$2 WHERE id=$3`,
		newID, time.Now().Unix(), oldID)
	if err != nil {
		return err
	}
	return affected(res)
}

// Touch increments the view counter.
func (s *postgres) Touch(id string) {
	_, _ = s.db.Exec(`UPDATE docs SET view_count = view_count + 1 WHERE id = $1`, id)
}

// Delete removes a document.
func (s *postgres) Delete(id string) error {
	res, err := s.db.Exec(`DELETE FROM docs WHERE id = $1`, id)
	if err != nil {
		return err
	}
	return affected(res)
}

// DeleteExpired removes every document whose expiry has passed. Returns count.
func (s *postgres) DeleteExpired(now time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM docs WHERE expires_at > 0 AND expires_at <= $1`, now.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteOlderThan removes documents created before cutoff. Returns count.
func (s *postgres) DeleteOlderThan(cutoff time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM docs WHERE created_at < $1`, cutoff.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
