package session

import (
	"context"
	"sync"
)

// chunk is the most audio of one message. mod_grpc skips messages over
// 104312 bytes. It is even, so a sample is never cut.
const chunk = 64 << 10

// Output is one message to the call: audio, or an order to drop what is
// not played yet.
type Output struct {
	Audio    []byte
	StopTalk bool
}

// queue holds the speech of the model until the audio stream takes it. A
// model speaks faster than real time, and an interruption drops the rest.
type queue struct {
	mu     sync.Mutex
	items  []Output
	closed bool
	wake   chan struct{}
}

func newQueue() *queue { return &queue{wake: make(chan struct{}, 1)} }

func (q *queue) play(pcm []byte) {
	q.update(func() {
		for len(pcm) > 0 {
			n := min(len(pcm), chunk)
			q.items = append(q.items, Output{Audio: pcm[:n]})
			pcm = pcm[n:]
		}
	})
}

// silence drops the queued speech and stops the one that is being played.
func (q *queue) silence() {
	q.update(func() { q.items = []Output{{StopTalk: true}} })
}

func (q *queue) close() {
	q.update(func() { q.closed = true })
}

func (q *queue) update(change func()) {
	q.mu.Lock()
	change()
	q.mu.Unlock()

	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// next has one caller. It returns false after the last item of a closed queue.
func (q *queue) next(ctx context.Context) (Output, bool) {
	for {
		q.mu.Lock()

		if len(q.items) > 0 {
			item := q.items[0]
			q.items = q.items[1:]
			q.mu.Unlock()

			return item, true
		}

		closed := q.closed
		q.mu.Unlock()

		if closed {
			return Output{}, false
		}

		select {
		case <-ctx.Done():
			return Output{}, false
		case <-q.wake:
		}
	}
}
