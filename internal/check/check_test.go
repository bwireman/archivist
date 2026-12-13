package check

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/bwireman/archivist/internal/record"
	"github.com/bwireman/archivist/internal/retrieve"
	"github.com/bwireman/archivist/internal/store"
)

func TestStrictViolationOnlyOnAppliesTo(t *testing.T) {
	st := openStore(t)
	mustRule(t, st, &record.Record{
		ID: "rec_must_store", Slug: "fts-sanitize", Type: record.TypeRule, Scope: record.ScopeRepo,
		Title: "Never pass unsanitized text to FTS5 MATCH", Status: record.StatusAccepted,
		Severity: record.SeverityMust, Body: "Sanitize MATCH input before search.",
		SourcePath: "docs/global-decisions/fts-sanitize.md", AppliesTo: []string{"internal/store/**"},
	})
	mustRule(t, st, &record.Record{
		ID: "rec_should_mcp", Slug: "mcp-stdio", Type: record.TypeRule, Scope: record.ScopeRepo,
		Title: "MCP is stdio only", Status: record.StatusAccepted,
		Severity: record.SeverityShould, Body: "Do not add HTTP MCP.",
		SourcePath: "docs/global-decisions/mcp-stdio.md", AppliesTo: []string{"internal/mcp/**"},
	})

	engine := &retrieve.Engine{Repo: st}
	ctx := context.Background()

	semantic, err := Run(ctx, engine, nil, Options{
		Description: "Sanitize MATCH input before search",
		Paths:       []string{"internal/mcp/server.go"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if semantic.HasViolation {
		t.Fatal("semantic-only must-rule hit must not set HasViolation")
	}
	if len(semantic.Matches) == 0 {
		t.Fatal("expected semantic match for the FTS rule")
	}

	glob, err := Run(ctx, engine, nil, Options{
		Paths: []string{"internal/store/fts.go"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !glob.HasViolation {
		t.Fatal("applies_to match of a must rule should set HasViolation")
	}
	if len(glob.Matches) != 1 || glob.Matches[0].Reason != ReasonAppliesTo {
		t.Fatalf("glob matches: %+v", glob.Matches)
	}

	advisory, err := Run(ctx, engine, nil, Options{
		Paths: []string{"internal/mcp/server.go"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if advisory.HasViolation {
		t.Fatal("should-severity glob match must not set HasViolation")
	}
}

func TestCheckSkipsRetiredRules(t *testing.T) {
	st := openStore(t)
	mustRule(t, st, &record.Record{
		ID: "rec_old_must", Slug: "old-must", Type: record.TypeRule, Scope: record.ScopeRepo,
		Title: "Retired must", Status: record.StatusSuperseded,
		Severity: record.SeverityMust, Body: "retiredphrase unique",
		SourcePath: "docs/global-decisions/old-must.md", AppliesTo: []string{"internal/store/**"},
	})
	engine := &retrieve.Engine{Repo: st}
	glob, err := Run(context.Background(), engine, nil, Options{Paths: []string{"internal/store/fts.go"}})
	if err != nil {
		t.Fatal(err)
	}
	if glob.HasViolation || len(glob.Matches) != 0 {
		t.Fatalf("retired applies_to should not match: %+v", glob)
	}
	semantic, err := Run(context.Background(), engine, nil, Options{Description: "retiredphrase unique"})
	if err != nil {
		t.Fatal(err)
	}
	if len(semantic.Matches) != 0 {
		t.Fatalf("retired semantic hit: %+v", semantic.Matches)
	}
}

func TestPathsFromDiffSkipsDevNullAndReadsGitHeader(t *testing.T) {
	diff := "" +
		"diff --git a/internal/store/old.go b/internal/store/old.go\n" +
		"deleted file mode 100644\n" +
		"--- a/internal/store/old.go\n" +
		"+++ /dev/null\n" +
		"diff --git a/internal/cmd/remember.go b/internal/cmd/remember.go\n" +
		"--- a/internal/cmd/remember.go\n" +
		"+++ b/internal/cmd/remember.go\n" +
		"@@ -1 +1 @@\n" +
		"-old\n" +
		"+new\n" +
		"diff --git a/docs/old.md b/docs/new.md\n" +
		"--- a/docs/old.md\n" +
		"+++ b/docs/new.md\n"

	got := pathsFromDiff(diff)
	want := map[string]bool{
		"internal/store/old.go":    true,
		"internal/cmd/remember.go": true,
		"docs/old.md":              true,
		"docs/new.md":              true,
	}
	if len(got) != len(want) {
		t.Fatalf("paths %v", got)
	}
	for _, p := range got {
		if !want[p] {
			t.Fatalf("unexpected path %q in %v", p, got)
		}
		if p == "/dev/null" || p == "dev/null" {
			t.Fatal("dev/null should not be a path")
		}
	}
}

func TestRelatedFeatureAndDecisionByAppliesTo(t *testing.T) {
	st := openStore(t)
	mustRule(t, st, &record.Record{
		ID: "rec_feat", Slug: "hybrid-search", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "Hybrid search", Status: record.StatusAccepted,
		Body: "search", SourcePath: "docs/features/hybrid-search.md",
		AppliesTo: []string{"internal/retrieve/**"},
	})
	mustRule(t, st, &record.Record{
		ID: "rec_dec", Slug: "vector-floor", Type: record.TypeDecision, Scope: record.ScopeRepo,
		Title: "Vector floor", Status: record.StatusAccepted,
		Body: "floor", SourcePath: "docs/decisions/vector-floor.md",
		AppliesTo: []string{"internal/retrieve/**"},
	})
	mustRule(t, st, &record.Record{
		ID: "rec_retired_feat", Slug: "old-feature", Type: record.TypeFeature, Scope: record.ScopeRepo,
		Title: "Retired feature", Status: record.StatusSuperseded,
		Body: "old", SourcePath: "docs/features/old.md",
		AppliesTo: []string{"internal/retrieve/**"},
	})

	engine := &retrieve.Engine{Repo: st}
	res, err := Run(context.Background(), engine, nil, Options{
		Paths: []string{"internal/retrieve/retrieve.go"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Matches) != 0 {
		t.Fatalf("related records must not appear in Matches: %+v", res.Matches)
	}
	if res.HasViolation {
		t.Fatal("Related must not set HasViolation")
	}
	if len(res.Related) != 2 {
		t.Fatalf("Related: %+v", res.Related)
	}
	for _, m := range res.Related {
		if m.Reason != ReasonRelated {
			t.Fatalf("reason %q", m.Reason)
		}
	}

	empty, err := Run(context.Background(), engine, nil, Options{
		Paths: []string{"pkg/unrelated/foo.go"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Related) != 0 {
		t.Fatalf("expected no related: %+v", empty.Related)
	}
}

func TestPathsFromDiffUnquotesSpacesAndOctal(t *testing.T) {
	diff := "" +
		"diff --git \"a/internal/my file.go\" \"b/internal/my file.go\"\n" +
		"--- \"a/internal/my file.go\"\n" +
		"+++ \"b/internal/my file.go\"\n" +
		"diff --git \"a/docs/old name.md\" \"b/docs/new name.md\"\n" +
		"--- \"a/docs/old name.md\"\n" +
		"+++ \"b/docs/new name.md\"\n" +
		"diff --git \"a/caf\\303\\251.go\" \"b/caf\\303\\251.go\"\n" +
		"--- \"a/caf\\303\\251.go\"\n" +
		"+++ \"b/caf\\303\\251.go\"\n" +
		"diff --git \"a/say \\\"hi\\\".go\" \"b/say \\\"hi\\\".go\"\n" +
		"--- \"a/not closed\n"

	got := pathsFromDiff(diff)
	want := map[string]bool{
		"internal/my file.go": true,
		"docs/old name.md":    true,
		"docs/new name.md":    true,
		"café.go":             true,
		`say "hi".go`:         true,
	}
	if len(got) != len(want) {
		t.Fatalf("paths %q", got)
	}
	for _, p := range got {
		if !want[p] {
			t.Fatalf("unexpected path %q in %q", p, got)
		}
	}
}

func TestSplitPathList(t *testing.T) {
	got := SplitPathList("internal/store/fts.go, internal/mcp/server.go\ninternal/check/check.go")
	if len(got) != 3 {
		t.Fatalf("got %v", got)
	}
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func mustRule(t *testing.T, st *store.Store, rec *record.Record) {
	t.Helper()
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
}
