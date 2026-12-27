package grpc

import (
	"github.com/google/uuid"

	general "buf.build/gen/go/webitel/general/protocolbuffers/go"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
	"github.com/webitel/webitel-ai-hub/internal/model"
)

func profileFromProto(in *aiv1.Profile) (*model.Profile, error) {
	connectionID, err := referenceID("connection.id", in.GetConnection())
	if err != nil {
		return nil, err
	}

	modelID, err := referenceID("model.id", in.GetModel())
	if err != nil {
		return nil, err
	}

	fallbackID, err := referenceID("fallback_profile.id", in.GetFallbackProfile())
	if err != nil {
		return nil, err
	}

	p := &model.Profile{
		Name:            in.GetName(),
		ConnectionID:    connectionID,
		Type:            enumNumber(in.GetType()),
		ModelID:         modelID,
		IsDefault:       in.GetDefault(),
		Config:          configFromProto(in),
		ProviderOptions: in.GetProviderOptions().AsMap(),
		DataPolicy:      dataPolicyFromProto(in.GetDataPolicy()),
	}

	if in.GetProviderOptions() == nil {
		p.ProviderOptions = nil
	}

	if fallbackID != uuid.Nil {
		p.FallbackProfileID = &fallbackID
	}

	if dimensions := in.GetEmbeddingDimensions(); dimensions != 0 {
		p.EmbeddingDimensions = &dimensions
	}

	return p, nil
}

// referenceID returns the id of a reference, or uuid.Nil when it is not set.
// The contract does not check that a reference is a UUID; field names it in the error.
func referenceID(field string, reference *general.UUIDLookup) (uuid.UUID, error) {
	if reference.GetId() == "" {
		return uuid.Nil, nil
	}

	id, err := uuid.Parse(reference.GetId())
	if err != nil {
		return uuid.Nil, errors.InvalidArgument(field+" must be a UUID",
			errors.WithID("ai_hub.profile.reference_invalid"), errors.WithValue("field", field), errors.WithCause(err))
	}

	return id, nil
}

func configFromProto(in *aiv1.Profile) *model.ProfileConfig {
	if in.GetParams() == nil && in.GetLimits() == nil {
		return nil
	}

	return &model.ProfileConfig{
		SchemaVersion: model.ProfileConfigVersion,
		Params:        in.GetParams().AsMap(),
		Limits:        model.ProfileLimits{MaxSessionMin: in.GetLimits().GetMaxSessionMin()},
	}
}

func dataPolicyFromProto(in *aiv1.DataPolicy) model.DataPolicy {
	policy := model.DataPolicy{ProviderStorageDisabled: in.GetProviderStorageDisabled()}

	if capture := in.GetContentCapture(); capture != nil {
		mode, days := enumNumber(capture.GetMode()), capture.GetTtlDays()
		policy.ContentCaptureMode, policy.ContentCaptureTTLDays = &mode, &days
	}

	return policy
}

func profileToProto(p *model.Profile) (*aiv1.Profile, error) {
	out := &aiv1.Profile{
		Id:         p.ID.String(),
		DomainId:   p.DomainID,
		Connection: &general.UUIDLookup{Id: p.ConnectionID.String(), Name: p.ConnectionName},
		Name:       p.Name,
		Type:       aiv1.CapabilityType(p.Type),
		Model:      &general.UUIDLookup{Id: p.ModelID.String(), Name: p.ModelName},
		State:      aiv1.ProfileState(p.State),
		Default:    p.IsDefault,
		DataPolicy: dataPolicyToProto(p.DataPolicy),
		CreatedAt:  unixMilli(p.CreatedAt),
		UpdatedAt:  unixMilli(p.UpdatedAt),
		CreatedBy:  userToProto(p.CreatedBy),
		UpdatedBy:  userToProto(p.UpdatedBy),
	}

	if p.FallbackProfileID != nil {
		out.FallbackProfile = &general.UUIDLookup{
			Id: p.FallbackProfileID.String(), Name: stringValue(p.FallbackProfileName),
		}
	}

	if p.EmbeddingDimensions != nil {
		out.EmbeddingDimensions = *p.EmbeddingDimensions
	}

	var err error

	if p.Config != nil {
		if out.Params, err = structToProto("params", p.Config.Params); err != nil {
			return nil, err
		}

		out.Limits = &aiv1.ProfileLimits{MaxSessionMin: p.Config.Limits.MaxSessionMin}
	}

	if out.ProviderOptions, err = structToProto("provider_options", p.ProviderOptions); err != nil {
		return nil, err
	}

	return out, nil
}

func dataPolicyToProto(policy model.DataPolicy) *aiv1.DataPolicy {
	out := &aiv1.DataPolicy{ProviderStorageDisabled: policy.ProviderStorageDisabled}

	if policy.ContentCaptureMode != nil && policy.ContentCaptureTTLDays != nil {
		out.ContentCapture = &aiv1.ContentCapture{
			Mode:    aiv1.ContentCaptureMode(*policy.ContentCaptureMode),
			TtlDays: *policy.ContentCaptureTTLDays,
		}
	}

	return out
}
