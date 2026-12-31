package seagull

import (
	"crypto/ed25519"
	_ "embed"

	"github.com/v-grabko1999/seagull-rpc/appdata"
	"github.com/v-grabko1999/seagull-rpc/channel/seagull/rotation"
)

//go:embed server.pub
var serverPublicKey string

// ServerPublicKey returns this build's trusted RPC server key.
func ServerPublicKey() (ed25519.PublicKey, error) {
	return appdata.ParseServerPublicKey(serverPublicKey)
}

// LoadServerKey checks the deployed identity against the pin in this build.
// Only the server executable needs access to the private file.
func LoadServerKey() (rotation.Signer, error) {
	pub, err := ServerPublicKey()
	if err != nil {
		return rotation.Signer{}, err
	}
	return appdata.LoadServerKey(appdata.DefaultDir(), pub)
}
