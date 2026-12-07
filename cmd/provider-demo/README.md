# provider-demo

Local smoke for `internal/aiprovider` (Gemini + Cohere). Not packaged with `webitel-ai-hub`.

Keys stay in the process env — the browser never sees them.

## Host demo tools

Chat (Gemini + Cohere) and Gemini Live enable host-executed tools by default:

| Tool | What it does |
| --- | --- |
| `get_weather` | Open-Meteo geocode + current forecast for a city |
| `end_call` | Live only: hang up after goodbye (`SILENT` scheduling + close on turn complete) |

Schemas and handlers live in this demo process (not on a Hub profile). Unary chat runs a closed tool loop (up to 4 turns). Live attaches a tool host that executes calls and feeds `SendToolResults`.

Live notes:

- setup declares tools with `behavior=BLOCKING`
- while a tool runs, mic PCM is not forwarded
- adapter does not invent model-specific `generationConfig`; pass extras via `--options` / `provider_options` (e.g. 2.5 native-audio may want `{"gemini":{"thinkingConfig":{"thinkingBudget":0,"includeThoughts":false}}}` — `gemini-3.8-live` rejects that field)

Disable with CLI `--no-tools`, HTTP `"tools": false`, or Live WS `?tools=false`.

Empty instructions default to the weather-assistant system prompt when tools are on.

## UI (all cases + mic)

```bash
export GEMINI_API_KEY=...
export COHERE_API_KEY=...

go run ./cmd/provider-demo ui --listen 127.0.0.1:8099
# open http://127.0.0.1:8099
```

Cases in the page:

| Case | What it hits |
| --- | --- |
| Gemini chat | `LLMClient.Generate` + demo tools |
| Gemini embed | `EmbedClient.Embed` |
| Gemini live | `RealtimeClient.Open` + mic/speaker + demo tools |
| Cohere chat | `LLMClient.Generate` + demo tools |
| Cohere embed | `EmbedClient.Embed` |
| Cohere rerank | `RerankClient.Rerank` |

Try chat prompt `What is the weather in Kyiv right now?`. Live: **Call** → ask about weather → say goodbye (`end_call` hangs up).

Listen address must be localhost.

## CLI

```bash
go run ./cmd/provider-demo gemini chat "What is the weather in Kyiv right now?"
go run ./cmd/provider-demo gemini chat --no-tools "ping"
go run ./cmd/provider-demo gemini embed "refund policy"
go run ./cmd/provider-demo gemini live --modality TEXT

go run ./cmd/provider-demo cohere chat "What is the weather in Kyiv right now?"
go run ./cmd/provider-demo cohere embed "refund policy"
go run ./cmd/provider-demo cohere rerank \
  --query "return window" \
  --doc "30-day returns" \
  --doc "shipping takes 5 days"
```

## API (UI backend)

- `GET /api/status` — which keys are present
- `GET /api/cases` — case catalog
- `POST /api/gemini/chat|embed` — chat accepts `tools` (default true)
- `GET /api/gemini/live` — WebSocket (binary PCM ↔ events; tools on by default)
- `POST /api/cohere/chat|embed|rerank`

## Shape of the service

Every call of the demo goes through `internal/hub`, the shape of the future
runtime. The CLI and the HTTP/WS handlers are thin clients of it; they no longer
bind providers themselves.

```text
CLI / HTTP / WS  (transport: parse input, call the hub, print)
      │
internal/hub     profile → target → registry.Resolve → provider call → one ledger record
      │           Chat · ChatStream · Embed · Rerank · Transcribe · OpenChat · OpenVoice
internal/aiprovider  port + adapters (gemini, cohere)
```

- **Registry.** `newDemoRegistry` (`compose.go`) builds it from the provider table
  (`providers.go`, see below). All adapters share one `http.RoundTripper`, so they share one connection pool.
- **Profiles and ledger** are the two seams the hub owns:
  `hub.Profiles.Get(ctx, name)` and `hub.Ledger.Record(r)`. `internal/static` holds
  the in-memory stand-ins. A service replaces them with store-backed ones; the hub
  does not change. A request tweaks a profile through `static.WithOverride` (key,
  model, tier), the way a tenant's connection would.
- **One call, one record.** Each call writes exactly one `UsageRecord`, also when
  it fails. A chat with tools is a conversation, so the demo runs it as a session
  (`OpenChat`): the hub keeps the history, the client is bound once, and closing
  writes one record. A session (`OpenChat`, `OpenVoice`) writes one record when it
  ends, with the sum of its turns or usage events; the record ID is the session ID.
- **Sessions** are listed by `hub.Sessions()`, capped (`WithMaxSessions`) and
  closed when idle (`WithIdleTimeout`) or when the connection drops. Tools run on
  the client: the session emits a tool call and waits for the result.
- **Tracing (OpenTelemetry).** The same steps are spans: a root `hub.<kind>` per
  call or session, `hub.profile|resolve|call|usage` under it, `hub.turn` per
  session turn, `execute_tool <name>` for a tool run (under the session) and the HTTP
  client spans of the tool and of the provider under those. Attributes follow the
  OpenTelemetry GenAI conventions (`gen_ai.provider.name`, `gen_ai.request.model`,
  `gen_ai.operation.name`, `gen_ai.conversation.id` = the session ID,
  `gen_ai.usage.*`, `gen_ai.tool.*`); what has no standard name is `ai.*`
  (`ai.usage_record.id`, `ai.outcome`, `ai.turn`, `ai.turn.outcome`). `ui` exports them over
  OTLP gRPC to the Aspire dashboard of `compose.yaml` (`http://localhost:18888`);
  `OTEL_EXPORTER_OTLP_ENDPOINT` picks another collector and `OTEL_SDK_DISABLED=true`
  turns tracing off. The demo starts with the dashboard down. Only an allow-list
  of attributes leaves the process (`span_scrub.go`): no credentials, prompts,
  tool arguments, URLs with queries, headers or error text. The one-shot CLI
  commands do not trace. A call result carries `trace_id` (a failed call: the
  `X-Trace-Id` header) and the UI links it to the dashboard; `--trace-url` /
  `PROVIDER_DEMO_TRACE_URL` points the link at another backend.

### Adding a provider

A provider is one entry in `demoProviderTable()` (`providers.go`). Nothing else
names it for the common case; the rest is derived from the entry:

| Field | What it drives |
|-------|----------------|
| `name` | the profile names (`<name>.chat`, `<name>.embed`), the routes `/api/<name>/…`, the `<name>_key` status field and the tab in the UI |
| `adapter` | the adapter, built over the demo's shared transport (traced like the others) |
| `keyEnv` | the variables the key is read from; the `--<name>-key` flag is generated |
| `chatModel` | the default model of chat and of sessions; empty means no chat case, no `/chat` and no `/session` route |
| `embedModel` | the same for embed |
| `extra` | cases that need their own handler: rerank, transcribe, live |

So a provider with chat and embed is one entry:

```go
{
    name:       "acme",
    adapter:    func(rt http.RoundTripper) registry.Adapter { return acme.New(acme.WithTransport(rt)) },
    keyEnv:     []string{"ACME_API_KEY"},
    chatModel:  "acme-large",
    embedModel: "acme-embed",
},
```

It then has its API key flag and variable, a status dot, the chat and embed
cases, `POST /api/acme/{chat,embed,session}`, and its place in the Registry panel.
Spans need nothing: the allow-list does not depend on a provider's name.

What stays by hand, on purpose, because the shapes differ per provider:

- **Rerank, transcribe, live.** Put the case in `extra` (written out in full) and
  add the handler and route yourself, like `handleCohereRerank`,
  `handleCohereTranscribe` and `handleGeminiLiveWS`. Their forms in the UI and
  provider-specific parameters (a language, a modality) are not generalised until
  a second provider needs the same.
- **Provider-only settings** that travel in the profile's opaque options (see
  `mergeGeminiModality` in `bind.go`).
- **A CLI command** in `app.go`, only if you want one-shot runs from the shell.

Check with `go test ./cmd/provider-demo/...`: the tests assert that every table
entry is in the registry, has a key flag, and that every case has a profile that
binds its capability. A provider without a working key shows `503 api key missing`
on its routes and a red dot in the UI.

### What the UI shows

The three panels at the bottom read the hub: **Registry** (providers, tiers,
capabilities), **Sessions** (open sessions with their state) and **Ledger** (one
line per call, newest first). Their data is `GET /api/hub/registry`,
`/api/hub/sessions` and `/api/hub/ledger`.

The **Session** block of the chat panel drives a `hub.ChatSession` over plain
request/reply HTTP:

| Request | What it does |
| --- | --- |
| `POST /api/{gemini,cohere}/session` | `OpenChat`; the session outlives the request (`context.WithoutCancel`) |
| `POST /api/session/{id}/send` | `Send` + read the turn; ends with `done` or `tool_calls` |
| `POST /api/session/{id}/tool-results` | `SendToolResults` + read the next turn |
| `POST /api/session/{id}/close` | `Close`; writes the session's one ledger record |
| `POST /api/demo/tools` | the client side of a tool call: runs the demo tools |

A session is found by its id (`Hub.ChatSession`), so any request can reach it.
Failures map to statuses: 404 unknown/closed, 409 wrong state (for example tool
results to an idle session), 429 session cap (the demo hub allows 8, so
**Open 5 sessions** twice shows the refusal and no ledger record).
