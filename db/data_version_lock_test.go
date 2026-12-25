package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// The global data version is bumped at commit time, at most once per
// transaction. Taking the single data_versions row lock mid-transaction used
// to serialize and deadlock unrelated writers, so the deferred bump is part of
// the concurrency contract.
func TestDataVersionBumpsOnceAtCommit(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := context.Background()
	before, err := d.CurrentDataVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}

	name := fmt.Sprintf("dv-commit-%d", time.Now().UnixNano())
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := tx.QueryRowContext(ctx,
		`INSERT INTO companies(name,nkey) VALUES($1,$1) RETURNING id`, name).Scan(&id); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, id) })
	// A second versioned write in the same transaction must not bump again.
	if _, err := tx.ExecContext(ctx, `UPDATE companies SET name = name WHERE id=$1`, id); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	mid, err := d.CurrentDataVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if mid != before {
		t.Fatalf("data version bumped before commit: %d -> %d", before, mid)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	after, err := d.CurrentDataVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after != before+1 {
		t.Fatalf("data version after commit = %d, want %d (one bump per transaction)", after, before+1)
	}

	rolled, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rolled.ExecContext(ctx,
		`INSERT INTO companies(name,nkey) VALUES($1,$1)`, name+"-rb"); err != nil {
		_ = rolled.Rollback()
		t.Fatal(err)
	}
	if err := rolled.Rollback(); err != nil {
		t.Fatal(err)
	}
	afterRollback, err := d.CurrentDataVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if afterRollback != after {
		t.Fatalf("rolled back transaction changed data version: %d -> %d", after, afterRollback)
	}
}
