package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

const (
	defaultLiveInRateHz  = 16000
	defaultLiveOutRateHz = 24000
	// liveBuffer holds server frames while the caller is busy. A small buffer
	// would stall the reader and delay usage and tool frames behind audio.
	liveBuffer = 256
)

func (c *client) Open(ctx context.Context, cfg aiprovider.RealtimeConfig) (aiprovider.RealtimeSession, error) {
	model, err := c.model()
	if err != nil {
		return nil, err
	}

	lcfg, err := c.liveConfig()
	if err != nil {
		return nil, err
	}

	addDialog(lcfg, cfg)

	conn, err := c.sdk.live.Connect(ctx, model, lcfg)
	if err != nil {
		return nil, mapError(err)
	}

	s := newLiveSession(conn, cfg)
	s.tap = usageTapFrom(ctx)

	go s.pump()

	if cfg.StartMessage != "" {
		if err := s.SendText(ctx, cfg.StartMessage); err != nil {
			_ = s.Close()

			return nil, err
		}
	}

	return s, nil
}

// liveConfig builds the session setup from the settings of the profile.
// Model-specific knobs come from the keys liveOptions allows; the adapter sets only
// what Hub needs: audio out and transcripts.
func (c *client) liveConfig() (*genai.LiveConnectConfig, error) {
	var opts liveOptions
	if err := decodeOptions(c.ep.ProviderOptions, &opts); err != nil {
		return nil, err
	}

	lcfg := &genai.LiveConnectConfig{
		Temperature:              opts.Temperature,
		TopP:                     opts.TopP,
		TopK:                     opts.TopK,
		MaxOutputTokens:          opts.MaxOutputTokens,
		Seed:                     opts.Seed,
		ThinkingConfig:           opts.ThinkingConfig,
		ResponseModalities:       opts.ResponseModalities,
		SpeechConfig:             opts.SpeechConfig,
		RealtimeInputConfig:      opts.RealtimeInputConfig,
		ContextWindowCompression: opts.ContextWindowCompression,
	}

	if len(lcfg.ResponseModalities) == 0 {
		lcfg.ResponseModalities = []genai.Modality{genai.ModalityAudio}
	}

	// Empty objects, not nil: Gemini skips transcription when the field is absent.
	lcfg.InputAudioTranscription = &genai.AudioTranscriptionConfig{}
	lcfg.OutputAudioTranscription = &genai.AudioTranscriptionConfig{}

	return lcfg, nil
}

// addDialog adds what the caller of one session gives: instructions and tools.
func addDialog(lcfg *genai.LiveConnectConfig, cfg aiprovider.RealtimeConfig) {
	if cfg.Instructions != "" {
		lcfg.SystemInstruction = &genai.Content{Parts: []*genai.Part{{Text: cfg.Instructions}}}
	}

	if len(cfg.Tools) == 0 {
		return
	}

	decls := declarations(cfg.Tools)
	// Live defaults to non-blocking tools: microphone audio then cancels the
	// pending call. Hub runs tools on the host and waits for them.
	for _, d := range decls {
		d.Behavior = genai.BehaviorBlocking
	}

	lcfg.Tools = []*genai.Tool{{FunctionDeclarations: decls}}
}

type liveItem struct {
	msg *genai.LiveServerMessage
	err error
}

type liveSession struct {
	conn   liveConn
	inRate uint32
	meter  *aiprovider.MediaMeter

	wmu sync.Mutex // the SDK does not serialize writes

	in        chan liveItem
	done      chan struct{}
	closeOnce sync.Once
	closed    atomic.Bool

	tap func(json.RawMessage) // see WithUsageTap; set before pump starts

	// Touched only by Recv, which has one caller.
	queue []aiprovider.Event
	prev  mediaTotals
}

func newLiveSession(conn liveConn, cfg aiprovider.RealtimeConfig) *liveSession {
	inRate, outRate := cfg.InputRateHz, cfg.OutputRateHz
	if inRate == 0 {
		inRate = defaultLiveInRateHz
	}

	if outRate == 0 {
		outRate = defaultLiveOutRateHz
	}

	return &liveSession{
		conn:   conn,
		inRate: inRate,
		meter:  aiprovider.NewMediaMeter(inRate, outRate),
		in:     make(chan liveItem, liveBuffer),
		done:   make(chan struct{}),
	}
}

// pump moves server frames to Recv. The SDK's Receive has no context, so a
// goroutine owns it and Close ends it by closing the connection.
func (s *liveSession) pump() {
	defer close(s.in)

	for {
		msg, err := s.conn.Receive()

		select {
		case s.in <- liveItem{msg: msg, err: err}:
		case <-s.done:
			return
		}

		if err != nil {
			return
		}
	}
}

func (s *liveSession) write(fn func() error) error {
	if s.closed.Load() {
		return aiprovider.Failed(errors.New("gemini: live session is closed"))
	}

	s.wmu.Lock()
	defer s.wmu.Unlock()

	return mapError(fn())
}

func (s *liveSession) SendAudio(_ context.Context, frame []byte) error {
	err := s.write(func() error {
		return s.conn.SendRealtimeInput(genai.LiveRealtimeInput{Audio: &genai.Blob{
			Data:     frame,
			MIMEType: fmt.Sprintf("audio/pcm;rate=%d", s.inRate),
		}})
	})
	if err != nil {
		return err
	}

	s.meter.AddIn(frame)

	return nil
}

func (s *liveSession) SendText(_ context.Context, text string) error {
	return s.write(func() error {
		return s.conn.SendRealtimeInput(genai.LiveRealtimeInput{Text: text})
	})
}

func (s *liveSession) SendToolResults(_ context.Context, results []aiprovider.ToolResult) error {
	if len(results) == 0 {
		return nil
	}

	responses := make([]*genai.FunctionResponse, 0, len(results))

	for _, r := range results {
		obj, err := object(r.Output)
		if err != nil {
			return aiprovider.InvalidRequest(fmt.Errorf("gemini: tool result %q: %w", r.Name, err))
		}

		responses = append(responses, &genai.FunctionResponse{
			ID: r.ID, Name: r.Name, Response: obj, Scheduling: genai.FunctionResponseScheduling(r.Scheduling),
		})
	}

	return s.write(func() error {
		return s.conn.SendToolResponse(genai.LiveToolResponseInput{FunctionResponses: responses})
	})
}

func (s *liveSession) Recv(ctx context.Context) (aiprovider.Event, error) {
	for len(s.queue) == 0 {
		select {
		case <-ctx.Done():
			return aiprovider.Event{}, aiprovider.MapTransport(ctx.Err())
		case it, ok := <-s.in:
			if !ok {
				return aiprovider.Event{}, io.EOF
			}

			if it.err != nil {
				return aiprovider.Event{}, s.endError(it.err)
			}

			s.queue = s.events(it.msg)
		}
	}

	ev := s.queue[0]
	s.queue = s.queue[1:]

	return ev, nil
}

// endError is io.EOF when we closed the session or the server ended it
// normally, and a provider error otherwise.
func (s *liveSession) endError(err error) error {
	// gorilla/websocket formats a normal closure as "websocket: close 1000 (normal)".
	if s.closed.Load() || strings.Contains(err.Error(), "close 1000") {
		return io.EOF
	}

	return mapError(err)
}

func (s *liveSession) Close() error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		close(s.done)
	})

	return s.conn.Close()
}

var _ aiprovider.RealtimeClient = (*client)(nil)
