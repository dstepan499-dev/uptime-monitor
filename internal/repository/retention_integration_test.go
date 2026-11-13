package repository

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"
)

// Temporary tables shadow production tables on this dedicated connection.
func TestRetentionPostgres(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL for PostgreSQL integration test")
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err = db.ExecContext(ctx, `CREATE TEMP TABLE check_logs (id SERIAL PRIMARY KEY, checked_at TIMESTAMPTZ NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err = db.ExecContext(ctx, `INSERT INTO check_logs(checked_at) VALUES ($1),($2),($3)`, cutoff.Add(-time.Second), cutoff, cutoff.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	r := &Repository{db: db}
	if n, err := r.DeleteOldCheckLogs(ctx, cutoff, 1); err != nil || n != 1 {
		t.Fatalf("deleted=%d error=%v", n, err)
	}
	if n, err := r.DeleteOldCheckLogs(ctx, cutoff, 1); err != nil || n != 0 {
		t.Fatalf("boundary deleted: n=%d error=%v", n, err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM check_logs`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("remaining=%d error=%v", count, err)
	}
}
