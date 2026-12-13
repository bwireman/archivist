package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bwireman/archivist/internal/config"
	"github.com/bwireman/archivist/internal/record"
	"github.com/bwireman/archivist/internal/store"
)

func TestStatusListsExtraSeparatelyWhenReadOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	extra := t.TempDir()
	seedCheckoutRecord(t, extra, &record.Record{
		ID: "rec_status", Slug: "status-extra", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Status extra", Body: "counted apart", Status: record.StatusAccepted,
		SourcePath: "docs/decisions/status-extra.md",
	})
	cfg := config.Default()
	if err := config.Save(root, cfg); err != nil {
		t.Fatal(err)
	}
	ensureQueryStores(t, root)
	cmd := NewRoot()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--path", root, "status", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	var got struct {
		RecordCount int `json:"record_count"`
		Repos       []struct {
			Root        string `json:"root"`
			RecordCount int    `json:"record_count"`
		} `json:"repos"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("%v\n%s", err, stdout.String())
	}
	if got.RecordCount != 1 {
		t.Fatalf("record_count %d", got.RecordCount)
	}
	extraCanon, err := config.Canonical(extra)
	if err != nil {
		t.Fatal(err)
	}
	for _, repo := range got.Repos {
		if repo.Root == extraCanon {
			t.Fatalf("unregistered checkout listed: %+v", got.Repos)
		}
	}
}

func TestStatusPromptsWhenCodeMapIsOld(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	ensureQueryStores(t, root)
	canon, err := config.Canonical(root)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(config.StorePath(root))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceFileMap(store.FileRecord{
		Checkout: canon, Path: "a.go", ContentHash: "h", IndexedAt: time.Now().UTC(),
	}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.SetCheckoutMeta(canon, store.MetaCodemapVersion, "1"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	cmd := NewRoot()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--path", root, "status"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Run `archivist index`") {
		t.Fatalf("status:\n%s", stdout.String())
	}
}

func TestStatusListsEveryRegisteredCheckout(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	other := t.TempDir()
	ensureQueryStores(t, root)
	canon, err := config.Canonical(root)
	if err != nil {
		t.Fatal(err)
	}
	otherCanon, err := config.Canonical(other)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(config.StorePath(root))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.RegisterCheckout(otherCanon, config.CheckoutHex(otherCanon)); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	otherWhen := now.Add(-2 * time.Hour)
	if err := db.ReplaceFileMap(store.FileRecord{
		Checkout: canon, Path: "a.go", ContentHash: "a", IndexedAt: now,
	}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceFileMap(store.FileRecord{
		Checkout: otherCanon, Path: "b.go", ContentHash: "b", IndexedAt: otherWhen,
	}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.SetCheckoutMeta(canon, store.MetaLastIndexedAt, now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := db.SetCheckoutMeta(otherCanon, store.MetaLastIndexedAt, otherWhen.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := db.SetMeta(store.MetaLastIndexedAt, otherWhen.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	cmd := NewRoot()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--path", root, "status", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	var got struct {
		FileCount int `json:"file_count"`
		Repos     []struct {
			Root          string `json:"root"`
			FileCount     int    `json:"file_count"`
			LastIndexedAt string `json:"last_indexed_at"`
		} `json:"repos"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.FileCount != 0 {
		t.Fatalf("top-level file_count %d\n%s", got.FileCount, stdout.String())
	}
	want := map[string]string{
		canon:      now.Format("2006-01-02 15:04:05 UTC"),
		otherCanon: otherWhen.Format("2006-01-02 15:04:05 UTC"),
	}
	if len(got.Repos) != len(want) {
		t.Fatalf("repos %+v", got.Repos)
	}
	for _, repo := range got.Repos {
		if repo.FileCount != 1 {
			t.Fatalf("file_count %+v", repo)
		}
		if repo.LastIndexedAt != want[repo.Root] {
			t.Fatalf("last_indexed_at %+v want %s\n%s", repo, want[repo.Root], stdout.String())
		}
	}
}

func TestStatusFallsBackToHomeMetaWhenCheckoutEmpty(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	ensureQueryStores(t, root)
	db, err := store.Open(config.StorePath(root))
	if err != nil {
		t.Fatal(err)
	}
	when := time.Now().UTC().Truncate(time.Second)
	if err := db.ReplaceFileMap(store.FileRecord{
		Path: "legacy.go", ContentHash: "h", IndexedAt: when,
	}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.SetMeta(store.MetaLastIndexedAt, when.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	otherCanon, err := config.Canonical(other)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.RegisterCheckout(otherCanon, config.CheckoutHex(otherCanon)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	rootCanon, err := config.Canonical(root)
	if err != nil {
		t.Fatal(err)
	}
	cmd := NewRoot()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--path", root, "status", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	var got struct {
		Repos []struct {
			Root          string `json:"root"`
			FileCount     int    `json:"file_count"`
			LastIndexedAt string `json:"last_indexed_at"`
			Reindex       string `json:"reindex"`
		} `json:"repos"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Repos) != 2 {
		t.Fatalf("repos %+v\n%s", got.Repos, stdout.String())
	}
	for _, repo := range got.Repos {
		switch repo.Root {
		case rootCanon:
			if repo.FileCount != 0 || repo.LastIndexedAt != when.Format("2006-01-02 15:04:05 UTC") {
				t.Fatalf("process checkout %+v\n%s", repo, stdout.String())
			}
		case otherCanon:
			if repo.FileCount != 0 || repo.LastIndexedAt != "" || repo.Reindex != "" {
				t.Fatalf("other checkout inherited legacy map %+v", repo)
			}
		default:
			t.Fatalf("unexpected repo %+v", repo)
		}
	}
}

func TestStatusCountsSymlinkSpelling(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	ensureQueryStores(t, root)
	canon, err := config.Canonical(root)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(canon, link); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(config.StorePath(root))
	if err != nil {
		t.Fatal(err)
	}
	when := time.Now().UTC().Truncate(time.Second)
	homeWhen := when.Add(-3 * time.Hour)
	if err := db.ReplaceFileMap(store.FileRecord{
		Checkout: link, Path: "a.go", ContentHash: "a", IndexedAt: when,
	}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.SetCheckoutMeta(link, store.MetaLastIndexedAt, when.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := db.SetMeta(store.MetaLastIndexedAt, homeWhen.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	cmd := NewRoot()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--path", root, "status", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	var got struct {
		Repos []struct {
			Root          string `json:"root"`
			FileCount     int    `json:"file_count"`
			LastIndexedAt string `json:"last_indexed_at"`
		} `json:"repos"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Repos) != 1 || got.Repos[0].Root != canon {
		t.Fatalf("repos %+v", got.Repos)
	}
	repo := got.Repos[0]
	if repo.FileCount != 1 || repo.LastIndexedAt != when.Format("2006-01-02 15:04:05 UTC") {
		t.Fatalf("alias spelling dropped: %+v\n%s", repo, stdout.String())
	}
}

func TestFormatMapPrintsReindexBeforeHits(t *testing.T) {
	out := formatMap(store.MapResult{
		Reindex: "Run `archivist index` to rebuild it.",
		CodeSearch: store.CodeSearch{Symbols: []store.Symbol{{
			FilePath: "a.go", Name: "Search", Kind: "method_declaration", Line: 1,
		}}},
	})
	if !strings.HasPrefix(out, "Run `archivist index` to rebuild it.\n") || !strings.Contains(out, "a.go:1 Search") {
		t.Fatalf("map text:\n%s", out)
	}
}

func TestStatusListsMissingAndGiveups(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	ensureQueryStores(t, root)
	db, err := store.Open(config.StorePath(root))
	if err != nil {
		t.Fatal(err)
	}
	rec := &record.Record{
		ID: "rec_gap", Slug: "gap", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "Gap record", Status: record.StatusAccepted, Body: "no vector yet",
		SourcePath: "docs/global-decisions/gap.md",
	}
	if err := db.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordGiveup(rec.ID, 5, "boom"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := NewRoot()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--path", root, "status", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	var got struct {
		Missing []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"missing_vectors"`
		Giveups []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"embed_giveups"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("%v\n%s", err, stdout.String())
	}
	if len(got.Missing) != 1 || got.Missing[0].ID != rec.ID || got.Missing[0].Title != rec.Title {
		t.Fatalf("missing %+v", got.Missing)
	}
	if len(got.Giveups) != 1 || got.Giveups[0].ID != rec.ID {
		t.Fatalf("giveups %+v", got.Giveups)
	}
}
