package grpc_test

import (
	"context"
	"io"
	"sync"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// voiceCalls hands the sessions the service opens to their tests, by the
// instructions, which are unique in every test.
var voiceCalls sync.Map

// vendorVoice is a realtime session a test plays the model of.
type vendorVoice struct {
	endpoint aiprovider.Endpoint
	config   aiprovider.RealtimeConfig

	events    chan aiprovider.Event // closed by a test: the provider ends the session
	heard     chan []byte
	texts     chan string
	results   chan aiprovider.ToolResult
	closed    chan struct{}
	closeOnce sync.Once
}

func (v vendorCall) Open(_ context.Context, cfg aiprovider.RealtimeConfig) (aiprovider.RealtimeSession, error) {
	if err := v.fail(); err != nil {
		return nil, err
	}

	s := &vendorVoice{
		endpoint: v.ep, config: cfg, events: make(chan aiprovider.Event, 16), heard: make(chan []byte, 16),
		texts: make(chan string, 16), results: make(chan aiprovider.ToolResult, 16), closed: make(chan struct{}),
	}

	if opened, ok := voiceCalls.Load(cfg.Instructions); ok {
		opened.(chan *vendorVoice) <- s
	}

	return s, nil
}

func (s *vendorVoice) SendAudio(_ context.Context, frame []byte) error {
	s.heard <- frame

	return nil
}

func (s *vendorVoice) SendText(_ context.Context, text string) error {
	s.texts <- text

	return nil
}

func (s *vendorVoice) SendToolResults(_ context.Context, results []aiprovider.ToolResult) error {
	for _, r := range results {
		s.results <- r
	}

	return nil
}

func (s *vendorVoice) Recv(ctx context.Context) (aiprovider.Event, error) {
	select {
	case <-ctx.Done():
		return aiprovider.Event{}, ctx.Err()
	case event, ok := <-s.events:
		if !ok {
			return aiprovider.Event{}, io.EOF
		}

		return event, nil
	}
}

func (s *vendorVoice) Close() error {
	s.closeOnce.Do(func() { close(s.closed) })

	return nil
}

func (s *vendorVoice) says(text string) {
	s.events <- aiprovider.Event{Type: aiprovider.EventAudioOut, Audio: []byte(text)}

	s.events <- aiprovider.Event{Type: aiprovider.EventTranscriptPartial, Role: aiprovider.RoleAssistant, Text: text}
}

func (s *vendorVoice) hears(text string) {
	s.events <- aiprovider.Event{Type: aiprovider.EventTranscriptPartial, Role: aiprovider.RoleUser, Text: text}
}

func (s *vendorVoice) calls(id string) {
	s.events <- aiprovider.Event{
		Type: aiprovider.EventToolCall, ToolCall: &aiprovider.ToolCall{ID: id, Name: "find", Args: []byte(`{"q":"x"}`)},
	}
}

func (s *vendorVoice) event(typ aiprovider.EventType) { s.events <- aiprovider.Event{Type: typ} }
