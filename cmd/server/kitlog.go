package server

import (
	"context"
	"log/slog"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/embedded"

	"github.com/webitel/webitel-go-kit/pkg/logging"

	"github.com/webitel/webitel-ai-hub/config"
)

// ProvideKitLogger is the logger of the go-kit gRPC server and clients. On its
// own it writes only to OpenTelemetry, so without log.otel failed calls would
// not be logged at all; here its records go where the service log goes.
func ProvideKitLogger(cfg *config.Config, logger *slog.Logger) *logging.Logger {
	return logging.New(
		logging.WithProvider(slogProvider{handler: logger.Handler()}),
		logging.WithLevel(parseLevel(cfg.Log.Level)),
	)
}

// slogProvider is an OpenTelemetry log provider that writes to a slog handler.
type slogProvider struct {
	embedded.LoggerProvider

	handler slog.Handler
}

func (p slogProvider) Logger(name string, _ ...log.LoggerOption) log.Logger {
	return slogLogger{handler: p.handler.WithAttrs([]slog.Attr{slog.String("logger", name)})}
}

type slogLogger struct {
	embedded.Logger

	handler slog.Handler
}

func (l slogLogger) Enabled(ctx context.Context, params log.EnabledParameters) bool {
	return l.handler.Enabled(ctx, slog.Level(logging.LevelOf(params.Severity)))
}

func (l slogLogger) Emit(ctx context.Context, record log.Record) {
	out := slog.NewRecord(record.Timestamp(), slog.Level(logging.LevelOf(record.Severity())), record.Body().String(), 0)

	record.WalkAttributes(func(kv attribute.KeyValue) bool {
		out.AddAttrs(logging.KeyValueToAttr(kv))

		return true
	})

	_ = l.handler.Handle(ctx, out)
}
