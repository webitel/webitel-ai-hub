package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/static"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

type chatInput struct {
	Config       callConfig
	Instructions string
	Prompt       string
	Tools        bool

	// Host runs the tools the model asks for; the zero value runs them untraced.
	Host toolHost

	// Stream uses LLMClient.Stream instead of Generate; OnDelta sees each text
	// delta as it arrives (nil to ignore).
	Stream  bool
	OnDelta func(string)
}

type chatTurnView struct {
	Text      string                `json:"text,omitempty"`
	ToolCalls []aiprovider.ToolCall `json:"tool_calls,omitempty"`
}

type chatResult struct {
	Text      string                `json:"text"`
	ToolCalls []aiprovider.ToolCall `json:"tool_calls,omitempty"`
	Tools     []string              `json:"tools,omitempty"`
	Turns     []chatTurnView        `json:"turns,omitempty"`
	Usage     aiprovider.TokenUsage `json:"usage"`
	// Deltas is the number of text deltas seen when streaming.
	Deltas int `json:"deltas,omitempty"`
	// TraceID is the trace to open in the tracing backend.
	TraceID string `json:"trace_id,omitempty"`
}

type embedInput struct {
	Config    callConfig
	Inputs    []string
	InputType string
}

type embedResult struct {
	Vectors []embedVectorView     `json:"vectors"`
	Usage   aiprovider.EmbedUsage `json:"usage"`
	TraceID string                `json:"trace_id,omitempty"`
}

type embedVectorView struct {
	Index int       `json:"index"`
	Dim   int       `json:"dim"`
	Head  []float32 `json:"head"`
}

type rerankInput struct {
	Config    callConfig
	Query     string
	Documents []string
}

type rerankResult struct {
	Hits    []aiprovider.RankHit   `json:"hits"`
	Usage   aiprovider.RerankUsage `json:"usage"`
	TraceID string                 `json:"trace_id,omitempty"`
}

func (d *demoHub) runChat(ctx context.Context, provider string, in chatInput) (chatResult, error) {
	ctx = static.WithOverride(ctx, in.Config.override())
	in.Host = d.tools

	return chatWith(ctx, d.hub, chatProfile(provider), in)
}

// chatCaller is the part of the hub a chat needs.
type chatCaller interface {
	Chat(ctx context.Context, profile string, req aiprovider.LLMRequest) (hub.ChatResult, error)
	ChatStream(ctx context.Context, profile string, req aiprovider.LLMRequest) (hub.StreamOpen, error)
	OpenChat(ctx context.Context, profile string, opts hub.ChatOptions) (*hub.ChatSession, error)
}

// chatWith runs the prompt through the hub. With tools it is a conversation, so
// it is a session; without, it is one call.
func chatWith(ctx context.Context, c chatCaller, profile string, in chatInput) (chatResult, error) {
	prompt := in.Prompt
	if prompt == "" {
		if in.Tools {
			prompt = "What is the weather in Kyiv right now?"
		} else {
			prompt = "Say hello in one short sentence."
		}
	}

	instructions := resolveInstructions(in.Instructions, in.Tools)

	if in.Tools {
		return chatInSession(ctx, c, profile, in, prompt, instructions)
	}

	return chatOnce(ctx, c, profile, in, prompt, instructions)
}

// chatOnce is one model call, unary or streamed: one hub call, one ledger record.
func chatOnce(ctx context.Context, c chatCaller, profile string, in chatInput, prompt, instructions string) (chatResult, error) {
	req := aiprovider.LLMRequest{
		Instructions: instructions,
		Messages:     []aiprovider.Message{userText(prompt)},
	}

	var (
		resp    aiprovider.LLMResponse
		usage   aiprovider.TokenUsage
		traceID string
		deltas  int
		err     error
	)

	if in.Stream {
		resp, usage, traceID, err = streamStep(ctx, c, profile, req, func(text string) {
			deltas++

			if in.OnDelta != nil {
				in.OnDelta(text)
			}
		})
	} else {
		var res hub.ChatResult

		res, err = c.Chat(ctx, profile, req)
		resp, usage, traceID = res.Response, res.Usage, res.TraceID
	}

	if err != nil {
		return chatResult{}, withTrace(err, traceID)
	}

	msg := resp.Message

	return chatResult{
		Text:      msg.Text(),
		ToolCalls: msg.ToolCalls,
		Turns:     []chatTurnView{{Text: msg.Text(), ToolCalls: msg.ToolCalls}},
		Usage:     usage,
		Deltas:    deltas,
		TraceID:   traceID,
	}, nil
}

// chatInSession runs a tool chat as one hub session: the hub keeps the history
// and provider state, the client runs the tools and answers the session, and
// closing it writes the one ledger record with the sum of the turns.
func chatInSession(ctx context.Context, c chatCaller, profile string, in chatInput, prompt, instructions string) (chatResult, error) {
	s, err := c.OpenChat(ctx, profile, hub.ChatOptions{Instructions: instructions, Tools: demoToolSchemas()})
	if err != nil {
		return chatResult{}, err
	}

	res, runErr := runToolLoop(ctx, s, in, prompt)

	// Close ends the session and writes its record; the trace is complete only
	// after that, because the usage step is the record. A session the provider
	// already ended is closed, and that is not worth a second error.
	closeErr := s.Close()
	res.TraceID = s.TraceID()

	if runErr != nil {
		return chatResult{}, withTrace(runErr, res.TraceID)
	}

	if closeErr != nil && !errors.Is(closeErr, hub.ErrClosed) {
		return chatResult{}, withTrace(closeErr, res.TraceID)
	}

	res.Tools = demoToolNames()

	return res, nil
}

// runToolLoop sends the prompt and answers tool calls until the model is done.
func runToolLoop(ctx context.Context, s *hub.ChatSession, in chatInput, prompt string) (chatResult, error) {
	var res chatResult

	onText := func(text string) {
		res.Deltas++

		if in.OnDelta != nil {
			in.OnDelta(text)
		}
	}

	if err := s.Send(prompt); err != nil {
		return res, err
	}

	for range maxChatToolTurns {
		text, end, err := readTurn(ctx, s, onText)
		if err != nil {
			return res, err
		}

		res.Text, res.ToolCalls = text, end.ToolCalls
		res.Turns = append(res.Turns, chatTurnView{Text: text, ToolCalls: end.ToolCalls})

		if end.Usage != nil {
			res.Usage = addTokenUsage(res.Usage, *end.Usage)
		}

		if end.Type != hub.EventToolCalls {
			break
		}

		// The tools run under the session's span, so a trace shows them as part of it.
		toolCtx := withConversation(s.TraceContext(ctx), s.ID())

		results := make([]aiprovider.ToolResult, 0, len(end.ToolCalls))
		for _, call := range end.ToolCalls {
			results = append(results, in.Host.run(toolCtx, call, nil))
		}

		if err := s.SendToolResults(results); err != nil {
			return res, err
		}
	}

	return res, nil
}

// streamStep reads one hub stream to its completed event, which carries the same
// response and usage Chat would have returned. It also returns the ID of the
// stream's trace, also when the stream failed.
func streamStep(
	ctx context.Context,
	c chatCaller,
	profile string,
	req aiprovider.LLMRequest,
	onDelta func(string),
) (aiprovider.LLMResponse, aiprovider.TokenUsage, string, error) {
	open, err := c.ChatStream(ctx, profile, req)
	if err != nil {
		return aiprovider.LLMResponse{}, aiprovider.TokenUsage{}, open.TraceID, err
	}

	stream := open.Stream
	defer stream.Close()

	for {
		ev, err := stream.Recv(ctx)
		if errors.Is(err, io.EOF) {
			return aiprovider.LLMResponse{}, aiprovider.TokenUsage{}, stream.TraceID(), errors.New("stream ended before completion")
		}

		if err != nil {
			return aiprovider.LLMResponse{}, aiprovider.TokenUsage{}, stream.TraceID(), err
		}

		switch ev.Type {
		case aiprovider.LLMEventTextDelta:
			onDelta(ev.Text)
		case aiprovider.LLMEventCompleted:
			if ev.Response == nil {
				return aiprovider.LLMResponse{}, aiprovider.TokenUsage{}, stream.TraceID(), errors.New("completed event without response")
			}

			var usage aiprovider.TokenUsage
			if ev.Usage != nil {
				usage = *ev.Usage
			}

			return *ev.Response, usage, stream.TraceID(), nil
		case aiprovider.LLMEventUnspecified, aiprovider.LLMEventToolCall:
			// Tool calls are read from the completed response.
		}
	}
}

func userText(text string) aiprovider.Message {
	return aiprovider.Message{
		Role:  aiprovider.RoleUser,
		Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: text}},
	}
}

func addTokenUsage(a, b aiprovider.TokenUsage) aiprovider.TokenUsage {
	return aiprovider.TokenUsage{
		BaseTokenUsage: aiprovider.BaseTokenUsage{
			PromptTokens:            a.PromptTokens + b.PromptTokens,
			ResponseTokens:          a.ResponseTokens + b.ResponseTokens,
			ThinkingTokens:          a.ThinkingTokens + b.ThinkingTokens,
			CachedReadTokens:        a.CachedReadTokens + b.CachedReadTokens,
			ThoughtsOutsideResponse: a.ThoughtsOutsideResponse || b.ThoughtsOutsideResponse,
		},
		CacheWriteTokens: a.CacheWriteTokens + b.CacheWriteTokens,
	}
}

func (d *demoHub) runEmbed(ctx context.Context, provider string, in embedInput) (embedResult, error) {
	inputType, err := parseEmbedInputType(in.InputType)
	if err != nil {
		return embedResult{}, err
	}

	inputs := in.Inputs
	if len(inputs) == 0 {
		inputs = []string{"refund policy"}
	}

	ctx = static.WithOverride(ctx, in.Config.override())

	res, err := d.hub.Embed(ctx, embedProfile(provider), aiprovider.EmbedRequest{
		Inputs:    inputs,
		InputType: inputType,
	})
	if err != nil {
		return embedResult{}, withTrace(err, res.TraceID)
	}

	out := embedResult{Usage: res.Usage, Vectors: make([]embedVectorView, 0, len(res.Response.Vectors)), TraceID: res.TraceID}
	for _, v := range res.Response.Vectors {
		head := v.Vector
		if len(head) > 8 {
			head = head[:8]
		}

		out.Vectors = append(out.Vectors, embedVectorView{
			Index: v.Index,
			Dim:   len(v.Vector),
			Head:  head,
		})
	}

	return out, nil
}

func (d *demoHub) runRerank(ctx context.Context, in rerankInput) (rerankResult, error) {
	if in.Query == "" {
		return rerankResult{}, errors.New("query is required")
	}

	if len(in.Documents) == 0 {
		return rerankResult{}, errors.New("at least one document is required")
	}

	docs := make([]aiprovider.Document, 0, len(in.Documents))
	for i, text := range in.Documents {
		docs = append(docs, aiprovider.Document{
			ID:   fmt.Sprintf("d%d", i+1),
			Text: text,
		})
	}

	ctx = static.WithOverride(ctx, in.Config.override())

	res, err := d.hub.Rerank(ctx, rerankProfile, aiprovider.RerankRequest{
		Query:     in.Query,
		Documents: docs,
	})
	if err != nil {
		return rerankResult{}, withTrace(err, res.TraceID)
	}

	return rerankResult{Hits: res.Response.Hits, Usage: res.Usage, TraceID: res.TraceID}, nil
}

// openGeminiLive opens a live session through the hub. The returned session is
// tracked by the hub; its spend is recorded when it ends.
func (d *demoHub) openGeminiLive(
	ctx context.Context,
	cfg callConfig,
	instructions, start, modality string,
	inRate, outRate uint32,
	tools bool,
) (*hub.VoiceSession, error) {
	options, err := mergeGeminiModality(cfg.Options, modality)
	if err != nil {
		return nil, err
	}

	cfg.Options = options

	liveCfg := aiprovider.RealtimeConfig{
		Instructions: resolveInstructions(instructions, tools),
		StartMessage: start,
		InputRateHz:  inRate,
		OutputRateHz: outRate,
	}
	if tools {
		liveCfg.Tools = demoToolSchemas()
		if liveCfg.StartMessage == "" {
			liveCfg.StartMessage = liveWeatherStart
		}
	}

	return d.hub.OpenVoice(static.WithOverride(ctx, cfg.override()), liveProfile, liveCfg)
}

type transcribeInput struct {
	Config   callConfig
	Audio    io.Reader
	MIME     string
	Language string
}

type transcribeResult struct {
	Text    string                     `json:"text"`
	Usage   aiprovider.TranscribeUsage `json:"usage"`
	TraceID string                     `json:"trace_id,omitempty"`
}

func (d *demoHub) runTranscribe(ctx context.Context, in transcribeInput) (transcribeResult, error) {
	ctx = static.WithOverride(ctx, in.Config.override())

	res, err := d.hub.Transcribe(ctx, transcribeProfile, aiprovider.TranscribeRequest{
		Audio:    in.Audio,
		MIME:     in.MIME,
		Language: in.Language,
	})
	if err != nil {
		return transcribeResult{}, withTrace(err, res.TraceID)
	}

	return transcribeResult{Text: res.Response.Text, Usage: res.Usage, TraceID: res.TraceID}, nil
}
