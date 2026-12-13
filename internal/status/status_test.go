package status

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bwireman/archivist/internal/config"
	"github.com/bwireman/archivist/internal/store"
)

func TestCollectNilStore(t *testing.T) {
	rep, err := Collect(context.Background(), nil, config.Default(), "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.RecordCount != 0 || len(rep.Repos) != 0 || rep.Version != "" {
		t.Fatalf("%+v", rep)
	}
}

func TestWriteAndWireFormats(t *testing.T) {
	when := time.Date(2026, 12, 13, 15, 4, 5, 0, time.UTC)
	rep := Report{
		Version:       "v1",
		EmbedderOK:    false,
		EmbedderError: "connection refused",
		RecordCount:   2,
		QueueDepth:    1,
		MissingVectors: []store.EmbedGap{{
			ID: "rec_a", Title: "Alpha", Archive: "/tmp/a",
		}},
		EmbedGiveups:     []store.EmbedGap{{ID: "rec_b", Title: "Beta"}},
		FileEmbedGiveups: []store.FileGiveup{{Path: "orphan.go", Error: "boom"}},
		Repos: []Repo{{
			Root:        "/repo",
			RecordCount: 2,
			FileCount:   3,
			IndexedAt:   when,
			HasIndexed:  true,
			Reindex:     "Run `archivist index` to rebuild it.",
			FileEmbedGiveups: []store.FileGiveup{{
				Path: "kept.go", Error: "nope",
			}},
		}, {
			Root: "/empty",
		}},
	}
	var buf bytes.Buffer
	rep.Write(&buf)
	text := buf.String()
	for _, line := range []string{
		"Embeddings (Ollama): unavailable - connection refused",
		"No vector: rec_a Alpha",
		"  /tmp/a",
		"Embed gave up: rec_b Beta",
		"File embed gave up: orphan.go boom",
		"/repo",
		"Records: 2, code files: 3",
		"Last indexed: 2026-12-13 15:04:05 UTC",
		"File embed gave up: kept.go nope",
		"Run `archivist index` to rebuild it.",
		"/empty",
	} {
		if !strings.Contains(text, line) {
			t.Errorf("missing %q\n%s", line, text)
		}
	}
	if strings.Contains(text, "/empty\nLast indexed") || strings.Contains(strings.Split(text, "/empty")[1], "Last indexed") {
		t.Fatalf("empty repo printed an index time:\n%s", text)
	}
	orphan := strings.Index(text, "File embed gave up: orphan.go boom")
	repo := strings.Index(text, "/repo\n")
	kept := strings.Index(text, "File embed gave up: kept.go nope")
	if orphan < 0 || repo < 0 || kept < 0 || orphan > repo || repo > kept {
		t.Fatalf("giveups out of order:\n%s", text)
	}

	cli := rep.CLI().(wireReport)
	mcpRep := rep.MCP().(wireReport)
	if cli.Repos[0].LastIndexedAt != "2026-12-13 15:04:05 UTC" {
		t.Fatalf("cli time %q", cli.Repos[0].LastIndexedAt)
	}
	if mcpRep.Repos[0].LastIndexedAt != when.Format(time.RFC3339) {
		t.Fatalf("mcp time %q", mcpRep.Repos[0].LastIndexedAt)
	}
	if cli.Repos[1].LastIndexedAt != "" || mcpRep.Repos[1].LastIndexedAt != "" {
		t.Fatal("unindexed repo has a timestamp")
	}
	if cli.EmbedderOK || cli.EmbedderError != "connection refused" {
		t.Fatalf("cli embedder %+v", cli)
	}
}

func TestSplitGiveupsAndCounts(t *testing.T) {
	repos := []Repo{{Root: "/repo"}, {Root: "/other"}}
	files := []store.FileGiveup{
		{Checkout: "/repo", Path: "a.go", Error: "a"},
		{Checkout: "", Path: "loose.go", Error: "b"},
		{Checkout: "/elsewhere", Path: "c.go", Error: "c"},
	}
	got, rest := splitGiveups(repos, files)
	if len(got[0].FileEmbedGiveups) != 1 || got[0].FileEmbedGiveups[0].Path != "a.go" {
		t.Fatalf("repo giveups %+v", got[0].FileEmbedGiveups)
	}
	if len(got[1].FileEmbedGiveups) != 0 {
		t.Fatalf("other repo %+v", got[1].FileEmbedGiveups)
	}
	if len(rest) != 2 || rest[0].Path != "loose.go" || rest[1].Path != "c.go" {
		t.Fatalf("rest %+v", rest)
	}
	fresh := []Repo{{Root: "/repo"}, {Root: "/other"}}
	same, rest := splitGiveups(fresh, nil)
	if rest != nil || len(same[0].FileEmbedGiveups) != 0 {
		t.Fatalf("empty files rest=%v giveups=%v", rest, same[0].FileEmbedGiveups)
	}
	counts := map[string]int{"": 9, "/repo": 2, "/other": 1}
	if n := sumSameCheckout(counts, "/repo"); n != 2 {
		t.Fatalf("count %d", n)
	}
}
