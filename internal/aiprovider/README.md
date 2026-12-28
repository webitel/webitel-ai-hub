# `internal/aiprovider`

The vendor port of the on-box Hub runtime. Hub code never calls a vendor from `service` or `handler`: it asks this tree. An adapter turns one Hub request into that vendor's HTTP or WebSocket call and turns the answer back into a Hub type: text, vectors, ranked hits, audio, or a live `Event`.

## Quick start

An adapter is a struct with one constructor per capability. The runtime asks the registry for a client bound to one call, then calls it.

```go
// hc is the *http.Client of go-kit httpclient, built with an egress policy.
reg, err := registry.New(gemini.Consumer(hc), cohere.Consumer(hc)) // once, at startup

llm, err := reg.LLM(
    aiprovider.Descriptor{Provider: "gemini", Tier: aiprovider.TierConsumer},
    aiprovider.Endpoint{ModelName: "gemini-2.0-flash"},
    aiprovider.NewCredential(aiprovider.CredentialAPIKey, key),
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

`example_test.go` runs the same flow against the `aiprovidertest.LLM` double, so it stays correct.

The registry is built once and is read-only afterwards, so it takes no lock. A constructor binds `Endpoint` and `Credential` to one call and returns a small client; shared state (HTTP transport, connection pool) lives in the adapter.

```text
registry.New(adapters...)          startup: fails on a duplicate or incomplete descriptor
        │
reg.LLM(desc, ep, cred), ...       per call: bound client of one capability
        │
        ├── Models      → ModelsClient.ListModels           []Model, every page of the vendor list
        ├── LLM         → LLMClient.Generate / Stream       LLMResponse + TokenUsage / LLMEvent stream
        ├── Embed       → EmbedClient.Embed                 vectors, EmbedUsage
        ├── Rerank      → RerankClient.Rerank               hits, RerankUsage
        ├── TTS         → TTSClient.Synthesize              Speech stream; Usage() after EOF
        ├── Transcribe  → TranscribeClient.Transcribe       transcript of a finished recording, TokenUsage
        ├── STT         → STTClient.Listen                  STTSession; usage as EventUsage
        └── Realtime    → RealtimeClient.Open               RealtimeSession; usage as EventUsage
```

`Endpoint` is the target the runtime already resolved: vendor model id (`ModelName`; Azure: deployment name), optional `BaseURL`, `Region`, `Project` (cloud project of an enterprise connection), `ProviderStorageDisabled`, profile `Params` with the overrides of the call, and `ProviderOptions` with a section per vendor. An adapter reads `Params` with `Endpoint.DecodeParams`; a set param wins over the same provider option. Profile id, mode, price class, and limits stay in the runtime.

## What is supported

A vendor surface that does not offer a capability returns `*registry.UnsupportedError` (`errors.Is(err, registry.ErrUnsupported)`). Use `reg.Supports(desc, capabilityType)` to validate a profile type without building a client.

| Provider | Tier | Models | LLM | Embed | Rerank | TTS | Transcribe | STT | Realtime |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `gemini` | consumer | yes | yes | yes | - | yes | - | - | yes |
| `gemini` | enterprise | yes | yes | yes | - | yes | - | - | yes |
| `cohere` | consumer | yes | yes | yes | yes | - | - | - | - |
| `cohere` | enterprise | yes | yes | yes | yes | - | - | - | - |

No adapter offers `TranscribeClient` or `STTClient` yet.

Cohere has no request parameter that turns provider storage off, so its consumer tier refuses a call with `ProviderStorageDisabled`.

## Who does what

| Concern | Adapter | Runtime |
| --- | --- | --- |
| Vendor call and type mapping | yes | |
| Credential | sends it by `Type` | opens a stored key or mints a token |
| Retry and fallback | classifies the error | decides with `Retryable` / `Fallbackable` |
| Embed batching | one vendor call per `Embed` | wraps the client in `Batched` with the model limits from the catalog `capabilities` |
| `provider_storage_disabled` | obeys `Endpoint.ProviderStorageDisabled` | sets it from the profile |
| `provider_options` | accepts only the keys it lists | merges profile and call overrides, passes the vendor slice |
| Usage | reports what the vendor reported | records it (`RecordUsage`), meters the recording for `Transcribe` when the vendor bills time |
| Tracing, quotas, limits, pricing | no | yes |

## Errors

An adapter returns the sentinels of `error.go`. Each one already carries the gRPC code and id that the service error interceptor reads, so `errors.Is` and the interceptor both work on a wrapped error. Wrap a sentinel in `*aiprovider.Error` to carry the vendor `Status`, `RetryAfter` and `RequestID`.

Do not wrap a sentinel in `fmt.Errorf("…: %w", err)`: the interceptor sends `Error()` to the client, and `%w` and `%v` format the whole cause chain into it, with the vendor URL or response body. Pass the cause to the helper (`Failed(cause)` and the like), which keeps it for the log.

| Sentinel | id | gRPC code | Retryable | Fallbackable | When |
| --- | --- | --- | --- | --- | --- |
| `ErrQuotaExceeded` | `ai_hub.provider.quota_exceeded` | `ResourceExhausted` | yes | yes | HTTP 429 |
| `ErrTimeout` | `ai_hub.provider.timeout` | `DeadlineExceeded` | yes | yes | HTTP 408 or 504, or a transport timeout |
| `ErrFailed` | `ai_hub.provider.failed` | `Unavailable` | yes | yes | Other transport errors, 5xx, 409, an unusable success body, a wrong embedding count |
| `ErrAuthFailed` | `ai_hub.provider.auth_failed` | `FailedPrecondition` | no | yes | HTTP 401 or 403: the stored connection is broken, not the caller's session |
| `ErrModelNotFound` | `ai_hub.provider.model_not_found` | `FailedPrecondition` | no | yes | HTTP 404: no such model, deployment or endpoint |
| `ErrContextLength` | `ai_hub.provider.context_length` | `InvalidArgument` | no | yes | The request does not fit this model's context window. Only the provider can tell: it reads the body |
| `ErrInvalidRequest` | `ai_hub.provider.invalid_request` | `InvalidArgument` | no | no | Other HTTP 4xx, or a bad local request, unknown `provider_options` key |
| `ErrContentFiltered` | `ai_hub.provider.content_filtered` | `FailedPrecondition` | no | no | The vendor blocked the content. Only the provider can tell: it reads the body |

`MapTransport` turns a transport failure into a sentinel and `MapStatus` an HTTP status. `context.Canceled` is returned as is, so it is neither retried nor sent to a fallback. `ContentFiltered` and `ContextLength` need the response body, so the adapter reads it before `MapStatus`. The error interceptor maps the gRPC codes to HTTP: `InvalidArgument` and `FailedPrecondition` to 400, `ResourceExhausted` to 429, `Unavailable` to 503, `DeadlineExceeded` to 504.

A retry of the same profile helps only for a `Retryable` error. A fallback profile may also help for a rejected credential, a missing model or a context overflow, but not for a bad request or filtered content: those fail the same way again.

When a split `Embed` fails midway, the error is a `*PartialEmbedError`: it holds the finished vectors (`Embedding.Index` is the position in the request, with gaps) so the caller can repeat only the rest.

## Usage

Each capability returns its own usage type, as the vendor reported it. The mapping rules per vendor and field are in [`usage.md`](usage.md).

| Capability | Usage | Arrives |
| --- | --- | --- |
| `Generate` | `TokenUsage` | with the response |
| `Stream` | `TokenUsage` | in `LLMEventCompleted` |
| `Embed` | `EmbedUsage` | with the response |
| `Rerank` | `RerankUsage` | with the response |
| `Transcribe` | `TokenUsage` | with the response; tokens only |
| `Synthesize` | `TTSUsage` | `Speech.Usage()` after `io.EOF`; partial after an early `Close` |
| `Listen` | `STTUsage` | `EventUsage` |
| `Open` | `RealtimeUsage` | `EventUsage` |

On an error, return the usage the vendor already reported together with the error.

## Streams and realtime

- `LLMStream.Recv` returns `io.EOF` after `LLMEventCompleted`.
- `STTSession`: send audio from one goroutine and call `Recv` from another. `CloseSend` flushes the audio; `Recv` then returns the remaining transcripts and `io.EOF`.
- `RealtimeSession.Recv` returns `io.EOF` on a clean end and a provider error otherwise.
- `EventUsage` carries the increment since the previous `EventUsage` of the session, not a running total.
- A session outlives its connection. Gemini Live closes one after about 10 minutes; the adapter opens the next with the handle of the session, repeats what the vendor has not heard and returns `EventReconnected`. It ends the session only when that fails.
- Gemini drops the oldest turns when the context window is full (`contextWindowCompression`, on by default). A profile sets its limits in `provider_options`; an empty object turns it off, and an audio session then ends after 15 minutes.
- Vendors that omit audio seconds (Gemini Live) share `MediaMeter`: the adapter feeds it the audio it sends and receives and reads durations from `Snapshot`. `PCMDuration` converts 16-bit mono PCM bytes to a `time.Duration`.

## Write an adapter

1. **Describe.** Return one `registry.Adapter` per tier, with a constructor in the field of each capability the surface offers. A nil field means unsupported.

   ```go
   func echo() registry.Adapter {
       return registry.Adapter{
           Descriptor: aiprovider.Descriptor{Provider: "echo", Tier: aiprovider.TierConsumer},
           LLM:        newLLM,
       }
   }
   ```

2. **Constructor.** Validate `Endpoint` and `Credential` (reject `CredentialUnspecified`), return a client. Keep it cheap: it runs on every call, so no new HTTP client or transport (take the shared one from the adapter) and no file or credential discovery.
3. **Call.** Map the vendor answer to Hub types. Own types only: SDK or wire types never leave the adapter. Return `Meta` (the model that answered, the vendor request id) on every unary response.
4. **Errors.** Use `MapTransport` / `MapStatus` and the sentinels above. Do not retry inside the adapter.
5. **Usage.** Return what the vendor reported, including on error. Follow [`usage.md`](usage.md).
6. **Options.** Accept only the `provider_options` keys the adapter lists, and reject any other key with `ErrInvalidRequest` (`json.Decoder.DisallowUnknownFields` does it).
7. **Test.** Unit tests next to the code, as in `adapter/gemini` and `adapter/cohere`. `adapter/gemini/factory_contract_test.go` shows a contract test that pins an assumption about the vendor SDK.

Rules that apply to every adapter:

- **Credential.** Send it by `Type`. Read the value with `Secret()`. A `Credential` prints as `***` in every formatter (`String`, `GoString`, `slog`, JSON), and a client that holds one prints only an address; never log `Secret()`.
- **Base URL.** `Endpoint.BaseURL` is set by a domain admin, so it may point inside the network. Call the vendor with the `*http.Client` of go-kit `infra/transport/httpclient` with an egress policy: the whole client, not only its `Transport`, or the redirect checks are lost. A WebSocket goes over the same client (`HTTPClient` of `github.com/coder/websocket`), Gemini Live too: its SDK would dial with a global dialer past the policy, so the adapter has its own connection. Private targets (a local `openai_compatible`) are allowed by `Allow` in the service config.
- **Parts.** Reject `PartUnspecified`.
- **Provider storage.** With `Endpoint.ProviderStorageDisabled` send `store=false` and do not enable stateful vendor features (background mode, stored conversations, explicit caching). `gemini` consumer sends it on Generate, Stream and Synthesize; Agent Platform has no such parameter, the project settings decide.
- **State.** Return the vendor state the next turn needs in `Message.State` (reasoning items, thought signatures). Ignore state whose `Provider` is not yours.
- **Embed.** `Embed` makes one vendor call and is safe for concurrent use. The adapter holds no batch limits; the runtime wraps it in `Batched`, which splits the request, runs the calls with bounded parallelism, sums the usage, and returns finished vectors in a `*PartialEmbedError` when a call fails.

For tests of runtime code use `aiprovidertest.LLM`: an in-memory, text-only LLM.

## Package map

One file per topic. Request, response, and event types sit next to the capability they belong to; the client interfaces are all in `client.go`. A new capability gets its own file; a type shared by several capabilities goes to `types.go`.

| Area | Files |
| --- | --- |
| Client interfaces, streams, sessions | `client.go` |
| Shared core | `types.go` (`Tier`, `Descriptor`, `Endpoint`, `Meta`, `MetaProvider`), `credential.go`, `models.go` (`Model`, `CapabilityType`) |
| Tools | `tool.go` (`Tool`, `ToolCall`, `ToolResult`, `ToolScheduling`) |
| LLM | `llm.go` (`Message`, `Part`, `ProviderState`, `LLMRequest`, `LLMResponse`, `LLMEvent`, `FinishReason`) |
| Embeddings | `embed.go`, `batch.go` (`Batched`, `BatchLimits`) |
| Rerank | `rerank.go` |
| Speech and live | `transcribe.go`, `realtime.go` (`TTSRequest`, `STTConfig`, `RealtimeConfig`, `Event`, `EventType`), `media_meter.go` |
| Usage | `usage.go`, `usage_marker.go` (`Usage` is a sealed interface: only types of this package implement it), [`usage.md`](usage.md) |
| Errors | `error.go`, `error_class.go`, `status.go` (`MapTransport`, `MapStatus`, `CheckEmbedCount`) |

Subpackages: `registry` (lookup of adapters), `adapter/gemini` and `adapter/cohere` (vendor adapters), `credential/gcp` (access tokens for Google Cloud), `aiprovidertest` (test doubles).

## Design decisions

Confluence, space BD:

- [ADR-013](https://webitel.atlassian.net/wiki/spaces/BD/pages/2277605427): region and behaviour with provider storage disabled.
- [ADR-021](https://webitel.atlassian.net/wiki/spaces/BD/pages/2288386150): provider built-in tools (open; adapters pass only function declarations today).
- [Core design 5, Runtime](https://webitel.atlassian.net/wiki/spaces/BD/pages/2278457348) and [7, Ledger](https://webitel.atlassian.net/wiki/spaces/BD/pages/2276589585): fallback, errors, usage.
