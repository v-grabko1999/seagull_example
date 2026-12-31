package transcript_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

func TestExportFromJS(t *testing.T) {
	if err := exec.Command("node", "-e", "process.exit(Number(process.versions.node.split('.')[0])>=24?0:1)").Run(); err != nil {
		t.Skip("Node.js 24 is required")
	}
	h, stop, err := server.New(t.Context(), http.NotFoundHandler(), filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	srv := httptest.NewServer(h)
	defer srv.Close()
	c, err := testkit.Dial(srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	const pass = "demo-test-password"
	if _, err := c.Enter("Lesya", pass, true); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Post("Text\non two lines"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	// Stage an independent source distribution. Never replace the checkout's key.
	pub, err := testkit.Identity(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	if err := os.Mkdir(filepath.Join(project, "seagull"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "seagull", "server.pub"), []byte(base64.StdEncoding.EncodeToString(pub)), 0644); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(project, "clients", "apps", "transcript", "src")
	if err := os.CopyFS(destination, os.DirFS("src")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "node", filepath.Join(destination, "main.mjs"), "Lesya", srv.URL)
	cmd.Stdin = strings.NewReader(pass + "\n")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, stderr.String())
	}
	var row map[string]string
	if err := json.Unmarshal(data, &row); err != nil || len(row) != 3 || row["author"] != "Lesya" || row["body"] != "Text\non two lines" || row["time"] == "" {
		t.Fatalf("%v: %s", err, data)
	}
}
