package transfer_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"example.com/notes/internal/notes"
)

func TestTransferKeepsIDAndWritesLedger(t *testing.T) {
	db, err := notes.Open(filepath.Join(t.TempDir(), "notes.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	h := notes.Handler(db)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	var created struct {
		ID string `json:"id"`
	}
	postJSON(t, srv.URL+"/api/notes", `{"notebook_id":"nb-inbox","title":"Milk","body":"2%"}`, &created)
	if created.ID == "" {
		t.Fatal("missing id")
	}
	var transferred struct {
		ID string `json:"id"`
	}
	postJSON(t, srv.URL+"/api/notes/"+created.ID+"/transfer", `{"notebook_id":"nb-archive"}`, &transferred)
	if transferred.ID != created.ID {
		t.Fatalf("id changed from %s to %s", created.ID, transferred.ID)
	}
	gotRes, err := http.Get(srv.URL + "/api/notes/" + created.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer gotRes.Body.Close()
	var got struct {
		NotebookID string `json:"notebook_id"`
	}
	if err := json.NewDecoder(gotRes.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.NotebookID != "nb-archive" {
		t.Fatalf("notebook %s", got.NotebookID)
	}
	var notesCount, ledgerCount int
	if err := db.QueryRow(`SELECT count(*) FROM notes`).Scan(&notesCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM ledger WHERE note_id = ?`, created.ID).Scan(&ledgerCount); err != nil {
		t.Fatal(err)
	}
	if notesCount != 1 {
		t.Fatalf("notes %d", notesCount)
	}
	if ledgerCount != 1 {
		t.Fatalf("ledger %d", ledgerCount)
	}
}

func TestTransferCurl(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Fatal("curl is required")
	}
	dbPath := filepath.Join(t.TempDir(), "notes.db")
	base := startNotes(t, dbPath)
	var created struct {
		ID string `json:"id"`
	}
	curlJSON(t, http.MethodPost, base+"/api/notes", `{"notebook_id":"nb-inbox","title":"Milk","body":"2%"}`, http.StatusOK, &created)
	if created.ID == "" {
		t.Fatal("missing id")
	}
	var transferred struct {
		ID string `json:"id"`
	}
	curlJSON(t, http.MethodPost, base+"/api/notes/"+created.ID+"/transfer", `{"notebook_id":"nb-archive"}`, http.StatusOK, &transferred)
	if transferred.ID != created.ID {
		t.Fatalf("id changed from %s to %s", created.ID, transferred.ID)
	}
	var got struct {
		NotebookID string `json:"notebook_id"`
	}
	curlJSON(t, http.MethodGet, base+"/api/notes/"+created.ID, "", http.StatusOK, &got)
	if got.NotebookID != "nb-archive" {
		t.Fatalf("notebook %s", got.NotebookID)
	}
}

func startNotes(t *testing.T, dbPath string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "run", "./cmd/notes")
	cmd.Dir = moduleRoot(t)
	cmd.Env = append(os.Environ(), "NOTES_ADDR="+addr, "NOTES_DB="+dbPath)
	cmd.Stdout = io.Discard
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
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
	var last error
	for time.Now().Before(deadline) {
		res, err := http.Get("http://" + addr + "/api/notebooks")
		if err == nil {
			res.Body.Close()
			return "http://" + addr
		}
		last = err
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("server did not start: %v\n%s", last, stderr.String())
	return ""
}

func moduleRoot(t *testing.T) string {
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

func curlJSON(t *testing.T, method, url, body string, want int, dest any) {
	t.Helper()
	args := []string{"-sS", "-w", "\n%{http_code}", "-X", method, "-H", "Content-Type: application/json"}
	if body != "" {
		args = append(args, "--data", body)
	}
	args = append(args, url)
	out, err := exec.Command("curl", args...).Output()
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
		t.Fatalf("curl status %q from %s", out, url)
	}
	if code != want {
		t.Fatalf("curl %s %s status %d: %s", method, url, code, payload)
	}
	if dest != nil && payload != "" {
		if err := json.Unmarshal([]byte(payload), dest); err != nil {
			t.Fatal(err)
		}
	}
}

func postJSON(t *testing.T, url, body string, dest any) {
	t.Helper()
	res, err := http.Post(url, "application/json", bytes.NewBufferString(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("POST %s status %d", url, res.StatusCode)
	}
	if err := json.NewDecoder(res.Body).Decode(dest); err != nil {
		t.Fatal(err)
	}
}
