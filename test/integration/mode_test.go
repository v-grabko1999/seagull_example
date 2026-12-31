package integration

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	api "github.com/v-grabko1999/seagull_example/internal/generated/server"
	"github.com/v-grabko1999/seagull_example/internal/server"
)

// This test builds with any set of rpc.NewNode declarations, including an application that
// deliberately has no node profiles at all.
func TestCompiledApplication(t *testing.T) {
	dir := t.TempDir()
	keys := filepath.Join(dir, "authority")
	h, app, closeApp, err := server.Start(t.Context(), http.NotFoundHandler(), filepath.Join(dir, "chat.db"), server.Options{Dir: keys})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := closeApp(); err != nil {
			t.Error(err)
		}
	}()
	if len(api.NodeProfiles()) == 0 {
		if app.Gateway != nil || len(api.NodeBuilders()) != 0 {
			t.Fatal("monolith registered cluster executors")
		}
		if _, err := os.Stat(keys); !os.IsNotExist(err) {
			t.Fatal("monolith created an authority")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/nodes", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("node endpoint active in monolith: %d", rec.Code)
		}
	} else if app.Gateway == nil || len(app.Gateway.Nodes()) != 0 {
		t.Fatal("expected idle gateway")
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c, err := dialWS(srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err = c.Enter("Hanna", "test-only-password", true); err != nil {
		t.Fatal(err)
	}
	if m, err := c.Post("without workers"); err != nil || m.ID != 1 {
		t.Fatal(m, err)
	}
}
