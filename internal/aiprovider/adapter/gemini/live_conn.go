package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

const (
	// liveOpenTimeout covers the handshake and the answer to the setup.
	liveOpenTimeout  = 15 * time.Second
	liveWriteTimeout = 10 * time.Second
	// livePingInterval finds a peer that is gone while nobody speaks. A pong is
	// awaited just as long.
	livePingInterval = 20 * time.Second
	// liveMessageLimit bounds one server message; audio comes in much smaller ones.
	liveMessageLimit = 16 << 20
)

// errLiveEnded reports that the server closed the session normally.
var errLiveEnded = errors.New("gemini: live session ended")

// liveMessage is a client message of the Live API. Exactly one field is set.
//
//nolint:tagliatelle // names of the Live API
type liveMessage struct {
	Setup         *genai.LiveClientSetup       `json:"setup,omitempty"`
	RealtimeInput *genai.LiveRealtimeInput     `json:"realtimeInput,omitempty"`
	ToolResponse  *genai.LiveToolResponseInput `json:"toolResponse,omitempty"`
}

// liveDialer opens Live sessions over the HTTP client of the adapter. The SDK
// has its own Live client, but it dials with a global dialer: past the egress
// policy, the proxy and the TLS settings of the HTTP client, and without a
// context, so an abandoned call cannot stop it. TestLiveMatchesTheSDK keeps the
// messages in step with the SDK.
type liveDialer struct {
	cfg       *genai.ClientConfig
	pingEvery time.Duration
}

func (d liveDialer) Connect(ctx context.Context, model string, cfg *genai.LiveConnectConfig) (liveConn, error) {
	ctx, cancel := context.WithTimeout(ctx, liveOpenTimeout)
	defer cancel()

	header := http.Header{}
	if d.cfg.Backend == backendGeminiAPI {
		header.Set("X-Goog-Api-Key", d.cfg.APIKey)
	}

	// On Agent Platform the transport of the HTTP client adds the access token.
	ws, resp, err := websocket.Dial(ctx, d.url(), &websocket.DialOptions{HTTPClient: d.cfg.HTTPClient, HTTPHeader: header}) //nolint:bodyclose // Dial closes it
	if err != nil {
		return nil, handshakeError(resp, err)
	}

	ws.SetReadLimit(liveMessageLimit)

	c := &liveSocket{ws: ws, done: make(chan struct{})}

	if err := c.setUp(ctx, d.setup(model, cfg)); err != nil {
		_ = ws.CloseNow()

		return nil, err
	}

	go c.keepAlive(d.pingEvery)

	return c, nil
}

func (d liveDialer) url() string {
	// The two really differ in the separator before the method.
	method := "google.ai.generativelanguage." + d.cfg.HTTPOptions.APIVersion + ".GenerativeService.BidiGenerateContent"
	if d.cfg.Backend == backendVertexAI {
		method = "google.cloud.aiplatform." + d.cfg.HTTPOptions.APIVersion + ".LlmBidiService/BidiGenerateContent"
	}

	return strings.TrimRight(d.cfg.HTTPOptions.BaseURL, "/") + "/ws/" + method
}

func (d liveDialer) setup(model string, cfg *genai.LiveConnectConfig) *genai.LiveClientSetup {
	return &genai.LiveClientSetup{
		Model: d.modelPath(model),
		GenerationConfig: &genai.GenerationConfig{
			ResponseModalities: cfg.ResponseModalities,
			Temperature:        cfg.Temperature,
			TopP:               cfg.TopP,
			TopK:               cfg.TopK,
			MaxOutputTokens:    cfg.MaxOutputTokens,
			Seed:               cfg.Seed,
			SpeechConfig:       cfg.SpeechConfig,
			ThinkingConfig:     cfg.ThinkingConfig,
		},
		SystemInstruction:        cfg.SystemInstruction,
		Tools:                    cfg.Tools,
		RealtimeInputConfig:      cfg.RealtimeInputConfig,
		SessionResumption:        cfg.SessionResumption,
		ContextWindowCompression: cfg.ContextWindowCompression,
		InputAudioTranscription:  cfg.InputAudioTranscription,
		OutputAudioTranscription: cfg.OutputAudioTranscription,
	}
}

// modelPath is the resource name of a model. The setup has it in the body, so
// unlike in a REST call it does not become a part of the URL.
func (d liveDialer) modelPath(model string) string {
	if d.cfg.Backend != backendVertexAI {
		if strings.HasPrefix(model, "tunedModels/") {
			return model
		}

		return "models/" + model
	}

	if strings.HasPrefix(model, "projects/") {
		return model
	}

	if !strings.HasPrefix(model, "publishers/") {
		publisher, name, ok := strings.Cut(model, "/")
		if !ok {
			publisher, name = "google", model
		}

		model = "publishers/" + publisher + "/models/" + name
	}

	return "projects/" + d.cfg.Project + "/locations/" + d.cfg.Location + "/" + model
}

// handshakeError classifies a refused upgrade by its HTTP response, like any
// other call, and a failure without a response as a transport error.
func handshakeError(resp *http.Response, err error) error {
	if resp == nil || resp.StatusCode == http.StatusSwitchingProtocols {
		return aiprovider.MapTransport(err)
	}

	// A redirect or a page instead of an upgrade says nothing about the request.
	if resp.StatusCode < http.StatusBadRequest {
		return aiprovider.Failed(err)
	}

	// Dial keeps the start of the body, which is enough for the message.
	body, _ := io.ReadAll(resp.Body)

	return mapError(errorBody(resp.StatusCode, body))
}

// errorBody reads the error object of Google APIs. A body without one becomes
// the message.
func errorBody(status int, body []byte) genai.APIError {
	var parsed struct {
		Error *genai.APIError `json:"error"`
	}

	if json.Unmarshal(body, &parsed) == nil && parsed.Error != nil {
		parsed.Error.Code = status

		return *parsed.Error
	}

	return genai.APIError{Code: status, Message: string(body)}
}

// liveSocket is one open session. Writes may run concurrently with each other
// and with Receive.
type liveSocket struct {
	ws   *websocket.Conn
	done chan struct{} // closed by Close, which its caller runs once
}

func (c *liveSocket) setUp(ctx context.Context, setup *genai.LiveClientSetup) error {
	if err := c.write(ctx, liveMessage{Setup: setup}); err != nil {
		return err
	}

	msg, err := c.read(ctx)

	switch {
	case errors.Is(err, errLiveEnded):
		return aiprovider.Failed(errors.New("gemini: live session was closed during the setup"))
	case err != nil:
		return err
	case msg.SetupComplete == nil:
		return aiprovider.Failed(errors.New("gemini: live server did not confirm the setup"))
	}

	return nil
}

func (c *liveSocket) SendRealtimeInput(ctx context.Context, input genai.LiveRealtimeInput) error {
	return c.send(ctx, liveMessage{RealtimeInput: &input})
}

func (c *liveSocket) SendToolResponse(ctx context.Context, input genai.LiveToolResponseInput) error {
	return c.send(ctx, liveMessage{ToolResponse: &input})
}

// send writes one message. A write cut in the middle breaks the connection, so
// a canceled ctx only keeps a write from starting.
func (c *liveSocket) send(ctx context.Context, msg liveMessage) error {
	if err := ctx.Err(); err != nil {
		return aiprovider.MapTransport(err)
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), liveWriteTimeout)
	defer cancel()

	return c.write(ctx, msg)
}

func (c *liveSocket) write(ctx context.Context, msg liveMessage) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return aiprovider.InvalidRequest(fmt.Errorf("gemini: encode live message: %w", err))
	}

	return closeError(c.ws.Write(ctx, websocket.MessageText, data))
}

// Receive blocks until the next server message; Close ends it.
func (c *liveSocket) Receive() (*genai.LiveServerMessage, error) {
	return c.read(context.Background())
}

func (c *liveSocket) read(ctx context.Context) (*genai.LiveServerMessage, error) {
	// The server sends JSON in binary frames too, so the type is not checked.
	_, data, err := c.ws.Read(ctx)
	if err != nil {
		return nil, closeError(err)
	}

	return serverMessage(data)
}

// serverMessage decodes one server message. Agent Platform names the output
// tokens of the usage as in a REST answer, the Gemini API as the SDK type does.
//
//nolint:tagliatelle // names of the Live API
func serverMessage(data []byte) (*genai.LiveServerMessage, error) {
	var extra struct {
		Error         *genai.APIError `json:"error"`
		UsageMetadata struct {
			CandidatesTokenCount    int32                       `json:"candidatesTokenCount"`
			CandidatesTokensDetails []*genai.ModalityTokenCount `json:"candidatesTokensDetails"`
		} `json:"usageMetadata"`
	}

	msg := new(genai.LiveServerMessage)

	if err := errors.Join(json.Unmarshal(data, &extra), json.Unmarshal(data, msg)); err != nil {
		return nil, aiprovider.Failed(fmt.Errorf("gemini: bad live message: %w", err))
	}

	if extra.Error != nil {
		return nil, mapError(*extra.Error)
	}

	if u := msg.UsageMetadata; u != nil {
		if u.ResponseTokenCount == 0 {
			u.ResponseTokenCount = extra.UsageMetadata.CandidatesTokenCount
		}

		if len(u.ResponseTokensDetails) == 0 {
			u.ResponseTokensDetails = extra.UsageMetadata.CandidatesTokensDetails
		}
	}

	return msg, nil
}

// closeError classifies the end of a connection. The Live API reports a refused
// key, model or quota in the close frame, after a successful handshake, and only
// its text tells them apart.
func closeError(err error) error {
	var frame websocket.CloseError
	if !errors.As(err, &frame) {
		return aiprovider.MapTransport(err)
	}

	if frame.Code == websocket.StatusNormalClosure {
		return errLiveEnded
	}

	cause := fmt.Errorf("gemini: live session closed with %d: %s", frame.Code, frame.Reason)

	switch reason := strings.ToLower(frame.Reason); {
	case strings.Contains(reason, "api key"):
		return aiprovider.AuthFailed(cause)
	case strings.Contains(reason, "quota"):
		return withCause(aiprovider.ErrQuotaExceeded, cause)
	case strings.Contains(reason, "not found"):
		return aiprovider.ModelNotFound(cause)
	case frame.Code == websocket.StatusInvalidFramePayloadData, frame.Code == websocket.StatusPolicyViolation:
		return aiprovider.InvalidRequest(cause)
	default:
		return aiprovider.Failed(cause)
	}
}

// keepAlive drops the connection when the peer stops answering, which ends
// Receive with an error.
func (c *liveSocket) keepAlive(every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()

	for {
		select {
		case <-c.done:
			return
		case <-ticker.C:
		}

		ctx, cancel := context.WithTimeout(context.Background(), every)
		err := c.ws.Ping(ctx)

		cancel()

		if err != nil {
			_ = c.ws.CloseNow()

			return
		}
	}
}

func (c *liveSocket) Close() error {
	close(c.done)

	// The session is over for the caller whatever the peer answers.
	_ = c.ws.Close(websocket.StatusNormalClosure, "")

	return nil
}
