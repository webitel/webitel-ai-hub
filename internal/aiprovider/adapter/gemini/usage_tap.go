package gemini

import (
	"context"
	"encoding/json"
)

type usageTapKey struct{}

// WithUsageTap returns a context for Open whose live session hands fn the
// usageMetadata of each server frame as the provider sent it, before the adapter
// maps it. It is a diagnostic for comparing the wire with the mapped usage, as
// the provider demo does; nothing in the adapter depends on it. fn runs on the
// goroutine that calls Recv, so it must not block.
func WithUsageTap(ctx context.Context, fn func(usageMetadata json.RawMessage)) context.Context {
	return context.WithValue(ctx, usageTapKey{}, fn)
}

func usageTapFrom(ctx context.Context) func(json.RawMessage) {
	fn, ok := ctx.Value(usageTapKey{}).(func(json.RawMessage))
	if !ok {
		return nil
	}

	return fn
}
