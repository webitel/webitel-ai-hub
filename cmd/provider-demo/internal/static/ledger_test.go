package static_test

import (
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/static"
)

func rec(model string) hub.UsageRecord {
	return hub.UsageRecord{ID: uuid.New(), Model: model}
}

func TestMemLedger_listsNewestFirst(t *testing.T) {
	l := static.NewMemLedger(10)
	l.Record(rec("a"))
	l.Record(rec("b"))

	got := l.List()
	if len(got) != 2 || got[0].Model != "b" || got[1].Model != "a" {
		t.Fatalf("list = %+v", got)
	}
}

func TestMemLedger_aSecondRecordWithTheSameIDIsTheFirst(t *testing.T) {
	l := static.NewMemLedger(10)
	r := rec("a")

	l.Record(r)

	r.Model = "changed"
	l.Record(r)

	if got := l.List(); len(got) != 1 || got[0].Model != "a" {
		t.Fatalf("list = %+v", got)
	}
}

func TestMemLedger_keepsTheNewestWhenFull(t *testing.T) {
	l := static.NewMemLedger(2)
	first := rec("a")

	l.Record(first)
	l.Record(rec("b"))
	l.Record(rec("c"))

	got := l.List()
	if len(got) != 2 || got[0].Model != "c" || got[1].Model != "b" {
		t.Fatalf("list = %+v", got)
	}

	// The dropped record's ID is forgotten, so memory stays bounded.
	l.Record(first)

	if got := l.List(); len(got) != 2 || got[0].Model != "a" {
		t.Fatalf("a record that left the window is new again: %+v", got)
	}
}

func TestMemLedger_listIsACopy(t *testing.T) {
	l := static.NewMemLedger(10)
	l.Record(rec("a"))

	got := l.List()
	got[0].Model = "mutated"

	if l.List()[0].Model != "a" {
		t.Fatal("the caller changed the ledger through the list")
	}
}

func TestMemLedger_concurrentRecordsAreSafe(t *testing.T) {
	l := static.NewMemLedger(1000)

	var wg sync.WaitGroup

	for range 100 {
		wg.Add(1)

		go func() {
			defer wg.Done()

			l.Record(rec("x"))

			_ = l.List()
		}()
	}

	wg.Wait()

	if len(l.List()) != 100 {
		t.Fatalf("records = %d, want 100", len(l.List()))
	}
}
