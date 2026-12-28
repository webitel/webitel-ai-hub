package service

import (
	"context"
	"time"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
	"github.com/webitel/webitel-ai-hub/internal/model"
)

// RealtimeCall is an open session with a provider.
type RealtimeCall struct {
	// Context carries the span of the call. It is not canceled with the one of
	// OpenRealtime.
	Context context.Context //nolint:containedctx // the call outlives the function that opens it
	Session aiprovider.RealtimeSession
	// Limit is the longest session of the profile that serves the call, 0 is none.
	Limit time.Duration
	// DialogLimit is the most bytes of the conversation the ledger may keep, 0 is
	// nothing at all.
	DialogLimit int
	// Finish ends the call and writes it to the ledger. It is called exactly once,
	// after Session is closed. dialog may be nil.
	Finish func(usage aiprovider.Usage, dialog *string, err error)
}

var realtime = capability[aiprovider.RealtimeClient]{model.TypeRealtime, opRealtime, (*registry.Registry).Realtime}

// CheckRealtime reports whether the profile of a call can be called at all.
func (s *InferenceService) CheckRealtime(ctx context.Context, call Call) error {
	_, target, err := s.loadTarget(ctx, call, realtime.profileType)
	if err != nil {
		return err
	}

	_, err = realtime.bind(s.adapters, target.Descriptor, target.Endpoint, target.Credential)

	return unsupportedCall(err)
}

// OpenRealtime opens a session with the provider, or with the fallback when that
// fails.
func (s *InferenceService) OpenRealtime(
	ctx context.Context, call Call, dialogID string, cfg aiprovider.RealtimeConfig,
) (*RealtimeCall, error) {
	return callProvider(ctx, s, call, realtime,
		func(ctx context.Context, p *model.Profile, client aiprovider.RealtimeClient, a *attempt) (*RealtimeCall, error) {
			a.span.SetAttributes(attrDialog.String(dialogID))

			session, err := client.Open(ctx, cfg)
			if err != nil {
				a.finish(ctx, aiprovider.Meta{}, nil, err)

				return nil, err
			}

			opened := &RealtimeCall{
				Context: context.WithoutCancel(ctx), Session: session,
				Limit: time.Duration(configOf(p).Limits.MaxSessionMin) * time.Minute,
			}
			if a.content != nil {
				opened.DialogLimit = contentLimit
			}

			opened.Finish = func(usage aiprovider.Usage, dialog *string, err error) {
				if a.content != nil {
					a.content.dialog = dialog
				}

				a.finish(opened.Context, aiprovider.Meta{}, usage, err)
			}

			return opened, nil
		})
}
