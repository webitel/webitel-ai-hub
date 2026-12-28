package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/webitel/webitel-go-kit/infra/transport/egress"
	"github.com/webitel/webitel-go-kit/infra/transport/httpclient"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/capture"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

const setupComplete = `{"setupComplete":{}}`

// liveServer is a local Live API. It records the handshake and the messages,
// confirms the setup and hands the connection to serve.
type liveServer struct {
	*httptest.Server

	mu       sync.Mutex
	path     string
	header   http.Header
	messages []any
}

func newLiveServer(t *testing.T, useTLS bool, serve func(ctx context.Context, ws *websocket.Conn)) *liveServer {
	t.Helper()

	s := &liveServer{}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.path, s.header = r.URL.Path, r.Header.Clone()
		s.mu.Unlock()

		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()

		if s.read(r.Context(), ws) != nil {
			return
		}

		// The Live API sends its JSON in binary frames.
		if ws.Write(r.Context(), websocket.MessageBinary, []byte(setupComplete)) == nil {
			serve(r.Context(), ws)
		}
	}))
	s.EnableHTTP2 = true // an upgrade needs HTTP/1.1, the client has to ask for it

	if useTLS {
		s.StartTLS()
	} else {
		s.Start()
	}

	t.Cleanup(s.Close)

	return s
}

// read records one message of the client.
func (s *liveServer) read(ctx context.Context, ws *websocket.Conn) error {
	_, data, err := ws.Read(ctx)
	if err != nil {
		return err
	}

	var msg any
	if err := json.Unmarshal(data, &msg); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.messages = append(s.messages, msg)

	return nil
}

func (s *liveServer) readAll(ctx context.Context, ws *websocket.Conn) {
	for s.read(ctx, ws) == nil {
	}
}

func (s *liveServer) seen() (path string, header http.Header, messages []any) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.path, s.header, s.messages
}

// providerHTTP is the client the service uses, with the test server allowed.
func providerHTTP(t *testing.T, allow string) *http.Client {
	t.Helper()

	policy, err := egress.ParseAllow(allow)
	if err != nil {
		t.Fatal(err)
	}

	hc, err := httpclient.New(httpclient.Config{},
		httpclient.WithEgressPolicy(egress.Policy{Allow: policy}), httpclient.WithInsecureSkipVerify())
	if err != nil {
		t.Fatal(err)
	}

	client := *hc.Client
	client.Transport = capture.NewTransport(hc.Transport)

	return &client
}

// openAt opens a session through the public constructor of a tier.
func openAt(
	ctx context.Context, t *testing.T, tier aiprovider.Tier, url, allow string,
) (aiprovider.RealtimeSession, error) {
	t.Helper()

	hc := providerHTTP(t, allow)

	reg, err := registry.New(Consumer(hc), Enterprise(hc))
	if err != nil {
		t.Fatal(err)
	}

	ep, cred := aiprovider.Endpoint{ModelName: "gemini-x"}, apiKey()
	if tier == aiprovider.TierEnterprise {
		ep, cred = vertexEndpoint(), bearer()
	}

	ep.BaseURL = url

	client, err := reg.Realtime(aiprovider.Descriptor{Provider: providerName, Tier: tier}, ep, cred)
	if err != nil {
		t.Fatal(err)
	}

	return client.Open(ctx, aiprovider.RealtimeConfig{Instructions: "be kind"})
}

func TestLiveSessionOverTheProviderClient(t *testing.T) {
	t.Parallel()

	tests := []struct {
		tier                      aiprovider.Tier
		path, authHeader, authVal string
		usage                     string
	}{
		{
			aiprovider.TierConsumer, "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent",
			"X-Goog-Api-Key", secret, `{"promptTokenCount":3,"responseTokenCount":7}`,
		},
		{
			aiprovider.TierEnterprise, "/ws/google.cloud.aiplatform.v1beta1.LlmBidiService/BidiGenerateContent",
			"Authorization", "Bearer " + secret,
			`{"promptTokenCount":3,"candidatesTokenCount":7,"candidatesTokensDetails":[{"modality":"AUDIO","tokenCount":7}]}`,
		},
	}

	for _, tt := range tests {
		// More than the default limit of the WebSocket library, 32 KiB.
		audio := bytes.Repeat([]byte{1, 2}, 100_000)

		var server *liveServer

		server = newLiveServer(t, true, func(ctx context.Context, ws *websocket.Conn) {
			if server.read(ctx, ws) != nil {
				return
			}

			frame, _ := json.Marshal(map[string]any{"serverContent": map[string]any{
				"modelTurn": map[string]any{"parts": []any{map[string]any{"inlineData": map[string]any{"data": audio}}}},
			}})
			_ = ws.Write(ctx, websocket.MessageBinary, frame)
			_ = ws.Write(ctx, websocket.MessageBinary, []byte(`{"usageMetadata":`+tt.usage+`}`))
			_ = ws.Close(websocket.StatusNormalClosure, "")
		})

		// The context of Open ends with it: the session has to live on.
		ctx, cancel := context.WithCancel(t.Context())
		s, err := openAt(ctx, t, tt.tier, server.URL, strings.TrimPrefix(server.URL, "https://"))

		cancel()

		if err != nil {
			t.Fatalf("%s: %v", tt.tier, err)
		}

		if err := s.SendAudio(t.Context(), []byte{1, 2}); err != nil {
			t.Fatalf("%s: %v", tt.tier, err)
		}

		if ev := recv(t, s); !bytes.Equal(ev.Audio, audio) {
			t.Errorf("%s: got %d bytes of audio, want %d", tt.tier, len(ev.Audio), len(audio))
		}

		if u, _ := recv(t, s).Usage.(aiprovider.RealtimeUsage); u.Tokens.PromptTokens != 3 || u.Tokens.ResponseTokens != 7 {
			t.Errorf("%s: usage = %+v", tt.tier, u)
		}

		if _, err := s.Recv(t.Context()); !errors.Is(err, io.EOF) {
			t.Errorf("%s: after a normal end: %v", tt.tier, err)
		}

		if err := s.Close(); err != nil {
			t.Errorf("%s: close: %v", tt.tier, err)
		}

		if err := s.SendText(t.Context(), "x"); !errors.Is(err, aiprovider.ErrFailed) {
			t.Errorf("%s: send after close: %v", tt.tier, err)
		}

		if path, header, _ := server.seen(); path != tt.path || header.Get(tt.authHeader) != tt.authVal {
			t.Errorf("%s: path = %s, %s = %q", tt.tier, path, tt.authHeader, header.Get(tt.authHeader))
		}
	}
}

func TestLiveObeysTheEgressPolicy(t *testing.T) {
	t.Parallel()

	server := newLiveServer(t, true, func(context.Context, *websocket.Conn) {})

	_, err := openAt(t.Context(), t, aiprovider.TierConsumer, server.URL, "")
	if !errors.Is(err, aiprovider.ErrFailed) {
		t.Errorf("err = %v", err)
	}

	if path, _, _ := server.seen(); path != "" {
		t.Error("the private address was reached")
	}
}

func TestLiveOpenErrors(t *testing.T) {
	t.Parallel()

	refuse := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}
	}
	// afterSetup answers the setup and ends the connection.
	afterSetup := func(answer func(ctx context.Context, ws *websocket.Conn)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer ws.CloseNow()

			if _, _, err := ws.Read(r.Context()); err == nil {
				answer(r.Context(), ws)
			}
		}
	}
	closeWith := func(code websocket.StatusCode, reason string) http.HandlerFunc {
		return afterSetup(func(_ context.Context, ws *websocket.Conn) { _ = ws.Close(code, reason) })
	}
	say := func(msg string) http.HandlerFunc {
		return afterSetup(func(ctx context.Context, ws *websocket.Conn) { _ = ws.Write(ctx, websocket.MessageText, []byte(msg)) })
	}

	tests := map[string]struct {
		handler http.HandlerFunc
		want    error
	}{
		"403":           {refuse(403, `{"error":{"code":403,"message":"denied","status":"PERMISSION_DENIED"}}`), aiprovider.ErrAuthFailed},
		"429, no JSON":  {refuse(429, "slow down"), aiprovider.ErrQuotaExceeded},
		"no upgrade":    {refuse(200, "hello"), aiprovider.ErrFailed},
		"redirect":      {http.RedirectHandler("https://evil.example", http.StatusFound).ServeHTTP, aiprovider.ErrFailed},
		"bad key":       {closeWith(1007, "API key not valid. Please pass a valid API key."), aiprovider.ErrAuthFailed},
		"no model":      {closeWith(1008, "models/x is not found for API version v1beta"), aiprovider.ErrModelNotFound},
		"no quota":      {closeWith(1011, "You exceeded your current quota"), aiprovider.ErrQuotaExceeded},
		"bad setup":     {closeWith(1007, "Request contains an invalid argument."), aiprovider.ErrInvalidRequest},
		"server fails":  {closeWith(1011, "Internal error"), aiprovider.ErrFailed},
		"closed early":  {closeWith(1000, ""), aiprovider.ErrFailed},
		"cut":           {afterSetup(func(context.Context, *websocket.Conn) {}), aiprovider.ErrFailed},
		"error message": {say(`{"error":{"code":429,"message":"m"}}`), aiprovider.ErrQuotaExceeded},
		"not JSON":      {say(`<html>`), aiprovider.ErrFailed},
		"no setup":      {say(`{"serverContent":{}}`), aiprovider.ErrFailed},
	}

	for name, tt := range tests {
		server := httptest.NewTLSServer(tt.handler)

		_, err := openAt(t.Context(), t, aiprovider.TierConsumer, server.URL, strings.TrimPrefix(server.URL, "https://"))
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: error = %v, want %v", name, err, tt.want)
		}

		server.Close()
	}
}

// An abandoned call must not wait for a server that does not answer.
func TestLiveOpenStopsWithTheContext(t *testing.T) {
	t.Parallel()

	reached := make(chan struct{})

	server := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(reached)
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(t.Context())

	go func() {
		<-reached
		cancel()
	}()

	_, err := openAt(ctx, t, aiprovider.TierConsumer, server.URL, strings.TrimPrefix(server.URL, "https://"))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

// A peer that stopped answering ends the session even when nobody speaks.
func TestLivePingFindsADeadPeer(t *testing.T) {
	t.Parallel()

	server := newLiveServer(t, false, func(ctx context.Context, _ *websocket.Conn) { <-ctx.Done() }) // reads nothing, so no pong

	conn, err := dialer(t, aiprovider.TierConsumer, server, 50*time.Millisecond).Connect(t.Context(), "gemini-x", liveTestConfig(t))
	if err != nil {
		t.Fatal(err)
	}

	received := make(chan error, 1)

	go func() {
		_, err := conn.Receive()
		received <- err
	}()

	select {
	case err := <-received:
		if !errors.Is(err, aiprovider.ErrFailed) {
			t.Errorf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the session is still open")
	}

	server.CloseClientConnections()
}
