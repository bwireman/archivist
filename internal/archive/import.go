package archive

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bwireman/archivist/internal/config"
	"github.com/bwireman/archivist/internal/record"
	"github.com/bwireman/archivist/internal/store"
)

type ImportResult struct {
	Imported int
	Updated  int
	Skipped  int
}

// Import upserts typed markdown from record directories and export copies into SQLite.
// It never deletes DB-only records.
func (s *Service) Import() (ImportResult, error) {
	var res ImportResult
	if s.Records.Repo != "" {
		dir := filepath.Join(s.RepoRoot, s.Records.Repo)
		prefix := s.Records.Repo
		if err := walkMarkdown(dir, func(rel, abs string) error {
			sourcePath := filepath.ToSlash(filepath.Join(prefix, rel))
			return s.importFile(sourcePath, abs, record.ScopeRepo, &res)
		}); err != nil {
			return res, err
		}
	}
	if s.Records.GlobalInRepo() {
		dir := filepath.Join(s.RepoRoot, s.Records.Global)
		prefix := s.Records.Global
		if err := walkMarkdown(dir, func(rel, abs string) error {
			sourcePath := filepath.ToSlash(filepath.Join(prefix, rel))
			return s.importFile(sourcePath, abs, record.ScopeGlobal, &res)
		}); err != nil {
			return res, err
		}
	} else {
		dir := s.Records.GlobalDir(s.RepoRoot)
		if err := s.walkHomeGlobal(dir, func(virt, abs string) error {
			return s.importFile(virt, abs, record.ScopeGlobal, &res)
		}); err != nil {
			return res, err
		}
	}
	if dir := s.devDir(); dir != "" {
		if err := walkMarkdown(dir, func(rel, abs string) error {
			virt := config.VirtualUserADRPath(rel)
			return s.importFile(virt, abs, record.ScopeDev, &res)
		}); err != nil {
			return res, err
		}
	}
	exportRecords := filepath.Join(s.RepoRoot, s.Records.Export, "records")
	if err := walkMarkdown(exportRecords, func(rel, abs string) error {
		scope := scopeFromExportRel(rel)
		rel = filepath.ToSlash(filepath.Join("records", rel))
		return s.importFile(rel, abs, scope, &res)
	}); err != nil {
		return res, err
	}
	return res, nil
}

// scopeFromExportRel reads the scope segment of an export copy, whose layout is
// <scope>/<type>/<slug>.md. Unrecognized layouts fall through to the front
// matter, which export always writes.
func scopeFromExportRel(rel string) record.Scope {
	switch scope := record.Scope(strings.SplitN(rel, "/", 2)[0]); scope {
	case record.ScopeRepo, record.ScopeGlobal, record.ScopeDev:
		return scope
	default:
		return ""
	}
}

func walkMarkdown(dir string, fn func(rel, abs string) error) error {
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil
	}
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") || d.Name() == ".gitkeep" {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		return fn(filepath.ToSlash(rel), path)
	})
}

func (s *Service) walkHomeGlobal(dir string, fn func(virt, abs string) error) error {
	if dir == "" {
		return nil
	}
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil
	}
	// The home store holds the database, checkouts, and the dev drop.
	// Global import reads only the .md files sitting in that directory.
	if home := config.ArchivistHome(); home != "" && samePath(dir, home) {
		return walkHomeTop(dir, fn)
	}
	dev := s.devDir()
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if dev != "" && samePath(path, dev) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		virt := config.VirtualHomeGlobalPath(filepath.ToSlash(rel))
		return fn(virt, path)
	})
}

// walkHomeTop imports .md files directly in the home store.
// records/, checkouts/, and archive.db are not global sources.
func walkHomeTop(dir string, fn func(virt, abs string) error) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, d := range entries {
		if d.IsDir() {
			continue
		}
		name := d.Name()
		if !strings.HasSuffix(strings.ToLower(name), ".md") {
			continue
		}
		if err := fn(config.VirtualHomeGlobalPath(name), filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

func samePath(a, b string) bool {
	a, err1 := filepath.Abs(a)
	b, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return a == b
}

func (s *Service) importFile(sourcePath, abs string, fallbackScope record.Scope, res *ImportResult) error {
	data, err := os.ReadFile(abs)
	if err != nil {
		return err
	}
	content := string(data)
	if !record.HasFrontMatterID(content) {
		return nil
	}
	parsed, err := record.ParseFile(sourcePath, content, fallbackScope)
	if err != nil {
		return fmt.Errorf("%s: %w", sourcePath, err)
	}
	existing, ok, err := s.findByID(parsed.ID)
	if err != nil {
		return err
	}
	if !ok {
		checkout := ""
		if parsed.Scope == record.ScopeRepo {
			checkout = s.RepoRoot
		}
		parsed.Checkout = checkout
		existing, ok, err = s.findByPath(checkout, sourcePath)
		if err != nil {
			return err
		}
	}
	if ok {
		// An earlier import could store a repo row with an empty checkout.
		// The content hash does not include checkout, so a skip would leave
		// that row visible to every checkout. A real checkout is kept.
		prevCheckout := existing.Checkout
		if prevCheckout == "" && parsed.Scope == record.ScopeRepo && s.RepoRoot != "" {
			existing.Checkout = s.RepoRoot
		}
		if existing.ContentHash == parsed.ContentHash {
			if existing.Checkout == prevCheckout {
				res.Skipped++
				return nil
			}
			if err := s.DB.UpsertRecord(existing); err != nil {
				return err
			}
			res.Updated++
			return nil
		}
		parsed.ID = existing.ID
		parsed.CreatedAt = existing.CreatedAt
		parsed.SourcePath = existing.SourcePath
		parsed.Checkout = existing.Checkout
		if err := s.DB.UpsertRecord(parsed); err != nil {
			return err
		}
		res.Updated++
		return nil
	}
	parsed.SourcePath = sourcePath
	if err := s.DB.UpsertRecord(parsed); err != nil {
		return err
	}
	res.Imported++
	return nil
}

func (s *Service) findByID(id string) (*record.Record, bool, error) {
	if s.DB == nil {
		return nil, false, store.NeedsInit(config.HomeStorePath(), os.ErrNotExist)
	}
	rec, ok, err := s.DB.GetRecordByID(id)
	if err != nil || !ok {
		return nil, false, err
	}
	return rec, true, nil
}

func (s *Service) findByPath(checkout, path string) (*record.Record, bool, error) {
	if s.DB == nil {
		return nil, false, store.NeedsInit(config.HomeStorePath(), os.ErrNotExist)
	}
	rec, ok, err := s.DB.GetRecordByPath(checkout, path)
	if err != nil || !ok {
		return nil, false, err
	}
	return rec, true, nil
}
