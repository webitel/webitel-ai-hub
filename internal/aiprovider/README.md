# `internal/aiprovider`

Vendor port for the on-box Hub runtime (ADR-N5).

Hub does not call a vendor from `service` or `handler`. It asks this tree. An adapter turns one Hub request into that vendor's HTTP or WebSocket call and turns the answer back into a Hub type: text, vectors, ranked hits, audio, or a live `Event`.

CRUD, the usage ledger, quotas, and proto stay outside. This package does not open the cryptobox and does not see `auth_kind`. The runtime has already opened a stored key or minted an access token and passes it as `Credential{Kind, Secret}`.

## How a call works

An adapter registers one constructor per capability it supports. The registry is built once at startup and is read-only afterwards, so `Resolve` takes no lock. A constructor binds `Endpoint` and `Credential` to one call and returns a small client; the shared state (HTTP transport, connection pool) lives in the adapter.

```text
registry.New(adapters...)                     startup: fails on a duplicate or invalid registration
        │
registry.Resolve[C](reg, desc, ep, cred)      per call: bound client of capability C
        │
        ├── LLMClient.Generate / Stream       → LLMResponse + TokenUsage / LLMEvent stream
        ├── EmbedClient.Embed                 → vectors, EmbedUsage
        ├── RerankClient.Rerank               → hits, RerankUsage
        ├── TTSClient.Synthesize              → Speech stream; Usage() after EOF
        ├── TranscribeClient.Transcribe       → transcript of a finished recording, TranscribeUsage
        ├── STTClient.Listen                  → STTSession; usage as EventUsage
        └── RealtimeClient.Open               → RealtimeSession; usage as EventUsage
```

A vendor surface that does not offer a capability returns `*registry.UnsupportedError` (`errors.Is(err, registry.ErrUnsupported)`). Use `registry.Supports[C]` to validate a profile kind without building a client.

`Endpoint` is the target the runtime already resolved: model id (Azure: deployment name), optional base URL, region, `ZeroRetention`, profile params, and the vendor slice of `provider_options`. Profile id, mode, price class, and limits stay in the runtime.

Retry, fallback, tracing, and `RecordUsage` belong to the runtime. Use `Retryable` and `Fallbackable` to decide.

## Register

```go
type adapter struct{ transport http.RoundTripper } // one per process

func (a *adapter) Register(r *registry.Registrar) {
    for _, tier := range []aiprovider.Tier{aiprovider.TierConsumer, aiprovider.TierEnterprise} {
        d := aiprovider.Descriptor{Provider: "openai", Tier: tier}

        // Name the capability type: without it Go infers the concrete
        // return type and Resolve would not find the constructor.
        registry.Register[aiprovider.LLMClient](r, d, a.newLLM(tier))
    }
}

reg, err := registry.New(openai.New(tr), genai.New(tr), cohere.New(tr))
```

## Resolve and call

```go
llm, err := registry.Resolve[aiprovider.LLMClient](reg,
    aiprovider.Descriptor{Provider: "gemini", Tier: aiprovider.TierConsumer},
    aiprovider.Endpoint{EffectiveModel: "gemini-2.0-flash"},
    aiprovider.Credential{Kind: aiprovider.CredentialAPIKey, Secret: key},
)
if err != nil {
    return err // *registry.UnsupportedError or a constructor error
}

resp, usage, err := llm.Generate(ctx, aiprovider.LLMRequest{
    Instructions: "be brief",
    Messages: []aiprovider.Message{{
        Role:  aiprovider.RoleUser,
        Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: "hi"}},
    }},
})
```

## Rules for adapters

- **Own types only.** SDK or wire types never leave the adapter.
- **Credential.** Send it by `Kind`. It prints as `***` in every formatter; never log `Secret`.
- **Zero retention.** With `Endpoint.ZeroRetention` send `store=false` and do not enable stateful vendor features.
- **State.** Return vendor state the next turn needs in `Message.State` (reasoning items, thought signatures). Ignore state whose `Provider` is not yours.
- **Errors.** Return the sentinels of `error.go` and `provider_error.go` (`MapStatus`, `MapCall`, `ContentFiltered`, `ContextLength`, ...). Wrap one in `*ProviderError` to carry the vendor `Status`, `RetryAfter` and `RequestID`; `errors.Is` and the gRPC error interceptor still see the sentinel. Do not retry inside the adapter.
- **Base URL.** Check it with `ParseHTTPSOrigin` before use.
- **Meta.** Fill `Meta` on every unary response: the model that answered and the vendor request id.
- **Streams.** `Recv` returns `io.EOF` on a clean end and a provider error otherwise. Usage of a session arrives as `EventUsage` increments, not as a total after `Close`.
- **Constructor.** Keep it cheap: no new `http.Transport`, no file or credential discovery. It runs on every call.

Usage mapping rules: [`usage.md`](usage.md).
