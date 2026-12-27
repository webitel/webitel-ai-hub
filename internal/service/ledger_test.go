package service_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/service"
)

// ledgerRows is a table with a primary key.
type ledgerRows struct {
	mu      sync.Mutex
	rows    map[uuid.UUID]*model.LedgerRecord
	batches int
	// broken fails an insert; lost fails it after the rows are saved.
	broken, lost bool
}

func (s *ledgerRows) Insert(_ context.Context, records []*model.LedgerRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.broken {
		return errors.New("no connection")
	}

	s.batches++

	for _, r := range records {
		s.rows[r.ID] = r
	}

	if s.lost {
		return errors.New("the answer was lost")
	}

	return nil
}

func (*ledgerRows) EraseExpiredContent(context.Context, int) (int64, error) { return 0, nil }

func (s *ledgerRows) set(broken, lost bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.broken, s.lost = broken, lost
}

func (s *ledgerRows) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.rows)
}

func newLedger(t *testing.T) (*service.Ledger, *ledgerRows) {
	t.Helper()

	rows := &ledgerRows{rows: make(map[uuid.UUID]*model.LedgerRecord)}

	ledger, err := service.NewLedger(rows, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}

	return ledger, rows
}

func add(ledger *service.Ledger, n int) {
	for range n {
		ledger.Add(context.Background(), &model.LedgerRecord{ID: uuid.New()})
	}
}

func TestLedgerWritesInTheBackgroundAndOnStop(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ledger, rows := newLedger(t)
		ledger.Start()

		add(ledger, 3)
		time.Sleep(2 * time.Second)
		synctest.Wait()

		if got := rows.count(); got != 3 {
			t.Errorf("after the interval: %d rows, want 3", got)
		}

		add(ledger, 2)

		if err := ledger.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}

		if got := rows.count(); got != 5 {
			t.Errorf("after the stop: %d rows, want 5", got)
		}
	})
}

func TestLedgerKeepsRecordsWhileTheDatabaseFails(t *testing.T) {
	t.Parallel()

	ledger, rows := newLedger(t)
	add(ledger, 1200)

	rows.set(true, false)

	if err := ledger.Flush(t.Context()); err == nil {
		t.Fatal("a failed write is not reported")
	}

	rows.set(false, true)

	if err := ledger.Flush(t.Context()); err == nil {
		t.Fatal("a lost answer is not reported")
	}

	rows.set(false, false)

	if err := ledger.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}

	// 500 with a lost answer, then 500, 500 and 200.
	if rows.count() != 1200 || rows.batches != 4 {
		t.Errorf("rows = %d in %d batches, want 1200 in 4", rows.count(), rows.batches)
	}
}

func TestLedgerBufferIsBounded(t *testing.T) {
	t.Parallel()

	ledger, rows := newLedger(t)

	const mib = 1 << 20

	for range 70 {
		text := strings.Repeat("a", mib)
		now := time.Now()
		ledger.Add(t.Context(), &model.LedgerRecord{ID: uuid.New(), RequestContent: &text, ContentExpireAt: &now})
	}

	if err := ledger.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}

	withContent := 0

	for _, r := range rows.rows {
		if r.RequestContent != nil {
			withContent++
		} else if r.ContentExpireAt != nil {
			t.Error("a record without content has an expiry")
		}
	}

	if len(rows.rows) != 70 || withContent != 64 {
		t.Errorf("%d records, %d with content; want 70 and 64", len(rows.rows), withContent)
	}

	add(ledger, 50_000)

	if err := ledger.Check(t.Context()); err == nil {
		t.Error("a full buffer passes the check")
	}

	add(ledger, 1)

	if err := ledger.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}

	if got := rows.count(); got != 50_070 {
		t.Errorf("rows = %d, want the record over the limit dropped", got)
	}

	if err := ledger.Check(t.Context()); err != nil {
		t.Errorf("after the flush: %v", err)
	}
}
