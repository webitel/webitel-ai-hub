package cohere

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// factory builds the HTTP access of one call. A tenant call must never run on
// the host's identity, so api needs the key from the connection and reads
// nothing from the environment.
type factory struct {
	hc *http.Client
}

// newFactory shares hc, and so its connection pool, between all calls.
func newFactory(hc *http.Client) factory {
	if hc == nil {
		return factory{}
	}

	c := *hc
	// A redirect would move the token to another place; the vendor does not
	// redirect, so a 3xx is a failure that surfaces as it is.
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	return factory{hc: &c}
}

func (f factory) client(tier aiprovider.Tier, ep aiprovider.Endpoint, cred aiprovider.Credential) (*client, error) {
	a, err := f.api(tier, ep, cred)
	if err != nil {
		return nil, err
	}

	return &client{model: ep.ModelName, ep: ep, api: a}, nil
}

func (f factory) api(tier aiprovider.Tier, ep aiprovider.Endpoint, cred aiprovider.Credential) (*api, error) {
	// There is no safe default: http.DefaultClient has no egress policy.
	if f.hc == nil {
		return nil, aiprovider.Failed(errors.New("cohere: the adapter has no HTTP client"))
	}

	// Cohere has no request parameter that turns storage off: it is an agreement
	// of an enterprise account. The policy must not be ignored silently.
	if tier == aiprovider.TierConsumer && ep.ProviderStorageDisabled {
		return nil, aiprovider.InvalidRequest(errors.New("cohere: the consumer tier cannot turn provider storage off"))
	}

	if cred.Type != aiprovider.CredentialAPIKey || cred.Secret() == "" {
		return nil, aiprovider.AuthFailed(errors.New("cohere: needs an API key"))
	}

	origin := defaultOrigin

	if ep.BaseURL != "" {
		o, err := parseOrigin(ep.BaseURL)
		if err != nil {
			return nil, aiprovider.InvalidRequest(err)
		}

		origin = o
	}

	return &api{hc: f.hc, origin: origin, token: cred.Secret()}, nil
}

// parseOrigin checks the form of a base URL: https, so the key never travels in
// clear text, and nothing that would break the paths appended to it. Which
// addresses it may reach is up to the egress policy of the HTTP client.
func parseOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))

	switch {
	case err != nil:
		return "", errors.New("cohere: base url is not a URL")
	case u.Scheme != "https" || u.Host == "":
		return "", errors.New("cohere: base url must be https with a host")
	case u.User != nil || u.RawQuery != "" || u.Fragment != "":
		return "", errors.New("cohere: base url must not contain userinfo, a query or a fragment")
	}

	return u.Scheme + "://" + u.Host + strings.TrimRight(u.EscapedPath(), "/"), nil
}
