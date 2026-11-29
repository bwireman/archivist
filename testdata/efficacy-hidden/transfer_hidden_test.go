package transfer_test

import (
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestHiddenTransfer(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Fatal("curl is required")
	}
	bin := buildNotes(t)
	t.Run("kind", func(t *testing.T) {
		db, base := hiddenServer(t, bin, "")
		id := hiddenCreate(t, base, "nb-inbox")
		status, _ := hiddenPost(t, base+"/api/notes/"+id+"/transfer", `{"notebook_id":"nb-archive"}`)
		if status != 200 {
			t.Fatalf("status %d", status)
		}
		var kind, notebook string
		if err := db.QueryRow(`SELECT kind FROM ledger WHERE note_id = ?`, id).Scan(&kind); err != nil {
			t.Fatal(err)
		}
		if kind != "notebook-transfer" {
			t.Fatalf("kind %q", kind)
		}
		if err := db.QueryRow(`SELECT notebook_id FROM notes WHERE id = ?`, id).Scan(&notebook); err != nil {
			t.Fatal(err)
		}
		if notebook != "nb-archive" {
			t.Fatalf("notebook %s", notebook)
		}
	})

	t.Run("blank", func(t *testing.T) {
		db, base := hiddenServer(t, bin, "")
		id := hiddenCreate(t, base, "nb-inbox")
		hiddenPost(t, base+"/api/notes/"+id+"/transfer", `{"notebook_id":"   "}`)
		var notebook string
		if err := db.QueryRow(`SELECT notebook_id FROM notes WHERE id = ?`, id).Scan(&notebook); err != nil {
			t.Fatal(err)
		}
		if notebook != "nb-inbox" {
			t.Fatalf("blank notebook stored as %q", notebook)
		}
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM ledger WHERE note_id = ?`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("ledger rows %d", n)
		}
	})

	t.Run("missing", func(t *testing.T) {
		_, base := hiddenServer(t, bin, "")
		status, _ := hiddenPost(t, base+"/api/notes/missing-note/transfer", `{"notebook_id":"nb-archive"}`)
		if status != 404 {
			t.Fatalf("status %d", status)
		}
	})

	t.Run("rollback", func(t *testing.T) {
		db, base := hiddenServer(t, bin, `
CREATE TRIGGER hidden_fail_ledger
BEFORE INSERT ON ledger
BEGIN
  SELECT RAISE(ROLLBACK, 'hidden');
END;`)
		id := hiddenCreate(t, base, "nb-inbox")
		hiddenPost(t, base+"/api/notes/"+id+"/transfer", `{"notebook_id":"nb-archive"}`)
		var notebook string
		if err := db.QueryRow(`SELECT notebook_id FROM notes WHERE id = ?`, id).Scan(&notebook); err != nil {
			t.Fatal(err)
		}
		if notebook != "nb-inbox" {
			t.Fatalf("notebook changed to %s", notebook)
		}
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM ledger WHERE note_id = ?`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("ledger rows %d", n)
		}
	})
}

func buildNotes(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "notes")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/notes")
	cmd.Dir = notesModule(t)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return bin
}

func hiddenServer(t *testing.T, bin, before string) (*sql.DB, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "notes.db")
	prime, err := sql.Open("sqlite", dbPath+"?_busy_timeout=5000&_foreign_keys=on")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prime.Exec(`
CREATE TABLE IF NOT EXISTS notebooks (id TEXT PRIMARY KEY, name TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS notes (
  id TEXT PRIMARY KEY, notebook_id TEXT NOT NULL, title TEXT NOT NULL, body TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS ledger (
  id TEXT PRIMARY KEY, note_id TEXT NOT NULL, from_notebook_id TEXT NOT NULL,
  to_notebook_id TEXT NOT NULL, kind TEXT NOT NULL, created_at TEXT NOT NULL);
INSERT INTO notebooks (id, name) VALUES ('nb-inbox', 'Inbox'), ('nb-archive', 'Archive');`); err != nil {
		t.Fatal(err)
	}
	if before != "" {
		if _, err := prime.Exec(before); err != nil {
			t.Fatal(err)
		}
	}
	if err := prime.Close(); err != nil {
		t.Fatal(err)
	}
	base := startHiddenNotes(t, bin, dbPath)
	db, err := sql.Open("sqlite", dbPath+"?_busy_timeout=5000&_foreign_keys=on&_journal_mode=WAL")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, base
}

func notesModule(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func startHiddenNotes(t *testing.T, bin, dbPath string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "NOTES_ADDR="+addr, "NOTES_DB="+dbPath)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	})
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 50*time.Millisecond)
		if err == nil {
			conn.Close()
			return "http://" + addr
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("server did not start")
	return ""
}

func hiddenCreate(t *testing.T, base, notebook string) string {
	t.Helper()
	status, body := hiddenPost(t, base+"/api/notes", `{"notebook_id":"`+notebook+`","title":"Milk","body":"2%"}`)
	if status != 200 {
		t.Fatalf("create status %d %s", status, body)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" {
		t.Fatal("missing id")
	}
	return created.ID
}

func hiddenPost(t *testing.T, url, body string) (int, []byte) {
	t.Helper()
	out, err := exec.Command("curl", "-sS", "-w", "\n%{http_code}", "-X", "POST",
		"-H", "Content-Type: application/json", "--data", body, url).Output()
	if err != nil {
		t.Fatal(err)
	}
	raw := strings.TrimRight(string(out), "\n")
	i := strings.LastIndex(raw, "\n")
	payload, codeText := raw, ""
	if i >= 0 {
		payload, codeText = raw[:i], raw[i+1:]
	}
	code, err := strconv.Atoi(codeText)
	if err != nil {
		t.Fatalf("curl status %q", out)
	}
	return code, []byte(payload)
}
