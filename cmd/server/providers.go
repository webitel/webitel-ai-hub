package server

import (
	"github.com/webitel/crypto/cryptobox"
	"github.com/webitel/crypto/cryptostore"

	"github.com/webitel/webitel-ai-hub/internal/service"
)

// ProvideEncrypter seals connection secrets with the shared Webitel cipher
// keyring. The server does not start without a key.
func ProvideEncrypter() (service.Encrypter, error) {
	cipher, err := cryptobox.Default()
	if err != nil {
		return nil, err
	}

	return cryptostore.NewCodec(cipher, nil)
}
