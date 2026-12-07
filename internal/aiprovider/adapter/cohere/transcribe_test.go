package cohere

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

const transcriptPath = "/v2/audio/transcriptions"

func transcriber(t *testing.T, h func(w http.ResponseWriter, path string, body map[string]any)) (aiprovider.TranscribeClient, *vendor) {
	t.Helper()

	v := newVendor(t, h)

	return resolve[aiprovider.TranscribeClient](t, v, aiprovider.TierConsumer, aiprovider.Endpoint{EffectiveModel: "cohere-transcribe-03-2026"}), v
}

func replyText(text string) func(http.ResponseWriter, string, map[string]any) {
	return func(w http.ResponseWriter, _ string, _ map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"` + text + `"}`))
	}
}

func TestTranscribe_UploadsTheRecordingAndReturnsTheTrimmedText(t *testing.T) {
	t.Parallel()

	c, v := transcriber(t, replyText(" Привіт, світе \\n"))
	audio := []byte("RIFF....WAVEdata")

	got, usage, err := c.Transcribe(t.Context(), aiprovider.TranscribeRequest{Audio: bytes.NewReader(audio), MIME: "audio/wav", Language: "uk"})
	if err != nil {
		t.Fatal(err)
	}

	if got.Text != "Привіт, світе" || got.Meta.ResponseModel != "cohere-transcribe-03-2026" {
		t.Errorf("response = %+v", got)
	}

	if usage != (aiprovider.TranscribeUsage{}) {
		t.Errorf("usage = %+v, Cohere reports none", usage)
	}

	if v.calls() != 1 || v.paths[0] != transcriptPath {
		t.Fatalf("paths = %v", v.paths)
	}

	up := v.upload(0)

	if up.fields["model"] != "cohere-transcribe-03-2026" || up.fields["language"] != "uk" {
		t.Errorf("fields = %v", up.fields)
	}

	if up.filename != "audio.wav" || up.contentType != "audio/wav" || !bytes.Equal(up.data, audio) {
		t.Errorf("file = %q %q %q", up.filename, up.contentType, up.data)
	}

	if v.authHdrs[0] != "Bearer secret-key" {
		t.Errorf("auth = %q", v.authHdrs[0])
	}
}

func TestTranscribe_FilenameFollowsTheFormat(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"audio/mpeg":     "audio.mp3",
		"audio/MPEG":     "audio.mp3",
		"audio/mp3":      "audio.mp3",
		"audio/x-wav":    "audio.wav",
		"audio/flac":     "audio.flac",
		"audio/ogg":      "audio.ogg",
		"audio/mp4":      "audio.m4a",
		"audio/webm":     "audio.webm",
		"audio/aac":      "audio.aac",
		"audio/x-custom": "audio",
	}

	for mime, want := range tests {
		c, v := transcriber(t, replyText("x"))

		if _, _, err := c.Transcribe(t.Context(), aiprovider.TranscribeRequest{Audio: strings.NewReader("a"), MIME: mime, Language: "en"}); err != nil {
			t.Fatalf("%s: %v", mime, err)
		}

		if got := v.upload(0).filename; got != want {
			t.Errorf("%s: filename = %q, want %q", mime, got, want)
		}
	}
}

func TestTranscribe_RejectsBadInputBeforeTheNetwork(t *testing.T) {
	t.Parallel()

	tests := map[string]aiprovider.TranscribeRequest{
		"no audio":             {MIME: "audio/wav", Language: "en"},
		"not audio mime":       {Audio: strings.NewReader("a"), MIME: "text/plain", Language: "en"},
		"bad language":         {Audio: strings.NewReader("a"), MIME: "audio/wav", Language: "en; drop"},
		"language is required": {Audio: strings.NewReader("a"), MIME: "audio/wav"},
	}

	for name, req := range tests {
		c, v := transcriber(t, replyText("x"))

		_, _, err := c.Transcribe(t.Context(), req)
		if !errors.Is(err, aiprovider.ErrInvalidRequest) || v.calls() != 0 {
			t.Errorf("%s: err = %v, calls = %d, want ErrInvalidRequest and no call", name, err, v.calls())
		}
	}
}

func TestTranscribe_VendorErrorsKeepTheirClass(t *testing.T) {
	t.Parallel()

	tests := map[int]error{
		http.StatusBadRequest:            aiprovider.ErrInvalidRequest,
		http.StatusRequestEntityTooLarge: aiprovider.ErrInvalidRequest,
		http.StatusUnauthorized:          aiprovider.ErrAuthFailed,
		http.StatusTooManyRequests:       aiprovider.ErrQuotaExceeded,
		http.StatusServiceUnavailable:    aiprovider.ErrFailed,
	}

	for status, want := range tests {
		c, _ := transcriber(t, func(w http.ResponseWriter, _ string, _ map[string]any) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"message":"no"}`))
		})

		got, _, err := c.Transcribe(t.Context(), aiprovider.TranscribeRequest{Audio: strings.NewReader("a"), MIME: "audio/wav", Language: "en"})
		if !errors.Is(err, want) || got.Text != "" {
			t.Errorf("status %d: text = %q, err = %v, want %v", status, got.Text, err, want)
		}
	}
}
