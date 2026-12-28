package grpc

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/structpb"

	general "buf.build/gen/go/webitel/general/protocolbuffers/go"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/auth"
	"github.com/webitel/webitel-ai-hub/internal/service"
)

// inferenceRequest is what every call of a profile has.
type inferenceRequest interface {
	GetProfile() *general.UUIDLookup
	GetUsageContext() *aiv1.UsageContext
}

func callFromProto(ctx context.Context, req inferenceRequest) (service.Call, error) {
	caller, err := auth.FromContext(ctx)
	if err != nil {
		return service.Call{}, err
	}

	profileID, err := referenceID("profile.id", req.GetProfile())
	if err != nil {
		return service.Call{}, err
	}

	if profileID == uuid.Nil {
		return service.Call{}, errors.InvalidArgument("profile.id is required",
			errors.WithID("ai_hub.inference.profile_required"), errors.WithValue("field", "profile.id"))
	}

	return service.Call{
		DomainID:       caller.DomainID,
		ProfileID:      profileID,
		Source:         req.GetUsageContext().GetSource(),
		ConversationID: req.GetUsageContext().GetConversationId(),
		Params:         make(map[string]any),
	}, nil
}

func llmRequestFromProto(in *aiv1.TextGeneration) (aiprovider.LLMRequest, error) {
	if in.GetPrompt() != nil {
		return aiprovider.LLMRequest{}, promptUnsupported()
	}

	// Providers want a user turn, so instructions without an input become one.
	instructions, input := in.GetText(), in.GetInput()
	if input == "" {
		instructions, input = "", instructions
	}

	req := aiprovider.LLMRequest{
		Instructions: instructions,
		Messages: []aiprovider.Message{
			{Role: aiprovider.RoleUser, Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: input}}},
		},
	}

	var err error
	if req.ResponseSchema, err = structToJSON(in.GetResponseSchema()); err != nil {
		return aiprovider.LLMRequest{}, err
	}

	if req.Tools, err = toolsFromProto(in.GetTools()); err != nil {
		return aiprovider.LLMRequest{}, err
	}

	for _, round := range in.GetToolRounds() {
		messages, err := toolRoundFromProto(round)
		if err != nil {
			return aiprovider.LLMRequest{}, err
		}

		req.Messages = append(req.Messages, messages...)
	}

	return req, nil
}

func promptUnsupported() error {
	return errors.New("prompts from the prompt library are not supported yet",
		errors.WithCode(codes.Unimplemented), errors.WithID("ai_hub.inference.prompt_unsupported"))
}

func toolsFromProto(in []*aiv1.Tool) ([]aiprovider.Tool, error) {
	var tools []aiprovider.Tool

	for _, t := range in {
		schema, err := structToJSON(t.GetParameters())
		if err != nil {
			return nil, err
		}

		tools = append(tools, aiprovider.Tool{
			Name: t.GetName(), Description: t.GetDescription(), Parameters: schema, Background: t.GetBackground(),
		})
	}

	return tools, nil
}

// toolRoundFromProto returns the answer of the model and the results of its calls.
func toolRoundFromProto(round *aiv1.ToolRound) ([]aiprovider.Message, error) {
	answer := aiprovider.Message{Role: aiprovider.RoleAssistant}
	if text := round.GetAnswer().GetText(); text != "" {
		answer.Parts = []aiprovider.Part{{Type: aiprovider.PartText, Text: text}}
	}

	for _, c := range round.GetAnswer().GetToolCalls() {
		args, err := structToJSON(c.GetArgs())
		if err != nil {
			return nil, err
		}

		answer.ToolCalls = append(answer.ToolCalls, aiprovider.ToolCall{ID: c.GetId(), Name: c.GetName(), Args: args})
	}

	if raw := round.GetAnswer().GetState(); len(raw) > 0 {
		answer.State = new(aiprovider.ProviderState)
		if err := json.Unmarshal(raw, answer.State); err != nil {
			return nil, errors.InvalidArgument("tool_rounds.answer.state was changed",
				errors.WithID("ai_hub.inference.state_invalid"), errors.WithCause(err))
		}
	}

	results := aiprovider.Message{Role: aiprovider.RoleTool}

	for _, r := range round.GetResults() {
		output, err := structToJSON(r.GetOutput())
		if err != nil {
			return nil, err
		}

		results.ToolResults = append(results.ToolResults, aiprovider.ToolResult{
			ID: r.GetId(), Name: r.GetName(), Output: output,
		})
	}

	return []aiprovider.Message{answer, results}, nil
}

func textResultToProto(resp aiprovider.LLMResponse) (*aiv1.TextResult, error) {
	result := &aiv1.TextResult{
		Text: resp.Message.Text(),
		// The numbers of the port and of the contract are the same.
		FinishReason: aiv1.FinishReason(resp.FinishReason), //nolint:gosec // a small enum
	}

	for _, c := range resp.Message.ToolCalls {
		call, err := toolCallToProto(c)
		if err != nil {
			return nil, err
		}

		result.ToolCalls = append(result.ToolCalls, call)
	}

	if resp.Message.State != nil {
		state, err := json.Marshal(resp.Message.State)
		if err != nil {
			return nil, aiprovider.Failed(err)
		}

		result.State = state
	}

	return result, nil
}

func toolCallToProto(c aiprovider.ToolCall) (*aiv1.ToolCall, error) {
	args := new(structpb.Struct)

	if len(c.Args) > 0 {
		if err := args.UnmarshalJSON(c.Args); err != nil {
			return nil, aiprovider.Failed(err)
		}
	}

	return &aiv1.ToolCall{Id: c.ID, Name: c.Name, Args: args}, nil
}

// structToJSON returns nil for an unset struct.
func structToJSON(s *structpb.Struct) (json.RawMessage, error) {
	if s == nil {
		return nil, nil
	}

	return s.MarshalJSON()
}
