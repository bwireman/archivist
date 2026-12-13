package embed

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwireman/archivist/internal/config"
	"github.com/bwireman/archivist/internal/index"
	"github.com/bwireman/archivist/internal/record"
	"github.com/bwireman/archivist/internal/store"
)

func TestWorkerOnceDrainsWholeQueue(t *testing.T) {
	st := openStore(t)
	const n = 20
	for i := range n {
		upsertQueued(t, st, fmt.Sprintf("rec_%02d", i), fmt.Sprintf("Title %d", i))
	}
	w := &Worker{Stores: []*store.Store{st}, Embedder: &FakeEmbedder{Dim: 8}, Model: "test"}
	got, err := w.Run(context.Background(), WorkerOptions{Once: true, Concurrency: 4})
	if err != nil {
		t.Fatal(err)
	}
	if got != n {
		t.Fatalf("embedded %d, want %d", got, n)
	}
	depth, _ := st.QueueDepth()
	if depth != 0 {
		t.Fatalf("queue depth %d, want 0", depth)
	}
}

func TestWorkerContinuesAfterOneFailure(t *testing.T) {
	st := openStore(t)
	upsertQueued(t, st, "rec_a", "alpha")
	upsertQueued(t, st, "rec_b", "fail-please")
	upsertQueued(t, st, "rec_c", "charlie")
	var calls atomic.Int32
	w := &Worker{
		Stores: []*store.Store{st},
		Model:  "test",
		Embedder: embedFunc(func(_ context.Context, text string) ([]float32, error) {
			calls.Add(1)
			if strings.Contains(text, "fail-please") {
				return nil, errors.New("boom")
			}
			return []float32{1, 0, 0, 0}, nil
		}),
	}
	got, err := w.Run(context.Background(), WorkerOptions{Once: true, Concurrency: 2})
	if err == nil {
		t.Fatal("expected embed error")
	}
	if got != 2 {
		t.Fatalf("embedded %d, want 2 siblings", got)
	}
	depth, _ := st.QueueDepth()
	if depth != 1 {
		t.Fatalf("failed item should remain, depth %d", depth)
	}
}

func TestWorkerDropsGhostQueueItems(t *testing.T) {
	st := openStore(t)
	w := &Worker{Stores: []*store.Store{st}, Embedder: &FakeEmbedder{Dim: 8}, Model: "test"}
	ok, err := w.processOne(context.Background(), st, store.QueueItem{RecordID: "rec_missing"})
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("missing record should not count as embedded")
	}
}

func TestWorkerEmbedsHomeStoreWhenRepoIsEmpty(t *testing.T) {
	repo := openStore(t)
	home := openStore(t)
	upsertQueued(t, home, "rec_home", "Home record")
	w := &Worker{Stores: []*store.Store{repo, home}, Embedder: &FakeEmbedder{Dim: 8}, Model: "test"}
	got, err := w.Run(context.Background(), WorkerOptions{Once: true, Concurrency: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got != 1 {
		t.Fatalf("embedded %d, want 1", got)
	}
	depth, _ := home.QueueDepth()
	if depth != 0 {
		t.Fatalf("home queue depth %d, want 0", depth)
	}
}

func TestWorkerFindsRecordOnOtherStore(t *testing.T) {
	repo := openStore(t)
	home := openStore(t)
	upsertQueued(t, home, "rec_home", "Home record")
	w := &Worker{Stores: []*store.Store{repo, home}, Embedder: &FakeEmbedder{Dim: 8}, Model: "test"}
	ok, err := w.processOne(context.Background(), repo, store.QueueItem{RecordID: "rec_home"})
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("should embed using the store that has the record")
	}
	depth, _ := home.QueueDepth()
	if depth != 0 {
		t.Fatalf("home queue depth %d after embedding, want 0", depth)
	}
}

func TestWorkerWithoutOnceDrainsQueue(t *testing.T) {
	st := openStore(t)
	for i := range 5 {
		upsertQueued(t, st, fmt.Sprintf("rec_%d", i), fmt.Sprintf("Title %d", i))
	}
	w := &Worker{Stores: []*store.Store{st}, Embedder: &FakeEmbedder{Dim: 8}, Model: "test"}
	got, err := w.Run(context.Background(), WorkerOptions{Concurrency: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got != 5 {
		t.Fatalf("embedded %d, want 5", got)
	}
	depth, _ := st.QueueDepth()
	if depth != 0 {
		t.Fatalf("queue depth %d, want 0", depth)
	}
}

type embedFunc func(context.Context, string) ([]float32, error)

func (f embedFunc) Embed(ctx context.Context, text string) ([]float32, error) {
	return f(ctx, text)
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestWorkerRequeuesModelAndDimMismatch(t *testing.T) {
	st := openStore(t)
	match := []float32{9, 9, 9, 9, 9, 9, 9, 9}
	ids := []string{"rec_match", "rec_model", "rec_dim"}
	for _, id := range ids {
		upsertQueued(t, st, id, id)
	}
	if err := st.SetRecordVector("rec_match", "test", match); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRecordVector("rec_model", "other", match); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRecordVector("rec_dim", "test", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	w := &Worker{Stores: []*store.Store{st}, Embedder: &FakeEmbedder{Dim: 8}, Model: "test"}
	if _, err := w.Run(context.Background(), WorkerOptions{Once: true}); err != nil {
		t.Fatal(err)
	}
	got, model, ok, err := st.GetRecordVector("rec_match")
	if err != nil || !ok || model != "test" || !slices.Equal(got, match) {
		t.Fatalf("match model %s ok %v vec %v err %v", model, ok, got, err)
	}
	for _, id := range []string{"rec_model", "rec_dim"} {
		vec, model, ok, err := st.GetRecordVector(id)
		if err != nil || !ok || model != "test" || len(vec) != 8 {
			t.Fatalf("%s model %s dim %d ok %v err %v", id, model, len(vec), ok, err)
		}
	}
}

func TestWorkerEmptyModelUsesDefault(t *testing.T) {
	st := openStore(t)
	match := []float32{9, 9, 9, 9, 9, 9, 9, 9}
	upsertQueued(t, st, "rec_keep", "keep")
	if err := st.SetRecordVector("rec_keep", config.DefaultEmbedModel, match); err != nil {
		t.Fatal(err)
	}
	w := &Worker{Stores: []*store.Store{st}, Embedder: &FakeEmbedder{Dim: 8}}
	if _, err := w.Run(context.Background(), WorkerOptions{Once: true}); err != nil {
		t.Fatal(err)
	}
	got, model, ok, err := st.GetRecordVector("rec_keep")
	if err != nil || !ok || model != config.DefaultEmbedModel || !slices.Equal(got, match) {
		t.Fatalf("model %s ok %v vec %v err %v", model, ok, got, err)
	}
}

func TestWorkerProbeFailureDoesNotDrain(t *testing.T) {
	st := openStore(t)
	upsertQueued(t, st, "rec_wait", "waiting")
	w := &Worker{
		Stores: []*store.Store{st},
		Model:  "test",
		Embedder: embedFunc(func(_ context.Context, text string) ([]float32, error) {
			if text == "archivist" {
				return nil, errors.New("probe down")
			}
			return []float32{1, 0}, nil
		}),
	}
	if _, err := w.Run(context.Background(), WorkerOptions{Once: true}); err == nil || !strings.Contains(err.Error(), "probe down") {
		t.Fatalf("err %v", err)
	}
	depth, _ := st.QueueDepth()
	if depth != 1 {
		t.Fatalf("queue depth %d", depth)
	}
	if _, _, ok, err := st.GetRecordVector("rec_wait"); err != nil || ok {
		t.Fatalf("vector ok %v err %v", ok, err)
	}
}

func TestGiveupDropsBothQueueRows(t *testing.T) {
	repo := openStore(t)
	home := openStore(t)
	upsertQueued(t, home, "rec_home", "Home record")
	if err := repo.SeedEmbedQueue("rec_home", "x", 4); err != nil {
		t.Fatal(err)
	}
	w := &Worker{
		Stores: []*store.Store{repo, home},
		Model:  "test",
		Embedder: embedFunc(func(context.Context, string) ([]float32, error) {
			return nil, errors.New("nope")
		}),
	}
	ok, err := w.processOne(context.Background(), repo, store.QueueItem{RecordID: "rec_home", Attempts: 4})
	if err != nil || ok {
		t.Fatalf("ok %v err %v", ok, err)
	}
	for _, st := range []*store.Store{repo, home} {
		n, err := st.QueueDepth()
		if err != nil || n != 0 {
			t.Fatalf("queue %d err %v", n, err)
		}
	}
	gave, err := home.EmbedGiveups()
	if err != nil || len(gave) != 1 || gave[0].ID != "rec_home" {
		t.Fatalf("giveups %+v err %v", gave, err)
	}
	if err := home.SetRecordVector("rec_home", "test", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	gave, err = home.EmbedGiveups()
	if err != nil || len(gave) != 0 {
		t.Fatalf("giveup remained %+v err %v", gave, err)
	}
}

func TestWorkerEmbedsFileQueue(t *testing.T) {
	st := openStore(t)
	if err := st.ReplaceFileMap(store.FileRecord{
		Checkout: "/checkout", Path: "jar.go", ContentHash: "h", IndexedAt: time.Now().UTC(),
	}, []store.Symbol{{
		Name: "Seal", Kind: "function_declaration", Line: 1, Exported: true, DocLine: "Seal closes a jar.",
	}}, nil); err != nil {
		t.Fatal(err)
	}
	syms, err := st.SymbolsForFile("/checkout", "jar.go")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.EnqueueFileEmbed("/checkout", "jar.go", index.FileEmbedHash(index.FileEmbedText("jar.go", syms))); err != nil {
		t.Fatal(err)
	}
	w := &Worker{Stores: []*store.Store{st}, Embedder: &FakeEmbedder{Dim: 4}, Model: "test"}
	n, err := w.Run(context.Background(), WorkerOptions{Once: true, Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("embedded %d", n)
	}
	hash, ok, err := st.FileVectorHash("/checkout", "jar.go")
	if err != nil || !ok || hash == "" || hash == "hash" {
		t.Fatalf("vector ok=%v hash=%q err=%v", ok, hash, err)
	}
	depth, _ := st.FileQueueDepth()
	if depth != 0 {
		t.Fatalf("file queue %d", depth)
	}
}

func TestWorkerFileEmbedsOverlap(t *testing.T) {
	st := openStore(t)
	for _, path := range []string{"a.go", "b.go"} {
		if err := st.ReplaceFileMap(store.FileRecord{
			Checkout: "/checkout", Path: path, ContentHash: path, IndexedAt: time.Now().UTC(),
		}, []store.Symbol{{Name: "F", Kind: "function_declaration", Line: 1, Exported: true}}, nil); err != nil {
			t.Fatal(err)
		}
		syms, err := st.SymbolsForFile("/checkout", path)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.EnqueueFileEmbed("/checkout", path, index.FileEmbedHash(index.FileEmbedText(path, syms))); err != nil {
			t.Fatal(err)
		}
	}
	var current, peak atomic.Int32
	w := &Worker{
		Stores: []*store.Store{st},
		Model:  "test",
		Embedder: embedFunc(func(context.Context, string) ([]float32, error) {
			n := current.Add(1)
			for {
				old := peak.Load()
				if n <= old || peak.CompareAndSwap(old, n) {
					break
				}
			}
			time.Sleep(40 * time.Millisecond)
			current.Add(-1)
			return []float32{1, 0, 0, 0}, nil
		}),
	}
	n, err := w.Run(context.Background(), WorkerOptions{Once: true, Concurrency: 2})
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("embedded %d", n)
	}
	if peak.Load() < 2 {
		t.Fatalf("peak in-flight %d, want 2", peak.Load())
	}
}

func TestWorkerSkipsStaleRecordVector(t *testing.T) {
	st := openStore(t)
	upsertQueued(t, st, "rec_stale", "Original")
	rec, ok, err := st.GetRecordByID("rec_stale")
	if err != nil || !ok {
		t.Fatal(err)
	}
	original := rec.ContentHash
	w := &Worker{
		Stores: []*store.Store{st},
		Model:  "test",
		Embedder: embedFunc(func(context.Context, string) ([]float32, error) {
			updated := *rec
			updated.Body = "newer body"
			updated.ContentHash = ""
			if err := st.UpsertRecord(&updated); err != nil {
				return nil, err
			}
			return []float32{1, 0, 0, 0}, nil
		}),
	}
	committed, err := w.processOne(context.Background(), st, store.QueueItem{RecordID: "rec_stale", TextHash: original})
	if err != nil {
		t.Fatal(err)
	}
	if committed {
		t.Fatal("stale embed was stored")
	}
	if _, _, found, err := st.GetRecordVector("rec_stale"); err != nil || found {
		t.Fatalf("vector found=%v err=%v", found, err)
	}
	items, err := st.DequeueEmbed(0)
	if err != nil || len(items) != 1 || items[0].TextHash == original {
		t.Fatalf("queue %+v err %v", items, err)
	}
}

func TestWorkerGiveupLeavesReplacedRecord(t *testing.T) {
	st := openStore(t)
	upsertQueued(t, st, "rec_stale", "Original")
	rec, ok, err := st.GetRecordByID("rec_stale")
	if err != nil || !ok {
		t.Fatal(err)
	}
	w := &Worker{
		Stores: []*store.Store{st},
		Model:  "test",
		Embedder: embedFunc(func(context.Context, string) ([]float32, error) {
			updated := *rec
			updated.Body = "newer body"
			updated.ContentHash = ""
			if err := st.UpsertRecord(&updated); err != nil {
				return nil, err
			}
			return nil, errors.New("boom")
		}),
	}
	committed, err := w.processOne(context.Background(), st, store.QueueItem{
		RecordID: "rec_stale", TextHash: rec.ContentHash, Attempts: 4,
	})
	if err != nil || committed {
		t.Fatalf("committed %v err %v", committed, err)
	}
	items, err := st.DequeueEmbed(0)
	if err != nil || len(items) != 1 || items[0].TextHash == rec.ContentHash {
		t.Fatalf("queue %+v err %v", items, err)
	}
	gave, err := st.EmbedGiveups()
	if err != nil || len(gave) != 0 {
		t.Fatalf("giveups %+v err %v", gave, err)
	}
}

func TestWorkerFinishesRecordsWhenLaterDequeueFails(t *testing.T) {
	first := openStore(t)
	second := openStore(t)
	upsertQueued(t, first, "rec_first", "First")
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	w := &Worker{Stores: []*store.Store{first, second}, Embedder: &FakeEmbedder{Dim: 4}, Model: "test"}
	n, err := w.drain(context.Background(), WorkerOptions{Concurrency: 1})
	if err == nil {
		t.Fatal("expected dequeue error")
	}
	if n != 1 {
		t.Fatalf("embedded %d", n)
	}
	if _, _, ok, err := first.GetRecordVector("rec_first"); err != nil || !ok {
		t.Fatalf("vector ok=%v err=%v", ok, err)
	}
}

func TestWorkerRetriesReplacedHash(t *testing.T) {
	st := openStore(t)
	upsertQueued(t, st, "rec_live", "Original")
	rec, ok, err := st.GetRecordByID("rec_live")
	if err != nil || !ok {
		t.Fatal(err)
	}
	var replaced atomic.Bool
	w := &Worker{
		Stores: []*store.Store{st},
		Model:  "test",
		Embedder: embedFunc(func(_ context.Context, text string) ([]float32, error) {
			if strings.Contains(text, "Original") && replaced.CompareAndSwap(false, true) {
				updated := *rec
				updated.Body = "newer body"
				updated.ContentHash = ""
				if err := st.UpsertRecord(&updated); err != nil {
					return nil, err
				}
			}
			return []float32{1, 0, 0, 0}, nil
		}),
	}
	n, err := w.Run(context.Background(), WorkerOptions{Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("embedded %d", n)
	}
	depth, err := st.QueueDepth()
	if err != nil || depth != 0 {
		t.Fatalf("queue %d err %v", depth, err)
	}
	if _, _, found, err := st.GetRecordVector("rec_live"); err != nil || !found {
		t.Fatalf("vector found=%v err=%v", found, err)
	}
}

func TestWorkerSkipsStaleFileVector(t *testing.T) {
	st := openStore(t)
	if err := st.ReplaceFileMap(store.FileRecord{
		Checkout: "/checkout", Path: "jar.go", ContentHash: "h", IndexedAt: time.Now().UTC(),
	}, []store.Symbol{{
		Name: "Seal", Kind: "function_declaration", Line: 1, Exported: true,
	}}, nil); err != nil {
		t.Fatal(err)
	}
	syms, err := st.SymbolsForFile("/checkout", "jar.go")
	if err != nil {
		t.Fatal(err)
	}
	hash := index.FileEmbedHash(index.FileEmbedText("jar.go", syms))
	if err := st.EnqueueFileEmbed("/checkout", "jar.go", hash); err != nil {
		t.Fatal(err)
	}
	w := &Worker{
		Stores: []*store.Store{st},
		Model:  "test",
		Embedder: embedFunc(func(context.Context, string) ([]float32, error) {
			if err := st.EnqueueFileEmbed("/checkout", "jar.go", "newer"); err != nil {
				return nil, err
			}
			return []float32{1, 0, 0, 0}, nil
		}),
	}
	committed, err := w.processFile(context.Background(), st, store.FileQueueItem{Checkout: "/checkout", Path: "jar.go", TextHash: hash})
	if err != nil {
		t.Fatal(err)
	}
	if committed {
		t.Fatal("stale file embed was stored")
	}
	if _, ok, err := st.FileVectorHash("/checkout", "jar.go"); err != nil || ok {
		t.Fatalf("vector ok=%v err=%v", ok, err)
	}
	items, err := st.DequeueFileEmbed()
	if err != nil || len(items) != 1 || items[0].TextHash != "newer" {
		t.Fatalf("queue %+v err %v", items, err)
	}
}

func TestWorkerFileEmbedFailureStaysQueued(t *testing.T) {
	st := openStore(t)
	queueJar(t, st)
	w := &Worker{
		Stores: []*store.Store{st},
		Model:  "test",
		Embedder: embedFunc(func(_ context.Context, text string) ([]float32, error) {
			if strings.Contains(text, "Seal") {
				return nil, errors.New("boom")
			}
			return []float32{1, 0, 0, 0}, nil
		}),
	}
	n, err := w.Run(context.Background(), WorkerOptions{Once: true, Concurrency: 1})
	if err == nil || n != 0 {
		t.Fatalf("embedded %d err %v", n, err)
	}
	item, ok, err := st.FileEmbedQueueItem("/checkout", "jar.go")
	if err != nil || !ok || item.Attempts != 1 || item.LastError != "boom" {
		t.Fatalf("queue %+v ok %v err %v", item, ok, err)
	}
	if _, found, err := st.FileVectorHash("/checkout", "jar.go"); err != nil || found {
		t.Fatalf("vector found=%v err=%v", found, err)
	}
}

func TestWorkerFileEmbedGiveupDropsQueue(t *testing.T) {
	st := openStore(t)
	queueJar(t, st)
	for range 4 {
		if err := st.FailFileQueueItem("/checkout", "jar.go", "boom"); err != nil {
			t.Fatal(err)
		}
	}
	live, ok, err := st.FileEmbedQueueItem("/checkout", "jar.go")
	if err != nil || !ok || live.Attempts != 4 {
		t.Fatalf("attempts %+v ok %v err %v", live, ok, err)
	}
	w := &Worker{
		Stores: []*store.Store{st},
		Model:  "test",
		Embedder: embedFunc(func(context.Context, string) ([]float32, error) {
			return nil, errors.New("boom")
		}),
	}
	committed, err := w.processFile(context.Background(), st, live)
	if err != nil || committed {
		t.Fatalf("committed %v err %v", committed, err)
	}
	depth, err := st.FileQueueDepth()
	if err != nil || depth != 0 {
		t.Fatalf("queue %d err %v", depth, err)
	}
	gave, err := st.FileEmbedGiveups()
	if err != nil || len(gave) != 1 || gave[0].Path != "jar.go" || gave[0].Error != "boom" {
		t.Fatalf("giveups %+v err %v", gave, err)
	}
}

func TestWorkerDropsFileWithNoSymbols(t *testing.T) {
	st := openStore(t)
	if err := st.ReplaceFileMap(store.FileRecord{
		Checkout: "/checkout", Path: "empty.go", ContentHash: "h", IndexedAt: time.Now().UTC(),
	}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.EnqueueFileEmbed("/checkout", "empty.go", "anything"); err != nil {
		t.Fatal(err)
	}
	w := &Worker{
		Stores: []*store.Store{st},
		Model:  "test",
		Embedder: embedFunc(func(context.Context, string) ([]float32, error) {
			return nil, errors.New("should not embed")
		}),
	}
	committed, err := w.processFile(context.Background(), st, store.FileQueueItem{
		Checkout: "/checkout", Path: "empty.go", TextHash: "anything",
	})
	if err != nil || committed {
		t.Fatalf("committed %v err %v", committed, err)
	}
	depth, err := st.FileQueueDepth()
	if err != nil || depth != 0 {
		t.Fatalf("queue %d err %v", depth, err)
	}
}

func queueJar(t *testing.T, st *store.Store) {
	t.Helper()
	if err := st.ReplaceFileMap(store.FileRecord{
		Checkout: "/checkout", Path: "jar.go", ContentHash: "h", IndexedAt: time.Now().UTC(),
	}, []store.Symbol{{
		Name: "Seal", Kind: "function_declaration", Line: 1, Exported: true,
	}}, nil); err != nil {
		t.Fatal(err)
	}
	syms, err := st.SymbolsForFile("/checkout", "jar.go")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.EnqueueFileEmbed("/checkout", "jar.go", index.FileEmbedHash(index.FileEmbedText("jar.go", syms))); err != nil {
		t.Fatal(err)
	}
}

func upsertQueued(t *testing.T, st *store.Store, id, title string) {
	t.Helper()
	rec := &record.Record{
		ID:         id,
		Slug:       id,
		Type:       record.TypeDecision,
		Scope:      record.ScopeRepo,
		Title:      title,
		Status:     record.StatusAccepted,
		Body:       title + " body",
		SourcePath: "docs/decisions/" + id + ".md",
	}
	if err := st.UpsertRecord(rec); err != nil {
		t.Fatal(err)
	}
}
