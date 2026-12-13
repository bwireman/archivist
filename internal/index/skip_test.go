package index_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bwireman/archivist/internal/config"
	"github.com/bwireman/archivist/internal/index"
)

func TestSkipRelUsesGitignore(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("secret.go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.go"), []byte("package secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "keep.go"), []byte("package keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skipSecret, err := index.SkipRel(root, config.Default(), "secret.go")
	if err != nil {
		t.Fatal(err)
	}
	if !skipSecret {
		t.Fatal("secret.go should be skipped")
	}
	skipKeep, err := index.SkipRel(root, config.Default(), "keep.go")
	if err != nil {
		t.Fatal(err)
	}
	if skipKeep {
		t.Fatal("keep.go should be read")
	}
}

func TestSkipDirSkipsGitDataIgnoredAndExport(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("vendor/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{".git", ".archivist", "vendor", "keep", "docs/archive", "docs/keep"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var none *index.Filter
	if none.SkipDir(root) || none.SkipFile("keep.go") {
		t.Fatal("nil filter skips nothing")
	}
	f, err := index.NewFilter(root, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{".git", ".archivist", "vendor", "docs/archive"} {
		if !f.SkipDir(filepath.Join(root, dir)) {
			t.Fatalf("expected skip %s", dir)
		}
	}
	for _, dir := range []string{"keep", "docs/keep"} {
		if f.SkipDir(filepath.Join(root, dir)) {
			t.Fatalf("did not expect skip %s", dir)
		}
	}
}
