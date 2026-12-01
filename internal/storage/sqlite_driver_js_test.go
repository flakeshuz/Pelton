//go:build js && wasm

package storage

import (
	"context"
	"path/filepath"
	"testing"
)

func TestNodeSQLiteHostRunsMigrationsAndTransactions(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "pelton.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := db.RunMigrations(context.Background()); err != nil {
		t.Fatal(err)
	}

	var migrationCount int
	if err := db.sql.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&migrationCount); err != nil {
		t.Fatal(err)
	}
	if migrationCount != 85 {
		t.Fatalf("got %d applied migrations, want 85", migrationCount)
	}

	var regexpMatched int
	if err := db.sql.QueryRow(`SELECT 'subject' REGEXP '^subj'`).Scan(&regexpMatched); err != nil {
		t.Fatal(err)
	}
	if regexpMatched != 1 {
		t.Fatalf("Go regexp SQLite function returned %d, want 1", regexpMatched)
	}

	if _, err := db.sql.Exec(`CREATE TABLE wasm_driver_probe (id INTEGER PRIMARY KEY, body BLOB NOT NULL, count INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	result, err := db.sql.Exec(`INSERT INTO wasm_driver_probe (body, count) VALUES (?, ?)`, []byte{0, 1, 255}, int64(7))
	if err != nil {
		t.Fatal(err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}

	tx, err := db.sql.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`UPDATE wasm_driver_probe SET count = ? WHERE id = ?`, int64(8), id); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	var body []byte
	var count int64
	if err := db.sql.QueryRow(`SELECT body, count FROM wasm_driver_probe WHERE id = ?`, id).Scan(&body, &count); err != nil {
		t.Fatal(err)
	}
	if string(body) != string([]byte{0, 1, 255}) || count != 8 {
		t.Fatalf("got body %v and count %d", body, count)
	}
}
