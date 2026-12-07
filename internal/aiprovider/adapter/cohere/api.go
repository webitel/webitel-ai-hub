package cohere

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

const (
	// defaultOrigin is the Cohere API origin. The adapter always sets an origin
	// itself; nothing in the host's environment may pick it.
	defaultOrigin = "https://api.cohere.com"

	// maxErrorBody bounds the vendor error text kept in an error.
	maxErrorBody = 64 << 10

	// maxResponseBody bounds one unary response.
	maxResponseBody = 64 << 20
)

// api is one call's HTTP access to Cohere. It sends each request once: retry
// and fallback belong to the runtime, so a failed call comes back as it is.
type api struct {
	hc     *http.Client
	origin string
	token  string
}

// newAPI builds the access of one call. origin may be empty for the default;
// token must be non-empty.
func newAPI(base http.RoundTripper, origin, token string) *api {
	if origin == "" {
		origin = defaultOrigin
	}

	return &api{
		hc: &http.Client{
			Transport: base,
			// A redirect would move the token to another place; the vendor does
			// not redirect, so a 3xx is a failure that surfaces as it is.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		origin: origin,
		token:  token,
	}
}

// statusError is a non-2xx answer of the vendor.
type statusError struct {
	status int
	header http.Header
	body   []byte
}

func (e *statusError) Error() string { return fmt.Sprintf("cohere: HTTP %d", e.status) }

// do sends one POST. A 2xx answer is returned with its body open for the
// caller to close; any other status becomes a *statusError.
func (a *api) do(ctx context.Context, path, contentType, accept string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.origin+path, body)
	if err != nil {
		return nil, aiprovider.Failed(fmt.Errorf("cohere: build request: %w", err))
	}

	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", accept)
	req.Header.Set("X-Client-Name", "webitel-ai-hub")

	resp, err := a.hc.Do(req)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil
	}

	defer func() { _ = resp.Body.Close() }()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))

	return nil, &statusError{status: resp.StatusCode, header: resp.Header, body: raw}
}

// call sends a JSON request and decodes the JSON answer into out.
func (a *api) call(ctx context.Context, path string, in, out any) error {
	payload, err := json.Marshal(in)
	if err != nil {
		return aiprovider.Failed(fmt.Errorf("cohere: encode request: %w", err))
	}

	resp, err := a.do(ctx, path, "application/json", "application/json", bytes.NewReader(payload))
	if err != nil {
		return err
	}

	defer func() { _ = resp.Body.Close() }()

	return decode(resp.Body, out)
}

// decode reads one JSON answer of at most maxResponseBody bytes.
func decode(r io.Reader, out any) error { return decodeLimit(r, out, maxResponseBody) }

func decodeLimit(r io.Reader, out any, limit int64) error {
	lr := &io.LimitedReader{R: r, N: limit + 1}

	err := json.NewDecoder(lr).Decode(out)

	switch {
	case err == nil:
		return nil
	case lr.N <= 0:
		return aiprovider.Failed(errors.New("cohere: response is too large"))
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		// The caller's deadline, not a bad body.
		return err
	default:
		return aiprovider.Failed(fmt.Errorf("cohere: bad response: %w", err))
	}
}
