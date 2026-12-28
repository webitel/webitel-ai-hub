package service

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/capture"
	"github.com/webitel/webitel-ai-hub/internal/model"
)

const (
	// contentLimit is the most bytes kept of one request or response body.
	contentLimit = 256 << 10
	// contentMaxDays keeps the expiry a valid date: the contract has no upper bound yet.
	contentMaxDays = 36_500
)

func newRecord(
	call Call, p *model.Profile, target Target, id uuid.UUID, from *uuid.UUID, started time.Time,
) *model.LedgerRecord {
	r := &model.LedgerRecord{
		ID:             id,
		DomainID:       p.DomainID,
		ProfileID:      p.ID,
		ConnectionID:   p.ConnectionID,
		Mode:           target.Mode,
		Type:           p.Type,
		Provider:       target.Descriptor.Provider,
		ModelName:      p.ModelName,
		Source:         call.Source,
		FallbackFromID: from,
		StartedAt:      started,
		Status:         model.StatusOK,
	}

	if call.ConversationID != "" {
		r.ConversationID = storable(&call.ConversationID)
	}

	return r
}

func setUsage(r *model.LedgerRecord, usage aiprovider.Usage) {
	switch u := usage.(type) {
	case aiprovider.TokenUsage:
		r.InputTokens, r.OutputTokens = u.UnitsIn(), u.UnitsOut()
		r.CachedInputTokens, r.CacheWriteTokens = u.CachedReadTokens, u.CacheWriteTokens
		r.ReasoningTokens = u.ThinkingTokens
	case aiprovider.EmbedUsage:
		r.InputTokens = u.Tokens
	case aiprovider.RerankUsage:
		r.RerankSearchUnits = u.SearchUnits
	case aiprovider.TTSUsage:
		r.Characters, r.AudioMs = u.Characters, u.AudioOut.Milliseconds()
	case aiprovider.RealtimeUsage:
		setUsage(r, u.Tokens)
		// The provider reads the results of the functions as input too.
		r.InputTokens += u.ToolUsePromptTokens
		r.AudioMs = (u.AudioIn + u.AudioOut).Milliseconds()
	}
}

// content is what the data policy of a profile lets the ledger keep of a call.
type content struct {
	exchange *capture.Exchange
	dialog   *string // of a realtime session, instead of the exchange
	mode     int16
	days     int
}

// captureContent starts to copy the bodies of a call when the profile asks for
// it. Audio is never kept: of a speech only the text and of a recording only the
// transcript, of a voice session the phrases and the function calls. Embeddings
// and rerank keep nothing.
func captureContent(ctx context.Context, p *model.Profile) (context.Context, *content) {
	if p.ContentCaptureMode == nil || p.ContentCaptureTTLDays == nil {
		return ctx, nil
	}

	c := &content{mode: *p.ContentCaptureMode, days: int(min(*p.ContentCaptureTTLDays, contentMaxDays))}

	if p.Type == model.TypeRealtime {
		return ctx, c
	}

	request := p.Type == model.TypeLLM || p.Type == model.TypeTTS
	response := p.Type == model.TypeLLM || p.Type == model.TypeSTT

	if !request && !response {
		return ctx, nil
	}

	c.exchange = capture.NewExchange(contentLimit, request, response)

	return capture.WithExchange(ctx, c.exchange), c
}

// store puts the content into the finished record.
func (c *content) store(r *model.LedgerRecord) {
	if c == nil || (c.mode == model.CaptureErrors && r.Status == model.StatusOK) {
		return
	}

	if c.exchange != nil {
		r.RequestContent, r.ResponseContent = storable(c.exchange.Request()), storable(c.exchange.Response())
	} else {
		r.ResponseContent = storable(c.dialog)
	}

	if r.RequestContent != nil || r.ResponseContent != nil {
		r.ContentExpireAt = new(time.Now().AddDate(0, 0, c.days))
	}
}

// storable removes NUL, which a text column cannot hold.
func storable(s *string) *string {
	if s == nil {
		return nil
	}

	return new(strings.ReplaceAll(*s, "\x00", ""))
}
