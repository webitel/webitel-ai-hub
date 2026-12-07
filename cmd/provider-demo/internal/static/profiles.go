// Package static holds the demo's stand-ins for what a service reads from its
// store: the profiles and the usage ledger. They live in memory; a service
// replaces them with implementations of hub.Profiles and hub.Ledger over its
// database, and nothing in package hub changes.
package static

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// ErrUnknownProfile says no profile has the name.
var ErrUnknownProfile = errors.New("static: unknown profile")

// Profiles is a fixed set of profiles. It is read-only once built, so any
// number of calls may use it at once.
type Profiles struct {
	byName map[string]hub.Target
}

// NewProfiles builds the set. The map is copied.
func NewProfiles(byName map[string]hub.Target) *Profiles {
	cp := make(map[string]hub.Target, len(byName))
	for k, v := range byName {
		cp[k] = v
	}

	return &Profiles{byName: cp}
}

// Override is what one request changes on a profile. It stands for the
// connection a tenant would own: its key, tier and where it points. An empty
// field keeps the profile's own value.
type Override struct {
	// Key is an API key on the consumer tier and an access token on enterprise.
	Key     string
	Model   string
	BaseURL string
	Options json.RawMessage
	Tier    aiprovider.Tier
	Region  string
	Project string
}

type overrideKey struct{}

// WithOverride returns a context whose profile lookups apply o.
func WithOverride(ctx context.Context, o Override) context.Context {
	return context.WithValue(ctx, overrideKey{}, o)
}

// Get returns the profile's target with the context's override applied. The
// defined profile itself is never changed.
func (p *Profiles) Get(ctx context.Context, name string) (hub.Target, error) {
	t, ok := p.byName[name]
	if !ok {
		return hub.Target{}, fmt.Errorf("%w: %q", ErrUnknownProfile, name)
	}

	o, _ := ctx.Value(overrideKey{}).(Override)

	if o.Tier != "" {
		t.Descriptor.Tier = o.Tier
	}

	// Enterprise sends a bearer access token, consumer an API key.
	t.Credential.Kind = aiprovider.CredentialAPIKey
	if t.Descriptor.Tier == aiprovider.TierEnterprise {
		t.Credential.Kind = aiprovider.CredentialBearer
	}

	if o.Key != "" {
		t.Credential.Secret = o.Key
	}

	if o.Model != "" {
		t.Endpoint.EffectiveModel = o.Model
	}

	if o.BaseURL != "" {
		t.Endpoint.BaseURL = o.BaseURL
	}

	if o.Region != "" {
		t.Endpoint.Region = o.Region
	}

	if o.Project != "" {
		t.Endpoint.Project = o.Project
	}

	if len(o.Options) > 0 {
		t.Endpoint.ProviderOptions = o.Options
	}

	return t, nil
}
