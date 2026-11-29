package retrieve

import (
	"context"
	"fmt"
	"os"

	"github.com/bwireman/archivist/internal/config"
	"github.com/bwireman/archivist/internal/embed"
	"github.com/bwireman/archivist/internal/record"
	"github.com/bwireman/archivist/internal/store"
)

// SearchLink is one followed edge on a search response.
// record and pin carry a search card. repo carries search cards in hits.
type SearchLink struct {
	Kind         string       `json:"kind"`
	FromID       string       `json:"from_id,omitempty"`
	Archive      string       `json:"archive,omitempty"`
	Record       *SearchCard  `json:"record,omitempty"`
	Hits         []SearchCard `json:"hits,omitempty"`
	Files        []SourceFile `json:"files,omitempty"`
	FilesOmitted bool         `json:"files_omitted,omitempty"`
	Missing      string       `json:"missing,omitempty"`
}

// GetLink is one edge attached to a record found in this checkout.
// record edges carry the full record. repo edges carry only the checkout.
type GetLink struct {
	Kind         string       `json:"kind"`
	FromID       string       `json:"from_id,omitempty"`
	Archive      string       `json:"archive,omitempty"`
	Record       *RecordCard  `json:"record,omitempty"`
	Files        []SourceFile `json:"files,omitempty"`
	FilesOmitted bool         `json:"files_omitted,omitempty"`
	Missing      string       `json:"missing,omitempty"`
}

type SearchEnvelope struct {
	Results any             `json:"results"`
	Code    []store.CodeHit `json:"code,omitempty"`
	Links   []SearchLink    `json:"links"`
}

// Envelope wraps ranked hits. links is never null.
func Envelope(results any, links []SearchLink) SearchEnvelope {
	if links == nil {
		links = []SearchLink{}
	}
	return SearchEnvelope{Results: results, Links: links}
}

// Follow loads this checkout's links and attaches the ones the ranked hits trigger.
// It does not merge those hits into results. A missing target is recorded on the
// link and does not fail the search. Linked checkouts are not searched for their own links.
func Follow(ctx context.Context, e *Engine, embedder embed.Embedder, opts Options, results []Result) ([]SearchLink, error) {
	if e == nil || e.Repo == nil {
		return []SearchLink{}, nil
	}
	edges, err := e.Repo.ListLinks()
	if err != nil {
		return nil, err
	}
	if len(edges) == 0 {
		return []SearchLink{}, nil
	}
	repoHits, err := repoHitIDs(e.Repo, results)
	if err != nil {
		return nil, err
	}
	opened := map[string]*store.Store{}
	defer func() {
		for _, db := range opened {
			_ = db.Close()
		}
	}()
	repoSearch := map[string]SearchLink{}
	budget := &sourceBudget{}
	out := []SearchLink{}
	for _, edge := range edges {
		if e.Checkout == "" && edge.Kind == store.LinkPin {
			continue
		}
		if e.Checkout != "" && (edge.FromCheckout == "" || !config.SameCheckout(edge.FromCheckout, e.Checkout)) {
			continue
		}
		switch edge.Kind {
		case store.LinkPin:
			link, err := withSearchSource(searchRecordLink(edge, opts.Query, opened), budget)
			if err != nil {
				return nil, err
			}
			out = append(out, link)
		case store.LinkRecord:
			if _, ok := repoHits[edge.FromID]; !ok {
				continue
			}
			link, err := withSearchSource(searchRecordLink(edge, opts.Query, opened), budget)
			if err != nil {
				return nil, err
			}
			out = append(out, link)
		case store.LinkRepo:
			if _, ok := repoHits[edge.FromID]; !ok {
				continue
			}
			link, err := withSearchSource(searchRepoLink(ctx, e, embedder, opts, edge, opened, repoSearch), budget)
			if err != nil {
				return nil, err
			}
			out = append(out, link)
		}
	}
	return out, nil
}

// RepoEngine is the search engine for one linked checkout.
func RepoEngine(parent *Engine, db *store.Store) *Engine {
	model := ""
	if parent != nil {
		model = parent.QueryModel
	}
	return &Engine{Repo: db, QueryModel: model}
}

// LinksForRecord lists record and repo edges whose from_id is rec.
// Pins are omitted. Repo edges do not run a search.
func LinksForRecord(repo *store.Store, rec *record.Record) ([]GetLink, error) {
	if repo == nil || rec == nil {
		return nil, nil
	}
	edges, err := repo.ListLinks()
	if err != nil {
		return nil, err
	}
	opened := map[string]*store.Store{}
	defer func() {
		for _, db := range opened {
			_ = db.Close()
		}
	}()
	budget := &sourceBudget{}
	out := []GetLink{}
	for _, edge := range edges {
		if edge.FromID != rec.ID {
			continue
		}
		switch edge.Kind {
		case store.LinkRepo:
			out = append(out, GetLink{Kind: edge.Kind, FromID: edge.FromID, Archive: edge.ToRoot})
		case store.LinkRecord:
			link, err := withGetSource(getRecordLink(edge, opened), budget)
			if err != nil {
				return nil, err
			}
			out = append(out, link)
		}
	}
	return out, nil
}

func repoHitIDs(repo *store.Store, results []Result) (map[string]struct{}, error) {
	ids := make([]string, 0, len(results))
	for _, r := range results {
		if r.Record == nil || r.Record.ID == "" {
			continue
		}
		ids = append(ids, r.Record.ID)
	}
	found, err := repo.GetRecordsByIDs(ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]struct{}, len(found))
	for id := range found {
		out[id] = struct{}{}
	}
	return out, nil
}

func searchRecordLink(edge store.Link, query string, opened map[string]*store.Store) SearchLink {
	link := SearchLink{Kind: edge.Kind, FromID: edge.FromID, Archive: edge.ToRoot}
	rec, err := recordIn(edge.ToRoot, edge.ToID, opened)
	if err != nil {
		link.Missing = err.Error()
		return link
	}
	cards := ProjectSearch([]Result{{Record: rec, Snippet: Snippet(rec.Body, query)}})
	link.Record = &cards[0]
	return link
}

func searchRepoLink(ctx context.Context, parent *Engine, embedder embed.Embedder, opts Options, edge store.Link, opened map[string]*store.Store, cache map[string]SearchLink) SearchLink {
	if prev, ok := cache[edge.ToRoot]; ok {
		prev.FromID = edge.FromID
		cache[edge.ToRoot] = prev
		return prev
	}
	link := SearchLink{Kind: edge.Kind, FromID: edge.FromID, Archive: edge.ToRoot}
	db, err := openLinked(edge.ToRoot, opened)
	if err != nil {
		link.Missing = err.Error()
		cache[edge.ToRoot] = link
		return link
	}
	hits, err := RepoEngine(parent, db).Search(ctx, embedder, opts)
	if err != nil {
		link.Missing = err.Error()
		cache[edge.ToRoot] = link
		return link
	}
	target, err := config.Canonical(edge.ToRoot)
	if err != nil {
		link.Missing = err.Error()
		cache[edge.ToRoot] = link
		return link
	}
	// A legacy checkout file is that checkout. The home database holds every
	// checkout, so a repo edge keeps only that checkout's rows. An empty
	// checkout is global or dev, not the linked repo.
	home := !legacyCheckoutDB(edge.ToRoot)
	kept := hits[:0]
	for _, hit := range hits {
		if hit.Record == nil {
			continue
		}
		if home && (hit.Record.Checkout == "" || !config.SameCheckout(hit.Record.Checkout, target)) {
			continue
		}
		kept = append(kept, hit)
	}
	link.Hits = ProjectSearch(kept)
	cache[edge.ToRoot] = link
	return link
}

func getRecordLink(edge store.Link, opened map[string]*store.Store) GetLink {
	link := GetLink{Kind: edge.Kind, FromID: edge.FromID, Archive: edge.ToRoot}
	rec, err := recordIn(edge.ToRoot, edge.ToID, opened)
	if err != nil {
		link.Missing = err.Error()
		return link
	}
	card := ProjectRecord(rec)
	link.Record = &card
	return link
}

func recordIn(root, id string, opened map[string]*store.Store) (*record.Record, error) {
	db, err := openLinked(root, opened)
	if err != nil {
		return nil, err
	}
	rec, ok, err := db.GetRecordByID(id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("record links: record %s not found", id)
	}
	return rec, nil
}

func withSearchSource(link SearchLink, budget *sourceBudget) (SearchLink, error) {
	files, omitted, err := takeSource(link.Archive, sourcePatterns(link), budget)
	if err != nil {
		if os.IsNotExist(err) {
			if link.Missing == "" {
				link.Missing = err.Error()
			}
			return link, nil
		}
		return SearchLink{}, err
	}
	link.Files = files
	link.FilesOmitted = omitted
	return link, nil
}

func withGetSource(link GetLink, budget *sourceBudget) (GetLink, error) {
	var patterns []string
	if link.Record != nil {
		patterns = link.Record.AppliesTo
	}
	files, omitted, err := takeSource(link.Archive, patterns, budget)
	if err != nil {
		if os.IsNotExist(err) {
			if link.Missing == "" {
				link.Missing = err.Error()
			}
			return link, nil
		}
		return GetLink{}, err
	}
	link.Files = files
	link.FilesOmitted = omitted
	return link, nil
}

func sourcePatterns(link SearchLink) []string {
	if link.Kind == store.LinkRepo {
		seen := map[string]struct{}{}
		var patterns []string
		for _, hit := range link.Hits {
			for _, pattern := range hit.AppliesTo {
				if _, ok := seen[pattern]; ok {
					continue
				}
				seen[pattern] = struct{}{}
				patterns = append(patterns, pattern)
			}
		}
		return patterns
	}
	if link.Record == nil {
		return nil
	}
	return link.Record.AppliesTo
}

func takeSource(root string, patterns []string, budget *sourceBudget) ([]SourceFile, bool, error) {
	if len(patterns) == 0 {
		return nil, false, nil
	}
	if budget.remain() == 0 {
		return nil, true, nil
	}
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if !info.IsDir() {
		return nil, false, nil
	}
	return readSource(root, patterns, budget)
}

func legacyCheckoutDB(root string) bool {
	info, err := os.Stat(config.LegacyIndexPath(root))
	return err == nil && !info.IsDir()
}

func openLinked(root string, opened map[string]*store.Store) (*store.Store, error) {
	if db, ok := opened[root]; ok {
		return db, nil
	}
	path := config.LegacyIndexPath(root)
	if !legacyCheckoutDB(root) {
		path = config.StorePath(root)
	}
	db, err := store.OpenReadOnly(path)
	if err != nil {
		return nil, err
	}
	opened[root] = db
	return db, nil
}
