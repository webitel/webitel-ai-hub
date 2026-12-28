package gemini

import (
	"encoding/json"
	"reflect"
	"time"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// liveRepeatWait is how long after a replacement of the connection a call may be a
// repeated one. Later the person has asked for it anew, and the function has to run.
const liveRepeatWait = 10 * time.Second

// lostCalls are the function calls that a restored session does not know: it takes no
// result for them and may make them again. The caller runs a function once all the
// same, because a repeated call gets the result of the first.
type lostCalls struct {
	calls map[string]*lostCall
	// ids are the calls that were made again: the id the caller has to the new one.
	ids map[string]string
	// resumed is when the last connection was opened.
	resumed time.Time
}

type lostCall struct {
	*genai.FunctionCall

	result *genai.FunctionResponse // nil until it comes
}

func (l *lostCalls) add(calls map[string]*genai.FunctionCall) {
	if l.calls == nil {
		l.calls, l.ids = make(map[string]*lostCall), make(map[string]string)
	}

	for id, call := range calls {
		l.calls[id] = &lostCall{FunctionCall: call}
	}
}

// dropResults forgets the calls whose results have come: from now on the same call is
// a new one.
func (l *lostCalls) dropResults() {
	for id, call := range l.calls {
		if call.result != nil {
			delete(l.calls, id)
		}
	}
}

// withoutRepeated takes the calls that are made again out of msg, and returns the
// results that have already come for them.
func (l *lostCalls) withoutRepeated(msg *genai.LiveServerMessage) (*genai.LiveServerMessage, []*genai.FunctionResponse) {
	if time.Since(l.resumed) > liveRepeatWait {
		l.dropResults()
	}

	var (
		fresh   []*genai.FunctionCall
		results []*genai.FunctionResponse
	)

	for _, call := range msg.ToolCall.FunctionCalls {
		id, first := l.find(call)
		if first == nil {
			fresh = append(fresh, call)

			continue
		}

		delete(l.calls, id)

		if first.result == nil {
			l.rename(id, call.ID)

			continue
		}

		result := *first.result
		result.ID = call.ID
		results = append(results, &result)
	}

	out := *msg
	out.ToolCall = nil

	if len(fresh) > 0 {
		out.ToolCall = &genai.LiveServerToolCall{FunctionCalls: fresh}
	}

	return &out, results
}

func (l *lostCalls) find(call *genai.FunctionCall) (string, *lostCall) {
	for id, first := range l.calls {
		if first.Name == call.Name && reflect.DeepEqual(first.Args, call.Args) {
			return id, first
		}
	}

	return "", nil
}

// rename notes the new id of a call. The call may have been renamed before.
func (l *lostCalls) rename(from, to string) {
	for id, current := range l.ids {
		if current == from {
			from = id

			break
		}
	}

	l.ids[from] = to
}

// renamed puts the ids of the session into the results of the caller.
func (l *lostCalls) renamed(msg liveMessage) liveMessage {
	if msg.ToolResponse == nil || len(l.ids) == 0 {
		return msg
	}

	responses := make([]*genai.FunctionResponse, 0, len(msg.ToolResponse.FunctionResponses))

	for _, response := range msg.ToolResponse.FunctionResponses {
		if id, ok := l.ids[response.ID]; ok {
			delete(l.ids, response.ID)

			again := *response
			again.ID = id
			response = &again
		}

		responses = append(responses, response)
	}

	return liveMessage{ToolResponse: &genai.LiveToolResponseInput{FunctionResponses: responses}}
}

// translate turns the results of lost calls into text. The model has to answer a
// text, so a silent result only waits a moment for the call to be made again.
func (l *lostCalls) translate(msg liveMessage) []liveMessage {
	if msg.ToolResponse == nil || len(l.calls) == 0 {
		return []liveMessage{msg}
	}

	var (
		out   []liveMessage
		known []*genai.FunctionResponse
	)

	for _, response := range msg.ToolResponse.FunctionResponses {
		call, ok := l.calls[response.ID]
		if !ok {
			known = append(known, response)

			continue
		}

		call.result = response

		if !silent(response) {
			out = append(out, liveMessage{RealtimeInput: &genai.LiveRealtimeInput{Text: call.text()}})
		}
	}

	if len(known) > 0 {
		out = append(out, liveMessage{ToolResponse: &genai.LiveToolResponseInput{FunctionResponses: known}})
	}

	return out
}

func (c *lostCall) text() string {
	// Both came from JSON, so they are JSON again.
	args, _ := json.Marshal(c.Args)
	result, _ := json.Marshal(c.result.Response)
	text, _ := aiprovider.ToolResultText(c.Name, args, result)

	return text
}

func silent(response *genai.FunctionResponse) bool {
	return response.Scheduling == genai.FunctionResponseSchedulingSilent
}
