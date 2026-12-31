// Package scaffold_test exercises application-owned stores in a real CLI
// project. All database dependencies stay on the consumer side.
package scaffold_test

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplicationResources(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a separate application and worker")
	}
	framework, err := filepath.Abs("../../../seagull-rpc")
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "project")
	run := func(cwd string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "go", args...)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-buildvcs=false")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v: %v\n%s", args, err, output)
		}
		return string(output)
	}
	version := strings.TrimSpace(run("../..", "list", "-m", "-f", "{{.Version}}", "modernc.org/sqlite"))
	run(framework, "run", "./cmd/seagull", "new", root, "--module", "example.org/resources", "--framework", framework, "--go-only")
	// Developer-authored files replace only the starter Factory.
	files := os.DirFS("testdata/resources")
	authored := map[string][]byte{}
	err = fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		authored[path] = data
		return os.WriteFile(path, data, 0600)
	})
	if err != nil {
		t.Fatal(err)
	}
	run(root, "mod", "edit", "-require=modernc.org/sqlite@"+version)
	run(root, "get", "./internal/storages/db_sql")
	run(root, "tool", "seagull", "client", "observer", "--lang", "go")
	run(root, "tool", "seagull", "clients", "Left", "--clients", "native")
	run(root, "tool", "seagull", "clients", "Right", "--clients", "observer")
	run(root, "tool", "seagull", "build")
	run(root, "tool", "seagull", "generate")
	for path, want := range authored {
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("generator changed %s: %v", path, err)
		}
	}
	for _, file := range []string{"server/application_gen.go", "dependencies.json"} {
		data, err := os.ReadFile(filepath.Join(root, "internal/generated", file))
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"storages", "NewCounter", "sqlite", "dbsql", "memory.Counter"} {
			if bytes.Contains(data, []byte(bad)) {
				t.Errorf("%s knows about %s", file, bad)
			}
		}
	}
	run(root, "test", "-race", "-count=1", "-timeout=90s", "./runtimecheck")
}
