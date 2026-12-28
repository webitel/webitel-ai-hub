package grpc_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"buf.build/go/protovalidate"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/webitel/webitel-go-kit/infra/pgw"
	"github.com/webitel/webitel-go-kit/infra/webitel/auth"
	"github.com/webitel/webitel-go-kit/pkg/errors"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
	handler "github.com/webitel/webitel-ai-hub/internal/handler/grpc"
	"github.com/webitel/webitel-ai-hub/internal/service"
	"github.com/webitel/webitel-ai-hub/internal/store/postgres"
	"github.com/webitel/webitel-ai-hub/migrations"
)

const (
	dsnEnv = "POSTGRES_DSN"
	userID = 42
)

// api is the service on a migrated database; it stays nil without POSTGRES_DSN.
var api *testAPI

type testAPI struct {
	db          *sql.DB
	connections *handler.ConnectionServer
	profiles    *handler.ProfileServer
	models      *handler.ModelServer
	inference   *handler.InferenceServer
	calls       *service.InferenceService
	ledger      *service.Ledger
	spans       *tracetest.SpanRecorder
}

// prefixCipher stands in for the cipher, so a test can see what was sealed.
type prefixCipher struct{}

func (prefixCipher) Encrypt(_ context.Context, data []byte) ([]byte, error) {
	return append([]byte("sealed:"), data...), nil
}

func (prefixCipher) Decrypt(_ context.Context, sealed []byte) ([]byte, bool, error) {
	secret, ok := bytes.CutPrefix(sealed, []byte("sealed:"))

	return secret, ok, nil
}

func TestMain(m *testing.M) {
	dsn := os.Getenv(dsnEnv)
	if dsn == "" {
		os.Exit(m.Run())
	}

	cleanup, err := startAPI(dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "start the test api:", err)
		os.Exit(1)
	}

	code := m.Run()

	cleanup()
	os.Exit(code)
}

func startAPI(dsn string) (func(), error) {
	ctx := context.Background()

	conf, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}

	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		return nil, err
	}

	admin := stdlib.OpenDB(*conf.ConnConfig)

	name := "ai_hub_test_" + hex.EncodeToString(suffix)
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		return nil, err
	}

	testDSN := strings.Replace(dsn, "/"+conf.ConnConfig.Database, "/"+name, 1)
	conf.ConnConfig.Database = name
	db := stdlib.OpenDB(*conf.ConnConfig)

	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.EmbedMigrations)
	if err != nil {
		return nil, err
	}

	if _, err := provider.Up(ctx); err != nil {
		return nil, err
	}

	pool, err := pgw.New(pgw.WithPrimaryConfig(pgw.PrimaryConfig{DSN: testDSN}))
	if err != nil {
		return nil, err
	}

	connections, err := postgres.NewConnectionStore(pool)
	if err != nil {
		return nil, err
	}

	profiles, err := postgres.NewProfileStore(pool)
	if err != nil {
		return nil, err
	}

	if err := pool.Start(ctx); err != nil {
		return nil, err
	}

	adapters, err := newVendor(db)
	if err != nil {
		return nil, err
	}

	spans := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))

	models := postgres.NewModelStore(pool)
	connector := service.NewConnector(prefixCipher{}, nil)
	probe := service.NewModelProbe(connections, models, connector, adapters, slog.New(slog.DiscardHandler))

	ledger, err := service.NewLedger(postgres.NewLedgerStore(pool), slog.New(slog.DiscardHandler))
	if err != nil {
		return nil, err
	}

	inference, err := service.NewInferenceService(profiles, connections, models, connector, adapters, ledger, slog.New(slog.DiscardHandler))
	if err != nil {
		return nil, err
	}

	api = &testAPI{
		db:          db,
		connections: handler.NewConnectionServer(service.NewConnectionService(connections, prefixCipher{})),
		profiles:    handler.NewProfileServer(service.NewProfileService(profiles, probe)),
		models:      handler.NewModelServer(service.NewModelService(models)),
		inference:   handler.NewInferenceServer(inference),
		calls:       inference,
		ledger:      ledger,
		spans:       spans,
	}

	return func() {
		pool.Close()

		_ = db.Close()
		_, _ = admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		_ = admin.Close()
	}, nil
}

var lastDomain atomic.Int64

// newDomain returns the context of a user in a domain no other test uses.
func newDomain(t *testing.T) context.Context {
	t.Helper()

	if api == nil {
		t.Skipf("%s is not set: start PostgreSQL 18 to run the API tests", dsnEnv)
	}

	return auth.ContextWithSession(t.Context(), &auth.Session{DomainID: lastDomain.Add(1), UserID: userID})
}

// call validates the request the way the server does and runs the method.
func call[Req, Resp proto.Message](
	ctx context.Context, method func(context.Context, Req) (Resp, error), req Req,
) (Resp, error) {
	if err := protovalidate.Validate(req); err != nil {
		var none Resp

		return none, status.Error(codes.InvalidArgument, err.Error())
	}

	return method(ctx, req)
}

func mustCall[Req, Resp proto.Message](
	t *testing.T, ctx context.Context, method func(context.Context, Req) (Resp, error), req Req,
) Resp {
	t.Helper()

	resp, err := call(ctx, method, req)
	if err != nil {
		t.Fatalf("%T: %s", req, errors.Details(err))
	}

	return resp
}

// wantError checks the code of the error and, when id is not empty, its id.
func wantError(t *testing.T, err error, code codes.Code, id string) {
	t.Helper()

	got := errors.Code(err)
	if st, ok := status.FromError(err); ok && errors.ID(err) == "" {
		got = st.Code()
	}

	if err == nil || got != code || (id != "" && errors.ID(err) != id) {
		t.Fatalf("error = %v %q (%v), want %v %q", got, errors.ID(err), err, code, id)
	}
}

func geminiConnection(name string) *aiv1.Connection {
	return &aiv1.Connection{
		Name: name, Provider: "gemini", Tier: aiv1.Tier_TIER_CONSUMER,
		Mode:        aiv1.ConnectionMode_CONNECTION_MODE_BYOK,
		Credentials: &aiv1.Connection_ApiKey{ApiKey: &aiv1.ApiKey{Value: "key-1"}},
	}
}

func createConnection(t *testing.T, ctx context.Context, in *aiv1.Connection) *aiv1.Connection {
	t.Helper()

	return mustCall(t, ctx, api.connections.CreateConnection,
		&aiv1.CreateConnectionRequest{Connection: in}).GetConnection()
}

func createModel(t *testing.T, provider string, tier aiv1.Tier, typ aiv1.CapabilityType) string {
	t.Helper()

	var id string

	err := api.db.QueryRow(`INSERT INTO ai.model (provider, tier, type, name, unit_type, capabilities)
		VALUES ($1, $2, $3, 'model-' || gen_random_uuid(), 1, '{"tools": true}') RETURNING id::text`,
		provider, int32(tier), int32(typ)).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}

	return id
}
