package record

import (
	"strings"
	"testing"
)

func TestParseAndSerialize(t *testing.T) {
	raw := `---
id: rec_test123
type: rule
scope: repo
status: accepted
title: Never call billing from handlers
severity: must-not
applies_to: ["internal/http/**"]
tags: [billing, http]
---

## Context
Why.

## Decision
Don't.
`
	r, err := ParseFile("docs/decisions/001-billing.md", raw, ScopeRepo)
	if err != nil {
		t.Fatal(err)
	}
	if r.Type != TypeRule {
		t.Fatalf("type: %s", r.Type)
	}
	if r.Severity != SeverityMustNot {
		t.Fatalf("severity: %s", r.Severity)
	}
	if len(r.AppliesTo) != 1 {
		t.Fatalf("applies_to: %v", r.AppliesTo)
	}
	out := Serialize(r)
	if !strings.Contains(out, "severity: must-not") {
		t.Fatalf("serialize missing severity: %s", out)
	}
}

func TestMatchesPaths(t *testing.T) {
	r := &Record{
		Type:      TypeRule,
		AppliesTo: []string{"internal/http/**"},
	}
	if !r.MatchesPaths([]string{"internal/http/server.go"}) {
		t.Fatal("expected match")
	}
	if r.MatchesPaths([]string{"pkg/foo.go"}) {
		t.Fatal("expected no match")
	}
}

func TestValidateFeatureType(t *testing.T) {
	r := &Record{Type: TypeFeature, Scope: ScopeGlobal, Title: "Embed queue", Slug: "embed-queue"}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	r.Type = "unknown"
	if err := r.Validate(); err == nil {
		t.Fatal("expected invalid type")
	}
}

func TestIndexOrderCoversKnownTypes(t *testing.T) {
	known := []Type{TypeDecision, TypeRule, TypeFeature, TypeGuide, TypeMap, TypePitfall}
	seen := map[Type]bool{}
	for _, typ := range IndexOrder {
		if !ValidType(typ) {
			t.Fatalf("IndexOrder has invalid type %s", typ)
		}
		seen[typ] = true
	}
	for _, typ := range known {
		if !seen[typ] {
			t.Fatalf("IndexOrder missing %s", typ)
		}
	}
}

func TestInferScopeFromPath(t *testing.T) {
	if InferScopeFromPath("user/note.md") != ScopeDev {
		t.Fatal("user")
	}
	if InferScopeFromPath("global/note.md") != ScopeGlobal {
		t.Fatal("home global")
	}
	// Configurable in-repo directories are ambiguous; the importer supplies
	// the scope for the tree it walked.
	if InferScopeFromPath("docs/global-decisions/note.md") != "" {
		t.Fatal("in-repo global")
	}
	if InferScopeFromPath("docs/decisions/note.md") != "" {
		t.Fatal("in-repo repo")
	}
}

func TestSerializeRoundTripKeepsQuotedTitleAndTrailingSpace(t *testing.T) {
	r := &Record{
		ID: "rec_q", Type: TypeDecision, Scope: ScopeRepo, Status: StatusAccepted,
		Title: `say "hi": now`, Body: "Why. \n",
		Tags: []string{"a:b"}, SourcePath: "docs/decisions/quoted.md", Slug: "quoted",
	}
	out := Serialize(r)
	if !strings.HasSuffix(out, "Why.\n") {
		t.Fatalf("body lost its trailing newline:\n%s", out)
	}
	parsed, err := ParseFile(r.SourcePath, out, ScopeRepo)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Title != r.Title {
		t.Fatalf("title %q", parsed.Title)
	}
	if parsed.Body != "Why." {
		t.Fatalf("body %q", parsed.Body)
	}
	if len(parsed.Tags) != 1 || parsed.Tags[0] != "a:b" {
		t.Fatalf("tags %v", parsed.Tags)
	}
}

func TestTitleFromBodyAndFrontMatterID(t *testing.T) {
	heading := "---\ntype: decision\n---\n\n# Pick storage\n\nBecause.\n"
	r, err := ParseFile("docs/decisions/pick.md", heading, ScopeRepo)
	if err != nil {
		t.Fatal(err)
	}
	if r.Title != "Pick storage" {
		t.Fatalf("title %q", r.Title)
	}
	if HasFrontMatterID(heading) {
		t.Fatal("heading file has no id")
	}
	if !HasFrontMatterID("---\nid: rec_1\ntype: decision\ntitle: T\n---\n\nbody\n") {
		t.Fatal("expected id")
	}
	if HasFrontMatterID("no front matter") {
		t.Fatal("plain text has no id")
	}

	long := strings.Repeat("a", 90)
	bare := "---\ntype: pitfall\n---\n\n" + long + "\n"
	r, err = ParseFile("docs/decisions/long.md", bare, ScopeRepo)
	if err != nil {
		t.Fatal(err)
	}
	if r.Title != long[:80]+"..." {
		t.Fatalf("truncated title %q", r.Title)
	}

	empty := "---\ntype: guide\n---\n\n"
	r, err = ParseFile("docs/decisions/empty.md", empty, ScopeRepo)
	if err != nil {
		t.Fatal(err)
	}
	if r.Title != "Untitled" {
		t.Fatalf("title %q", r.Title)
	}

	_, err = ParseFile("docs/decisions/bad.md", "---\ntype: decision\n", ScopeRepo)
	if err == nil || !strings.Contains(err.Error(), "unclosed front matter") {
		t.Fatalf("err %v", err)
	}
}

func TestValidateRejectsBadFields(t *testing.T) {
	base := Record{Type: TypeRule, Scope: ScopeRepo, Title: "T", Slug: "t", Severity: SeverityMust}
	cases := []struct {
		name string
		edit func(*Record)
		want string
	}{
		{"type", func(r *Record) { r.Type = "" }, "type is required"},
		{"scope", func(r *Record) { r.Scope = "" }, "scope is required"},
		{"bad scope", func(r *Record) { r.Scope = "team" }, "invalid scope"},
		{"bad status", func(r *Record) { r.Status = "nope" }, "invalid status"},
		{"bad severity", func(r *Record) { r.Severity = "sometimes" }, "invalid severity"},
		{"title", func(r *Record) { r.Title = "" }, "title is required"},
		{"slug", func(r *Record) { r.Slug = "" }, "slug is required"},
	}
	for _, tc := range cases {
		r := base
		tc.edit(&r)
		err := r.Validate()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v", tc.name, err)
		}
	}
	ok := base
	ok.Status = ""
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	if ok.Status != StatusAccepted {
		t.Fatalf("empty status became %q", ok.Status)
	}
}

func TestParseFileUsesFallbackScope(t *testing.T) {
	raw := "---\nid: rec_1\ntype: decision\ntitle: Pick one\n---\n\nbody\n"
	r, err := ParseFile("docs/team-adr/pick-one.md", raw, ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	if r.Scope != ScopeGlobal {
		t.Fatalf("scope: %s", r.Scope)
	}

	// Front matter still wins over the walked directory.
	withScope := "---\nid: rec_2\ntype: decision\nscope: repo\ntitle: Pick two\n---\n\nbody\n"
	r, err = ParseFile("docs/team-adr/pick-two.md", withScope, ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	if r.Scope != ScopeRepo {
		t.Fatalf("front-matter scope: %s", r.Scope)
	}
}
