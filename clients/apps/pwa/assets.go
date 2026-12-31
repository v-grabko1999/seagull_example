// Package pwa serves the bundled PWA.
package pwa

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:embedded
var assets embed.FS

// Handler serves the embedded PWA. The root and service worker require
// cache revalidation. The root reports an unavailable build if assets are missing.
func Handler() http.Handler {
	if _, err := fs.Stat(assets, "embedded/dist/index.html"); err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				http.NotFound(w, r)
				return
			}
			http.Error(w, "The PWA has not been built. Run make server.", http.StatusServiceUnavailable)
		})
	}
	root, err := fs.Sub(assets, "embedded/dist")
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/sw.js" {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}
