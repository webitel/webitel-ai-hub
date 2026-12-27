package aiprovider_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestCredentialNeverPrintsSecret(t *testing.T) {
	t.Parallel()

	const secret = "sk-very-secret"

	cred := aiprovider.NewCredential(aiprovider.CredentialAPIKey, secret)

	// A client keeps the credential in an unexported field, where fmt cannot
	// call its methods.
	type client struct{ cred aiprovider.Credential }

	held := client{cred: cred}

	var logs bytes.Buffer

	slog.New(slog.NewJSONHandler(&logs, nil)).Info("call", "credential", cred)

	dumped, err := json.Marshal(struct{ C aiprovider.Credential }{C: cred})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	outputs := map[string]string{
		"%v":       fmt.Sprintf("%v", cred),
		"%+v":      fmt.Sprintf("%+v", cred),
		"%s":       fmt.Sprintf("<%s>", cred),
		"%#v":      fmt.Sprintf("%#v", cred),
		"nested":   fmt.Sprintf("%+v", struct{ C aiprovider.Credential }{C: cred}),
		"slog":     logs.String(),
		"held %v":  fmt.Sprintf("%v", held),
		"held %+v": fmt.Sprintf("%+v", &held),
		"held %#v": fmt.Sprintf("%#v", held),
		"json":     string(dumped),
	}

	for name, out := range outputs {
		if strings.Contains(out, secret) {
			t.Errorf("%s leaks the secret: %s", name, out)
		}
	}

	if cred.Secret() != secret {
		t.Fatalf("Secret = %q, adapters must still read it", cred.Secret())
	}

	if got := (aiprovider.Credential{}).Secret(); got != "" {
		t.Fatalf("zero Secret = %q", got)
	}
}
