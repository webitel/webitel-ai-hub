package server

import (
	"testing"

	"github.com/webitel/webitel-go-kit/appconfig"
	"github.com/webitel/webitel-go-kit/infra/transport/grpcclient"
	"github.com/webitel/webitel-go-kit/infra/transport/grpcserver"

	"github.com/webitel/webitel-ai-hub/config"
)

func TestConnectionTLS(t *testing.T) {
	certs := appconfig.GRPCConn{
		TLS:         appconfig.TLS{CA: "ca", Cert: "cert", Key: "key"},
		VerifyCerts: true,
		Client:      appconfig.TLS{CA: "client-ca", Cert: "client-cert", Key: "client-key"},
	}
	mutual := certs
	mutual.MTLS = true

	client := grpcclient.TLS{Enabled: true, CA: "client-ca", Cert: "client-cert", Key: "client-key"}

	tests := []struct {
		name   string
		conn   appconfig.GRPCConn
		server grpcserver.TLS
		client grpcclient.TLS
	}{
		{"plaintext, mtls is on by default", appconfig.GRPCConn{MTLS: true}, grpcserver.TLS{ClientAuth: grpcserver.ClientCertRequire}, grpcclient.TLS{}},
		{"server certificate", certs, grpcserver.TLS{Enabled: true, CA: "ca", Cert: "cert", Key: "key"}, client},
		{
			"mutual", mutual,
			grpcserver.TLS{Enabled: true, CA: "ca", Cert: "cert", Key: "key", ClientAuth: grpcserver.ClientCertRequire},
			client,
		},
	}

	for _, tt := range tests {
		if got := serverConfig(config.ServiceConfig{Connection: tt.conn}, 0).TLS; got != tt.server {
			t.Errorf("%s: server TLS = %+v, want %+v", tt.name, got, tt.server)
		}

		if got := authConfig(tt.conn).TLS; got != tt.client {
			t.Errorf("%s: client TLS = %+v, want %+v", tt.name, got, tt.client)
		}
	}
}
