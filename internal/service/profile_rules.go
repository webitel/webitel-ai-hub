package service

import (
	"context"
	"math"
	"strconv"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/store"
)

// paramCheck returns what is wrong with a parameter value, empty when it is valid.
type paramCheck func(value any) string

// params are the provider-neutral model parameters of each profile type.
// A type that is not listed has none.
var params = map[int16]map[string]paramCheck{
	model.TypeLLM: {
		"temperature":       atLeastZero,
		"max_output_tokens": integerFrom(1),
	},
	model.TypeTTS: {
		"voice":    isString,
		"language": isString,
	},
	model.TypeRealtime: {
		"voice":               isString,
		"language":            isString,
		"temperature":         atLeastZero,
		"max_output_tokens":   integerFrom(1),
		"prefix_padding_ms":   integerFrom(0),
		"silence_duration_ms": integerFrom(0),
		"allow_interruption":  isBool,
	},
}

func isString(value any) string {
	if s, ok := value.(string); !ok || s == "" {
		return "must be a non-empty string"
	}

	return ""
}

func isBool(value any) string {
	if _, ok := value.(bool); !ok {
		return "must be a boolean"
	}

	return ""
}

func atLeastZero(value any) string {
	if n, ok := value.(float64); !ok || n < 0 {
		return "must be a number not less than 0"
	}

	return ""
}

func integerFrom(minimum int) paramCheck {
	return func(value any) string {
		n, ok := value.(float64)
		if !ok || n != math.Trunc(n) || n < float64(minimum) || n > math.MaxInt32 {
			return "must be an integer not less than " + strconv.Itoa(minimum)
		}

		return ""
	}
}

// setProfileField copies one field from in; field is its contract name.
func setProfileField(p *model.Profile, field string, in *model.Profile) error {
	const immutable = "ai_hub.profile.immutable_field"

	switch field {
	case "name":
		if in.Name == "" {
			return invalidField("ai_hub.profile.name_required", field, "is required")
		}

		p.Name = in.Name
	case "connection":
		return requireImmutable(immutable, field, p.ConnectionID == in.ConnectionID)
	case "type":
		return requireImmutable(immutable, field, p.Type == in.Type)
	case "model":
		if in.ModelID == uuid.Nil {
			return invalidField("ai_hub.profile.model_required", field, "is required")
		}

		p.ModelID = in.ModelID
	case "default":
		p.IsDefault = in.IsDefault
	case "fallback_profile":
		p.FallbackProfileID = in.FallbackProfileID
	case "params":
		p.Config = withConfig(p.Config, func(c *model.ProfileConfig) { c.Params = configOf(in).Params })
	case "limits":
		p.Config = withConfig(p.Config, func(c *model.ProfileConfig) { c.Limits = configOf(in).Limits })
	case "embedding_dimensions":
		p.EmbeddingDimensions = in.EmbeddingDimensions
	case "provider_options":
		p.ProviderOptions = in.ProviderOptions
	case "data_policy":
		p.DataPolicy = in.DataPolicy
	}

	return nil
}

func configOf(p *model.Profile) model.ProfileConfig {
	if p.Config == nil {
		return model.ProfileConfig{SchemaVersion: model.ProfileConfigVersion, Params: make(map[string]any)}
	}

	return *p.Config
}

func withConfig(current *model.ProfileConfig, set func(*model.ProfileConfig)) *model.ProfileConfig {
	config := configOf(&model.Profile{Config: current})
	set(&config)

	return &config
}

// validateSettings checks the fields that depend only on the profile itself.
func validateSettings(p *model.Profile) error {
	dimensions := p.EmbeddingDimensions
	if p.Type == model.TypeEmbedding && (dimensions == nil || *dimensions < 1) {
		return invalidField("ai_hub.profile.embedding_dimensions_required",
			"embedding_dimensions", "is required for an embedding profile")
	}

	if p.Type != model.TypeEmbedding && dimensions != nil {
		return invalidField("ai_hub.profile.embedding_dimensions_unsupported",
			"embedding_dimensions", "is used only by an embedding profile")
	}

	for name, value := range configOf(p).Params {
		check, ok := params[p.Type][name]
		if !ok {
			return invalidField("ai_hub.profile.param_unknown", "params."+name, "is not a parameter of this profile type")
		}

		if problem := check(value); problem != "" {
			return invalidField("ai_hub.profile.param_invalid", "params."+name, problem)
		}
	}

	return nil
}

// checkConnection loads the connection of a new profile.
func checkConnection(ctx context.Context, tx store.ProfileTx, p *model.Profile) (*model.Connection, error) {
	conn, err := tx.Connection(ctx, p.DomainID, p.ConnectionID)
	if err != nil {
		return nil, referenceError("connection", err)
	}

	if !conn.Enabled {
		return nil, errors.FailedPrecondition("the connection is disabled",
			errors.WithID("ai_hub.profile.connection_disabled"))
	}

	return conn, nil
}

// checkProviderFields checks what depends on the provider of the connection:
// the model, the params and the section of provider_options.
func (s *ProfileService) checkProviderFields(
	ctx context.Context, tx store.ProfileTx, p *model.Profile, conn *model.Connection,
) error {
	for vendor, options := range p.ProviderOptions {
		if vendor != conn.Provider {
			return invalidField("ai_hub.profile.provider_options_unknown",
				"provider_options."+vendor, "is not the provider of the connection")
		}

		if _, ok := options.(map[string]any); !ok {
			return invalidField("ai_hub.profile.provider_options_invalid", "provider_options."+vendor, "must be an object")
		}
	}

	m, err := tx.Model(ctx, p.ModelID)
	if err != nil {
		return referenceError("model", err)
	}

	if m.Type != p.Type || m.Provider != conn.Provider || m.Tier != conn.Tier {
		return errors.FailedPrecondition(
			"the model does not match the profile type or the provider and tier of the connection",
			errors.WithID("ai_hub.profile.model_mismatch"),
		)
	}

	return s.vendor.CheckSettings(p, conn, m)
}

// referenceError reports a missing referenced resource as a failed
// precondition: NOT_FOUND is about the resource the request names.
func referenceError(field string, err error) error {
	if errors.Code(err) != codes.NotFound {
		return err
	}

	return errors.FailedPrecondition("the "+field+" does not exist",
		errors.WithID("ai_hub.profile."+field+"_missing"), errors.WithCause(err))
}
