package integration

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
	"github.com/v-grabko1999/seagull_example/internal/service"
	"github.com/v-grabko1999/seagull_example/internal/storages/db_sql"
)

type benchPolicy struct{ allow bool }

//go:noinline
func (p benchPolicy) Check(r rpc.Request) (service.Actor, error) {
	if !p.allow {
		return service.Actor{}, errors.New("denied")
	}
	return service.Actor{Name: "member", Grant: "local"}, r.Err()
}

//go:noinline
func asPolicy(p benchPolicy) service.Auth { return p }

// Keep the original direct and interface controls. The generated local
// composition now passes a Go interface unchanged, with no routing adapter.
func BenchmarkPolicyCall(b *testing.B) {
	r := rpc.Request{Context: b.Context()}
	concrete := benchPolicy{true}
	iface := asPolicy(concrete)
	b.Run("direct", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if a, err := concrete.Check(r); err != nil || a.Name != "member" {
				b.Fatal(a, err)
			}
		}
	})
	b.Run("interface", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if a, err := iface.Check(r); err != nil || a.Name != "member" {
				b.Fatal(a, err)
			}
		}
	})
}

// Check the private policy directly against the same durable grant. This
// creates no service, transport or public entry point for Auth.Check.
func BenchmarkAuthCheck(b *testing.B) {
	path := filepath.Join(b.TempDir(), "chat.db")
	server, err := dbsql.Open(b.Context(), path)
	if err != nil {
		b.Fatal(err)
	}
	defer server.Close()
	node, err := dbsql.OpenNode(b.Context(), path)
	if err != nil {
		b.Fatal(err)
	}
	defer node.Close()
	u := users.New(server)
	const name, grant, id = "bench", "benchmark-session", "one"
	if err = u.Register(b.Context(), name, "benchmark-only"); err != nil {
		b.Fatal(err)
	}
	login, _, err := u.Issue(b.Context(), name)
	if err != nil {
		b.Fatal(err)
	}
	if err = u.Activate(b.Context(), grant, login, id, login.Expires); err != nil {
		b.Fatal(err)
	}
	r := rpc.Request{Context: b.Context()}.WithOrigin(rpc.Origin{
		Caller: rpc.EndpointMeta{ID: id},
		Values: map[string]string{"user": name, "membership": grant},
	}, nil)
	for _, entry := range []struct {
		mode string
		db   *dbsql.DB
	}{{"server", server}, {"node", node}} {
		b.Run(entry.mode, func(b *testing.B) {
			policy := service.NewAuth(users.New(entry.db))
			b.ReportAllocs()
			for b.Loop() {
				if actor, err := policy.Check(r); err != nil || actor.Name != name || actor.Grant != grant {
					b.Fatal(actor, err)
				}
			}
		})
	}
	if err = server.Deactivate(b.Context(), grant); err != nil {
		b.Fatal(err)
	}
	if _, err = service.NewAuth(users.New(node)).Check(r); err == nil {
		b.Fatal("revoked grant still accepted")
	}
}
