package cohere

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/textproto"
	"strings"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// extensions name the uploaded file by its format; the vendor may read the
// format from the name. Unknown formats get a bare name.
var extensions = map[string]string{
	"audio/wav":   ".wav",
	"audio/x-wav": ".wav",
	"audio/wave":  ".wav",
	"audio/mpeg":  ".mp3",
	"audio/mp3":   ".mp3",
	"audio/flac":  ".flac",
	"audio/ogg":   ".ogg",
	"audio/mp4":   ".m4a",
	"audio/m4a":   ".m4a",
	"audio/webm":  ".webm",
	"audio/aac":   ".aac",
}

// Transcribe implements aiprovider.TranscribeClient. Cohere needs the language
// up front and has no detection, so an empty Language is a bad request.
// Cohere reports no usage; the runtime meters audio duration. The recording is
// held in memory for the upload and Cohere states no size limit here, so the
// caller bounds the recording.
func (c *client) Transcribe(ctx context.Context, req aiprovider.TranscribeRequest) (aiprovider.TranscribeResponse, aiprovider.TranscribeUsage, error) {
	if err := req.Validate(); err != nil {
		return aiprovider.TranscribeResponse{}, aiprovider.TranscribeUsage{}, err
	}

	if req.Language == "" {
		return aiprovider.TranscribeResponse{}, aiprovider.TranscribeUsage{},
			aiprovider.InvalidRequest(errors.New("cohere: transcription needs a language"))
	}

	form, contentType, err := transcribeForm(c.model, req)
	if err != nil {
		return aiprovider.TranscribeResponse{}, aiprovider.TranscribeUsage{}, err
	}

	resp, err := c.api.do(ctx, "/v2/audio/transcriptions", contentType, "application/json", form)
	if err != nil {
		return aiprovider.TranscribeResponse{}, aiprovider.TranscribeUsage{}, mapError(err)
	}

	defer func() { _ = resp.Body.Close() }()

	var out transcribeResponse
	if err := decode(resp.Body, &out); err != nil {
		return aiprovider.TranscribeResponse{}, aiprovider.TranscribeUsage{}, mapError(err)
	}

	return aiprovider.TranscribeResponse{
		Text: strings.TrimSpace(out.Text),
		Meta: aiprovider.Meta{ResponseModel: c.model},
	}, aiprovider.TranscribeUsage{}, nil
}

// transcribeForm builds the multipart body: model, language and the file.
func transcribeForm(model string, req aiprovider.TranscribeRequest) (io.Reader, string, error) {
	var buf bytes.Buffer

	mw := multipart.NewWriter(&buf)

	for _, f := range [][2]string{{"model", model}, {"language", req.Language}} {
		if err := mw.WriteField(f[0], f[1]); err != nil {
			return nil, "", aiprovider.Failed(err)
		}
	}

	// The file name and type are ours (a fixed stem and a validated MIME), so
	// they need no escaping.
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="audio%s"`, extensions[strings.ToLower(req.MIME)]))
	h.Set("Content-Type", req.MIME)

	part, err := mw.CreatePart(h)
	if err != nil {
		return nil, "", aiprovider.Failed(err)
	}

	if _, err := io.Copy(part, req.Audio); err != nil {
		return nil, "", aiprovider.Failed(fmt.Errorf("cohere: read audio: %w", err))
	}

	if err := mw.Close(); err != nil {
		return nil, "", aiprovider.Failed(err)
	}

	return &buf, mw.FormDataContentType(), nil
}
