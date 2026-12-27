package grpc_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
)

type ledgerRow struct {
	id, status, provider, conversation, source, fallbackFrom string
	mode, typ                                                int
	input, output, characters, units                         int64
	request, response                                        *string
	expireDays                                               *int
}

// ledgerOf writes the buffer and returns the records of a profile in call order.
func ledgerOf(t *testing.T, profileID string) []ledgerRow {
	t.Helper()

	if err := api.ledger.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}

	rows, err := api.db.Query(`SELECT id, status, provider, conversation_id, source, COALESCE(fallback_from_id::text, ''),
			mode, type, input_tokens, output_tokens, characters, rerank_search_units, request_content, response_content,
			round(extract(epoch FROM content_expire_at - started_at) / 86400)::int
		FROM ai.ledger WHERE profile_id = $1 ORDER BY id`, profileID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var found []ledgerRow

	for rows.Next() {
		var r ledgerRow
		if err := rows.Scan(&r.id, &r.status, &r.provider, &r.conversation, &r.source, &r.fallbackFrom,
			&r.mode, &r.typ, &r.input, &r.output, &r.characters, &r.units, &r.request, &r.response, &r.expireDays); err != nil {
			t.Fatal(err)
		}

		found = append(found, r)
	}

	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	return found
}

func TestLedgerRecordsEveryAttempt(t *testing.T) {
	t.Parallel()

	s := newProfileSetup(t)
	mainID, fallbackID := s.failover(t, keyDown, llm, s.profile("spare", llm))

	if _, err := s.generate(&aiv1.TextGeneration{Profile: reference(mainID), Input: "hi"}); err != nil {
		t.Fatal(err)
	}

	failed, served := ledgerOf(t, mainID), ledgerOf(t, fallbackID)
	if len(failed) != 1 || len(served) != 1 {
		t.Fatalf("records = %d and %d, want one each", len(failed), len(served))
	}

	if want := (ledgerRow{
		id: failed[0].id, status: "failed", provider: "gemini", conversation: "call-1",
		source: "flow_manager.llm_generate", mode: int(aiv1.ConnectionMode_CONNECTION_MODE_BYOK), typ: 1,
	}); failed[0] != want {
		t.Errorf("failed call = %+v, want %+v", failed[0], want)
	}

	if r := served[0]; r.status != "ok" || r.input != 7 || r.output != 3 || r.fallbackFrom != failed[0].id {
		t.Errorf("fallback call = %+v", r)
	}
}

func TestLedgerRecordsSpeech(t *testing.T) {
	t.Parallel()

	s := newProfileSetup(t)
	id := s.mustCreate(t, s.profile("voice", tts)).GetId()

	if err := api.inference.SynthesizeSpeech(&aiv1.SynthesizeSpeechRequest{
		Profile: reference(id), UsageContext: usageContext, Text: "hi",
	}, &speechStream{ctx: s.ctx}); err != nil {
		t.Fatal(err)
	}

	if r := ledgerOf(t, id); len(r) != 1 || r[0].status != "ok" || r[0].characters != 1 {
		t.Errorf("records = %+v", r)
	}
}

// The content is what goes over the wire, so these calls go through a real
// adapter to a local server.
func TestLedgerContent(t *testing.T) {
	t.Parallel()

	const (
		all    = aiv1.ContentCaptureMode_CONTENT_CAPTURE_MODE_ALL
		onFail = aiv1.ContentCaptureMode_CONTENT_CAPTURE_MODE_ERRORS
	)

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "break") {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"message":"sorry"}`)

			return
		}

		_, _ = io.WriteString(w, `{"id":"1","finish_reason":"COMPLETE","message":{"content":[{"type":"text","text":"fine"}]}}`)
	}))
	defer server.Close()

	s := newProfileSetup(t)
	conn := geminiConnection("local")
	conn.Provider, conn.BaseUrl = "openai_compatible", server.URL
	s.connection = reference(createConnection(t, s.ctx, conn).GetId())
	s.models[llm] = createModel(t, "openai_compatible", aiv1.Tier_TIER_CONSUMER, llm)

	tests := map[string]struct {
		policy          *aiv1.DataPolicy
		input           string
		stored          bool
		response        string
		code            codes.Code
		expireAfterDays int
	}{
		"off":               {nil, "hello", false, "", codes.OK, 0},
		"all":               {capture(all, 7), "hello", true, `"fine"`, codes.OK, 7},
		"errors, success":   {capture(onFail, 7), "hello", false, "", codes.OK, 0},
		"errors, a failure": {capture(onFail, 3), "break", true, `"sorry"`, codes.Unavailable, 3},
	}
	for name, tt := range tests {
		in := s.profile(name, llm)
		in.DataPolicy = tt.policy
		id := s.mustCreate(t, in).GetId()

		_, err := s.generate(&aiv1.TextGeneration{Profile: reference(id), Input: tt.input})
		if (err == nil) != (tt.code == codes.OK) {
			t.Fatalf("%s: err = %v", name, err)
		}

		r := ledgerOf(t, id)[0]
		if !tt.stored {
			if r.request != nil || r.response != nil || r.expireDays != nil {
				t.Errorf("%s: the content was stored", name)
			}

			continue
		}

		if r.request == nil || r.response == nil || r.expireDays == nil {
			t.Errorf("%s: the content was not stored", name)

			continue
		}

		if !strings.Contains(*r.request, tt.input) || !strings.Contains(*r.response, tt.response) || *r.expireDays != tt.expireAfterDays {
			t.Errorf("%s: request = %s, response = %s, days = %d", name, *r.request, *r.response, *r.expireDays)
		}

		if strings.Contains(*r.request, "key-1") {
			t.Errorf("%s: the key was stored", name)
		}

		// Only the content goes away when its time is up.
		if _, err := api.db.Exec(`UPDATE ai.ledger SET content_expire_at = now() WHERE id = $1`, r.id); err != nil {
			t.Fatal(err)
		}

		if err := api.ledger.EraseExpiredContent(t.Context()); err != nil {
			t.Fatal(err)
		}

		if left := ledgerOf(t, id); len(left) != 1 || left[0].request != nil || left[0].response != nil || left[0].expireDays != nil {
			t.Errorf("%s: after the expiry = %+v", name, left)
		}
	}
}
