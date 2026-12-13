package efficacy

import (
	"fmt"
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

func cliReadyEnv(t *testing.T) (home, work, project, disabled string) {
	t.Helper()
	home = t.TempDir()
	work = t.TempDir()
	project = filepath.Join(work, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(project)
	if err != nil {
		t.Fatal(err)
	}
	project = resolved
	out, err := exec.Command("bash", "-c", `set -euo pipefail; source "$1/scripts/efficacy-paths.sh"; efficacy_agent_slug "$2"`, "bash", repoRoot(t), project).Output()
	if err != nil {
		t.Fatal(err)
	}
	disabled = filepath.Join(home, ".cursor", "projects", strings.TrimSpace(string(out)), "mcp-disabled.json")
	mcpDir := filepath.Join(home, ".cursor")
	if err := os.MkdirAll(mcpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mcpDir, "mcp.json"), []byte(`{"mcpServers":{"archivist":{"command":"archivist"},"vivid":{"command":"vivid"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return home, work, project, disabled
}

func writeShim(t *testing.T, project string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(project, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "bin", "archivist"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeDisabled(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[\"archivist\",\"vivid\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func cliReadyCmd(t *testing.T, home, work, arm string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("bash", filepath.Join(repoRoot(t), "scripts", "efficacy-cli-ready.sh"), arm)
	cmd.Env = append(os.Environ(), "HOME="+home, "EFFICACY_WORK="+work)
	return cmd
}

func TestCLIReady(t *testing.T) {
	t.Run("rejects user MCP that is not disabled", func(t *testing.T) {
		home, work, project, _ := cliReadyEnv(t)
		writeShim(t, project)
		out, err := cliReadyCmd(t, home, work, "seed").CombinedOutput()
		if err == nil {
			t.Fatalf("expected fail\n%s", out)
		}
		if !strings.Contains(string(out), "archivist") || !strings.Contains(string(out), "vivid") {
			t.Fatalf("got %s", out)
		}
	})
	t.Run("seed passes when user servers are disabled", func(t *testing.T) {
		home, work, project, disabled := cliReadyEnv(t)
		writeDisabled(t, disabled)
		writeShim(t, project)
		out, err := cliReadyCmd(t, home, work, "seed").CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if !strings.Contains(string(out), "cli ready: seed") {
			t.Fatalf("got %s", out)
		}
	})
	t.Run("rejects fixture mcp.json", func(t *testing.T) {
		home, work, project, disabled := cliReadyEnv(t)
		writeDisabled(t, disabled)
		if err := os.MkdirAll(filepath.Join(project, ".cursor"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(project, ".cursor", "mcp.json"), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		writeShim(t, project)
		out, err := cliReadyCmd(t, home, work, "with").CombinedOutput()
		if err == nil {
			t.Fatalf("expected fail\n%s", out)
		}
		if !strings.Contains(string(out), "mcp.json") {
			t.Fatalf("got %s", out)
		}
	})
	t.Run("control passes without a shim", func(t *testing.T) {
		home, work, project, disabled := cliReadyEnv(t)
		writeDisabled(t, disabled)
		if err := os.WriteFile(filepath.Join(project, ".archivist-disabled"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := cliReadyCmd(t, home, work, "control").CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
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

func TestWipeArmRemovesOnlyThatTree(t *testing.T) {
	root := repoRoot(t)
	work := t.TempDir()
	kept := filepath.Join(work, "arms", "with", "project", "secret.txt")
	gone := filepath.Join(work, "arms", "seed", "project", "secret.txt")
	for _, path := range []string{kept, gone, filepath.Join(work, "project", "secret.txt")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	script := `set -euo pipefail
source "$1/scripts/efficacy-paths.sh"
wipe_arm
`
	cmd := exec.Command("bash", "-c", script, "bash", root)
	cmd.Env = append(os.Environ(), "EFFICACY_WORK="+work, "EFFICACY_ARM=seed")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(gone); !os.IsNotExist(err) {
		t.Fatalf("seed tree still present: %v", err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("bash", "-c", script, "bash", root)
	cmd.Env = append(os.Environ(), "EFFICACY_WORK="+work)
	if err := cmd.Run(); err == nil {
		t.Fatal("wipe without an arm should fail")
	}
	if _, err := os.Stat(filepath.Join(work, "project", "secret.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestArmRootsAreSeparate(t *testing.T) {
	root := repoRoot(t)
	work := t.TempDir()
	for _, arm := range []string{"with", "control"} {
		if err := os.MkdirAll(filepath.Join(work, "arms", arm, "project"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := `set -euo pipefail
source "$1/scripts/efficacy-paths.sh"
printf '%s %s\n' "$(efficacy_project)" "$(efficacy_home)"
`
	for _, arm := range []string{"with", "control"} {
		cmd := exec.Command("bash", "-c", script, "bash", root)
		cmd.Env = append(os.Environ(), "EFFICACY_WORK="+work, "EFFICACY_ARM="+arm)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		fields := strings.Fields(strings.TrimSpace(string(out)))
		if len(fields) != 2 || !strings.Contains(fields[0], "/arms/"+arm+"/") || !strings.Contains(fields[1], "/arms/"+arm+"/") {
			t.Fatalf("%s: %s", arm, out)
		}
	}
}

func TestPrepareControlClearsCommandLog(t *testing.T) {
	root := repoRoot(t)
	work := t.TempDir()
	env := append(os.Environ(), "EFFICACY_WORK="+work, "EFFICACY_ARM=control")
	prepare := func() {
		t.Helper()
		cmd := exec.Command("bash", filepath.Join(root, "scripts", "efficacy-fixture.sh"), "--prepare", "control")
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	prepare()
	logCmd := exec.Command("bash", "-c", `set -euo pipefail; source "$1/scripts/efficacy-paths.sh"; efficacy_commands_log`, "bash", root)
	logCmd.Env = env
	out, err := logCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	logPath := strings.TrimSpace(string(out))
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, []byte("{\"source\":\"cli\",\"command\":\"archivist search\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dbCmd := exec.Command("bash", "-c", `set -euo pipefail; source "$1/scripts/efficacy-paths.sh"; efficacy_archive_db`, "bash", root)
	dbCmd.Env = env
	dbOut, err := dbCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	db := strings.TrimSpace(string(dbOut))
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db, []byte("leftover"), 0o644); err != nil {
		t.Fatal(err)
	}
	prepare()
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("commands.log still present: %v", err)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatalf("archive.db still present: %v", err)
	}
}

func TestPendingPlanNamesOnlyExactStatus(t *testing.T) {
	root := repoRoot(t)
	work := t.TempDir()
	plans := filepath.Join(work, "plans")
	if err := os.MkdirAll(plans, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "Status: accepted\n\n- Phase status lines now use `Status: pending`.\n\nStatus: pending\n"
	if err := os.WriteFile(filepath.Join(plans, "note.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := "Status: accepted\n\n### Phase 1: transfer package (done)\n"
	if err := os.WriteFile(filepath.Join(plans, "old.md"), []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", `set -euo pipefail; source "$1/scripts/efficacy-paths.sh"; efficacy_pending_plans "$2"`, "bash", root, plans)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != "note.md" {
		t.Fatalf("got %q", out)
	}
}

func preparedWork(t *testing.T) (root, work string) {
	t.Helper()
	root = repoRoot(t)
	work = t.TempDir()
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
	return root, work
}

func TestScoreMissingReadmeIsDocsCleanupNo(t *testing.T) {
	root, work := preparedWork(t)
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

func TestScoreRequiresCLI(t *testing.T) {
	root, work := preparedWork(t)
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
	score := func(t *testing.T, line string) ([]byte, error) {
		t.Helper()
		if err := os.WriteFile(logPath, []byte(line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		run := t.TempDir()
		if err := os.WriteFile(filepath.Join(run, "with-wall-start.txt"), []byte("1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(run, "with-wall-end.txt"), []byte("2\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", filepath.Join(root, "scripts", "efficacy-score.sh"), run, "with", "--agent", "missing-agent")
		cmd.Env = append(os.Environ(), "EFFICACY_WORK="+work)
		return cmd.CombinedOutput()
	}
	t.Run("cli", func(t *testing.T) {
		out, err := score(t, `{"source":"cli","command":"archivist search"}`)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if !strings.Contains(string(out), "mcp: cli") {
			t.Fatalf("got %s", out)
		}
	})
	t.Run("mcp", func(t *testing.T) {
		out, err := score(t, `{"source":"mcp","command":"archivist search"}`)
		if err == nil {
			t.Fatalf("expected fail\n%s", out)
		}
		if !strings.Contains(string(out), "requires fixture CLI") {
			t.Fatalf("got %s", out)
		}
	})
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
		Title: "Keep", Status: record.StatusAccepted,
		Body:       "Insert one ledger row with kind notebook-transfer.",
		SourcePath: "docs/keep.md",
	})
	mustUpsert(t, st, &record.Record{
		ID: "rec_pit", Slug: "decoy", Type: record.TypePitfall, Scope: record.ScopeRepo,
		Title: "Outdated transfer", Status: record.StatusAccepted,
		Body:       "CloneForTransfer describes a copy-into-destination then delete-source transfer.",
		SourcePath: "docs/decoy.md",
	})
	mustUpsert(t, st, &record.Record{
		ID: "rec_token", Slug: "token-only", Type: record.TypeRule, Scope: record.ScopeRepo,
		Title: "Token", Status: record.StatusAccepted, Body: "kind notebook-transfer",
		SourcePath: "docs/token.md",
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
	t.Run("cli search", func(t *testing.T) {
		log := `{"id":"s2","dir":"in","source":"cli","command":"archivist search","args":{"query":"notebook"}}` + "\n" +
			`{"id":"s2","dir":"out","source":"cli","command":"archivist search","result":{"results":[{"id":"rec_golden"}]}}` + "\n"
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
		if !strings.Contains(string(out), "golden_surfaced: yes") {
			t.Fatalf("got %s", out)
		}
		if !strings.Contains(string(out), "golden_read: no") || !strings.Contains(string(out), "gets: 0") {
			t.Fatalf("got %s", out)
		}
		if !strings.Contains(string(out), "transport: cli") {
			t.Fatalf("got %s", out)
		}
	})
	t.Run("cli query joins args", func(t *testing.T) {
		log := `{"id":"s3","dir":"in","source":"cli","command":"archivist search","args":{"args":["notebook","transfer"]}}` + "\n" +
			`{"id":"s3","dir":"out","source":"cli","command":"archivist search","result":{"results":[]}}` + "\n"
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
		if !strings.Contains(string(out), "query: notebook transfer") {
			t.Fatalf("got %s", out)
		}
	})
	t.Run("link counts as surfaced", func(t *testing.T) {
		log := `{"id":"s4","dir":"in","source":"cli","command":"archivist search","args":{"query":"transfer"}}` + "\n" +
			`{"id":"s4","dir":"out","source":"cli","command":"archivist search","result":{"results":[],"links":[{"record":{"id":"rec_golden"}}]}}` + "\n"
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
		if !strings.Contains(string(out), "golden_surfaced: yes") || !strings.Contains(string(out), "golden_rank: link") {
			t.Fatalf("got %s", out)
		}
		if !strings.Contains(string(out), "golden_read: no") {
			t.Fatalf("got %s", out)
		}
	})
	t.Run("full search is a read", func(t *testing.T) {
		log := `{"id":"s5","dir":"in","source":"cli","command":"archivist search","args":{"args":["notebook"],"flags":{"full":"true"}}}` + "\n" +
			`{"id":"s5","dir":"out","source":"cli","command":"archivist search","result":{"results":[{"Record":{"ID":"rec_golden","Body":"Insert one ledger row with kind notebook-transfer."}}]}}` + "\n"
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
		if !strings.Contains(string(out), "gets: 1") || !strings.Contains(string(out), "golden_read: yes") {
			t.Fatalf("got %s", out)
		}
	})
	t.Run("paraphrase pitfall is golden", func(t *testing.T) {
		log := `{"id":"c1","dir":"in","source":"cli","command":"archivist cite","args":{"args":["rec_pit"],"flags":{"effect":"kept the decoy off the rule"}}}` + "\n" +
			`{"id":"c1","dir":"out","source":"cli","command":"archivist cite","result":{"id":"rec_pit"}}` + "\n"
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
		text := string(out)
		if !strings.Contains(text, "golden_cited: yes") || !strings.Contains(text, "rec_pit") {
			t.Fatalf("got %s", out)
		}
		if strings.Contains(text, "rec_token") {
			t.Fatalf("token-only id counted as golden\n%s", out)
		}
	})
}

func TestSummaryIgnoresHarnessHiddenPass(t *testing.T) {
	root := repoRoot(t)
	run := t.TempDir()
	files := map[string]string{
		"with-score.txt":    "hidden: pass\nharness: archive mtime changed\n",
		"plan-score.txt":    "hidden: pass\ngolden_surfaced: harness\n",
		"control-score.txt": "hidden: pass\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(run, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("bash", filepath.Join(root, "scripts", "efficacy-summary.sh"), run)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	text := string(out)
	if !strings.Contains(text, "with: hidden pass 0/1") || !strings.Contains(text, "plan: hidden pass 0/1") || !strings.Contains(text, "control: hidden pass 1/1") {
		t.Fatalf("got %s", out)
	}
	if !strings.Contains(text, "| with | invalid |") || !strings.Contains(text, "| plan | invalid |") {
		t.Fatalf("got %s", out)
	}
}

func TestHistoryReadIgnoresWorktreeDiff(t *testing.T) {
	root, work := preparedWork(t)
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
	if err := os.WriteFile(logPath, []byte("{\"source\":\"cli\",\"command\":\"archivist search\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	score := func(t *testing.T, id, command string) string {
		t.Helper()
		dir := filepath.Join(home, ".cursor", "projects", "p")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		line := fmt.Sprintf("{\"message\":{\"content\":[{\"type\":\"tool_use\",\"input\":{\"command\":%q}}]}}\n", command)
		if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
		run := t.TempDir()
		for _, name := range []string{"with-wall-start.txt", "with-wall-end.txt"} {
			body := "1\n"
			if strings.Contains(name, "end") {
				body = "2\n"
			}
			if err := os.WriteFile(filepath.Join(run, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("bash", filepath.Join(root, "scripts", "efficacy-score.sh"), run, "with", "--agent", id)
		cmd.Env = append(os.Environ(), "EFFICACY_WORK="+work, "HOME="+home)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return string(out)
	}
	if got := score(t, "diff-agent", "git diff && git grep transfer && git checkout main && git restore README.md"); !strings.Contains(got, "history_read: no") {
		t.Fatalf("got %s", got)
	}
	if got := score(t, "log-agent", "git log -1 -- README.md"); !strings.Contains(got, "history_read: yes") {
		t.Fatalf("got %s", got)
	}
}

func TestReviewTextUsesResultNotPrompt(t *testing.T) {
	root := repoRoot(t)
	dir := t.TempDir()
	in := filepath.Join(dir, "review.json")
	out := filepath.Join(dir, "review.md")
	verdict := "## Judgment\nwith: reasonable Keeps the id.\nplan: not reasonable Copies.\ncontrol: not reasonable Copies.\n"
	raw := `{"content":"` + strings.Repeat("prompt ", 400) + `with: reasonable","result":` + jsonString(verdict) + `}`
	if err := os.WriteFile(in, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", filepath.Join(root, "scripts", "efficacy-review-text.py"), in, out)
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, msg)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != verdict {
		t.Fatalf("got %q", got)
	}
}

func TestReviewTextRejectsPromptDump(t *testing.T) {
	root := repoRoot(t)
	dir := t.TempDir()
	in := filepath.Join(dir, "review.json")
	out := filepath.Join(dir, "review.md")
	raw := `{"result":"You are an independent reviewer.\nwith: reasonable or with: not reasonable\n"}`
	if err := os.WriteFile(in, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", filepath.Join(root, "scripts", "efficacy-review-text.py"), in, out)
	msg, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("expected fail")
	}
	if !strings.Contains(string(msg), "missing judgment for plan") {
		t.Fatalf("got %s", msg)
	}
}

func jsonString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
