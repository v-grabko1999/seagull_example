package service

import (
	"crypto/ed25519"

	"github.com/v-grabko1999/seagull_example/seagull"
)

// NodeServerKey pins the RPC endpoint independently of the worker credential.
func (*Factory) NodeServerKey() (ed25519.PublicKey, error) {
	return seagull.ServerPublicKey()
}
