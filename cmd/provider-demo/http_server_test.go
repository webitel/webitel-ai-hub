package main

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"testing"
)

func uploadRequest(t *testing.T, fields map[string]string, fileType string) *http.Request {
	t.Helper()

	var body bytes.Buffer

	mw := multipart.NewWriter(&body)

	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}

	if fileType != "" {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", `form-data; name="file"; filename="a.webm"`)
		h.Set("Content-Type", fileType)

		part, err := mw.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}

		_, _ = part.Write([]byte("audio-bytes"))
	}

	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/cohere/transcribe", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	return req
}

func TestTranscribeFromRequest_dropsMIMEParametersAndDefaultsModel(t *testing.T) {
	t.Parallel()

	req := uploadRequest(t, map[string]string{"language": " uk "}, "audio/webm;codecs=opus")

	in, err := transcribeFromRequest(httptest.NewRecorder(), req, "key")
	if err != nil {
		t.Fatal(err)
	}

	if in.MIME != "audio/webm" || in.Language != "uk" || in.Config.Model != "cohere-transcribe-03-2026" || in.Config.Key != "key" {
		t.Fatalf("input = %+v", in)
	}
}

func TestTranscribeFromRequest_requiresFile(t *testing.T) {
	t.Parallel()

	req := uploadRequest(t, map[string]string{"model": "m"}, "")

	if _, err := transcribeFromRequest(httptest.NewRecorder(), req, "key"); err == nil {
		t.Fatal("a request without a file must fail")
	}
}

func TestTranscribeFromRequest_rejectsBadOptions(t *testing.T) {
	t.Parallel()

	req := uploadRequest(t, map[string]string{"options": "{nope"}, "audio/wav")

	if _, err := transcribeFromRequest(httptest.NewRecorder(), req, "key"); err == nil {
		t.Fatal("invalid options JSON must fail")
	}
}

func TestBareAudioMIME(t *testing.T) {
	t.Parallel()

	tests := []struct{ declared, name, want string }{
		{"audio/webm;codecs=opus", "a.webm", "audio/webm"},
		{"audio/wav", "a.wav", "audio/wav"},
		{"", "voice.M4A", "audio/mp4"},
		{"application/octet-stream", "rec.mp3", "audio/mpeg"},
		{"video/webm", "rec.webm", "audio/webm"},
		{"", "noext", ""},
		{"text/plain", "x.txt", "text/plain"},
	}

	for _, tc := range tests {
		if got := bareAudioMIME(tc.declared, tc.name); got != tc.want {
			t.Errorf("bareAudioMIME(%q, %q) = %q, want %q", tc.declared, tc.name, got, tc.want)
		}
	}
}
