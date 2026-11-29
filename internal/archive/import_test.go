package archive

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bwireman/archivist/internal/config"
	"github.com/bwireman/archivist/internal/record"
	"github.com/bwireman/archivist/internal/store"
)

func TestImportRepoRecord(t *testing.T) {
	repo := t.TempDir()
	repoDB, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	homeDB, err := store.Open(filepath.Join(t.TempDir(), "home.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = repoDB.Close()
		_ = homeDB.Close()
	})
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
	path := filepath.Join(repo, config.DefaultDecisionsDir, "001-sqlite.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(repo, config.Default(), repoDB)
	res, err := svc.Import()
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 1 {
		t.Fatalf("imported %d", res.Imported)
	}
	rec, ok, err := repoDB.GetRecordByID("rec_abc")
	if err != nil || !ok {
		t.Fatalf("record: ok=%v err=%v", ok, err)
	}
	if rec.Title != "Use SQLite" {
		t.Fatalf("title %q", rec.Title)
	}
	depth, _ := repoDB.QueueDepth()
	if depth != 1 {
		t.Fatalf("queue %d", depth)
	}
}

func TestImportHomeGlobalAndDev(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := t.TempDir()
	repoDB, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	homeDB, err := store.Open(filepath.Join(t.TempDir(), "home.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = repoDB.Close()
		_ = homeDB.Close()
	})
	globalDir := config.ArchivistHome()
	if err := os.MkdirAll(globalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(globalDir, "machine.md"), []byte(`---
id: rec_home
type: decision
scope: global
status: accepted
title: Machine wide
---

Body.
`), 0o644); err != nil {
		t.Fatal(err)
	}
	devDir := config.UserRecordsDir()
	if err := os.MkdirAll(devDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(devDir, "personal.md"), []byte(`---
id: rec_dev
type: decision
scope: dev
status: accepted
title: Personal
---

Note.
`), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(repo, config.Default(), repoDB)
	res, err := svc.Import()
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 2 {
		t.Fatalf("imported %d", res.Imported)
	}
	rec, ok, err := repoDB.GetRecordByID("rec_home")
	if err != nil || !ok {
		t.Fatalf("home global: ok=%v err=%v", ok, err)
	}
	if rec.SourcePath != "global/machine.md" {
		t.Fatalf("path %q", rec.SourcePath)
	}
	dev, ok, err := repoDB.GetRecordByID("rec_dev")
	if err != nil || !ok {
		t.Fatalf("dev: ok=%v err=%v", ok, err)
	}
	if dev.SourcePath != "user/personal.md" {
		t.Fatalf("dev path %q", dev.SourcePath)
	}
}

func TestImportHomeSkipsCheckoutsAndRecordsWhenDevMoves(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := t.TempDir()
	db, err := store.Open(filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	root := config.ArchivistHome()
	writeImportMD(t, filepath.Join(root, "machine.md"), "rec_top", "global", "Top")
	writeImportMD(t, filepath.Join(root, "records", "old.md"), "rec_old_records", "global", "Old records")
	writeImportMD(t, filepath.Join(root, "checkouts", "abc", "plans", "plan.md"), "rec_plan", "global", "Plan")
	dev := filepath.Join(home, "decisions")
	writeImportMD(t, filepath.Join(dev, "personal.md"), "rec_dev", "dev", "Personal")
	cfg := config.Default()
	cfg.Records.Dev = "~/decisions"
	svc := New(repo, cfg, db)
	res, err := svc.Import()
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 2 {
		t.Fatalf("imported %d", res.Imported)
	}
	if _, ok, err := db.GetRecordByID("rec_plan"); err != nil || ok {
		t.Fatalf("plan imported ok=%v err=%v", ok, err)
	}
	if _, ok, err := db.GetRecordByID("rec_old_records"); err != nil || ok {
		t.Fatalf("records/ imported as global ok=%v err=%v", ok, err)
	}
	top, ok, err := db.GetRecordByID("rec_top")
	if err != nil || !ok || top.Scope != record.ScopeGlobal || top.SourcePath != "global/machine.md" {
		t.Fatalf("top ok=%v err=%v rec=%+v", ok, err, top)
	}
	got, ok, err := db.GetRecordByID("rec_dev")
	if err != nil || !ok || got.Scope != record.ScopeDev || got.SourcePath != "user/personal.md" {
		t.Fatalf("dev ok=%v err=%v rec=%+v", ok, err, got)
	}
}

func TestImportHomeSymlinkSkipsCheckouts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := config.ArchivistHome()
	writeImportMD(t, filepath.Join(root, "machine.md"), "rec_top", "global", "Top")
	writeImportMD(t, filepath.Join(root, "checkouts", "abc", "plans", "plan.md"), "rec_plan", "global", "Plan")
	link := filepath.Join(t.TempDir(), "home-link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cfg := config.Default()
	cfg.Records.Global = link
	if _, err := New(t.TempDir(), cfg, db).Import(); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.GetRecordByID("rec_plan"); err != nil || ok {
		t.Fatalf("plan imported ok=%v err=%v", ok, err)
	}
	if _, ok, err := db.GetRecordByID("rec_top"); err != nil || !ok {
		t.Fatalf("top ok=%v err=%v", ok, err)
	}
}

func TestImportCustomGlobalDirWalksNestedMarkdown(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := t.TempDir()
	db, err := store.Open(filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	dir := filepath.Join(home, "global-notes")
	writeImportMD(t, filepath.Join(dir, "nested", "note.md"), "rec_nested", "global", "Nested")
	cfg := config.Default()
	cfg.Records.Global = dir
	svc := New(repo, cfg, db)
	if _, err := svc.Import(); err != nil {
		t.Fatal(err)
	}
	got, ok, err := db.GetRecordByID("rec_nested")
	if err != nil || !ok {
		t.Fatalf("nested ok=%v err=%v", ok, err)
	}
	if got.SourcePath != "global/nested/note.md" {
		t.Fatalf("path %q", got.SourcePath)
	}
}

func writeImportMD(t *testing.T, path, id, scope, title string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nid: " + id + "\ntype: decision\nscope: " + scope + "\nstatus: accepted\ntitle: " + title + "\n---\n\nBody.\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestImportMatchesByIDKeepsSourcePath(t *testing.T) {
	repo := t.TempDir()
	repoDB, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	homeDB, err := store.Open(filepath.Join(t.TempDir(), "home.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = repoDB.Close()
		_ = homeDB.Close()
	})
	rec := &record.Record{
		ID:         "rec_feat",
		Slug:       "embed-queue",
		Type:       record.TypeFeature,
		Scope:      record.ScopeGlobal,
		Title:      "Old title",
		Status:     record.StatusAccepted,
		Body:       "Old body.",
		SourcePath: "docs/global-decisions/embed-queue.md",
	}
	rec.ContentHash = record.ContentHash(rec)
	if err := repoDB.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Records.Global = config.DefaultGlobalDecisionsDir
	exportPath := filepath.Join(repo, cfg.Records.Export, "records", "global", "feature", "embed-queue.md")
	content := `---
id: rec_feat
type: feature
scope: global
status: accepted
title: Embed queue
---

## Purpose
Drain it.
`
	if err := os.MkdirAll(filepath.Dir(exportPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exportPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(repo, cfg, repoDB)
	res, err := svc.Import()
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 1 {
		t.Fatalf("updated %d imported %d skipped %d", res.Updated, res.Imported, res.Skipped)
	}
	n, _ := repoDB.RecordCount()
	if n != 1 {
		t.Fatalf("record count %d", n)
	}
	got, ok, err := repoDB.GetRecordByID("rec_feat")
	if err != nil || !ok {
		t.Fatal(err)
	}
	if got.SourcePath != "docs/global-decisions/embed-queue.md" {
		t.Fatalf("source_path %q", got.SourcePath)
	}
	if got.Title != "Embed queue" {
		t.Fatalf("title %q", got.Title)
	}
}

func TestImportDoesNotDeleteDBOnly(t *testing.T) {
	repo := t.TempDir()
	repoDB, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	homeDB, err := store.Open(filepath.Join(t.TempDir(), "home.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = repoDB.Close()
		_ = homeDB.Close()
	})
	rec := &record.Record{
		ID:         "rec_only",
		Slug:       "only-db",
		Type:       record.TypeDecision,
		Scope:      record.ScopeRepo,
		Title:      "DB only",
		Status:     record.StatusAccepted,
		Body:       "Yes.",
		SourcePath: "docs/decisions/only-db.md",
	}
	rec.ContentHash = record.ContentHash(rec)
	if err := repoDB.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	svc := New(repo, config.Default(), repoDB)
	if _, err := svc.Import(); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := repoDB.GetRecordByID("rec_only"); err != nil || !ok {
		t.Fatalf("record removed: ok=%v err=%v", ok, err)
	}
}

func TestImportUpdateKeepsCheckout(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := t.TempDir()
	db, err := store.Open(filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	const checkout = "/kept/checkout"
	rec := &record.Record{
		ID: "rec_keep", Slug: "keep-checkout", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Keep", Status: record.StatusAccepted, Body: "Old.",
		SourcePath: "docs/decisions/keep-checkout.md", Checkout: checkout,
	}
	rec.ContentHash = record.ContentHash(rec)
	if err := db.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo, config.DefaultDecisionsDir, "keep-checkout.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	content := `---
id: rec_keep
type: decision
scope: repo
status: accepted
title: Keep
---

New body.
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(repo, config.Default(), db)
	res, err := svc.Import()
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 1 {
		t.Fatalf("updated %d imported %d skipped %d", res.Updated, res.Imported, res.Skipped)
	}
	got, ok, err := db.GetRecordByID("rec_keep")
	if err != nil || !ok {
		t.Fatalf("get ok=%v err=%v", ok, err)
	}
	if got.Checkout != checkout {
		t.Fatalf("checkout %q", got.Checkout)
	}
	if got.Body != "New body." {
		t.Fatalf("body %q", got.Body)
	}
}

func TestImportFillsEmptyCheckout(t *testing.T) {
	repo := t.TempDir()
	db, err := store.Open(filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	rec := &record.Record{
		ID: "rec_empty", Slug: "empty-checkout", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Empty", Status: record.StatusAccepted, Body: "Same.",
		SourcePath: "docs/decisions/empty-checkout.md", ProvenanceCommit: "abc",
	}
	rec.ContentHash = record.ContentHash(rec)
	if err := db.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo, config.DefaultDecisionsDir, "empty-checkout.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	content := `---
id: rec_empty
type: decision
scope: repo
status: accepted
title: Empty
---

Same.
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(repo, config.Default(), db)
	res, err := svc.Import()
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 1 || res.Skipped != 0 {
		t.Fatalf("updated %d skipped %d imported %d", res.Updated, res.Skipped, res.Imported)
	}
	got, ok, err := db.GetRecordByID("rec_empty")
	if err != nil || !ok {
		t.Fatalf("get ok=%v err=%v", ok, err)
	}
	if got.Checkout != repo || got.ProvenanceCommit != "abc" {
		t.Fatalf("checkout %q provenance %q", got.Checkout, got.ProvenanceCommit)
	}
}
