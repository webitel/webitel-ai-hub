package session

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

const (
	// pause is how long nothing comes from the provider before a conversation in
	// which somebody seems to speak counts as paused.
	pause = 5 * time.Second
	// resultSends is how many times the model gets one result.
	resultSends = 2
)

// untoldResults are the results of background functions that the person has to hear
// about. A provider may keep silent about a result that comes between two turns, or
// answer another question instead. So the model gets the result when the conversation
// pauses, and once more, as text, if it says nothing.
type untoldResults struct {
	items []untoldResult
	clock *time.Timer
	// listening is true from the words of the person to the answer of the model.
	listening bool
	last      time.Time // of the provider events
}

type untoldResult struct {
	aiprovider.ToolResult

	args json.RawMessage
	sent int // times
}

func newUntoldResults() untoldResults {
	u := untoldResults{clock: time.NewTimer(time.Hour)}
	u.clock.Stop()

	return u
}

func (u *untoldResults) empty() bool { return len(u.items) == 0 }

func (u *untoldResults) drop() {
	u.items = nil
	u.clock.Stop()
}

// follow keeps track of who speaks.
func (u *untoldResults) follow(event aiprovider.Event) {
	u.last = time.Now()

	switch {
	case event.Type == aiprovider.EventAudioOut:
		// After words of the person it is the answer to them.
		if !u.listening {
			u.items = slices.DeleteFunc(u.items, func(i untoldResult) bool { return i.sent > 0 })
		}

		u.listening = false
	case event.Type == aiprovider.EventInterrupted, event.Role == aiprovider.RoleUser:
		u.listening = true
	}
}

// backgroundResult passes a result to the model now or in a pause, as it is scheduled.
func (r *run) backgroundResult(result aiprovider.ToolResult, args json.RawMessage) error {
	untold := untoldResult{ToolResult: result, args: args}

	switch {
	case result.Scheduling == aiprovider.ToolSchedulingSilent || r.finishing.Load():
		untold.Scheduling = aiprovider.ToolSchedulingSilent

		return r.pass(&untold)
	case result.Scheduling == aiprovider.ToolSchedulingInterrupt:
		if err := r.pass(&untold); err != nil {
			return err
		}

		r.untold.last = time.Now()
		r.responding = true
	}

	r.untold.items = append(r.untold.items, untold)

	return nil
}

// pass sends a result as the answer to the call, which a provider takes once, and
// after that as text.
func (r *run) pass(result *untoldResult) error {
	result.sent++

	if result.sent == 1 {
		return r.live.Session.SendToolResults(r.ctx, []aiprovider.ToolResult{result.ToolResult})
	}

	text, err := aiprovider.ToolResultText(result.Name, result.args, result.Output)
	if err != nil {
		return err
	}

	return r.live.Session.SendText(r.ctx, text)
}

// awaitPause sets the clock to the moment when the model may get the results.
func (r *run) awaitPause() {
	if r.untold.empty() {
		r.untold.clock.Stop()

		return
	}

	at := later(r.audible, time.Now())
	if r.responding || r.untold.listening {
		at = later(at, r.untold.last.Add(pause))
	}

	r.untold.clock.Reset(time.Until(at))
}

// tell passes the results that the model has not spoken about.
func (r *run) tell() error {
	left := r.untold.items[:0]

	for _, item := range r.untold.items {
		if item.sent > 0 {
			r.service.log.WarnContext(r.ctx, "the model said nothing about a function result",
				"dialog_id", r.ID, "function", item.Name, "sent", item.sent)
		}

		if item.sent == resultSends {
			continue
		}

		if err := r.pass(&item); err != nil {
			return err
		}

		left = append(left, item)
	}

	r.untold.items = left
	r.untold.last = time.Now()

	// If the model will not speak, it is the silence of the person that counts.
	if r.responding = len(left) > 0; !r.responding {
		r.arm()
	}

	return nil
}
