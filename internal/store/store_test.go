package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreLifecycleAndFileMode(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "mdart.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	info, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("db file mode = %o, want 0600", mode)
	}

	now := time.Now().Unix()
	d := Doc{
		ID:        "doc1",
		Title:     "Hello",
		Markdown:  "# Hello\n\nSecret body",
		CreatedAt: now - 3600,
		UpdatedAt: now - 3600,
		ExpiresAt: now - 10,
	}
	if err := st.Create(d); err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := st.Get("doc1")
	if err != nil || got.Markdown != d.Markdown {
		t.Fatalf("Get: %v, %+v", err, got)
	}

	list, err := st.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("List: %v, len=%d", err, len(list))
	}
	if list[0].Markdown != "" {
		t.Fatalf("List should omit markdown bodies, got %q", list[0].Markdown)
	}

	st.Touch("doc1")
	got, _ = st.Get("doc1")
	if got.ViewCount != 1 {
		t.Fatalf("ViewCount = %d, want 1", got.ViewCount)
	}

	if err := st.SetPassword("doc1", "salt:hash"); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	if err := st.Rotate("doc1", "doc2"); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := st.Get("doc1"); err != ErrNotFound {
		t.Fatalf("old id still exists: %v", err)
	}

	n, err := st.DeleteExpired(time.Now())
	if err != nil || n != 1 {
		t.Fatalf("DeleteExpired: n=%d err=%v", n, err)
	}
}
