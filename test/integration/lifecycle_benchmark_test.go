package integration

import (
	"fmt"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/v-grabko1999/seagull-rpc/cluster"
	nodeseagull "github.com/v-grabko1999/seagull-rpc/cluster/nodehost/seagull"
	"github.com/v-grabko1999/seagull_example/contracts"
	api "github.com/v-grabko1999/seagull_example/internal/generated/server"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/internal/service"
)

var lifecycleID atomic.Uint64

// These costs are deliberately measured separately from steady-state calls.
// Use -benchtime=8x to bound the number of fresh SQLite databases and accounts.
func BenchmarkLifecycle(b *testing.B) {
	quietBenchmark(b)
	b.Run("ServerNew", func(b *testing.B) {
		dir := b.TempDir()
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_, stop, err := server.New(b.Context(), http.NotFoundHandler(), filepath.Join(dir, fmt.Sprintf("profiles%d.db", i)))
			b.StopTimer()
			if err != nil {
				b.Fatal(err)
			}
			if err := stop(); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
		}
	})
	d := newDemoCluster(b, false)
	b.Run("DialAndHandshake", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			c, err := dialWS(d.url, nil)
			b.StopTimer()
			if err != nil {
				b.Fatal(err)
			}
			c.Close()
			b.StartTimer()
		}
	})
	b.Run("ServerTree", func(b *testing.B) {
		dir := b.TempDir()
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			app, err := api.NewApplication(b.Context(), service.WithDatabase("", filepath.Join(dir, fmt.Sprintf("server%d.db", i))))
			b.StopTimer()
			if err != nil {
				b.Fatal(err)
			}
			if err := app.Close(); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
		}
	})
	for _, profile := range []string{"chat", "video", "chat-video"} {
		name, build := "Tree-"+profile, api.NodeBuilders()[profile]
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_, release, err := build(b.Context(), service.WithDatabase(profile, d.db))
				b.StopTimer()
				if err != nil {
					b.Fatal(err)
				}
				if err := release(); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
			}
		})
	}
	b.Run("WorkerConnect", func(b *testing.B) {
		credential, err := d.credential("both", "chat-video")
		if err != nil {
			b.Fatal(err)
		}
		cfg, dial, err := nodeseagull.Settings(d.url, credential)
		if err != nil {
			b.Fatal(err)
		}
		services, release, err := api.NodeBuilders()["chat-video"](b.Context(), service.WithDatabase("chat-video", d.db))
		if err != nil {
			b.Fatal(err)
		}
		defer release()
		w := cluster.NewWorker(api.ApplicationVersion, 4, services...)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			c, err := w.Connect(b.Context(), cfg, dial())
			b.StopTimer()
			if err != nil {
				b.Fatal(err)
			}
			c.Close()
			d.wait(b, func(m map[string]cluster.Status) bool { return len(m) == 0 })
			b.StartTimer()
		}
	})
	b.Run("Register", func(b *testing.B) {
		c := d.dial(b, "", nil)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			var q contracts.RegisterRequest
			q.Login = fmt.Sprintf("user%d", lifecycleID.Add(1))
			q.Password = "test-only-password"
			if err := c.Accounts().Register(&q, &contracts.Profile{}); err != nil {
				b.Fatal(err)
			}
		}
	})
}
