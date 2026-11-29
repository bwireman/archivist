// Package index walks a checkout into the code map and commit tables.
package index

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bwireman/archivist/internal/codemap"
	"github.com/bwireman/archivist/internal/config"
	"github.com/bwireman/archivist/internal/gitindex"
	"github.com/bwireman/archivist/internal/glob"
	"github.com/bwireman/archivist/internal/store"
)

type Indexer struct {
	RepoRoot string
	Cfg      *config.Config
	Store    *store.Store
	Checkout string

	progress Progress
	ignore   *gitindex.Ignore
	remap    bool
}

func (idx *Indexer) Index(ctx context.Context, scopePath string) (Progress, error) {
	resolved, err := config.Canonical(idx.RepoRoot)
	if err != nil {
		return idx.progress, err
	}
	idx.RepoRoot = resolved
	if idx.Checkout != "" {
		checkout, err := config.Canonical(idx.Checkout)
		if err != nil {
			return idx.progress, err
		}
		idx.Checkout = checkout
	}

	root := idx.RepoRoot
	if scopePath != "" {
		root = filepath.Join(idx.RepoRoot, scopePath)
	}

	idx.progress = Progress{}

	ignore, err := gitindex.LoadGitignore(idx.RepoRoot)
	if err != nil {
		return idx.progress, err
	}
	idx.ignore = ignore
	idx.remap, err = idx.needsCodemapRemap()
	if err != nil {
		return idx.progress, err
	}

	seenRepo := make(map[string]struct{})
	err = idx.walkFiles(root, func(rel, abs string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		seenRepo[rel] = struct{}{}
		return idx.indexPath(rel, abs)
	})
	if err != nil {
		return idx.progress, err
	}

	if err := idx.pruneFiles(seenRepo, scopePath); err != nil {
		return idx.progress, err
	}
	if err := idx.indexGit(ctx); err != nil {
		return idx.progress, err
	}

	now := time.Now().UTC()
	if idx.Checkout == "" {
		if err := idx.Store.StampIndexed(now); err != nil {
			return idx.progress, err
		}
		if scopePath == "" {
			if err := idx.Store.SetMeta(store.MetaCodemapVersion, strconv.Itoa(codemap.Version)); err != nil {
				return idx.progress, err
			}
		}
	} else {
		stamp := now.UTC().Format(time.RFC3339)
		if err := idx.Store.SetCheckoutMeta(idx.Checkout, store.MetaLastIndexedAt, stamp); err != nil {
			return idx.progress, err
		}
		if scopePath == "" {
			if err := idx.Store.SetCheckoutMeta(idx.Checkout, store.MetaCodemapVersion, strconv.Itoa(codemap.Version)); err != nil {
				return idx.progress, err
			}
		}
	}
	return idx.progress, nil
}

func (idx *Indexer) isRecordFile(rel string) bool {
	if config.IsUserGlobalPath(rel) || config.IsHomeGlobalPath(rel) {
		return true
	}
	if idx.Cfg == nil {
		return false
	}
	if config.PathUnder(rel, idx.Cfg.Records.Repo) {
		return true
	}
	return idx.Cfg.Records.GlobalInRepo() && config.PathUnder(rel, idx.Cfg.Records.Global)
}

func (idx *Indexer) indexPath(rel, abs string) error {
	if idx.Store == nil || idx.isRecordFile(rel) {
		return nil
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return err
	}
	if codemap.IsBinary(data) {
		return idx.Store.DeleteFile(idx.Checkout, rel)
	}
	hash := fileHash(data)

	existing, ok, err := idx.Store.GetFile(idx.Checkout, rel)
	if err != nil {
		return err
	}
	if ok && existing.ContentHash == hash && !idx.remap {
		return idx.queueFileEmbed(rel)
	}

	result, err := codemap.Extract(rel, string(data))
	if err != nil {
		return err
	}
	if err := idx.Store.ReplaceFileMap(store.FileRecord{
		Checkout:    idx.Checkout,
		Path:        rel,
		ContentHash: hash,
		PackageName: result.PackageName,
		IndexedAt:   time.Now().UTC(),
	}, result.Symbols, result.Edges); err != nil {
		return err
	}
	idx.progress.FilesIndexed++
	return idx.queueFileEmbed(rel)
}

func (idx *Indexer) queueFileEmbed(rel string) error {
	syms, err := idx.Store.SymbolsForFile(idx.Checkout, rel)
	if err != nil {
		return err
	}
	text := FileEmbedText(rel, syms)
	if text == "" {
		return idx.Store.DropFileEmbed(idx.Checkout, rel)
	}
	hash := FileEmbedHash(text)
	have, ok, err := idx.Store.FileVectorHash(idx.Checkout, rel)
	if err != nil {
		return err
	}
	if ok && have == hash {
		return idx.Store.DropFileQueueItem(idx.Checkout, rel)
	}
	return idx.Store.EnqueueFileEmbed(idx.Checkout, rel, hash)
}

// commitHistoryLimit is how many recent commits the code map keeps.
// Older rows are deleted so map search does not keep history that fell
// out of the window. Tests lower it.
var commitHistoryLimit = 500

func (idx *Indexer) indexGit(ctx context.Context) error {
	if !gitindex.IsGitRepo(idx.RepoRoot) {
		return nil
	}
	limit := commitHistoryLimit
	if limit <= 0 {
		limit = 500
	}
	commits, err := gitindex.ListCommits(idx.RepoRoot, limit)
	if err != nil {
		return err
	}
	known, err := idx.Store.CommitHashes(idx.Checkout)
	if err != nil {
		return err
	}
	keep := make([]string, 0, len(commits))
	for _, c := range commits {
		if err := ctx.Err(); err != nil {
			return err
		}
		keep = append(keep, c.Hash)
		if _, ok := known[c.Hash]; ok {
			continue
		}
		if err := idx.Store.UpsertCommit(store.CommitRecord{
			Checkout:   idx.Checkout,
			Hash:       c.Hash,
			Subject:    c.Subject,
			Body:       c.Body,
			Author:     c.Author,
			AuthoredAt: c.AuthoredAt,
			IndexedAt:  time.Now().UTC(),
		}); err != nil {
			return err
		}
		idx.progress.CommitsNew++
		known[c.Hash] = struct{}{}
	}
	return idx.Store.DeleteCommitsExcept(idx.Checkout, keep)
}

func (idx *Indexer) walkFiles(root string, fn func(rel, abs string) error) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if idx.shouldSkipDir(path) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(idx.RepoRoot, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if idx.shouldSkipRepoFile(rel) {
			return nil
		}
		return fn(rel, path)
	})
}

func (idx *Indexer) shouldSkipDir(path string) bool {
	base := filepath.Base(path)
	if base == ".git" || base == config.DefaultDataDir {
		return true
	}
	rel, err := filepath.Rel(idx.RepoRoot, path)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	if idx.isExportPath(rel) {
		return true
	}
	return idx.gitignored(rel, true)
}

func (idx *Indexer) shouldSkipFile(rel string) bool {
	rel = filepath.ToSlash(rel)
	if filepath.Base(rel) == ".gitkeep" {
		return true
	}
	if idx.isExportPath(rel) {
		return true
	}
	ext := strings.ToLower(filepath.Ext(rel))
	if binaryExts[ext] {
		return true
	}
	if idx.Cfg != nil {
		return glob.MatchAnyPattern(rel, idx.Cfg.Index.SkipGlobs)
	}
	return false
}

func (idx *Indexer) shouldSkipRepoFile(rel string) bool {
	if idx.shouldSkipFile(rel) {
		return true
	}
	return idx.gitignored(rel, false)
}

func (idx *Indexer) gitignored(rel string, isDir bool) bool {
	return idx.ignore != nil && idx.ignore.Match(rel, isDir)
}

func (idx *Indexer) needsCodemapRemap() (bool, error) {
	if idx.Store == nil {
		return false, nil
	}
	var raw string
	var ok bool
	var err error
	if idx.Checkout == "" {
		raw, ok, err = idx.Store.GetMeta(store.MetaCodemapVersion)
	} else {
		raw, ok, err = idx.Store.GetCheckoutMeta(idx.Checkout, store.MetaCodemapVersion)
	}
	if err != nil {
		return false, err
	}
	if !ok {
		return true, nil
	}
	have, err := strconv.Atoi(raw)
	if err != nil {
		return true, nil
	}
	return have != codemap.Version, nil
}

func (idx *Indexer) isExportPath(rel string) bool {
	rel = filepath.ToSlash(rel)
	dir := config.DefaultArchiveDir
	if idx.Cfg != nil && idx.Cfg.Records.Export != "" {
		dir = idx.Cfg.Records.Export
	}
	return config.PathUnder(rel, dir)
}

var binaryExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".ico": true,
	".zip": true, ".tar": true, ".gz": true, ".pdf": true, ".woff": true, ".woff2": true,
	".exe": true, ".so": true, ".dylib": true, ".dll": true, ".wasm": true,
}

func (idx *Indexer) pruneFiles(seen map[string]struct{}, scopePath string) error {
	if err := idx.pruneCheckout(idx.Checkout, seen, scopePath); err != nil {
		return err
	}
	if idx.Checkout == "" {
		return nil
	}
	keys, err := idx.Store.StoredCheckoutKeys()
	if err != nil {
		return err
	}
	for _, key := range keys {
		if key == idx.Checkout || !config.SameCheckout(key, idx.Checkout) {
			continue
		}
		if err := idx.pruneCheckout(key, nil, ""); err != nil {
			return err
		}
		if err := idx.Store.DeleteCommitsExcept(key, nil); err != nil {
			return err
		}
		if err := idx.Store.DeleteCheckoutMeta(key); err != nil {
			return err
		}
	}
	return nil
}

func (idx *Indexer) pruneCheckout(checkout string, seen map[string]struct{}, scopePath string) error {
	paths, err := idx.Store.AllFilePaths(checkout)
	if err != nil {
		return err
	}
	for _, p := range paths {
		if !pathInScope(p, scopePath) {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		if err := idx.Store.DeleteFile(checkout, p); err != nil {
			return err
		}
		idx.progress.FilesRemoved++
	}
	return nil
}

func pathInScope(path, scope string) bool {
	scope = filepath.ToSlash(strings.Trim(scope, "/"))
	if scope == "" || scope == "." {
		return true
	}
	return config.PathUnder(path, scope)
}

func fileHash(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}
