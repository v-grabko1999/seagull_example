package architecture_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const app = "github.com/v-grabko1999/seagull_example/"

func under(path, prefix string) bool { return path == prefix || strings.HasPrefix(path, prefix+"/") }

func TestDomainDependencies(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "./internal/modules/...")
	cmd.Dir = "../.."
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, p := range strings.Fields(string(out)) {
		if strings.HasPrefix(p, app) && !under(p, app+"internal/modules") {
			t.Errorf("domain depends on %s", p)
		}
		for _, bad := range []string{"github.com/v-grabko1999/seagull-rpc", "net/http", "database/sql", "modernc.org/sqlite", "github.com/wailsapp"} {
			if under(p, bad) {
				t.Errorf("domain transitively loads %s", p)
			}
		}
	}
}

func TestLayers(t *testing.T) {
	root := os.DirFS("../..")
	for _, old := range []string{"cmd/clients", "clients/apps/wails/frontend/src/generated", "internal/generated/nodes", "internal/client", "internal/storage", "internal/generated/sql", "internal/service/clients.json", "internal/service/rpcgen.json"} {
		if _, err := fs.Stat(root, old); !os.IsNotExist(err) {
			t.Errorf("obsolete location %s", old)
		}
	}
	for _, dir := range []string{"cmd", "clients", "contracts", "internal", "seagull", "test/testkit", "test/integration"} {
		err := fs.WalkDir(root, dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				switch d.Name() {
				case "dist", "embedded", "testdata", "node_modules", "generated", "sqlgen":
					return fs.SkipDir
				}
				return nil
			}
			ext := filepath.Ext(path)
			shared := under(path, "clients/shared")
			client := ""
			if strings.HasPrefix(path, "clients/apps/") {
				client = strings.Split(path, "/")[2]
			}
			if ext != ".go" && (client == "" && !shared || (ext != ".ts" && ext != ".js" && ext != ".mjs" && ext != ".vue")) {
				return nil
			}
			data, err := fs.ReadFile(root, path)
			if err != nil {
				return err
			}
			if ext != ".go" {
				checkFrontend(t, path, client, string(data))
				return nil
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, data, 0)
			if err != nil {
				return err
			}
			isTest := strings.HasSuffix(path, "_test.go")
			for _, imp := range f.Imports {
				dep, _ := strconv.Unquote(imp.Path.Value)
				local := strings.TrimPrefix(dep, app)
				reject := func() { t.Errorf("unexpected dependency %s → %s", path, dep) }
				if shared && (under(local, "clients/apps") || under(local, "internal") || under(local, "cmd")) {
					reject()
				}
				if client != "" || under(path, "test") {
					if under(local, "clients/apps") && (client == "" || !under(local, "clients/apps/"+client)) {
						reject()
					}
					if under(local, "internal/generated/clients") {
						allowed := client
						if client == "" {
							allowed = "testkit"
						}
						if !under(local, "internal/generated/clients/"+allowed) {
							reject()
						}
					}
					if client != "" && !isTest && (under(local, "internal/server") || under(local, "internal/service") || under(local, "internal/modules") || under(local, "internal/storages") || under(local, "test")) {
						reject()
					}
				}
				if isTest {
					continue
				}
				switch {
				case under(path, "internal/server"), under(path, "cmd/server"):
					if under(local, "internal/modules") || under(local, "internal/storages") || under(local, "clients") && !(path == "cmd/server/pwa.go" && local == "clients/apps/pwa") {
						reject()
					}
				case under(path, "internal/service"):
					if under(dep, "database/sql") || under(dep, "modernc.org/sqlite") || under(local, "internal/server") || under(local, "internal/generated") || strings.HasSuffix(dep, "/sqlgen") || under(local, "cmd") || under(local, "clients") {
						reject()
					}
				case under(path, "internal/storages"):
					if under(dep, "github.com/v-grabko1999/seagull-rpc") || under(local, "contracts") || under(local, "clients") || under(local, "cmd") || under(local, "internal/server") || under(local, "internal/service") {
						reject()
					}
				case under(path, "internal/modules"):
					if under(dep, "github.com/v-grabko1999/seagull-rpc") || under(dep, "net/http") || under(dep, "database/sql") || strings.HasPrefix(dep, app) && !under(local, "internal/modules") {
						reject()
					}
				}
			}
			if !isTest && under(path, "internal/service") {
				ast.Inspect(f, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok {
						if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
							switch sel.Sel.Name {
							case "Exec", "ExecContext", "Query", "QueryContext", "QueryRow", "QueryRowContext", "PrepareContext", "BeginTx":
								t.Errorf("%s executes %s in a service", path, sel.Sel.Name)
							}
						}
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

var imports = regexp.MustCompile(`(?:from\s*|import\s*\(?\s*|require\(\s*)["']([^"']+)["']`)

func checkFrontend(t *testing.T, path, client, source string) {
	t.Helper()
	root := "clients/apps/" + client
	shared := under(path, "clients/shared")
	if shared {
		root = "clients/shared"
	}
	if (client == "wails" && under(path, root+"/frontend/src") || shared) &&
		(strings.Contains(source, "Call.ByName(") || strings.Contains(source, "Call.ByID(")) {
		t.Errorf("use the generated Wails bindings in %s", path)
	}
	for _, m := range imports.FindAllStringSubmatch(source, -1) {
		target := m[1]
		if strings.HasPrefix(target, ".") {
			resolved := filepath.ToSlash(filepath.Join(filepath.Dir(path), target))
			// Vite embeds exactly this public asset in the browser client.
			publicPin := client == "pwa" && resolved == "seagull/server.pub?raw"
			if !publicPin && !under(resolved, root) {
				t.Errorf("%s imports another application directory %s", path, target)
			}
		}
		if client != "wails" && strings.HasPrefix(target, "@wailsio/") {
			t.Errorf("%s imports Wails", path)
		}
	}
	if client == "wails" || shared {
		for _, bad := range []string{"generated/wails", "@seagull/rpc", "RpcClient", "new WebSocket(", "generated/api.gen"} {
			if strings.Contains(source, bad) {
				t.Errorf("WebView bypass %s in %s", bad, path)
			}
		}
	}
}
