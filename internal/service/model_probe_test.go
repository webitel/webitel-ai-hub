package service_test

import (
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider/adapter/gemini"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/service"
)

// The probe has no connector here, so a check that opened the secret of the
// connection or asked Google for a token would panic.
func TestCheckSettingsNeedsNoSecret(t *testing.T) {
	adapters, err := registry.New(gemini.Consumer(&http.Client{}), gemini.Enterprise(&http.Client{}))
	if err != nil {
		t.Fatal(err)
	}

	probe := service.NewModelProbe(nil, nil, nil, adapters, slog.New(slog.DiscardHandler))
	region := "europe-west1"
	connections := map[string]*model.Connection{
		"consumer": {
			Provider: "gemini", Tier: model.TierConsumer, Credentials: &model.Credentials{Type: model.CredentialsAPIKey},
		},
		"enterprise": {
			Provider: "gemini", Tier: model.TierEnterprise, Region: &region,
			Credentials: &model.Credentials{Type: model.CredentialsGCPServiceAccount, ProjectID: "acme"},
		},
	}
	m := &model.Model{Name: "gemini-4-live"}

	for name, conn := range connections {
		profile := &model.Profile{Type: model.TypeRealtime}
		if err := probe.CheckSettings(profile, conn, m); err != nil {
			t.Errorf("%s: %v", name, err)
		}

		profile.ProviderOptions = map[string]any{"gemini": map[string]any{"temprature": 1}}

		err := probe.CheckSettings(profile, conn, m)
		if errors.ID(err) != "ai_hub.profile.settings_invalid" || !strings.Contains(err.Error(), "temprature") {
			t.Errorf("%s with an unknown option: %v", name, err)
		}

		// Gemini has no reranker; a call says that better.
		if err := probe.CheckSettings(&model.Profile{Type: model.TypeReranker}, conn, m); err != nil {
			t.Errorf("%s without an adapter for the type: %v", name, err)
		}
	}
}
