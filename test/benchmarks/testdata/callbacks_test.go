// Installed only for the previous generation, where RegisterPrivate and
// rpc.BeforeRoute together implement application dependency placement.
package measurement

import (
	"testing"

	"github.com/v-grabko1999/seagull-rpc/cluster"
	"github.com/v-grabko1999/seagull-rpc/rpc"
)

type empty struct{}

func init() {
	modes = modes[:1]
	for _, split := range []bool{false, true} {
		name, n := "chat-callback", 1
		if split {
			name, n = "auth-chat", 2
		}
		modes = append(modes, placement{name, n, n, func(t testing.TB, f *fixture) {
			f.g = cluster.New(version, f.public)
			const check = "Auth.Check"
			const canPost = "Dependency.PostingRights.CanPost"
			const publish = "Dependency.ChatData.Publish"
			auth := func(fn func(rpc.Request, *empty, *empty) error) rpc.Service {
				return rpc.ServiceFunc(func(reg *rpc.Registry) { rpc.Bind(reg, check, fn) })
			}
			local := func(r rpc.Request) error { return f.server.check(r) }
			route := f.g.RegisterPrivate(auth(func(r rpc.Request, _ *empty, _ *empty) error { return local(r) }), cluster.Access{}, nil)
			guarded := func(fn handler) rpc.Service {
				return rpc.ServiceFunc(func(reg *rpc.Registry) {
					rpc.BeforeRoute(reg, method, func(r rpc.Request, _ *send) error { return route.Invoke(r, check, empty{}, &empty{}, local) })
					rpc.Bind(reg, method, fn)
				})
			}
			f.g.Register(guarded(f.server.write), cluster.Access{})
			if split {
				f.worker(t, "Auth", auth(func(r rpc.Request, _ *empty, _ *empty) error {
					return cluster.CallDependency(r, canPost, empty{}, &empty{})
				}), func(reg *rpc.Registry) {
					cluster.BindDependency(f.g, reg, "Auth", canPost, func(r rpc.Request, _ *empty, _ *empty) error { f.callbacks.Add(1); return local(r) })
				})
			}
			f.worker(t, "Chat", guarded(func(r rpc.Request, q *send, m *message) error {
				return cluster.CallDependency(r, publish, q, m)
			}), func(reg *rpc.Registry) {
				cluster.BindDependency(f.g, reg, "Chat", publish, func(r rpc.Request, q *send, m *message) error { f.callbacks.Add(1); return f.server.write(r, q, m) })
			})
		}})
	}
}
