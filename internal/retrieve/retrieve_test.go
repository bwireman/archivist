package retrieve_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bwireman/archivist/internal/config"
	"github.com/bwireman/archivist/internal/record"
	"github.com/bwireman/archivist/internal/retrieve"
	"github.com/bwireman/archivist/internal/store"
)

type fixedEmbedder struct {
	vec []float32
}

func (f fixedEmbedder) Embed(_ context.Context, _ string) ([]float32, error) {
	return f.vec, nil
}

func TestSearchSnippetUsesStemmedPassage(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	pad := strings.Repeat("alpha ", 80)
	rec := &record.Record{
		ID: "rec_stem", Slug: "stem", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Plain title", Status: record.StatusAccepted,
		Body:       pad + "the decision stands in the archive. " + pad,
		SourcePath: "docs/decisions/stem.md",
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	results, err := (&retrieve.Engine{Repo: st}).Search(context.Background(), nil, retrieve.Options{
		Query: "decisions",
		TopK:  5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || !strings.Contains(results[0].Snippet, "the decision stands") {
		t.Fatalf("snippet = %+v", results)
	}
}

func TestSearchFiltersByType(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	rule := &record.Record{
		ID: "rec_rule", Slug: "sanitize", Type: record.TypeRule, Scope: record.ScopeRepo,
		Title: "Sanitize MATCH", Status: record.StatusAccepted, Body: "fts sanitize",
		SourcePath: "docs/global-decisions/sanitize.md",
	}
	dec := &record.Record{
		ID: "rec_dec", Slug: "sqlite", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Use sqlite", Status: record.StatusAccepted, Body: "fts sanitize backup",
		SourcePath: "docs/decisions/sqlite.md",
	}
	if err := st.UpsertRecord(rule); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertRecord(dec); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRecordVector(rule.ID, "test", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRecordVector(dec.ID, "test", []float32{0.9, 0.1}); err != nil {
		t.Fatal(err)
	}

	engine := &retrieve.Engine{Repo: st}
	results, err := engine.Search(context.Background(), fixedEmbedder{vec: []float32{1, 0}}, retrieve.Options{
		Query: "sanitize",
		Type:  record.TypeRule,
		TopK:  5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Record.ID != rule.ID {
		t.Fatalf("filtered results: %+v", results)
	}
}

func TestSearchReturnsEveryScope(t *testing.T) {
	repo, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	// Three slugs, so overlayWins does not collapse them.
	records := []*record.Record{
		{
			ID: "rec_alpha", Slug: "alpha", Type: record.TypeDecision, Scope: record.ScopeRepo,
			Title: "Alpha", Status: record.StatusAccepted, Body: "zqxscope", SourcePath: "docs/decisions/alpha.md",
		},
		{
			ID: "rec_beta", Slug: "beta", Type: record.TypeDecision, Scope: record.ScopeGlobal,
			Title: "Beta", Status: record.StatusAccepted, Body: "zqxscope", SourcePath: "global/beta.md",
		},
		{
			ID: "rec_gamma", Slug: "gamma", Type: record.TypeDecision, Scope: record.ScopeDev,
			Title: "Gamma", Status: record.StatusAccepted, Body: "zqxscope", SourcePath: "user/gamma.md",
		},
	}
	for _, rec := range records {
		if err := repo.UpsertRecord(rec); err != nil {
			t.Fatal(err)
		}
	}

	results, err := (&retrieve.Engine{Repo: repo}).Search(
		context.Background(), nil, retrieve.Options{Query: "zqxscope", TopK: 10})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range results {
		got[r.Record.ID] = true
	}
	for _, id := range []string{"rec_alpha", "rec_beta", "rec_gamma"} {
		if !got[id] {
			t.Fatalf("missing %s in %+v", id, results)
		}
	}
}

func TestSearchOverlayPrefersRepoScope(t *testing.T) {
	repo, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	repoRec := &record.Record{
		ID: "rec_repo", Slug: "billing", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Repo billing", Status: record.StatusAccepted, Body: "billing policy",
		SourcePath: "docs/decisions/billing.md",
	}
	globalRec := &record.Record{
		ID: "rec_global", Slug: "billing", Type: record.TypeDecision, Scope: record.ScopeGlobal,
		Title: "Global billing", Status: record.StatusAccepted, Body: "billing policy",
		SourcePath: "global/billing.md",
	}
	if err := repo.UpsertRecord(repoRec); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertRecord(globalRec); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetRecordVector(repoRec.ID, "test", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetRecordVector(globalRec.ID, "test", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}

	engine := &retrieve.Engine{Repo: repo}
	results, err := engine.Search(context.Background(), fixedEmbedder{vec: []float32{1, 0}}, retrieve.Options{
		Query: "billing",
		TopK:  5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Record.ID != repoRec.ID {
		t.Fatalf("overlay results: %+v", results)
	}
}

// The scope overlay collapses same-topic records. Records of different types
// that happen to slugify the same are different topics and must both survive.
func TestSearchKeepsSameSlugAcrossTypes(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	feature := &record.Record{
		ID: "rec_feature", Slug: "archive-export", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "Archive export", Status: record.StatusAccepted, Body: "how export works",
		SourcePath: "docs/decisions/archive-export-feature.md",
	}
	rule := &record.Record{
		ID: "rec_rule", Slug: "archive-export", Type: record.TypeRule, Scope: record.ScopeRepo,
		Title: "Archive export", Status: record.StatusAccepted, Body: "never hand-edit export",
		SourcePath: "docs/decisions/archive-export-rule.md",
	}
	for _, rec := range []*record.Record{feature, rule} {
		if err := st.UpsertRecord(rec); err != nil {
			t.Fatal(err)
		}
	}

	engine := &retrieve.Engine{Repo: st}
	results, err := engine.Search(context.Background(), nil, retrieve.Options{Query: "export", TopK: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("both types should survive the overlay, got %+v", results)
	}
}

func TestSearchAnyTermOnlyBoostsVectorHits(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	boosted := &record.Record{
		ID: "rec_boosted", Slug: "review", Type: record.TypeRule, Scope: record.ScopeRepo,
		Title: "Review every commit", Status: record.StatusAccepted, Body: "review the diff",
		SourcePath: "docs/decisions/review.md",
	}
	plain := &record.Record{
		ID: "rec_plain", Slug: "plain", Type: record.TypeRule, Scope: record.ScopeRepo,
		Title: "Unrelated close vector", Status: record.StatusAccepted, Body: "nothing shared",
		SourcePath: "docs/decisions/plain.md",
	}
	noise := &record.Record{
		ID: "rec_noise", Slug: "noise", Type: record.TypeRule, Scope: record.ScopeRepo,
		Title: "Commit noise", Status: record.StatusAccepted, Body: "commit appears here",
		SourcePath: "docs/decisions/noise.md",
	}
	for _, rec := range []*record.Record{boosted, plain, noise} {
		if err := st.UpsertRecord(rec); err != nil {
			t.Fatal(err)
		}
	}
	// {1,3} against query {1,0} is about 0.32, under the floor.
	vecs := map[string][]float32{
		boosted.ID: {0.9, 0.1},
		plain.ID:   {1, 0},
		noise.ID:   {1, 3},
	}
	for id, vec := range vecs {
		if err := st.SetRecordVector(id, "test", vec); err != nil {
			t.Fatal(err)
		}
	}

	engine := &retrieve.Engine{Repo: st}
	query := "review commit subagent"
	results, err := engine.Search(context.Background(), fixedEmbedder{vec: []float32{1, 0}}, retrieve.Options{Query: query, TopK: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].Record.ID != boosted.ID || results[0].Source != "hybrid" || results[1].Record.ID != plain.ID {
		t.Fatalf("any-term should boost the vector hit and drop the weak one: %+v", results)
	}

	// boosted has 2 of 3 terms (a keyword hit); noise has 1 (any-term only).
	keywordOnly, err := engine.Search(context.Background(), nil, retrieve.Options{Query: query, TopK: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(keywordOnly) != 1 || keywordOnly[0].Record.ID != boosted.ID {
		t.Fatalf("keyword-only should keep the 2-of-3 hit and drop any-term noise: %+v", keywordOnly)
	}
}

func TestSearchDropsWeakVectorOnlyAndRetired(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	hybrid := &record.Record{
		ID: "rec_hybrid", Slug: "alpha", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "Alpha feature", Status: record.StatusAccepted, Body: "alpha term",
		SourcePath: "docs/global-decisions/alpha.md",
	}
	weak := &record.Record{
		ID: "rec_weak", Slug: "weak", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "Unrelated weak", Status: record.StatusAccepted, Body: "nothing shared",
		SourcePath: "docs/global-decisions/weak.md",
	}
	strong := &record.Record{
		ID: "rec_strong", Slug: "strong", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "Unrelated strong", Status: record.StatusAccepted, Body: "nothing shared either",
		SourcePath: "docs/global-decisions/strong.md",
	}
	retired := &record.Record{
		ID: "rec_old", Slug: "old-alpha", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Old alpha", Status: record.StatusSuperseded, Body: "alpha term retired",
		SourcePath: "docs/global-decisions/old-alpha.md",
	}
	for _, rec := range []*record.Record{hybrid, weak, strong, retired} {
		if err := st.UpsertRecord(rec); err != nil {
			t.Fatal(err)
		}
	}
	// {1,3} against query {1,0} is about 0.32, under the floor. {1,0} is 1.
	vecs := map[string][]float32{
		hybrid.ID:  {1, 3},
		weak.ID:    {1, 3},
		strong.ID:  {1, 0},
		retired.ID: {1, 0},
	}
	for id, vec := range vecs {
		if err := st.SetRecordVector(id, "test", vec); err != nil {
			t.Fatal(err)
		}
	}

	engine := &retrieve.Engine{Repo: st}
	results, err := engine.Search(context.Background(), fixedEmbedder{vec: []float32{1, 0}}, retrieve.Options{
		Query: "alpha",
		TopK:  10,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range results {
		got[r.Record.ID] = r.Source
	}
	if got[hybrid.ID] != "hybrid" || got[strong.ID] != "vector" || len(got) != 2 {
		t.Fatalf("results: %+v", results)
	}

	onlyOld, err := engine.Search(context.Background(), nil, retrieve.Options{
		Query:  "alpha",
		Status: record.StatusSuperseded,
		TopK:   10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(onlyOld) != 1 || onlyOld[0].Record.ID != retired.ID {
		t.Fatalf("status filter: %+v", onlyOld)
	}

	if _, err := engine.Search(context.Background(), nil, retrieve.Options{Query: "alpha", Status: "nope"}); err == nil {
		t.Fatal("expected invalid status")
	}
}

func TestSearchExtraKeepsSameSlug(t *testing.T) {
	repo, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	primary := &record.Record{
		ID: "rec_primary", Slug: "shared-slug", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Sharedslug primary", Status: record.StatusAccepted, Body: "sharedslug token",
		SourcePath: "docs/decisions/shared-slug.md",
	}
	other := &record.Record{
		ID: "rec_extra", Slug: "shared-slug", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Sharedslug extra", Status: record.StatusAccepted, Body: "sharedslug token",
		SourcePath: "docs/decisions/shared-slug.md",
	}
	if err := repo.UpsertRecord(primary); err != nil {
		t.Fatal(err)
	}
	other.Checkout = "/other"
	if err := repo.UpsertRecord(other); err != nil {
		t.Fatal(err)
	}
	beforeRepo, _ := repo.RecordCount()
	engine := &retrieve.Engine{Repo: repo}
	results, err := engine.Search(context.Background(), nil, retrieve.Options{Query: "sharedslug", TopK: 10})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range results {
		got[r.Record.ID] = r.Record.Checkout
	}
	if got["rec_primary"] != "" || got["rec_extra"] != "/other" {
		t.Fatalf("checkouts %+v results %+v", got, results)
	}
	cards := retrieve.ProjectSearch(results)
	for _, card := range cards {
		if card.Archive != "" {
			t.Fatalf("card archive %+v", card)
		}
	}
	empty := retrieve.ProjectSearch([]retrieve.Result{{
		Record: &record.Record{
			ID: "rec_1", Slug: "one", Type: record.TypeFeature, Scope: record.ScopeGlobal,
			Title: "Card", Status: record.StatusAccepted,
		},
		Source: retrieve.SourceHybrid,
	}})
	if empty[0].Archive != "" {
		t.Fatal("empty archive should stay unset")
	}
	afterRepo, _ := repo.RecordCount()
	if beforeRepo != afterRepo {
		t.Fatalf("count changed %d -> %d", beforeRepo, afterRepo)
	}
}

func TestSearchOverlayCollapsesCheckoutAlias(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, row := range []struct {
		id, checkout string
	}{
		{"rec_real", real},
		{"rec_alias", alias},
	} {
		if err := st.UpsertRecord(&record.Record{
			ID: row.id, Slug: "billing", Type: record.TypeDecision, Scope: record.ScopeRepo,
			Title: "Billing", Status: record.StatusAccepted, Body: "billing policy",
			SourcePath: "docs/" + row.id + ".md", Checkout: row.checkout,
		}); err != nil {
			t.Fatal(err)
		}
	}
	results, err := (&retrieve.Engine{Repo: st}).Search(context.Background(), nil, retrieve.Options{Query: "billing", TopK: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Record.Slug != "billing" {
		t.Fatalf("alias overlay %+v", results)
	}
	if results[0].Record.ID != "rec_real" && results[0].Record.ID != "rec_alias" {
		t.Fatalf("winner %+v", results[0].Record)
	}
}

func TestExtraArchiveSortsAfterWeakerCheckoutHit(t *testing.T) {
	repo, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	extra, err := store.Open(filepath.Join(t.TempDir(), "extra.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	first := &record.Record{
		ID: "rec_first", Slug: "first", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "First zqxband", Status: record.StatusAccepted, Body: "alpha",
		SourcePath: "docs/decisions/first.md",
	}
	second := &record.Record{
		ID: "rec_second", Slug: "second", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Second", Status: record.StatusAccepted, Body: "zqxband",
		SourcePath: "docs/decisions/second.md",
	}
	outside := &record.Record{
		ID: "rec_outside", Slug: "outside", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Outside zqxband", Status: record.StatusAccepted, Body: "only here",
		SourcePath: "docs/decisions/outside.md",
	}
	if err := repo.UpsertRecord(first); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertRecord(second); err != nil {
		t.Fatal(err)
	}
	if err := extra.UpsertRecord(outside); err != nil {
		t.Fatal(err)
	}
	results, err := (&retrieve.Engine{Repo: repo}).Search(
		context.Background(), nil, retrieve.Options{Query: "zqxband", TopK: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("other database should stay out: %+v", results)
	}
}

func TestEqualRRFSortsByCosine(t *testing.T) {
	repo, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	high := &record.Record{
		ID: "rec_z", Slug: "high", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "High zqxequal", Status: record.StatusAccepted, Body: "zqxequal",
		SourcePath: "docs/decisions/high.md",
	}
	low := &record.Record{
		ID: "rec_a", Slug: "low", Type: record.TypeDecision, Scope: record.ScopeGlobal,
		Title: "Low zqxequal", Status: record.StatusAccepted, Body: "zqxequal",
		SourcePath: "global/low.md",
	}
	if err := repo.UpsertRecord(high); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertRecord(low); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetRecordVector(high.ID, "test", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetRecordVector(low.ID, "test", []float32{0.6, 0.8}); err != nil {
		t.Fatal(err)
	}
	results, err := (&retrieve.Engine{Repo: repo}).Search(
		context.Background(), fixedEmbedder{vec: []float32{1, 0}}, retrieve.Options{Query: "zqxequal", TopK: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].Record.ID != high.ID || results[0].Cosine <= results[1].Cosine {
		t.Fatalf("cosine tie-break: %+v", results)
	}
}

type recordingEmbedder struct {
	got string
	vec []float32
}

func (r *recordingEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	r.got = text
	if r.vec == nil {
		return []float32{1, 0}, nil
	}
	return r.vec, nil
}

func TestSearchEmbedsQwenQueryPrefix(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rec := &record.Record{
		ID: "rec_q", Slug: "q", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "Hybrid", Status: record.StatusAccepted, Body: "hybrid search",
		SourcePath: "docs/global-decisions/q.md",
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	emb := &recordingEmbedder{}
	if _, err := (&retrieve.Engine{Repo: st, QueryModel: "qwen3-embedding:8b"}).Search(
		context.Background(), emb, retrieve.Options{Query: "hybrid", TopK: 5}); err != nil {
		t.Fatal(err)
	}
	if emb.got != retrieve.QueryText("qwen3-embedding:8b", "hybrid") {
		t.Fatalf("prefixed query %q", emb.got)
	}
	emb.got = ""
	if _, err := (&retrieve.Engine{Repo: st}).Search(
		context.Background(), emb, retrieve.Options{Query: "hybrid", TopK: 5}); err != nil {
		t.Fatal(err)
	}
	if emb.got != "hybrid" {
		t.Fatalf("raw query %q", emb.got)
	}
}

func TestSearchOmitsVectorOnlyWrongModel(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	queryVec := []float32{1, 0}
	kept := &record.Record{
		ID: "rec_kept", Slug: "kept", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "Kept", Status: record.StatusAccepted, Body: "unrelated kept",
		SourcePath: "docs/global-decisions/kept.md",
	}
	other := &record.Record{
		ID: "rec_other", Slug: "other", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "Other", Status: record.StatusAccepted, Body: "unrelated other",
		SourcePath: "docs/global-decisions/other.md",
	}
	if err := st.UpsertRecord(kept); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertRecord(other); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRecordVector(kept.ID, "qwen3-embedding:8b", queryVec); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRecordVector(other.ID, "other", queryVec); err != nil {
		t.Fatal(err)
	}
	before, err := st.QueueDepth()
	if err != nil {
		t.Fatal(err)
	}
	results, err := (&retrieve.Engine{Repo: st, QueryModel: "qwen3-embedding:8b"}).Search(
		context.Background(), fixedEmbedder{vec: queryVec}, retrieve.Options{Query: "zqxnomatch", TopK: 10})
	if err != nil {
		t.Fatal(err)
	}
	after, err := st.QueueDepth()
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("search changed queue %d -> %d", before, after)
	}
	if len(results) != 1 || results[0].Record.ID != kept.ID || results[0].Source != retrieve.SourceVector {
		t.Fatalf("results %+v", results)
	}
}

func TestSearchWrongDimStaysKeywordSource(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "repo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rec := &record.Record{
		ID: "rec_dim", Slug: "dim", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "Alpha term", Status: record.StatusAccepted, Body: "alpha term",
		SourcePath: "docs/global-decisions/dim.md",
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRecordVector(rec.ID, "qwen3-embedding:8b", []float32{1, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	results, err := (&retrieve.Engine{Repo: st, QueryModel: "qwen3-embedding:8b"}).Search(
		context.Background(), fixedEmbedder{vec: []float32{1, 0}}, retrieve.Options{Query: "alpha", TopK: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Source != retrieve.SourceFTS {
		t.Fatalf("results %+v", results)
	}
}

func TestLinkSourceSkipsIgnored(t *testing.T) {
	// symlink-escapes-checkout
	primary := t.TempDir()
	peer := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.go"), []byte("package outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(peer, ".gitignore"), []byte("secret.go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(peer, "keep.go"), []byte("package keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(peer, "secret.go"), []byte("package secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(peer, "pic.png"), []byte("not-text"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.go"), filepath.Join(peer, "escape.go")); err != nil {
		t.Fatal(err)
	}
	repo := openSourceDB(t)
	mustSeed(t, repo, &record.Record{
		ID: "rec_local", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "local", Slug: "local", Status: record.StatusAccepted,
		Body: "local", SourcePath: "docs/local.md", Checkout: primary,
	})
	mustSeed(t, repo, &record.Record{
		ID: "rec_remote", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "remote", Slug: "remote", Status: record.StatusAccepted,
		Body: "remote", SourcePath: "docs/remote.md", Checkout: peer,
		AppliesTo: []string{"*.go", "*.png"},
	})
	if err := repo.InsertLink(primary, store.Link{Kind: store.LinkPin, ToRoot: peer, ToID: "rec_remote"}); err != nil {
		t.Fatal(err)
	}
	got, err := retrieve.Follow(context.Background(), &retrieve.Engine{Repo: repo, Checkout: primary}, nil, retrieve.Options{Query: "remote"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Files) != 1 || got[0].Files[0].Path != "keep.go" || !strings.Contains(got[0].Files[0].Text, "package keep") {
		t.Fatalf("files %#v", got)
	}
	blob, _ := json.Marshal(got[0])
	if strings.Contains(string(blob), "package secret") || strings.Contains(string(blob), "package outside") || strings.Contains(string(blob), "not-text") {
		t.Fatalf("skipped file leaked %s", blob)
	}
}

func TestLinkSourceCap(t *testing.T) {
	primary := t.TempDir()
	peer := t.TempDir()
	for _, name := range []string{"a.go", "b.go", "c.go", "d.go", "e.go"} {
		if err := os.WriteFile(filepath.Join(peer, name), []byte("package "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	repo := openSourceDB(t)
	mustSeed(t, repo, &record.Record{
		ID: "rec_remote", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "remote", Slug: "remote", Status: record.StatusAccepted,
		Body: "remote", SourcePath: "docs/remote.md", Checkout: peer,
		AppliesTo: []string{"*.go"},
	})
	if err := repo.InsertLink(primary, store.Link{Kind: store.LinkPin, ToRoot: peer, ToID: "rec_remote"}); err != nil {
		t.Fatal(err)
	}
	got, err := retrieve.Follow(context.Background(), &retrieve.Engine{Repo: repo, Checkout: primary}, nil, retrieve.Options{Query: "remote"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Files) != 4 || !got[0].FilesOmitted {
		t.Fatalf("cap %#v", got)
	}
	blob, _ := json.Marshal(got[0])
	if !strings.Contains(string(blob), "files_omitted") {
		t.Fatalf("files_omitted missing %s", blob)
	}
}

func TestGetRecordLinkSource(t *testing.T) {
	// get-record-link-source
	primary := t.TempDir()
	peer := t.TempDir()
	if err := os.WriteFile(filepath.Join(peer, "keep.go"), []byte("package keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo := openSourceDB(t)
	mustSeed(t, repo, &record.Record{
		ID: "rec_local", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "local", Slug: "local", Status: record.StatusAccepted,
		Body: "local", SourcePath: "docs/local.md", Checkout: primary,
	})
	mustSeed(t, repo, &record.Record{
		ID: "rec_remote", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "remote", Slug: "remote", Status: record.StatusAccepted,
		Body: "remote", SourcePath: "docs/remote.md", Checkout: peer,
		AppliesTo: []string{"keep.go"},
	})
	if err := repo.InsertLink(primary, store.Link{Kind: store.LinkRecord, FromID: "rec_local", ToRoot: peer, ToID: "rec_remote"}); err != nil {
		t.Fatal(err)
	}
	if err := repo.InsertLink(primary, store.Link{Kind: store.LinkRepo, FromID: "rec_local", ToRoot: peer}); err != nil {
		t.Fatal(err)
	}
	links, err := retrieve.LinksForRecord(repo, &record.Record{ID: "rec_local"})
	if err != nil {
		t.Fatal(err)
	}
	var recordLink, repoLink *retrieve.GetLink
	for i := range links {
		switch links[i].Kind {
		case store.LinkRecord:
			recordLink = &links[i]
		case store.LinkRepo:
			repoLink = &links[i]
		}
	}
	if recordLink == nil || len(recordLink.Files) != 1 || !strings.Contains(recordLink.Files[0].Text, "package keep") {
		t.Fatalf("record link %#v", recordLink)
	}
	if repoLink == nil || len(repoLink.Files) != 0 {
		t.Fatalf("repo link %#v", repoLink)
	}
}

func TestSearchCodeOmitsMissingTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rec := &record.Record{
		ID: "rec_keep", Slug: "keep", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Keep the seal", Status: record.StatusAccepted, Body: "sealjar token",
		SourcePath: "docs/decisions/keep.md",
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP TABLE file_vectors`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP TABLE file_embed_queue`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := store.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	results, code, err := (&retrieve.Engine{Repo: ro, Checkout: "/checkout", QueryModel: "fixed"}).SearchWithCode(
		context.Background(), fixedEmbedder{vec: []float32{1, 0}}, retrieve.Options{Query: "sealjar", TopK: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || len(code) != 0 {
		t.Fatalf("results %+v code %+v", results, code)
	}
	has, err := ro.HasFileVectorTable()
	if err != nil || has {
		t.Fatalf("table created has=%v err=%v", has, err)
	}
}

func TestSearchCodeNeighborStaysOutOfResults(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const checkout = "/checkout"
	if err := st.ReplaceFileMap(store.FileRecord{
		Checkout: checkout, Path: "pantry/jar/jar.go", ContentHash: "h", IndexedAt: time.Now().UTC(),
	}, []store.Symbol{{
		Name: "Seal", Kind: "function_declaration", Line: 5, Exported: true, DocLine: "Seal closes a jar.",
	}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.SetFileVector(checkout, "pantry/jar/jar.go", "fixed", "h", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetFileVector("/other", "other.go", "fixed", "h", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetFileVector(checkout, "far.go", "fixed", "h", []float32{0, 1}); err != nil {
		t.Fatal(err)
	}
	rec := &record.Record{
		ID: "rec_keep", Slug: "keep", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Keep the seal", Status: record.StatusAccepted, Body: "sealjar token",
		SourcePath: "docs/decisions/keep.md", Checkout: checkout,
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
	results, code, err := (&retrieve.Engine{Repo: st, Checkout: checkout, QueryModel: "fixed"}).SearchWithCode(
		context.Background(), fixedEmbedder{vec: []float32{1, 0}}, retrieve.Options{Query: "sealjar", TopK: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Record.ID != "rec_keep" {
		t.Fatalf("results %+v", results)
	}
	if len(code) != 1 || code[0].Path != "pantry/jar/jar.go" {
		t.Fatalf("code %+v", code)
	}
}

func TestSearchCodeMatchesCheckoutAlias(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	canon, err := config.Canonical(real)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetFileVector(canon, "jar.go", "fixed", "h", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	_, code, err := (&retrieve.Engine{Repo: st, Checkout: link, QueryModel: "fixed"}).SearchWithCode(
		context.Background(), fixedEmbedder{vec: []float32{1, 0}}, retrieve.Options{Query: "jar", TopK: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 1 || code[0].Path != "jar.go" {
		t.Fatalf("code %+v", code)
	}
	if err := st.SetFileVector(link, "lid.go", "fixed", "h", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	_, code, err = (&retrieve.Engine{Repo: st, Checkout: canon, QueryModel: "fixed"}).SearchWithCode(
		context.Background(), fixedEmbedder{vec: []float32{1, 0}}, retrieve.Options{Query: "lid", TopK: 5})
	if err != nil {
		t.Fatal(err)
	}
	var sawLid bool
	for _, hit := range code {
		if hit.Path == "lid.go" {
			sawLid = true
		}
	}
	if !sawLid {
		t.Fatalf("canonical search missed symlink row: %+v", code)
	}
}

func openSourceDB(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func mustSeed(t *testing.T, db *store.Store, rec *record.Record) {
	t.Helper()
	if err := db.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
}
