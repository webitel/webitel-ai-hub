package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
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

	if err := addDialog(model, lcfg, cfg); err != nil {
		return nil, err
	}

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

	if err := checkLiveThinking(c.ep.ModelName, opts.ThinkingConfig); err != nil {
		return nil, err
	}

	params, err := c.ep.DecodeParams()
	if err != nil {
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
		ContextWindowCompression: compression(opts.ContextWindowCompression),
		SessionResumption:        &genai.SessionResumptionConfig{}, // asks for the handles; see resumingDialer
	}

	if params.Temperature != nil {
		lcfg.Temperature = new(float32(*params.Temperature))
	}

	if params.MaxOutputTokens != nil {
		lcfg.MaxOutputTokens = *params.MaxOutputTokens
	}

	lcfg.SpeechConfig = withVoice(lcfg.SpeechConfig, params)
	lcfg.RealtimeInputConfig = withSpeechDetection(lcfg.RealtimeInputConfig, params)

	if len(lcfg.ResponseModalities) == 0 {
		lcfg.ResponseModalities = []genai.Modality{genai.ModalityAudio}
	}

	// Empty objects, not nil: Gemini skips transcription when the field is absent.
	lcfg.InputAudioTranscription = &genai.AudioTranscriptionConfig{}
	lcfg.OutputAudioTranscription = &genai.AudioTranscriptionConfig{}

	return lcfg, nil
}

// addDialog adds what the caller of one session gives: instructions and tools.
func addDialog(model string, lcfg *genai.LiveConnectConfig, cfg aiprovider.RealtimeConfig) error {
	if cfg.Instructions != "" {
		lcfg.SystemInstruction = &genai.Content{Parts: []*genai.Part{{Text: cfg.Instructions}}}
	}

	if len(cfg.Tools) == 0 {
		return nil
	}

	decls := declarations(cfg.Tools)
	// The default of Live depends on the model, so every tool says it.
	for i, tool := range cfg.Tools {
		decls[i].Behavior = genai.BehaviorBlocking

		if !tool.Background {
			continue
		}

		if strings.HasPrefix(strings.TrimPrefix(model, "models/"), "gemini-3.1-") {
			return aiprovider.InvalidRequest(fmt.Errorf(
				"gemini: %s always waits for a function, so %q can't run in the background", model, tool.Name,
			))
		}

		decls[i].Behavior = genai.BehaviorNonBlocking
	}

	lcfg.Tools = []*genai.Tool{{FunctionDeclarations: decls}}

	return nil
}

// checkLiveThinking refuses the background reasoning of the models after 3.1. With
// it they take no blocking functions, and a turn no longer ends with turnComplete.
// The older models think before they answer, which changes nothing here.
// https://aistudio.google.com/docs/live-api/thinking
func checkLiveThinking(model string, cfg *genai.ThinkingConfig) error {
	model = strings.TrimPrefix(model, "models/")

	if strings.Contains(model, "extended-thinking") {
		return aiprovider.InvalidRequest(fmt.Errorf("gemini: %s always reasons in the background, "+
			"which voice sessions do not support yet", model))
	}

	fast := []genai.ThinkingLevel{"", genai.ThinkingLevelUnspecified, genai.ThinkingLevelMinimal}
	if cfg == nil || slices.Contains(fast, cfg.ThinkingLevel) ||
		strings.HasPrefix(model, "gemini-2.5-") || strings.HasPrefix(model, "gemini-3.1-") {
		return nil
	}

	return aiprovider.InvalidRequest(fmt.Errorf("gemini: thinkingLevel %q of %s: voice sessions support only MINIMAL",
		cfg.ThinkingLevel, model))
}

// compression lets a session go on when the audio no longer fits the context window:
// the oldest turns are dropped. Without it Gemini ends an audio session after 15
// minutes. A profile changes the limits, and turns it off with an empty object.
func compression(profile *genai.ContextWindowCompressionConfig) *genai.ContextWindowCompressionConfig {
	switch {
	case profile == nil:
		return &genai.ContextWindowCompressionConfig{SlidingWindow: &genai.SlidingWindow{}}
	case *profile == genai.ContextWindowCompressionConfig{}:
		return nil
	case profile.SlidingWindow == nil: // the only mechanism there is
		return &genai.ContextWindowCompressionConfig{
			TriggerTokens: profile.TriggerTokens, SlidingWindow: &genai.SlidingWindow{},
		}
	default:
		return profile
	}
}

// withVoice puts the voice and the language of the profile over the speech
// options.
func withVoice(speech *genai.SpeechConfig, p aiprovider.Params) *genai.SpeechConfig {
	if speech == nil && (p.Voice != "" || p.Language != "") {
		speech = &genai.SpeechConfig{}
	}

	if p.Voice != "" {
		speech.VoiceConfig = &genai.VoiceConfig{PrebuiltVoiceConfig: &genai.PrebuiltVoiceConfig{VoiceName: p.Voice}}
	}

	if p.Language != "" {
		speech.LanguageCode = p.Language
	}

	return speech
}

// withSpeechDetection puts the pauses and the interruption setting of the
// profile over the input options.
func withSpeechDetection(input *genai.RealtimeInputConfig, p aiprovider.Params) *genai.RealtimeInputConfig {
	if input == nil && (p.PrefixPaddingMs != nil || p.SilenceDurationMs != nil || p.AllowInterruption != nil) {
		input = &genai.RealtimeInputConfig{}
	}

	if p.PrefixPaddingMs != nil || p.SilenceDurationMs != nil {
		if input.AutomaticActivityDetection == nil {
			input.AutomaticActivityDetection = &genai.AutomaticActivityDetection{}
		}

		detection := input.AutomaticActivityDetection
		if p.PrefixPaddingMs != nil {
			detection.PrefixPaddingMs = p.PrefixPaddingMs
		}

		if p.SilenceDurationMs != nil {
			detection.SilenceDurationMs = p.SilenceDurationMs
		}
	}

	if p.AllowInterruption != nil {
		input.ActivityHandling = genai.ActivityHandlingNoInterruption
		if *p.AllowInterruption {
			input.ActivityHandling = genai.ActivityHandlingStartOfActivityInterrupts
		}
	}

	return input
}

// schedulings are the names of the Live API. It applies them only to
// non-blocking functions; see addDialog.
var schedulings = map[aiprovider.ToolScheduling]genai.FunctionResponseScheduling{
	aiprovider.ToolSchedulingInterrupt: genai.FunctionResponseSchedulingInterrupt,
	aiprovider.ToolSchedulingWhenIdle:  genai.FunctionResponseSchedulingWhenIdle,
	aiprovider.ToolSchedulingSilent:    genai.FunctionResponseSchedulingSilent,
}

type liveItem struct {
	msg *genai.LiveServerMessage
	err error
}

type liveSession struct {
	conn   liveConn
	inRate uint32
	meter  *aiprovider.MediaMeter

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

// pump moves server frames to Recv, so a caller may give Recv a short context
// without cutting a read. Close ends it by closing the connection.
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

	return mapError(fn())
}

func (s *liveSession) SendAudio(ctx context.Context, frame []byte) error {
	err := s.write(func() error {
		return s.conn.SendRealtimeInput(ctx, genai.LiveRealtimeInput{Audio: &genai.Blob{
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

func (s *liveSession) SendText(ctx context.Context, text string) error {
	return s.write(func() error {
		return s.conn.SendRealtimeInput(ctx, genai.LiveRealtimeInput{Text: text})
	})
}

func (s *liveSession) SendToolResults(ctx context.Context, results []aiprovider.ToolResult) error {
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
			ID: r.ID, Name: r.Name, Response: obj, Scheduling: schedulings[r.Scheduling],
		})
	}

	return s.write(func() error {
		return s.conn.SendToolResponse(ctx, genai.LiveToolResponseInput{FunctionResponses: responses})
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
	if s.closed.Load() || errors.Is(err, errLiveEnded) {
		return io.EOF
	}

	return mapError(err)
}

func (s *liveSession) Close() (err error) {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		close(s.done)

		err = s.conn.Close()
	})

	return err
}

var _ aiprovider.RealtimeClient = (*client)(nil)
