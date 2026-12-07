package cohere

import (
	"errors"
	"net/http"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// factory builds the HTTP access of one call. A tenant call must never run on
// the host's identity, so api needs the key from the connection and reads
// nothing from the environment.
type factory struct {
	base http.RoundTripper
}

// newFactory shares base (and so its connection pool) between all calls.
// A nil base uses http.DefaultTransport.
func newFactory(base http.RoundTripper) factory {
	if base == nil {
		base = http.DefaultTransport
	}

	return factory{base: base}
}

func (f factory) api(tier aiprovider.Tier, ep aiprovider.Endpoint, cred aiprovider.Credential) (*api, error) {
	switch tier {
	case aiprovider.TierConsumer:
		// Zero data retention is a contract Cohere grants to an enterprise
		// account; a consumer key cannot promise it.
		if ep.ZeroRetention {
			return nil, aiprovider.InvalidRequest(errors.New("cohere: the consumer tier cannot guarantee zero retention; use the enterprise tier"))
		}
	case aiprovider.TierEnterprise:
	default:
		return nil, aiprovider.InvalidRequest(errors.New("cohere: unknown tier " + string(tier)))
	}

	if cred.Kind != aiprovider.CredentialAPIKey || cred.Secret == "" {
		return nil, aiprovider.AuthFailed(errors.New("cohere: needs an API key"))
	}

	if ep.EffectiveModel == "" {
		return nil, aiprovider.InvalidRequest(errors.New("cohere: model is empty"))
	}

	origin := ""

	if ep.BaseURL != "" {
		o, err := aiprovider.ParseHTTPSOrigin(ep.BaseURL)
		if err != nil {
			return nil, aiprovider.InvalidRequest(err)
		}

		origin = o
	}

	return newAPI(f.base, origin, cred.Secret), nil
}
