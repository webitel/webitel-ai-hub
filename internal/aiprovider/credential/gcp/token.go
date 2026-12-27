package gcp

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"cloud.google.com/go/auth"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

const (
	// tokenURL is fixed on purpose. The service account comes from a tenant, so
	// it must never choose where the Hub sends a signed request.
	tokenURL = "https://oauth2.googleapis.com/token"
	scope    = "https://www.googleapis.com/auth/cloud-platform"

	// errorTTL is how long a failed token request answers the next callers.
	errorTTL = 5 * time.Second
)

// failFast remembers a failed token request for errorTTL. Without it a revoked
// key makes every waiting caller repeat the same request, one after another.
//
// It has no lock of its own: the cached provider above calls it under its mutex,
// which holds only because the refresh is blocking.
type failFast struct {
	next  auth.TokenProvider
	now   func() time.Time
	err   error
	until time.Time
}

// Token implements auth.TokenProvider.
func (f *failFast) Token(ctx context.Context) (*auth.Token, error) {
	if f.err != nil && f.now().Before(f.until) {
		return nil, f.err
	}

	tok, err := f.next.Token(ctx)
	f.err = nil

	// A request cut off by its caller says nothing about the key.
	if err != nil && ctx.Err() == nil {
		f.err, f.until = err, f.now().Add(errorTTL)
	}

	return tok, err
}

// redacted stands where a private key would be printed.
const redacted = "***"

// PrivateKey is the PEM private key of a service account. Every formatter
// prints the redacted form, so a log line or a JSON dump cannot leak it.
type PrivateKey string

// String implements fmt.Stringer.
func (PrivateKey) String() string { return redacted }

// GoString implements fmt.GoStringer.
func (PrivateKey) GoString() string { return "gcp.PrivateKey(" + redacted + ")" }

// LogValue implements slog.LogValuer.
func (PrivateKey) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalJSON implements json.Marshaler.
func (PrivateKey) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// ServiceAccount is the part of a Google service account key the Hub uses.
// The type of the key is always service_account and the token endpoint is
// tokenURL, so neither is a field.
type ServiceAccount struct {
	ProjectID    string
	ClientEmail  string
	PrivateKeyID string
	PrivateKey   PrivateKey
}

func (s *Source) newEntry(sa ServiceAccount) (*entry, error) {
	if err := sa.check(); err != nil {
		return nil, aiprovider.AuthFailed(err)
	}

	tp, err := auth.New2LOTokenProvider(&auth.Options2LO{
		Email:        sa.ClientEmail,
		PrivateKey:   []byte(sa.PrivateKey),
		PrivateKeyID: sa.PrivateKeyID,
		Scopes:       []string{scope},
		TokenURL:     tokenURL,
		Client:       s.client,
	})
	if err != nil {
		return nil, aiprovider.AuthFailed(fmt.Errorf("gcp: token provider: %w", err))
	}

	// The cache of the library does not remember a failure, so failFast sits
	// under it: callers already waiting there get the error without a request.
	guarded := &failFast{next: tp, now: func() time.Time { return s.now() }}

	// The default refresh runs in the background on the context of the caller
	// that triggered it. A request context ends with the request, which fails
	// the refresh and leaves the old token in use until it expires. Blocking
	// refresh renews the token 3m45s before expiry on a context that is alive.
	cached := auth.NewCachedTokenProvider(guarded, &auth.CachedTokenProviderOptions{DisableAsyncRefresh: true})

	return &entry{provider: cached, project: sa.ProjectID}, nil
}

// check verifies the account before any network call. The proto contract
// checks the shape of each field on create, so this is what a stored account
// still has to satisfy to get a token: the key must be an RSA key, which a
// pattern cannot tell. The project plays no part in that, so the adapter that
// puts it into a path checks it. Its errors never quote the input: it holds a
// private key.
func (sa ServiceAccount) check() error {
	switch {
	case sa.ClientEmail == "":
		return errors.New("gcp: client_email is empty")
	case !isRSAKey(string(sa.PrivateKey)):
		return errors.New("gcp: private_key is not a PEM encoded RSA key")
	}

	return nil
}

func isRSAKey(raw string) bool {
	block, _ := pem.Decode([]byte(raw))
	if block == nil {
		return false
	}

	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		_, ok := k.(*rsa.PrivateKey)

		return ok
	}

	_, err := x509.ParsePKCS1PrivateKey(block.Bytes)

	return err == nil
}

// mapError classifies a failed token request. Google answers 400
// (invalid_grant) to a revoked key, which is a broken credential here and not a
// bad request of the caller.
func mapError(err error) error {
	var ae *auth.Error
	if !errors.As(err, &ae) || ae.Response == nil {
		return aiprovider.MapTransport(err)
	}

	switch status := ae.Response.StatusCode; status {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
		return aiprovider.AuthFailed(err)
	case http.StatusTooManyRequests, http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return aiprovider.MapStatus(status)
	default:
		return aiprovider.Failed(err)
	}
}
