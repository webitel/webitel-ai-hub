package hub_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestSessions_listsActiveSessionsUntilClosed(t *testing.T) {
	h, _ := newHub(t, vendor{llm: &sequenceLLM{}})

	a := openChat(t, h, hub.ChatOptions{})
	b := openChat(t, h, hub.ChatOptions{})

	infos := h.Sessions()
	if len(infos) != 2 {
		t.Fatalf("sessions = %+v", infos)
	}

	got := map[uuid.UUID]hub.SessionInfo{infos[0].ID: infos[0], infos[1].ID: infos[1]}
	if i, ok := got[a.ID()]; !ok || i.Profile != "chat" || i.Provider != "vendor" || i.Model != "chat-1" ||
		i.Kind != hub.KindChat || i.State != "idle" {
		t.Fatalf("info of a = %+v (ok=%v)", i, ok)
	}

	_ = a.Close()

	if infos := h.Sessions(); len(infos) != 1 || infos[0].ID != b.ID() {
		t.Fatalf("after closing a: %+v", infos)
	}
}

func TestSessions_droppedConnectionClosesTheSessionAndRecordsIt(t *testing.T) {
	h, l := newHub(t, vendor{llm: &sequenceLLM{}})
	ctx, drop := context.WithCancel(context.Background())

	if _, err := h.OpenChat(ctx, "chat", hub.ChatOptions{}); err != nil {
		t.Fatalf("OpenChat: %v", err)
	}

	drop()

	eventually(t, "the session to close", func() bool { return len(h.Sessions()) == 0 })
	eventually(t, "the record", func() bool { return len(l.all()) == 1 })
}

func TestSessions_idleSessionIsClosedWithAnErrorRecord(t *testing.T) {
	h, l := newHub(t, vendor{llm: &sequenceLLM{}}, hub.WithIdleTimeout(20*time.Millisecond))
	s := openChat(t, h, hub.ChatOptions{})

	eventually(t, "the idle timeout", func() bool { return len(h.Sessions()) == 0 })
	eventually(t, "the record", func() bool { return len(l.all()) == 1 })

	if r := l.all()[0]; r.Outcome != hub.OutcomeError || !strings.Contains(r.Err, hub.ErrIdleTimeout.Error()) {
		t.Fatalf("record = %+v", r)
	}

	if err := s.Send("late"); !errors.Is(err, hub.ErrClosed) {
		t.Fatalf("Send after the timeout: %v", err)
	}
}

func TestSessions_activityKeepsASessionAlive(t *testing.T) {
	turns := make([][]aiprovider.LLMEvent, 4)
	for i := range turns {
		turns[i] = streamOf("ok", tokens(1, 1))
	}

	h, _ := newHub(t, vendor{llm: &sequenceLLM{turns: turns}}, hub.WithIdleTimeout(150*time.Millisecond))
	s := openChat(t, h, hub.ChatOptions{})

	for range turns {
		time.Sleep(60 * time.Millisecond)

		if err := s.Send("ping"); err != nil {
			t.Fatalf("a session that is used must not time out: %v", err)
		}

		readTurn(t, s)
	}
}

func TestSessions_capRejectsTheNextOneWithoutBillingAndFreesOnClose(t *testing.T) {
	h, l := newHub(t, vendor{llm: &sequenceLLM{}}, hub.WithMaxSessions(1))
	first := openChat(t, h, hub.ChatOptions{})

	if _, err := h.OpenChat(context.Background(), "chat", hub.ChatOptions{}); !errors.Is(err, hub.ErrTooManySessions) {
		t.Fatalf("err = %v, want ErrTooManySessions", err)
	}

	if len(l.all()) != 0 {
		t.Fatalf("a rejected open is not a call: %+v", l.all())
	}

	_ = first.Close()

	if _, err := h.OpenChat(context.Background(), "chat", hub.ChatOptions{}); err != nil {
		t.Fatalf("a slot was freed: %v", err)
	}
}

func TestSessions_manyConcurrentSessionsDoNotInterfere(t *testing.T) {
	h, l := newHub(t, vendor{llm: scriptedLLM{events: streamOf("hi", tokens(2, 1))}})

	const n = 50

	var wg sync.WaitGroup

	for range n {
		wg.Add(1)

		go func() {
			defer wg.Done()

			s, err := h.OpenChat(context.Background(), "chat", hub.ChatOptions{})
			if err != nil {
				t.Errorf("OpenChat: %v", err)

				return
			}

			if err := s.Send("hi"); err != nil {
				t.Errorf("Send: %v", err)
			}

			if _, err := s.Recv(context.Background()); err != nil {
				t.Errorf("Recv: %v", err)
			}

			_ = s.Close()
		}()
	}

	wg.Wait()

	seen := map[uuid.UUID]bool{}
	for _, r := range l.all() {
		seen[r.ID] = true
	}

	if len(l.all()) != n || len(seen) != n || len(h.Sessions()) != 0 {
		t.Fatalf("records = %d, distinct = %d, open = %d", len(l.all()), len(seen), len(h.Sessions()))
	}
}

func TestHub_chatSessionFindsAnOpenSessionByID(t *testing.T) {
	h, _ := newHub(t, vendor{llm: &sequenceLLM{}})
	s := openChat(t, h, hub.ChatOptions{})

	got, ok := h.ChatSession(s.ID())
	if !ok || got != s {
		t.Fatalf("ChatSession(open) = %v, %v; want the opened session", got, ok)
	}

	if _, ok := h.ChatSession(uuid.New()); ok {
		t.Fatal("an unknown id must not be found")
	}

	_ = s.Close()

	if _, ok := h.ChatSession(s.ID()); ok {
		t.Fatal("a closed session must not be found")
	}
}
