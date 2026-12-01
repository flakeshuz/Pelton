//go:build js && wasm

// Package search is Pelton's local full-text search over cached messages.
package search

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	_ "github.com/peltonapp/Pelton/internal/storage"
)

const (
	defaultLimit = 50
	messageTable = "pelton_message_search"
)

// Doc is the indexable projection of a message. Only the fields worth searching
// are kept; the id ties a hit back to the stored message.
type Doc struct {
	ID        int64
	AccountID int64
	FolderID  int64
	Subject   string
	From      string
	To        string
	Cc        string
	Body      string
	Date      time.Time
}

// Sort is the order a page of results comes back in.
type Sort string

const (
	SortRelevance   Sort = "relevance"
	SortNewest      Sort = "newest"
	SortOldest      Sort = "oldest"
	SortSubjectAsc  Sort = "subjectAsc"
	SortSubjectDesc Sort = "subjectDesc"
)

// Query is a search request: free text plus optional field constraints and a
// date window.
type Query struct {
	Text        string
	From        string
	To          string
	Subject     string
	After       time.Time
	Before      time.Time
	Limit       int
	Offset      int
	Sort        Sort
	OnlyIDs     []int64
	RestrictIDs bool
}

// Hit is one search result: the message id and its relevance score.
type Hit struct {
	ID    int64
	Score float64
}

// Results is one page of hits plus how many documents matched in total.
type Results struct {
	Hits  []Hit
	Total uint64
}

// Index is the Node-hosted SQLite search index.
type Index struct {
	db *sql.DB
}

// Open opens the SQLite FTS5 index at path, creating it if needed.
func Open(path string) (*Index, error) {
	dbPath := path + ".sqlite"
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("search: create index directory: %w", err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("search: open index %q: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.PingContext(context.Background()); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("search: connect index %q: %w", dbPath, err)
	}
	if _, err := db.ExecContext(context.Background(), `CREATE VIRTUAL TABLE IF NOT EXISTS `+messageTable+` USING fts5(
		id UNINDEXED, account_id UNINDEXED, folder_id UNINDEXED,
		subject, from_text, to_text, cc, body,
		date UNINDEXED, subject_sort UNINDEXED,
		tokenize='unicode61 remove_diacritics 2'
	)`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("search: create FTS5 index: %w", err)
	}
	return &Index{db: db}, nil
}

// Close releases the index.
func (i *Index) Close() error {
	if err := i.db.Close(); err != nil {
		return fmt.Errorf("search: close index: %w", err)
	}
	return nil
}

// DocCount reports how many documents are indexed.
func (i *Index) DocCount() (uint64, error) {
	var count uint64
	if err := i.db.QueryRowContext(context.Background(), `SELECT count(*) FROM `+messageTable).Scan(&count); err != nil {
		return 0, fmt.Errorf("search: count documents: %w", err)
	}
	return count, nil
}

// IndexDoc adds or replaces one message in the index.
func (i *Index) IndexDoc(d Doc) error {
	if err := i.IndexBatch([]Doc{d}); err != nil {
		return fmt.Errorf("search: index message %d: %w", d.ID, err)
	}
	return nil
}

// IndexBatch indexes many messages in one transaction.
func (i *Index) IndexBatch(docs []Doc) error {
	ctx := context.Background()
	tx, err := i.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("search: begin batch: %w", err)
	}
	defer tx.Rollback()

	for _, d := range docs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+messageTable+` WHERE id = ?`, strconv.FormatInt(d.ID, 10)); err != nil {
			return fmt.Errorf("search: replace message %d: %w", d.ID, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO `+messageTable+`
			(id, account_id, folder_id, subject, from_text, to_text, cc, body, date, subject_sort)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			strconv.FormatInt(d.ID, 10), strconv.FormatInt(d.AccountID, 10), strconv.FormatInt(d.FolderID, 10),
			d.Subject, d.From, d.To, d.Cc, d.Body, d.Date.UnixNano(), subjectSortKey(d.Subject)); err != nil {
			return fmt.Errorf("search: batch message %d: %w", d.ID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("search: commit batch: %w", err)
	}
	return nil
}

// Delete removes a message from the index.
func (i *Index) Delete(id int64) error {
	if _, err := i.db.ExecContext(context.Background(), `DELETE FROM `+messageTable+` WHERE id = ?`, strconv.FormatInt(id, 10)); err != nil {
		return fmt.Errorf("search: delete message %d: %w", id, err)
	}
	return nil
}

// Search runs a query and returns one page of matching message ids in the order
// requested, along with the total number of matches.
func (i *Index) Search(q Query) (Results, error) {
	if q.RestrictIDs && len(q.OnlyIDs) == 0 {
		return Results{}, nil
	}
	results, err := i.search(q, false)
	if err != nil {
		return Results{}, err
	}
	if results.Total != 0 || !shouldFuzz(q.Text) {
		return results, nil
	}
	return i.searchFuzzy(q)
}

func (i *Index) search(q Query, fuzzy bool) (Results, error) {
	where, args, match, err := buildWhere(q, fuzzy)
	if err != nil {
		return Results{}, err
	}
	whereSQL := ""
	if len(where) != 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}
	var total uint64
	if err := i.db.QueryRowContext(context.Background(), `SELECT count(*) FROM `+messageTable+whereSQL, args...).Scan(&total); err != nil {
		return Results{}, fmt.Errorf("search: count query %q: %w", q.Text, err)
	}

	limit := q.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	order := sortSQL(q.Sort, match)
	query := `SELECT id, ` + scoreSQL(match) + ` AS score FROM ` + messageTable + whereSQL +
		` ORDER BY ` + order + ` LIMIT ? OFFSET ?`
	queryArgs := append(append([]any(nil), args...), limit, max(q.Offset, 0))
	rows, err := i.db.QueryContext(context.Background(), query, queryArgs...)
	if err != nil {
		return Results{}, fmt.Errorf("search: query %q: %w", q.Text, err)
	}
	defer rows.Close()
	hits := make([]Hit, 0, limit)
	for rows.Next() {
		var idText string
		var score float64
		if err := rows.Scan(&idText, &score); err != nil {
			return Results{}, fmt.Errorf("search: read query %q: %w", q.Text, err)
		}
		id, err := strconv.ParseInt(idText, 10, 64)
		if err != nil {
			return Results{}, fmt.Errorf("search: parse message id %q: %w", idText, err)
		}
		hits = append(hits, Hit{ID: id, Score: score})
	}
	if err := rows.Err(); err != nil {
		return Results{}, fmt.Errorf("search: finish query %q: %w", q.Text, err)
	}
	return Results{Hits: hits, Total: total}, nil
}

func (i *Index) searchFuzzy(q Query) (Results, error) {
	where, args, match, err := buildWhere(q, true)
	if err != nil {
		return Results{}, err
	}
	whereSQL := ""
	if len(where) != 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}
	query := `SELECT id, subject, from_text, to_text, cc, body, date, subject_sort, ` +
		scoreSQL(match) + ` AS score FROM ` + messageTable + whereSQL
	rows, err := i.db.QueryContext(context.Background(), query, args...)
	if err != nil {
		return Results{}, fmt.Errorf("search: fuzzy query %q: %w", q.Text, err)
	}
	defer rows.Close()
	type candidate struct {
		hit     Hit
		date    int64
		subject string
	}
	var hits []candidate
	for rows.Next() {
		var idText, subject, from, to, cc, body, sortKey string
		var date int64
		var score float64
		if err := rows.Scan(&idText, &subject, &from, &to, &cc, &body, &date, &sortKey, &score); err != nil {
			return Results{}, fmt.Errorf("search: read fuzzy query %q: %w", q.Text, err)
		}
		if !fuzzyMatches(q.Text, subject, from, to, cc, body) {
			continue
		}
		id, err := strconv.ParseInt(idText, 10, 64)
		if err != nil {
			return Results{}, fmt.Errorf("search: parse message id %q: %w", idText, err)
		}
		hits = append(hits, candidate{hit: Hit{ID: id, Score: -score}, date: date, subject: sortKey})
	}
	if err := rows.Err(); err != nil {
		return Results{}, fmt.Errorf("search: finish fuzzy query %q: %w", q.Text, err)
	}
	sort.Slice(hits, func(a, b int) bool {
		x, y := hits[a], hits[b]
		switch q.Sort {
		case SortNewest:
			if x.date != y.date {
				return x.date > y.date
			}
		case SortOldest:
			if x.date != y.date {
				return x.date < y.date
			}
		case SortSubjectAsc:
			if x.subject != y.subject {
				return x.subject < y.subject
			}
			if x.date != y.date {
				return x.date > y.date
			}
		case SortSubjectDesc:
			if x.subject != y.subject {
				return x.subject > y.subject
			}
			if x.date != y.date {
				return x.date > y.date
			}
		default:
			if x.hit.Score != y.hit.Score {
				return x.hit.Score > y.hit.Score
			}
			if x.date != y.date {
				return x.date > y.date
			}
		}
		return x.hit.ID < y.hit.ID
	})
	total := uint64(len(hits))
	start := min(max(q.Offset, 0), len(hits))
	limit := q.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	end := min(start+limit, len(hits))
	page := make([]Hit, 0, end-start)
	for _, hit := range hits[start:end] {
		page = append(page, hit.hit)
	}
	return Results{Hits: page, Total: total}, nil
}

func buildWhere(q Query, fuzzy bool) ([]string, []any, bool, error) {
	var where []string
	var args []any
	var matches []string
	match := false
	if strings.TrimSpace(q.Text) != "" {
		expr, ok := textExpression(q.Text, fuzzy)
		if !ok {
			return []string{"0"}, nil, false, nil
		}
		matches = append(matches, expr)
		match = true
	}
	for _, constraint := range []struct {
		value  string
		fields []string
	}{
		{q.From, []string{"from_text"}},
		{q.Subject, []string{"subject"}},
	} {
		if strings.TrimSpace(constraint.value) == "" {
			continue
		}
		parts := make([]string, 0, len(constraint.fields))
		for _, field := range constraint.fields {
			expr, ok := fieldExpression(field, constraint.value, false)
			if ok {
				parts = append(parts, expr)
			}
		}
		if len(parts) == 0 {
			return []string{"0"}, nil, match, nil
		}
		matches = append(matches, "("+strings.Join(parts, " OR ")+")")
		match = true
	}
	if strings.TrimSpace(q.To) != "" {
		parts := make([]string, 0, 2)
		for _, field := range []string{"to_text", "cc"} {
			if expr, ok := fieldExpression(field, q.To, false); ok {
				parts = append(parts, expr)
			}
		}
		if len(parts) == 0 {
			return []string{"0"}, nil, match, nil
		}
		matches = append(matches, "("+strings.Join(parts, " OR ")+")")
		match = true
	}
	if len(matches) != 0 {
		where = append(where, messageTable+" MATCH ?")
		args = append(args, strings.Join(matches, " AND "))
	}
	if !q.After.IsZero() {
		where = append(where, "CAST(date AS INTEGER) >= ?")
		args = append(args, q.After.UnixNano())
	}
	if !q.Before.IsZero() {
		where = append(where, "CAST(date AS INTEGER) < ?")
		args = append(args, q.Before.UnixNano())
	}
	if q.RestrictIDs {
		placeholders := make([]string, len(q.OnlyIDs))
		for i, id := range q.OnlyIDs {
			placeholders[i] = "?"
			args = append(args, strconv.FormatInt(id, 10))
		}
		where = append(where, "id IN ("+strings.Join(placeholders, ",")+")")
	}
	return where, args, match, nil
}

func textExpression(text string, fuzzy bool) (string, bool) {
	terms := searchWords(strings.TrimSpace(text))
	if len(terms) == 0 {
		return "", false
	}
	alternatives := make([]string, 0, 7)
	for _, field := range []string{"subject", "from_text", "to_text", "cc", "body"} {
		if fuzzy {
			alternatives = append(alternatives, fuzzyFieldExpression(field, terms))
		} else {
			alternatives = append(alternatives, fieldExpressionTerms(field, terms, true))
		}
	}
	if fuzzy {
		return "(" + strings.Join(alternatives, " OR ") + ")", true
	}
	last := terms[len(terms)-1]
	if utf8.RuneCountInString(last) >= 3 {
		rest := terms[:len(terms)-1]
		for _, field := range []string{"subject", "from_text"} {
			prefixTerms := append(append([]string(nil), rest...), last)
			alternatives = append(alternatives, fieldExpressionTerms(field, prefixTerms, true))
		}
	}
	return "(" + strings.Join(alternatives, " OR ") + ")", true
}

func fuzzyFieldExpression(field string, terms []string) string {
	prefixes := make([]string, 0, len(terms))
	for _, term := range terms {
		runes := []rune(strings.ToLower(term))
		if len(runes) == 0 {
			continue
		}
		prefixes = append(prefixes, `"`+strings.ReplaceAll(string(runes[0]), `"`, `""`)+`"*`)
	}
	return field + " : (" + strings.Join(prefixes, " AND ") + ")"
}

func fieldExpression(field, value string, prefix bool) (string, bool) {
	terms := searchWords(strings.TrimSpace(value))
	if len(terms) == 0 {
		return "", false
	}
	return fieldExpressionTerms(field, terms, prefix), true
}

func fieldExpressionTerms(field string, terms []string, prefix bool) string {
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

func scoreSQL(match bool) string {
	if !match {
		return "0"
	}
	return "bm25(" + messageTable + ", 0, 0, 0, 3.0, 2.0, 1.5, 1.5, 1.0, 0, 0)"
}

func sortSQL(s Sort, match bool) string {
	switch s {
	case SortNewest:
		return "CAST(date AS INTEGER) DESC, CAST(id AS INTEGER) ASC"
	case SortOldest:
		return "CAST(date AS INTEGER) ASC, CAST(id AS INTEGER) ASC"
	case SortSubjectAsc:
		return "subject_sort ASC, CAST(date AS INTEGER) DESC, CAST(id AS INTEGER) ASC"
	case SortSubjectDesc:
		return "subject_sort DESC, CAST(date AS INTEGER) DESC, CAST(id AS INTEGER) ASC"
	default:
		if match {
			return "score ASC, CAST(date AS INTEGER) DESC, CAST(id AS INTEGER) ASC"
		}
		return "CAST(date AS INTEGER) DESC, CAST(id AS INTEGER) ASC"
	}
}

func subjectSortKey(subject string) string {
	return strings.ToLower(strings.TrimSpace(subject))
}

func shouldFuzz(text string) bool {
	terms := searchWords(text)
	if len(terms) == 0 {
		return false
	}
	for _, term := range terms {
		if utf8.RuneCountInString(term) < 4 {
			return false
		}
	}
	return true
}

func fuzzyMatches(text, subject, from, to, cc, body string) bool {
	terms := searchWords(text)
	if len(terms) == 0 {
		return false
	}
	for _, field := range []string{subject, from, to, cc, body} {
		words := searchWords(field)
		allMatch := true
		for _, term := range terms {
			found := false
			for _, word := range words {
				if strings.HasPrefix(word, term) ||
					(len([]rune(term)) >= 4 && len([]rune(word)) >= 4 &&
						firstRune(term) == firstRune(word) && editDistanceAtMostOne(term, word)) {
					found = true
					break
				}
			}
			if !found {
				allMatch = false
				break
			}
		}
		if allMatch {
			return true
		}
	}
	return false
}

func searchWords(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
}

func firstRune(text string) rune {
	r, _ := utf8.DecodeRuneInString(text)
	return r
}

func editDistanceAtMostOne(a, b string) bool {
	x, y := []rune(a), []rune(b)
	if abs(len(x)-len(y)) > 1 {
		return false
	}
	if len(x) > len(y) {
		x, y = y, x
	}
	i, j, edits := 0, 0, 0
	for i < len(x) && j < len(y) {
		if x[i] == y[j] {
			i++
			j++
			continue
		}
		edits++
		if edits > 1 {
			return false
		}
		if len(x) == len(y) {
			i++
		}
		j++
	}
	if i < len(x) || j < len(y) {
		edits++
	}
	return edits <= 1
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func sortOrder(s Sort) []string {
	switch s {
	case SortNewest:
		return []string{"-date", "_id"}
	case SortOldest:
		return []string{"date", "_id"}
	case SortSubjectAsc:
		return []string{"subject_sort", "-date", "_id"}
	case SortSubjectDesc:
		return []string{"-subject_sort", "-date", "_id"}
	default:
		return []string{"-_score", "-date", "_id"}
	}
}
