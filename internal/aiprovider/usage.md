# Provider usage mapping

Canonical map from vendor wire fields to port types in [`usage.go`](usage.go).
Adapters normalize; zero means omitted or reported zero.
Tool call name/args are `Events`, not usage counters.

**Maintenance:** when a vendor changes usage fields, or we add/rename a port field, update the tables below in the same change. A new vendor usage field must appear either in a “map” table or in [Consciously dropped](#consciously-dropped). Silent ignore is not allowed.

Supported providers (design): `openai` (+ Azure enterprise), `openai_compatible`, `gemini` (+ Vertex enterprise), `anthropic`, `cohere`, `elevenlabs`.

---

## Status

Tags: **impl** — the adapter exists and fills these fields. **planned** — no adapter yet; the mapping comes from vendor docs and has not been compared with code. **—** — the vendor does not offer this kind in the map.

| Kind | gemini | cohere | openai / Azure / compatible | anthropic | elevenlabs |
| :--- | :--- | :--- | :--- | :--- | :--- |
| llm `Generate` | impl | impl | planned | planned | — |
| llm `Stream` | impl | impl | planned | planned | — |
| embedding | impl | impl | planned | — | — |
| reranker | — | impl | — | — | — |
| tts | impl | — | planned | — | planned |
| stt | planned | planned | planned | — | planned |
| realtime | impl | — | planned | — | — |
| transcribe | — | impl (usage empty) | — | — | — |

Checked against the vendor docs on 2026-12-14 (Cohere v2 reference and pricing pages, Gemini API and Agent Platform references). Live check: no mapping here is recorded as checked against a live vendor response.

### Open points

Not settled by the docs; each needs a decision or a live response.

| Where | Open |
| :--- | :--- |
| Gemini tts | The adapter fills `Characters`, but Gemini-TTS is priced in tokens (text in, audio out), which `TTSUsage` cannot carry. Add token fields, or meter audio ms only. |
| Gemini Live | The adapter takes each `usageMetadata` as per-turn tokens. The docs do not say whether the counts are per response or cumulative for the session. Check on a live session. |
| Gemini llm | `toolUsePromptTokenCount` is not mapped for Generate/Stream (it is for Live). It is added to `totalTokenCount` separately from the prompt; the docs do not say how it is billed. |
| Gemini embed (Vertex) | The token source for `gemini-embedding-001` comes from SDK code. The older predict API also reports `billable_character_count`. Check on a live Vertex response. |
| Cohere rerank | The docs guide shows `billed_units.search_units`; the v2 reference example shows only `input_tokens`. Without `search_units` the adapter estimates `ceil(documents/100)`, minimum 1. Check a real response of the rerank-v5 models. |
| Cohere llm | `usage.cached_tokens` is not visible on the docs page (the field list is collapsed). |

---

## Types

| Kind | Port type | Port method | Implemented by |
| :--- | :--- | :--- | :--- |
| llm | [`TokenUsage`](usage.go) (embeds `BaseTokenUsage`) | `Generate` | gemini, cohere |
| embedding | [`EmbedUsage`](usage.go) | `Embed` | gemini, cohere |
| reranker | [`RerankUsage`](usage.go) | `Rerank` | cohere |
| tts | [`TTSUsage`](usage.go) | `Speech.Usage` after EOF | gemini |
| stt | [`STTUsage`](usage.go) | `STTSession.Usage` after Close | — (planned) |
| realtime | [`RealtimeUsage`](usage.go) (embeds `BaseTokenUsage`) | `RealtimeSession.Usage` after Close | gemini |
| transcribe | [`TranscribeUsage`](usage.go) (embeds `BaseTokenUsage`) | `Transcribe` | cohere (usage empty) |

`TokenUsage.UnitsIn` / `UnitsOut`: full mapped input; output adds `ThinkingTokens` when `ThoughtsOutsideResponse` is true (Gemini).

---

## LLM — `TokenUsage`

| Our field | openai / compatible / Azure *(planned)* | anthropic *(planned)* | gemini / Vertex *(impl)* | cohere *(impl)* |
| :--- | :--- | :--- | :--- | :--- |
| `PromptTokens` | `usage.prompt_tokens` / `input_tokens` ([Chat](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create)) | **sum** `input_tokens` + `cache_read_input_tokens` + `cache_creation_input_tokens` ([caching](https://platform.claude.com/docs/en/build-with-claude/prompt-caching)) | `promptTokenCount` ([UsageMetadata](https://ai.google.dev/api/generate-content#UsageMetadata)) | prefer `usage.billed_units.input_tokens` (what Cohere charges), else `usage.tokens.input_tokens` ([Chat](https://docs.cohere.com/reference/chat)) |
| `ResponseTokens` | `completion_tokens` / `output_tokens` | `output_tokens` | `candidatesTokenCount` | prefer `usage.billed_units.output_tokens`, else `usage.tokens.output_tokens` |
| `ThinkingTokens` | `completion_tokens_details.reasoning_tokens` | `output_tokens_details.thinking_tokens` | `thoughtsTokenCount` | `usage.tokens.reasoning_tokens` (in `tokens` only, not in `billed_units`; not in the vendor reference page, seen in live replies) |
| `CachedReadTokens` | `prompt_tokens_details.cached_tokens` | `cache_read_input_tokens` | `cachedContentTokenCount` | `usage.cached_tokens` |
| `CacheWriteTokens` | `prompt_tokens_details.cache_write_tokens` | `cache_creation_input_tokens` | — | — |
| `ThoughtsOutsideResponse` | `false` | `false` | `true` | `false` |

OpenAI/Anthropic/Cohere: thinking is inside `ResponseTokens` (Cohere checked live: a reply of the text "OK" had `reasoning_tokens` 39 and `billed_units.output_tokens` 40, so reasoning is inside the billed output). Gemini: thoughts are outside candidates → `ThoughtsOutsideResponse=true`, `UnitsOut = ResponseTokens + ThinkingTokens`.

Azure OpenAI and `openai_compatible` use the same Chat Completions usage shape as openai when they expose it.

---

## Realtime — `RealtimeUsage`

| Our field | openai Realtime *(planned)* | gemini Live *(impl)* |
| :--- | :--- | :--- |
| `PromptTokens` | `response.done.usage.input_tokens` ([server events](https://developers.openai.com/api/reference/resources/realtime/server-events)) | `usageMetadata.promptTokenCount` ([Live](https://ai.google.dev/api/live)) |
| `ResponseTokens` | `output_tokens` | `responseTokenCount` (the Live API has no `candidatesTokenCount`) |
| `ThinkingTokens` | — | `thoughtsTokenCount` |
| `CachedReadTokens` | `input_token_details.cached_tokens` | `cachedContentTokenCount` |
| `ThoughtsOutsideResponse` | `false` | `true` |
| `AudioInTokens` | `input_token_details.audio_tokens` | `promptTokensDetails` modality `AUDIO` |
| `AudioOutTokens` | `output_token_details.audio_tokens` | `responseTokensDetails` / `candidatesTokensDetails` modality `AUDIO` |
| `ToolUsePromptTokens` | — | `toolUsePromptTokenCount` |
| `AudioInMs` / `AudioOutMs` / `SessionMs` | adapter via [`MediaMeter`](media_meter.go) (PCM / clock; vendor omits seconds) | same `MediaMeter` |

Accumulate across `response.done` (OpenAI) or each `usageMetadata` report (Gemini; the adapter takes tokens as per-turn, see [Open points](#open-points)). `elevenlabs` / `cohere` have no realtime kind in design.

---

## Embed — `EmbedUsage`

| Our field | openai / compatible *(planned)* | gemini / Vertex *(impl)* | cohere *(impl)* | elevenlabs *(planned)* |
| :--- | :--- | :--- | :--- | :--- |
| `Tokens` | embeddings `usage.prompt_tokens` / `total_tokens` when present | `usageMetadata.promptTokenCount` when present (Gemini API and Agent Platform `embedContent`), else the sum of per-vector `statistics.tokenCount` | `meta.billed_units.input_tokens` ([Embed](https://docs.cohere.com/reference/embed)) | — |
| `Chunks` | `len(inputs)` (or vector count) | vector count | vector count | — |

---

## Rerank — `RerankUsage`

| Our field | cohere *(impl)* | others |
| :--- | :--- | :--- |
| `SearchUnits` | `meta.billed_units.search_units`; fallback `ceil(documents/100)`, min 1 (one unit per query with up to 100 documents) ([Rerank](https://docs.cohere.com/reference/rerank)) | — (no other v1 rerank vendor) |

---

## TTS — `TTSUsage`

| Our field | openai *(planned)* | elevenlabs *(planned)* | gemini *(impl)* |
| :--- | :--- | :--- | :--- |
| `Characters` | — (often char-priced outside body) | `character-cost` header / alignment when present ([TTS](https://elevenlabs.io/docs/api-reference/text-to-speech)) | counted by the adapter; Gemini-TTS is priced in tokens, see [Open points](#open-points) |
| `AudioOutMs` | adapter from audio bytes / duration | adapter or alignment | adapter |

---

## STT — `STTUsage`

No adapter implements the `stt` kind yet: every column is **planned**.

| Our field | openai *(planned)* | elevenlabs *(planned)* | cohere *(planned)* | gemini *(planned)* |
| :--- | :--- | :--- | :--- | :--- |
| `AudioInMs` | from duration when reported | `audio_duration_secs` × 1000 ([STT](https://elevenlabs.io/docs/api-reference/speech-to-text/convert)) | transcription duration when present | adapter / duration when present |

---

## Transcribe — `TranscribeUsage`

`cohere` *(impl)* leaves `TranscribeUsage` empty; the runtime meters the duration of the recording it supplied. The Cohere response carries the audio duration, but Cohere Transcribe is priced per hour-instance, so the adapter ignores it. No other vendor mapped yet (**planned**).

---

## Consciously dropped

Vendor sends it; we do **not** put it on the usage port. Must stay documented.

Rows for `openai`, `anthropic` and Realtime-OpenAI are **planned**: no adapter exists, so nothing is dropped in code yet. Rows for `gemini` and `cohere` describe implemented adapters.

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
| cohere | the non-chosen of `tokens` vs `billed_units` ([Chat](https://docs.cohere.com/reference/chat)) | llm / embed | Adapter uses `billed_units` when non-zero, else `tokens`; the other pair is ignored for that call |
| openai / gemini realtime | raw PCM / transcripts on usage-adjacent frames | realtime | Media / `Events`, not usage |
| openai Realtime | `cache_write_tokens` ([Realtime usage](https://developers.openai.com/api/reference/resources/realtime/server-events)) | realtime | Not in Realtime usage schema (unlike Chat/Responses) |

---

## Streaming LLM

Same `TokenUsage` fields, delivered as `LLMEvent.Usage` on `LLMEventCompleted`. Usage is complete only after the final chunk.

- `gemini` *(impl)*: last frame `usageMetadata`. `cohere` *(impl)*: usage of the final delta.
- `openai` (`include_usage`) and `anthropic` (final delta): **planned**.
- Usage of a stream that fails or is cancelled midway: not verified (open item in the provider port handoff).
