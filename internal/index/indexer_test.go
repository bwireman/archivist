package index_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bwireman/archivist/internal/config"
	"github.com/bwireman/archivist/internal/index"
	"github.com/bwireman/archivist/internal/record"
	"github.com/bwireman/archivist/internal/store"
)

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newIndexer(t *testing.T, root string) (*index.Indexer, *store.Store) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	st, err := store.Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = st.Close()
	})
	return &index.Indexer{
		RepoRoot: root,
		Cfg:      cfg,
		Store:    st,
	}, st
}

func TestIndexCodeMap(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "foo.go", "package foo\n\nfunc Bar() {}\n")
	idx, st := newIndexer(t, root)
	if _, err := idx.Index(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	syms, err := st.SymbolsForFile("", "foo.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(syms) == 0 {
		t.Fatal("expected symbols")
	}
}

func TestIndexSymlinkedRoot(t *testing.T) {
	real := t.TempDir()
	writeFile(t, real, "foo.go", "package foo\n\nfunc Bar() {}\n")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	idx, st := newIndexer(t, link)
	if _, err := idx.Index(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	syms, err := st.SymbolsForFile("", "foo.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(syms) == 0 {
		t.Fatal("expected symbols from symlinked root")
	}
}

func TestIndexCollapsesCheckoutAlias(t *testing.T) {
	real := t.TempDir()
	writeFile(t, real, "foo.go", "package foo\n\nfunc Bar() {}\n")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	idx, st := newIndexer(t, link)
	idx.Checkout = link
	if err := st.ReplaceFileMap(store.FileRecord{
		Checkout: link, Path: "old.go", ContentHash: "old", IndexedAt: time.Now().UTC(),
	}, []store.Symbol{{
		Name: "Old", Kind: "function_declaration", Line: 1, Exported: true,
	}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.Index(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	canon, err := config.Canonical(real)
	if err != nil {
		t.Fatal(err)
	}
	syms, err := st.SymbolsForFile(canon, "foo.go")
	if err != nil || len(syms) == 0 || syms[0].Name != "Bar" {
		t.Fatalf("canonical symbols %+v err=%v", syms, err)
	}
	left, err := st.AllFilePaths(link)
	if err != nil || len(left) != 0 {
		t.Fatalf("alias files %+v err=%v", left, err)
	}
	found, err := st.ExploreCode(link, "Bar", 10)
	if err != nil || len(found.Symbols) != 1 || found.Symbols[0].Name != "Bar" {
		t.Fatalf("map via symlink %+v err=%v", found.Symbols, err)
	}
}

func TestIndexSkipsSymlinkedFile(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeFile(t, outside, "secret.go", "package secret\n\nfunc Secret() {}\n")
	writeFile(t, root, "foo.go", "package foo\n\nfunc Bar() {}\n")
	if err := os.Symlink(filepath.Join(outside, "secret.go"), filepath.Join(root, "secret.go")); err != nil {
		t.Fatal(err)
	}
	idx, st := newIndexer(t, root)
	if _, err := idx.Index(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	syms, err := st.SymbolsForFile("", "secret.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(syms) != 0 {
		t.Fatalf("symlink indexed: %+v", syms)
	}
	kept, err := st.SymbolsForFile("", "foo.go")
	if err != nil || len(kept) == 0 {
		t.Fatalf("real file missing: %+v err=%v", kept, err)
	}
}

func TestIndexGleamCodeMap(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "src/mod.gleam", "pub fn main() { Nil }\n")
	idx, st := newIndexer(t, root)
	if _, err := idx.Index(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	syms, err := st.SymbolsForFile("", "src/mod.gleam")
	if err != nil {
		t.Fatal(err)
	}
	if len(syms) != 1 || syms[0].Name != "main" {
		t.Fatalf("gleam symbols %+v", syms)
	}
}

func TestIndexRemapsWhenCodemapVersionStale(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "src/mod.gleam", "pub fn main() { Nil }\n")
	idx, st := newIndexer(t, root)
	if _, err := idx.Index(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	existing, ok, err := st.GetFile("", "src/mod.gleam")
	if err != nil || !ok {
		t.Fatalf("file: ok=%v err=%v", ok, err)
	}
	if err := st.ReplaceFileMap(*existing, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.SetMeta(store.MetaCodemapVersion, "0"); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.Index(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	syms, err := st.SymbolsForFile("", "src/mod.gleam")
	if err != nil {
		t.Fatal(err)
	}
	if len(syms) != 1 || syms[0].Name != "main" {
		t.Fatalf("expected remap, got %+v", syms)
	}
}

func TestIndexSkipsUnchangedWhenCodemapCurrent(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "src/mod.gleam", "pub fn main() { Nil }\n")
	idx, st := newIndexer(t, root)
	if _, err := idx.Index(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	existing, ok, err := st.GetFile("", "src/mod.gleam")
	if err != nil || !ok {
		t.Fatalf("file: ok=%v err=%v", ok, err)
	}
	if err := st.ReplaceFileMap(*existing, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.Index(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	syms, err := st.SymbolsForFile("", "src/mod.gleam")
	if err != nil {
		t.Fatal(err)
	}
	if len(syms) != 0 {
		t.Fatalf("hash skip should leave wiped symbols empty, got %+v", syms)
	}
}

func TestIndexSkipsRecordMarkdown(t *testing.T) {
	root := t.TempDir()
	content := `---
id: rec_abc
type: decision
scope: repo
status: accepted
title: Use SQLite
---

## Decision
Yes.
`
	writeFile(t, root, "docs/decisions/001-sqlite.md", content)
	idx, st := newIndexer(t, root)
	if _, err := idx.Index(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.GetRecordByID("rec_abc"); err != nil || ok {
		t.Fatalf("index should not ingest records: ok=%v err=%v", ok, err)
	}
}

func TestIndexSkipsArchive(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/archive/INDEX.md", "# index\n")
	idx, st := newIndexer(t, root)
	if _, err := idx.Index(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	n, _ := st.FileCount()
	if n != 0 {
		t.Fatalf("expected archive skipped, file count %d", n)
	}
}

func TestIndexDoesNotPruneDBOnlyRecord(t *testing.T) {
	root := t.TempDir()
	idx, st := newIndexer(t, root)
	rec := &record.Record{
		ID:         "rec_dbonly",
		Slug:       "db-only",
		Type:       record.TypeDecision,
		Scope:      record.ScopeRepo,
		Title:      "DB only",
		Status:     record.StatusAccepted,
		Body:       "Still here.",
		SourcePath: "docs/decisions/db-only.md",
	}
	rec.ContentHash = record.ContentHash(rec)
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.Index(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.GetRecordByID("rec_dbonly")
	if err != nil || !ok {
		t.Fatalf("record pruned: ok=%v err=%v", ok, err)
	}
	if got.Body != "Still here." {
		t.Fatalf("body %q", got.Body)
	}
}

func TestFormatSummary(t *testing.T) {
	upToDate := index.FormatSummary(index.Progress{}, 215)
	if upToDate != "Index up to date (215 records)" {
		t.Fatalf("got %q", upToDate)
	}
	changed := index.FormatSummary(index.Progress{FilesIndexed: 3, CommitsNew: 1}, 40)
	if changed != "Indexed 3 files, 1 commit (40 records)" {
		t.Fatalf("got %q", changed)
	}
}

func TestIndexUnchangedFileStillQueuesEmbed(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "foo.go", "package foo\n\n// Bar keeps a jar.\nfunc Bar() {}\n")
	idx, st := newIndexer(t, root)
	if _, err := idx.Index(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if err := st.DropFileQueueItem("", "foo.go"); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.Index(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	items, err := st.DequeueFileEmbed()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Path != "foo.go" || items[0].TextHash == "" {
		t.Fatalf("queue %+v", items)
	}
}
