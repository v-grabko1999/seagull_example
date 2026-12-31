package desktop

import (
	"embed"
	"flag"
	"io/fs"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/v-grabko1999/seagull_example/clients/apps/wails/internal/client"
	"github.com/v-grabko1999/seagull_example/seagull"
)

//go:embed all:frontend/embedded
var assets embed.FS

func init() { application.RegisterEvent[Workspace]("workspace") }

// Run opens the chat window and connects it to the configured server on sign-in.
func Run() {
	base := flag.String("server", "http://127.0.0.1:8787", "Seagull RPC address")
	flag.Parse()
	path, err := devicePath(*base)
	if err != nil {
		log.Fatal(err)
	}
	key, err := seagull.ServerPublicKey()
	if err != nil {
		log.Fatal(err)
	}
	bridge := &Bridge{server: client.Server{URL: *base, Key: key}, device: path}
	bundle, err := fs.Sub(assets, "frontend/embedded/dist")
	if err != nil {
		log.Fatal(err)
	}
	if _, err := fs.Stat(bundle, "index.html"); err != nil {
		log.Fatal("Run make desktop first")
	}
	app := application.New(application.Options{
		Name: "Seagull", Services: []application.Service{application.NewService(bridge)},
		Assets:     application.AssetOptions{Handler: application.BundledAssetFileServer(bundle)},
		OnShutdown: bridge.Close,
	})
	bridge.emit = func(name string, data any) { app.Event.Emit(name, data) }
	app.Window.NewWithOptions(application.WebviewWindowOptions{Title: "Seagull", Width: 1040, Height: 720, MinWidth: 375, MinHeight: 540, URL: "/"})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
