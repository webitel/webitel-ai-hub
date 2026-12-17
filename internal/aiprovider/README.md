# `internal/aiprovider`

The vendor port of the on-box Hub runtime. Hub code never calls a vendor from `service` or `handler`: it asks this tree. An adapter turns one Hub request into that vendor's HTTP or WebSocket call and turns the answer back into a Hub type: text, vectors, ranked hits, audio, or a live `Event`.

## Quick start

An adapter registers one constructor per capability. The runtime resolves a client bound to one call, then calls it.

```go
reg, err := registry.New(gemini.New(), cohere.New()) // once, at startup

llm, err := registry.Resolve[aiprovider.LLMClient](reg,
    aiprovider.Descriptor{Provider: "gemini", Tier: aiprovider.TierConsumer},
    aiprovider.Endpoint{EffectiveModel: "gemini-2.0-flash"},
    aiprovider.Credential{Type: aiprovider.CredentialAPIKey, Secret: key},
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

`example_test.go` runs the same flow against the `fake` adapter, so it stays correct.

The registry is built once and is read-only afterwards, so `Resolve` takes no lock. A constructor binds `Endpoint` and `Credential` to one call and returns a small client; shared state (HTTP transport, connection pool) lives in the adapter.

```text
registry.New(adapters...)                     startup: fails on a duplicate or invalid registration
        │
registry.Resolve[C](reg, desc, ep, cred)      per call: bound client of capability C
        │
        ├── ModelsClient.ListModels           → []ModelInfo, every page of the vendor list
        ├── LLMClient.Generate / Stream       → LLMResponse + TokenUsage / LLMEvent stream
        ├── EmbedClient.Embed                 → vectors, EmbedUsage
        ├── RerankClient.Rerank               → hits, RerankUsage
        ├── TTSClient.Synthesize              → Speech stream; Usage() after EOF
        ├── TranscribeClient.Transcribe       → transcript of a finished recording, TranscribeUsage
        ├── STTClient.Listen                  → STTSession; usage as EventUsage
        └── RealtimeClient.Open               → RealtimeSession; usage as EventUsage
```

`Endpoint` is the target the runtime already resolved: model id (`EffectiveModel`; Azure: deployment name), optional `BaseURL`, `Region`, `Project` (cloud project of an enterprise connection), `ZeroRetention`, profile `Params`, and the vendor slice of `ProviderOptions`. Profile id, mode, price class, and limits stay in the runtime.

## What is supported

A vendor surface that does not offer a capability returns `*registry.UnsupportedError` (`errors.Is(err, registry.ErrUnsupported)`). Use `registry.Supports[C]` to validate a profile type without building a client.

| Provider | Tier | Models | LLM | Embed | Rerank | TTS | Transcribe | STT | Realtime |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `gemini` | consumer | yes | yes | yes | - | yes | - | - | yes |
| `gemini` | enterprise | yes | yes | yes | - | yes | - | - | yes |
| `cohere` | consumer | yes | yes | yes | yes | - | yes | - | - |
| `cohere` | enterprise | yes | yes | yes | yes | - | yes | - | - |
| `fake` | consumer | - | yes | - | - | - | - | - | - |

No adapter registers `STTClient` yet.

## Who does what

| Concern | Adapter | Runtime |
| --- | --- | --- |
| Vendor call and type mapping | yes | |
| Credential | sends it by `Type` | opens a stored key or mints a token |
| Retry and fallback | classifies the error | decides with `Retryable` / `Fallbackable` |
| Embed batching | one vendor call per `Embed` | wraps the client in `Batched` with the model limits from the catalog `capabilities` |
| `zero_retention` | obeys `Endpoint.ZeroRetention` | sets it from the connection |
| `provider_options` | accepts only the keys it lists | merges profile and call overrides, passes the vendor slice |
| Usage | reports what the vendor reported | records it (`RecordUsage`), meters the recording for `Transcribe` when the vendor bills time |
| Tracing, quotas, limits, pricing | no | yes |

## Errors

An adapter returns the sentinels of `error.go`. Each one already carries the gRPC code and id that the service error interceptor reads, so `errors.Is` and the interceptor both work on a wrapped error. Wrap a sentinel in `*ProviderError` to carry the vendor `Status`, `RetryAfter` and `RequestID`.

| Sentinel | id | gRPC code | Retryable | Fallbackable | When |
| --- | --- | --- | --- | --- | --- |
| `ErrQuotaExceeded` | `ai_hub.provider.quota_exceeded` | `ResourceExhausted` | yes | yes | HTTP 429 |
| `ErrTimeout` | `ai_hub.provider.timeout` | `DeadlineExceeded` | yes | yes | HTTP 408 or 504, or a transport timeout |
| `ErrFailed` | `ai_hub.provider.failed` | `Unavailable` | yes | yes | Other transport errors, 5xx, an unusable success body, a wrong embedding count |
| `ErrAuthFailed` | `ai_hub.provider.auth_failed` | `FailedPrecondition` | no | yes | HTTP 401 or 403: the stored connection is broken, not the caller's session |
| `ErrContextLength` | `ai_hub.provider.context_length` | `InvalidArgument` | no | yes | The request does not fit this model's context window. Only the provider can tell: it reads the body |
| `ErrInvalidRequest` | `ai_hub.provider.invalid_request` | `InvalidArgument` | no | no | HTTP 400 or 422, or a bad local request, unknown `provider_options` key |
| `ErrContentFiltered` | `ai_hub.provider.content_filtered` | `FailedPrecondition` | no | no | The vendor blocked the content. Only the provider can tell: it reads the body |

`MapStatus` and `MapCall` turn an HTTP status or a transport failure into a sentinel; `ContentFiltered` and `ContextLength` need the response body, so the provider detects them and passes them to `MapCall` as `inspect`. The error interceptor maps the gRPC codes to HTTP: `InvalidArgument` and `FailedPrecondition` to 400, `ResourceExhausted` to 429, `Unavailable` to 503, `DeadlineExceeded` to 504.

A retry of the same profile helps only for a `Retryable` error. A fallback profile may also help for a rejected credential or a context overflow, but not for a bad request or filtered content: those fail the same way again.

When a split `Embed` fails midway, the error is a `*PartialEmbedError`: it holds the finished vectors (`Embedding.Index` is the position in the request, with gaps) so the caller can repeat only the rest.

## Usage

Each capability returns its own usage type, as the vendor reported it. The mapping rules per vendor and field are in [`usage.md`](usage.md).

| Capability | Usage | Arrives |
| --- | --- | --- |
| `Generate` | `TokenUsage` | with the response |
| `Stream` | `TokenUsage` | in `LLMEventCompleted` |
| `Embed` | `EmbedUsage` | with the response |
| `Rerank` | `RerankUsage` | with the response |
| `Transcribe` | `TranscribeUsage` | with the response; tokens only |
| `Synthesize` | `TTSUsage` | `Speech.Usage()` after `io.EOF`; partial after an early `Close` |
| `Listen` | `STTUsage` | `EventUsage` |
| `Open` | `RealtimeUsage` | `EventUsage` |

On an error, return the usage the vendor already reported together with the error.

## Streams and realtime

- `LLMStream.Recv` returns `io.EOF` after `LLMEventCompleted`.
- `STTSession`: send audio from one goroutine and call `Recv` from another. `CloseSend` flushes the audio; `Recv` then returns the remaining transcripts and `io.EOF`.
- `RealtimeSession.Recv` returns `io.EOF` on a clean end and a provider error otherwise.
- `EventUsage` carries the increment since the previous `EventUsage` of the session, not a running total.
- Vendors that omit audio seconds (Gemini Live) share `MediaMeter`: the adapter feeds it the audio it sends and receives and reads durations from `Snapshot`. `PCMDurationMs` converts 16-bit mono PCM bytes to milliseconds.

## Write an adapter

1. **Register.** Implement `registry.Adapter`: one `registry.Register[C]` per capability and tier, with `C` named explicitly. Without it Go infers the concrete return type and `Resolve` would not find the constructor.

   ```go
   func (echo) Register(r *registry.Registrar) {
       d := aiprovider.Descriptor{Provider: "echo", Tier: aiprovider.TierConsumer}
       registry.Register[aiprovider.LLMClient](r, d, newLLM)
   }
   ```

2. **Constructor.** Validate `Endpoint` and `Credential`, return a client. Keep it cheap: it runs on every call, so no new `http.Transport` (take the shared one from the adapter) and no file or credential discovery. Check `Endpoint.BaseURL` with `ParseHTTPSOrigin` before use. Reject an unknown tier with `ErrInvalidRequest`.
3. **Call.** Map the vendor answer to Hub types. Own types only: SDK or wire types never leave the adapter. Return `Meta` (the model that answered, the vendor request id) on every unary response.
4. **Errors.** Use `MapStatus` / `MapCall` and the sentinels above. Do not retry inside the adapter.
5. **Usage.** Return what the vendor reported, including on error. Follow [`usage.md`](usage.md).
6. **Options.** Accept only the `provider_options` keys the adapter lists, and reject any other key with `ErrInvalidRequest` (`json.Decoder.DisallowUnknownFields` does it).
7. **Test.** Unit tests next to the code, as in `adapter/gemini` and `adapter/cohere`. `adapter/gemini/factory_contract_test.go` shows a contract test that pins an assumption about the vendor SDK.

Rules that apply to every adapter:

- **Credential.** Send it by `Type`. It prints as `***` in every formatter (`String`, `GoString`, `slog`, JSON); never log `Secret`.
- **Zero retention.** With `Endpoint.ZeroRetention` send `store=false` and do not enable stateful vendor features (background mode, stored conversations, explicit caching).
- **State.** Return the vendor state the next turn needs in `Message.State` (reasoning items, thought signatures). Ignore state whose `Provider` is not yours.
- **Embed.** `Embed` makes one vendor call and is safe for concurrent use. The adapter holds no batch limits; the runtime wraps it in `Batched`, which splits the request, runs the calls with bounded parallelism, sums the usage, and returns finished vectors in a `*PartialEmbedError` when a call fails.

For tests of runtime code use `fake.LLM`: an in-memory, text-only LLM adapter.

## Package map

One file per topic. Request, response, and event types sit next to the capability they belong to; the client interfaces are all in `client.go`. A new capability gets its own file; a type shared by several capabilities goes to `types.go`.

| Area | Files |
| --- | --- |
| Client interfaces, streams, sessions | `client.go` |
| Shared core | `types.go` (`Tier`, `Descriptor`, `Endpoint`, `Meta`, `MetaProvider`), `credential.go`, `origin.go` (`ParseHTTPSOrigin`), `models.go` (`ModelInfo`, `CapabilityType`) |
| LLM | `llm.go` (`Message`, `Part`, `Tool`, `ToolCall`, `ToolResult`, `ProviderState`, `LLMRequest`, `LLMResponse`, `LLMEvent`, `FinishReason`) |
| Embeddings | `embed.go`, `batch.go` (`Batched`, `BatchLimits`) |
| Rerank | `rerank.go` |
| Speech and live | `transcribe.go`, `realtime.go` (`TTSRequest`, `STTConfig`, `RealtimeConfig`, `Event`, `EventType`), `media_meter.go` |
| Usage | `usage.go`, `usage_marker.go` (`Usage` is a sealed interface: only types of this package implement it), [`usage.md`](usage.md) |
| Errors | `error.go`, `error_class.go`, `status.go` (`MapStatus`, `MapCall`, `CheckEmbedCount`) |

Subpackages: `registry` (registration and `Resolve`), `adapter/gemini` and `adapter/cohere` (vendor adapters), `credential/gcp` (access tokens for Google Cloud), `fake` (test double).

## Design decisions

Confluence, space BD:

- [ADR-013](https://webitel.atlassian.net/wiki/spaces/BD/pages/2277605427): region and behaviour with `zero_retention = true`.
- [ADR-021](https://webitel.atlassian.net/wiki/spaces/BD/pages/2288386150): provider built-in tools (open; adapters pass only function declarations today).
- [Core design 5, Runtime](https://webitel.atlassian.net/wiki/spaces/BD/pages/2278457348) and [7, Ledger](https://webitel.atlassian.net/wiki/spaces/BD/pages/2276589585): fallback, errors, usage.
