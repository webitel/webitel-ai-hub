package aiprovider_test

import (
	"errors"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestDecodeParams(t *testing.T) {
	t.Parallel()

	got, err := aiprovider.Endpoint{Params: []byte(`{"temperature":0,"max_output_tokens":5,"voice":"Kore","language":"uk"}`)}.DecodeParams()
	if err != nil {
		t.Fatal(err)
	}

	if got.Temperature == nil || *got.Temperature != 0 || got.MaxOutputTokens == nil || *got.MaxOutputTokens != 5 ||
		got.Voice != "Kore" || got.Language != "uk" {
		t.Errorf("params = %+v", got)
	}

	if got, err := (aiprovider.Endpoint{}).DecodeParams(); err != nil || got != (aiprovider.Params{}) {
		t.Errorf("absent params = %+v, %v", got, err)
	}

	if _, err := (aiprovider.Endpoint{Params: []byte(`{"voice":1}`)}).DecodeParams(); !errors.Is(err, aiprovider.ErrInvalidRequest) {
		t.Errorf("bad params: %v", err)
	}
}
