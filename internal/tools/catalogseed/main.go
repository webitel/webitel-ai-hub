// Command catalogseed writes the migration that fills the model catalog with
// the models a provider lists.
//
//	GEMINI_API_KEY=... go run ./internal/tools/catalogseed -provider gemini > migrations/VERSION_seed_gemini.sql
//	COHERE_API_KEY=... go run ./internal/tools/catalogseed -provider cohere > migrations/VERSION_seed_cohere.sql
//	go run ./internal/tools/catalogseed -provider gemini -service-account key.json -region global > ...
//
// Models left out are listed on stderr with the reason.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/webitel/webitel-ai-hub/cmd/server"
	"github.com/webitel/webitel-ai-hub/config"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/credential/gcp"
	"github.com/webitel/webitel-ai-hub/internal/model"
)

const timeout = time.Minute

func main() {
	provider := flag.String("provider", "", "provider: gemini or cohere")
	account := flag.String("service-account", "", "key file of a Google service account: list the enterprise tier")
	region := flag.String("region", "global", "region of the enterprise tier")

	flag.Parse()

	if err := run(*provider, *account, *region); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(provider, account, region string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	client, err := server.ProvideProviderHTTP(&config.Config{}, nil)
	if err != nil {
		return err
	}

	adapters, err := server.ProvideAdapters(client)
	if err != nil {
		return err
	}

	surface := aiprovider.Descriptor{Provider: provider, Tier: aiprovider.TierConsumer}
	tier := model.TierConsumer
	endpoint := aiprovider.Endpoint{}
	credential := aiprovider.NewCredential(aiprovider.CredentialAPIKey, os.Getenv(strings.ToUpper(provider)+"_API_KEY"))

	if account != "" {
		surface.Tier, tier = aiprovider.TierEnterprise, model.TierEnterprise
		endpoint.Region = region

		sa, err := readAccount(account)
		if err != nil {
			return err
		}

		credential, endpoint.Project, err = gcp.New(gcp.WithTransport(client.Transport)).
			Credential(ctx, uuid.Nil, time.Time{}, sa)
		if err != nil {
			return err
		}
	}

	lister, err := adapters.Models(surface, endpoint, credential)
	if err != nil {
		return err
	}

	models, err := lister.ListModels(ctx)
	if err != nil {
		return err
	}

	var rows []model.Model

	for _, m := range models {
		row, reason := catalogRow(surface, m)
		if reason != "" {
			fmt.Fprintf(os.Stderr, "left out %s: %s\n", m.Name, reason)

			continue
		}

		rows = append(rows, row)
	}

	if len(rows) == 0 {
		return errors.New("no model of the list matches a rule")
	}

	sql, err := migration(provider, tier, rows)
	if err != nil {
		return err
	}

	_, err = fmt.Print(sql)

	return err
}

func readAccount(file string) (gcp.ServiceAccount, error) {
	raw, err := os.ReadFile(file) // #nosec G304 -- the operator names the file
	if err != nil {
		return gcp.ServiceAccount{}, err
	}

	var key struct {
		ProjectID    string `json:"project_id"`
		ClientEmail  string `json:"client_email"`
		PrivateKeyID string `json:"private_key_id"`
		PrivateKey   string `json:"private_key"`
	}
	if err := json.Unmarshal(raw, &key); err != nil {
		return gcp.ServiceAccount{}, errors.New("the key file is not a service account key")
	}

	return gcp.ServiceAccount{
		ProjectID: key.ProjectID, ClientEmail: key.ClientEmail,
		PrivateKeyID: key.PrivateKeyID, PrivateKey: gcp.PrivateKey(key.PrivateKey),
	}, nil
}
