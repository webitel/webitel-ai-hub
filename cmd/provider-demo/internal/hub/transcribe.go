package hub

import (
	"context"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// TranscribeResult is the answer of Hub.Transcribe.
type TranscribeResult struct {
	Response aiprovider.TranscribeResponse
	Usage    aiprovider.TranscribeUsage
	TraceID  string
}

// Transcribe turns a recording into text with the profile's model.
func (h *Hub) Transcribe(ctx context.Context, profile string, req aiprovider.TranscribeRequest) (TranscribeResult, error) {
	resp, usage, traceID, err := unary(ctx, h, profile, KindTranscribe,
		func(ctx context.Context, c aiprovider.TranscribeClient) (aiprovider.TranscribeResponse, aiprovider.TranscribeUsage, error) {
			return c.Transcribe(ctx, req)
		},
		func(rec *UsageRecord, u aiprovider.TranscribeUsage) { rec.Transcribe = &u })

	return TranscribeResult{Response: resp, Usage: usage, TraceID: traceID}, err
}
