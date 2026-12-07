package static

import (
	"slices"
	"sync"

	"github.com/google/uuid"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
)

// MemLedger keeps the newest records in memory. A record with an ID it has
// already seen is the same call and is ignored, so a retried write is harmless.
type MemLedger struct {
	max int

	mu   sync.Mutex
	recs []hub.UsageRecord // oldest first
	seen map[uuid.UUID]struct{}
}

// NewMemLedger keeps at most max records; older ones are dropped, and their
// IDs forgotten, so memory stays bounded.
func NewMemLedger(maxRecords int) *MemLedger {
	return &MemLedger{max: maxRecords, seen: make(map[uuid.UUID]struct{})}
}

// Record implements hub.Ledger.
func (l *MemLedger) Record(r hub.UsageRecord) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if _, dup := l.seen[r.ID]; dup {
		return
	}

	l.seen[r.ID] = struct{}{}
	l.recs = append(l.recs, r)

	for l.max > 0 && len(l.recs) > l.max {
		delete(l.seen, l.recs[0].ID)
		l.recs = l.recs[1:]
	}
}

// List returns the records, newest first. The slice is the caller's.
func (l *MemLedger) List() []hub.UsageRecord {
	l.mu.Lock()
	defer l.mu.Unlock()

	out := slices.Clone(l.recs)
	slices.Reverse(out)

	return out
}
