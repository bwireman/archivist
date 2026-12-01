package retrieve_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/bwireman/archivist/internal/config"
	"github.com/bwireman/archivist/internal/record"
	"github.com/bwireman/archivist/internal/retrieve"
	"github.com/bwireman/archivist/internal/store"

	_ "modernc.org/sqlite"
)

func TestFollowLinks(t *testing.T) {
	primary := t.TempDir()
	peer := t.TempDir()
	gone := t.TempDir()
	peerCanon, err := config.Canonical(peer)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "archive.db")
	repo, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	seedFollow(t, repo, "rec_local", "local topic", primary)
	seedFollow(t, repo, "rec_remote", "remote topic", peerCanon)
	seedFollow(t, repo, "rec_gone", "gone topic", gone)
	if err := repo.InsertLink(primary, store.Link{Kind: store.LinkPin, ToRoot: peer, ToID: "rec_remote"}); err != nil {
		t.Fatal(err)
	}
	if err := repo.InsertLink(primary, store.Link{Kind: store.LinkPin, ToRoot: gone, ToID: "rec_gone"}); err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DELETE FROM records WHERE id = ?`, "rec_gone"); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	repo, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	if err := repo.InsertLink(primary, store.Link{Kind: store.LinkRecord, FromID: "rec_local", ToRoot: peer, ToID: "rec_remote"}); err != nil {
		t.Fatal(err)
	}
	if err := repo.InsertLink(primary, store.Link{Kind: store.LinkRepo, FromID: "rec_local", ToRoot: peer}); err != nil {
		t.Fatal(err)
	}

	homeOnly := &record.Record{ID: "rec_home_only", Type: record.TypeFeature, Scope: record.ScopeGlobal, Title: "home"}
	local := &record.Record{ID: "rec_local", Type: record.TypeFeature, Scope: record.ScopeRepo, Title: "local"}
	eng := &retrieve.Engine{Repo: repo, QueryModel: "m", Checkout: primary}
	opts := retrieve.Options{Query: "remote", TopK: 5}
	got, err := retrieve.Follow(context.Background(), eng, nil, opts, []retrieve.Result{
		{Record: homeOnly},
		{Record: local},
	})
	if err != nil {
		t.Fatal(err)
	}
	var pins, records, repos int
	for _, link := range got {
		switch link.Kind {
		case store.LinkPin:
			pins++
			if link.Record == nil && link.Missing == "" {
				t.Fatalf("pin %#v", link)
			}
		case store.LinkRecord:
			records++
			if link.FromID == "rec_home_only" {
				t.Fatalf("home-only from-id attached %#v", link)
			}
		case store.LinkRepo:
			repos++
			if len(link.Hits) == 0 || link.Hits[0].ID != "rec_remote" {
				t.Fatalf("repo hits %#v", link)
			}
		}
	}
	if pins != 2 || records != 1 || repos != 1 {
		t.Fatalf("pins=%d records=%d repos=%d %#v", pins, records, repos, got)
	}

	homeOnlyHits, err := retrieve.Follow(context.Background(), eng, nil, opts, []retrieve.Result{{Record: homeOnly}})
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range homeOnlyHits {
		if link.Kind != store.LinkPin {
			t.Fatalf("home-only search attached %#v", link)
		}
	}
}

func TestRepoLinkSkipsOtherCheckouts(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	primary := t.TempDir()
	peer := t.TempDir()
	peerCanon, err := config.Canonical(peer)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(config.StorePath(primary))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, rec := range []*record.Record{
		{ID: "rec_local", Slug: "local", Title: "local", Body: "local", Checkout: primary, Scope: record.ScopeRepo},
		{ID: "rec_peer", Slug: "peer", Title: "peer", Body: "remote topic", Checkout: peerCanon, Scope: record.ScopeRepo},
		{ID: "rec_global", Slug: "global", Title: "global", Body: "remote topic", Scope: record.ScopeGlobal},
	} {
		rec.Type = record.TypeFeature
		rec.Status = record.StatusAccepted
		rec.SourcePath = "docs/" + rec.Slug + ".md"
		if err := db.UpsertRecord(rec); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.InsertLink(primary, store.Link{Kind: store.LinkRepo, FromID: "rec_local", ToRoot: peer}); err != nil {
		t.Fatal(err)
	}
	got, err := retrieve.Follow(context.Background(), &retrieve.Engine{Repo: db, Checkout: primary}, nil, retrieve.Options{Query: "remote", TopK: 5}, []retrieve.Result{
		{Record: &record.Record{ID: "rec_local"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Hits) != 1 || got[0].Hits[0].ID != "rec_peer" {
		t.Fatalf("hits %#v", got)
	}
}

func TestRepoLinkRanksInsideTargetCheckout(t *testing.T) {
	primary := t.TempDir()
	peer := t.TempDir()
	primaryCanon, err := config.Canonical(primary)
	if err != nil {
		t.Fatal(err)
	}
	peerCanon, err := config.Canonical(peer)
	if err != nil {
		t.Fatal(err)
	}
	db := openFollowDB(t)
	seedFollow(t, db, "rec_local", "local topic", primaryCanon)
	seedFollow(t, db, "rec_peer", "remote topic", peerCanon)
	for i := range 3 {
		seedFollow(t, db, fmt.Sprintf("rec_noise_%d", i), "remote topic", primaryCanon)
	}
	if err := db.InsertLink(primary, store.Link{Kind: store.LinkRepo, FromID: "rec_local", ToRoot: peer}); err != nil {
		t.Fatal(err)
	}
	got, err := retrieve.Follow(context.Background(), &retrieve.Engine{Repo: db, Checkout: primary}, nil, retrieve.Options{Query: "remote", TopK: 1}, []retrieve.Result{
		{Record: &record.Record{ID: "rec_local"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Hits) != 1 || got[0].Hits[0].ID != "rec_peer" {
		t.Fatalf("hits %#v", got)
	}
}

func TestFollowUsesCheckoutAlias(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	peer := t.TempDir()
	repo := openFollowDB(t)
	seedFollow(t, repo, "rec_local", "local topic", real)
	peerCanon, err := config.Canonical(peer)
	if err != nil {
		t.Fatal(err)
	}
	seedFollow(t, repo, "rec_remote", "remote topic", peerCanon)
	if err := repo.InsertLink(real, store.Link{Kind: store.LinkPin, ToRoot: peer, ToID: "rec_remote"}); err != nil {
		t.Fatal(err)
	}
	got, err := retrieve.Follow(context.Background(), &retrieve.Engine{Repo: repo, Checkout: link}, nil, retrieve.Options{Query: "remote"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Kind != store.LinkPin || got[0].Missing != "" {
		t.Fatalf("alias follow %#v", got)
	}
}

func TestRepoLinkFindsSymlinkCheckout(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	primary := t.TempDir()
	db := openFollowDB(t)
	seedFollow(t, db, "rec_local", "local topic", primary)
	seedFollow(t, db, "rec_peer", "remote topic", alias)
	if err := db.InsertLink(primary, store.Link{Kind: store.LinkRepo, FromID: "rec_local", ToRoot: real}); err != nil {
		t.Fatal(err)
	}
	got, err := retrieve.Follow(context.Background(), &retrieve.Engine{Repo: db, Checkout: primary}, nil, retrieve.Options{Query: "remote", TopK: 1}, []retrieve.Result{
		{Record: &record.Record{ID: "rec_local"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Hits) != 1 || got[0].Hits[0].ID != "rec_peer" {
		t.Fatalf("hits %#v", got)
	}
}

func TestFollowSameCheckoutRecord(t *testing.T) {
	primary := t.TempDir()
	repo := openFollowDB(t)
	seedFollow(t, repo, "rec_local", "local topic", primary)
	seedFollow(t, repo, "rec_other", "other topic", primary)
	if err := repo.InsertLink(primary, store.Link{Kind: store.LinkRecord, FromID: "rec_local", ToRoot: primary, ToID: "rec_other"}); err != nil {
		t.Fatal(err)
	}
	got, err := retrieve.Follow(context.Background(), &retrieve.Engine{Repo: repo, Checkout: primary}, nil, retrieve.Options{Query: "other", TopK: 1}, []retrieve.Result{
		{Record: &record.Record{ID: "rec_local"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Kind != store.LinkRecord || got[0].Record == nil || got[0].Record.ID != "rec_other" {
		t.Fatalf("search %#v", got)
	}
	from, err := retrieve.LinksForRecord(repo, &record.Record{ID: "rec_local"})
	if err != nil {
		t.Fatal(err)
	}
	if len(from) != 1 || from[0].Record == nil || from[0].Record.ID != "rec_other" {
		t.Fatalf("get from %#v", from)
	}
	to, err := retrieve.LinksForRecord(repo, &record.Record{ID: "rec_other"})
	if err != nil {
		t.Fatal(err)
	}
	if len(to) != 0 {
		t.Fatalf("get target %#v", to)
	}
}

func openFollowDB(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func seedFollow(t *testing.T, db *store.Store, id, title, checkout string) {
	t.Helper()
	if err := db.UpsertRecord(&record.Record{
		ID: id, Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: title, Slug: id, Status: record.StatusAccepted,
		Body: title, SourcePath: filepath.Join("docs", id+".md"),
		Checkout: checkout,
	}); err != nil {
		t.Fatal(err)
	}
}
