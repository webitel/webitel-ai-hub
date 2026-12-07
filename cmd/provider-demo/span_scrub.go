package main

import (
	"context"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// safeHTTPKeys are the attributes of an HTTP client span that say what happened
// without saying to whom or with what: method, status, host. url.full, the
// query, headers and the user agent are not here: they carry what the user asked
// for (a city in a query) and, on a careless client, a credential.
var safeHTTPKeys = map[attribute.Key]struct{}{
	"http.request.method":       {},
	"http.response.status_code": {},
	"http.method":               {},
	"http.status_code":          {},
	"server.address":            {},
	"server.port":               {},
	"url.scheme":                {},
	"network.protocol.version":  {},
	"error.type":                {},
}

// genAIKeys are the standard GenAI keys that say what happened, not what was
// said. They are listed one by one on purpose: the conventions also define keys
// that carry content (messages, system instructions, tool arguments and results,
// tool definitions), and a prefix would let a library's copy of those through.
var genAIKeys = map[attribute.Key]struct{}{
	"gen_ai.operation.name":          {},
	"gen_ai.provider.name":           {},
	"gen_ai.request.model":           {},
	"gen_ai.response.finish_reasons": {},
	"gen_ai.conversation.id":         {},
	"gen_ai.tool.name":               {},
	"gen_ai.tool.call.id":            {},
	"gen_ai.usage.input_tokens":      {},
	"gen_ai.usage.output_tokens":     {},
}

// ourPrefix marks the attributes the hub and the tools write themselves; each of
// them is safe by construction (see the allow-list in hub/spans.go).
const ourPrefix = "ai."

func allowedKey(k attribute.Key) bool {
	if strings.HasPrefix(string(k), ourPrefix) {
		return true
	}

	if _, ok := genAIKeys[k]; ok {
		return true
	}

	_, ok := safeHTTPKeys[k]

	return ok
}

// classWord says whether a status description is one of our failure classes
// (quota_exceeded, timeout, …) and not free text from a library.
func classWord(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}

	for _, r := range s {
		if (r < 'a' || r > 'z') && r != '_' {
			return false
		}
	}

	return true
}

// scrubbingExporter is the last line of defence before spans leave the process:
// whatever a library put on a span, only the allow-listed attributes and our own
// failure classes go on. Events (RecordError puts the error text in one) and
// links are dropped. The hub and the tools already write safe spans; this makes
// that true of the spans of code we do not own (otelhttp), and keeps it true
// after an upgrade of it.
func scrubbingExporter(next sdktrace.SpanExporter) sdktrace.SpanExporter {
	return scrubExporter{next: next}
}

type scrubExporter struct{ next sdktrace.SpanExporter }

func (e scrubExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	out := make([]sdktrace.ReadOnlySpan, len(spans))
	for i, s := range spans {
		out[i] = scrubSpan{ReadOnlySpan: s}
	}

	return e.next.ExportSpans(ctx, out)
}

func (e scrubExporter) Shutdown(ctx context.Context) error { return e.next.Shutdown(ctx) }

// scrubSpan is a span as it is, with the parts that may carry data replaced.
type scrubSpan struct{ sdktrace.ReadOnlySpan }

func (s scrubSpan) Attributes() []attribute.KeyValue {
	var kept []attribute.KeyValue

	for _, kv := range s.ReadOnlySpan.Attributes() {
		if allowedKey(kv.Key) {
			kept = append(kept, kv)
		}
	}

	return kept
}

func (scrubSpan) Events() []sdktrace.Event { return nil }

func (scrubSpan) Links() []sdktrace.Link { return nil }

func (s scrubSpan) Status() sdktrace.Status {
	st := s.ReadOnlySpan.Status()
	if st.Code == codes.Error && !classWord(st.Description) {
		st.Description = ""
	}

	return st
}
