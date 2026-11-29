package critic

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/bwireman/archivist/internal/record"
)

func TestLastingAccuracyChangesWhenNegativesIncluded(t *testing.T) {
	always := func(context.Context, string, string) (Result, error) {
		return Result{Type: "decision", Lasting: true, OK: true}, nil
	}
	records := []Item{
		{Title: "a", Body: "b", GoldType: "decision", GoldLasting: true, ScoreType: true},
		{Title: "c", Body: "d", GoldType: "decision", GoldLasting: true, ScoreType: true},
	}
	raw := strings.Join([]string{
		`{"class":"code","title":"sym","body":"a doc comment that lives only in code"}`,
		`{"class":"error","title":"once","body":"this session's command failed once"}`,
	}, "\n") + "\n"
	negs, err := LoadNegatives(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	without, err := Measure(context.Background(), records, always)
	if err != nil {
		t.Fatal(err)
	}
	with, err := Measure(context.Background(), append(records, negs...), always)
	if err != nil {
		t.Fatal(err)
	}
	if without.LastingAccuracy == with.LastingAccuracy {
		t.Fatalf("lasting accuracy unchanged: %v", with.LastingAccuracy)
	}
	if with.NLasting != without.NLasting+len(negs) {
		t.Fatalf("n_lasting %d want %d", with.NLasting, without.NLasting+len(negs))
	}
	if with.NType != without.NType {
		t.Fatalf("negatives scored on type: %d %d", with.NType, without.NType)
	}
}

func TestRecordsToItemsDoesNotScoreType(t *testing.T) {
	items := RecordsToItems([]*record.Record{{
		Title: "Keep the id", Body: "KEEP-NOTE-ID", Type: record.TypeRule,
		Status: record.StatusAccepted,
	}})
	if len(items) != 1 || items[0].ScoreType || !items[0].GoldLasting {
		t.Fatalf("%#v", items)
	}
}

func TestFilterCheckout(t *testing.T) {
	recs := []*record.Record{
		{Title: "here", Body: "b", Checkout: "/repo"},
		{Title: "other", Body: "b", Checkout: "/else"},
		{Title: "global", Body: "b", Checkout: ""},
	}
	got := FilterCheckout(recs, "/repo", false)
	if len(got) != 1 || got[0].Title != "here" {
		t.Fatalf("%#v", got)
	}
	if len(FilterCheckout(recs, "/repo", true)) != 3 {
		t.Fatal("all")
	}
}

func TestLoadTypeGold(t *testing.T) {
	raw := `{"title":"t","body":"b","type":"rule"}` + "\n"
	items, err := LoadTypeGold(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || !items[0].ScoreType || items[0].GoldType != "rule" {
		t.Fatalf("%#v", items)
	}
	if _, err := LoadTypeGold(strings.NewReader(`{"title":"t","body":"b","type":"nope"}` + "\n")); err == nil {
		t.Fatal("expected unknown type")
	}
	f, err := os.Open("type-gold.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	fileItems, err := LoadTypeGold(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(fileItems) < 6 {
		t.Fatalf("type-gold.jsonl n=%d", len(fileItems))
	}
}

func TestMeasureJudgeErrorKeepsPartial(t *testing.T) {
	n := 0
	judge := func(context.Context, string, string) (Result, error) {
		n++
		if n == 2 {
			return Result{}, context.Canceled
		}
		return Result{Type: "decision", Lasting: true, OK: true}, nil
	}
	items := []Item{
		{Title: "a", Body: "b", GoldType: "decision", GoldLasting: true, ScoreType: true},
		{Title: "c", Body: "d", GoldType: "decision", GoldLasting: true, ScoreType: true},
	}
	s, err := Measure(context.Background(), items, judge)
	if err == nil {
		t.Fatal("expected error")
	}
	if s.NLasting != 1 || s.NType != 1 {
		t.Fatalf("partial %#v", s)
	}
}
