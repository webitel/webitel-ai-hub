package gemini

import (
	"errors"
	"io"
	"testing"
	"time"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func audioFrame(mime string, data ...byte) *genai.GenerateContentResponse {
	return &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{
		Content: &genai.Content{Parts: []*genai.Part{{InlineData: &genai.Blob{MIMEType: mime, Data: data}}}},
	}}}
}

func ttsClient(m *fakeModels, params string) *client {
	c := newClient(aiprovider.TierConsumer, m)
	c.ep.Params = []byte(params)

	return c
}

func TestSynthesize_StreamsAudioAndReportsUsage(t *testing.T) {
	t.Parallel()

	pcm := make([]byte, 48000) // 1s of 24kHz 16-bit mono
	m := &fakeModels{stream: []*genai.GenerateContentResponse{
		audioFrame("audio/L16;codec=pcm;rate=24000", pcm[:30000]...),
		audioFrame("audio/L16;codec=pcm;rate=24000", pcm[30000:]...),
	}}

	speech, err := ttsClient(m, `{"voice":"Kore","language":"uk-UA"}`).Synthesize(t.Context(), aiprovider.TTSRequest{Text: "Привіт"})
	if err != nil {
		t.Fatal(err)
	}

	defer speech.Close()

	got, err := io.ReadAll(speech)
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 48000 {
		t.Errorf("audio bytes = %d", len(got))
	}

	if u := speech.Usage(); u.Characters != 6 || u.AudioOut != time.Second {
		t.Errorf("usage = %+v", u)
	}

	cfg := m.streamCfg
	if len(cfg.ResponseModalities) != 1 || cfg.ResponseModalities[0] != "AUDIO" {
		t.Errorf("modalities = %v", cfg.ResponseModalities)
	}

	if v := cfg.SpeechConfig; v == nil || v.VoiceConfig.PrebuiltVoiceConfig.VoiceName != "Kore" || v.LanguageCode != "uk-UA" {
		t.Errorf("speech config = %+v", v)
	}

	if m.streamIn[0].Parts[0].Text != "Привіт" {
		t.Errorf("input = %+v", m.streamIn[0])
	}
}

func TestSynthesize_FirstReadDoesNotWaitForWholeAnswer(t *testing.T) {
	t.Parallel()

	m := &fakeModels{stream: []*genai.GenerateContentResponse{audioFrame("audio/pcm", 1, 2, 3, 4), audioFrame("audio/pcm", 5, 6)}}

	speech, err := ttsClient(m, "").Synthesize(t.Context(), aiprovider.TTSRequest{Text: "x"})
	if err != nil {
		t.Fatal(err)
	}

	defer speech.Close()

	buf := make([]byte, 2)
	if n, err := speech.Read(buf); n != 2 || err != nil {
		t.Fatalf("read = %d, %v", n, err)
	}

	if rest, _ := io.ReadAll(speech); len(rest) != 4 {
		t.Errorf("rest = %d, want leftover of frame 1 plus frame 2", len(rest))
	}
}

func TestSynthesize_Errors(t *testing.T) {
	t.Parallel()

	if _, err := ttsClient(&fakeModels{}, "").Synthesize(t.Context(), aiprovider.TTSRequest{}); !errors.Is(err, aiprovider.ErrInvalidRequest) {
		t.Errorf("empty text: %v", err)
	}

	if _, err := ttsClient(&fakeModels{}, `{"voice":`).Synthesize(t.Context(), aiprovider.TTSRequest{Text: "x"}); !errors.Is(err, aiprovider.ErrInvalidRequest) {
		t.Errorf("bad params: %v", err)
	}

	m := &fakeModels{stream: []*genai.GenerateContentResponse{audioFrame("audio/pcm", 1)}, streamErr: genai.APIError{Code: 429}}

	speech, err := ttsClient(m, "").Synthesize(t.Context(), aiprovider.TTSRequest{Text: "x"})
	if err != nil {
		t.Fatal(err)
	}

	defer speech.Close()

	if _, err := io.ReadAll(speech); !errors.Is(err, aiprovider.ErrQuotaExceeded) {
		t.Errorf("mid-stream: %v", err)
	}
}

func TestSynthesize_AnswerWithoutAudioIsAnError(t *testing.T) {
	t.Parallel()

	speech, err := ttsClient(&fakeModels{stream: []*genai.GenerateContentResponse{textResp("no audio")}}, "").Synthesize(t.Context(), aiprovider.TTSRequest{Text: "x"})
	if err != nil {
		t.Fatal(err)
	}

	defer speech.Close()

	if _, err := io.ReadAll(speech); !errors.Is(err, aiprovider.ErrFailed) {
		t.Errorf("err = %v", err)
	}
}

func TestSynthesize_DurationUsesTheRateFromTheMimeType(t *testing.T) {
	t.Parallel()

	m := &fakeModels{stream: []*genai.GenerateContentResponse{audioFrame("audio/L16;codec=pcm;rate=16000", make([]byte, 32000)...)}}

	speech, err := ttsClient(m, "").Synthesize(t.Context(), aiprovider.TTSRequest{Text: "x"})
	if err != nil {
		t.Fatal(err)
	}

	defer speech.Close()

	if _, err := io.ReadAll(speech); err != nil {
		t.Fatal(err)
	}

	if d := speech.Usage().AudioOut; d != time.Second {
		t.Errorf("16 kHz duration = %v, want 1s (24 kHz would give 666ms)", d)
	}
}

func TestSynthesize_Format(t *testing.T) {
	t.Parallel()

	m := &fakeModels{stream: []*genai.GenerateContentResponse{audioFrame("audio/L16;codec=pcm;rate=16000", 1, 2)}}

	speech, err := ttsClient(m, "").Synthesize(t.Context(), aiprovider.TTSRequest{
		Text: "x", Format: aiprovider.AudioFormat{MIME: "audio/pcm", SampleRateHz: 24000},
	})
	if err != nil {
		t.Fatal(err)
	}

	defer speech.Close()

	if _, err := speech.Read(make([]byte, 8)); err != nil {
		t.Fatal(err)
	}

	// The vendor's word on the rate wins over the documented default.
	if got := speech.Format(); got != (aiprovider.AudioFormat{MIME: "audio/pcm", SampleRateHz: 16000}) {
		t.Errorf("format = %+v", got)
	}

	for _, format := range []aiprovider.AudioFormat{{MIME: "audio/mpeg"}, {SampleRateHz: 8000}} {
		if _, err := ttsClient(m, "").Synthesize(t.Context(), aiprovider.TTSRequest{Text: "x", Format: format}); !errors.Is(err, aiprovider.ErrInvalidRequest) {
			t.Errorf("%+v: err = %v", format, err)
		}
	}
}
