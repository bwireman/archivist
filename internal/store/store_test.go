package store_test

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bwireman/archivist/internal/config"
	"github.com/bwireman/archivist/internal/record"
	"github.com/bwireman/archivist/internal/store"

	_ "modernc.org/sqlite"
)

func TestRecordRoundTrip(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	rec := &record.Record{
		ID:         "rec_test",
		Slug:       "test-rule",
		Type:       record.TypeRule,
		Scope:      record.ScopeRepo,
		Title:      "Test rule",
		Status:     record.StatusAccepted,
		Severity:   record.SeverityMust,
		Body:       "Do the thing.",
		SourcePath: "docs/decisions/test-rule.md",
		AppliesTo:  []string{"internal/**"},
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.GetRecordByID("rec_test")
	if err != nil || !ok {
		t.Fatalf("get record: ok=%v err=%v", ok, err)
	}
	if got.Title != rec.Title {
		t.Fatalf("title: %s", got.Title)
	}
	depth, err := st.QueueDepth()
	if err != nil || depth != 1 {
		t.Fatalf("queue depth: %d err=%v", depth, err)
	}
	if err := st.SetRecordVector(rec.ID, "test-model", []float32{1, 0, 0}); err != nil {
		t.Fatal(err)
	}
	depth, _ = st.QueueDepth()
	if depth != 0 {
		t.Fatalf("expected empty queue, got %d", depth)
	}
}

func TestFileMapRoundTrip(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now().UTC()
	if err := st.ReplaceFileMap(store.FileRecord{
		Path: "foo.go", ContentHash: "abc", PackageName: "foo", IndexedAt: now,
	}, []store.Symbol{{FilePath: "foo.go", Name: "Bar", Kind: "func", Line: 1, Exported: true}}, nil); err != nil {
		t.Fatal(err)
	}
	syms, err := st.SymbolsForFile("", "foo.go")
	if err != nil || len(syms) != 1 {
		t.Fatalf("symbols: %v err=%v", syms, err)
	}
	if err := st.DeleteFile("", "foo.go"); err != nil {
		t.Fatal(err)
	}
	n, _ := st.FileCount()
	if n != 0 {
		t.Fatalf("expected 0 files, got %d", n)
	}
}

func TestDeleteRecordByPathDropsQueue(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rec := &record.Record{
		ID:         "rec_drop",
		Slug:       "drop-me",
		Type:       record.TypeDecision,
		Scope:      record.ScopeRepo,
		Title:      "Drop me",
		Status:     record.StatusAccepted,
		Body:       "gone",
		SourcePath: "docs/decisions/drop-me.md",
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteRecordByPath(rec.Checkout, rec.SourcePath); err != nil {
		t.Fatal(err)
	}
	depth, _ := st.QueueDepth()
	if depth != 0 {
		t.Fatalf("queue depth %d after delete", depth)
	}
	if _, ok, err := st.GetRecordByID(rec.ID); err != nil || ok {
		t.Fatalf("record still present ok=%v err=%v", ok, err)
	}
}

func TestDequeueEmbedZeroLimitReturnsAll(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for i := range 20 {
		rec := &record.Record{
			ID:         fmt.Sprintf("rec_%02d", i),
			Slug:       fmt.Sprintf("rec-%02d", i),
			Type:       record.TypeDecision,
			Scope:      record.ScopeRepo,
			Title:      fmt.Sprintf("Title %d", i),
			Status:     record.StatusAccepted,
			Body:       "body",
			SourcePath: fmt.Sprintf("docs/decisions/rec-%02d.md", i),
		}
		if err := st.UpsertRecord(rec); err != nil {
			t.Fatal(err)
		}
	}
	limited, err := st.DequeueEmbed(16)
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) != 16 {
		t.Fatalf("limit 16 returned %d", len(limited))
	}
	all, err := st.DequeueEmbed(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 20 {
		t.Fatalf("limit 0 returned %d, want 20", len(all))
	}
}

func TestOpenPurgesOrphanQueueAndVectors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rec := &record.Record{
		ID:         "rec_ghost",
		Slug:       "ghost",
		Type:       record.TypeDecision,
		Scope:      record.ScopeRepo,
		Title:      "Ghost",
		Status:     record.StatusAccepted,
		Body:       "body",
		SourcePath: "docs/decisions/ghost.md",
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRecordVector(rec.ID, "test", []float32{1, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(0)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO embed_queue(record_id, text_hash, enqueued_at, attempts) VALUES (?, 'x', '2026-01-01T00:00:00Z', 0)`, rec.ID); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM records WHERE id = ?`, rec.ID); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	st, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	depth, _ := st.QueueDepth()
	if depth != 0 {
		t.Fatalf("queue depth %d after open, want 0", depth)
	}
	if _, _, ok, err := st.GetRecordVector(rec.ID); err != nil || ok {
		t.Fatalf("orphan vector still present ok=%v err=%v", ok, err)
	}
}

func TestUpsertRecordSamePathKeepsID(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	first := &record.Record{
		ID: "rec_orig", Slug: "same-path", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Original", Status: record.StatusAccepted, Body: "first",
		SourcePath: "docs/decisions/same-path.md",
	}
	if err := st.UpsertRecord(first); err != nil {
		t.Fatal(err)
	}
	second := &record.Record{
		ID: "rec_new", Slug: "same-path", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Updated", Status: record.StatusAccepted, Body: "second",
		SourcePath: "docs/decisions/same-path.md",
	}
	if err := st.UpsertRecord(second); err != nil {
		t.Fatal(err)
	}
	if second.ID != "rec_orig" {
		t.Fatalf("adopted id %s", second.ID)
	}
	got, ok, err := st.GetRecordByID("rec_orig")
	if err != nil || !ok {
		t.Fatalf("original id missing ok=%v err=%v", ok, err)
	}
	if got.Body != "second" {
		t.Fatalf("body %q", got.Body)
	}
	if _, ok, err := st.GetRecordByID("rec_new"); err != nil || ok {
		t.Fatalf("new id should not exist ok=%v err=%v", ok, err)
	}
	hits, err := st.SearchFTS("Updated", 5, store.RecordFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].RecordID != "rec_orig" {
		t.Fatalf("fts hits %+v", hits)
	}
	depth, _ := st.QueueDepth()
	if depth != 1 {
		t.Fatalf("queue depth %d", depth)
	}
	items, err := st.DequeueEmbed(0)
	if err != nil || len(items) != 1 || items[0].RecordID != "rec_orig" {
		t.Fatalf("queue %+v err=%v", items, err)
	}
}

func TestUpsertUnchangedDoesNotRequeue(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rec := &record.Record{
		ID: "rec_stable", Slug: "stable", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Stable", Status: record.StatusAccepted, Body: "same",
		SourcePath: "docs/decisions/stable.md",
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRecordVector(rec.ID, "test", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	again := *rec
	again.ContentHash = rec.ContentHash
	if err := st.UpsertRecord(&again); err != nil {
		t.Fatal(err)
	}
	depth, _ := st.QueueDepth()
	if depth != 0 {
		t.Fatalf("unchanged upsert requeued, depth %d", depth)
	}
}

func TestGetRecordsByIDs(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for i, id := range []string{"rec_a", "rec_b"} {
		rec := &record.Record{
			ID: id, Slug: id, Type: record.TypeDecision, Scope: record.ScopeRepo,
			Title: id, Status: record.StatusAccepted, Body: "body",
			SourcePath: fmt.Sprintf("docs/decisions/%s.md", id),
		}
		if err := st.UpsertRecord(rec); err != nil {
			t.Fatal(err)
		}
		_ = i
	}
	got, err := st.GetRecordsByIDs([]string{"rec_a", "rec_missing", "rec_b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["rec_a"] == nil || got["rec_b"] == nil {
		t.Fatalf("got %+v", got)
	}
}

func TestBoundQueriesIgnoreSQLMetacharacters(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	rec := &record.Record{
		ID: "rec_ok", Slug: "ok", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Harmless title", Status: record.StatusAccepted, Body: "harmless body",
		SourcePath: "docs/decisions/ok.md",
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}

	payloads := []string{
		"rec_ok' OR '1'='1",
		"'; DROP TABLE records; --",
		`rec_ok"; DROP TABLE records; --`,
		"1; DROP TABLE records; --",
		`" OR ""="`,
		"rec_ok' UNION SELECT * FROM records --",
	}
	for _, p := range payloads {
		got, ok, err := st.GetRecordByID(p)
		if err != nil {
			t.Fatalf("GetRecordByID(%q): %v", p, err)
		}
		if ok {
			t.Fatalf("GetRecordByID(%q) matched %s", p, got.ID)
		}
		found, err := st.GetRecordsByIDs([]string{p})
		if err != nil {
			t.Fatalf("GetRecordsByIDs(%q): %v", p, err)
		}
		if len(found) != 0 {
			t.Fatalf("GetRecordsByIDs(%q) matched %+v", p, found)
		}
		if _, err := st.SearchFTS(p, 10, store.RecordFilter{}); err != nil {
			t.Fatalf("SearchFTS(%q): %v", p, err)
		}
		if _, err := st.SearchSymbols("", p, 10); err != nil {
			t.Fatalf("SearchSymbols(%q): %v", p, err)
		}
	}

	n, err := st.RecordCount()
	if err != nil || n != 1 {
		t.Fatalf("records still present count=%d err=%v", n, err)
	}
	got, ok, err := st.GetRecordByID("rec_ok")
	if err != nil || !ok || got.ID != "rec_ok" {
		t.Fatalf("legitimate id lost: ok=%v err=%v", ok, err)
	}
}

func TestQuotedRecordIDRoundTrips(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	id := `rec_'";--`
	rec := &record.Record{
		ID: id, Slug: "quoted", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: `it's a "title"`, Status: record.StatusAccepted, Body: "body",
		SourcePath: `docs/decisions/it's.md`,
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.GetRecordByID(id)
	if err != nil || !ok {
		t.Fatalf("get quoted id: ok=%v err=%v", ok, err)
	}
	if got.Title != rec.Title || got.SourcePath != rec.SourcePath {
		t.Fatalf("round trip: %+v", got)
	}
	found, err := st.GetRecordsByIDs([]string{id})
	if err != nil || found[id] == nil {
		t.Fatalf("GetRecordsByIDs quoted id: %+v err=%v", found, err)
	}
}

func TestOpenReadOnlyRejectsWritesAndReadsFrozenDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rec := &record.Record{
		ID: "rec_ro", Slug: "ro", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Read only token", Status: record.StatusAccepted, Body: "kept",
		SourcePath: "docs/decisions/ro.md",
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	ro, err := store.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if !ro.ReadOnly() {
		t.Fatal("expected read-only connection")
	}
	rec.Title = "changed"
	rec.ContentHash = ""
	if err := ro.UpsertRecord(rec); err == nil {
		t.Fatal("read-only connection accepted a write")
	}
	got, ok, err := ro.GetRecordByID(rec.ID)
	if err != nil || !ok || got.Title != "Read only token" {
		t.Fatalf("read back ok=%v err=%v got=%+v", ok, err, got)
	}
	if err := ro.Close(); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	frozen, err := store.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer frozen.Close()
	got, ok, err = frozen.GetRecordByID(rec.ID)
	if err != nil || !ok || got.Title != "Read only token" {
		t.Fatalf("frozen read ok=%v err=%v got=%+v", ok, err, got)
	}
}

func TestUpsertFillsIdentityWithoutRequeue(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rec := &record.Record{
		ID: "rec_id", Slug: "old-slug", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Same", Status: record.StatusAccepted, Body: "same",
		SourcePath: "docs/decisions/old-slug.md", ProvenanceCommit: "abc",
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRecordVector(rec.ID, "test", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	next := *rec
	next.Checkout = "/repo"
	next.Slug = "new-slug"
	next.ProvenanceCommit = ""
	next.Supersedes = []string{"rec_prev"}
	if err := st.UpsertRecord(&next); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.GetRecordByID(rec.ID)
	if err != nil || !ok {
		t.Fatalf("get ok=%v err=%v", ok, err)
	}
	if got.Checkout != "/repo" || got.Slug != "new-slug" || got.ProvenanceCommit != "abc" {
		t.Fatalf("identity %+v", got)
	}
	if len(got.Supersedes) != 1 || got.Supersedes[0] != "rec_prev" {
		t.Fatalf("supersedes %+v", got.Supersedes)
	}
	depth, _ := st.QueueDepth()
	if depth != 0 {
		t.Fatalf("identity fill requeued, depth %d", depth)
	}
	if _, _, ok, err := st.GetRecordVector(rec.ID); err != nil || !ok {
		t.Fatalf("vector lost ok=%v err=%v", ok, err)
	}
}

func TestUpsertKeepsIdentityWhenContentChanges(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rec := &record.Record{
		ID: "rec_keep", Slug: "keep", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Keep", Status: record.StatusAccepted, Body: "same",
		SourcePath: "docs/decisions/keep.md", Checkout: "/repo",
		ProvenanceCommit: "abc", Supersedes: []string{"rec_old"},
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	next := *rec
	next.Body = "edited"
	next.ContentHash = ""
	next.Checkout = ""
	next.ProvenanceCommit = ""
	next.Supersedes = nil
	next.Slug = ""
	if err := st.UpsertRecord(&next); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.GetRecordByID(rec.ID)
	if err != nil || !ok {
		t.Fatalf("get ok=%v err=%v", ok, err)
	}
	if got.Body != "edited" || got.Checkout != "/repo" || got.Slug != "keep" || got.ProvenanceCommit != "abc" {
		t.Fatalf("identity %+v", got)
	}
	if len(got.Supersedes) != 1 || got.Supersedes[0] != "rec_old" {
		t.Fatalf("supersedes %+v", got.Supersedes)
	}
	global := *got
	global.Scope = record.ScopeGlobal
	global.Checkout = ""
	global.Body = "global now"
	global.ContentHash = ""
	if err := st.UpsertRecord(&global); err != nil {
		t.Fatal(err)
	}
	got, _, err = st.GetRecordByID(rec.ID)
	if err != nil || got.Checkout != "" || got.Scope != record.ScopeGlobal {
		t.Fatalf("global %+v err=%v", got, err)
	}
}

func TestUpsertPathMatchesCheckoutAlias(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rec := &record.Record{
		ID: "rec_alias", Slug: "alias", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Alias", Status: record.StatusAccepted, Body: "body",
		SourcePath: "docs/decisions/alias.md", Checkout: real,
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	canon, err := config.Canonical(real)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE records SET checkout = ? WHERE id = ?`, link, rec.ID); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	next := *rec
	next.Checkout = canon
	next.Body = "edited"
	next.ContentHash = ""
	next.ID = ""
	if err := st.UpsertRecord(&next); err != nil {
		t.Fatal(err)
	}
	rows, err := st.AllRecords()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != rec.ID || rows[0].Body != "edited" || rows[0].Checkout != canon {
		t.Fatalf("rows %+v", rows)
	}
	other := *rec
	other.ID = "rec_alias_dup"
	other.Slug = "alias-dup"
	other.SourcePath = "docs/decisions/alias-dup.md"
	if err := st.UpsertRecord(&other); err != nil {
		t.Fatal(err)
	}
	raw, err = sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE records SET source_path = ?, checkout = ? WHERE id = ?`, rec.SourcePath, link, other.ID); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.GetRecordByPath(canon, rec.SourcePath); err == nil || !strings.Contains(err.Error(), "matches") {
		t.Fatalf("duplicate path: %v", err)
	}
	raw, err = sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DELETE FROM records WHERE id = ?`, other.ID); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteRecordByPath(link, rec.SourcePath); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.GetRecordByID(rec.ID); err != nil || ok {
		t.Fatalf("deleted ok=%v err=%v", ok, err)
	}
}

func TestDeleteRecordDropsLinksQueueAndVector(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	primary := t.TempDir()
	peer := t.TempDir()
	localCanon, err := config.Canonical(primary)
	if err != nil {
		t.Fatal(err)
	}
	local := &record.Record{
		ID: "rec_local", Slug: "local", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Local", Status: record.StatusAccepted, Body: "gone",
		SourcePath: "docs/decisions/local.md", Checkout: localCanon,
	}
	remote := &record.Record{
		ID: "rec_remote", Slug: "remote", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Remote", Status: record.StatusAccepted, Body: "stay",
		SourcePath: "docs/decisions/remote.md", Checkout: peer,
	}
	if err := st.UpsertRecord(local); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertRecord(remote); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRecordVector(local.ID, "test", []float32{1}); err != nil {
		t.Fatal(err)
	}
	if err := st.SeedEmbedQueue(local.ID, local.ContentHash, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordGiveup(local.ID, 5, "embed failed"); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertLink(primary, store.Link{Kind: store.LinkRecord, FromID: local.ID, ToRoot: peer, ToID: remote.ID}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertLink(peer, store.Link{Kind: store.LinkRecord, FromID: remote.ID, ToRoot: primary, ToID: local.ID}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertLink(primary, store.Link{Kind: store.LinkPin, ToRoot: peer, ToID: remote.ID}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteRecordByPath(local.Checkout, local.SourcePath); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.GetRecordByID(local.ID); err != nil || ok {
		t.Fatalf("record still present ok=%v err=%v", ok, err)
	}
	if _, ok, err := st.EmbedQueueItem(local.ID); err != nil || ok {
		t.Fatalf("local still queued ok=%v err=%v", ok, err)
	}
	if _, _, ok, err := st.GetRecordVector(local.ID); err != nil || ok {
		t.Fatalf("vector still present ok=%v err=%v", ok, err)
	}
	giveups, err := st.EmbedGiveups()
	if err != nil || len(giveups) != 0 {
		t.Fatalf("giveups %+v err=%v", giveups, err)
	}
	hits, err := st.SearchFTS("Local", 5, store.RecordFilter{})
	if err != nil || len(hits) != 0 {
		t.Fatalf("fts %+v err=%v", hits, err)
	}
	links, err := st.ListLinks()
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].Kind != store.LinkPin {
		t.Fatalf("links %+v", links)
	}
}

func TestDeleteFileDropsEmbedRows(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now().UTC()
	if err := st.ReplaceFileMap(store.FileRecord{
		Path: "foo.go", ContentHash: "abc", PackageName: "foo", IndexedAt: now,
	}, []store.Symbol{{FilePath: "foo.go", Name: "Bar", Kind: "func", Line: 1}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.SetFileVector("", "foo.go", "m", "hash", []float32{1}); err != nil {
		t.Fatal(err)
	}
	if err := st.EnqueueFileEmbed("", "foo.go", "hash"); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordFileGiveup("", "foo.go", 5, "nope"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteFile("", "foo.go"); err != nil {
		t.Fatal(err)
	}
	n, _ := st.FileCount()
	if n != 0 {
		t.Fatalf("files %d", n)
	}
	if _, ok, err := st.FileVectorHash("", "foo.go"); err != nil || ok {
		t.Fatalf("vector ok=%v err=%v", ok, err)
	}
	depth, err := st.FileQueueDepth()
	if err != nil || depth != 0 {
		t.Fatalf("queue %d err=%v", depth, err)
	}
	giveups, err := st.FileEmbedGiveups()
	if err != nil || len(giveups) != 0 {
		t.Fatalf("giveups %+v err=%v", giveups, err)
	}
}

func TestCommitFileVectorClearsGiveup(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.EnqueueFileEmbed("", "foo.go", "hash"); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordFileGiveup("", "foo.go", 3, "earlier"); err != nil {
		t.Fatal(err)
	}
	ok, err := st.CommitFileVector("", "foo.go", "m", "hash", []float32{1, 0})
	if err != nil || !ok {
		t.Fatalf("commit ok=%v err=%v", ok, err)
	}
	giveups, err := st.FileEmbedGiveups()
	if err != nil || len(giveups) != 0 {
		t.Fatalf("giveups %+v err=%v", giveups, err)
	}
	if _, ok, err := st.FileVectorHash("", "foo.go"); err != nil || !ok {
		t.Fatalf("vector ok=%v err=%v", ok, err)
	}
}

func TestOpenPurgesOrphanGiveupAndFileVector(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rec := &record.Record{
		ID: "rec_ghost", Slug: "ghost", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Ghost", Status: record.StatusAccepted, Body: "body",
		SourcePath: "docs/decisions/ghost.md",
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordGiveup(rec.ID, 5, "gave up"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetFileVector("", "gone.go", "m", "h", []float32{1}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(0)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM records WHERE id = ?`, rec.ID); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	giveups, err := st.EmbedGiveups()
	if err != nil || len(giveups) != 0 {
		t.Fatalf("giveups %+v err=%v", giveups, err)
	}
	if _, ok, err := st.FileVectorHash("", "gone.go"); err != nil || ok {
		t.Fatalf("orphan file vector ok=%v err=%v", ok, err)
	}
}

func TestOpenReadOnlyRelativePath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rec := &record.Record{
		ID: "rec_rel", Slug: "rel", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Relative", Status: record.StatusAccepted, Body: "body",
		SourcePath: "docs/decisions/rel.md",
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	ro, err := store.OpenReadOnly("test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	got, ok, err := ro.GetRecordByID(rec.ID)
	if err != nil || !ok || got.Title != "Relative" {
		t.Fatalf("relative open ok=%v err=%v got=%+v", ok, err, got)
	}
}
