package grpc_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	authpb "buf.build/gen/go/webitel/webitel-go/protocolbuffers/go"

	"github.com/webitel/webitel-go-kit/infra/transport/grpcserver"
	"github.com/webitel/webitel-go-kit/infra/transport/grpcserver/grpcservertest"
	"github.com/webitel/webitel-go-kit/infra/webitel/auth"
	"github.com/webitel/webitel-go-kit/pkg/errors"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
)

// tokens stands in for the auth service: it knows the domain of each token.
type tokens map[string]int64

func (t tokens) UserInfo(
	ctx context.Context, _ *authpb.UserinfoRequest, _ ...grpc.CallOption,
) (*authpb.Userinfo, error) {
	md, _ := metadata.FromOutgoingContext(ctx)

	domain, ok := t[strings.Join(md.Get(auth.TokenHeader), "")]
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "unknown token")
	}

	return &authpb.Userinfo{Dc: domain, UserId: userID}, nil
}

// TestServerAuthentication calls the API over gRPC through the interceptors of
// the real server.
func TestServerAuthentication(t *testing.T) {
	owner, stranger := sessionDomain(t, newDomain(t)), sessionDomain(t, newDomain(t))

	client := auth.New(tokens{"owner": owner, "stranger": stranger, "no-domain": 0})

	t.Cleanup(func() { _ = client.Close() })

	conn := grpcservertest.New(t, func(s grpc.ServiceRegistrar) {
		aiv1.RegisterConnectionServiceServer(s, api.connections)
		aiv1.RegisterModelServiceServer(s, api.models)
	}, grpcserver.WithAuth(client.Authenticate))
	connections, models := aiv1.NewConnectionServiceClient(conn), aiv1.NewModelServiceClient(conn)

	as := func(token string) context.Context {
		return metadata.AppendToOutgoingContext(t.Context(), auth.TokenHeader, token)
	}

	created, err := connections.CreateConnection(as("owner"),
		&aiv1.CreateConnectionRequest{Connection: geminiConnection("main")})
	if err != nil {
		t.Fatal(err)
	}

	connection := created.GetConnection()
	if connection.GetDomainId() != owner || connection.GetCreatedBy().GetId() != userID {
		t.Errorf("created in domain %d by %d, want %d by %d",
			connection.GetDomainId(), connection.GetCreatedBy().GetId(), owner, userID)
	}

	get := func(ctx context.Context, id string) error {
		_, err := connections.GetConnection(ctx, &aiv1.GetConnectionRequest{Id: id})

		return err
	}
	_, modelsErr := models.ListModels(t.Context(), &aiv1.ListModelsRequest{})

	tests := []struct {
		name string
		err  error
		code codes.Code
		id   string
	}{
		{"no token", get(t.Context(), connection.GetId()), codes.Unauthenticated, "auth.token.missing"},
		{"no token for the catalog", modelsErr, codes.Unauthenticated, "auth.token.missing"},
		{"unknown token", get(as("other"), connection.GetId()), codes.Unauthenticated, "auth.token.invalid"},
		{"token without a domain", get(as("no-domain"), connection.GetId()), codes.Unauthenticated, "ai_hub.auth.unauthenticated"},
		{"another domain", get(as("stranger"), connection.GetId()), codes.NotFound, "ai_hub.connection.not_found"},
		{"invalid request", get(as("owner"), "main"), codes.InvalidArgument, "api.process.bad_args"},
		{"own connection", get(as("owner"), connection.GetId()), codes.OK, ""},
	}

	for _, tt := range tests {
		if got := errors.FromStatus(status.Convert(tt.err)); status.Code(tt.err) != tt.code || errors.ID(got) != tt.id {
			t.Errorf("%s: error = %v, want %v %q", tt.name, tt.err, tt.code, tt.id)
		}
	}
}

func sessionDomain(t *testing.T, ctx context.Context) int64 {
	t.Helper()

	session, ok := auth.SessionFromContext(ctx)
	if !ok {
		t.Fatal("the test context has no session")
	}

	return session.DomainID
}
