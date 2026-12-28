package grpc_test

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/adapter/gemini"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// API keys that change how the test provider behaves.
const (
	keyDown    = "down"      // every call fails
	keyLimited = "no-models" // the account has no models
)

// vendor stands in for the provider "gemini", which offers the whole catalog.
type vendor struct {
	db  *sql.DB
	key string
}

func newVendor(db *sql.DB) (*registry.Registry, error) {
	// The settings of a profile are checked by the real adapter.
	adapter := gemini.Consumer(&http.Client{})

	return registry.New(registry.Adapter{
		Descriptor: aiprovider.Descriptor{Provider: "gemini", Tier: aiprovider.TierConsumer},
		LLM:        adapter.LLM,
		Embed:      adapter.Embed,
		TTS:        adapter.TTS,
		Realtime:   adapter.Realtime,
		Models: func(_ aiprovider.Endpoint, cred aiprovider.Credential) (aiprovider.ModelsClient, error) {
			return vendor{db: db, key: cred.Secret()}, nil
		},
	})
}

func (v vendor) ListModels(ctx context.Context) ([]aiprovider.Model, error) {
	switch v.key {
	case keyDown:
		return nil, aiprovider.Failed(errors.New("vendor is down"))
	case keyLimited:
		return nil, nil
	}

	rows, err := v.db.QueryContext(ctx, "SELECT name FROM ai.model WHERE provider = 'gemini'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var models []aiprovider.Model

	for rows.Next() {
		var m aiprovider.Model
		if err := rows.Scan(&m.Name); err != nil {
			return nil, err
		}

		models = append(models, m)
	}

	return models, rows.Err()
}
