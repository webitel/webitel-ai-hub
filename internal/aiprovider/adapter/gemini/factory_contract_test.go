package gemini

import (
	"net/http"
	"strings"
	"testing"

	"cloud.google.com/go/auth"
	"google.golang.org/genai"
)

// TestVertexOriginMatchesTheSDK checks vertexOrigin against the host the real
// SDK picks for an empty base URL, so an update of google.golang.org/genai that
// adds a region class or changes the scheme fails here. It makes no network
// call: a caller-provided HTTP client and credentials skip the SDK's lookup.
func TestVertexOriginMatchesTheSDK(t *testing.T) {
	// The environment must not decide the host: that is what vertexOrigin is for.
	t.Setenv("GOOGLE_VERTEX_BASE_URL", "")
	t.Setenv("GOOGLE_GENAI_USE_VERTEXAI", "")
	t.Setenv("GOOGLE_GENAI_USE_ENTERPRISE", "")

	for _, region := range []string{"global", "us", "eu", "us-central1", "us-east5", "europe-west4", "asia-southeast1", "me-central2"} {
		client, err := genai.NewClient(t.Context(), &genai.ClientConfig{
			Backend:     genai.BackendVertexAI,
			Project:     "my-proj",
			Location:    region,
			Credentials: auth.NewCredentials(&auth.CredentialsOptions{TokenProvider: staticToken("t")}),
			HTTPClient:  &http.Client{},
		})
		if err != nil {
			t.Fatalf("region %q: %v", region, err)
		}

		sdk := strings.TrimRight(client.ClientConfig().HTTPOptions.BaseURL, "/")
		if sdk == "" {
			t.Fatalf("region %q: the SDK resolved no base URL; the contract cannot be checked", region)
		}

		if ours := vertexOrigin(region); ours != sdk {
			t.Errorf("region %q: vertexOrigin = %q, the SDK picks %q", region, ours, sdk)
		}
	}
}
