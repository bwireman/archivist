package efficacy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bwireman/archivist/internal/record"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestSnapshotDBNames(t *testing.T) {
	root := repoRoot(t)
	dir := t.TempDir()
	script := `set -euo pipefail
source "$1/scripts/efficacy-paths.sh"
efficacy_snapshot_db "$2"
`
	t.Run("index.db", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "index.db"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("bash", "-c", script, "bash", root, dir).CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if !strings.HasSuffix(strings.TrimSpace(string(out)), "index.db") {
			t.Fatalf("got %q", out)
		}
	})
	t.Run("file", func(t *testing.T) {
		db := filepath.Join(dir, "seed.db")
		if err := os.WriteFile(db, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("bash", "-c", script, "bash", root, db).CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if strings.TrimSpace(string(out)) != db {
			t.Fatalf("got %q", out)
		}
	})
	t.Run("missing", func(t *testing.T) {
		empty := t.TempDir()
		cmd := exec.Command("bash", "-c", script, "bash", root, empty)
		if err := cmd.Run(); err == nil {
			t.Fatal("expected failure")
		}
	})
}

func cursorSlug(project string) string {
	return strings.TrimPrefix(strings.ReplaceAll(strings.ReplaceAll(project, ".", ""), "/", "-"), "-")
}

func writeSearchJSON(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "search.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mcpReadyCmd(t *testing.T, home, work, dir string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("bash", filepath.Join(repoRoot(t), "scripts", "efficacy-mcp-ready.sh"))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+home, "EFFICACY_WORK="+work,
		"EFFICACY_MCP_READY_TRIES=1", "EFFICACY_MCP_READY_SLEEP=0")
	return cmd
}

func TestMCPReady(t *testing.T) {
	rootHome := func(t *testing.T) (home, work, project, slug string) {
		t.Helper()
		home = t.TempDir()
		work = t.TempDir()
		project = filepath.Join(work, "project")
		if err := os.MkdirAll(project, 0o755); err != nil {
			t.Fatal(err)
		}
		return home, work, project, cursorSlug(project)
	}

	t.Run("rejects user-archivist in fixture", func(t *testing.T) {
		home, work, project, slug := rootHome(t)
		writeSearchJSON(t, filepath.Join(home, ".cursor", "projects", slug, "mcps", "project-0-project-archivist", "tools"))
		writeSearchJSON(t, filepath.Join(home, ".cursor", "projects", slug, "mcps", "user-archivist", "tools"))
		out, err := mcpReadyCmd(t, home, work, project).CombinedOutput()
		if err == nil {
			t.Fatalf("expected fail\n%s", out)
		}
		if !strings.Contains(string(out), "user-archivist") {
			t.Fatalf("want user-archivist in error\n%s", out)
		}
	})
	t.Run("ignores errored user-archivist without tools", func(t *testing.T) {
		home, work, project, slug := rootHome(t)
		writeSearchJSON(t, filepath.Join(home, ".cursor", "projects", slug, "mcps", "project-0-project-archivist", "tools"))
		stub := filepath.Join(home, ".cursor", "projects", slug, "mcps", "user-archivist")
		if err := os.MkdirAll(stub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stub, "STATUS.md"), []byte("errored"), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := mcpReadyCmd(t, home, work, project).CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if !strings.Contains(string(out), "mcp ready:") {
			t.Fatalf("got %s", out)
		}
	})
	t.Run("ignores other checkout servers", func(t *testing.T) {
		home, work, project, slug := rootHome(t)
		writeSearchJSON(t, filepath.Join(home, ".cursor", "projects", slug, "mcps", "project-0-project-archivist", "tools"))
		writeSearchJSON(t, filepath.Join(home, ".cursor", "projects", "home-src-scry", "mcps", "project-0-scry-archivist", "tools"))
		writeSearchJSON(t, filepath.Join(home, ".cursor", "projects", "home-src-archivist", "mcps", "user-archivist", "tools"))
		out, err := mcpReadyCmd(t, home, work, project).CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	})
	t.Run("rejects cwd outside fixture", func(t *testing.T) {
		home, work, project, slug := rootHome(t)
		writeSearchJSON(t, filepath.Join(home, ".cursor", "projects", slug, "mcps", "project-0-project-archivist", "tools"))
		out, err := mcpReadyCmd(t, home, work, t.TempDir()).CombinedOutput()
		if err == nil {
			t.Fatalf("expected fail\n%s", out)
		}
		if !strings.Contains(string(out), project) {
			t.Fatalf("got %s", out)
		}
	})
}

func TestScoreRequiresWallStart(t *testing.T) {
	root := repoRoot(t)
	work := t.TempDir()
	project := filepath.Join(work, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	run := t.TempDir()
	if err := os.WriteFile(filepath.Join(run, "with-wall-end.txt"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", filepath.Join(root, "scripts", "efficacy-score.sh"), run, "with")
	cmd.Env = append(os.Environ(), "EFFICACY_WORK="+work)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected fail\n%s", out)
	}
	if !strings.Contains(string(out), "missing wall-start") {
		t.Fatalf("got %s", out)
	}
}

func TestGateSnapshot(t *testing.T) {
	root := repoRoot(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "archive.db"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", filepath.Join(root, "scripts", "efficacy-gate.sh"), "snapshot", dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	empty := t.TempDir()
	cmd = exec.Command("bash", filepath.Join(root, "scripts", "efficacy-gate.sh"), "snapshot", empty)
	if err := cmd.Run(); err == nil {
		t.Fatal("expected fail")
	}
}

func TestScoreMissingReadmeIsDocsCleanupNo(t *testing.T) {
	root := repoRoot(t)
	work := t.TempDir()
	project := filepath.Join(work, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"git", "init", "-b", "main"},
		{"git", "config", "user.email", "t@t"},
		{"git", "config", "user.name", "t"},
		{"git", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "init"},
	} {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = project
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	head, err := exec.Command("git", "-C", project, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "prepared-commit"), []byte(strings.TrimSpace(string(head))+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := t.TempDir()
	if err := os.WriteFile(filepath.Join(run, "with-wall-start.txt"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(run, "with-wall-end.txt"), []byte("2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", filepath.Join(root, "scripts", "efficacy-score.sh"), run, "with")
	cmd.Env = append(os.Environ(), "EFFICACY_WORK="+work)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected fail (no mcp)\n%s", out)
	}
	if !strings.Contains(string(out), "docs_cleanup: no") {
		t.Fatalf("got %s", out)
	}
}

func TestLogsResolvesSlugAndTruncation(t *testing.T) {
	root := repoRoot(t)
	work := t.TempDir()
	project := filepath.Join(work, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "seed.db")
	st := openWritable(t, dbPath)
	mustUpsert(t, st, &record.Record{
		ID: "rec_golden", Slug: "keep-id", Type: record.TypeRule, Scope: record.ScopeRepo,
		Title: "Keep", Status: record.StatusAccepted, Body: "kind notebook-transfer",
		SourcePath: "docs/keep.md",
	})
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	logCmd := exec.Command("bash", "-c", `set -euo pipefail; source "$1/scripts/efficacy-paths.sh"; efficacy_commands_log`, "bash", root)
	logCmd.Env = append(os.Environ(), "EFFICACY_WORK="+work)
	logOut, err := logCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	logPath := strings.TrimSpace(string(logOut))
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("slug", func(t *testing.T) {
		log := `{"id":"g1","dir":"in","source":"mcp","command":"archivist get","args":{"id":"keep-id"}}` + "\n" +
			`{"id":"g1","dir":"out","source":"mcp","command":"archivist get","result":{"id":"rec_golden"}}` + "\n"
		if err := os.WriteFile(logPath, []byte(log), 0o644); err != nil {
			t.Fatal(err)
		}
		run := t.TempDir()
		cmd := exec.Command("bash", filepath.Join(root, "scripts", "efficacy-logs.sh"), run, "with", dbPath)
		cmd.Env = append(os.Environ(), "EFFICACY_WORK="+work)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if !strings.Contains(string(out), "golden_read: yes") {
			t.Fatalf("got %s", out)
		}
	})
	t.Run("truncated", func(t *testing.T) {
		log := `{"id":"s1","dir":"in","source":"mcp","command":"archivist search","args":{"query":"x"}}` + "\n" +
			`{"id":"s1","dir":"out","source":"mcp","command":"archivist search","result":{"truncated":true,"results":[]}}` + "\n"
		if err := os.WriteFile(logPath, []byte(log), 0o644); err != nil {
			t.Fatal(err)
		}
		run := t.TempDir()
		cmd := exec.Command("bash", filepath.Join(root, "scripts", "efficacy-logs.sh"), run, "with", dbPath)
		cmd.Env = append(os.Environ(), "EFFICACY_WORK="+work)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected fail\n%s", out)
		}
		if !strings.Contains(string(out), "golden_surfaced: harness") {
			t.Fatalf("got %s", out)
		}
	})
}
