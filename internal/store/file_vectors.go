package store

import (
	"cmp"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/bwireman/archivist/internal/config"
)

func (s *Store) ensureFileVectors() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS file_embed_queue (
    checkout TEXT NOT NULL,
    path TEXT NOT NULL,
    text_hash TEXT NOT NULL,
    enqueued_at TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    last_error TEXT,
    PRIMARY KEY (checkout, path)
);
CREATE TABLE IF NOT EXISTS file_vectors (
    checkout TEXT NOT NULL,
    path TEXT NOT NULL,
    model TEXT NOT NULL,
    dim INTEGER NOT NULL,
    embedding BLOB NOT NULL,
    text_hash TEXT NOT NULL,
    PRIMARY KEY (checkout, path)
);
CREATE TABLE IF NOT EXISTS file_embed_giveup (
    checkout TEXT NOT NULL,
    path TEXT NOT NULL,
    attempts INTEGER NOT NULL,
    last_error TEXT,
    failed_at TEXT NOT NULL,
    PRIMARY KEY (checkout, path)
);
`)
	return err
}

// FileVectorHash is the text hash stored with this file's vector.
func (s *Store) FileVectorHash(checkout, path string) (string, bool, error) {
	var hash string
	err := s.db.QueryRow(`SELECT text_hash FROM file_vectors WHERE checkout = ? AND path = ?`, checkout, path).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) || noSuchTable(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return hash, true, nil
}

// EnqueueFileEmbed queues one file. A matching text hash replaces the row and resets attempts.
func (s *Store) EnqueueFileEmbed(checkout, path, textHash string) error {
	_, err := s.db.Exec(`DELETE FROM file_embed_giveup WHERE checkout = ? AND path = ?`, checkout, path)
	if err != nil && !noSuchTable(err) {
		return err
	}
	_, err = s.db.Exec(`
INSERT INTO file_embed_queue (checkout, path, text_hash, enqueued_at, attempts, last_error)
VALUES (?, ?, ?, ?, 0, NULL)
ON CONFLICT(checkout, path) DO UPDATE SET
    text_hash = excluded.text_hash,
    enqueued_at = excluded.enqueued_at,
    attempts = 0,
    last_error = NULL
`, checkout, path, textHash, time.Now().UTC().Format(time.RFC3339))
	return err
}

// DropFileEmbed removes the queue row, the vector, and a giveup for one file.
func (s *Store) DropFileEmbed(checkout, path string) error {
	for _, q := range []string{
		`DELETE FROM file_embed_queue WHERE checkout = ? AND path = ?`,
		`DELETE FROM file_vectors WHERE checkout = ? AND path = ?`,
		`DELETE FROM file_embed_giveup WHERE checkout = ? AND path = ?`,
	} {
		if _, err := s.db.Exec(q, checkout, path); err != nil && !noSuchTable(err) {
			return err
		}
	}
	return nil
}

// FileQueueItem is one file waiting for an embedding.
type FileQueueItem struct {
	Checkout   string
	Path       string
	TextHash   string
	EnqueuedAt time.Time
	Attempts   int
	LastError  string
}

func (s *Store) FileQueueDepth() (int, error) {
	if err := s.errClosed(); err != nil {
		return 0, err
	}
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM file_embed_queue`).Scan(&n)
	if noSuchTable(err) {
		return 0, nil
	}
	return n, err
}

func (s *Store) DequeueFileEmbed() ([]FileQueueItem, error) {
	if err := s.errClosed(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`
SELECT checkout, path, text_hash, enqueued_at, attempts, COALESCE(last_error,'')
FROM file_embed_queue ORDER BY enqueued_at`)
	if noSuchTable(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FileQueueItem
	for rows.Next() {
		var item FileQueueItem
		var at string
		if err := rows.Scan(&item.Checkout, &item.Path, &item.TextHash, &at, &item.Attempts, &item.LastError); err != nil {
			return nil, err
		}
		item.EnqueuedAt, err = time.Parse(time.RFC3339, at)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// FileEmbedQueueItem reads one file queue row. ok is false when the file is not queued.
func (s *Store) FileEmbedQueueItem(checkout, path string) (FileQueueItem, bool, error) {
	var item FileQueueItem
	var at string
	err := s.db.QueryRow(`
SELECT checkout, path, text_hash, enqueued_at, attempts, COALESCE(last_error,'')
FROM file_embed_queue WHERE checkout = ? AND path = ?`, checkout, path).Scan(
		&item.Checkout, &item.Path, &item.TextHash, &at, &item.Attempts, &item.LastError)
	if errors.Is(err, sql.ErrNoRows) || noSuchTable(err) {
		return FileQueueItem{}, false, nil
	}
	if err != nil {
		return FileQueueItem{}, false, err
	}
	item.EnqueuedAt, err = time.Parse(time.RFC3339, at)
	if err != nil {
		return FileQueueItem{}, false, err
	}
	return item, true, nil
}

func (s *Store) FailFileQueueItem(checkout, path, lastError string) error {
	_, err := s.db.Exec(`
UPDATE file_embed_queue SET attempts = attempts + 1, last_error = ? WHERE checkout = ? AND path = ?
`, lastError, checkout, path)
	return err
}

func (s *Store) DropFileQueueItem(checkout, path string) error {
	_, err := s.db.Exec(`DELETE FROM file_embed_queue WHERE checkout = ? AND path = ?`, checkout, path)
	if noSuchTable(err) {
		return nil
	}
	return err
}

// DropFileQueueItemHash removes the queue row only when it still holds textHash.
func (s *Store) DropFileQueueItemHash(checkout, path, textHash string) error {
	_, err := s.db.Exec(`DELETE FROM file_embed_queue WHERE checkout = ? AND path = ? AND text_hash = ?`, checkout, path, textHash)
	if noSuchTable(err) {
		return nil
	}
	return err
}

// SetFileVector stores the embedding and drops the queue row.
func (s *Store) SetFileVector(checkout, path, model, textHash string, embedding []float32) error {
	_, err := s.db.Exec(`
INSERT INTO file_vectors (checkout, path, model, dim, embedding, text_hash) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(checkout, path) DO UPDATE SET
    model = excluded.model,
    dim = excluded.dim,
    embedding = excluded.embedding,
    text_hash = excluded.text_hash
`, checkout, path, model, len(embedding), encodeEmbedding(embedding), textHash)
	if err != nil {
		return err
	}
	return s.DropFileQueueItem(checkout, path)
}

// CommitFileVector stores the embedding and drops the queue row only when
// text_hash is still the hash of the text that was embedded. A different hash
// leaves the row and does not write the vector.
func (s *Store) CommitFileVector(checkout, path, model, textHash string, embedding []float32) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`DELETE FROM file_embed_queue WHERE checkout = ? AND path = ? AND text_hash = ?`, checkout, path, textHash)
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
	if _, err = tx.Exec(`
INSERT INTO file_vectors (checkout, path, model, dim, embedding, text_hash) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(checkout, path) DO UPDATE SET
    model = excluded.model,
    dim = excluded.dim,
    embedding = excluded.embedding,
    text_hash = excluded.text_hash
`, checkout, path, model, len(embedding), encodeEmbedding(embedding), textHash); err != nil {
		return false, err
	}
	if _, err = tx.Exec(`DELETE FROM file_embed_giveup WHERE checkout = ? AND path = ?`, checkout, path); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) RecordFileGiveup(checkout, path string, attempts int, lastError string) error {
	_, err := s.db.Exec(`
INSERT INTO file_embed_giveup (checkout, path, attempts, last_error, failed_at)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT(checkout, path) DO UPDATE SET
    attempts = excluded.attempts,
    last_error = excluded.last_error,
    failed_at = excluded.failed_at
`, checkout, path, attempts, lastError, time.Now().UTC().Format(time.RFC3339))
	return err
}

type FileGiveup struct {
	Checkout string `json:"checkout,omitempty"`
	Path     string `json:"path"`
	Error    string `json:"error,omitempty"`
}

func (s *Store) FileEmbedGiveups() ([]FileGiveup, error) {
	rows, err := s.db.Query(`SELECT checkout, path, COALESCE(last_error,'') FROM file_embed_giveup ORDER BY path`)
	if noSuchTable(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FileGiveup
	for rows.Next() {
		var g FileGiveup
		if err := rows.Scan(&g.Checkout, &g.Path, &g.Error); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) EmbedWorkDepth() (int, error) {
	records, err := s.QueueDepth()
	if err != nil {
		return 0, err
	}
	files, err := s.FileQueueDepth()
	if err != nil {
		return 0, err
	}
	return records + files, nil
}

// CodeHit is one file whose symbol text is near a query.
type CodeHit struct {
	Checkout string  `json:"checkout,omitempty"`
	Path     string  `json:"path"`
	Cosine   float64 `json:"cosine"`
}

// RankFileVectors returns this checkout's nearest files. A missing table is an empty result.
func (s *Store) RankFileVectors(checkout string, query []float32, model string, limit int) ([]CodeHit, error) {
	if s == nil || len(query) == 0 || limit <= 0 {
		return nil, nil
	}
	keys, err := s.fileVectorCheckouts(checkout)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`
SELECT path, embedding FROM file_vectors
WHERE model = ? AND dim = ? AND checkout IN (`+placeholders(len(keys))+`)
`, append([]any{model, len(query)}, anyArgs(keys)...)...)
	if noSuchTable(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	normQ := vectorNorm(query)
	best := map[string]CodeHit{}
	for rows.Next() {
		var path string
		var blob []byte
		if err := rows.Scan(&path, &blob); err != nil {
			return nil, err
		}
		score := cosineSimilarityEncoded(query, normQ, blob)
		if score < 0.50 {
			continue
		}
		if prev, ok := best[path]; ok && prev.Cosine >= score {
			continue
		}
		best[path] = CodeHit{Checkout: checkout, Path: path, Cosine: score}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	ranked := make([]CodeHit, 0, len(best))
	for _, hit := range best {
		ranked = append(ranked, hit)
	}
	slices.SortFunc(ranked, func(a, b CodeHit) int {
		return cmp.Or(cmp.Compare(b.Cosine, a.Cosine), cmp.Compare(a.Path, b.Path))
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	return ranked, nil
}

// fileVectorCheckouts is the query checkout, its canonical path, and any
// stored checkout that is the same directory. Index may have used either spelling.
func (s *Store) fileVectorCheckouts(checkout string) ([]string, error) {
	seen := map[string]struct{}{}
	var keys []string
	add := func(k string) {
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	for _, k := range config.CheckoutAliases(checkout) {
		add(k)
	}
	if len(keys) == 0 {
		add(checkout)
	}
	rows, err := s.db.Query(`SELECT DISTINCT checkout FROM file_vectors`)
	if noSuchTable(err) {
		return keys, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var stored string
		if err := rows.Scan(&stored); err != nil {
			return nil, err
		}
		if config.SameCheckout(stored, checkout) {
			add(stored)
		}
	}
	return keys, rows.Err()
}

func (s *Store) HasFileVectorTable() (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'file_vectors'`).Scan(&n)
	return n > 0, err
}

func noSuchTable(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no such table")
}
