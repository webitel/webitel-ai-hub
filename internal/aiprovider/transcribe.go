package aiprovider

import (
	"errors"
	"fmt"
	"io"
	"regexp"
)

// TranscribeRequest is one finished recording to transcribe. For live audio use
// STTClient.
type TranscribeRequest struct {
	// Audio is the recording. The adapter reads it once and does not close it.
	Audio io.Reader
	// MIME is the container or codec of Audio, for example "audio/wav". It
	// carries no parameters.
	MIME string
	// Language is a BCP 47 tag such as "uk" or "en-US". Empty lets the vendor
	// detect it; a vendor that cannot detect it rejects the call.
	Language string
}

var (
	mimePattern     = regexp.MustCompile(`^audio/[A-Za-z0-9][A-Za-z0-9.+-]*$`)
	languagePattern = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8}){0,3}$`)
)

// Validate checks what every adapter needs before it touches the audio. A
// language reaches vendor prompts, so only a language tag may pass.
func (r TranscribeRequest) Validate() error {
	switch {
	case r.Audio == nil:
		return InvalidRequest(errors.New("transcribe: audio is missing"))
	case !mimePattern.MatchString(r.MIME):
		return InvalidRequest(fmt.Errorf("transcribe: %q is not an audio MIME type without parameters", r.MIME))
	case r.Language != "" && !languagePattern.MatchString(r.Language):
		return InvalidRequest(errors.New("transcribe: language is not a language tag"))
	}

	return nil
}

// TranscribeResponse is the transcript of one recording. Text is empty when the
// recording holds no speech.
type TranscribeResponse struct {
	Text string
	Meta Meta
}

// ResponseMeta implements MetaProvider.
func (r TranscribeResponse) ResponseMeta() Meta { return r.Meta }
