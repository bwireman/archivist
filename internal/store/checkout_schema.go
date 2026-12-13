package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// ensureCheckoutSchema rebuilds a database that has no records.checkout column.
// Open and OpenExisting both call it. OpenReadOnly does not. The swap runs on
// one connection so PRAGMA foreign_keys=OFF applies to the DROP.
func (s *Store) ensureCheckoutSchema() error {
	if s == nil || s.db == nil || s.readOnly {
		return nil
	}
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	var table string
	err = conn.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'records'`).Scan(&table)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	var n int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('records') WHERE name = 'checkout'`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	// Restore even when BeginTx fails. The pool has one connection, so a
	// leftover OFF applies to the next statement on this store.
	defer func() { _, _ = conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`) }()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := swapCheckoutSchema(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func swapCheckoutSchema(tx *sql.Tx) error {
	stmts := []string{
		`CREATE TABLE records_next (
			id TEXT PRIMARY KEY,
			checkout TEXT NOT NULL DEFAULT '',
			slug TEXT NOT NULL,
			type TEXT NOT NULL,
			scope TEXT NOT NULL,
			title TEXT NOT NULL,
			status TEXT NOT NULL,
			severity TEXT,
			body TEXT NOT NULL,
			source_path TEXT NOT NULL,
			tags TEXT,
			applies_to TEXT,
			supersedes TEXT,
			superseded_by TEXT,
			provenance_commit TEXT,
			content_hash TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			UNIQUE (checkout, source_path)
		)`,
		`INSERT INTO records_next
			SELECT id, '', slug, type, scope, title, status, severity, body, source_path,
				tags, applies_to, supersedes, superseded_by, provenance_commit,
				content_hash, created_at, updated_at
			FROM records`,
		`DROP TABLE records`,
		`ALTER TABLE records_next RENAME TO records`,
		`CREATE INDEX idx_records_slug ON records(slug)`,
		`CREATE INDEX idx_records_type ON records(type)`,
		`CREATE INDEX idx_records_scope ON records(scope)`,
		`CREATE TABLE files_next (
			checkout TEXT NOT NULL DEFAULT '',
			path TEXT NOT NULL,
			content_hash TEXT NOT NULL,
			package_name TEXT,
			indexed_at TEXT NOT NULL,
			PRIMARY KEY (checkout, path)
		)`,
		`INSERT INTO files_next SELECT '', path, content_hash, package_name, indexed_at FROM files`,
		`DROP TABLE files`,
		`ALTER TABLE files_next RENAME TO files`,
		`CREATE TABLE symbols_next (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			checkout TEXT NOT NULL DEFAULT '',
			file_path TEXT NOT NULL,
			name TEXT NOT NULL,
			kind TEXT NOT NULL,
			line INTEGER NOT NULL,
			doc_line TEXT,
			exported INTEGER NOT NULL DEFAULT 0
		)`,
		`INSERT INTO symbols_next (checkout, file_path, name, kind, line, doc_line, exported)
			SELECT '', file_path, name, kind, line, doc_line, exported FROM symbols`,
		`DROP TABLE symbols`,
		`ALTER TABLE symbols_next RENAME TO symbols`,
		`CREATE INDEX idx_symbols_path ON symbols(checkout, file_path)`,
		`CREATE INDEX idx_symbols_name ON symbols(checkout, name)`,
		`CREATE TABLE symbol_edges_next (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			checkout TEXT NOT NULL DEFAULT '',
			from_file TEXT NOT NULL,
			to_path TEXT NOT NULL,
			edge_type TEXT NOT NULL
		)`,
		`INSERT INTO symbol_edges_next (checkout, from_file, to_path, edge_type)
			SELECT '', from_file, to_path, edge_type FROM symbol_edges`,
		`DROP TABLE symbol_edges`,
		`ALTER TABLE symbol_edges_next RENAME TO symbol_edges`,
		`CREATE INDEX idx_symbol_edges_from ON symbol_edges(checkout, from_file)`,
		`CREATE TABLE commits_next (
			checkout TEXT NOT NULL DEFAULT '',
			hash TEXT NOT NULL,
			subject TEXT,
			body TEXT,
			author TEXT,
			authored_at TEXT,
			indexed_at TEXT NOT NULL,
			PRIMARY KEY (checkout, hash)
		)`,
		`INSERT INTO commits_next SELECT '', hash, subject, body, author, authored_at, indexed_at FROM commits`,
		`DROP TABLE commits`,
		`ALTER TABLE commits_next RENAME TO commits`,
		`CREATE TABLE record_links_next (
			kind TEXT NOT NULL,
			from_checkout TEXT NOT NULL DEFAULT '',
			from_id TEXT NOT NULL DEFAULT '',
			to_root TEXT NOT NULL,
			to_id TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (kind, from_checkout, from_id, to_root, to_id)
		)`,
		`INSERT INTO record_links_next
			SELECT kind, '', from_id, to_root, to_id FROM record_links`,
		`DROP TABLE record_links`,
		`ALTER TABLE record_links_next RENAME TO record_links`,
		`CREATE TABLE IF NOT EXISTS checkouts (
			path TEXT PRIMARY KEY,
			dir TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS checkout_meta (
			checkout TEXT NOT NULL,
			key TEXT NOT NULL,
			value TEXT NOT NULL,
			PRIMARY KEY (checkout, key)
		)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("checkout schema: %w", err)
		}
	}
	return rebuildFTSTx(tx)
}

func rebuildFTSTx(tx *sql.Tx) error {
	if _, err := tx.Exec(`DELETE FROM meta WHERE key = ?`, MetaFTSTokenizer); err != nil {
		return err
	}
	if _, err := tx.Exec(`DROP TABLE IF EXISTS records_fts`); err != nil {
		return err
	}
	if _, err := tx.Exec(`
CREATE VIRTUAL TABLE records_fts USING fts5(
	record_id UNINDEXED,
	title, body, tags, applies_to,
	tokenize = '` + ftsTokenizer + `'
)`); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT id, title, body, COALESCE(tags,''), COALESCE(applies_to,'') FROM records`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, title, body, tags, applies string
		if err := rows.Scan(&id, &title, &body, &tags, &applies); err != nil {
			return err
		}
		if err := insertFTS(tx, id, title, body, strings.Join(decodeJSONList(tags), " "), strings.Join(decodeJSONList(applies), " ")); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = tx.Exec(`
INSERT INTO meta (key, value) VALUES (?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value
`, MetaFTSTokenizer, ftsSchema)
	return err
}

func (s *Store) RegisterCheckout(path, dir string) error {
	if s == nil || s.db == nil || path == "" || dir == "" {
		return nil
	}
	_, err := s.db.Exec(`INSERT INTO checkouts (path, dir) VALUES (?, ?) ON CONFLICT(path) DO NOTHING`, path, dir)
	return err
}

// ListCheckouts returns registered repository paths ordered by path.
// A database without the table returns an empty list.
func (s *Store) ListCheckouts() ([]string, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT path FROM checkouts ORDER BY path`)
	if noSuchTable(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		out = append(out, path)
	}
	return out, rows.Err()
}

func (s *Store) HasCheckout(path string) (bool, error) {
	if s == nil || s.db == nil || path == "" {
		return false, nil
	}
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM checkouts WHERE path = ?`, path).Scan(&n)
	return n > 0, err
}

func (s *Store) SetCheckoutMeta(checkout, key, value string) error {
	_, err := s.db.Exec(`
INSERT INTO checkout_meta (checkout, key, value) VALUES (?, ?, ?)
ON CONFLICT(checkout, key) DO UPDATE SET value = excluded.value
`, checkout, key, value)
	return err
}

// DeleteCheckoutMeta removes every meta row stored under one checkout spelling.
func (s *Store) DeleteCheckoutMeta(checkout string) error {
	_, err := s.db.Exec(`DELETE FROM checkout_meta WHERE checkout = ?`, checkout)
	return err
}

func (s *Store) GetCheckoutMeta(checkout, key string) (string, bool, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM checkout_meta WHERE checkout = ? AND key = ?`, checkout, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}
