// Package capture copies the bodies of a provider call on the wire, for the
// profiles whose data policy asks for it. Headers and URLs are never copied:
// they carry the key.
package capture

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
)

const truncated = "…[truncated]"

// Exchange holds the bodies of one provider call. It is safe for concurrent
// use: a transport may still send a request while the response is read.
type Exchange struct {
	request  *body
	response *body
}

// NewExchange copies up to limit bytes of each wanted body.
func NewExchange(limit int, request, response bool) *Exchange {
	e := new(Exchange)

	if request {
		e.request = &body{limit: limit}
	}

	if response {
		e.response = &body{limit: limit}
	}

	return e
}

// Request returns what was sent, nil when it was not wanted or nothing was sent.
func (e *Exchange) Request() *string { return e.request.text() }

// Response returns what was received so far.
func (e *Exchange) Response() *string { return e.response.text() }

type contextKey struct{}

// WithExchange makes the calls of the context fill e.
func WithExchange(ctx context.Context, e *Exchange) context.Context {
	return context.WithValue(ctx, contextKey{}, e)
}

type transport struct {
	next http.RoundTripper
}

// NewTransport copies the bodies of the requests whose context has an Exchange.
func NewTransport(next http.RoundTripper) http.RoundTripper {
	return transport{next: next}
}

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	e, ok := req.Context().Value(contextKey{}).(*Exchange)
	if !ok {
		return t.next.RoundTrip(req)
	}

	if e.request != nil && req.Body != nil && req.Body != http.NoBody {
		// A round tripper must not change the request of the caller.
		req = req.Clone(req.Context())
		req.Body = &tee{ReadCloser: req.Body, copy: e.request}
	}

	resp, err := t.next.RoundTrip(req)
	// An upgraded connection is written through its body, so it stays as it is.
	if err == nil && e.response != nil && resp.StatusCode != http.StatusSwitchingProtocols {
		resp.Body = &tee{ReadCloser: resp.Body, copy: e.response}
	}

	return resp, err
}

type tee struct {
	io.ReadCloser

	copy *body
}

func (t *tee) Read(p []byte) (int, error) {
	n, err := t.ReadCloser.Read(p)
	t.copy.write(p[:n])

	return n, err
}

type body struct {
	limit int

	mu   sync.Mutex
	data []byte
	cut  bool
}

func (b *body) write(p []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if free := b.limit - len(b.data); len(p) > free {
		p, b.cut = p[:free], true
	}

	b.data = append(b.data, p...)
}

func (b *body) text() *string {
	if b == nil {
		return nil
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.data) == 0 {
		return nil
	}

	text := strings.ToValidUTF8(string(b.data), "")
	if b.cut {
		text += truncated
	}

	return &text
}
