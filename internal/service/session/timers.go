package session

import (
	"time"

	"github.com/google/uuid"
)

// silenceTimers tell the caller that the person has been silent for a while.
type silenceTimers struct {
	timers []Timer
	due    map[string]time.Time // of the running ones, by name
	clock  *time.Timer          // the next of due
	fired  map[string]string    // and not answered: id to name
	// held is true when the timers wait for the functions in the background.
	held bool
}

func newSilenceTimers(timers []Timer) silenceTimers {
	t := silenceTimers{
		timers: timers, due: make(map[string]time.Time), clock: time.NewTimer(time.Hour), fired: make(map[string]string),
	}
	t.clock.Stop()

	return t
}

func (t *silenceTimers) running() bool { return len(t.due) > 0 }

func (t *silenceTimers) start(silent time.Time) {
	for _, timer := range t.timers {
		t.due[timer.Name] = silent.Add(timer.After)
	}

	t.wind()
}

func (t *silenceTimers) stop() {
	t.held = false
	clear(t.due)
	t.clock.Stop()
}

// wind sets the clock to the next timer.
func (t *silenceTimers) wind() {
	var next time.Time

	for _, at := range t.due {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}

	if !next.IsZero() {
		t.clock.Reset(time.Until(next))
	}
}

// fire returns the timers that are due.
func (t *silenceTimers) fire(now time.Time) []Timeout {
	var timeouts []Timeout

	for _, timer := range t.timers {
		at, ok := t.due[timer.Name]
		if !ok || at.After(now) {
			continue
		}

		delete(t.due, timer.Name)

		timeout := Timeout{ID: uuid.NewString(), Name: timer.Name}
		t.fired[timeout.ID] = timeout.Name
		timeouts = append(timeouts, timeout)
	}

	t.wind()

	return timeouts
}

// answered returns the name of a fired timer. Each is answered once.
func (t *silenceTimers) answered(id string) (string, bool) {
	name, ok := t.fired[id]
	delete(t.fired, id)

	return name, ok
}

// arm starts the timers after a turn of the model, when the person has heard it.
// While a function runs in the background, the person may be waiting for it: the
// timers are held until the model tells its result.
func (r *run) arm() {
	r.timers.stop()

	if r.finishing.Load() {
		return
	}

	held := !r.untold.empty()
	for _, tool := range r.tools {
		held = held || tool.background
	}

	if r.timers.held = held; !held {
		r.timers.start(later(r.audible, time.Now()))
	}
}

// fire reports the timers that are due.
func (r *run) fire(now time.Time) error {
	for _, timeout := range r.timers.fire(now) {
		if err := r.send(Event{Timeout: &timeout}); err != nil {
			return err
		}
	}

	return nil
}

func (r *run) timeoutReply(reply TimeoutReply) error {
	name, ok := r.timers.answered(reply.ID)
	if !ok {
		r.service.log.WarnContext(r.ctx, "a reply to an unknown timeout was ignored",
			"dialog_id", r.ID, "timeout_id", reply.ID)

		return nil
	}

	if reply.Output == "" {
		return nil
	}

	r.dialog.add(dialogEntry{Event: "timeout " + name, Text: reply.Output})

	r.responding = true

	return r.live.Session.SendText(r.ctx, reply.Output)
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}

	return b
}
