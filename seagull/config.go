// Package seagull embeds the application's shared, non-secret settings.
// Rebuild the server and nodes together after changing these files.
package seagull

import (
	"embed"
	"io/fs"

	"github.com/v-grabko1999/seagull-rpc/config"
)

//go:embed config
var settings embed.FS

// Files exposes the embedded configuration and its binary assets for readers
// that accept an fs.FS, such as the Seagull channel's LoadCompression.
func Files() fs.FS { return settings }

// Load reads a JSON or INI file relative to seagull/config.
func Load[T any](name string) (T, error) {
	return config.Load[T](settings, "config/"+name)
}
