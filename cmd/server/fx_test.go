package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/webitel/webitel-go-kit/appconfig"

	"github.com/webitel/webitel-ai-hub/config"
)

// The app is built but not started, so it listens nowhere;
// only the discovery client asks its Consul agent.
func TestNewApp(t *testing.T) {
	t.Setenv("CRYPTO_CIPHER_KEYRING", "a-long-random-secret-of-the-test")

	consul := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"Config": {"NodeName": "test"}}`)
	}))
	defer consul.Close()

	cfg := &config.Config{
		Service:  config.ServiceConfig{Addr: "127.0.0.1:0"},
		Voice:    config.VoiceConfig{Addr: "127.0.0.1:0"},
		Postgres: appconfig.Postgres{DSN: "postgres://localhost/webitel"},
		Consul:   appconfig.Consul{Addr: strings.TrimPrefix(consul.URL, "http://")},
	}

	if err := NewApp(cfg).Err(); err != nil {
		t.Fatal(err)
	}

	cfg.Provider.EgressAllow = "10.0.0.0/99"

	if err := NewApp(cfg).Err(); err == nil {
		t.Error("a malformed egress list did not stop the start")
	}
}
