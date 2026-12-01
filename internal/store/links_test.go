package store_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bwireman/archivist/internal/record"
	"github.com/bwireman/archivist/internal/store"

	_ "modernc.org/sqlite"
)

func TestLinkRoundTrip(t *testing.T) {
	bare := filepath.Join(t.TempDir(), "bare.db")
	db, err := sql.Open("sqlite", bare)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Ping(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := store.OpenReadOnly(bare)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ro.ListLinks()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("ListLinks before initialize: %#v", got)
	}
	if err := ro.Close(); err != nil {
		t.Fatal(err)
	}

	primary := t.TempDir()
	peer := t.TempDir()
	st := openLinkStore(t)
	local := openLinkedCheckout(t, st, "rec_local", primary)
	remote := openLinkedCheckout(t, st, "rec_remote", peer)

	recordEdge := store.Link{Kind: store.LinkRecord, FromID: local, ToRoot: peer, ToID: remote}
	if err := st.InsertLink(primary, recordEdge); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertLink(primary, recordEdge); err != nil {
		t.Fatal(err)
	}
	pin := store.Link{Kind: store.LinkPin, ToRoot: peer, ToID: remote}
	if err := st.InsertLink(primary, pin); err != nil {
		t.Fatal(err)
	}
	repo := store.Link{Kind: store.LinkRepo, FromID: local, ToRoot: peer}
	if err := st.InsertLink(primary, repo); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListLinks()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("links %#v", list)
	}
	if list[0].Kind != store.LinkPin || list[1].Kind != store.LinkRecord || list[2].Kind != store.LinkRepo {
		t.Fatalf("order %#v", list)
	}

	if err := st.DeleteLink(primary, store.Link{Kind: store.LinkRecord, FromID: "rec_missing", ToRoot: peer, ToID: remote}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteLink(primary, recordEdge); err != nil {
		t.Fatal(err)
	}
	list, err = st.ListLinks()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("after unlink %#v", list)
	}

	other := openLinkedCheckout(t, st, "rec_other", primary)
	if err := st.InsertLink(primary, store.Link{Kind: store.LinkRecord, FromID: local, ToRoot: primary, ToID: other}); err != nil {
		t.Fatal(err)
	}
	err = st.InsertLink(primary, store.Link{Kind: store.LinkRecord, FromID: local, ToRoot: primary, ToID: local})
	if err == nil || !strings.Contains(err.Error(), "cannot link a record to itself") {
		t.Fatalf("same record: %v", err)
	}
	err = st.InsertLink(primary, store.Link{Kind: store.LinkRecord, FromID: local, ToRoot: peer, ToID: local})
	if err == nil || !strings.Contains(err.Error(), "cannot link a record to itself") {
		t.Fatalf("same record other checkout: %v", err)
	}
	err = st.InsertLink(primary, store.Link{Kind: store.LinkPin, ToRoot: primary, ToID: other})
	if err == nil || !strings.Contains(err.Error(), "cannot link to itself") {
		t.Fatalf("pin self-checkout: %v", err)
	}
	err = st.InsertLink(primary, store.Link{Kind: store.LinkRepo, FromID: local, ToRoot: primary})
	if err == nil || !strings.Contains(err.Error(), "cannot link to itself") {
		t.Fatalf("repo self-checkout: %v", err)
	}
	err = st.InsertLink(primary, store.Link{Kind: store.LinkRecord, FromID: local, ToRoot: peer, ToID: "rec_absent"})
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing target: %v", err)
	}
}

func openLinkStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func openLinkedCheckout(t *testing.T, st *store.Store, id, checkout string) string {
	t.Helper()
	rec := &record.Record{
		ID: id, Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: id, Slug: id, Status: record.StatusAccepted,
		Body: "body", SourcePath: "docs/" + id + ".md",
		Checkout: checkout,
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestLinkRequiresCheckoutMembership(t *testing.T) {
	primary := t.TempDir()
	peer := t.TempDir()
	other := t.TempDir()
	st := openLinkStore(t)
	local := openLinkedCheckout(t, st, "rec_local", primary)
	remote := openLinkedCheckout(t, st, "rec_remote", peer)
	global := openLinkedCheckout(t, st, "rec_global", "")
	elsewhere := openLinkedCheckout(t, st, "rec_other", other)

	err := st.InsertLink(primary, store.Link{Kind: store.LinkRecord, FromID: global, ToRoot: peer, ToID: remote})
	if err == nil || !strings.Contains(err.Error(), "not in this checkout") {
		t.Fatalf("global from: %v", err)
	}
	err = st.InsertLink(primary, store.Link{Kind: store.LinkRepo, FromID: elsewhere, ToRoot: peer})
	if err == nil || !strings.Contains(err.Error(), "not in this checkout") {
		t.Fatalf("other from: %v", err)
	}
	err = st.InsertLink(primary, store.Link{Kind: store.LinkPin, ToRoot: peer, ToID: local})
	if err == nil || !strings.Contains(err.Error(), "not in") {
		t.Fatalf("pin of local: %v", err)
	}
	err = st.InsertLink(primary, store.Link{Kind: store.LinkRecord, FromID: local, ToRoot: peer, ToID: global})
	if err == nil || !strings.Contains(err.Error(), "not in") {
		t.Fatalf("target global: %v", err)
	}
}

func TestUnlinkMatchesAliasAndMissingDir(t *testing.T) {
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
	path := filepath.Join(t.TempDir(), "archive.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	local := openLinkedCheckout(t, st, "rec_local", primary)
	remote := openLinkedCheckout(t, st, "rec_remote", real)
	if err := st.InsertLink(primary, store.Link{Kind: store.LinkRecord, FromID: local, ToRoot: real, ToID: remote}); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE record_links SET to_root = ? WHERE to_id = ?`, alias, remote); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteLink(primary, store.Link{Kind: store.LinkRecord, FromID: local, ToRoot: real, ToID: remote}); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListLinks()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("alias unlink %#v", list)
	}

	if err := st.InsertLink(primary, store.Link{Kind: store.LinkPin, ToRoot: real, ToID: remote}); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(real); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteLink(primary, store.Link{Kind: store.LinkPin, ToRoot: real, ToID: remote}); err != nil {
		t.Fatal(err)
	}
	list, err = st.ListLinks()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("missing dir unlink %#v", list)
	}
}
