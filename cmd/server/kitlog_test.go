package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/webitel/webitel-go-kit/appconfig"
	"github.com/webitel/webitel-go-kit/pkg/logging"

	"github.com/webitel/webitel-ai-hub/config"
)

func TestKitLoggerWritesToServiceLog(t *testing.T) {
	var out bytes.Buffer

	service := slog.New(slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: slog.LevelWarn}))
	log := ProvideKitLogger(&config.Config{Log: appconfig.Log{Level: "warn"}}, service).WithComponent("grpc")

	log.InfoCtx(t.Context(), "hidden")

	if out.Len() != 0 {
		t.Fatalf("a record below the level was written: %s", out.String())
	}

	log.ErrorCtx(t.Context(), "grpc call", logging.Str("rpc.method", "ai/Get"), logging.Err(errors.New("no rows")))

	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("log line %q: %v", out.String(), err)
	}

	want := map[string]any{
		"level": "ERROR", "msg": "grpc call", "logger": "grpc", "rpc.method": "ai/Get",
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("%s = %v, want %v in %s", key, got[key], value, out.String())
		}
	}

	if !strings.Contains(out.String(), "no rows") {
		t.Errorf("the error is missing in %s", out.String())
	}
}
