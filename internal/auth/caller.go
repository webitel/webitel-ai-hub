// Package auth tells the service who sent a request.
package auth

import (
	"context"

	kitauth "github.com/webitel/webitel-go-kit/infra/webitel/auth"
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

// FromContext returns the caller of the session the gRPC server put into ctx.
// Without a session or its domain the error is UNAUTHENTICATED.
func FromContext(ctx context.Context) (Caller, error) {
	session, ok := kitauth.SessionFromContext(ctx)
	if !ok || session.DomainID <= 0 {
		return Caller{}, errUnauthenticated
	}

	return Caller{DomainID: session.DomainID, UserID: session.UserID}, nil
}
