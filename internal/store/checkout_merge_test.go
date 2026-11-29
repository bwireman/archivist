package store_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/bwireman/archivist/internal/store"

	_ "modernc.org/sqlite"
)

func TestOpenExistingKeepsVectorsOnOldSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	old := `
CREATE TABLE records (
    id TEXT PRIMARY KEY,
    slug TEXT NOT NULL,
    type TEXT NOT NULL,
    scope TEXT NOT NULL,
    title TEXT NOT NULL,
    status TEXT NOT NULL,
    severity TEXT,
    body TEXT NOT NULL,
    source_path TEXT NOT NULL UNIQUE,
    tags TEXT,
    applies_to TEXT,
    supersedes TEXT,
    superseded_by TEXT,
    provenance_commit TEXT,
    content_hash TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE TABLE record_vectors (
    record_id TEXT PRIMARY KEY,
    model TEXT NOT NULL,
    dim INTEGER NOT NULL,
    embedding BLOB NOT NULL
);
CREATE TABLE files (path TEXT PRIMARY KEY, content_hash TEXT NOT NULL, package_name TEXT, indexed_at TEXT NOT NULL);
CREATE TABLE symbols (id INTEGER PRIMARY KEY AUTOINCREMENT, file_path TEXT NOT NULL, name TEXT NOT NULL, kind TEXT NOT NULL, line INTEGER NOT NULL, doc_line TEXT, exported INTEGER NOT NULL DEFAULT 0);
CREATE TABLE symbol_edges (id INTEGER PRIMARY KEY AUTOINCREMENT, from_file TEXT NOT NULL, to_path TEXT NOT NULL, edge_type TEXT NOT NULL);
CREATE TABLE commits (hash TEXT PRIMARY KEY, subject TEXT, body TEXT, author TEXT, authored_at TEXT, indexed_at TEXT NOT NULL);
CREATE TABLE record_links (kind TEXT NOT NULL, from_id TEXT NOT NULL DEFAULT '', to_root TEXT NOT NULL, to_id TEXT NOT NULL DEFAULT '', PRIMARY KEY (kind, from_id, to_root, to_id));
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE embed_queue (record_id TEXT PRIMARY KEY, text_hash TEXT NOT NULL, enqueued_at TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, last_error TEXT);
`
	if _, err := db.Exec(old); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO records (id, slug, type, scope, title, status, body, source_path, content_hash, created_at, updated_at)
VALUES ('rec_old', 'old', 'decision', 'global', 'Old', 'accepted', 'body', 'global/old.md', 'hash', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO record_vectors (record_id, model, dim, embedding) VALUES ('rec_old', 'm', 1, x'00000000')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := store.OpenExisting(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	emb, model, ok, err := st.GetRecordVector("rec_old")
	if err != nil || !ok || model != "m" {
		t.Fatalf("vector ok=%v model=%s emb=%v err=%v", ok, model, emb, err)
	}
	rec, ok, err := st.GetRecordByPath("", "global/old.md")
	if err != nil || !ok || rec.ID != "rec_old" {
		t.Fatalf("record %+v ok=%v err=%v", rec, ok, err)
	}
}
