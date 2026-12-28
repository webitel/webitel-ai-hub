// Package auth carries the identity of the caller through the request context.
package auth

import (
	"context"

	"github.com/webitel/webitel-go-kit/pkg/errors"
)

var errUnauthenticated = errors.Unauthenticated(
	"authentication is required",
	errors.WithID("ai_hub.auth.unauthenticated"),
)

// Caller is the domain a request works in and the user who sent it. UserID is
// zero for a call made by a service.
type Caller struct {
	DomainID int64
	UserID   int64
}

// Author is the user recorded in created_by and updated_by, nil for a service.
func (c Caller) Author() *int64 {
	if c.UserID == 0 {
		return nil
	}

	return &c.UserID
}

type callerKey struct{}

// NewContext returns ctx carrying the caller.
func NewContext(ctx context.Context, caller Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, caller)
}

// FromContext returns the caller of the request, or an UNAUTHENTICATED error
// when the context carries none or one without a domain.
func FromContext(ctx context.Context) (Caller, error) {
	caller, ok := ctx.Value(callerKey{}).(Caller)
	if !ok || caller.DomainID <= 0 {
		return Caller{}, errUnauthenticated
	}

	return caller, nil
}
