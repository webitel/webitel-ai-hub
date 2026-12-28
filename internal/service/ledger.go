package service

import (
	"context"
	stderrors "errors"
	"log/slog"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/store"
)

const (
	ledgerBatch         = 500
	ledgerFlushInterval = time.Second
	ledgerWriteTimeout  = 10 * time.Second
	// ledgerCapacity and ledgerContentCapacity bound the memory of an instance
	// whose database does not answer.
	ledgerCapacity        = 50_000
	ledgerContentCapacity = 64 << 20

	contentEraseInterval = 10 * time.Minute
	contentEraseBatch    = 1000

	reasonDatabase   = "database"
	reasonBufferFull = "buffer_full"
)

// Ledger records the calls to providers. A call only adds its record to a
// buffer; a background loop writes the buffer in batches. Records that were not
// written yet are lost if the process dies.
type Ledger struct {
	store  store.LedgerStore
	log    *slog.Logger
	errors metric.Int64Counter

	mu      sync.Mutex
	buffer  []*model.LedgerRecord
	content int // bytes of content in buffer

	writing sync.Mutex    // one batch at a time
	ready   chan struct{} // a full batch waits
	stop    chan struct{}
	loops   sync.WaitGroup
}

func NewLedger(records store.LedgerStore, log *slog.Logger) (*Ledger, error) {
	l := &Ledger{store: records, log: log, ready: make(chan struct{}, 1), stop: make(chan struct{})}

	meter := otel.Meter(instrumentation)

	counter, counterErr := meter.Int64Counter(metricLedgerErrors, metric.WithUnit("{record}"),
		metric.WithDescription("Ledger records that failed to be written, by reason."))
	_, gaugeErr := meter.Int64ObservableGauge(metricLedgerBuffer, metric.WithUnit("{record}"),
		metric.WithDescription("Ledger records that wait to be written."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(int64(l.size()))

			return nil
		}))

	l.errors = counter

	return l, stderrors.Join(counterErr, gaugeErr)
}

// Add queues a record. It never blocks a call: when the buffer is full the
// record is dropped and counted.
func (l *Ledger) Add(ctx context.Context, r *model.LedgerRecord) {
	l.mu.Lock()

	full := len(l.buffer) >= ledgerCapacity
	if !full {
		if l.content+r.ContentSize() > ledgerContentCapacity {
			r.DropContent()
		}

		l.buffer = append(l.buffer, r)
		l.content += r.ContentSize()
	}

	batchReady := len(l.buffer) >= ledgerBatch

	l.mu.Unlock()

	if full {
		l.errors.Add(ctx, 1, metric.WithAttributes(attrReason.String(reasonBufferFull)))
	}

	if !batchReady {
		return
	}

	select {
	case l.ready <- struct{}{}:
	default:
	}
}

// Check fails while new records are being dropped.
func (l *Ledger) Check(context.Context) error {
	if l.size() >= ledgerCapacity {
		return errors.New("the ledger buffer is full")
	}

	return nil
}

func (l *Ledger) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	return len(l.buffer)
}

// Start runs the background loops until Stop.
func (l *Ledger) Start() {
	l.loops.Go(func() {
		l.every(ledgerFlushInterval, l.ready, l.Flush)
	})
	l.loops.Go(func() { l.every(contentEraseInterval, nil, l.EraseExpiredContent) })
}

// Stop ends the loops and writes what is left. The calls must have ended.
func (l *Ledger) Stop(ctx context.Context) error {
	close(l.stop)
	l.loops.Wait()

	return l.Flush(ctx)
}

func (l *Ledger) every(interval time.Duration, wake <-chan struct{}, do func(context.Context) error) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	ctx := context.Background()

	for {
		select {
		case <-l.stop:
			return
		case <-ticker.C:
		case <-wake:
		}

		if err := do(ctx); err != nil {
			l.log.ErrorContext(ctx, "background work of the ledger failed and will be repeated", "error", err)
		}
	}
}

// Flush writes the buffer in batches. The batch that failed stays in the
// buffer; its ids make a repeated insert harmless.
func (l *Ledger) Flush(ctx context.Context) error {
	l.writing.Lock()
	defer l.writing.Unlock()

	for {
		l.mu.Lock()
		batch := l.buffer[:min(len(l.buffer), ledgerBatch)]
		l.mu.Unlock()

		if len(batch) == 0 {
			return nil
		}

		if err := l.write(ctx, batch); err != nil {
			l.errors.Add(ctx, int64(len(batch)), metric.WithAttributes(attrReason.String(reasonDatabase)))

			return err
		}

		l.remove(len(batch))
	}
}

func (l *Ledger) write(ctx context.Context, batch []*model.LedgerRecord) error {
	ctx, cancel := context.WithTimeout(ctx, ledgerWriteTimeout)
	defer cancel()

	return l.store.Insert(ctx, batch)
}

// remove drops the first n records, which are written.
func (l *Ledger) remove(n int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	for _, r := range l.buffer[:n] {
		l.content -= r.ContentSize()
	}

	// A new array lets the written records go.
	l.buffer = append([]*model.LedgerRecord(nil), l.buffer[n:]...)
}

// EraseExpiredContent erases the content whose time is up and keeps the records.
// Several instances can do it at once.
func (l *Ledger) EraseExpiredContent(ctx context.Context) error {
	for {
		erased, err := l.store.EraseExpiredContent(ctx, contentEraseBatch)
		if err != nil || erased < contentEraseBatch {
			return err
		}
	}
}
