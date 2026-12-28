package grpc_test

import (
	"context"
	stderrors "errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/webitel/webitel-go-kit/infra/transport/grpcserver"
	"github.com/webitel/webitel-go-kit/infra/webitel/auth"
	"github.com/webitel/webitel-go-kit/pkg/errors"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
	"github.com/webitel/webitel-ai-hub/api/aibots"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	handler "github.com/webitel/webitel-ai-hub/internal/handler/grpc"
	"github.com/webitel/webitel-ai-hub/internal/service/session"
)

const (
	realtimeType = aiv1.CapabilityType_CAPABILITY_TYPE_REALTIME
	voiceWait    = 10 * time.Second
)

// voiceHub runs both servers of the service, as the application does.
type voiceHub struct {
	profileSetup

	main     *grpcserver.Server
	sessions aiv1.SessionServiceClient
	audio    aibots.ConverseServiceClient
}

func newVoiceHub(t *testing.T, maxSessions int) voiceHub {
	t.Helper()

	s := newProfileSetup(t)
	s.models[realtimeType] = createModel(t, "gemini", aiv1.Tier_TIER_CONSUMER, realtimeType)

	voice, err := session.NewService(api.calls, slog.New(slog.DiscardHandler), maxSessions)
	if err != nil {
		t.Fatal(err)
	}

	user, _ := auth.SessionFromContext(s.ctx)

	audio, audioConn := startServer(t, grpcserver.WithoutAuth(), func(srv *grpcserver.Server) {
		aibots.RegisterConverseServiceServer(srv, handler.NewConverseServer(voice))
	})
	main, mainConn := startServer(t, grpcserver.WithAuth(func(ctx context.Context) (context.Context, error) {
		return auth.ContextWithSession(ctx, user), nil
	}), func(srv *grpcserver.Server) {
		aiv1.RegisterSessionServiceServer(srv, handler.NewSessionServer(voice, audio.Endpoint))
	})

	return voiceHub{
		profileSetup: s, main: main,
		sessions: aiv1.NewSessionServiceClient(mainConn), audio: aibots.NewConverseServiceClient(audioConn),
	}
}

func startServer(
	t *testing.T, access grpcserver.Option, register func(*grpcserver.Server),
) (*grpcserver.Server, *grpc.ClientConn) {
	t.Helper()

	srv, err := grpcserver.New(grpcserver.Config{Addr: "127.0.0.1:0", ShutdownTimeout: voiceWait}, access)
	if err != nil {
		t.Fatal(err)
	}

	register(srv)

	if err := srv.Start(t.Context()); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = srv.Stop(context.Background()) })

	endpoint, err := srv.Endpoint()
	if err != nil {
		t.Fatal(err)
	}

	conn, err := grpc.NewClient(strings.TrimPrefix(endpoint, "grpc://"), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	return srv, conn
}

// remote restores the error a client of the service got.
func remote(err error) error { return errors.FromStatus(status.Convert(err)) }

// conversation is one session seen by the scenario, the call and the model.
type conversation struct {
	flow    grpc.BidiStreamingClient[aiv1.RunVoiceSessionRequest, aiv1.RunVoiceSessionResponse]
	leave   context.CancelFunc // breaks the stream of the scenario
	created *aiv1.VoiceSessionCreated
	opened  chan *vendorVoice

	call   grpc.BidiStreamingClient[aibots.ConverseRequest, aibots.ConverseResponse]
	hangup context.CancelFunc
	model  *vendorVoice
}

// begin opens a session without audio. The error is the one of the first message.
func (h voiceHub) begin(t *testing.T, setup *aiv1.VoiceSetup) (*conversation, error) {
	t.Helper()

	c := &conversation{opened: make(chan *vendorVoice, 1)}

	voiceCalls.Store(t.Name(), c.opened)

	setup.Instructions = &aiv1.VoiceSetup_Text{Text: t.Name()}
	setup.UsageContext = usageContext

	ctx, cancel := context.WithTimeout(t.Context(), voiceWait)
	t.Cleanup(cancel)

	c.leave = cancel

	var err error
	if c.flow, err = h.sessions.RunVoiceSession(ctx); err != nil {
		t.Fatal(err)
	}

	c.tell(t, &aiv1.RunVoiceSessionRequest{Payload: &aiv1.RunVoiceSessionRequest_Setup{Setup: setup}})

	first, err := c.flow.Recv()
	c.created = first.GetCreated()

	return c, err
}

// dial connects the audio stream of a session, like mod_grpc.
func (h voiceHub) dial(
	t *testing.T, dialogID string,
) (grpc.BidiStreamingClient[aibots.ConverseRequest, aibots.ConverseResponse], context.CancelFunc) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), voiceWait)
	t.Cleanup(cancel)

	call, err := h.audio.Converse(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if err := call.Send(&aibots.ConverseRequest{RequestType: &aibots.ConverseRequest_Config{
		Config: &aibots.Config{ConversationId: "channel", DialogId: dialogID},
	}}); err != nil {
		t.Fatal(err)
	}

	return call, cancel
}

// talk opens a session with audio.
func (h voiceHub) talk(t *testing.T, profileID string, setup *aiv1.VoiceSetup) *conversation {
	t.Helper()

	setup.Profile = reference(profileID)

	c, err := h.begin(t, setup)
	if err != nil {
		t.Fatal(err)
	}

	c.call, c.hangup = h.dial(t, c.created.GetDialogId())
	c.model = receive(t, c.opened)

	return c
}

func receive[T any](t *testing.T, from <-chan T) T {
	t.Helper()

	select {
	case v := <-from:
		return v
	case <-time.After(voiceWait):
		t.Fatalf("no %T came", *new(T))
		panic("unreachable")
	}
}

func (c *conversation) tell(t *testing.T, req *aiv1.RunVoiceSessionRequest) {
	t.Helper()

	if err := c.flow.Send(req); err != nil {
		t.Fatal(err)
	}
}

func (c *conversation) reply(t *testing.T, id string, output map[string]any, more bool) {
	t.Helper()

	c.tell(t, &aiv1.RunVoiceSessionRequest{Payload: &aiv1.RunVoiceSessionRequest_ToolReply{ToolReply: &aiv1.ToolReply{
		Result: &aiv1.ToolResult{Id: id, Name: "find", Output: object(t, output)}, WillContinue: more,
		Scheduling: aiv1.ToolScheduling_TOOL_SCHEDULING_WHEN_IDLE,
	}}})
}

func (c *conversation) next(t *testing.T) *aiv1.RunVoiceSessionResponse {
	t.Helper()

	resp, err := c.flow.Recv()
	if err != nil {
		t.Fatal(err)
	}

	return resp
}

func (c *conversation) wantPhrase(t *testing.T, speaker aiv1.Transcript_Speaker, text string) {
	t.Helper()

	if got := c.next(t).GetTranscript(); got.GetSpeaker() != speaker || got.GetText() != text {
		t.Errorf("transcript = %v, want %v %q", got, speaker, text)
	}
}

func (c *conversation) wantPlayed(t *testing.T, want *aibots.ConverseResponse) {
	t.Helper()

	got, err := c.call.Recv()
	if err != nil {
		t.Fatal(err)
	}

	if !proto.Equal(got, want) {
		t.Errorf("played %v, want %v", got, want)
	}
}

// wantEnd checks that both streams and the provider end, the scenario with code.
func (c *conversation) wantEnd(t *testing.T, code codes.Code, id string) {
	t.Helper()

	var err error
	for err == nil {
		_, err = c.flow.Recv()
	}

	if code == codes.OK {
		if !stderrors.Is(err, io.EOF) {
			t.Errorf("the session ended with %v", err)
		}
	} else {
		wantError(t, remote(err), code, id)
	}

	receive(t, c.model.closed)

	for err = nil; err == nil; {
		_, err = c.call.Recv()
	}
}

func (h voiceHub) voiceProfile(name string) *aiv1.Profile { return h.profile(name, realtimeType) }

func TestVoiceConversation(t *testing.T) {
	t.Parallel()

	h := newVoiceHub(t, 1)
	in := h.voiceProfile("bot")
	in.Params = object(t, map[string]any{"voice": "Kore", "silence_duration_ms": 100, "allow_interruption": true})
	in.DataPolicy = capture(aiv1.ContentCaptureMode_CONTENT_CAPTURE_MODE_ALL, 7)
	id := h.mustCreate(t, in).GetId()

	c := h.talk(t, id, &aiv1.VoiceSetup{
		StartMessage: "hello", ReturnTranscript: true, AllowInterruption: proto.Bool(false),
		VoiceActivityDetection: &aiv1.VoiceActivityDetection{SilenceDurationMs: proto.Int32(700)},
		Tools:                  []*aiv1.Tool{{Name: "find", Parameters: object(t, map[string]any{"type": "object"})}},
	})

	if c.created.GetInputRateHz() != 16000 || c.created.GetConnection() == "" {
		t.Errorf("created = %v", c.created)
	}

	params, err := c.model.endpoint.DecodeParams()
	if err != nil {
		t.Fatal(err)
	}

	if params.Voice != "Kore" || *params.SilenceDurationMs != 700 || *params.AllowInterruption {
		t.Errorf("params = %s, want the setup over the profile", c.model.endpoint.Params)
	}

	if cfg := c.model.config; cfg.StartMessage != "hello" || cfg.Tools[0].Name != "find" ||
		cfg.InputRateHz != 16000 || cfg.OutputRateHz != 24000 {
		t.Errorf("config = %+v", cfg)
	}

	// The model greets, the person answers.
	c.model.says("Good ")
	c.model.says("day")
	c.wantPlayed(t, &aibots.ConverseResponse{AudioData: []byte("Good ")})
	c.wantPlayed(t, &aibots.ConverseResponse{AudioData: []byte("day")})
	c.model.event(aiprovider.EventTurnComplete)
	c.wantPhrase(t, aiv1.Transcript_SPEAKER_MODEL, "Good day")

	if err := c.call.Send(&aibots.ConverseRequest{RequestType: &aibots.ConverseRequest_Input{
		Input: &aibots.Input{Data: &aibots.Input_AudioData{AudioData: make([]byte, 32000)}},
	}}); err != nil {
		t.Fatal(err)
	}

	if got := receive(t, c.model.heard); len(got) != 32000 {
		t.Errorf("the model heard %d bytes", len(got))
	}

	// A function call: the model gets the partial results with the last one.
	c.model.hears("find x")
	c.model.calls("c1")
	c.wantPhrase(t, aiv1.Transcript_SPEAKER_PERSON, "find x")

	if call := c.next(t).GetToolCall(); call.GetId() != "c1" || call.GetName() != "find" || call.GetArgs().AsMap()["q"] != "x" {
		t.Errorf("tool call = %v", call)
	}

	c.reply(t, "stray", nil, false)
	c.reply(t, "c1", map[string]any{"n": 1}, true)
	c.reply(t, "c1", map[string]any{"n": 2}, false)

	result := receive(t, c.model.results)
	if got := strings.ReplaceAll(string(result.Output), " ", ""); got != `{"results":[{"n":1},{"n":2}]}` ||
		result.ID != "c1" || result.Scheduling != aiprovider.ToolSchedulingUnspecified {
		t.Errorf("result = %+v %s", result, got)
	}

	// The scenario ends the session at once, but the goodbye is played whole.
	if err := c.flow.CloseSend(); err != nil {
		t.Fatal(err)
	}

	c.model.says("Bye")

	for range 2 {
		c.model.events <- aiprovider.Event{Type: aiprovider.EventUsage, Usage: aiprovider.RealtimeUsage{
			Tokens: aiprovider.TokenUsage{
				PromptTokens: 10, ResponseTokens: 3, ThinkingTokens: 1, ThoughtsOutsideResponse: true,
			},
			ToolUsePromptTokens: 5,
		}}
	}

	c.wantPlayed(t, &aibots.ConverseResponse{AudioData: []byte("Bye")})
	c.model.event(aiprovider.EventTurnComplete)
	c.wantPhrase(t, aiv1.Transcript_SPEAKER_MODEL, "Bye")
	c.wantEnd(t, codes.OK, "")

	records := ledgerOf(t, id)
	if len(records) != 1 || records[0].status != "ok" || records[0].input != 30 || records[0].output != 8 ||
		records[0].request != nil || records[0].response == nil {
		t.Fatalf("records = %+v", records)
	}

	want := `[{"role":"assistant","text":"Good day"},{"role":"user","text":"find x"},` +
		`{"tool_call":"find","id":"c1","content":{"q":"x"}},{"tool_result":"find","id":"c1","content":{"n":1}},` +
		`{"tool_result":"find","id":"c1","content":{"n":2}},{"role":"assistant","text":"Bye"}]`
	if *records[0].response != want {
		t.Errorf("content = %s\nwant      %s", *records[0].response, want)
	}

	var audioMs int
	if err := api.db.QueryRow("SELECT audio_ms FROM ai.ledger WHERE profile_id = $1", id).Scan(&audioMs); err != nil || audioMs != 1000 {
		t.Errorf("audio = %d ms (%v), want the second the person spoke", audioMs, err)
	}
}

// An interruption drops the speech that was not played and stops the timers.
func TestVoiceInterruptionAndTimers(t *testing.T) {
	t.Parallel()

	h := newVoiceHub(t, 1)
	c := h.talk(t, h.mustCreate(t, h.voiceProfile("bot")).GetId(), &aiv1.VoiceSetup{
		TimeoutEvents: []*aiv1.TimeoutEvent{
			{Name: "silence", Trigger: aiv1.TimeoutEvent_TRIGGER_TURN_COMPLETE, TimeoutSec: 1},
			{Name: "long silence", Trigger: aiv1.TimeoutEvent_TRIGGER_TURN_COMPLETE, TimeoutSec: 2},
		},
	})

	c.model.event(aiprovider.EventTurnComplete)
	c.model.event(aiprovider.EventInterrupted)
	c.wantPlayed(t, &aibots.ConverseResponse{StopTalk: true})

	time.Sleep(1200 * time.Millisecond)

	started := time.Now()

	c.model.event(aiprovider.EventTurnComplete)

	for _, name := range []string{"silence", "long silence"} {
		fired := c.next(t).GetTimeout()
		if fired.GetName() != name || fired.GetId() == "" || time.Since(started) < 900*time.Millisecond {
			t.Errorf("fired %v after %s, want %q", fired, time.Since(started), name)
		}

		c.tell(t, &aiv1.RunVoiceSessionRequest{Payload: &aiv1.RunVoiceSessionRequest_TimeoutReply{
			TimeoutReply: &aiv1.TimeoutReply{Id: fired.GetId(), Output: strings.TrimPrefix(name, "silence")},
		}})
	}

	// The empty answer to the first one does not reach the model.
	if got := receive(t, c.model.texts); got != "long silence" {
		t.Errorf("text = %q", got)
	}

	c.hangup()
	c.wantEnd(t, codes.OK, "")
}

// The model goes on while a background function runs, and nobody asks the person who
// waits for the result why they are silent.
func TestVoiceBackgroundFunction(t *testing.T) {
	t.Parallel()

	h := newVoiceHub(t, 1)
	c := h.talk(t, h.mustCreate(t, h.voiceProfile("bot")).GetId(), &aiv1.VoiceSetup{
		Tools: []*aiv1.Tool{{Name: "find", Background: true}},
		TimeoutEvents: []*aiv1.TimeoutEvent{
			{Name: "silence", Trigger: aiv1.TimeoutEvent_TRIGGER_TURN_COMPLETE, TimeoutSec: 1},
		},
	})

	if !c.model.config.Tools[0].Background {
		t.Errorf("tools = %+v", c.model.config.Tools)
	}

	c.model.calls("c1")

	if id := c.next(t).GetToolCall().GetId(); id != "c1" {
		t.Errorf("tool call = %q", id)
	}

	c.model.says("Checking")
	c.wantPlayed(t, &aibots.ConverseResponse{AudioData: []byte("Checking")})
	c.model.event(aiprovider.EventTurnComplete)

	time.Sleep(1200 * time.Millisecond)

	answered := time.Now()

	c.tell(t, &aiv1.RunVoiceSessionRequest{Payload: &aiv1.RunVoiceSessionRequest_ToolReply{ToolReply: &aiv1.ToolReply{
		Result: &aiv1.ToolResult{Id: "c1", Name: "find"}, Scheduling: aiv1.ToolScheduling_TOOL_SCHEDULING_SILENT,
	}}})

	if result := receive(t, c.model.results); result.Scheduling != aiprovider.ToolSchedulingSilent {
		t.Errorf("result = %+v", result)
	}

	// The model says nothing about the result, so the silence begins with it.
	if name := c.next(t).GetTimeout().GetName(); name != "silence" || time.Since(answered) < 900*time.Millisecond {
		t.Errorf("fired %q after %s", name, time.Since(answered))
	}

	c.hangup()
	c.wantEnd(t, codes.OK, "")
}

// A provider may keep silent about a result that comes between two turns, so the model
// gets it once the conversation pauses, as the caller has scheduled it.
func TestVoiceBackgroundResultIsTold(t *testing.T) {
	t.Parallel()

	h := newVoiceHub(t, 1)
	c := h.talk(t, h.mustCreate(t, h.voiceProfile("bot")).GetId(), &aiv1.VoiceSetup{
		Tools: []*aiv1.Tool{{Name: "find", Background: true}},
		TimeoutEvents: []*aiv1.TimeoutEvent{
			{Name: "silence", Trigger: aiv1.TimeoutEvent_TRIGGER_TURN_COMPLETE, TimeoutSec: 1},
		},
	})

	c.model.calls("c1")
	c.next(t)
	c.model.says("Checking")
	c.wantPlayed(t, &aibots.ConverseResponse{AudioData: []byte("Checking")})

	c.tell(t, &aiv1.RunVoiceSessionRequest{Payload: &aiv1.RunVoiceSessionRequest_ToolReply{ToolReply: &aiv1.ToolReply{
		Result: &aiv1.ToolResult{Id: "c1", Name: "find"}, Scheduling: aiv1.ToolScheduling_TOOL_SCHEDULING_WHEN_IDLE,
	}}})

	select {
	case result := <-c.model.results:
		t.Errorf("result = %+v while the model speaks", result)
	case <-time.After(300 * time.Millisecond):
	}

	c.model.event(aiprovider.EventTurnComplete)

	if result := receive(t, c.model.results); result.ID != "c1" || result.Scheduling != aiprovider.ToolSchedulingWhenIdle {
		t.Errorf("result = %+v", result)
	}

	c.model.says("Found")
	c.wantPlayed(t, &aibots.ConverseResponse{AudioData: []byte("Found")})
	c.model.event(aiprovider.EventTurnComplete)

	if name := c.next(t).GetTimeout().GetName(); name != "silence" {
		t.Errorf("fired %q", name)
	}

	select {
	case text := <-c.model.texts:
		t.Errorf("the result comes again: %q", text)
	default:
	}

	c.hangup()
	c.wantEnd(t, codes.OK, "")
}

// Flow and FreeSWITCH do not see a new connection to the provider, and the phrase of
// the caller has no repeated words.
func TestVoiceProviderReconnects(t *testing.T) {
	t.Parallel()

	h := newVoiceHub(t, 1)
	c := h.talk(t, h.mustCreate(t, h.voiceProfile("bot")).GetId(), &aiv1.VoiceSetup{ReturnTranscript: true})

	c.model.hears("I have")
	c.model.hears(" no")

	c.model.events <- aiprovider.Event{Type: aiprovider.EventReconnected, Text: " no"}

	c.model.hears(" no internet")
	c.model.event(aiprovider.EventTurnComplete)
	c.wantPhrase(t, aiv1.Transcript_SPEAKER_PERSON, "I have no internet")

	c.hangup()
	c.wantEnd(t, codes.OK, "")
}

func TestVoiceEnds(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		end    func(c *conversation)
		code   codes.Code
		id     string
		status string
	}{
		"hangup":              {func(c *conversation) { c.hangup() }, codes.OK, "", "ok"},
		"nothing to say":      {func(c *conversation) { _ = c.flow.CloseSend() }, codes.OK, "", "ok"},
		"the scenario leaves": {func(c *conversation) { c.leave() }, codes.Canceled, "", "canceled"},
		"the provider ends":   {func(c *conversation) { close(c.model.events) }, codes.Unavailable, "ai_hub.provider.failed", "failed"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newVoiceHub(t, 1)
			id := h.mustCreate(t, h.voiceProfile("bot")).GetId()
			c := h.talk(t, id, &aiv1.VoiceSetup{})

			// The order to stop shows that the session is running.
			c.model.event(aiprovider.EventInterrupted)
			c.wantPlayed(t, &aibots.ConverseResponse{StopTalk: true})

			tt.end(c)
			c.wantEnd(t, tt.code, tt.id)

			// The canceled stream ends for its client before the session does.
			var records []ledgerRow
			for deadline := time.Now().Add(voiceWait); len(records) == 0 && time.Now().Before(deadline); {
				records = ledgerOf(t, id)
			}

			if len(records) != 1 || records[0].status != tt.status {
				t.Errorf("records = %+v, want one %s", records, tt.status)
			}

			// The place is free again.
			if _, err := h.begin(t, &aiv1.VoiceSetup{Profile: reference(id)}); err != nil {
				t.Errorf("the next session: %v", err)
			}
		})
	}
}

func TestVoiceRefusals(t *testing.T) {
	t.Parallel()

	h := newVoiceHub(t, 1)
	id := h.mustCreate(t, h.voiceProfile("bot")).GetId()

	_, err := h.begin(t, &aiv1.VoiceSetup{Profile: reference(h.mustCreate(t, h.profile("text", llm)).GetId())})
	wantError(t, remote(err), codes.FailedPrecondition, "ai_hub.profile.type_mismatch")

	c := h.talk(t, id, &aiv1.VoiceSetup{})

	_, err = h.begin(t, &aiv1.VoiceSetup{Profile: reference(id)})
	wantError(t, remote(err), codes.ResourceExhausted, "ai_hub.session.capacity_exhausted")

	for dialogID, want := range map[string]struct {
		code codes.Code
		id   string
	}{
		c.created.GetDialogId():                {codes.FailedPrecondition, "ai_hub.session.audio_attached"},
		"7e57d004-2b97-4e7a-b45f-5387367791cd": {codes.NotFound, "ai_hub.session.not_found"},
		"x":                                    {codes.InvalidArgument, "ai_hub.session.dialog_id_invalid"},
	} {
		call, _ := h.dial(t, dialogID)
		_, err := call.Recv()
		wantError(t, remote(err), want.code, want.id)
	}

	c.tell(t, &aiv1.RunVoiceSessionRequest{Payload: &aiv1.RunVoiceSessionRequest_Setup{
		Setup: &aiv1.VoiceSetup{Profile: reference(id), UsageContext: usageContext},
	}})
	c.wantEnd(t, codes.InvalidArgument, "ai_hub.session.setup_misplaced")
}

// The provider is called when the audio comes, and so is the fallback.
func TestVoiceFallback(t *testing.T) {
	t.Parallel()

	h := newVoiceHub(t, 1)
	mainID, fallbackID := h.failover(t, keyDown, realtimeType, h.voiceProfile("spare"))

	c := h.talk(t, mainID, &aiv1.VoiceSetup{})
	c.hangup()
	c.wantEnd(t, codes.OK, "")

	if failed, served := ledgerOf(t, mainID), ledgerOf(t, fallbackID); len(failed) != 1 || len(served) != 1 ||
		failed[0].status != "failed" || served[0].status != "ok" || served[0].fallbackFrom != failed[0].id {
		t.Errorf("records = %+v and %+v", failed, served)
	}
}

func TestVoiceProviderDown(t *testing.T) {
	t.Parallel()

	h := newVoiceHub(t, 1)
	down := h.withKey(t, keyDown)

	c, err := h.begin(t, &aiv1.VoiceSetup{Profile: reference(down.mustCreate(t, down.profile("bot", realtimeType)).GetId())})
	if err != nil {
		t.Fatal(err)
	}

	h.dial(t, c.created.GetDialogId())

	_, err = c.flow.Recv()
	wantError(t, remote(err), codes.Unavailable, "ai_hub.provider.failed")
}

// A stopping instance takes no new sessions and lets the open ones end.
func TestVoiceSurvivesShutdown(t *testing.T) {
	t.Parallel()

	h := newVoiceHub(t, 5)
	id := h.mustCreate(t, h.voiceProfile("bot")).GetId()
	c := h.talk(t, id, &aiv1.VoiceSetup{ReturnTranscript: true})

	stopped := make(chan error, 1)

	go func() { stopped <- h.main.Stop(context.Background()) }()

	// The refusal shows that the stop has begun.
	for deadline := time.Now().Add(voiceWait); ; time.Sleep(10 * time.Millisecond) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)

		stream, err := h.sessions.RunVoiceSession(ctx)
		if err == nil {
			_, err = stream.Header()
		}

		cancel()

		if errors.Code(remote(err)) == codes.Unavailable {
			break
		}

		if time.Now().After(deadline) {
			t.Fatalf("a new session was not refused: %v", err)
		}
	}

	c.model.says("still here")
	c.wantPlayed(t, &aibots.ConverseResponse{AudioData: []byte("still here")})
	c.model.event(aiprovider.EventTurnComplete)
	c.wantPhrase(t, aiv1.Transcript_SPEAKER_MODEL, "still here")

	c.hangup()
	c.wantEnd(t, codes.OK, "")

	if err := receive(t, stopped); err != nil {
		t.Errorf("stop: %v", err)
	}
}
