package aiprovider

import (
	"context"
	"io"
)

// The client interfaces below are the capabilities an adapter can offer. An
// adapter registers one constructor per capability it supports (package
// registry); the constructor binds Endpoint and Credential to one call.

// ModelsClient lists the models the vendor offers to the credential. It reads
// every page of the vendor list. Endpoint.ModelName is not used.
type ModelsClient interface {
	ListModels(ctx context.Context) ([]Model, error)
}

// LLMClient generates text.
type LLMClient interface {
	Generate(ctx context.Context, req LLMRequest) (LLMResponse, TokenUsage, error)
	Stream(ctx context.Context, req LLMRequest) (LLMStream, error)
}

// LLMStream is a streamed answer. Recv returns io.EOF after LLMEventCompleted.
type LLMStream interface {
	Recv(ctx context.Context) (LLMEvent, error)
	Close() error
}

// EmbedClient embeds inputs. The usage is valid with an error too. A split
// request that fails midway returns a *PartialEmbedError.
type EmbedClient interface {
	Embed(ctx context.Context, req EmbedRequest) (EmbedResponse, EmbedUsage, error)
}

// RerankClient ranks documents.
type RerankClient interface {
	Rerank(ctx context.Context, req RerankRequest) (RerankResponse, RerankUsage, error)
}

// TTSClient synthesizes speech. The audio is a stream the caller reads as it
// arrives.
type TTSClient interface {
	Synthesize(ctx context.Context, req TTSRequest) (Speech, error)
}

// Speech is the audio from TTS. Usage is complete after Read returns io.EOF.
// After an early Close it may be partial.
type Speech interface {
	io.ReadCloser
	// Format is what the audio is encoded as, valid after the first Read.
	Format() AudioFormat
	Usage() TTSUsage
}

// TranscribeClient transcribes a finished recording in one call. Live audio goes
// through STTClient or RealtimeClient.
type TranscribeClient interface {
	Transcribe(ctx context.Context, req TranscribeRequest) (TranscribeResponse, TokenUsage, error)
}

// STTClient recognizes speech.
type STTClient interface {
	Listen(ctx context.Context, cfg STTConfig) (STTSession, error)
}

// STTSession receives audio and emits transcripts. Send audio from one
// goroutine and call Recv from another. CloseSend flushes the audio; Recv then
// returns the remaining transcripts and io.EOF. Usage arrives as EventUsage.
type STTSession interface {
	SendAudio(ctx context.Context, frame []byte) error
	CloseSend(ctx context.Context) error
	Recv(ctx context.Context) (Event, error)
	Close() error
}

// RealtimeClient opens a live duplex session.
type RealtimeClient interface {
	Open(ctx context.Context, cfg RealtimeConfig) (RealtimeSession, error)
}

// RealtimeSession is the live duplex channel after Open. Recv returns io.EOF on
// a clean end and a provider error otherwise. Usage arrives as EventUsage.
type RealtimeSession interface {
	SendAudio(ctx context.Context, frame []byte) error
	SendText(ctx context.Context, text string) error
	SendToolResults(ctx context.Context, results []ToolResult) error
	Recv(ctx context.Context) (Event, error)
	Close() error
}
