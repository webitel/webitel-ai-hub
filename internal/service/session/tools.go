package session

import (
	"encoding/json"
	"slices"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// pendingTool is a function call without its last result.
type pendingTool struct {
	name string
	args json.RawMessage
	// background means that the model goes on without the result.
	background bool
	results    []json.RawMessage
	span       *toolSpan
}

func (r *run) toolCall(call aiprovider.ToolCall) error {
	background := slices.ContainsFunc(r.setup.Tools, func(t aiprovider.Tool) bool {
		return t.Name == call.Name && t.Background
	})

	// Without the result of an ordinary function nothing more is coming from the
	// model. With one in the background it is still in its turn.
	r.responding = background

	if err := r.phrases(); err != nil {
		return err
	}

	r.dialog.add(dialogEntry{ToolCall: call.Name, ID: call.ID, Content: call.Args})
	r.tools[call.ID] = &pendingTool{
		name: call.Name, args: call.Args, background: background,
		span: r.service.telemetry.startTool(r.live.Context, r.ID.String(), call),
	}

	if background && r.timers.running() {
		r.arm()
	}

	return r.send(Event{ToolCall: &call})
}

// toolReply passes a result to the model. Models take one result per call, so
// partial ones wait for the last.
func (r *run) toolReply(reply ToolReply) error {
	result := reply.Result

	tool, ok := r.tools[result.ID]
	if !ok {
		// Ending the conversation because of a stray reply would be worse.
		r.service.log.WarnContext(r.ctx, "a reply to an unknown function call was ignored",
			"dialog_id", r.ID, "tool_call_id", result.ID)

		return nil
	}

	r.dialog.add(dialogEntry{ToolResult: tool.name, ID: result.ID, Content: result.Output})

	if reply.WillContinue {
		tool.results = append(tool.results, result.Output)

		return nil
	}

	delete(r.tools, result.ID)
	tool.span.end(r.ctx, true)

	if len(tool.results) > 0 {
		output, err := json.Marshal(map[string]any{"results": append(tool.results, result.Output)})
		if err != nil {
			return err
		}

		result.Output = output
	}

	result.Name = tool.name
	if tool.background {
		if r.timers.held {
			defer r.arm() // maybe no turn of the model follows
		}

		return r.backgroundResult(result, tool.args)
	}

	result.Scheduling = aiprovider.ToolSchedulingUnspecified
	r.responding = true

	return r.live.Session.SendToolResults(r.ctx, []aiprovider.ToolResult{result})
}
