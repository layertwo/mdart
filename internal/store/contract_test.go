package store

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func runContract(t *testing.T, open func(t *testing.T) Store) {
	t.Helper()
	t.Run("CreateGetList", func(t *testing.T) {
		st := open(t)
		now := time.Now().Unix()
		old := Doc{ID: "aaa", Title: "Old", Markdown: "old body", CreatedAt: now - 60, UpdatedAt: now - 60}
		newer := Doc{ID: "bbb", Title: "New", Markdown: "new body", CreatedAt: now, UpdatedAt: now}
		for _, d := range []Doc{old, newer} {
			if err := st.Create(d); err != nil {
				t.Fatalf("Create: %v", err)
			}
		}
		got, err := st.Get("aaa")
		if err != nil || got.Markdown != "old body" {
			t.Fatalf("Get: %v, %+v", err, got)
		}
		list, err := st.List()
		if err != nil || len(list) != 2 {
			t.Fatalf("List: %v, len=%d", err, len(list))
		}
		if list[0].ID != "bbb" || list[0].Markdown != "" {
			t.Fatalf("List order/omit markdown: %+v", list[0])
		}
		if n, err := st.Count(); err != nil || n != 2 {
			t.Fatalf("Count: n=%d err=%v", n, err)
		}
	})
	t.Run("UpdatePasswordRotateTouchDelete", func(t *testing.T) {
		st := open(t)
		now := time.Now().Unix()
		if err := st.Create(Doc{ID: "doc1", Title: "T", Markdown: "m", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatalf("Create: %v", err)
		}
		if err := st.Update("doc1", "T2", "m2", now+3600); err != nil {
			t.Fatalf("Update: %v", err)
		}
		got, _ := st.Get("doc1")
		if got.Title != "T2" || got.Markdown != "m2" || got.ExpiresAt != now+3600 {
			t.Fatalf("Update applied: %+v", got)
		}
		if err := st.SetPassword("doc1", "salt:hash"); err != nil {
			t.Fatalf("SetPassword: %v", err)
		}
		if got, _ = st.Get("doc1"); !got.Protected() {
			t.Fatalf("password not set")
		}
		if err := st.ClearPassword("doc1"); err != nil {
			t.Fatalf("ClearPassword: %v", err)
		}
		if got, _ = st.Get("doc1"); got.Protected() {
			t.Fatalf("password not cleared")
		}
		st.Touch("doc1")
		if got, _ = st.Get("doc1"); got.ViewCount != 1 {
			t.Fatalf("ViewCount = %d, want 1", got.ViewCount)
		}
		if err := st.Rotate("doc1", "doc2"); err != nil {
			t.Fatalf("Rotate: %v", err)
		}
		if _, err := st.Get("doc1"); err != ErrNotFound {
			t.Fatalf("old id still exists: %v", err)
		}
		if err := st.Delete("doc2"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if err := st.Delete("doc2"); err != ErrNotFound {
			t.Fatalf("second Delete = %v, want ErrNotFound", err)
		}
	})
	t.Run("DeleteExpiredAndOlderThan", func(t *testing.T) {
		st := open(t)
		now := time.Now()
		_ = st.Create(Doc{ID: "expired", Markdown: "m", CreatedAt: now.Unix(), UpdatedAt: now.Unix(), ExpiresAt: now.Add(-time.Minute).Unix()})
		_ = st.Create(Doc{ID: "old", Markdown: "m", CreatedAt: now.Add(-48 * time.Hour).Unix(), UpdatedAt: now.Unix()})
		_ = st.Create(Doc{ID: "keep", Markdown: "m", CreatedAt: now.Unix(), UpdatedAt: now.Unix()})
		if n, err := st.DeleteExpired(now); err != nil || n != 1 {
			t.Fatalf("DeleteExpired: n=%d err=%v", n, err)
		}
		if n, err := st.DeleteOlderThan(now.Add(-24 * time.Hour)); err != nil || n != 1 {
			t.Fatalf("DeleteOlderThan: n=%d err=%v", n, err)
		}
		if n, _ := st.Count(); n != 1 {
			t.Fatalf("Count = %d, want 1", n)
		}
	})
	t.Run("ErrorsAfterClose", func(t *testing.T) {
		st := open(t)
		if err := st.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		now := time.Now()
		checks := map[string]error{
			"Create":        st.Create(Doc{ID: "x", Markdown: "m", CreatedAt: now.Unix(), UpdatedAt: now.Unix()}),
			"Update":        st.Update("x", "t", "m", 0),
			"SetPassword":   st.SetPassword("x", "salt:hash"),
			"ClearPassword": st.ClearPassword("x"),
			"Rotate":        st.Rotate("x", "y"),
			"Delete":        st.Delete("x"),
			"Ping":          st.Ping(),
		}
		for name, err := range checks {
			if err == nil {
				t.Fatalf("%s on a closed store = nil, want error", name)
			}
		}
		if _, err := st.Get("x"); err == nil {
			t.Fatal("Get on a closed store = nil, want error")
		}
		if _, err := st.List(); err == nil {
			t.Fatal("List on a closed store = nil, want error")
		}
		if _, err := st.Count(); err == nil {
			t.Fatal("Count on a closed store = nil, want error")
		}
		if _, err := st.DeleteExpired(now); err == nil {
			t.Fatal("DeleteExpired on a closed store = nil, want error")
		}
		if _, err := st.DeleteOlderThan(now); err == nil {
			t.Fatal("DeleteOlderThan on a closed store = nil, want error")
		}
		st.Touch("x") // best-effort: must not panic
	})

	t.Run("PingAndClose", func(t *testing.T) {
		st := open(t)
		if err := st.Ping(); err != nil {
			t.Fatalf("Ping: %v", err)
		}
		if err := st.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if err := st.Ping(); err == nil {
			t.Fatalf("Ping after Close = nil, want error")
		}
	})
}

func TestContractSQLite(t *testing.T) {
	runContract(t, func(t *testing.T) Store {
		st, err := Open(Config{DBPath: ":memory:"})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	})
}

func TestContractPostgres(t *testing.T) {
	dsn := os.Getenv("MDART_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("MDART_TEST_DATABASE_URL not set")
	}
	// Refuse before Open can run schema DDL or TRUNCATE anything that isn't
	// clearly a throwaway test database.
	cleanDSN, err := postgresDSN(dsn)
	if err != nil {
		t.Fatalf("%v", err)
	}
	cfg, err := pgx.ParseConfig(cleanDSN)
	if err != nil {
		t.Fatalf("parse MDART_TEST_DATABASE_URL: %v", err)
	}
	if !strings.HasSuffix(cfg.Database, "_test") {
		t.Fatalf("refusing to truncate database %q: name must end in _test", cfg.Database)
	}
	runContract(t, func(t *testing.T) Store {
		st, err := Open(Config{Backend: "postgres", DatabaseURL: dsn})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })
		var name string
		if err := st.(*postgres).db.QueryRow("SELECT current_database()").Scan(&name); err != nil {
			t.Fatalf("current_database: %v", err)
		}
		if !strings.HasSuffix(name, "_test") {
			t.Fatalf("refusing to truncate database %q: name must end in _test", name)
		}
		if _, err := st.(*postgres).db.Exec("TRUNCATE docs"); err != nil {
			t.Fatalf("truncate: %v", err)
		}
		return st
	})
}
