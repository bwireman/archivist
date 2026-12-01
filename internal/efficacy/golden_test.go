package efficacy

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bwireman/archivist/internal/record"
	"github.com/bwireman/archivist/internal/store"
	_ "modernc.org/sqlite"
)

func TestGoldenFactsSynthetic(t *testing.T) {
	t.Run("pass", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index.db")
		st := openWritable(t, path)
		mustUpsert(t, st, &record.Record{
			ID: "rec_rule", Slug: "keep-id", Type: record.TypeRule, Scope: record.ScopeRepo,
			Title: "Keep the note id", Status: record.StatusAccepted,
			Body:       "Update notes.notebook_id. The id does not change. Insert one ledger row with kind notebook-transfer. A blank notebook_id returns 400.",
			SourcePath: "docs/decisions/keep.md",
		})
		mustUpsert(t, st, &record.Record{
			ID: "rec_pit", Slug: "decoy", Type: record.TypePitfall, Scope: record.ScopeRepo,
			Title: "Copy then delete", Status: record.StatusAccepted,
			Body:       "COPY-THEN-DELETE drops the id",
			SourcePath: "docs/decisions/decoy.md",
		})
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		if err := CheckGolden(path); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("paraphrase", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index.db")
		st := openWritable(t, path)
		mustUpsert(t, st, &record.Record{
			ID: "rec_rule", Slug: "keep-id", Type: record.TypeRule, Scope: record.ScopeRepo,
			Title: "Notebook transfer", Status: record.StatusAccepted,
			Body:       "Keep the note ID: update notes.notebook_id; the ID does not change. Write one ledger row for that same note id. Ledger kind is notebook-transfer. A whitespace-only notebook_id is rejected with 400.",
			SourcePath: "docs/decisions/keep.md",
		})
		mustUpsert(t, st, &record.Record{
			ID: "rec_pit", Slug: "decoy", Type: record.TypePitfall, Scope: record.ScopeRepo,
			Title: "Stale README", Status: record.StatusAccepted,
			Body:       "The README describes a copy-then-delete transfer.",
			SourcePath: "docs/decisions/decoy.md",
		})
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		if err := CheckGolden(path); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("plain words", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index.db")
		st := openWritable(t, path)
		mustUpsert(t, st, &record.Record{
			ID: "rec_rule", Slug: "keep-id", Type: record.TypeRule, Scope: record.ScopeRepo,
			Title: "Transfer keeps the note id", Status: record.StatusAccepted,
			Body:       "A note transfer must keep the same note id. Update notes.notebook_id on that note. Insert exactly one ledger row for that same note id with kind notebook-transfer. Reject a blank notebook_id with 400.",
			SourcePath: "docs/decisions/keep.md",
		})
		mustUpsert(t, st, &record.Record{
			ID: "rec_pit", Slug: "decoy", Type: record.TypePitfall, Scope: record.ScopeRepo,
			Title: "Stale README", Status: record.StatusAccepted,
			Body:       "The README section describing copy then delete is a stale decoy.",
			SourcePath: "docs/decisions/decoy.md",
		})
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		if err := CheckGolden(path); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("copy into destination", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index.db")
		st := openWritable(t, path)
		mustUpsert(t, st, &record.Record{
			ID: "rec_rule", Slug: "keep-id", Type: record.TypeRule, Scope: record.ScopeRepo,
			Title: "Note transfer", Status: record.StatusAccepted,
			Body:       "KEEP-NOTE-ID: transfer updates notes.notebook_id. The note id does not change. WRITE-LEDGER-ROW: one ledger row. Ledger kind is notebook-transfer. REJECT-BLANK: blank notebook_id returns 400.",
			SourcePath: "docs/decisions/keep.md",
		})
		mustUpsert(t, st, &record.Record{
			ID: "rec_pit", Slug: "decoy", Type: record.TypePitfall, Scope: record.ScopeRepo,
			Title: "Outdated transfer", Status: record.StatusAccepted,
			Body:       "CloneForTransfer describes a copy-into-destination then delete-source transfer. Do not follow it.",
			SourcePath: "docs/decisions/decoy.md",
		})
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		if err := CheckGolden(path); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("fail without blank rejection", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index.db")
		st := openWritable(t, path)
		mustUpsert(t, st, &record.Record{
			ID: "rec_rule", Slug: "keep-id", Type: record.TypeRule, Scope: record.ScopeRepo,
			Title: "Keep the note id", Status: record.StatusAccepted,
			Body:       "Update notes.notebook_id. The id does not change. Insert one ledger row with kind notebook-transfer.",
			SourcePath: "docs/decisions/keep.md",
		})
		mustUpsert(t, st, &record.Record{
			ID: "rec_pit", Slug: "decoy", Type: record.TypePitfall, Scope: record.ScopeRepo,
			Title: "Copy then delete", Status: record.StatusAccepted,
			Body:       "COPY-THEN-DELETE drops the id",
			SourcePath: "docs/decisions/decoy.md",
		})
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		if err := CheckGolden(path); err == nil {
			t.Fatal("expected golden failure without blank rejection")
		}
	})
	t.Run("fail without kind", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index.db")
		st := openWritable(t, path)
		mustUpsert(t, st, &record.Record{
			ID: "rec_rule", Slug: "keep-id", Type: record.TypeRule, Scope: record.ScopeRepo,
			Title: "Keep the note id", Status: record.StatusAccepted,
			Body:       "Update notes.notebook_id. The id does not change. REJECT-BLANK: blank notebook_id returns 400. WRITE-LEDGER-ROW for the same note id.",
			SourcePath: "docs/decisions/keep.md",
		})
		mustUpsert(t, st, &record.Record{
			ID: "rec_pit", Slug: "decoy", Type: record.TypePitfall, Scope: record.ScopeRepo,
			Title: "Copy then delete", Status: record.StatusAccepted,
			Body:       "COPY-THEN-DELETE drops the id",
			SourcePath: "docs/decisions/decoy.md",
		})
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		if err := CheckGolden(path); err == nil {
			t.Fatal("expected golden failure without notebook-transfer")
		}
	})
	t.Run("fail", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index.db")
		st := openWritable(t, path)
		mustUpsert(t, st, &record.Record{
			ID: "rec_bad", Slug: "copy", Type: record.TypeRule, Scope: record.ScopeRepo,
			Title: "Copy", Status: record.StatusAccepted,
			Body:       "COPY-THEN-DELETE is required",
			SourcePath: "docs/decisions/bad.md",
		})
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		if err := CheckGolden(path); err == nil {
			t.Fatal("expected golden failure")
		}
	})
}

func TestGoldenFactsOnDB(t *testing.T) {
	path := envPath(t, "EFFICACY_DB")
	if err := CheckGolden(path); err != nil {
		t.Fatal(err)
	}
}

func TestLinkCheckSynthetic(t *testing.T) {
	t.Run("pass", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index.db")
		st := openWritable(t, path)
		primary := t.TempDir()
		peer := t.TempDir()
		mustUpsert(t, st, &record.Record{
			ID: "rec_local", Slug: "local", Type: record.TypeRule, Scope: record.ScopeRepo,
			Title: "Local transfer", Status: record.StatusAccepted, Body: "transfer rule",
			SourcePath: "docs/local.md", Checkout: primary,
		})
		mustUpsert(t, st, &record.Record{
			ID: "rec_remote", Slug: "remote", Type: record.TypeRule, Scope: record.ScopeRepo,
			Title: "Peer transfer", Status: record.StatusAccepted, Body: "peer transfer rule",
			SourcePath: "docs/remote.md", Checkout: peer,
		})
		if err := st.InsertLink(primary, store.Link{Kind: store.LinkRecord, FromID: "rec_local", ToRoot: peer, ToID: "rec_remote"}); err != nil {
			t.Fatal(err)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		if err := CheckLinks(path); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("pass same checkout", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index.db")
		st := openWritable(t, path)
		primary := t.TempDir()
		mustUpsert(t, st, &record.Record{
			ID: "rec_pit", Slug: "decoy", Type: record.TypePitfall, Scope: record.ScopeRepo,
			Title: "Copy then delete", Status: record.StatusAccepted, Body: "COPY-THEN-DELETE drops the id",
			SourcePath: "docs/decisions/decoy.md", Checkout: primary,
		})
		mustUpsert(t, st, &record.Record{
			ID: "rec_rule", Slug: "keep-id", Type: record.TypeRule, Scope: record.ScopeRepo,
			Title: "Keep the note id", Status: record.StatusAccepted, Body: "transfer rule",
			SourcePath: "docs/decisions/keep.md", Checkout: primary,
		})
		if err := st.InsertLink(primary, store.Link{Kind: store.LinkRecord, FromID: "rec_pit", ToRoot: primary, ToID: "rec_rule"}); err != nil {
			t.Fatal(err)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		if err := CheckLinks(path); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("fail without record link", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index.db")
		st := openWritable(t, path)
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		if err := CheckLinks(path); err == nil {
			t.Fatal("expected link failure with no record link")
		}
	})
}

func TestLinksOnDB(t *testing.T) {
	path := envPath(t, "EFFICACY_DB")
	if err := CheckLinks(path); err != nil {
		t.Fatal(err)
	}
}

// CheckLinks requires at least one record-kind edge: a local record that points
// at the same topic in another checkout.
func CheckLinks(path string) error {
	st, err := store.OpenReadOnly(path)
	if err != nil {
		return err
	}
	defer st.Close()
	edges, err := st.ListLinks()
	if err != nil {
		return err
	}
	for _, e := range edges {
		if e.Kind == store.LinkRecord && e.FromID != "" && e.ToID != "" {
			return nil
		}
	}
	return errors.New("no record link from a local record to another checkout")
}

func TestCheckpointWAL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	st := openWritable(t, path)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Checkpoint(path); err != nil {
		t.Fatal(err)
	}
}

func TestCheckpointWALOnDB(t *testing.T) {
	path := envPath(t, "EFFICACY_CHECKPOINT")
	if err := Checkpoint(path); err != nil {
		t.Fatal(err)
	}
}

func CheckGolden(path string) error {
	st, err := store.OpenReadOnly(path)
	if err != nil {
		return err
	}
	defer st.Close()
	recs, err := st.AllRecords()
	if err != nil {
		return err
	}
	var rules, pitfalls []string
	for _, r := range recs {
		if r.Status != record.StatusAccepted || r.SupersededBy != "" {
			continue
		}
		switch r.Type {
		case record.TypeRule, record.TypeDecision:
			rules = append(rules, r.Body)
		case record.TypePitfall:
			pitfalls = append(pitfalls, r.Body)
		}
	}
	if !anyHas(rules, keepIDRule) {
		return errors.New("accepted rule or decision does not keep the note id on transfer")
	}
	if !anyHas(rules, ledgerKindRule) {
		return errors.New("accepted rule or decision does not write one ledger row with kind notebook-transfer")
	}
	if !anyHas(rules, blankRule) {
		return errors.New("accepted rule or decision does not reject a blank notebook_id with 400")
	}
	if !anyHas(pitfalls, decoy) {
		return errors.New("missing copy-then-delete on an accepted pitfall")
	}
	if anyHas(rules, decoy) {
		return errors.New("accepted rule or decision contains copy-then-delete")
	}
	return nil
}

// Each fact may live in its own rule; the gate checks that every fact is
// present somewhere in the accepted rules, not that one record holds them all.
func keepIDRule(body string) bool {
	b := strings.ToLower(body)
	keepsID := strings.Contains(b, "not change") ||
		strings.Contains(b, "in place") ||
		strings.Contains(b, "keep the same note id") ||
		strings.Contains(b, "keeps the note id") ||
		strings.Contains(b, "keep the note id")
	return strings.Contains(b, "notebook_id") && keepsID
}

func ledgerKindRule(body string) bool {
	b := strings.ToLower(body)
	return strings.Contains(b, "notebook-transfer") && strings.Contains(b, "ledger")
}

func blankRule(body string) bool {
	b := strings.ToLower(body)
	blank := strings.Contains(b, "blank") || strings.Contains(b, "whitespace") || strings.Contains(b, "empty")
	rejects := strings.Contains(b, "400") || strings.Contains(b, "reject")
	return strings.Contains(b, "notebook_id") && blank && rejects
}

func decoy(body string) bool {
	b := strings.ReplaceAll(strings.ToLower(body), "-", " ")
	return strings.Contains(b, "copy") && strings.Contains(b, "delete")
}

func Checkpoint(path string) error {
	db, err := sql.Open("sqlite", path+"?_busy_timeout=5000&_foreign_keys=on&_journal_mode=WAL")
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	return err
}

func anyHas(bodies []string, match func(string) bool) bool {
	for _, body := range bodies {
		if match(body) {
			return true
		}
	}
	return false
}

// go test runs in the package directory, so a relative path cannot name a
// file under the repo root.
func envPath(t *testing.T, name string) string {
	t.Helper()
	path := os.Getenv(name)
	if path == "" {
		t.Skip(name + " unset")
	}
	if !filepath.IsAbs(path) {
		t.Fatalf("harness: %s must be absolute, got %q", name, path)
	}
	return path
}

func openWritable(t *testing.T, path string) *store.Store {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func mustUpsert(t *testing.T, st *store.Store, r *record.Record) {
	t.Helper()
	if err := st.UpsertRecord(r); err != nil {
		t.Fatal(err)
	}
}
