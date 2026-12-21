package db

import (
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestSuffixTestDatabaseResolvesSplitEnv(t *testing.T) {
	t.Setenv("SUNCROW_PG_DSN", "")
	t.Setenv("SUNCROW_PG_HOST", "127.0.0.1")
	t.Setenv("SUNCROW_PG_PORT", "5432")
	t.Setenv("SUNCROW_PG_USER", "suncrow")
	t.Setenv("SUNCROW_PG_PASSWORD", "p@ss word")
	t.Setenv("SUNCROW_PG_DBNAME", "suncrow")
	t.Setenv("SUNCROW_PG_SSLMODE", "disable")

	SuffixTestDatabase("unitcheck")
	got := strings.TrimSpace(os.Getenv("SUNCROW_PG_DSN"))
	u, err := url.Parse(got)
	if err != nil {
		t.Fatalf("parse rewritten DSN: %v", err)
	}
	if u.Path != "/suncrow_unitcheck" {
		t.Fatalf("database path = %q, want /suncrow_unitcheck", u.Path)
	}
	if pw, _ := u.User.Password(); pw != "p@ss word" {
		t.Fatalf("password was not preserved through URL encoding")
	}
}

func TestSuffixTestDatabaseIsIdempotent(t *testing.T) {
	t.Setenv("SUNCROW_PG_DSN", "postgres://user@localhost/suncrow_unitcheck")
	SuffixTestDatabase("unitcheck")
	got := strings.TrimSpace(os.Getenv("SUNCROW_PG_DSN"))
	if !strings.HasSuffix(got, "/suncrow_unitcheck") {
		t.Fatalf("DSN was suffixed twice: %q", got)
	}
}
