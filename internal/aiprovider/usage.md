# Provider usage mapping

Canonical map from vendor wire fields to port types in [`usage.go`](usage.go).
Adapters normalize; zero means omitted or reported zero.
Tool call name/args are `Events`, not usage counters.

**Maintenance:** when a vendor changes usage fields, or we add/rename a port field, update the tables below in the same change. A new vendor usage field must appear either in a “map” table or in [Consciously dropped](#consciously-dropped). Silent ignore is not allowed.

Supported providers (design): `openai` (+ Azure enterprise), `openai_compatible`, `gemini` (+ Vertex enterprise), `anthropic`, `cohere`, `elevenlabs`.

---

## Types

| Kind | Port type | Port method |
| :--- | :--- | :--- |
| llm | [`TokenUsage`](usage.go) (embeds `BaseTokenUsage`) | `Generate` |
| embedding | [`EmbedUsage`](usage.go) | `Embed` |
| reranker | [`RerankUsage`](usage.go) | `Rerank` |
| tts | [`TTSUsage`](usage.go) | `Speech.Usage` after EOF |
| stt | [`STTUsage`](usage.go) | `STTSession.Usage` after Close |
| realtime | [`RealtimeUsage`](usage.go) (embeds `BaseTokenUsage`) | `RealtimeSession.Usage` after Close |

`TokenUsage.UnitsIn` / `UnitsOut`: full mapped input; output adds `ThinkingTokens` when `ThoughtsOutsideResponse` is true (Gemini).

---

## LLM — `TokenUsage`

| Our field | openai / compatible / Azure | anthropic | gemini / Vertex | cohere |
| :--- | :--- | :--- | :--- | :--- |
| `PromptTokens` | `usage.prompt_tokens` / `input_tokens` ([Chat](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create)) | **sum** `input_tokens` + `cache_read_input_tokens` + `cache_creation_input_tokens` ([caching](https://platform.claude.com/docs/en/build-with-claude/prompt-caching)) | `promptTokenCount` ([UsageMetadata](https://ai.google.dev/api/generate-content#UsageMetadata)) | prefer `usage.tokens.input_tokens`, else `usage.billed_units.input_tokens`; fall back to legacy `meta.*` ([Chat](https://docs.cohere.com/reference/chat)) |
| `ResponseTokens` | `completion_tokens` / `output_tokens` | `output_tokens` | `candidatesTokenCount` | prefer `usage.tokens.output_tokens`, else `usage.billed_units.output_tokens`; fall back to `meta.*` |
| `ThinkingTokens` | `completion_tokens_details.reasoning_tokens` | `output_tokens_details.thinking_tokens` | `thoughtsTokenCount` | — |
| `CachedReadTokens` | `prompt_tokens_details.cached_tokens` | `cache_read_input_tokens` | `cachedContentTokenCount` | `usage.cached_tokens` (else `meta.cached_tokens`) |
| `CacheWriteTokens` | `prompt_tokens_details.cache_write_tokens` | `cache_creation_input_tokens` | — | — |
| `ThoughtsOutsideResponse` | `false` | `false` | `true` | `false` |

OpenAI/Anthropic: thinking is inside `ResponseTokens`. Gemini: thoughts are outside candidates → `ThoughtsOutsideResponse=true`, `UnitsOut = ResponseTokens + ThinkingTokens`.

Azure OpenAI and `openai_compatible` use the same Chat Completions usage shape as openai when they expose it.

---

## Realtime — `RealtimeUsage`

| Our field | openai Realtime | gemini Live |
| :--- | :--- | :--- |
| `PromptTokens` | `response.done.usage.input_tokens` ([server events](https://developers.openai.com/api/reference/resources/realtime/server-events)) | `usageMetadata.promptTokenCount` ([Live](https://ai.google.dev/api/live)) |
| `ResponseTokens` | `output_tokens` | `responseTokenCount` or `candidatesTokenCount` |
| `ThinkingTokens` | — | `thoughtsTokenCount` |
| `CachedReadTokens` | `input_token_details.cached_tokens` | `cachedContentTokenCount` |
| `ThoughtsOutsideResponse` | `false` | `true` |
| `AudioInTokens` | `input_token_details.audio_tokens` | `promptTokensDetails` modality `AUDIO` |
| `AudioOutTokens` | `output_token_details.audio_tokens` | `responseTokensDetails` / `candidatesTokensDetails` modality `AUDIO` |
| `ToolUsePromptTokens` | — | `toolUsePromptTokenCount` |
| `AudioInMs` / `AudioOutMs` / `SessionMs` | adapter via [`MediaMeter`](media_meter.go) (PCM / clock; vendor omits seconds) | same `MediaMeter` |

Accumulate across `response.done` (OpenAI) or last/cumulative `usageMetadata` (Gemini). `elevenlabs` / `cohere` have no realtime kind in design.

---

## Embed — `EmbedUsage`

| Our field | openai / compatible | gemini / Vertex | cohere | elevenlabs |
| :--- | :--- | :--- | :--- | :--- |
| `Tokens` | embeddings `usage.prompt_tokens` / `total_tokens` when present | — (batch often omits) | prefer `meta.tokens.input_tokens`, else billed input ([Embed](https://docs.cohere.com/reference/embed)) | — |
| `Chunks` | `len(inputs)` (or vector count) | vector count | vector count | — |

---

## Rerank — `RerankUsage`

| Our field | cohere | others |
| :--- | :--- | :--- |
| `Pairs` | `len(documents)` (billable query×doc; search_units when that is the unit) ([Rerank](https://docs.cohere.com/reference/rerank)) | — (no other v1 rerank vendor) |

---

## TTS — `TTSUsage`

| Our field | openai | elevenlabs | gemini |
| :--- | :--- | :--- | :--- |
| `Characters` | — (often char-priced outside body) | `character-cost` header / alignment when present ([TTS](https://elevenlabs.io/docs/api-reference/text-to-speech)) | — |
| `AudioOutMs` | adapter from audio bytes / duration | adapter or alignment | adapter |

---

## STT — `STTUsage`

| Our field | openai | elevenlabs | cohere | gemini |
| :--- | :--- | :--- | :--- | :--- |
| `AudioInMs` | from duration when reported | `audio_duration_secs` × 1000 ([STT](https://elevenlabs.io/docs/api-reference/speech-to-text/convert)) | transcription duration when present | adapter / duration when present |

---

## Consciously dropped

Vendor sends it; we do **not** put it on the usage port. Must stay documented.

| Vendor | Wire field | Kind | Why we drop it |
| :--- | :--- | :--- | :--- |
| any | tool call `name` / `args` / `id` | llm / realtime | Content; delivered via response / `Events`, not counters |
| openai Chat/Responses | `total_tokens` ([Chat](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create)) | llm | Derived; use `UnitsIn`+`UnitsOut` — vendor total can skew (tools/thoughts) |
| gemini | `totalTokenCount` ([UsageMetadata](https://ai.google.dev/api/generate-content#UsageMetadata)) | llm / realtime | Same; may include `toolUsePromptTokenCount` |
| gemini | `trafficType` ([UsageMetadata](https://ai.google.dev/api/generate-content#UsageMetadata)) | llm / realtime | Ops metadata, not consumption |
| openai Realtime | `text_tokens` in `*_token_details` ([server events](https://developers.openai.com/api/reference/resources/realtime/server-events)) | realtime | Folded into Prompt/Response totals; no separate port field |
| anthropic | `server_tool_use.web_search_requests` (etc.) ([web search usage](https://platform.claude.com/docs/en/agents-and-tools/tool-use/web-search-tool#usage-and-pricing)) | llm | Hosted-tool request counts, not tokens |
| anthropic | `cache_creation.ephemeral_5m_input_tokens` / `ephemeral_1h_input_tokens` ([prompt caching](https://platform.claude.com/docs/en/build-with-claude/prompt-caching)) | llm | Sum already in `CacheWriteTokens`; TTL split not a port field |
| openai | `accepted_prediction_tokens` / `rejected_prediction_tokens` ([Chat usage details](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create)) | llm | Predicted-outputs detail; unused until that feature is supported |
| cohere | the non-chosen of `tokens` vs `billed_units` ([Chat](https://docs.cohere.com/reference/chat)) | llm / embed | Adapter uses `tokens` when non-zero, else `billed_units`; the other pair is ignored for that call |
| openai / gemini realtime | raw PCM / transcripts on usage-adjacent frames | realtime | Media / `Events`, not usage |
| openai Realtime | `cache_write_tokens` ([Realtime usage](https://developers.openai.com/api/reference/resources/realtime/server-events)) | realtime | Not in Realtime usage schema (unlike Chat/Responses) |

---

## Streaming LLM (future)

Same `TokenUsage` fields. Usage is complete only after the final chunk (OpenAI `include_usage`, Anthropic final delta, Gemini last `usageMetadata`). Not implemented on the port yet.
