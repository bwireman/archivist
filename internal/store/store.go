// Package store persists the archive and code map in SQLite.
package store

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bwireman/archivist/internal/config"
	"github.com/bwireman/archivist/internal/record"

	_ "modernc.org/sqlite" // register the database/sql driver
)

const (
	MetaLastIndexedAt  = "last_indexed_at"
	MetaCodemapVersion = "codemap_version"
	MetaFTSTokenizer   = "fts_tokenizer"
)

// ftsTokenizer is a constant, so concatenating it into CREATE VIRTUAL TABLE is safe.
// ftsSchema is the meta value. It changes when the indexed columns change.
const (
	ftsTokenizer = "porter unicode61"
	ftsSchema    = "porter unicode61+applies_to"
)

type Store struct {
	db       *sql.DB
	readOnly bool
}

// ReadOnly reports whether this connection was opened with OpenReadOnly.
func (s *Store) ReadOnly() bool {
	return s != nil && s.readOnly
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create store dir: %w", err)
	}
	dsn, err := sqliteDSN(path)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.initialize(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize store: %w", err)
	}
	if err := s.purgeOrphans(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("purge orphans: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	db := s.db
	s.db = nil
	return db.Close()
}

// OpenReadOnly opens an existing database for reads. It does not create the
// file, parent directories, schema, or orphan cleanup. When the directory
// cannot hold a WAL shared-memory file, it retries with immutable=1.
func OpenReadOnly(path string) (*Store, error) {
	s, err := openExisting(path, sqliteDSNReadOnly)
	if err != nil && !os.IsNotExist(err) {
		if s2, err2 := openExisting(path, sqliteDSNImmutable); err2 == nil {
			s2.readOnly = true
			return s2, nil
		}
	}
	if err != nil {
		return nil, err
	}
	s.readOnly = true
	return s, nil
}

// NeedsInit wraps a missing-database error with the init hint. Other errors
// are returned unchanged.
func NeedsInit(path string, err error) error {
	if err != nil && os.IsNotExist(err) {
		return fmt.Errorf("%s does not exist; run archivist init: %w", path, err)
	}
	return err
}

// OpenExisting opens an existing database for writes. It does not create the
// file or parent directories. It rebuilds records_fts when the tokenizer
// marker is old and creates embed_giveup when that table is missing.
func OpenExisting(path string) (*Store, error) {
	s, err := openExisting(path, sqliteDSNExisting)
	if err != nil {
		return nil, err
	}
	if err := s.ensureCheckoutSchema(); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.ensureFTS(); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.ensureEmbedGiveup(); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.ensureFileVectors(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func openExisting(path string, dsnFn func(string) (string, error)) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	dsn, err := dsnFn(path)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	return &Store{db: db}, nil
}

func sqliteDSN(path string) (string, error) {
	q, err := dsnQuery(path)
	if err != nil {
		return "", err
	}
	q.Set("_journal_mode", "WAL")
	return path + "?" + q.Encode(), nil
}

func sqliteDSNReadOnly(path string) (string, error) {
	return sqliteFileDSN(path, "ro", false)
}

func sqliteDSNImmutable(path string) (string, error) {
	return sqliteFileDSN(path, "ro", true)
}

func sqliteDSNExisting(path string) (string, error) {
	return sqliteFileDSN(path, "rw", false)
}

// sqliteFileDSN builds a file: URI so SQLite applies mode and immutable.
// Those parameters are ignored on a plain path. This does not set journal mode.
// The path is absolute: a relative Path is parsed as the URI host.
func sqliteFileDSN(fsPath, mode string, immutable bool) (string, error) {
	abs, err := filepath.Abs(fsPath)
	if err != nil {
		return "", err
	}
	abs = filepath.ToSlash(abs)
	q, err := dsnQuery(abs)
	if err != nil {
		return "", err
	}
	q.Set("mode", mode)
	if immutable {
		q.Set("immutable", "1")
	}
	if !strings.HasPrefix(abs, "/") {
		abs = "/" + abs
	}
	u := url.URL{Scheme: "file", Path: abs, RawQuery: q.Encode()}
	return u.String(), nil
}

// dsnQuery returns driver-validated keys. Do not use _pragma: those values
// are executed as raw PRAGMA SQL. '?' and '#' would start a DSN query string,
// so they are rejected in the filesystem path.
func dsnQuery(path string) (url.Values, error) {
	if strings.ContainsAny(path, "?#") {
		return nil, errors.New("sqlite path must not contain ? or #")
	}
	q := url.Values{}
	q.Set("_busy_timeout", "5000")
	q.Set("_foreign_keys", "on")
	return q, nil
}

// placeholders returns n bound-parameter markers. Concatenate only this into
// SQL (for IN lists), never the values themselves.
func placeholders(n int) string {
	if n < 1 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

func (s *Store) initialize() error {
	schema := `
CREATE TABLE IF NOT EXISTS meta (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS records (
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
);

CREATE INDEX IF NOT EXISTS idx_records_slug ON records(slug);
CREATE INDEX IF NOT EXISTS idx_records_type ON records(type);
CREATE INDEX IF NOT EXISTS idx_records_scope ON records(scope);

CREATE TABLE IF NOT EXISTS record_vectors (
    record_id TEXT PRIMARY KEY,
    model TEXT NOT NULL,
    dim INTEGER NOT NULL,
    embedding BLOB NOT NULL,
    FOREIGN KEY(record_id) REFERENCES records(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS embed_queue (
    record_id TEXT PRIMARY KEY,
    text_hash TEXT NOT NULL,
    enqueued_at TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    last_error TEXT,
    FOREIGN KEY(record_id) REFERENCES records(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS files (
    checkout TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL,
    content_hash TEXT NOT NULL,
    package_name TEXT,
    indexed_at TEXT NOT NULL,
    PRIMARY KEY (checkout, path)
);

CREATE TABLE IF NOT EXISTS symbols (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    checkout TEXT NOT NULL DEFAULT '',
    file_path TEXT NOT NULL,
    name TEXT NOT NULL,
    kind TEXT NOT NULL,
    line INTEGER NOT NULL,
    doc_line TEXT,
    exported INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_symbols_path ON symbols(checkout, file_path);
CREATE INDEX IF NOT EXISTS idx_symbols_name ON symbols(checkout, name);

CREATE TABLE IF NOT EXISTS symbol_edges (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    checkout TEXT NOT NULL DEFAULT '',
    from_file TEXT NOT NULL,
    to_path TEXT NOT NULL,
    edge_type TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_symbol_edges_from ON symbol_edges(checkout, from_file);

CREATE TABLE IF NOT EXISTS commits (
    checkout TEXT NOT NULL DEFAULT '',
    hash TEXT NOT NULL,
    subject TEXT,
    body TEXT,
    author TEXT,
    authored_at TEXT,
    indexed_at TEXT NOT NULL,
    PRIMARY KEY (checkout, hash)
);

CREATE TABLE IF NOT EXISTS record_links (
    kind TEXT NOT NULL,
    from_checkout TEXT NOT NULL DEFAULT '',
    from_id TEXT NOT NULL DEFAULT '',
    to_root TEXT NOT NULL,
    to_id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (kind, from_checkout, from_id, to_root, to_id)
);

CREATE TABLE IF NOT EXISTS checkouts (
    path TEXT PRIMARY KEY,
    dir TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS checkout_meta (
    checkout TEXT NOT NULL,
    key TEXT NOT NULL,
    value TEXT NOT NULL,
    PRIMARY KEY (checkout, key)
);
`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	if err := s.ensureEmbedGiveup(); err != nil {
		return err
	}
	if err := s.ensureFileVectors(); err != nil {
		return err
	}
	if err := s.ensureCheckoutSchema(); err != nil {
		return err
	}
	return s.ensureFTS()
}

func (s *Store) ensureEmbedGiveup() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS embed_giveup (
    record_id TEXT PRIMARY KEY,
    attempts INTEGER NOT NULL,
    last_error TEXT,
    failed_at TEXT NOT NULL
)`)
	return err
}

func (s *Store) purgeOrphans() error {
	stmts := []string{
		`DELETE FROM embed_queue WHERE record_id NOT IN (SELECT id FROM records)`,
		`DELETE FROM record_vectors WHERE record_id NOT IN (SELECT id FROM records)`,
		`DELETE FROM embed_giveup WHERE record_id NOT IN (SELECT id FROM records)`,
		`DELETE FROM records_fts WHERE record_id NOT IN (SELECT id FROM records)`,
		`DELETE FROM file_embed_queue WHERE NOT EXISTS (
			SELECT 1 FROM files f WHERE f.checkout = file_embed_queue.checkout AND f.path = file_embed_queue.path)`,
		`DELETE FROM file_vectors WHERE NOT EXISTS (
			SELECT 1 FROM files f WHERE f.checkout = file_vectors.checkout AND f.path = file_vectors.path)`,
		`DELETE FROM file_embed_giveup WHERE NOT EXISTS (
			SELECT 1 FROM files f WHERE f.checkout = file_embed_giveup.checkout AND f.path = file_embed_giveup.path)`,
	}
	for _, q := range stmts {
		if _, err := s.db.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

// ensureFTS rebuilds records_fts from records when meta fts_tokenizer is not
// ftsSchema. The tokenize clause stays porter unicode61.
func (s *Store) ensureFTS() error {
	have, _, err := s.GetMeta(MetaFTSTokenizer)
	if err != nil || have == ftsSchema {
		return err
	}
	recs, err := s.AllRecords()
	if err != nil {
		return err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DROP TABLE IF EXISTS records_fts`); err != nil {
		return err
	}
	if _, err := tx.Exec(`
CREATE VIRTUAL TABLE records_fts USING fts5(
    record_id UNINDEXED,
    title, body, tags, applies_to,
    tokenize = '` + ftsTokenizer + `'
);
`); err != nil {
		return err
	}
	for _, r := range recs {
		if err := insertFTS(tx, r.ID, r.Title, r.Body, strings.Join(r.Tags, " "), strings.Join(r.AppliesTo, " ")); err != nil {
			return err
		}
	}
	// Same transaction as the new table, so a failed marker cannot rebuild twice.
	if _, err := tx.Exec(`
INSERT INTO meta (key, value) VALUES (?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value
`, MetaFTSTokenizer, ftsSchema); err != nil {
		return err
	}
	return tx.Commit()
}

func insertFTS(tx *sql.Tx, id, title, body, tags, appliesTo string) error {
	_, err := tx.Exec(`INSERT INTO records_fts(record_id, title, body, tags, applies_to) VALUES (?, ?, ?, ?, ?)`,
		id, title, body, tags, appliesTo)
	return err
}

func (s *Store) GetMeta(key string) (string, bool, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

func (s *Store) SetMeta(key, value string) error {
	_, err := s.db.Exec(`
INSERT INTO meta (key, value) VALUES (?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value
`, key, value)
	return err
}

func (s *Store) LastIndexedAt() (time.Time, bool, error) {
	val, ok, err := s.GetMeta(MetaLastIndexedAt)
	if err != nil || !ok {
		return time.Time{}, ok, err
	}
	t, err := time.Parse(time.RFC3339, val)
	return t, true, err
}

// CheckoutLastIndexedAt reads checkout_meta last_indexed_at.
func (s *Store) CheckoutLastIndexedAt(checkout string) (time.Time, bool, error) {
	val, ok, err := s.GetCheckoutMeta(checkout, MetaLastIndexedAt)
	if err != nil || !ok {
		return time.Time{}, ok, err
	}
	t, err := time.Parse(time.RFC3339, val)
	return t, true, err
}

// CheckoutIndexedAt is this checkout's timestamp. The home meta row is used
// only when this checkout has no files and the schema swap left rows at
// checkout "".
func (s *Store) CheckoutIndexedAt(checkout string) (time.Time, bool, error) {
	t, ok, err := s.CheckoutLastIndexedAt(checkout)
	if err != nil || ok {
		return t, ok, err
	}
	n, err := s.CheckoutFileCount(checkout)
	if err != nil || n > 0 {
		return time.Time{}, false, err
	}
	legacy, err := s.CheckoutFileCount("")
	if err != nil || legacy == 0 {
		return time.Time{}, false, err
	}
	return s.LastIndexedAt()
}

func (s *Store) StampIndexed(t time.Time) error {
	return s.SetMeta(MetaLastIndexedAt, t.UTC().Format(time.RFC3339))
}

func encodeJSONList(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(items)
	return string(b)
}

func decodeJSONList(raw string) []string {
	if raw == "" || raw == "[]" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

func scanRecord(row scanner) (*record.Record, error) {
	var r record.Record
	var tags, applies, supersedes sql.NullString
	var severity, supersededBy, prov sql.NullString
	var createdAt, updatedAt string
	err := row.Scan(
		&r.ID, &r.Checkout, &r.Slug, &r.Type, &r.Scope, &r.Title, &r.Status, &severity,
		&r.Body, &r.SourcePath, &tags, &applies, &supersedes, &supersededBy, &prov,
		&r.ContentHash, &createdAt, &updatedAt,
	)
	if err != nil {
		return nil, err
	}
	if severity.Valid {
		r.Severity = record.Severity(severity.String)
	}
	if supersededBy.Valid {
		r.SupersededBy = supersededBy.String
	}
	if prov.Valid {
		r.ProvenanceCommit = prov.String
	}
	r.Tags = decodeJSONList(tags.String)
	r.AppliesTo = decodeJSONList(applies.String)
	r.Supersedes = decodeJSONList(supersedes.String)
	r.CreatedAt, err = time.Parse(time.RFC3339, createdAt)
	if err != nil {
		return nil, fmt.Errorf("record %s created_at: %w", r.ID, err)
	}
	r.UpdatedAt, err = time.Parse(time.RFC3339, updatedAt)
	if err != nil {
		return nil, fmt.Errorf("record %s updated_at: %w", r.ID, err)
	}
	return &r, nil
}

type scanner interface {
	Scan(dest ...any) error
}

const recordCols = `id, checkout, slug, type, scope, title, status, severity, body, source_path, tags, applies_to, supersedes, superseded_by, provenance_commit, content_hash, created_at, updated_at`

func (s *Store) UpsertRecord(r *record.Record) error {
	if r.Checkout != "" {
		canon, err := config.Canonical(r.Checkout)
		if err != nil {
			return err
		}
		r.Checkout = canon
	}
	if existing, ok, err := s.GetRecordByPath(r.Checkout, r.SourcePath); err != nil {
		return err
	} else if ok {
		r.ID = existing.ID
		if r.CreatedAt.IsZero() {
			r.CreatedAt = existing.CreatedAt
		}
	}
	if r.ID == "" {
		return errors.New("record id is required")
	}
	if r.ContentHash == "" {
		r.ContentHash = record.ContentHash(r)
	}
	stored, found, err := s.GetRecordByID(r.ID)
	if err != nil {
		return err
	}
	if found && stored.ContentHash == r.ContentHash && stored.SourcePath == r.SourcePath {
		// Embed text did not change, so the vector and queue stay.
		// fillRecordIdentity keeps an empty checkout, slug, supersedes,
		// superseded_by, or provenance.
		return s.fillRecordIdentity(stored, r)
	}
	if found {
		// A content edit must not clear identity the caller left empty.
		// Global and dev scopes have no checkout, so an empty checkout
		// there is stored.
		if r.Checkout == "" && r.Scope != record.ScopeGlobal && r.Scope != record.ScopeDev {
			r.Checkout = stored.Checkout
		}
		if r.Slug == "" {
			r.Slug = stored.Slug
		}
		if r.ProvenanceCommit == "" {
			r.ProvenanceCommit = stored.ProvenanceCommit
		}
		if r.SupersededBy == "" {
			r.SupersededBy = stored.SupersededBy
		}
		if len(r.Supersedes) == 0 {
			r.Supersedes = stored.Supersedes
		}
	}
	embedChanged := found && stored.EmbedText() != r.EmbedText()

	now := time.Now().UTC()
	if r.CreatedAt.IsZero() {
		r.CreatedAt = now
	}
	r.UpdatedAt = now
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(`
INSERT INTO records (id, checkout, slug, type, scope, title, status, severity, body, source_path, tags, applies_to, supersedes, superseded_by, provenance_commit, content_hash, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
    checkout = excluded.checkout,
    slug = excluded.slug,
    type = excluded.type,
    scope = excluded.scope,
    title = excluded.title,
    status = excluded.status,
    severity = excluded.severity,
    body = excluded.body,
    source_path = excluded.source_path,
    tags = excluded.tags,
    applies_to = excluded.applies_to,
    supersedes = excluded.supersedes,
    superseded_by = excluded.superseded_by,
    provenance_commit = excluded.provenance_commit,
    content_hash = excluded.content_hash,
    updated_at = excluded.updated_at
`, r.ID, r.Checkout, r.Slug, string(r.Type), string(r.Scope), r.Title, string(r.Status),
		nullString(string(r.Severity)), r.Body, r.SourcePath,
		encodeJSONList(r.Tags), encodeJSONList(r.AppliesTo), encodeJSONList(r.Supersedes),
		nullString(r.SupersededBy), nullString(r.ProvenanceCommit), r.ContentHash,
		r.CreatedAt.UTC().Format(time.RFC3339), r.UpdatedAt.UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}

	_, err = tx.Exec(`DELETE FROM records_fts WHERE record_id = ?`, r.ID)
	if err != nil {
		return err
	}
	if err = insertFTS(tx, r.ID, r.Title, r.Body, strings.Join(r.Tags, " "), strings.Join(r.AppliesTo, " ")); err != nil {
		return err
	}
	if embedChanged {
		if _, err = tx.Exec(`DELETE FROM record_vectors WHERE record_id = ?`, r.ID); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`DELETE FROM embed_giveup WHERE record_id = ?`, r.ID); err != nil {
		return err
	}

	_, err = tx.Exec(`
INSERT INTO embed_queue (record_id, text_hash, enqueued_at, attempts, last_error)
VALUES (?, ?, ?, 0, NULL)
ON CONFLICT(record_id) DO UPDATE SET
    text_hash = excluded.text_hash,
    enqueued_at = excluded.enqueued_at,
    attempts = 0,
    last_error = NULL
`, r.ID, r.ContentHash, now.Format(time.RFC3339))
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) fillRecordIdentity(stored, next *record.Record) error {
	checkout := stored.Checkout
	slug := stored.Slug
	supersedes := stored.Supersedes
	supersededBy := stored.SupersededBy
	prov := stored.ProvenanceCommit
	changed := false
	if next.Checkout != "" && next.Checkout != stored.Checkout {
		checkout = next.Checkout
		changed = true
	}
	if next.Slug != "" && next.Slug != stored.Slug {
		slug = next.Slug
		changed = true
	}
	if len(next.Supersedes) > 0 && !slices.Equal(next.Supersedes, stored.Supersedes) {
		supersedes = next.Supersedes
		changed = true
	}
	if next.SupersededBy != "" && next.SupersededBy != stored.SupersededBy {
		supersededBy = next.SupersededBy
		changed = true
	}
	if next.ProvenanceCommit != "" && next.ProvenanceCommit != stored.ProvenanceCommit {
		prov = next.ProvenanceCommit
		changed = true
	}
	if !changed {
		return s.requeueIfGiveup(stored.ID, next.ContentHash)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.Exec(`
UPDATE records
SET checkout = ?, slug = ?, supersedes = ?, superseded_by = ?, provenance_commit = ?, updated_at = ?
WHERE id = ?`,
		checkout, slug, encodeJSONList(supersedes), nullString(supersededBy), nullString(prov),
		time.Now().UTC().Format(time.RFC3339), stored.ID); err != nil {
		return err
	}
	if err = requeueGiveupTx(tx, stored.ID, next.ContentHash); err != nil {
		return err
	}
	return tx.Commit()
}

func requeueGiveupTx(tx *sql.Tx, id, contentHash string) error {
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM embed_giveup WHERE record_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	if _, err := tx.Exec(`DELETE FROM embed_giveup WHERE record_id = ?`, id); err != nil {
		return err
	}
	_, err := tx.Exec(`
INSERT INTO embed_queue (record_id, text_hash, enqueued_at, attempts, last_error)
VALUES (?, ?, ?, 0, NULL)
ON CONFLICT(record_id) DO UPDATE SET
    text_hash = excluded.text_hash,
    enqueued_at = excluded.enqueued_at,
    attempts = 0,
    last_error = NULL
`, id, contentHash, time.Now().UTC().Format(time.RFC3339))
	return err
}

func nullString(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

func (s *Store) oneRecord(query string, args ...any) (*record.Record, bool, error) {
	r, err := scanRecord(s.db.QueryRow(query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return r, true, nil
}

func (s *Store) GetRecordByID(id string) (*record.Record, bool, error) {
	return s.oneRecord(`SELECT `+recordCols+` FROM records WHERE id = ?`, id)
}

func (s *Store) GetRecordsByIDs(ids []string) (map[string]*record.Record, error) {
	out := make(map[string]*record.Record, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	const chunk = 400
	for i := 0; i < len(ids); i += chunk {
		part := ids[i:min(i+chunk, len(ids))]
		rows, err := s.db.Query(`SELECT `+recordCols+` FROM records WHERE id IN (`+placeholders(len(part))+`)`, anyArgs(part)...)
		if err != nil {
			return nil, err
		}
		recs, err := collectRecords(rows)
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
		for _, r := range recs {
			out[r.ID] = r
		}
	}
	return out, nil
}

func anyArgs(ids []string) []any {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return args
}

func (s *Store) GetRecordBySlug(slug string) (*record.Record, bool, error) {
	recs, err := s.recordsBySlug(slug)
	if err != nil {
		return nil, false, err
	}
	return oneSlug(slug, recs)
}

// RecordBySlug returns the one row with slug whose checkout is empty or listed.
// Empty checkout is a global or dev row. Another checkout's row is left out.
// More than one visible row is an error. Comparison uses SameCheckout, so the
// filter stays in Go rather than SQL equality.
func (s *Store) RecordBySlug(slug string, checkouts []string) (*record.Record, bool, error) {
	if checkouts == nil {
		checkouts = []string{}
	}
	recs, err := s.recordsBySlug(slug)
	if err != nil {
		return nil, false, err
	}
	var matched []*record.Record
	for _, rec := range recs {
		if rec.Checkout == "" || checkoutListed(rec.Checkout, checkouts) {
			matched = append(matched, rec)
		}
	}
	return oneSlug(slug, matched)
}

func checkoutListed(stored string, checkouts []string) bool {
	for _, checkout := range checkouts {
		if stored == checkout || config.SameCheckout(stored, checkout) {
			return true
		}
	}
	return false
}

func oneSlug(slug string, recs []*record.Record) (*record.Record, bool, error) {
	switch len(recs) {
	case 0:
		return nil, false, nil
	case 1:
		return recs[0], true, nil
	default:
		return nil, false, fmt.Errorf("slug %q matches %d records", slug, len(recs))
	}
}

func (s *Store) recordsBySlug(slug string) ([]*record.Record, error) {
	rows, err := s.db.Query(`SELECT `+recordCols+` FROM records WHERE slug = ?`, slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectRecords(rows)
}

func (s *Store) GetRecordByPath(checkout, path string) (*record.Record, bool, error) {
	if checkout == "" {
		return s.oneRecord(`SELECT `+recordCols+` FROM records WHERE checkout = '' AND source_path = ?`, path)
	}
	// An exact checkout hit is not enough: a second row stored under another
	// spelling of this directory is the same path and must be an error.
	rows, err := s.db.Query(`SELECT `+recordCols+` FROM records WHERE source_path = ? AND checkout != ''`, path)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	recs, err := collectRecords(rows)
	if err != nil {
		return nil, false, err
	}
	var matched []*record.Record
	for _, rec := range recs {
		if checkoutListed(rec.Checkout, []string{checkout}) {
			matched = append(matched, rec)
		}
	}
	switch len(matched) {
	case 0:
		return nil, false, nil
	case 1:
		return matched[0], true, nil
	default:
		return nil, false, fmt.Errorf("source path %q matches %d records", path, len(matched))
	}
}

func collectRecords(rows *sql.Rows) ([]*record.Record, error) {
	var out []*record.Record
	for rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) AllRecords() ([]*record.Record, error) {
	rows, err := s.db.Query(`SELECT ` + recordCols + ` FROM records ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectRecords(rows)
}

func (s *Store) RecordsByType(t record.Type) ([]*record.Record, error) {
	rows, err := s.db.Query(`SELECT `+recordCols+` FROM records WHERE type = ?`, string(t))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectRecords(rows)
}

func (s *Store) DeleteRecordByPath(checkout, path string) error {
	rec, ok, err := s.GetRecordByPath(checkout, path)
	if err != nil || !ok {
		return err
	}
	links, err := s.tableExists("record_links")
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{
		`DELETE FROM records_fts WHERE record_id = ?`,
		`DELETE FROM embed_queue WHERE record_id = ?`,
		`DELETE FROM record_vectors WHERE record_id = ?`,
		`DELETE FROM embed_giveup WHERE record_id = ?`,
	} {
		if _, err := tx.Exec(q, rec.ID); err != nil {
			return err
		}
	}
	if links {
		if _, err := tx.Exec(`
DELETE FROM record_links
WHERE from_id = ? OR to_id = ?`, rec.ID, rec.ID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM records WHERE id = ?`, rec.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RecordCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM records`).Scan(&n)
	return n, err
}

// RecordCountsByCheckout is one count per stored checkout spelling, including "".
func (s *Store) RecordCountsByCheckout() (map[string]int, error) {
	return s.countsByCheckout(`SELECT checkout, COUNT(*) FROM records GROUP BY checkout`)
}

// FileCountsByCheckout is one count per stored checkout spelling, including "".
func (s *Store) FileCountsByCheckout() (map[string]int, error) {
	return s.countsByCheckout(`SELECT checkout, COUNT(*) FROM files GROUP BY checkout`)
}

func (s *Store) countsByCheckout(query string) (map[string]int, error) {
	rows, err := s.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var checkout string
		var n int
		if err := rows.Scan(&checkout, &n); err != nil {
			return nil, err
		}
		out[checkout] = n
	}
	return out, rows.Err()
}

func (s *Store) SetRecordVector(recordID, model string, embedding []float32) error {
	blob := encodeEmbedding(embedding)
	_, err := s.db.Exec(`
INSERT INTO record_vectors (record_id, model, dim, embedding) VALUES (?, ?, ?, ?)
ON CONFLICT(record_id) DO UPDATE SET model=excluded.model, dim=excluded.dim, embedding=excluded.embedding
`, recordID, model, len(embedding), blob)
	if err != nil {
		return err
	}
	if _, err = s.db.Exec(`DELETE FROM embed_queue WHERE record_id = ?`, recordID); err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM embed_giveup WHERE record_id = ?`, recordID)
	return err
}

// CommitRecordVector stores the embedding and drops the queue row only when
// text_hash is still the hash of the text that was embedded. A different hash
// leaves the row and does not write the vector.
func (s *Store) CommitRecordVector(recordID, model, textHash string, embedding []float32) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`DELETE FROM embed_queue WHERE record_id = ? AND text_hash = ?`, recordID, textHash)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 0 {
		return false, nil
	}
	blob := encodeEmbedding(embedding)
	if _, err = tx.Exec(`
INSERT INTO record_vectors (record_id, model, dim, embedding) VALUES (?, ?, ?, ?)
ON CONFLICT(record_id) DO UPDATE SET model=excluded.model, dim=excluded.dim, embedding=excluded.embedding
`, recordID, model, len(embedding), blob); err != nil {
		return false, err
	}
	if _, err = tx.Exec(`DELETE FROM embed_giveup WHERE record_id = ?`, recordID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) GetRecordVector(recordID string) ([]float32, string, bool, error) {
	var blob []byte
	var model string
	var dim int
	err := s.db.QueryRow(`SELECT model, dim, embedding FROM record_vectors WHERE record_id = ?`, recordID).
		Scan(&model, &dim, &blob)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", false, nil
	}
	if err != nil {
		return nil, "", false, err
	}
	emb, err := decodeEmbedding(blob)
	return emb, model, true, err
}

// StoredVector is one row from record_vectors.
type StoredVector struct {
	ID     string
	Model  string
	Values []float32
}

// StoredVectors returns every stored embedding. The caller drops a model that
// does not match the configured embedder.
func (s *Store) StoredVectors() ([]StoredVector, error) {
	rows, err := s.db.Query(`SELECT record_id, model, embedding FROM record_vectors`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredVector
	for rows.Next() {
		var v StoredVector
		var blob []byte
		if err := rows.Scan(&v.ID, &v.Model, &blob); err != nil {
			return nil, err
		}
		emb, err := decodeEmbedding(blob)
		if err != nil {
			return nil, err
		}
		v.Values = emb
		out = append(out, v)
	}
	return out, rows.Err()
}

// EmbedGap is one record status should list for a missing vector or a giveup.
type EmbedGap struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Archive string `json:"archive,omitempty"`
}

// AppendEmbedGaps appends one store's missing vectors and giveups. A nil store
// leaves the slices unchanged. root is set on each new row and omitted when empty.
func AppendEmbedGaps(st *Store, root string, missing, giveups []EmbedGap) ([]EmbedGap, []EmbedGap, error) {
	if st == nil {
		return missing, giveups, nil
	}
	miss, err := st.MissingVectors()
	if err != nil {
		return nil, nil, err
	}
	gave, err := st.EmbedGiveups()
	if err != nil {
		return nil, nil, err
	}
	for _, g := range miss {
		if gapSeen(missing, g.ID) {
			continue
		}
		g.Archive = root
		missing = append(missing, g)
	}
	for _, g := range gave {
		if gapSeen(giveups, g.ID) {
			continue
		}
		g.Archive = root
		giveups = append(giveups, g)
	}
	return missing, giveups, nil
}

func gapSeen(list []EmbedGap, id string) bool {
	for _, g := range list {
		if g.ID == id {
			return true
		}
	}
	return false
}

// SeedEmbedQueue inserts one queue row. Foreign keys are off for the insert so
// a test can park an id whose record lives in another store.
func (s *Store) SeedEmbedQueue(id, textHash string, attempts int) error {
	if _, err := s.db.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer func() { _, _ = s.db.Exec(`PRAGMA foreign_keys = ON`) }()
	_, err := s.db.Exec(`
INSERT INTO embed_queue (record_id, text_hash, enqueued_at, attempts, last_error)
VALUES (?, ?, ?, ?, NULL)
ON CONFLICT(record_id) DO UPDATE SET attempts = excluded.attempts
`, id, textHash, time.Now().UTC().Format(time.RFC3339), attempts)
	return err
}

// requeueIfGiveup puts a record the worker already gave up on back in the
// queue when the same content is written again. An unchanged row with no
// giveup stays a no-op.
func (s *Store) requeueIfGiveup(id, contentHash string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = requeueGiveupTx(tx, id, contentHash); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RecordGiveup(id string, attempts int, lastError string) error {
	_, err := s.db.Exec(`
INSERT INTO embed_giveup (record_id, attempts, last_error, failed_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(record_id) DO UPDATE SET
    attempts = excluded.attempts,
    last_error = excluded.last_error,
    failed_at = excluded.failed_at
`, id, attempts, lastError, time.Now().UTC().Format(time.RFC3339))
	return err
}

// RequeueVectorMismatches queues vectors whose model or dimension disagrees
// with the probe. It does not call UpsertRecord.
func (s *Store) RequeueVectorMismatches(model string, dim int) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
INSERT INTO embed_queue (record_id, text_hash, enqueued_at, attempts, last_error)
SELECT v.record_id, r.content_hash, ?, 0, NULL
FROM record_vectors v
JOIN records r ON r.id = v.record_id
WHERE v.model != ? OR v.dim != ?
ON CONFLICT(record_id) DO UPDATE SET
    text_hash = excluded.text_hash,
    enqueued_at = excluded.enqueued_at,
    attempts = 0,
    last_error = NULL
`, now, model, dim)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
DELETE FROM embed_giveup WHERE record_id IN (
    SELECT v.record_id FROM record_vectors v WHERE v.model != ? OR v.dim != ?
)`, model, dim)
	return err
}

// MissingVectors lists current records that have no vector.
func (s *Store) MissingVectors() ([]EmbedGap, error) {
	rows, err := s.db.Query(`
SELECT r.id, r.title FROM records r
LEFT JOIN record_vectors v ON v.record_id = r.id
WHERE v.record_id IS NULL AND r.status NOT IN (?, ?)
ORDER BY r.id
`, string(record.StatusSuperseded), string(record.StatusDeprecated))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanGaps(rows)
}

// EmbedGiveups lists records the worker dropped after repeated embed failures.
// A database without the table returns an empty list.
func (s *Store) tableExists(name string) (bool, error) {
	var got string
	err := s.db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&got)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) EmbedGiveups() ([]EmbedGap, error) {
	ok, err := s.tableExists("embed_giveup")
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	rows, err := s.db.Query(`
SELECT g.record_id, COALESCE(r.title, '')
FROM embed_giveup g
LEFT JOIN records r ON r.id = g.record_id
ORDER BY g.record_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanGaps(rows)
}

func scanGaps(rows *sql.Rows) ([]EmbedGap, error) {
	var out []EmbedGap
	for rows.Next() {
		var g EmbedGap
		if err := rows.Scan(&g.ID, &g.Title); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// RecordFilter optionally constrains search and embedding listing.
// ExcludeRetired omits superseded and deprecated rows. Status, when set, matches that status only.
type RecordFilter struct {
	Type           record.Type
	Scope          record.Scope
	Status         record.Status
	ExcludeRetired bool
	Checkouts      []string
}

func (f RecordFilter) constrains() bool {
	return f.Type != "" || f.Scope != "" || f.Status != "" || f.ExcludeRetired || len(f.Checkouts) > 0
}

func embeddingSelect(filter RecordFilter, model string, dim int) (string, []any) {
	q := `SELECT rv.record_id, rv.embedding FROM record_vectors rv`
	var args []any
	if filter.constrains() {
		q += ` JOIN records r ON r.id = rv.record_id`
	}
	q += ` WHERE 1=1`
	if model != "" {
		q += ` AND rv.model = ? AND rv.dim = ?`
		args = append(args, model, dim)
	}
	if filter.constrains() {
		q, args = appendRecordFilter(q, args, filter)
	}
	return q, args
}

// withCheckoutAliases adds stored checkout spellings that are the same
// directory as filter.Checkouts. A repo follow searches one checkout, and
// that checkout may have been indexed through a symlink.
func (s *Store) withCheckoutAliases(filter RecordFilter) (RecordFilter, error) {
	if s == nil || len(filter.Checkouts) == 0 {
		return filter, nil
	}
	seen := map[string]struct{}{}
	keys := make([]string, 0, len(filter.Checkouts))
	add := func(k string) {
		if k == "" {
			return
		}
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	for _, checkout := range filter.Checkouts {
		for _, alias := range config.CheckoutAliases(checkout) {
			add(alias)
		}
	}
	rows, err := s.db.Query(`SELECT DISTINCT checkout FROM records WHERE checkout != ''`)
	if err != nil {
		return filter, err
	}
	defer rows.Close()
	for rows.Next() {
		var stored string
		if err := rows.Scan(&stored); err != nil {
			return filter, err
		}
		for _, checkout := range filter.Checkouts {
			if config.SameCheckout(stored, checkout) {
				add(stored)
				break
			}
		}
	}
	if err := rows.Err(); err != nil {
		return filter, err
	}
	if len(keys) == 0 {
		return filter, nil
	}
	filter.Checkouts = keys
	return filter, nil
}

func appendRecordFilter(q string, args []any, filter RecordFilter) (string, []any) {
	if filter.Type != "" {
		q += ` AND r.type = ?`
		args = append(args, string(filter.Type))
	}
	if filter.Scope != "" {
		q += ` AND r.scope = ?`
		args = append(args, string(filter.Scope))
	}
	if len(filter.Checkouts) > 0 {
		q += ` AND r.checkout IN (` + placeholders(len(filter.Checkouts)) + `)`
		for _, checkout := range filter.Checkouts {
			args = append(args, checkout)
		}
	}
	if filter.Status != "" {
		q += ` AND r.status = ?`
		args = append(args, string(filter.Status))
	} else if filter.ExcludeRetired {
		q += ` AND r.status NOT IN (?, ?)`
		args = append(args, string(record.StatusSuperseded), string(record.StatusDeprecated))
	}
	return q, args
}

// RankEmbeddings scores stored vectors against query without materializing
// decoded embeddings, then returns the top limit ids (highest cosine first).
func (s *Store) RankEmbeddings(query []float32, model string, filter RecordFilter, limit int) ([]FTSResult, error) {
	if len(query) == 0 || limit <= 0 {
		return nil, nil
	}
	filter, err := s.withCheckoutAliases(filter)
	if err != nil {
		return nil, err
	}
	q, args := embeddingSelect(filter, model, len(query))
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	normQ := vectorNorm(query)
	type scored struct {
		id    string
		score float64
	}
	var ranked []scored
	for rows.Next() {
		var id string
		var blob []byte
		if err := rows.Scan(&id, &blob); err != nil {
			return nil, err
		}
		ranked = append(ranked, scored{id: id, score: cosineSimilarityEncoded(query, normQ, blob)})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(ranked, func(a, b scored) int { return cmp.Compare(b.score, a.score) })
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	out := make([]FTSResult, len(ranked))
	for i, s := range ranked {
		out[i] = FTSResult{RecordID: s.id, Score: s.score}
	}
	return out, nil
}

type QueueItem struct {
	RecordID   string
	TextHash   string
	EnqueuedAt time.Time
	Attempts   int
	LastError  string
}

func (s *Store) errClosed() error {
	if s == nil || s.db == nil {
		return errors.New("store is closed")
	}
	return nil
}

func (s *Store) QueueDepth() (int, error) {
	if err := s.errClosed(); err != nil {
		return 0, err
	}
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM embed_queue`).Scan(&n)
	return n, err
}

// DequeueEmbed peeks queued items oldest-first. limit <= 0 returns the whole queue.
func (s *Store) DequeueEmbed(limit int) ([]QueueItem, error) {
	if err := s.errClosed(); err != nil {
		return nil, err
	}
	q := `SELECT record_id, text_hash, enqueued_at, attempts, COALESCE(last_error,'')
FROM embed_queue ORDER BY enqueued_at`
	var rows *sql.Rows
	var err error
	if limit > 0 {
		rows, err = s.db.Query(q+` LIMIT ?`, limit)
	} else {
		rows, err = s.db.Query(q)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QueueItem
	for rows.Next() {
		var item QueueItem
		var at string
		if err := rows.Scan(&item.RecordID, &item.TextHash, &at, &item.Attempts, &item.LastError); err != nil {
			return nil, err
		}
		item.EnqueuedAt, err = time.Parse(time.RFC3339, at)
		if err != nil {
			return nil, fmt.Errorf("embed queue %s enqueued_at: %w", item.RecordID, err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// EmbedQueueItem reads one queue row. ok is false when the record is not queued.
func (s *Store) EmbedQueueItem(recordID string) (QueueItem, bool, error) {
	var item QueueItem
	var at string
	err := s.db.QueryRow(`
SELECT record_id, text_hash, enqueued_at, attempts, COALESCE(last_error,'')
FROM embed_queue WHERE record_id = ?`, recordID).Scan(&item.RecordID, &item.TextHash, &at, &item.Attempts, &item.LastError)
	if errors.Is(err, sql.ErrNoRows) {
		return QueueItem{}, false, nil
	}
	if err != nil {
		return QueueItem{}, false, err
	}
	item.EnqueuedAt, err = time.Parse(time.RFC3339, at)
	if err != nil {
		return QueueItem{}, false, fmt.Errorf("embed queue %s enqueued_at: %w", recordID, err)
	}
	return item, true, nil
}

func (s *Store) DropQueueItem(recordID string) error {
	_, err := s.db.Exec(`DELETE FROM embed_queue WHERE record_id = ?`, recordID)
	return err
}

// DropQueueItemHash removes the queue row only when it still holds textHash.
func (s *Store) DropQueueItemHash(recordID, textHash string) error {
	_, err := s.db.Exec(`DELETE FROM embed_queue WHERE record_id = ? AND text_hash = ?`, recordID, textHash)
	return err
}

func (s *Store) FailQueueItem(recordID, errMsg string) error {
	_, err := s.db.Exec(`
UPDATE embed_queue SET attempts = attempts + 1, last_error = ? WHERE record_id = ?
`, errMsg, recordID)
	return err
}

type FTSResult struct {
	RecordID string
	Score    float64
	AnyTerm  bool // below minShouldMatch; matched only by the any-term retry
	// Snippet is the body passage around the FTS match, including stemmed terms.
	Snippet string
}

// SearchFTS matches every term first. When that finds nothing and the query has
// more than one term, records containing minShouldMatch of the non-stopword
// terms are hits, in bm25 order. Records that match fewer terms follow, marked
// AnyTerm.
func (s *Store) SearchFTS(query string, limit int, filter RecordFilter) ([]FTSResult, error) {
	filter, err := s.withCheckoutAliases(filter)
	if err != nil {
		return nil, err
	}
	terms := fts5Terms(query)
	if len(terms) == 0 {
		return nil, nil
	}
	out, err := s.matchFTS(strings.Join(terms, " "), limit, filter)
	if err != nil || len(out) > 0 || len(terms) == 1 {
		return out, err
	}
	content := contentTerms(terms)
	if len(content) == 0 {
		return nil, nil
	}
	candidates, err := s.matchFTS(strings.Join(content, " OR "), 0, filter)
	if err != nil || len(candidates) == 0 {
		return nil, err
	}
	need := minShouldMatch(len(content))
	matched, err := s.termCoverage(content, filter)
	if err != nil {
		return nil, err
	}
	var strong, weak []FTSResult
	for _, c := range candidates {
		if matched[c.RecordID] >= need {
			strong = append(strong, c)
			continue
		}
		c.AnyTerm = true
		weak = append(weak, c)
	}
	return append(strong[:min(limit, len(strong))], weak[:min(limit, len(weak))]...), nil
}

func (s *Store) termCoverage(terms []string, filter RecordFilter) (map[string]int, error) {
	var b strings.Builder
	args := make([]any, 0, len(terms)+4)
	b.WriteString(`SELECT f.record_id, COUNT(*) FROM (`)
	for i, t := range terms {
		if i > 0 {
			b.WriteString(` UNION ALL `)
		}
		b.WriteString(`SELECT record_id FROM records_fts WHERE records_fts MATCH ?`)
		args = append(args, t)
	}
	b.WriteString(`) f JOIN records r ON r.id = f.record_id WHERE 1=1`)
	q, args := appendRecordFilter(b.String(), args, filter)
	q += ` GROUP BY f.record_id`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// ftsSnippetTokens is the body window snippet() returns around a match.
// About the same length as retrieve.Snippet's 240-rune window.
const ftsSnippetTokens = 40

func (s *Store) matchFTS(query string, limit int, filter RecordFilter) ([]FTSResult, error) {
	q := `
SELECT f.record_id, bm25(records_fts) as score,
       snippet(records_fts, 2, '', '', '...', ` + strconv.Itoa(ftsSnippetTokens) + `)
FROM records_fts f
JOIN records r ON r.id = f.record_id
WHERE records_fts MATCH ?`
	q, args := appendRecordFilter(q, []any{query}, filter)
	q += ` ORDER BY score`
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		if strings.Contains(err.Error(), "fts5: syntax error") {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var out []FTSResult
	for rows.Next() {
		var r FTSResult
		if err := rows.Scan(&r.RecordID, &r.Score, &r.Snippet); err != nil {
			return nil, err
		}
		r.Snippet = strings.Join(strings.Fields(r.Snippet), " ")
		out = append(out, r)
	}
	return out, rows.Err()
}

type FileRecord struct {
	Checkout    string
	Path        string
	ContentHash string
	PackageName string
	IndexedAt   time.Time
}

type Symbol struct {
	ID       int64  `json:"-"`
	FilePath string `json:"file_path"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Line     int    `json:"line"`
	DocLine  string `json:"doc_line,omitempty"`
	// Doc is the comment block when it continues past DocLine. The doc_line
	// column stores that block; readers split out the summary line.
	Doc      string `json:"doc,omitempty"`
	Exported bool   `json:"exported"`
}

type SymbolEdge struct {
	FromFile string `json:"from_file"`
	ToPath   string `json:"to_path"`
	EdgeType string `json:"edge_type"`
}

func (s *Store) GetFile(checkout, path string) (*FileRecord, bool, error) {
	var rec FileRecord
	var indexedAt string
	err := s.db.QueryRow(`SELECT checkout, path, content_hash, COALESCE(package_name,''), indexed_at FROM files WHERE checkout = ? AND path = ?`, checkout, path).
		Scan(&rec.Checkout, &rec.Path, &rec.ContentHash, &rec.PackageName, &indexedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	rec.IndexedAt, err = time.Parse(time.RFC3339, indexedAt)
	return &rec, true, err
}

func (s *Store) ReplaceFileMap(rec FileRecord, symbols []Symbol, edges []SymbolEdge) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(`DELETE FROM symbols WHERE checkout = ? AND file_path = ?`, rec.Checkout, rec.Path)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`DELETE FROM symbol_edges WHERE checkout = ? AND from_file = ?`, rec.Checkout, rec.Path)
	if err != nil {
		return err
	}
	if len(symbols) > 0 {
		stmt, err := tx.Prepare(`INSERT INTO symbols (checkout, file_path, name, kind, line, doc_line, exported) VALUES (?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		for _, sym := range symbols {
			exported := 0
			if sym.Exported {
				exported = 1
			}
			text := sym.Doc
			if strings.TrimSpace(text) == "" {
				text = sym.DocLine
			}
			if _, err = stmt.Exec(rec.Checkout, rec.Path, sym.Name, sym.Kind, sym.Line, text, exported); err != nil {
				_ = stmt.Close()
				return err
			}
		}
		if err := stmt.Close(); err != nil {
			return err
		}
	}
	if len(edges) > 0 {
		stmt, err := tx.Prepare(`INSERT INTO symbol_edges (checkout, from_file, to_path, edge_type) VALUES (?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		for _, e := range edges {
			if _, err = stmt.Exec(rec.Checkout, rec.Path, e.ToPath, e.EdgeType); err != nil {
				_ = stmt.Close()
				return err
			}
		}
		if err := stmt.Close(); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`
INSERT INTO files (checkout, path, content_hash, package_name, indexed_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT(checkout, path) DO UPDATE SET content_hash=excluded.content_hash, package_name=excluded.package_name, indexed_at=excluded.indexed_at
`, rec.Checkout, rec.Path, rec.ContentHash, rec.PackageName, rec.IndexedAt.UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeleteFile(checkout, path string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{
		`DELETE FROM symbols WHERE checkout = ? AND file_path = ?`,
		`DELETE FROM symbol_edges WHERE checkout = ? AND from_file = ?`,
		`DELETE FROM files WHERE checkout = ? AND path = ?`,
		`DELETE FROM file_embed_queue WHERE checkout = ? AND path = ?`,
		`DELETE FROM file_vectors WHERE checkout = ? AND path = ?`,
		`DELETE FROM file_embed_giveup WHERE checkout = ? AND path = ?`,
	} {
		if _, err := tx.Exec(q, checkout, path); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// StoredCheckoutKeys lists checkout spellings that have files or commits.
func (s *Store) StoredCheckoutKeys() ([]string, error) {
	rows, err := s.db.Query(`SELECT checkout FROM files UNION SELECT checkout FROM commits`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var checkout string
		if err := rows.Scan(&checkout); err != nil {
			return nil, err
		}
		out = append(out, checkout)
	}
	return out, rows.Err()
}

// CodeMapCheckout is the spelling that holds this directory's code map.
// The canonical path wins when it has files. Otherwise a stored alias that
// has files is used, so a map written before that spelling was collapsed
// still answers map and the reindex prompt.
func (s *Store) CodeMapCheckout(checkout string) (string, error) {
	if checkout == "" {
		return "", nil
	}
	canon, err := config.Canonical(checkout)
	if err != nil {
		return "", err
	}
	keys, err := s.StoredCheckoutKeys()
	if err != nil {
		return "", err
	}
	alias := ""
	for _, key := range keys {
		if !config.SameCheckout(key, canon) {
			continue
		}
		n, err := s.CheckoutFileCount(key)
		if err != nil {
			return "", err
		}
		if n == 0 {
			continue
		}
		if key == canon {
			return canon, nil
		}
		if alias == "" {
			alias = key
		}
	}
	if alias != "" {
		return alias, nil
	}
	return canon, nil
}

func (s *Store) AllFilePaths(checkout string) ([]string, error) {
	rows, err := s.db.Query(`SELECT path FROM files WHERE checkout = ?`, checkout)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, rows.Err()
}

func (s *Store) FileCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM files`).Scan(&n)
	return n, err
}

func (s *Store) CheckoutFileCount(checkout string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM files WHERE checkout = ?`, checkout).Scan(&n)
	return n, err
}

func (s *Store) SearchSymbols(checkout, query string, limit int) ([]Symbol, error) {
	terms := searchTerms(query)
	if len(terms) == 0 || limit <= 0 {
		return nil, nil
	}
	hits, err := s.querySymbols(checkout, terms, len(terms), limit)
	if err != nil || len(hits) > 0 || !partialTermsOK(query, terms) {
		return hits, err
	}
	// One extra word would otherwise hide the symbol. Same bar as keyword search.
	return s.querySymbols(checkout, terms, minShouldMatch(len(terms)), limit)
}

func (s *Store) querySymbols(checkout string, terms []string, need, limit int) ([]Symbol, error) {
	const match = `(s.name LIKE ? ESCAPE '\' OR COALESCE(s.doc_line,'') LIKE ? ESCAPE '\' OR s.file_path LIKE ? ESCAPE '\' OR COALESCE(f.package_name,'') LIKE ? ESCAPE '\')`
	nameScore, nameArgs := likeSum(terms, `(s.name LIKE ? ESCAPE '\')`)
	docScore, docArgs := likeSum(terms, `(COALESCE(s.doc_line,'') LIKE ? ESCAPE '\')`)
	where, whereArgs := symbolWhere(terms, match, need)
	q := `
SELECT s.id, s.file_path, s.name, s.kind, s.line, COALESCE(s.doc_line,''), s.exported
FROM symbols s
LEFT JOIN files f ON f.checkout = s.checkout AND f.path = s.file_path
WHERE s.checkout = ? AND ` + where + `
ORDER BY (` + nameScore + `) DESC, s.exported DESC, (` + docScore + `) DESC, s.file_path, s.line
LIMIT ?`
	args := append([]any{checkout}, whereArgs...)
	args = append(args, nameArgs...)
	args = append(args, docArgs...)
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	return collectSymbols(rows)
}

// likeAll repeats clause once per term, joined with AND. repeat is how many
// ? placeholders the clause contains; each is bound to that term's pattern.
func likeAll(terms []string, clause string, repeat int) (string, []any) {
	return likeJoined(terms, clause, repeat, " AND ")
}

func likeJoined(terms []string, clause string, repeat int, sep string) (string, []any) {
	parts := make([]string, len(terms))
	args := make([]any, 0, len(terms)*repeat)
	for i, term := range terms {
		parts[i] = clause
		pat := likeContains(term)
		for range repeat {
			args = append(args, pat)
		}
	}
	return strings.Join(parts, sep), args
}

// likeSum repeats expr once per term, joined with +. Each ? is bound to that
// term, in term order, so callers can append several sums without crossing them.
func likeSum(terms []string, expr string) (string, []any) {
	return likeJoined(terms, expr, 1, " + ")
}

// symbolWhere is an AND of every term, or a sum of term hits when need is lower.
// The sum uses CASE so a name hit does not also scan the doc, path, and package.
func symbolWhere(terms []string, match string, need int) (string, []any) {
	if need >= len(terms) {
		return likeAll(terms, match, 4)
	}
	summed, args := likeJoined(terms, `CASE WHEN `+match+` THEN 1 ELSE 0 END`, 4, " + ")
	return "(" + summed + ") >= ?", append(args, need)
}

// likeContains builds a substring LIKE pattern in which %, _, and \ from the
// user's query are literals rather than wildcards.
func likeContains(query string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(strings.TrimSpace(query)) + "%"
}

func (s *Store) SymbolsForFile(checkout, path string) ([]Symbol, error) {
	rows, err := s.db.Query(`
SELECT id, file_path, name, kind, line, COALESCE(doc_line,''), exported FROM symbols WHERE checkout = ? AND file_path = ?
`, checkout, path)
	if err != nil {
		return nil, err
	}
	return collectSymbols(rows)
}

func (s *Store) AllSymbols(checkout string) ([]Symbol, error) {
	rows, err := s.db.Query(`
SELECT id, file_path, name, kind, line, COALESCE(doc_line,''), exported FROM symbols
WHERE checkout = ? ORDER BY file_path, line
`, checkout)
	if err != nil {
		return nil, err
	}
	return collectSymbols(rows)
}

// SplitDoc returns the summary line and, when the comment continues, the whole
// block. A one-line comment returns an empty block.
func SplitDoc(full string) (summary, block string) {
	full = strings.TrimSpace(full)
	summary = full
	if i := strings.IndexByte(full, '\n'); i >= 0 {
		summary = strings.TrimSpace(full[:i])
		block = full
	}
	return summary, block
}

func collectSymbols(rows *sql.Rows) ([]Symbol, error) {
	defer rows.Close()
	var out []Symbol
	for rows.Next() {
		var sym Symbol
		var exported int
		if err := rows.Scan(&sym.ID, &sym.FilePath, &sym.Name, &sym.Kind, &sym.Line, &sym.DocLine, &exported); err != nil {
			return nil, err
		}
		sym.Exported = exported == 1
		sym.DocLine, sym.Doc = SplitDoc(sym.DocLine)
		out = append(out, sym)
	}
	return out, rows.Err()
}

// ImportsFrom returns the import edges declared by each of the given files.
func (s *Store) ImportsFrom(checkout string, files []string, limit int) ([]SymbolEdge, error) {
	if len(files) == 0 || limit <= 0 {
		return nil, nil
	}
	args := append([]any{checkout}, anyArgs(files)...)
	args = append(args, limit)
	rows, err := s.db.Query(`
SELECT DISTINCT from_file, to_path, edge_type FROM symbol_edges
WHERE checkout = ? AND from_file IN (`+placeholders(len(files))+`)
ORDER BY from_file, to_path
LIMIT ?
`, args...)
	if err != nil {
		return nil, err
	}
	return collectEdges(rows)
}

// importersOfFiles returns edges that import one of files or its package
// directory. A symbol-name query does not appear in import paths, so the
// path search alone would report nobody.
func (s *Store) importersOfFiles(checkout string, files []string, limit int) ([]SymbolEdge, error) {
	keys := importMatchKeys(files)
	if len(keys) == 0 || limit <= 0 {
		return nil, nil
	}
	parts := make([]string, len(keys))
	args := make([]any, 0, len(keys)*2+1)
	for i, key := range keys {
		parts[i] = `(to_path = ? OR to_path LIKE ? ESCAPE '\')`
		args = append(args, key, strings.TrimSuffix(likeContains("/"+key), "%"))
	}
	args = append([]any{checkout}, args...)
	args = append(args, limit)
	rows, err := s.db.Query(`
SELECT DISTINCT from_file, to_path, edge_type FROM symbol_edges
WHERE checkout = ? AND (`+strings.Join(parts, " OR ")+`)
ORDER BY from_file, to_path
LIMIT ?
`, args...)
	if err != nil {
		return nil, err
	}
	return collectEdges(rows)
}

// importMatchKeys lists package directories, file paths, and extensionless
// paths so both Go package imports and file imports can match.
func importMatchKeys(files []string) []string {
	seen := map[string]struct{}{}
	var keys []string
	add := func(k string) {
		k = filepath.ToSlash(k)
		if k == "" || k == "." {
			return
		}
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	for _, file := range files {
		file = filepath.ToSlash(file)
		add(path.Dir(file))
		add(file)
		if ext := path.Ext(file); ext != "" {
			add(strings.TrimSuffix(file, ext))
		}
	}
	return keys
}

func mergeEdges(limit int, groups ...[]SymbolEdge) []SymbolEdge {
	if limit <= 0 {
		return nil
	}
	seen := map[string]struct{}{}
	var out []SymbolEdge
	for _, group := range groups {
		for _, e := range group {
			k := e.FromFile + "\x00" + e.ToPath + "\x00" + e.EdgeType
			if _, ok := seen[k]; ok {
				continue
			}
			seen[k] = struct{}{}
			out = append(out, e)
			if len(out) >= limit {
				return out
			}
		}
	}
	return out
}

// ImportersOf returns the import edges whose target mentions query, answering
// "which files import this package or module".
func (s *Store) ImportersOf(checkout, query string, limit int) ([]SymbolEdge, error) {
	terms := searchTerms(query)
	if len(terms) == 0 || limit <= 0 {
		return nil, nil
	}
	where, args := likeAll(terms, `to_path LIKE ? ESCAPE '\'`, 1)
	args = append([]any{checkout}, args...)
	args = append(args, limit)
	rows, err := s.db.Query(`
SELECT DISTINCT from_file, to_path, edge_type FROM symbol_edges
WHERE checkout = ? AND `+where+`
ORDER BY from_file, to_path
LIMIT ?
`, args...)
	if err != nil {
		return nil, err
	}
	return collectEdges(rows)
}

func collectEdges(rows *sql.Rows) ([]SymbolEdge, error) {
	defer rows.Close()
	var out []SymbolEdge
	for rows.Next() {
		var e SymbolEdge
		if err := rows.Scan(&e.FromFile, &e.ToPath, &e.EdgeType); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// CodeSearch answers "where does this live and how did it get here" from the
// code map and indexed git history.
type CodeSearch struct {
	Symbols   []Symbol       `json:"symbols,omitempty"`
	Imports   []SymbolEdge   `json:"imports,omitempty"`
	Importers []SymbolEdge   `json:"importers,omitempty"`
	Commits   []CommitRecord `json:"commits,omitempty"`
}

type MapResult struct {
	CodeSearch
	Reindex string `json:"reindex,omitempty"`
}

// DefaultExploreLimit is the row cap for each section of ExploreCode when the
// caller does not pass a positive limit.
const DefaultExploreLimit = 30

// ExploreCode finds symbols matching query, the imports declared by the files
// that hold them, the files importing those files or a path that mentions
// query, and recent commits that mention it. Symbol and commit search require
// every non-stopword term, and fall back to two-thirds when that match is
// empty and the query is several words. One hyphenated token stays exact.
// Import paths still require every term. The words do not have to be
// adjacent. A symbol also matches its file's package name. Name matches rank
// first, then exported, then doc score, path, and line.
func (s *Store) ExploreCode(checkout, query string, limit int) (CodeSearch, error) {
	var out CodeSearch
	if strings.TrimSpace(query) == "" {
		return out, nil
	}
	if checkout != "" {
		var err error
		checkout, err = s.CodeMapCheckout(checkout)
		if err != nil {
			return out, err
		}
	}
	if limit <= 0 {
		limit = DefaultExploreLimit
	}
	syms, err := s.SearchSymbols(checkout, query, limit)
	if err != nil {
		return out, err
	}
	out.Symbols = syms

	seen := map[string]struct{}{}
	var files []string
	for _, sym := range syms {
		if _, ok := seen[sym.FilePath]; ok {
			continue
		}
		seen[sym.FilePath] = struct{}{}
		files = append(files, sym.FilePath)
	}
	if out.Imports, err = s.ImportsFrom(checkout, files, limit); err != nil {
		return out, err
	}
	byFile, err := s.importersOfFiles(checkout, files, limit)
	if err != nil {
		return out, err
	}
	byQuery, err := s.ImportersOf(checkout, query, limit)
	if err != nil {
		return out, err
	}
	out.Importers = mergeEdges(limit, byFile, byQuery)
	out.Commits, err = s.SearchCommits(checkout, query, limit)
	return out, err
}

type CommitRecord struct {
	Checkout   string    `json:"-"`
	Hash       string    `json:"hash"`
	Subject    string    `json:"subject"`
	Body       string    `json:"body,omitempty"`
	Author     string    `json:"author,omitempty"`
	AuthoredAt time.Time `json:"authored_at"`
	IndexedAt  time.Time `json:"-"`
}

func (s *Store) CommitHashes(checkout string) (map[string]struct{}, error) {
	rows, err := s.db.Query(`SELECT hash FROM commits WHERE checkout = ?`, checkout)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]struct{})
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out[h] = struct{}{}
	}
	return out, rows.Err()
}

// SearchCommits returns recent commits whose subject or body mentions query,
// newest first. When no commit contains every term and the query is several
// words, a commit with two-thirds of them is enough. One hyphenated token
// stays exact.
func (s *Store) SearchCommits(checkout, query string, limit int) ([]CommitRecord, error) {
	terms := searchTerms(query)
	if len(terms) == 0 || limit <= 0 {
		return nil, nil
	}
	hits, err := s.queryCommits(checkout, terms, len(terms), limit)
	if err != nil || len(hits) > 0 || !partialTermsOK(query, terms) {
		return hits, err
	}
	return s.queryCommits(checkout, terms, minShouldMatch(len(terms)), limit)
}

// partialTermsOK is the two-thirds retry. A single hyphenated or dotted token
// stays exact, including after a leading stopword: dropping one segment
// matches a different identifier.
func partialTermsOK(query string, terms []string) bool {
	if minShouldMatch(len(terms)) >= len(terms) {
		return false
	}
	var words int
	for _, field := range strings.Fields(query) {
		if !ftsStopwords[strings.ToLower(field)] {
			words++
		}
	}
	return words > 1
}

func (s *Store) queryCommits(checkout string, terms []string, need, limit int) ([]CommitRecord, error) {
	const match = `(COALESCE(subject,'') LIKE ? ESCAPE '\' OR COALESCE(body,'') LIKE ? ESCAPE '\')`
	var where string
	var args []any
	if need >= len(terms) {
		where, args = likeAll(terms, match, 2)
	} else {
		summed, sumArgs := likeJoined(terms, `CASE WHEN `+match+` THEN 1 ELSE 0 END`, 2, " + ")
		where = "(" + summed + ") >= ?"
		args = append(sumArgs, need)
	}
	args = append([]any{checkout}, args...)
	args = append(args, limit)
	rows, err := s.db.Query(`
SELECT hash, COALESCE(subject,''), COALESCE(body,''), COALESCE(author,''), COALESCE(authored_at,'')
FROM commits
WHERE checkout = ? AND `+where+`
ORDER BY authored_at DESC
LIMIT ?
`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CommitRecord
	for rows.Next() {
		var rec CommitRecord
		var authoredAt string
		if err := rows.Scan(&rec.Hash, &rec.Subject, &rec.Body, &rec.Author, &authoredAt); err != nil {
			return nil, err
		}
		rec.AuthoredAt, _ = time.Parse(time.RFC3339, authoredAt)
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) UpsertCommit(rec CommitRecord) error {
	_, err := s.db.Exec(`
INSERT INTO commits (checkout, hash, subject, body, author, authored_at, indexed_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(checkout, hash) DO UPDATE SET
    subject = excluded.subject,
    body = excluded.body,
    author = excluded.author,
    authored_at = excluded.authored_at,
    indexed_at = excluded.indexed_at
`, rec.Checkout, rec.Hash, rec.Subject, rec.Body, rec.Author,
		rec.AuthoredAt.UTC().Format(time.RFC3339),
		rec.IndexedAt.UTC().Format(time.RFC3339))
	return err
}

// DeleteCommitsExcept removes every commit whose hash is not in keep.
// An empty keep deletes the whole table.
func (s *Store) DeleteCommitsExcept(checkout string, keep []string) error {
	if len(keep) == 0 {
		_, err := s.db.Exec(`DELETE FROM commits WHERE checkout = ?`, checkout)
		return err
	}
	args := append([]any{checkout}, anyArgs(keep)...)
	_, err := s.db.Exec(`DELETE FROM commits WHERE checkout = ? AND hash NOT IN (`+placeholders(len(keep))+`)`, args...)
	return err
}
