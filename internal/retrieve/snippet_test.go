package retrieve

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/bwireman/archivist/internal/record"
)

func TestSnippetCentersOnLateTerm(t *testing.T) {
	body := strings.Repeat("á", 300) + " retrieve"
	got := Snippet(body, "retrieve")
	if !strings.HasPrefix(got, "...") {
		t.Fatalf("snippet %q", got)
	}
	if !strings.Contains(got, "retrieve") {
		t.Fatalf("missing term %q", got)
	}
	rest := strings.TrimPrefix(got, "...")
	idx := utf8.RuneCountInString(rest[:strings.Index(rest, "retrieve")])
	if idx != 80 {
		t.Fatalf("retrieve rune index %d in %q", idx, got)
	}
}

func TestCardSnippetShowsWholeShortRule(t *testing.T) {
	rule := &record.Record{Type: record.TypeRule, Body: "A blank  notebook_id\nreturns 400. The note stays unchanged."}
	if got := cardSnippet(rule, "window", "blank"); got != "A blank notebook_id returns 400. The note stays unchanged." {
		t.Fatalf("short rule: got %q", got)
	}
	long := &record.Record{Type: record.TypeRule, Body: strings.Repeat("x ", 400)}
	if got := cardSnippet(long, "window", "x"); got != "window" {
		t.Fatalf("long rule should keep the keyword snippet, got %q", got)
	}
	feature := &record.Record{Type: record.TypeFeature, Body: "short feature body"}
	if got := cardSnippet(feature, "", "feature"); got == "" {
		t.Fatal("feature fell back to empty snippet")
	}
}
