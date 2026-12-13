// Package status reports archive health for every registered checkout.
package status

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/bwireman/archivist/internal/config"
	"github.com/bwireman/archivist/internal/embed"
	"github.com/bwireman/archivist/internal/index"
	"github.com/bwireman/archivist/internal/store"
	"github.com/bwireman/archivist/internal/version"
)

const cliIndexedLayout = "2006-01-02 15:04:05 UTC"

// Report is the archive status. Repos is every registered checkout.
// RecordCount, the embed queue, and record embed gaps are for the one database.
type Report struct {
	Version          string
	EmbedderOK       bool
	EmbedderError    string
	RecordCount      int
	QueueDepth       int
	MissingVectors   []store.EmbedGap
	EmbedGiveups     []store.EmbedGap
	FileEmbedGiveups []store.FileGiveup
	Repos            []Repo
}

type Repo struct {
	Root             string
	RecordCount      int
	FileCount        int
	IndexedAt        time.Time
	HasIndexed       bool
	Reindex          string
	FileEmbedGiveups []store.FileGiveup
}

type wireReport struct {
	Version          string             `json:"version"`
	EmbedderOK       bool               `json:"embedder_ok"`
	EmbedderError    string             `json:"embedder_error,omitempty"`
	RecordCount      int                `json:"record_count"`
	QueueDepth       int                `json:"queue_depth"`
	MissingVectors   []store.EmbedGap   `json:"missing_vectors"`
	EmbedGiveups     []store.EmbedGap   `json:"embed_giveups"`
	FileEmbedGiveups []store.FileGiveup `json:"file_embed_giveups,omitempty"`
	Repos            []wireRepo         `json:"repos"`
}

type wireRepo struct {
	Root             string             `json:"root"`
	RecordCount      int                `json:"record_count"`
	FileCount        int                `json:"file_count"`
	LastIndexedAt    string             `json:"last_indexed_at,omitempty"`
	Reindex          string             `json:"reindex,omitempty"`
	FileEmbedGiveups []store.FileGiveup `json:"file_embed_giveups,omitempty"`
}

// Collect reads the one database. process is the checkout this command was
// started for. The home meta timestamp and the pre-checkout code map are
// used only for that checkout, and only when it has no files of its own.
func Collect(ctx context.Context, db *store.Store, cfg *config.Config, process string) (Report, error) {
	var rep Report
	if db == nil {
		return rep, nil
	}
	if process != "" {
		canon, err := config.Canonical(process)
		if err != nil {
			return rep, err
		}
		process = canon
	}
	health := embed.CheckHealth(ctx, cfg)
	recCount, err := db.RecordCount()
	if err != nil {
		return rep, err
	}
	queue, err := db.EmbedWorkDepth()
	if err != nil {
		return rep, err
	}
	missing, giveups, err := store.AppendEmbedGaps(db, "", []store.EmbedGap{}, []store.EmbedGap{})
	if err != nil {
		return rep, err
	}
	files, err := db.FileEmbedGiveups()
	if err != nil {
		return rep, err
	}
	listed, err := db.ListCheckouts()
	if err != nil {
		return rep, err
	}
	recordCounts, err := db.RecordCountsByCheckout()
	if err != nil {
		return rep, err
	}
	fileCounts, err := db.FileCountsByCheckout()
	if err != nil {
		return rep, err
	}
	repos := make([]Repo, 0, len(listed))
	for _, path := range listed {
		repo, err := oneRepo(db, path, process != "" && config.SameCheckout(path, process), recordCounts, fileCounts)
		if err != nil {
			return rep, err
		}
		repos = append(repos, repo)
	}
	repos, rest := splitGiveups(repos, files)
	rep = Report{
		Version:          version.Version,
		EmbedderOK:       health.EmbedderOK,
		EmbedderError:    health.EmbedderError,
		RecordCount:      recCount,
		QueueDepth:       queue,
		MissingVectors:   missing,
		EmbedGiveups:     giveups,
		FileEmbedGiveups: rest,
		Repos:            repos,
	}
	return rep, nil
}

func oneRepo(db *store.Store, path string, legacy bool, records, files map[string]int) (Repo, error) {
	repo := Repo{Root: path, RecordCount: sumSameCheckout(records, path), FileCount: sumSameCheckout(files, path)}
	spell, err := db.CodeMapCheckout(path)
	if err != nil {
		return repo, err
	}
	when, ok, err := db.CheckoutLastIndexedAt(spell)
	if err != nil {
		return repo, err
	}
	// Home meta belongs to rows left at checkout "" and only when this
	// checkout has no files under any spelling.
	if !ok && legacy && repo.FileCount == 0 {
		when, ok, err = db.CheckoutIndexedAt(path)
		if err != nil {
			return repo, err
		}
	}
	if ok {
		repo.IndexedAt = when
		repo.HasIndexed = true
	}
	repo.Reindex, err = index.ReindexPromptFor(db, path, legacy)
	return repo, err
}

func sumSameCheckout(counts map[string]int, path string) int {
	n := 0
	for key, count := range counts {
		if key != "" && config.SameCheckout(key, path) {
			n += count
		}
	}
	return n
}

func splitGiveups(repos []Repo, files []store.FileGiveup) ([]Repo, []store.FileGiveup) {
	if len(files) == 0 {
		return repos, nil
	}
	used := make([]bool, len(files))
	for i := range repos {
		var mine []store.FileGiveup
		for j, g := range files {
			if g.Checkout != "" && config.SameCheckout(g.Checkout, repos[i].Root) {
				mine = append(mine, g)
				used[j] = true
			}
		}
		repos[i].FileEmbedGiveups = mine
	}
	var rest []store.FileGiveup
	for j, g := range files {
		if !used[j] {
			rest = append(rest, g)
		}
	}
	return repos, rest
}

// CLI is the JSON shape for `archivist status --json`.
func (r Report) CLI() any { return r.wire(cliIndexedLayout) }

// MCP is the JSON shape for the status tool. Timestamps are RFC3339.
func (r Report) MCP() any { return r.wire(time.RFC3339) }

func (r Report) wire(layout string) wireReport {
	repos := make([]wireRepo, 0, len(r.Repos))
	for _, repo := range r.Repos {
		w := wireRepo{
			Root:             repo.Root,
			RecordCount:      repo.RecordCount,
			FileCount:        repo.FileCount,
			Reindex:          repo.Reindex,
			FileEmbedGiveups: repo.FileEmbedGiveups,
		}
		if repo.HasIndexed {
			w.LastIndexedAt = repo.IndexedAt.UTC().Format(layout)
		}
		repos = append(repos, w)
	}
	return wireReport{
		Version:          r.Version,
		EmbedderOK:       r.EmbedderOK,
		EmbedderError:    r.EmbedderError,
		RecordCount:      r.RecordCount,
		QueueDepth:       r.QueueDepth,
		MissingVectors:   r.MissingVectors,
		EmbedGiveups:     r.EmbedGiveups,
		FileEmbedGiveups: r.FileEmbedGiveups,
		Repos:            repos,
	}
}

// Write prints the human status. Each registered checkout follows the shared totals.
func (r Report) Write(w io.Writer) {
	fmt.Fprintf(w, "Version: %s\n", r.Version)
	fmt.Fprintf(w, "Embeddings (Ollama): ")
	if r.EmbedderOK {
		fmt.Fprintln(w, "ok")
	} else {
		fmt.Fprintln(w, "unavailable -", r.EmbedderError)
	}
	fmt.Fprintf(w, "Records: %d\n", r.RecordCount)
	fmt.Fprintf(w, "Embed queue: %d\n", r.QueueDepth)
	for _, g := range r.MissingVectors {
		fmt.Fprintf(w, "No vector: %s %s\n", g.ID, g.Title)
		if g.Archive != "" {
			fmt.Fprintf(w, "  %s\n", g.Archive)
		}
	}
	for _, g := range r.EmbedGiveups {
		fmt.Fprintf(w, "Embed gave up: %s %s\n", g.ID, g.Title)
		if g.Archive != "" {
			fmt.Fprintf(w, "  %s\n", g.Archive)
		}
	}
	for _, g := range r.FileEmbedGiveups {
		writeFileGiveup(w, g)
	}
	for _, repo := range r.Repos {
		fmt.Fprintln(w)
		fmt.Fprintln(w, repo.Root)
		fmt.Fprintf(w, "Records: %d, code files: %d\n", repo.RecordCount, repo.FileCount)
		if repo.HasIndexed {
			fmt.Fprintf(w, "Last indexed: %s\n", repo.IndexedAt.UTC().Format(cliIndexedLayout))
		}
		for _, g := range repo.FileEmbedGiveups {
			writeFileGiveup(w, g)
		}
		if repo.Reindex != "" {
			fmt.Fprintln(w, repo.Reindex)
		}
	}
}

func writeFileGiveup(w io.Writer, g store.FileGiveup) {
	fmt.Fprintf(w, "File embed gave up: %s %s\n", g.Path, g.Error)
}
