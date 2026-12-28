package session

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// dialog is the text of a session for the ledger, kept only when the data policy of
// the profile asks for it. A nil dialog keeps nothing.
type dialog struct {
	entries [][]byte
	size    int
	limit   int
	full    bool
}

// dialogEntry is a phrase, a function call, its result or an event.
//
//nolint:tagliatelle // names as in the ai/v1 contract
type dialogEntry struct {
	Role       string          `json:"role,omitempty"`
	Event      string          `json:"event,omitempty"`
	ToolCall   string          `json:"tool_call,omitempty"`
	ToolResult string          `json:"tool_result,omitempty"`
	ID         string          `json:"id,omitempty"`
	Text       string          `json:"text,omitempty"`
	Content    json.RawMessage `json:"content,omitempty"`
}

// add keeps an entry while there is room. The first one that does not fit ends
// the text, so it has no holes.
func (d *dialog) add(entry dialogEntry) {
	if d == nil || d.full {
		return
	}

	data, err := json.Marshal(entry)
	if err != nil || d.size+len(data) > d.limit {
		data, d.full = []byte(`{"event":"truncated"}`), true
	}

	d.entries = append(d.entries, data)
	d.size += len(data)
}

// text is a JSON array, nil when nothing was said.
func (d *dialog) text() *string {
	if d == nil || len(d.entries) == 0 {
		return nil
	}

	out := make([]byte, 0, d.size+len(d.entries)+1)

	separator := byte('[')
	for _, entry := range d.entries {
		out = append(append(out, separator), entry...)
		separator = ','
	}

	return new(string(append(out, ']')))
}

// heard collects the parts of a phrase. Providers do not always mark its end,
// so the turn of the other speaker ends it as well.
func (r *run) heard(event aiprovider.Event) error {
	phrase := &r.model

	if event.Role == aiprovider.RoleUser {
		phrase = &r.person

		r.timers.stop()
	} else if err := r.phrase(aiprovider.RoleUser, &r.person); err != nil {
		return err
	}

	_, _ = phrase.WriteString(event.Text) // strings.Builder never returns an error

	if event.Type == aiprovider.EventTranscriptFinal {
		return r.phrase(event.Role, phrase)
	}

	return nil
}

func (r *run) phrases() error {
	return errors.Join(r.phrase(aiprovider.RoleUser, &r.person), r.phrase(aiprovider.RoleAssistant, &r.model))
}

func (r *run) phrase(role aiprovider.Role, parts *strings.Builder) error {
	text := strings.TrimSpace(parts.String())
	parts.Reset()

	if text == "" {
		return nil
	}

	r.dialog.add(dialogEntry{Role: string(role), Text: text})

	if !r.setup.ReturnTranscript {
		return nil
	}

	return r.send(Event{Transcript: &Transcript{Role: role, Text: text}})
}
