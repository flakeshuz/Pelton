//go:build js && wasm

package notes

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	_ "github.com/peltonapp/Pelton/internal/storage"
)

const (
	noteSearchTable = "pelton_note_search"
	noteMetaTable   = "pelton_note_search_meta"
)

type searchIndex struct {
	db *sql.DB
}

type searchDoc struct {
	Title    string `json:"title"`
	Aliases  string `json:"aliases"`
	Headings string `json:"headings"`
	Tags     string `json:"tags"`
	Body     string `json:"body"`
}

func openSearch(dir, vault string) (*searchIndex, bool, error) {
	dbPath := dir + ".sqlite"
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, false, fmt.Errorf("notes: create search directory: %w", err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, false, fmt.Errorf("notes: open search index: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("notes: connect search index: %w", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS `+noteMetaTable+` (name TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE VIRTUAL TABLE IF NOT EXISTS `+noteSearchTable+` USING fts5(
			path UNINDEXED, title, aliases, headings, tags, body,
			tokenize='unicode61 remove_diacritics 2'
		)`); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("notes: create FTS5 index: %w", err)
	}
	var current string
	err = db.QueryRowContext(ctx, `SELECT value FROM `+noteMetaTable+` WHERE name = 'vault'`).Scan(&current)
	fresh := err == sql.ErrNoRows || current != vault
	if err != nil && err != sql.ErrNoRows {
		_ = db.Close()
		return nil, false, fmt.Errorf("notes: read search index vault: %w", err)
	}
	if fresh {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			_ = db.Close()
			return nil, false, fmt.Errorf("notes: begin search index reset: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+noteSearchTable); err == nil {
			_, err = tx.ExecContext(ctx, `INSERT INTO `+noteMetaTable+` (name, value) VALUES ('vault', ?)
				ON CONFLICT(name) DO UPDATE SET value = excluded.value`, vault)
		}
		if err != nil {
			_ = tx.Rollback()
			_ = db.Close()
			return nil, false, fmt.Errorf("notes: reset search index: %w", err)
		}
		if err := tx.Commit(); err != nil {
			_ = db.Close()
			return nil, false, fmt.Errorf("notes: commit search index reset: %w", err)
		}
	}
	return &searchIndex{db: db}, fresh, nil
}

func (s *searchIndex) close() error {
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("notes: close search index: %w", err)
	}
	return nil
}

func (s *searchIndex) put(docs map[string]searchDoc, removed []string) error {
	if len(docs) == 0 && len(removed) == 0 {
		return nil
	}
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("notes: begin search batch: %w", err)
	}
	defer tx.Rollback()
	for path, d := range docs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+noteSearchTable+` WHERE path = ?`, path); err != nil {
			return fmt.Errorf("notes: replace search document %q: %w", path, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO `+noteSearchTable+` (path, title, aliases, headings, tags, body)
			VALUES (?, ?, ?, ?, ?, ?)`, path, d.Title, d.Aliases, d.Headings, d.Tags, d.Body); err != nil {
			return fmt.Errorf("notes: index %q: %w", path, err)
		}
	}
	for _, path := range removed {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+noteSearchTable+` WHERE path = ?`, path); err != nil {
			return fmt.Errorf("notes: remove search document %q: %w", path, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("notes: commit search batch: %w", err)
	}
	return nil
}

func (s *searchIndex) phrase(text string, limit int) ([]string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	quoted := `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
	return s.searchMatch("body : "+quoted, limit, true)
}

func (s *searchIndex) search(text string, limit int) ([]string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	terms := strings.Fields(text)
	alternatives := make([]string, 0, 7)
	for _, field := range []string{"title", "aliases", "tags", "headings", "body"} {
		alternatives = append(alternatives, noteFieldExpression(field, terms, true))
	}
	last := strings.ToLower(terms[len(terms)-1])
	if utf8.RuneCountInString(last) >= 2 {
		rest := terms[:len(terms)-1]
		for _, field := range []string{"title", "body"} {
			prefixTerms := append(append([]string(nil), rest...), last)
			alternatives = append(alternatives, noteFieldExpression(field, prefixTerms, true))
		}
	}
	return s.searchMatch("("+strings.Join(alternatives, " OR ")+")", limit, true)
}

func (s *searchIndex) searchMatch(expression string, limit int, rank bool) ([]string, error) {
	if limit <= 0 {
		limit = 50
	}
	order := "path ASC"
	if rank {
		order = "bm25(" + noteSearchTable + ", 0, 4, 3, 1.5, 2, 1) ASC, path ASC"
	}
	rows, err := s.db.QueryContext(context.Background(), `SELECT path FROM `+noteSearchTable+
		` WHERE `+noteSearchTable+` MATCH ? ORDER BY `+order+` LIMIT ?`, expression, limit)
	if err != nil {
		return nil, fmt.Errorf("notes: search %q: %w", expression, err)
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, fmt.Errorf("notes: read search results: %w", err)
		}
		paths = append(paths, path)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("notes: finish search results: %w", err)
	}
	return paths, nil
}

func noteFieldExpression(field string, terms []string, prefix bool) string {
	parts := make([]string, 0, len(terms))
	for _, term := range terms {
		quoted := `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
		if prefix {
			quoted += "*"
		}
		parts = append(parts, quoted)
	}
	return field + " : (" + strings.Join(parts, " AND ") + ")"
}
