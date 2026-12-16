package store

import (
	"strings"
	"testing"
)

func TestOpenSelectsBackend(t *testing.T) {
	cases := []struct {
		name    string
		cfg     Config
		wantErr string
	}{
		{"default is sqlite", Config{DBPath: ":memory:"}, ""},
		{"sqlite rejects dsn", Config{Backend: "sqlite", DBPath: ":memory:", DatabaseURL: "postgres://x"}, "ignores MDART_DATABASE_URL"},
		{"postgres needs dsn", Config{Backend: "postgres"}, "requires MDART_DATABASE_URL"},
		{"unknown backend", Config{Backend: "mysql"}, `unknown MDART_DB_BACKEND "mysql"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, err := Open(tc.cfg)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Open: %v", err)
				}
				_ = st.Close()
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestPostgresDSNDefaults(t *testing.T) {
	out, err := postgresDSN("postgres://u:p@db:5432/mdart")
	if err != nil {
		t.Fatalf("postgresDSN: %v", err)
	}
	if !strings.Contains(out, "connect_timeout=5") || !strings.Contains(out, "statement_timeout=10s") {
		t.Fatalf("missing defaults: %s", out)
	}
	out, err = postgresDSN("postgres://u:p@db/mdart?sslmode=verify-full&statement_timeout=2s")
	if err != nil {
		t.Fatalf("postgresDSN: %v", err)
	}
	if strings.Count(out, "statement_timeout") != 1 || !strings.Contains(out, "statement_timeout=2s") || !strings.Contains(out, "sslmode=verify-full") {
		t.Fatalf("operator values not preserved: %s", out)
	}
	if _, err := postgresDSN("://bad"); err == nil {
		t.Fatalf("bad DSN accepted")
	}
}

func TestPostgresDSNGards(t *testing.T) {
	if _, err := postgresDSN("host=db user=secret dbname=mdart"); err == nil || !strings.Contains(err.Error(), "postgres://") {
		t.Fatalf("keyword DSN = %v, want a postgres:// hint", err)
	}
	if _, err := postgresDSN("mysql://u:secret@db/mdart"); err == nil {
		t.Fatalf("non-postgres scheme accepted")
	}
	_, err := postgresDSN("postgres://u:secret@db:notaport/mdart")
	if err == nil {
		t.Fatalf("bad port accepted")
	}
	if strings.Contains(err.Error(), "secret") {
		t.Fatalf("error echoes the password: %v", err)
	}

	out, err := postgresDSN("postgres://u:p@db/mdart?connect_timeout=9&pool_max_conns=20")
	if err != nil {
		t.Fatalf("postgresDSN: %v", err)
	}
	if !strings.Contains(out, "connect_timeout=9") {
		t.Fatalf("operator connect_timeout not preserved: %s", out)
	}
	if strings.Contains(out, "pool_max_conns") {
		t.Fatalf("pgxpool-only option kept: %s", out)
	}
}

func TestOpenPostgresFailures(t *testing.T) {
	if _, err := openPostgres("postgres://u:secret@db:notaport/mdart"); err == nil || !strings.Contains(err.Error(), "parse MDART_DATABASE_URL") {
		t.Fatalf("bad dsn: %v", err)
	} else if strings.Contains(err.Error(), "secret") {
		t.Fatalf("error echoes the password: %v", err)
	}
	if _, err := openPostgres("postgres://u:p@db/mdart?sslmode=bogus"); err == nil {
		t.Fatalf("invalid sslmode accepted")
	}
	if _, err := openPostgres("postgres://u:p@127.0.0.1:1/mdart?sslmode=disable"); err == nil || !strings.Contains(err.Error(), "init postgres") {
		t.Fatalf("unreachable database: %v", err)
	}
}
