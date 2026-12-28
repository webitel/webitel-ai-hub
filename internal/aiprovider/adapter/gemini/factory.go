package gemini

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"cloud.google.com/go/auth"
	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

const (
	backendGeminiAPI = genai.BackendGeminiAPI
	backendVertexAI  = genai.BackendVertexAI
)

// resourceID is the charset of a Vertex project and location. The SDK puts both
// into the host and the URL path, so nothing else may reach it.
var resourceID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*$`)

// geminiAPIOrigin is the Gemini API origin, as the SDK spells it.
const geminiAPIOrigin = "https://generativelanguage.googleapis.com/"

// API versions are pinned for the same reason as origins: the SDK defaults the
// Gemini API to v1 (no Live there: the websocket handshake is rejected) and
// reads GOOGLE_GENAI_API_VERSION from the host. Live needs v1beta or v1alpha.
const (
	geminiAPIVersion = "v1beta"
	vertexAPIVersion = "v1beta1"
)

// factory builds the SDK configuration of one call. The SDK reads API keys,
// project, location and Application Default Credentials from the environment
// when a field is empty. A tenant call must never pick up the host's identity,
// so config sets every field the tier needs and leaves nothing to the SDK.
type factory struct {
	hc *http.Client
}

// newFactory shares hc, and so its connection pool, between all calls.
func newFactory(hc *http.Client) factory {
	if hc == nil {
		return factory{}
	}

	c := *hc
	// A redirect would move the key to another place; the vendor does not
	// redirect, so a 3xx is a failure that surfaces as it is.
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	if c.Transport == nil {
		c.Transport = http.DefaultTransport
	}

	return factory{hc: &c}
}

func (f factory) config(tier aiprovider.Tier, ep aiprovider.Endpoint, cred aiprovider.Credential) (*genai.ClientConfig, error) {
	// There is no safe default: http.DefaultClient has no egress policy.
	if f.hc == nil {
		return nil, aiprovider.Failed(errors.New("gemini: the adapter has no HTTP client"))
	}

	origin, err := baseURL(ep.BaseURL)
	if err != nil {
		return nil, err
	}

	cfg := &genai.ClientConfig{HTTPOptions: genai.HTTPOptions{BaseURL: origin}}

	switch tier {
	case aiprovider.TierConsumer:
		return f.consumer(cfg, cred)
	case aiprovider.TierEnterprise:
		return f.enterprise(cfg, ep, cred)
	default:
		return nil, aiprovider.InvalidRequest(errors.New("gemini: unknown tier " + string(tier)))
	}
}

// baseURL checks the form of a base URL: https, so the credential never travels
// in clear text, and nothing that would break the paths the SDK appends. Which
// addresses it may reach is up to the egress policy of the HTTP client.
func baseURL(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}

	u, err := url.Parse(strings.TrimSpace(raw))

	switch {
	case err != nil:
		return "", aiprovider.InvalidRequest(errors.New("gemini: base url is not a URL"))
	case u.Scheme != "https" || u.Host == "":
		return "", aiprovider.InvalidRequest(errors.New("gemini: base url must be https with a host"))
	case u.User != nil || u.RawQuery != "" || u.Fragment != "":
		return "", aiprovider.InvalidRequest(errors.New("gemini: base url must not contain userinfo, a query or a fragment"))
	}

	return u.Scheme + "://" + u.Host + strings.TrimRight(u.EscapedPath(), "/"), nil
}

func (f factory) consumer(cfg *genai.ClientConfig, cred aiprovider.Credential) (*genai.ClientConfig, error) {
	if cred.Type != aiprovider.CredentialAPIKey || cred.Secret() == "" {
		return nil, aiprovider.AuthFailed(errors.New("gemini: consumer tier needs an API key"))
	}

	// An empty origin would make the SDK read GOOGLE_GEMINI_BASE_URL from the
	// host and send the tenant key there. The vendor origin is the adapter's
	// to know; only the connection may override it.
	if cfg.HTTPOptions.BaseURL == "" {
		cfg.HTTPOptions.BaseURL = geminiAPIOrigin
	}

	cfg.HTTPOptions.APIVersion = geminiAPIVersion
	cfg.Backend = backendGeminiAPI
	cfg.APIKey = cred.Secret()
	cfg.HTTPClient = f.hc

	return cfg, nil
}

func (f factory) enterprise(cfg *genai.ClientConfig, ep aiprovider.Endpoint, cred aiprovider.Credential) (*genai.ClientConfig, error) {
	if cred.Type != aiprovider.CredentialBearer || cred.Secret() == "" {
		return nil, aiprovider.AuthFailed(errors.New("gemini: enterprise tier needs a bearer token"))
	}

	if !resourceID.MatchString(ep.Project) {
		return nil, aiprovider.InvalidRequest(errors.New("gemini: enterprise tier needs a valid project id"))
	}

	if !resourceID.MatchString(ep.Region) {
		return nil, aiprovider.InvalidRequest(errors.New("gemini: enterprise tier needs a valid region"))
	}

	// As for the consumer tier, an empty origin would let the SDK read
	// GOOGLE_VERTEX_BASE_URL from the host.
	if cfg.HTTPOptions.BaseURL == "" {
		cfg.HTTPOptions.BaseURL = vertexOrigin(ep.Region)
	}

	cfg.HTTPOptions.APIVersion = vertexAPIVersion
	cfg.Backend = backendVertexAI
	cfg.Project = ep.Project
	cfg.Location = ep.Region
	// The transport below authenticates the calls. The SDK wants credentials too,
	// or it could look for those of the host.
	cfg.Credentials = auth.NewCredentials(&auth.CredentialsOptions{TokenProvider: staticToken(cred.Secret())})

	origin, err := url.Parse(cfg.HTTPOptions.BaseURL)
	if err != nil {
		return nil, aiprovider.InvalidRequest(fmt.Errorf("gemini: base url: %w", err))
	}

	hc := *f.hc
	hc.Transport = bearerTransport{base: f.hc.Transport, host: origin.Host, token: cred.Secret()}
	cfg.HTTPClient = &hc

	return cfg, nil
}

// vertexOrigin is the Agent Platform host of a region, by the rule the SDK applies to
// an empty base URL: the global endpoint, a multi-region host for "us" and "eu",
// otherwise a regional host. region has passed resourceID, so it is safe in a
// host name. TestVertexOriginMatchesTheSDK keeps this in step with the SDK.
func vertexOrigin(region string) string {
	switch region {
	case "global":
		return "https://aiplatform.googleapis.com"
	case "us", "eu":
		return "https://aiplatform." + region + ".rep.googleapis.com"
	default:
		return "https://" + region + "-aiplatform.googleapis.com"
	}
}

// staticToken serves one already-minted access token. The runtime owns minting
// and refresh, so a call never outlives its token.
type staticToken string

func (t staticToken) Token(context.Context) (*auth.Token, error) {
	return &auth.Token{Value: string(t), Type: "Bearer"}, nil
}

// bearerTransport adds the access token to requests for the configured host
// over https and refuses any other request, so a changed URL or a redirect
// cannot carry the token elsewhere. The SDK does not authenticate a
// caller-provided http client on Vertex.
type bearerTransport struct {
	base  http.RoundTripper
	host  string
	token string
}

func (t bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || !strings.EqualFold(r.URL.Host, t.host) {
		if r.Body != nil {
			_ = r.Body.Close()
		}

		return nil, fmt.Errorf("gemini: refusing to send the access token to %s://%s", r.URL.Scheme, r.URL.Host)
	}

	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+t.token)

	return t.base.RoundTrip(r)
}
