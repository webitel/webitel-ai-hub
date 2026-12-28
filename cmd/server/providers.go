package server

import (
	"time"

	"github.com/webitel/crypto/cryptobox"
	"github.com/webitel/crypto/cryptostore"
	"github.com/webitel/webitel-go-kit/appconfig"
	"github.com/webitel/webitel-go-kit/infra/transport/grpcclient"
	"github.com/webitel/webitel-go-kit/infra/transport/grpcserver"
	"github.com/webitel/webitel-go-kit/infra/webitel/auth"
	authfx "github.com/webitel/webitel-go-kit/infra/webitel/auth/fx"

	"github.com/webitel/webitel-ai-hub/config"
	"github.com/webitel/webitel-ai-hub/internal/service"
)

// serverConfig turns the service section into the settings of the gRPC server. A
// stopping server takes no new calls and waits drain for the ones in progress,
// voice sessions included.
func serverConfig(cfg config.ServiceConfig, drain time.Duration) grpcserver.Config {
	conn := cfg.Connection

	tls := grpcserver.TLS{Enabled: conn.VerifyCerts, CA: conn.CA, Cert: conn.Cert, Key: conn.Key}
	if conn.MTLS {
		tls.ClientAuth = grpcserver.ClientCertRequire
	}

	return grpcserver.Config{Addr: cfg.Addr, TLS: tls, Reflection: true, ShutdownTimeout: drain}
}

// authConfig connects to the auth service with the client part of service.conn.
func authConfig(conn appconfig.GRPCConn) authfx.Config {
	return authfx.Config{TLS: grpcclient.TLS{
		Enabled: conn.VerifyCerts, CA: conn.Client.CA, Cert: conn.Client.Cert, Key: conn.Client.Key,
	}}
}

// ProvideAuth checks only the access token: the ai/v1 contracts do not name an
// object class yet, so there are no rights to check.
func ProvideAuth(client *auth.Client) grpcserver.AuthFunc {
	return client.Authenticate
}

// ProvideCipher seals and opens connection secrets with the shared Webitel
// cipher keyring. The server does not start without a key.
func ProvideCipher() (service.Encrypter, service.Decrypter, error) {
	cipher, err := cryptobox.Default()
	if err != nil {
		return nil, nil, err
	}

	codec, err := cryptostore.NewCodec(cipher, nil)
	if err != nil {
		return nil, nil, err
	}

	return codec, codec, nil
}
