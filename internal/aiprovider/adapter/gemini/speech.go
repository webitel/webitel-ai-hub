package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"mime"
	"strconv"
	"unicode/utf8"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

const defaultTTSRateHz = 24000

// ttsParams is the Gemini TTS part of Endpoint.Params. Everything else about
// the model goes in provider options.
//
//nolint:tagliatelle // Hub profile params are snake_case.
type ttsParams struct {
	Voice        string `json:"voice"`
	LanguageCode string `json:"language_code"`
}

func (c *client) Synthesize(ctx context.Context, req aiprovider.TTSRequest) (aiprovider.Speech, error) {
	if req.Text == "" {
		return nil, aiprovider.InvalidRequest(errors.New("gemini: tts text is empty"))
	}

	model, err := c.model()
	if err != nil {
		return nil, err
	}

	cfg, err := c.ttsConfig()
	if err != nil {
		return nil, err
	}

	contents := []*genai.Content{{Role: genai.RoleUser, Parts: []*genai.Part{{Text: req.Text}}}}
	next, stop := iter.Pull2(c.sdk.models.GenerateContentStream(ctx, model, contents, cfg))

	return &speech{next: next, stop: stop, chars: int64(utf8.RuneCountInString(req.Text)), rateHz: defaultTTSRateHz}, nil
}

func (c *client) ttsConfig() (*genai.GenerateContentConfig, error) {
	var opts ttsOptions
	if err := decodeOptions(c.ep.ProviderOptions, &opts); err != nil {
		return nil, err
	}

	cfg := &genai.GenerateContentConfig{
		Temperature:        opts.Temperature,
		Seed:               opts.Seed,
		ResponseModalities: []string{"AUDIO"},
		Store:              c.store(),
	}

	if len(bytes.TrimSpace(c.ep.Params)) == 0 {
		return cfg, nil
	}

	var p ttsParams
	if err := json.Unmarshal(c.ep.Params, &p); err != nil {
		return nil, aiprovider.InvalidRequest(fmt.Errorf("gemini: tts params: %w", err))
	}

	if p.Voice != "" || p.LanguageCode != "" {
		cfg.SpeechConfig = &genai.SpeechConfig{LanguageCode: p.LanguageCode}
		if p.Voice != "" {
			cfg.SpeechConfig.VoiceConfig = &genai.VoiceConfig{PrebuiltVoiceConfig: &genai.PrebuiltVoiceConfig{VoiceName: p.Voice}}
		}
	}

	return cfg, nil
}

// speech is the audio of one Synthesize call. It reads the SDK stream on
// demand, so the first Read returns as soon as the first audio frame arrives.
type speech struct {
	next   func() (*genai.GenerateContentResponse, error, bool) //nolint:revive // iter.Pull2 shape
	stop   func()
	buf    []byte
	err    error
	chars  int64
	bytes  int64
	rateHz uint32
	gotAny bool
}

func (s *speech) Read(p []byte) (int, error) {
	for len(s.buf) == 0 {
		if s.err != nil {
			return 0, s.err
		}

		s.fill()
	}

	n := copy(p, s.buf)
	s.buf = s.buf[n:]

	return n, nil
}

// fill reads one frame. It sets s.err at the end of the stream.
func (s *speech) fill() {
	frame, err, ok := s.next()

	switch {
	case err != nil:
		s.err = mapError(err)
	case !ok && !s.gotAny:
		s.err = aiprovider.Failed(errors.New("gemini: tts answer has no audio"))
	case !ok:
		s.err = io.EOF
	default:
		s.take(frame)
	}
}

func (s *speech) take(frame *genai.GenerateContentResponse) {
	if len(frame.Candidates) == 0 || frame.Candidates[0].Content == nil {
		return
	}

	for _, p := range frame.Candidates[0].Content.Parts {
		if p.InlineData == nil || len(p.InlineData.Data) == 0 {
			continue
		}

		s.gotAny = true
		s.buf = append(s.buf, p.InlineData.Data...)
		s.bytes += int64(len(p.InlineData.Data))

		if rate := rateOf(p.InlineData.MIMEType); rate != 0 {
			s.rateHz = rate
		}
	}
}

// rateOf reads the sample rate from "audio/L16;codec=pcm;rate=24000".
func rateOf(mimeType string) uint32 {
	_, params, err := mime.ParseMediaType(mimeType)
	if err != nil {
		return 0
	}

	rate, err := strconv.ParseUint(params["rate"], 10, 32)
	if err != nil {
		return 0
	}

	return uint32(rate)
}

func (s *speech) Usage() aiprovider.TTSUsage {
	return aiprovider.TTSUsage{Characters: s.chars, AudioOut: aiprovider.PCMDuration(s.bytes, s.rateHz)}
}

func (s *speech) Close() error {
	s.stop()

	return nil
}

var _ aiprovider.TTSClient = (*client)(nil)
