package hub

import (
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
)

// ErrTooManySessions says the hub is at its session cap.
var ErrTooManySessions = errors.New("hub: too many open sessions")

// SessionInfo describes an open session for a listing.
type SessionInfo struct {
	ID         uuid.UUID
	Profile    string
	Provider   string
	Model      string
	Kind       Kind
	State      string // chat: "idle", "streaming", "waiting_tools"; voice: "opening", "live"
	Turns      int
	Started    time.Time
	LastActive time.Time
}

// tracked is a session the hub lists.
type tracked interface {
	ID() uuid.UUID
	info() SessionInfo
}

// sessions tracks the open sessions of one hub. It is the only shared mutable
// state between sessions; each session owns the rest of its own.
type sessions struct {
	idle time.Duration
	max  int

	mu   sync.Mutex
	byID map[uuid.UUID]tracked
}

func newSessions(idle time.Duration, maxOpen int) *sessions {
	return &sessions{idle: idle, max: maxOpen, byID: make(map[uuid.UUID]tracked)}
}

func (m *sessions) add(s tracked) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.max > 0 && len(m.byID) >= m.max {
		return ErrTooManySessions
	}

	m.byID[s.ID()] = s

	return nil
}

func (m *sessions) remove(id uuid.UUID) {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.byID, id)
}

func (m *sessions) list() []SessionInfo {
	m.mu.Lock()
	open := make([]tracked, 0, len(m.byID))

	for _, s := range m.byID {
		open = append(open, s)
	}

	m.mu.Unlock()

	// Ask each session outside the lock: a session never holds its own lock
	// while it takes this one, and this one never holds it while asking.
	infos := make([]SessionInfo, 0, len(open))
	for _, s := range open {
		infos = append(infos, s.info())
	}

	sort.Slice(infos, func(i, j int) bool {
		if !infos[i].Started.Equal(infos[j].Started) {
			return infos[i].Started.Before(infos[j].Started)
		}

		return infos[i].ID.String() < infos[j].ID.String()
	})

	return infos
}

func (m *sessions) get(id uuid.UUID) (tracked, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	s, ok := m.byID[id]

	return s, ok
}

// ChatSession returns the open chat session with the id, so a later request
// can reach a session an earlier one opened. A closed or unknown id is not found.
func (h *Hub) ChatSession(id uuid.UUID) (*ChatSession, bool) {
	t, ok := h.sessions.get(id)
	if !ok {
		return nil, false
	}

	s, ok := t.(*ChatSession)

	return s, ok
}
