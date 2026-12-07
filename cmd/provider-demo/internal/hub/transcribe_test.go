package hub_test

import (
	"context"
	"strings"
	"testing"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

type scriptedTranscribe struct {
	resp  aiprovider.TranscribeResponse
	usage aiprovider.TranscribeUsage
}

func (s scriptedTranscribe) Transcribe(context.Context, aiprovider.TranscribeRequest) (aiprovider.TranscribeResponse, aiprovider.TranscribeUsage, error) {
	return s.resp, s.usage, nil
}

func TestTranscribe_returnsTextAndRecordsUsage(t *testing.T) {
	u := aiprovider.TranscribeUsage{BaseTokenUsage: aiprovider.BaseTokenUsage{PromptTokens: 11}}
	h, l := newHub(t, vendor{transcribe: scriptedTranscribe{resp: aiprovider.TranscribeResponse{Text: "hello"}, usage: u}})

	res, err := h.Transcribe(context.Background(), "transcribe",
		aiprovider.TranscribeRequest{Audio: strings.NewReader("x"), MIME: "audio/wav", Language: "en"})
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}

	if res.Response.Text != "hello" {
		t.Fatalf("text = %q", res.Response.Text)
	}

	recs := l.all()
	if len(recs) != 1 || recs[0].Kind != hub.KindTranscribe || recs[0].Transcribe == nil || recs[0].Transcribe.PromptTokens != 11 {
		t.Fatalf("records = %+v", recs)
	}
}
